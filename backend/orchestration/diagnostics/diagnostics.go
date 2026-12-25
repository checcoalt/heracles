// Package diagnostics runs the host-readiness checks: whether this host can
// run Heracles scenarios, and which node kinds it can run. Each check reads
// the host through the DockerProbe, DeviceProbe and HostProbe ports, changes
// nothing on it, and returns a Result.
package diagnostics

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"heracles/backend/domain/deployment"
	"heracles/backend/domain/medium/hardware"

	"golang.org/x/sys/unix"
)

// Status is the outcome level of a single diagnostic check. It alone says
// what the outcome blocks, together with the check's scope.
type Status string

const (
	// StatusOK marks a satisfied prerequisite.
	StatusOK Status = "ok"
	// StatusInfo marks an observation that blocks nothing, such as a fact the
	// check could not verify.
	StatusInfo Status = "info"
	// StatusWarning marks something wrong that leaves scenarios deployable,
	// except those the check's scope names.
	StatusWarning Status = "warning"
	// StatusError marks a prerequisite without which no scenario deploys; it
	// also stops the startup.
	StatusError Status = "error"
)

// Result is the outcome of one diagnostic check.
type Result struct {
	// ID is the check's stable identifier.
	ID string
	// Label is the human-readable check name.
	Label string
	// Status is the outcome level.
	Status Status
	// Detail is a short, human-readable explanation of the outcome.
	Detail string
	// FixHint says how to fix it, empty when nothing needs fixing.
	FixHint string
	// Scope names what needs the check ("vm nodes", "wifi scenarios"); empty
	// when every scenario does.
	Scope string
}

// DockerProbe is the slice of the Docker adapter the checks read.
type DockerProbe interface {
	// ServerInfo returns the daemon's version string and its security
	// options ("name=rootless", "name=userns", ...); it fails when the daemon
	// does not answer.
	ServerInfo(ctx context.Context) (version string, securityOptions []string, err error)
	// ImageExists reports whether an image with the given reference exists locally.
	ImageExists(ctx context.Context, ref string) (bool, error)
	// SelfMounts maps each mount destination of the container this process
	// runs in to its source on the daemon's side, and reports false for
	// inContainer when the process runs directly on the host.
	SelfMounts(ctx context.Context) (mounts map[string]string, inContainer bool, err error)
}

// DeviceProbe asks the Docker daemon, which opens the devices of the nodes,
// about a device of its host; deployment.DeviceProbe implements it.
type DeviceProbe interface {
	// Present returns why a container of image could not be given the device, or
	// nil, without opening it.
	Present(ctx context.Context, image, path string) error
	// Group returns the gid a node joins to open the device, without opening
	// it; it fails when the device is missing or owned by group 0.
	Group(ctx context.Context, image, path string) (string, error)
}

// HostProbe is the slice of host facts the checks read; the host adapter's
// Probe implements it.
type HostProbe interface {
	// Capabilities reports the process's effective and permitted capability
	// masks (bit n is capability n).
	Capabilities(ctx context.Context) (effective, permitted uint64, err error)
	// Writable returns why the process cannot write into the directory, a
	// missing one (fs.ErrNotExist) included, or nil.
	Writable(ctx context.Context, path string) error
	// DiskUsage reports the size of the filesystem holding path and the
	// bytes an unprivileged writer can still use on it.
	DiskUsage(ctx context.Context, path string) (total, free uint64, err error)
	// LookPath resolves an executable in PATH, reporting whether it was found.
	LookPath(ctx context.Context, name string) (string, bool)
	// ModuleAvailable reports whether the running kernel has the named module
	// or can load it; an error means it could not tell.
	ModuleAvailable(ctx context.Context, name string) (bool, error)
	// ModuleLoaded reports whether the running kernel holds the named module.
	ModuleLoaded(ctx context.Context, name string) bool
	// InterfaceExists reports whether the host has a network interface by
	// this name.
	InterfaceExists(ctx context.Context, name string) (bool, error)
	// RadioInterface returns the interface the 802.11 radio (a wiphy) by this
	// name carries, empty when it carries none; exists is false when the host
	// has no such radio.
	RadioInterface(ctx context.Context, name string) (iface string, exists bool, err error)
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
	// ScenariosDir and VMDir are the directories checked for writability; only
	// the first stops every scenario.
	ScenariosDir string
	VMDir        string
	// HwsimModule is the kernel module that provides the simulated radios.
	HwsimModule string
	// HardwarePorts and HardwareDevices are the host's hardware inventory,
	// keyed by the logical name a scenario refers to; both may be empty.
	HardwarePorts   map[string]string
	HardwareDevices map[string]string
	// MinFreeBytes is the free space on the scenarios' filesystem below which
	// the disk_space check warns.
	MinFreeBytes uint64
	// CheckTimeout bounds each check, so a daemon that does not answer is an
	// outcome of it.
	CheckTimeout time.Duration
}

// What the scenarios' networks run on, by the code that uses it.
var (
	// networkModules carry every scenario's links: veth pairs, bridges,
	// macvlans (VRRP, hardware ports), the observer's dummy taps and their
	// clsact/matchall/mirred mirroring, netem conditioning and nftables with
	// conntrack matches.
	networkModules = []string{"veth", "bridge", "macvlan", "dummy", "sch_netem", "sch_ingress", "cls_matchall", "act_mirred", "nf_tables", "nft_ct"}
	// canModules carry a CAN scenario's: the vcan links and the raw sockets of
	// the relay.
	canModules = []string{"vcan", "can_raw"}
	// wirelessBinaries are the programs that load, move and drive the radios.
	wirelessBinaries = []string{"iw", "hostapd", "wpa_supplicant", "modprobe"}
)

// Service runs the registered host-readiness checks.
type Service struct {
	cfg     Config
	docker  DockerProbe
	devices DeviceProbe
	host    HostProbe
	checks  []check
	// kvmMissing is the last verdict of the kvm check.
	kvmMissing atomic.Bool
}

// check is one registered diagnostic: the fixed fields of its Result and the
// function that decides the rest.
type check struct {
	id    string
	label string
	scope string
	run   func(ctx context.Context) outcome
}

// outcome is what a check decides: its level, detail and remedy.
type outcome struct {
	status  Status
	detail  string
	fixHint string
}

// problem is one thing a check found wrong, with its own remedy, if any.
type problem struct {
	text, fix string
}

// failed is the outcome of a check that found problems: every text, and each
// distinct remedy once.
func failed(status Status, problems []problem) outcome {
	var texts, fixes []string
	for _, p := range problems {
		texts = append(texts, p.text)
		if p.fix != "" && !slices.Contains(fixes, p.fix) {
			fixes = append(fixes, p.fix)
		}
	}
	return outcome{status: status, detail: strings.Join(texts, "; "), fixHint: strings.Join(fixes, "\n\n")}
}

// result runs c within timeout and returns its Result.
func (c check) result(ctx context.Context, timeout time.Duration) Result {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	o := c.run(ctx)
	return Result{ID: c.id, Label: c.label, Status: o.status, Detail: o.detail, FixHint: o.fixHint, Scope: c.scope}
}

// New builds a Service over the given configuration and probes, with the
// checks in the fixed order RunAll reports them.
func New(cfg Config, docker DockerProbe, devices DeviceProbe, host HostProbe) *Service {
	s := &Service{cfg: cfg, docker: docker, devices: devices, host: host}
	s.checks = []check{
		{id: "docker", label: "Docker daemon", run: s.checkDocker},
		{id: "net_admin", label: "Host network privilege", run: s.checkNetAdmin},
		{id: "storage", label: "Scenario storage", run: s.checkStorage},
		{id: "disk_space", label: "Free disk space", run: s.checkDiskSpace},
		{id: "home_path", label: "Home path mapping", run: s.checkHomePath},
		{id: "network_modules", label: "Network kernel modules", run: s.checkNetworkModules},
		{id: "clock", label: "Clock synchronization", run: s.checkClock},
		{id: "vm_storage", label: "VM image library", scope: "vm nodes", run: s.checkVMStorage},
		{id: "tun", label: "Guest networking (" + deployment.TunDevice + ")", scope: "vm nodes", run: s.checkTun},
		{id: "kvm", label: "Virtualization (" + deployment.KVMDevice + ")", scope: "KVM-accelerated vm nodes", run: s.checkKVM},
		{id: "can", label: "CAN stack", scope: "can scenarios", run: s.checkCAN},
		{id: "wireless", label: "Wireless stack", scope: "wifi scenarios", run: s.checkWireless},
		{id: "hardware", label: "Host hardware inventory", scope: "hardware nodes", run: s.checkHardware},
		{id: "images", label: "Node runtime images", run: s.checkImages},
	}
	return s
}

// RunAll runs every check concurrently, each within Config.CheckTimeout, and
// returns the results in registration order.
func (s *Service) RunAll(ctx context.Context) []Result {
	results := make([]Result, len(s.checks))
	var wg sync.WaitGroup
	for i, c := range s.checks {
		wg.Go(func() { results[i] = c.result(ctx, s.cfg.CheckTimeout) })
	}
	wg.Wait()
	return results
}

// KVMUsable reports whether vm nodes can run under KVM, as the last run of the
// kvm check that could tell found it; true before there is one. It probes
// nothing.
func (s *Service) KVMUsable() bool {
	return !s.kvmMissing.Load()
}

// checkDocker verifies the Docker daemon answers, telling a permission
// problem apart, and refuses a rootless or userns-remapped one.
func (s *Service) checkDocker(ctx context.Context) outcome {
	version, options, err := s.docker.ServerInfo(ctx)
	switch {
	case err != nil && strings.Contains(strings.ToLower(err.Error()), "permission denied"):
		return outcome{status: StatusError, detail: "Permission denied on the Docker socket",
			fixHint: "sudo usermod -aG docker $USER\nnewgrp docker   # or log out and back in\nThen restart Heracles from that shell."}
	case err != nil:
		return outcome{status: StatusError, detail: "The Docker daemon does not answer: " + err.Error(),
			fixHint: "sudo systemctl enable --now docker\ndocker info   # says why, when the daemon runs"}
	case hasSecurityOption(options, "rootless"):
		return outcome{status: StatusError,
			detail:  "Docker " + version + " runs rootless: its container networks live in rootlesskit's namespace, which the backend does not wire",
			fixHint: "Point DOCKER_HOST at the system daemon (unix:///var/run/docker.sock) and restart Heracles:\nsudo systemctl enable --now docker"}
	case hasSecurityOption(options, "userns"):
		return outcome{status: StatusWarning,
			detail:  "Docker " + version + " remaps user namespaces: a container's root is not the host's, so vm nodes cannot use /dev/kvm and bind-mounted scenario files are not owned by it",
			fixHint: "Remove \"userns-remap\" from /etc/docker/daemon.json and restart Docker;\na node can still opt in with userns_mode"}
	}
	return outcome{status: StatusOK, detail: "Docker " + version + ", daemon reachable"}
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
	{bit: unix.CAP_NET_RAW, name: "CAP_NET_RAW", need: "the observer's link captures"},
	{bit: unix.CAP_SYS_PTRACE, name: "CAP_SYS_PTRACE", need: "opening a node's /proc/<pid>/ns/net"},
	{bit: unix.CAP_SYS_ADMIN, name: "CAP_SYS_ADMIN", need: "setns into a node's namespace"},
}

// moduleCapability is what the backend must hold permitted for modprobe to
// load the simulated-radio module.
var moduleCapability = capability{bit: unix.CAP_SYS_MODULE, name: "CAP_SYS_MODULE", need: "loading mac80211_hwsim"}

// FileGrant is the capability set, in setcap's syntax, that a binary run
// without root needs.
var FileGrant = fileGrant(linkCapabilities)

// fileGrant renders caps in setcap's syntax.
func fileGrant(caps []capability) string {
	names := make([]string, len(caps))
	for i, c := range caps {
		names[i] = strings.ToLower(c.name)
	}
	return strings.Join(names, ",") + "+eip"
}

// moduleFixHint is the opt-in grant that lets a non-root backend load the
// simulated radios.
var moduleFixHint = "Add the opt-in grant, which lets the binary load any kernel module, and restart Heracles:\n" +
	"sudo setcap " + fileGrant(append(slices.Clone(linkCapabilities), moduleCapability)) + " ./heracles\n" +
	"In Docker, start the control plane with 'bash scripts/docker-run.sh --wireless'."

// privilegeFixHint is the remedy for a capability the backend lacks: the file
// grant, and why a grant in place may still not reach the process.
var privilegeFixHint = "Grant the binary its capabilities after every build, then start it again:\n" +
	"sudo setcap " + FileGrant + " ./heracles\n\n" +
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
	return outcome{status: StatusOK, detail: "Effective: " + describeCapabilities(linkCapabilities)}
}

// checkStorage verifies the scenarios directory exists and is writable.
func (s *Service) checkStorage(ctx context.Context) outcome {
	if problems := s.directoryProblems(ctx, s.cfg.ScenariosDir); len(problems) > 0 {
		return failed(StatusError, problems)
	}
	return outcome{status: StatusOK, detail: s.cfg.ScenariosDir + " exists and is writable"}
}

// checkVMStorage warns when the VM image library is missing, not writable or,
// in a container, not where the daemon looks for the images it mounts.
func (s *Service) checkVMStorage(ctx context.Context) outcome {
	problems := s.directoryProblems(ctx, s.cfg.VMDir)
	if len(problems) == 0 {
		problems, _ = s.mountProblems(ctx, s.cfg.VMDir)
	}
	if len(problems) > 0 {
		return failed(StatusWarning, problems)
	}
	return outcome{status: StatusOK, detail: s.cfg.VMDir + " exists and is writable"}
}

// directoryProblems reports why the process cannot store into dir, if it
// cannot.
func (s *Service) directoryProblems(ctx context.Context, dir string) []problem {
	switch err := s.host.Writable(ctx, dir); {
	case errors.Is(err, fs.ErrNotExist):
		return []problem{{dir + " does not exist", "Mount the disk that holds it, or create it: mkdir -p " + dir}}
	case err != nil:
		return []problem{{fmt.Sprintf("%s is not writable (%v)", dir, err), "sudo chown -R $USER:$USER " + dir}}
	}
	return nil
}

// checkDiskSpace warns when the filesystem holding the scenarios has less
// than MinFreeBytes left, or when its free space cannot be read.
func (s *Service) checkDiskSpace(ctx context.Context) outcome {
	dir := s.cfg.ScenariosDir
	_, free, err := s.host.DiskUsage(ctx, dir)
	switch {
	case err != nil:
		return outcome{status: StatusWarning, detail: fmt.Sprintf("Could not read the free space of %s: %v", dir, err)}
	case free < s.cfg.MinFreeBytes:
		return outcome{status: StatusWarning,
			detail:  fmt.Sprintf("%s has %s free, below the %s observed runs may need", dir, formatBytes(free), formatBytes(s.cfg.MinFreeBytes)),
			fixHint: "Delete old observed runs, or free space on that filesystem"}
	}
	return outcome{status: StatusOK, detail: fmt.Sprintf("%s has %s free", dir, formatBytes(free))}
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
// scenarios directory is mounted at the same path the Docker daemon sees, since
// node bind sources under it are resolved by the daemon.
func (s *Service) checkHomePath(ctx context.Context) outcome {
	switch problems, err := s.mountProblems(ctx, s.cfg.ScenariosDir); {
	case err != nil:
		return failed(StatusWarning, problems)
	case len(problems) > 0:
		return failed(StatusError, problems)
	}
	return outcome{status: StatusOK, detail: s.cfg.ScenariosDir + " has the same path here and for the Docker daemon"}
}

// mountProblems reports why the Docker daemon does not see dir at its own
// path, if it does not: only a container can hold it at another one. An error
// is a mount table that could not be read, which is the problem reported.
func (s *Service) mountProblems(ctx context.Context, dir string) ([]problem, error) {
	mounts, inContainer, err := s.docker.SelfMounts(ctx)
	if err != nil {
		return []problem{{text: fmt.Sprintf("could not tell whether the Docker daemon sees %s at the same path: %v", dir, err)}}, err
	}
	if !inContainer {
		return nil, nil
	}
	if why := homePathProblem(dir, mounts); why != "" {
		return []problem{{why, "Mount the data directory at the same path on the host and in the container:\n" +
			"-e HERACLES_HOME=$HOME/.heracles -v $HOME/.heracles:$HOME/.heracles"}}, nil
	}
	return nil, nil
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
	problems, missing := s.moduleProblems(ctx, networkModules)
	switch {
	case missing:
		return failed(StatusError, problems)
	case len(problems) > 0:
		return failed(StatusWarning, problems)
	}
	return outcome{status: StatusOK, detail: strings.Join(networkModules, ", ") + " available"}
}

// moduleProblems reports the modules of names the running kernel lacks and
// those it could not check; missing is true when it lacks any.
func (s *Service) moduleProblems(ctx context.Context, names []string) (problems []problem, missing bool) {
	var absent, unreadable []string
	for _, name := range names {
		switch available, err := s.host.ModuleAvailable(ctx, name); {
		case err != nil:
			unreadable = append(unreadable, fmt.Sprintf("%s (%v)", name, err))
		case !available:
			absent = append(absent, name)
		}
	}
	if len(absent) > 0 {
		problems = append(problems, problem{"not available in the running kernel: " + strings.Join(absent, ", "),
			"Install the running kernel's extra modules (on Ubuntu: sudo apt-get install linux-modules-extra-$(uname -r)),\nor rebuild a custom kernel with them enabled"})
	}
	if len(unreadable) > 0 {
		problems = append(problems, problem{"could not check: " + strings.Join(unreadable, "; "),
			"In Docker, mount the host's module tree into the control plane: -v /lib/modules:/lib/modules:ro"})
	}
	return problems, len(absent) > 0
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

// checkTun warns when no vm node could be given the tun device.
func (s *Service) checkTun(ctx context.Context) outcome {
	return s.checkVMDevice(ctx, deployment.TunDevice, "no vm node can start", "Load the tun module: sudo modprobe tun")
}

// checkKVM warns when no vm node could be given the KVM device, and keeps the
// verdict for KVMUsable.
func (s *Service) checkKVM(ctx context.Context) outcome {
	o := s.checkVMDevice(ctx, deployment.KVMDevice, "a vm node starts only with accel: emulated",
		"Enable hardware virtualization (VT-x/AMD-V in the BIOS, or nested virtualization in the\n"+
			"hypervisor: nestedVirtualization=true under [wsl2] in .wslconfig on WSL2) and load the module of\n"+
			"the CPU's vendor: sudo modprobe kvm_intel, or sudo modprobe kvm_amd")
	if o.status != StatusInfo {
		s.kvmMissing.Store(o.status == StatusWarning)
	}
	return o
}

// checkVMDevice looks for a device from a container of the image vm nodes run,
// since the Docker daemon hands it to them: one that is not there is a warning
// with its consequence. It is not opened. While the image is not built, or the
// daemon does not answer, the device is reported as not verified.
func (s *Service) checkVMDevice(ctx context.Context, device, consequence, fixHint string) outcome {
	if why := s.unverifiable(ctx, s.cfg.QEMUImage); why != "" {
		return outcome{status: StatusInfo, detail: device + " not verified: " + why}
	}
	err := s.devices.Present(ctx, s.cfg.QEMUImage, device)
	switch {
	case err != nil && ctx.Err() != nil:
		return outcome{status: StatusInfo, detail: fmt.Sprintf("%s not verified: %v", device, err)}
	case err != nil:
		return outcome{status: StatusWarning, detail: fmt.Sprintf("%s, so %s", err, consequence), fixHint: fixHint}
	}
	return outcome{status: StatusOK, detail: device + " is present where the Docker daemon runs"}
}

// unverifiable returns why no container of image can look at a device now, or
// "": the first deploy that needs the image builds it.
func (s *Service) unverifiable(ctx context.Context, image string) string {
	switch exists, err := s.docker.ImageExists(ctx, image); {
	case err != nil:
		return err.Error()
	case !exists:
		return "it is checked from a container of " + image + ", which the first deploy that needs it builds"
	}
	return ""
}

// checkCAN warns when the kernel lacks, or cannot report, a module a CAN
// scenario needs.
func (s *Service) checkCAN(ctx context.Context) outcome {
	if problems, _ := s.moduleProblems(ctx, canModules); len(problems) > 0 {
		return failed(StatusWarning, problems)
	}
	return outcome{status: StatusOK, detail: strings.Join(canModules, ", ") + " available"}
}

// checkWireless warns when a wifi scenario could not start: the simulated-radio
// module unavailable, not loadable by this process or already loaded, or a
// program missing from PATH.
func (s *Service) checkWireless(ctx context.Context) outcome {
	problems, _ := s.moduleProblems(ctx, []string{s.cfg.HwsimModule})
	if s.host.ModuleLoaded(ctx, s.cfg.HwsimModule) {
		problems = append(problems, problem{s.cfg.HwsimModule + " is loaded, and another wifi scenario cannot start until it is unloaded",
			"A running wifi scenario unloads it when it stops. If none runs: sudo modprobe -r " + s.cfg.HwsimModule})
	}
	if missing := s.missingBinaries(ctx); len(missing) > 0 {
		problems = append(problems, problem{"missing programs: " + strings.Join(missing, ", "),
			"On Debian or Ubuntu: sudo apt-get install iw hostapd wpasupplicant kmod"})
	}
	switch _, permitted, err := s.host.Capabilities(ctx); {
	case err != nil:
		problems = append(problems, problem{text: fmt.Sprintf("could not read process capabilities (%v)", err)})
	case permitted&(1<<moduleCapability.bit) == 0:
		problems = append(problems, problem{"not permitted: " + describeCapabilities([]capability{moduleCapability}), moduleFixHint})
	}
	if len(problems) > 0 {
		return failed(StatusWarning, problems)
	}
	return outcome{status: StatusOK, detail: fmt.Sprintf("%s available; %s present", s.cfg.HwsimModule, strings.Join(wirelessBinaries, ", "))}
}

// missingBinaries returns, in order, the wireless programs not found in PATH.
func (s *Service) missingBinaries(ctx context.Context) []string {
	var missing []string
	for _, name := range wirelessBinaries {
		if _, ok := s.host.LookPath(ctx, name); !ok {
			missing = append(missing, name)
		}
	}
	return missing
}

// checkHardware warns about each declared port and device a deploy would
// refuse: one the host keeps for itself, lacks or cannot tell about. The
// devices no container could look at are named as not verified, beside them.
func (s *Service) checkHardware(ctx context.Context) outcome {
	if len(s.cfg.HardwarePorts) == 0 && len(s.cfg.HardwareDevices) == 0 {
		return outcome{status: StatusInfo, detail: "No host ports or devices declared: scenarios stay fully emulated"}
	}
	devices, unverified := s.deviceProblems(ctx)
	problems := append(s.portProblems(ctx), devices...)
	switch {
	case len(problems) == 0 && unverified == "":
		return outcome{status: StatusOK, detail: fmt.Sprintf("%d port(s) and %d device(s) declared and present", len(s.cfg.HardwarePorts), len(s.cfg.HardwareDevices))}
	case len(problems) == 0:
		return outcome{status: StatusInfo, detail: fmt.Sprintf("%d port(s) declared and present; %s", len(s.cfg.HardwarePorts), unverified)}
	case unverified != "":
		problems = append(problems, problem{text: unverified})
	}
	return failed(StatusWarning, problems)
}

// portProblems reports, in name order, each declared port a deploy would
// refuse, by the rule the deploy applies (hardware.Reserved).
func (s *Service) portProblems(ctx context.Context) []problem {
	if len(s.cfg.HardwarePorts) == 0 {
		return nil
	}
	reserved, err := hardware.ReadReserved(ctx, s.host, s.cfg.APIAddress)
	if err != nil {
		return []problem{{text: fmt.Sprintf("could not tell which ports the host keeps (%v)", err)}}
	}
	var problems []problem
	for _, name := range slices.Sorted(maps.Keys(s.cfg.HardwarePorts)) {
		port := s.cfg.HardwarePorts[name]
		iface, exists, err := s.portInterface(ctx, port)
		reason := reserved.Reason(iface)
		switch {
		case err != nil:
			problems = append(problems, problem{text: fmt.Sprintf("could not check %s (%s): %v", name, port, err)})
		case !exists:
			problems = append(problems, problem{fmt.Sprintf("%s (%s) not found on this host", name, port),
				"ip -brief link show      # available network ports\niw phy | grep Wiphy     # available radios"})
		case reason != "":
			problems = append(problems, problem{fmt.Sprintf("%s (%s) %s and cannot be attached", name, port, reason),
				"Point [hardware.ports] at a spare port; check which ones are in use:\nip route show default\nip -brief address"})
		}
	}
	return problems
}

// portInterface returns the interface a declared port takes from the host:
// the port itself, or the one its radio carries, empty when it carries none.
func (s *Service) portInterface(ctx context.Context, port string) (iface string, exists bool, err error) {
	if exists, err := s.host.InterfaceExists(ctx, port); err != nil || exists {
		return port, exists, err
	}
	return s.host.RadioInterface(ctx, port)
}

// deviceProblems reports, in name order, each declared device a node could
// not be given, and in one text those that could not be looked at, empty when
// all could.
func (s *Service) deviceProblems(ctx context.Context) (problems []problem, unverified string) {
	names := slices.Sorted(maps.Keys(s.cfg.HardwareDevices))
	if len(names) == 0 {
		return nil, ""
	}
	if why := s.unverifiable(ctx, s.cfg.RunnerImage); why != "" {
		return nil, fmt.Sprintf("not verified: %s (%s)", strings.Join(names, ", "), why)
	}
	for i, name := range names {
		_, err := s.devices.Group(ctx, s.cfg.RunnerImage, s.cfg.HardwareDevices[name])
		if err != nil && ctx.Err() != nil {
			return problems, fmt.Sprintf("not verified: %s (%v)", strings.Join(names[i:], ", "), err)
		}
		if err != nil {
			problems = append(problems, problem{fmt.Sprintf("%s: %v", name, err), "ls -l /dev/tty*         # available serial devices, with their groups"})
		}
	}
	return problems, ""
}

// checkImages reports which runtime images are built locally. Absence is
// informational, since the deployer builds them on deploy; an image that
// cannot be inspected is a warning.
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
		return outcome{status: StatusWarning, detail: "could not check: " + strings.Join(unreadable, "; ")}
	case len(absent) == 0:
		return outcome{status: StatusInfo, detail: strings.Join(present, ", ") + " present"}
	case len(present) == 0:
		return outcome{status: StatusInfo, detail: strings.Join(absent, ", ") + " absent, built on next deploy"}
	default:
		return outcome{status: StatusInfo, detail: strings.Join(present, ", ") + " present; " + strings.Join(absent, ", ") + " absent, built on next deploy"}
	}
}
