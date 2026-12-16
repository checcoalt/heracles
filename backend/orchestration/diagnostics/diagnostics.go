// Package diagnostics runs the host-readiness checks: whether this host can
// run Heracles scenarios, and which node kinds it can run. Each check reads
// the host through the DockerProbe and HostProbe ports and returns a Result.
package diagnostics

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net"
	"slices"
	"strings"
	"sync"

	"heracles/backend/domain/deployment"
	"heracles/backend/logging"

	"golang.org/x/sys/unix"
)

// Status is the outcome level of a single diagnostic check.
type Status string

const (
	// StatusOK marks a satisfied prerequisite.
	StatusOK Status = "ok"
	// StatusWarning marks a prerequisite only some node kinds need.
	StatusWarning Status = "warning"
	// StatusError marks a prerequisite that blocks deploying anything.
	StatusError Status = "error"
	// StatusInfo marks an observation that never blocks a deploy.
	StatusInfo Status = "info"
)

// Group buckets a check by how essential it is, driving the UI's sectioning.
type Group string

const (
	// GroupCore holds checks that must pass to deploy anything.
	GroupCore Group = "core"
	// GroupCapabilities holds checks only some node kinds need.
	GroupCapabilities Group = "capabilities"
	// GroupImages holds checks about runtime images the deployer auto-builds.
	GroupImages Group = "images"
)

// Result is the outcome of one diagnostic check.
type Result struct {
	// ID is the stable identifier callers use to re-run a single check.
	ID string
	// Label is the human-readable check name.
	Label string
	// Status is the outcome level.
	Status Status
	// Detail is a short, human-readable explanation of the outcome.
	Detail string
	// FixHint is an optional remediation snippet, empty when none applies.
	FixHint string
	// Group buckets the check for the UI.
	Group Group
	// Scope is optional pill text naming which node kinds need the check
	// (e.g. "vm nodes"); empty for always-on checks.
	Scope string
	// Disk holds the figures of the scenarios' filesystem. Only the
	// disk_space check sets it, and only when the filesystem could be read.
	Disk *DiskFigures
}

// DiskFigures are the sizes behind the disk_space check, in bytes.
type DiskFigures struct {
	// Used is the space an unprivileged writer cannot use: Total minus the
	// free space the check compares with Threshold.
	Used uint64
	// Total is the size of the filesystem.
	Total uint64
	// Threshold is the configured minimum free space (Config.MinFreeBytes).
	Threshold uint64
}

// DockerProbe is the slice of the Docker adapter the checks read.
type DockerProbe interface {
	// Ping reports whether the Docker daemon is reachable.
	Ping(ctx context.Context) error
	// ServerInfo returns the daemon's version string and its security
	// options ("name=rootless", "name=userns", ...).
	ServerInfo(ctx context.Context) (version string, securityOptions []string, err error)
	// ImageExists reports whether an image with the given reference exists locally.
	ImageExists(ctx context.Context, ref string) (bool, error)
	// SelfMounts maps each mount destination of the container this process
	// runs in to its source on the daemon's side, and reports false for
	// inContainer when the process runs directly on the host.
	SelfMounts(ctx context.Context) (mounts map[string]string, inContainer bool, err error)
}

// HostProbe is the slice of host facts the checks read; the host adapter's
// Probe implements it.
type HostProbe interface {
	// Capabilities reports the process's effective and permitted capability
	// masks (bit n is capability n).
	Capabilities(ctx context.Context) (effective, permitted uint64, err error)
	// EnsureWritable creates the directory when it is missing and fails when
	// it is uncreatable or cannot be written to.
	EnsureWritable(ctx context.Context, path string) error
	// DiskUsage reports the size of the filesystem holding path and the
	// bytes an unprivileged writer can still use on it.
	DiskUsage(ctx context.Context, path string) (total, free uint64, err error)
	// LookPath resolves an executable in PATH, reporting whether it was found.
	LookPath(ctx context.Context, name string) (string, bool)
	// ModuleAvailable reports whether the running kernel has the named module
	// or can load it; an error means it could not tell.
	ModuleAvailable(ctx context.Context, name string) (bool, error)
	// InterfaceExists reports whether the host has a network interface by
	// this name.
	InterfaceExists(ctx context.Context, name string) (bool, error)
	// RadioExists reports whether the host has an 802.11 radio (a wiphy) by
	// this name.
	RadioExists(ctx context.Context, name string) (bool, error)
	// DeviceExists reports whether the path is present and is a character
	// device.
	DeviceExists(ctx context.Context, path string) (bool, error)
	// OpenKVM opens the KVM device at path and creates an empty VM through
	// it. An open failure carries its errno (fs.ErrNotExist, ENODEV/ENXIO,
	// EACCES/EPERM).
	OpenKVM(ctx context.Context, path string) error
	// VirtualizationExtensions reports whether the CPU advertises hardware
	// virtualization (vmx or svm).
	VirtualizationExtensions(ctx context.Context) (bool, error)
	// ClockSynchronized reports whether the kernel considers the system
	// clock synchronized to a time source.
	ClockSynchronized(ctx context.Context) (bool, error)
	// DefaultRouteInterfaces returns every interface carrying an up IPv4 or
	// IPv6 default route, empty when the host has none.
	DefaultRouteInterfaces(ctx context.Context) ([]string, error)
	// InterfaceForAddress returns the interface holding an IP address, empty
	// when no single interface does.
	InterfaceForAddress(ctx context.Context, ip string) (string, error)
}

// Config carries the values the checks read, from config.toml.
type Config struct {
	// RunnerImage, QEMUImage, FRRImage and OpenPLCImage are the runtime
	// image tags checked for presence.
	RunnerImage  string
	QEMUImage    string
	FRRImage     string
	OpenPLCImage string
	// APIAddress is the control plane's listen address (host:port); the
	// interface holding its host cannot be lent to a hardware node.
	APIAddress string
	// ScenariosDir and VMDir are the directories checked for writability.
	ScenariosDir string
	VMDir        string
	// WirelessBinaries are the host executables a wifi scenario needs in PATH.
	WirelessBinaries []string
	// HwsimModule is the kernel module that provides the simulated radios.
	HwsimModule string
	// NetworkModules are the kernel modules every scenario's links need,
	// CANModules those a CAN scenario needs, and KVMModules the vendor KVM
	// modules, one of which a vm node needs.
	NetworkModules []string
	CANModules     []string
	KVMModules     []string
	// HardwarePorts and HardwareDevices are the host's hardware inventory,
	// keyed by the logical name a scenario refers to; both may be empty.
	HardwarePorts   map[string]string
	HardwareDevices map[string]string
	// MinFreeBytes is the free space on the scenarios' filesystem below which
	// the disk_space check warns.
	MinFreeBytes uint64
}

// Service runs the registered host-readiness checks.
type Service struct {
	cfg    Config
	docker DockerProbe
	host   HostProbe
	checks []check
}

// check is one registered diagnostic: the fixed fields of its Result and the
// function that decides the rest.
type check struct {
	id    string
	label string
	group Group
	scope string
	run   func(ctx context.Context) outcome
}

// outcome is what a check decides: its level, detail and remedy, and the
// disk figures when the check read them.
type outcome struct {
	status  Status
	detail  string
	fixHint string
	disk    *DiskFigures
}

// result runs c and returns its Result.
func (c check) result(ctx context.Context) Result {
	o := c.run(ctx)
	return Result{ID: c.id, Label: c.label, Status: o.status, Detail: o.detail, FixHint: o.fixHint, Group: c.group, Scope: c.scope, Disk: o.disk}
}

// New builds a Service over the given configuration and probes, with the
// checks in the fixed order RunAll reports them.
func New(cfg Config, docker DockerProbe, host HostProbe) *Service {
	s := &Service{cfg: cfg, docker: docker, host: host}
	s.checks = []check{
		{id: "docker", label: "Docker daemon", group: GroupCore, run: s.checkDocker},
		{id: "net_admin", label: "Host network privilege", group: GroupCore, run: s.checkNetAdmin},
		{id: "storage", label: "Scenario storage", group: GroupCore, run: s.checkStorage},
		{id: "disk_space", label: "Free disk space", group: GroupCore, run: s.checkDiskSpace},
		{id: "home_path", label: "Home path mapping", group: GroupCore, run: s.checkHomePath},
		{id: "network_modules", label: "Network kernel modules", group: GroupCore, run: s.checkNetworkModules},
		{id: "clock", label: "Clock synchronization", group: GroupCore, run: s.checkClock},
		{id: "kvm", label: "Virtualization (" + deployment.KVMDevice + ", " + deployment.TunDevice + ")", group: GroupCapabilities, scope: "vm nodes", run: s.checkKVM},
		{id: "can", label: "CAN stack", group: GroupCapabilities, scope: "can scenarios", run: s.checkCAN},
		{id: "wireless", label: "Wireless stack", group: GroupCapabilities, scope: "wifi scenarios", run: s.checkWireless},
		{id: "hardware", label: "Host hardware inventory", group: GroupCapabilities, scope: "hardware nodes", run: s.checkHardware},
		{id: "images", label: "Node runtime images", group: GroupImages, scope: "informational", run: s.checkImages},
	}
	return s
}

// RunAll runs every check concurrently and returns the results in
// registration order.
func (s *Service) RunAll(ctx context.Context) []Result {
	results := make([]Result, len(s.checks))
	var wg sync.WaitGroup
	for i, c := range s.checks {
		wg.Go(func() { results[i] = c.result(ctx) })
	}
	wg.Wait()
	return results
}

// RunOne runs a single check by id, reporting false when no such check exists.
func (s *Service) RunOne(ctx context.Context, id string) (Result, bool) {
	for _, c := range s.checks {
		if c.id == id {
			return c.result(ctx), true
		}
	}
	return Result{}, false
}

// checkDocker verifies the Docker daemon is reachable, telling a permission
// problem from a stopped daemon, and refuses a rootless or userns-remapped one.
func (s *Service) checkDocker(ctx context.Context) outcome {
	if err := s.docker.Ping(ctx); err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "permission denied") {
			return outcome{status: StatusError, detail: "Permission denied on the Docker socket",
				fixHint: "sudo usermod -aG docker $USER\nnewgrp docker   # or log out and back in"}
		}
		return outcome{status: StatusError, detail: "Docker daemon not reachable", fixHint: "sudo systemctl start docker\nsudo systemctl enable docker"}
	}

	// Read the version and the isolation mode the daemon runs in
	version, options, err := s.docker.ServerInfo(ctx)
	if err != nil {
		return outcome{status: StatusWarning,
			detail:  "Docker daemon reachable, but its version and isolation mode could not be read (" + err.Error() + "), so the rootless and userns checks did not run",
			fixHint: "Run `docker info` to see why the daemon does not answer"}
	}
	if version == "" {
		version = "unknown"
	}
	switch {
	case hasSecurityOption(options, "rootless"):
		return outcome{status: StatusError,
			detail:  "Docker " + version + " runs rootless: its container networks live in rootlesskit's namespace, which the backend does not wire",
			fixHint: "Point DOCKER_HOST at the system daemon (unix:///var/run/docker.sock):\nsudo systemctl enable --now docker"}
	case hasSecurityOption(options, "userns"):
		return outcome{status: StatusWarning,
			detail:  "Docker " + version + " remaps user namespaces: a container's root is not the host's, so vm nodes cannot open /dev/kvm and bind-mounted scenario files are not owned by it",
			fixHint: "Remove \"userns-remap\" from /etc/docker/daemon.json and restart Docker;\na node can still opt in with userns_mode"}
	default:
		return outcome{status: StatusOK, detail: "Docker " + version + ", daemon reachable"}
	}
}

// hasSecurityOption reports whether the daemon's security options name the
// given one ("name=rootless" for "rootless").
func hasSecurityOption(options []string, name string) bool {
	for _, option := range options {
		for field := range strings.SplitSeq(option, ",") {
			if field == "name="+name {
				return true
			}
		}
	}
	return false
}

// capability is one Linux capability a check requires, with the operation
// it enables, so a missing one is reported by what it blocks.
type capability struct {
	bit  int
	name string
	need string
}

// linkCapabilities are the capabilities the backend must hold effective to
// wire and capture any scenario's links.
var linkCapabilities = []capability{
	{bit: unix.CAP_NET_ADMIN, name: "CAP_NET_ADMIN", need: "veth pairs and nftables rules"},
	{bit: unix.CAP_SYS_PTRACE, name: "CAP_SYS_PTRACE", need: "opening a node's /proc/<pid>/ns/net"},
	{bit: unix.CAP_SYS_ADMIN, name: "CAP_SYS_ADMIN", need: "setns into a node's namespace"},
	{bit: unix.CAP_NET_RAW, name: "CAP_NET_RAW", need: "the observer's link captures"},
}

// daemonCapabilities are the capabilities the backend must hold permitted to
// raise them into the ambient set of the wireless daemons it starts.
var daemonCapabilities = []capability{
	{bit: unix.CAP_NET_ADMIN, name: "CAP_NET_ADMIN", need: "configure the radio"},
	{bit: unix.CAP_NET_RAW, name: "CAP_NET_RAW", need: "the daemons' raw sockets"},
}

// moduleCapabilities is what the backend must hold permitted for modprobe to
// load the simulated-radio module.
var moduleCapabilities = []capability{
	{bit: unix.CAP_SYS_MODULE, name: "CAP_SYS_MODULE", need: "loading mac80211_hwsim"},
}

// moduleFixHint is the opt-in grant that lets a non-root backend load the
// simulated radios.
const moduleFixHint = "Add the opt-in grant, which lets the binary load any kernel module (or run the backend as root):\n" +
	"sudo setcap cap_net_admin,cap_net_raw,cap_sys_ptrace,cap_sys_admin,cap_sys_module+eip ./heracles\n" +
	"In Docker, start the control plane with 'bash scripts/docker-run.sh --wireless'."

// privilegeFixHint is the remedy for a capability the backend lacks: the file
// grant, and why a grant in place may still not reach the process.
const privilegeFixHint = "Grant the binary its capabilities (make build-backend reapplies them after every build):\n" +
	"sudo setcap cap_net_admin,cap_net_raw,cap_sys_ptrace,cap_sys_admin+eip ./heracles\n\n" +
	"If getcap already lists them, the kernel is ignoring the grant: the binary is on a nosuid or\n" +
	"virtiofs mount (for example /tmp, or /Users inside an OrbStack machine); build it elsewhere.\n" +
	"In Docker, start the control plane with scripts/docker-run.sh, which adds them to the container."

// missingCapabilities returns, in declaration order, the capabilities in want
// whose bit is not set in mask.
func missingCapabilities(mask uint64, want []capability) []capability {
	var missing []capability
	for _, c := range want {
		if mask&(1<<c.bit) == 0 {
			missing = append(missing, c)
		}
	}
	return missing
}

// describeCapabilities renders capabilities as "NAME (need), ...".
func describeCapabilities(caps []capability) string {
	parts := make([]string, len(caps))
	for i, c := range caps {
		parts[i] = fmt.Sprintf("%s (%s)", c.name, c.need)
	}
	return strings.Join(parts, ", ")
}

// checkNetAdmin verifies the backend process holds every link capability
// effective, as the kernel granted them to the running process.
func (s *Service) checkNetAdmin(ctx context.Context) outcome {
	effective, _, err := s.host.Capabilities(ctx)
	if err != nil {
		return outcome{status: StatusError, detail: fmt.Sprintf("Could not read process capabilities: %v", err)}
	}
	if missing := missingCapabilities(effective, linkCapabilities); len(missing) > 0 {
		return outcome{status: StatusError, detail: "Missing " + describeCapabilities(missing) + ": scenario links cannot be wired or captured", fixHint: privilegeFixHint}
	}
	return outcome{status: StatusOK, detail: "CAP_NET_ADMIN, CAP_SYS_PTRACE, CAP_SYS_ADMIN and CAP_NET_RAW effective: veth, node namespaces, nftables and link captures available"}
}

// checkStorage verifies the scenario and VM directories exist and are
// writable, creating them when missing.
func (s *Service) checkStorage(ctx context.Context) outcome {
	var failed []string
	for _, dir := range []string{s.cfg.ScenariosDir, s.cfg.VMDir} {
		if err := s.host.EnsureWritable(ctx, dir); err != nil {
			failed = append(failed, fmt.Sprintf("%s (%v)", dir, err))
		}
	}
	if len(failed) > 0 {
		return outcome{status: StatusError, detail: "Not writable: " + strings.Join(failed, "; "),
			fixHint: fmt.Sprintf("sudo chown -R $USER:$USER %s %s", s.cfg.ScenariosDir, s.cfg.VMDir)}
	}
	return outcome{status: StatusOK, detail: fmt.Sprintf("%s and %s exist and are writable", s.cfg.ScenariosDir, s.cfg.VMDir)}
}

// checkDiskSpace warns when the filesystem holding the scenarios has less
// than MinFreeBytes left, or when its free space cannot be read. A readable
// filesystem's outcome carries its figures.
func (s *Service) checkDiskSpace(ctx context.Context) outcome {
	dir := s.cfg.ScenariosDir
	total, free, err := s.host.DiskUsage(ctx, dir)
	if err != nil {
		return outcome{status: StatusWarning, detail: fmt.Sprintf("Could not read the free space of %s: %v", dir, err)}
	}
	// A filesystem never reports more free than total; saturate anyway
	disk := &DiskFigures{Used: total - min(free, total), Total: total, Threshold: s.cfg.MinFreeBytes}
	if free < s.cfg.MinFreeBytes {
		return outcome{status: StatusWarning,
			detail:  fmt.Sprintf("%s has %s free, below the %s observed runs may need", dir, formatBytes(free), formatBytes(s.cfg.MinFreeBytes)),
			fixHint: "Delete old observed runs, or free space on that filesystem", disk: disk}
	}
	return outcome{status: StatusOK, detail: fmt.Sprintf("%s has %s free", dir, formatBytes(free)), disk: disk}
}

// formatBytes renders n in the largest binary unit that keeps it at least 1.
func formatBytes(n uint64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := uint64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

// checkHomePath verifies, when the backend runs in a container, that the
// scenario and VM directories are mounted at the same path the Docker daemon
// sees, since node bind sources under them are resolved by the daemon.
func (s *Service) checkHomePath(ctx context.Context) outcome {
	mounts, inContainer, err := s.docker.SelfMounts(ctx)
	switch {
	case err != nil:
		return outcome{status: StatusWarning, detail: fmt.Sprintf("Could not inspect this container's mounts: %v", err)}
	case !inContainer:
		return outcome{status: StatusOK, detail: "Running on the host: container and daemon paths coincide"}
	}

	// Check each directory against the mount that covers it
	var bad []string
	for _, dir := range []string{s.cfg.ScenariosDir, s.cfg.VMDir} {
		if problem := homePathProblem(dir, mounts); problem != "" {
			bad = append(bad, problem)
		}
	}
	if len(bad) > 0 {
		return outcome{status: StatusError, detail: strings.Join(bad, "; "),
			fixHint: "Mount the data directory at the same path on the host and in the container:\n" +
				"-e HERACLES_HOME=$HOME/.heracles -v $HOME/.heracles:$HOME/.heracles"}
	}
	return outcome{status: StatusOK, detail: fmt.Sprintf("%s and %s are mounted at the same path the Docker daemon sees", s.cfg.ScenariosDir, s.cfg.VMDir)}
}

// homePathProblem returns why dir is not seen by the daemon at its own path,
// or "" when its longest covering mount destination maps to an identical
// source.
func homePathProblem(dir string, mounts map[string]string) string {
	best, found := "", false
	for dest := range mounts {
		if dir != dest && !strings.HasPrefix(dir, strings.TrimSuffix(dest, "/")+"/") {
			continue
		}
		if !found || len(dest) > len(best) {
			best, found = dest, true
		}
	}
	switch {
	case !found:
		return dir + " is not on a mount (it lives in the container's own filesystem)"
	case mounts[best] != best:
		return fmt.Sprintf("%s is mounted from %s on the host, not at the same path", best, mounts[best])
	}
	return ""
}

// checkNetworkModules verifies the kernel has, or can load, every module the
// links need: a missing one is an error, an unreadable module tree a warning.
func (s *Service) checkNetworkModules(ctx context.Context) outcome {
	missing, unreadable := s.missingModules(ctx, s.cfg.NetworkModules)
	switch {
	case len(missing) > 0:
		return outcome{status: StatusError,
			detail:  "Not available in the running kernel: " + strings.Join(missing, ", ") + ". Scenario links cannot be built",
			fixHint: "Install the running kernel's extra modules (linux-modules-extra-$(uname -r) on Ubuntu),\nor rebuild a custom kernel with them enabled"}
	case len(unreadable) > 0:
		return outcome{status: StatusWarning, detail: "Could not check: " + strings.Join(unreadable, "; "),
			fixHint: "In Docker, mount the host's module tree into the control plane: -v /lib/modules:/lib/modules:ro"}
	default:
		return outcome{status: StatusOK, detail: strings.Join(s.cfg.NetworkModules, ", ") + " available"}
	}
}

// missingModules splits names into the modules the kernel definitely lacks
// and those it could not check, each with its probe error.
func (s *Service) missingModules(ctx context.Context, names []string) (missing, unreadable []string) {
	for _, name := range names {
		switch available, err := s.host.ModuleAvailable(ctx, name); {
		case err != nil:
			unreadable = append(unreadable, fmt.Sprintf("%s (%v)", name, err))
		case !available:
			missing = append(missing, name)
		}
	}
	return missing, unreadable
}

// checkClock warns when the kernel does not consider the system clock
// synchronized, or its state cannot be read.
func (s *Service) checkClock(ctx context.Context) outcome {
	switch synced, err := s.host.ClockSynchronized(ctx); {
	case err != nil:
		return outcome{status: StatusWarning, detail: fmt.Sprintf("Could not read the clock state: %v", err)}
	case !synced:
		return outcome{status: StatusWarning, detail: "System clock not synchronized: the wall-clock timestamps of observed runs may drift",
			fixHint: "sudo timedatectl set-ntp true\ntimedatectl status   # wait for 'System clock synchronized: yes'"}
	default:
		return outcome{status: StatusOK, detail: "System clock synchronized"}
	}
}

// kvmFixHint is the remedy for a host that cannot run vm nodes' KVM.
const kvmFixHint = "Enable hardware virtualization (VT-x/AMD-V in the BIOS, or nested virtualization in the\n" +
	"hypervisor: nestedVirtualization=true under [wsl2] in .wslconfig on WSL2) and load kvm_intel\n" +
	"or kvm_amd ('sudo modprobe kvm_intel' or 'sudo modprobe kvm_amd').\n" +
	"In Docker, start the control plane with 'bash scripts/docker-run.sh --vms'."

// tunFixHint is the remedy for a host without the tun device.
const tunFixHint = "Load the tun module: sudo modprobe tun"

// checkKVM verifies vm nodes' host prerequisites: a working KVM behind
// deployment.KVMDevice and the deployment.TunDevice device. Every problem is
// a warning, since only vm nodes need them.
func (s *Service) checkKVM(ctx context.Context) outcome {
	kvmOK, kvmDetail := s.kvmUsable(ctx)
	tunOK, tunDetail := s.tunPresent(ctx)
	var problems, hints []string
	if !kvmOK {
		problems, hints = append(problems, kvmDetail), append(hints, kvmFixHint)
	}
	if !tunOK {
		problems, hints = append(problems, tunDetail), append(hints, tunFixHint)
	}
	if len(problems) > 0 {
		return outcome{status: StatusWarning, detail: strings.Join(problems, "; ") + ", so vm nodes cannot start", fixHint: strings.Join(hints, "\n\n")}
	}
	return outcome{status: StatusOK, detail: kvmDetail + "; " + tunDetail + ". QEMU runs in the qemu-runner image"}
}

// KVMUsable reports whether vm nodes will find a working KVM, as the kvm
// check establishes it; the tun device, which that check also wants, is
// not part of the answer.
func (s *Service) KVMUsable(ctx context.Context) bool {
	usable, _ := s.kvmUsable(ctx)
	return usable
}

// kvmUsable reports whether vm nodes will find a working KVM, with the
// detail of how that was established or why not.
func (s *Service) kvmUsable(ctx context.Context) (bool, string) {
	dev := deployment.KVMDevice
	switch err := s.host.OpenKVM(ctx, dev); {
	case err == nil:
		return true, dev + " usable (test VM created)"
	case errors.Is(err, fs.ErrNotExist):
		return false, dev + " not present"
	case errors.Is(err, unix.ENODEV), errors.Is(err, unix.ENXIO):
		return false, dev + " present but no hypervisor behind it (" + s.cpuVirtualization(ctx) + ")"
	case errors.Is(err, unix.EACCES), errors.Is(err, unix.EPERM):
		logging.FromContext(ctx, nil).Debug("kvm device not openable, judging it from cpu flags and modules", "device", dev, "err", err)
		return s.kvmUsableUnopened(ctx)
	default:
		return false, fmt.Sprintf("%s not usable: %v", dev, err)
	}
}

// kvmUsableUnopened judges KVM when this process may not open the device:
// the CPU must expose virtualization and a vendor module be available.
func (s *Service) kvmUsableUnopened(ctx context.Context) (bool, string) {
	dev := deployment.KVMDevice
	switch virt, err := s.host.VirtualizationExtensions(ctx); {
	case err != nil:
		return false, fmt.Sprintf("%s present but not openable by this process, and the CPU flags unreadable (%v)", dev, err)
	case !virt:
		// Some hypervisors (WSL2) hide the flags while nesting works, so the device's group is the real gap.
		return false, dev + " present but not openable by this process (it is not in the device's group), and the CPU flags show no VT-x/AMD-V"
	}
	missing, unreadable := s.missingModules(ctx, s.cfg.KVMModules)
	switch {
	case len(missing)+len(unreadable) < len(s.cfg.KVMModules):
		return true, dev + " present, the CPU exposes VT-x/AMD-V and a KVM module is available (not opened: this process is not in its group)"
	case len(unreadable) > 0:
		return false, dev + " present and the CPU exposes VT-x/AMD-V, but could not check the KVM modules: " + strings.Join(unreadable, "; ")
	default:
		return false, dev + " present and the CPU exposes VT-x/AMD-V, but none of " + strings.Join(s.cfg.KVMModules, ", ") + " is available"
	}
}

// cpuVirtualization describes whether the CPU exposes hardware
// virtualization, the usual reason a present KVM device has no hypervisor.
func (s *Service) cpuVirtualization(ctx context.Context) string {
	switch virt, err := s.host.VirtualizationExtensions(ctx); {
	case err != nil:
		return fmt.Sprintf("CPU flags unreadable: %v", err)
	case virt:
		return "the CPU exposes VT-x/AMD-V but no KVM module is loaded"
	default:
		return "the CPU exposes no VT-x/AMD-V: nested virtualization off?"
	}
}

// tunPresent reports whether the tun device vm nodes need is there.
func (s *Service) tunPresent(ctx context.Context) (bool, string) {
	switch present, err := s.host.DeviceExists(ctx, deployment.TunDevice); {
	case err != nil:
		return false, fmt.Sprintf("could not check %s (%v)", deployment.TunDevice, err)
	case !present:
		return false, deployment.TunDevice + " not present"
	default:
		return true, deployment.TunDevice + " present"
	}
}

// checkCAN warns when the kernel lacks, or cannot report, a module a CAN
// scenario needs.
func (s *Service) checkCAN(ctx context.Context) outcome {
	missing, unreadable := s.missingModules(ctx, s.cfg.CANModules)
	var problems []string
	if len(missing) > 0 {
		problems = append(problems, "not available in the running kernel: "+strings.Join(missing, ", "))
	}
	if len(unreadable) > 0 {
		problems = append(problems, "could not check: "+strings.Join(unreadable, "; "))
	}
	if len(problems) > 0 {
		return outcome{status: StatusWarning, detail: strings.Join(problems, "; "), fixHint: "sudo modprobe vcan can_raw; install can-utils (on Debian or Ubuntu: sudo apt-get install can-utils)"}
	}
	return outcome{status: StatusOK, detail: strings.Join(s.cfg.CANModules, ", ") + " available"}
}

// checkWireless warns when a wifi scenario could not run: the simulated-radio
// module unavailable, a wireless binary missing from PATH, or a capability
// the wireless daemons or modprobe need not permitted.
func (s *Service) checkWireless(ctx context.Context) outcome {
	problems := s.hwsimProblems(ctx)
	if missing := s.missingBinaries(ctx, s.cfg.WirelessBinaries); len(missing) > 0 {
		problems = append(problems, "missing binaries: "+strings.Join(missing, ", "))
	}
	capProblems, capHints := s.wirelessCapabilityProblems(ctx)
	problems = append(problems, capProblems...)
	if len(problems) > 0 {
		hints := append([]string{"Use a kernel that ships mac80211_hwsim (on Ubuntu: linux-modules-extra-$(uname -r)) and install hostapd, wpasupplicant and iw (on Debian or Ubuntu: sudo apt-get install hostapd wpasupplicant iw)"}, capHints...)
		return outcome{status: StatusWarning, detail: strings.Join(problems, "; "), fixHint: strings.Join(hints, "\n\n")}
	}
	return outcome{status: StatusOK, detail: fmt.Sprintf("%s available; %s present", s.cfg.HwsimModule, strings.Join(s.cfg.WirelessBinaries, ", "))}
}

// hwsimProblems reports why the simulated-radio module is not available to
// the running kernel, empty when it is.
func (s *Service) hwsimProblems(ctx context.Context) []string {
	switch available, err := s.host.ModuleAvailable(ctx, s.cfg.HwsimModule); {
	case err != nil:
		return []string{fmt.Sprintf("could not check %s (%v)", s.cfg.HwsimModule, err)}
	case !available:
		return []string{s.cfg.HwsimModule + " not available in the running kernel"}
	default:
		return nil
	}
}

// missingBinaries returns, in order, the names not found in PATH.
func (s *Service) missingBinaries(ctx context.Context, names []string) []string {
	var missing []string
	for _, name := range names {
		if _, ok := s.host.LookPath(ctx, name); !ok {
			missing = append(missing, name)
		}
	}
	return missing
}

// wirelessCapabilityProblems reports which capabilities the wireless daemons
// and modprobe need are not permitted, with the remedy for each.
func (s *Service) wirelessCapabilityProblems(ctx context.Context) (problems, hints []string) {
	_, permitted, err := s.host.Capabilities(ctx)
	if err != nil {
		return []string{fmt.Sprintf("could not read process capabilities (%v)", err)}, nil
	}
	if lacking := missingCapabilities(permitted, daemonCapabilities); len(lacking) > 0 {
		problems = append(problems, "hostapd/wpa_supplicant cannot be started: not permitted "+describeCapabilities(lacking))
		hints = append(hints, privilegeFixHint)
	}
	if lacking := missingCapabilities(permitted, moduleCapabilities); len(lacking) > 0 {
		problems = append(problems, s.cfg.HwsimModule+" cannot be loaded by this process: not permitted "+describeCapabilities(lacking))
		hints = append(hints, moduleFixHint)
	}
	return problems, hints
}

// lendingGuards are the host interfaces a hardware node may never take, each
// with the error that kept it unread.
type lendingGuards struct {
	defaultRoutes   []string
	routeErr        error
	controlPlane    string
	controlPlaneErr error
}

// reservedReason returns why port must stay with the host, or "".
func (g lendingGuards) reservedReason(port string) string {
	switch {
	case g.routeErr == nil && slices.Contains(g.defaultRoutes, port):
		return "carries the default route"
	case g.controlPlaneErr == nil && g.controlPlane != "" && port == g.controlPlane:
		return "holds the control plane's address"
	}
	return ""
}

// problems reports each guard that could not be read, and so did not run.
func (g lendingGuards) problems() []string {
	var out []string
	if g.routeErr != nil {
		out = append(out, fmt.Sprintf("could not read the host's default route (%v), so a declared port carrying it was not caught", g.routeErr))
	}
	if g.controlPlaneErr != nil {
		out = append(out, fmt.Sprintf("could not resolve the control plane's interface (%v), so a declared port holding it was not caught", g.controlPlaneErr))
	}
	return out
}

// inventoryReport sorts declared hardware entries by what is wrong with them.
type inventoryReport struct {
	reserved   []string
	missing    []string
	unreadable []string
}

// problems reports the absent and unreadable entries.
func (r inventoryReport) problems() []string {
	var out []string
	if len(r.missing) > 0 {
		out = append(out, "declared but not found on this host: "+strings.Join(r.missing, ", "))
	}
	if len(r.unreadable) > 0 {
		out = append(out, "could not check: "+strings.Join(r.unreadable, "; "))
	}
	return out
}

// checkHardware verifies the declared hardware inventory is present and
// lendable: a port the host cannot give up is an error, an absent or
// unreadable entry, or a guard that could not run, a warning.
func (s *Service) checkHardware(ctx context.Context) outcome {
	if len(s.cfg.HardwarePorts) == 0 && len(s.cfg.HardwareDevices) == 0 {
		return outcome{status: StatusInfo, detail: "No host ports or devices declared: scenarios stay fully emulated"}
	}

	// Read the guards once, then sort every declared entry
	guards := s.readLendingGuards(ctx)
	var report inventoryReport
	s.reportPorts(ctx, guards, &report)
	s.reportDevices(ctx, &report)

	// A port the host cannot give up outranks every other problem
	if len(report.reserved) > 0 {
		return outcome{status: StatusError, detail: "Reserved to the host, cannot be attached: " + strings.Join(report.reserved, ", "),
			fixHint: "Point [hardware.ports] at a spare port; check which ones are in use:\nip route show default\nip -brief address"}
	}
	if problems := slices.Concat(guards.problems(), report.problems()); len(problems) > 0 {
		return outcome{status: StatusWarning, detail: strings.Join(problems, "; "),
			fixHint: "ip -brief link show      # available network ports\niw phy | grep Wiphy     # available radios\nls -l /dev/tty*         # available serial devices"}
	}
	return outcome{status: StatusOK, detail: fmt.Sprintf("%d port(s) and %d device(s) declared and present", len(s.cfg.HardwarePorts), len(s.cfg.HardwareDevices))}
}

// readLendingGuards reads the host's default-route interfaces and the
// interface holding the control plane's address.
func (s *Service) readLendingGuards(ctx context.Context) lendingGuards {
	var g lendingGuards
	g.defaultRoutes, g.routeErr = s.host.DefaultRouteInterfaces(ctx)
	g.controlPlane, g.controlPlaneErr = s.controlPlaneIface(ctx)
	return g
}

// controlPlaneIface returns the interface holding the control plane's
// address, "" when the address is malformed or names no single interface.
func (s *Service) controlPlaneIface(ctx context.Context) (string, error) {
	host, _, err := net.SplitHostPort(s.cfg.APIAddress)
	if err != nil {
		return "", nil
	}
	return s.host.InterfaceForAddress(ctx, host)
}

// reportPorts sorts each declared port, in name order, as reserved to the
// host, missing, or unreadable.
func (s *Service) reportPorts(ctx context.Context, guards lendingGuards, report *inventoryReport) {
	for _, name := range slices.Sorted(maps.Keys(s.cfg.HardwarePorts)) {
		port := s.cfg.HardwarePorts[name]
		entry := fmt.Sprintf("%s (%s)", name, port)
		if reason := guards.reservedReason(port); reason != "" {
			report.reserved = append(report.reserved, entry+" "+reason)
			continue
		}
		switch exists, err := s.portExists(ctx, port); {
		case err != nil:
			report.unreadable = append(report.unreadable, fmt.Sprintf("%s: %v", entry, err))
		case !exists:
			report.missing = append(report.missing, entry)
		}
	}
}

// reportDevices sorts each declared device, in name order, as missing or
// unreadable.
func (s *Service) reportDevices(ctx context.Context, report *inventoryReport) {
	for _, name := range slices.Sorted(maps.Keys(s.cfg.HardwareDevices)) {
		path := s.cfg.HardwareDevices[name]
		entry := fmt.Sprintf("%s (%s)", name, path)
		switch exists, err := s.host.DeviceExists(ctx, path); {
		case err != nil:
			report.unreadable = append(report.unreadable, fmt.Sprintf("%s: %v", entry, err))
		case !exists:
			report.missing = append(report.missing, entry)
		}
	}
}

// portExists reports whether a declared port is a network interface or a
// radio on this host; an interface probe failure is returned as is.
func (s *Service) portExists(ctx context.Context, port string) (bool, error) {
	if exists, err := s.host.InterfaceExists(ctx, port); err != nil || exists {
		return exists, err
	}
	return s.host.RadioExists(ctx, port)
}

// checkImages reports which runtime images are built locally. Absence is
// informational, since the deployer builds them on deploy; an image that
// cannot be inspected is an error.
func (s *Service) checkImages(ctx context.Context) outcome {
	var present, absent, unreadable []string
	for _, ref := range []string{s.cfg.RunnerImage, s.cfg.QEMUImage, s.cfg.FRRImage, s.cfg.OpenPLCImage} {
		switch exists, err := s.docker.ImageExists(ctx, ref); {
		case err != nil:
			unreadable = append(unreadable, fmt.Sprintf("%s: %v", ref, err))
		case exists:
			present = append(present, ref)
		default:
			absent = append(absent, ref)
		}
	}
	switch {
	case len(unreadable) > 0:
		return outcome{status: StatusError, detail: "could not check: " + strings.Join(unreadable, "; ")}
	case len(absent) == 0:
		return outcome{status: StatusInfo, detail: strings.Join(present, ", ") + " present"}
	case len(present) == 0:
		return outcome{status: StatusInfo, detail: strings.Join(absent, ", ") + " absent, built on next deploy"}
	default:
		return outcome{status: StatusInfo, detail: strings.Join(present, ", ") + " present; " + strings.Join(absent, ", ") + " absent, built on next deploy"}
	}
}
