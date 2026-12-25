package config

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Paths are the filesystem locations the backend operates on.
type Paths struct {
	// ScenariosDir is the root of every scenario (scenarios/<id>/{src,dist,var}).
	ScenariosDir string `toml:"scenarios_dir"`
	// NodeTypesDir is the read-only catalog of built-in node types
	// (<category>/<id>.yaml).
	NodeTypesDir string `toml:"node_types_dir"`
	// CustomNodeTypesDir is the writable directory of user-authored node types
	// (<id>.yaml), outside NodeTypesDir and listed with its types.
	CustomNodeTypesDir string `toml:"custom_node_types_dir"`
	// ProtocolTypesDir holds the protocol descriptors (<id>.yaml) a node's
	// protocol binding references by id, read at startup.
	ProtocolTypesDir string `toml:"protocol_types_dir"`
	// VMDir is the library of disk images a vm node's disk is mounted from.
	VMDir string `toml:"vm_dir"`
	// FrontendDistDir is the built frontend's static assets; empty serves
	// no site, only the API and the WebSockets.
	FrontendDistDir string `toml:"frontend_dist_dir"`
	// TutorialsDir is the read-only tutorial catalog: chapters and the
	// scenario templates they embed.
	TutorialsDir string `toml:"tutorials_dir"`
}

// validate checks every directory but FrontendDistDir is named, and that the
// custom node types are not inside the built-in catalog.
func (p Paths) validate() error {
	return cmp.Or(
		required("paths.scenarios_dir", p.ScenariosDir),
		required("paths.node_types_dir", p.NodeTypesDir),
		required("paths.custom_node_types_dir", p.CustomNodeTypesDir),
		required("paths.protocol_types_dir", p.ProtocolTypesDir),
		required("paths.vm_dir", p.VMDir),
		required("paths.tutorials_dir", p.TutorialsDir),
		p.customTypesOutside(),
	)
}

// customTypesOutside refuses a CustomNodeTypesDir that is NodeTypesDir or
// inside it. A relative path is read from the working directory.
func (p Paths) customTypesOutside() error {
	custom, customErr := filepath.Abs(p.CustomNodeTypesDir)
	catalog, catalogErr := filepath.Abs(p.NodeTypesDir)
	if err := cmp.Or(customErr, catalogErr); err != nil {
		return fmt.Errorf("config: paths.custom_node_types_dir: %w", err)
	}
	if rel, err := filepath.Rel(catalog, custom); err == nil && filepath.IsLocal(rel) {
		return fmt.Errorf("config: paths.custom_node_types_dir %q must be outside paths.node_types_dir %q", p.CustomNodeTypesDir, p.NodeTypesDir)
	}
	return nil
}

// Orchestration holds settings for running scenarios.
type Orchestration struct {
	// EventBufferSize is how many events a slow subscriber of a scenario's
	// event stream may fall behind before the oldest are dropped.
	EventBufferSize int `toml:"event_buffer_size"`
	// TeardownTimeout bounds the teardown of every running scenario at exit.
	TeardownTimeout time.Duration `toml:"teardown_timeout"`
	// EvidenceTimeout bounds the copy of a scenario's observed files out of
	// its containers at teardown.
	EvidenceTimeout time.Duration `toml:"evidence_timeout"`
	// SourceLockWarnAfter is how long an operation may wait for a scenario's
	// sources, or the node-type library, before a warning names the holder.
	SourceLockWarnAfter time.Duration `toml:"source_lock_warn_after"`
}

// validate checks every buffer and budget is positive.
func (o Orchestration) validate() error {
	return cmp.Or(
		positive("orchestration.event_buffer_size", o.EventBufferSize),
		positive("orchestration.teardown_timeout", o.TeardownTimeout),
		positive("orchestration.evidence_timeout", o.EvidenceTimeout),
		positive("orchestration.source_lock_warn_after", o.SourceLockWarnAfter),
	)
}

// Deployment holds settings for deploying a scenario's node containers.
type Deployment struct {
	// RunnerImage is the image of plant and controller nodes: the node runner.
	RunnerImage string `toml:"runner_image"`
	// RunnerContext is the directory RunnerImage is built from when the
	// daemon lacks it.
	RunnerContext string `toml:"runner_context"`
	// QEMUImage is the image of every vm node: the QEMU launcher.
	QEMUImage string `toml:"qemu_image"`
	// QEMUContext is the directory QEMUImage is built from when missing.
	QEMUContext string `toml:"qemu_context"`
	// FRRImage is the base image of routing network nodes: FRR built without
	// POSIX capabilities.
	FRRImage string `toml:"frr_image"`
	// FRRContext is the directory FRRImage is built from when missing.
	FRRContext string `toml:"frr_context"`
	// OpenPLCImage is the image of every openplc node: OpenPLC Runtime v4
	// with the Heracles bridge plugin. Always built, never pulled.
	OpenPLCImage string `toml:"openplc_image"`
	// OpenPLCContext is the build context of OpenPLCImage.
	OpenPLCContext string `toml:"openplc_context"`
	// OpenPLCDockerfile is OpenPLCImage's Dockerfile relative to
	// OpenPLCContext; empty means the context's own Dockerfile.
	OpenPLCDockerfile string `toml:"openplc_dockerfile"`
	// OpenPLCStep is how often an openplc node's bridge syncs the field bus,
	// unless the node sets its own step.
	OpenPLCStep time.Duration `toml:"openplc_step"`
	// OpenPLCCompileTimeout bounds one compile of an OpenPLC Editor project.
	OpenPLCCompileTimeout time.Duration `toml:"openplc_compile_timeout"`
	// OpenPLCProjectMaxBytes caps what an OpenPLC Editor project archive may
	// unpack to inside the compile container.
	OpenPLCProjectMaxBytes int64 `toml:"openplc_project_max_bytes"`
	// OpcuaKeyBits is the RSA key size of the scenario PKI behind secured
	// OPC UA bindings.
	OpcuaKeyBits int `toml:"opcua_key_bits"`
	// OpcuaCertificateValidity is how long a certificate of the scenario PKI
	// is valid.
	OpcuaCertificateValidity time.Duration `toml:"opcua_certificate_validity"`
	// StopTimeout is the grace a container gets on SIGTERM before the kill.
	StopTimeout time.Duration `toml:"stop_timeout"`
	// CleanupTimeout bounds each Docker call of a teardown; it must exceed
	// StopTimeout.
	CleanupTimeout time.Duration `toml:"cleanup_timeout"`
	// ReadinessTimeout bounds the wait for a vm node's guest to be ready.
	ReadinessTimeout time.Duration `toml:"readiness_timeout"`
	// ReadinessInterval is how often a vm node's guest is re-probed.
	ReadinessInterval time.Duration `toml:"readiness_interval"`
	// NetworkAttachTimeout bounds the wait for Docker to report a started
	// node's address on the scenario network.
	NetworkAttachTimeout time.Duration `toml:"network_attach_timeout"`
	// NetworkAttachInterval is how often that address is polled.
	NetworkAttachInterval time.Duration `toml:"network_attach_interval"`
	// FailureLogLines is how many trailing log lines of a container that died
	// at deploy are attached to the deploy error.
	FailureLogLines int `toml:"failure_log_lines"`
	// DefaultPidsLimit caps a container's processes when its node sets no
	// pids_limit.
	DefaultPidsLimit int64 `toml:"default_pids_limit"`
	// BindMountAllowlist lists the absolute host path prefixes an authored
	// bind mount may target; empty denies every authored bind mount.
	BindMountAllowlist []string `toml:"bind_mount_allowlist"`
	// DNSBlackhole is the IPv4 DNS upstream of a node without internet
	// egress: an address that routes nowhere, never a loopback one.
	DNSBlackhole netip.Addr `toml:"dns_blackhole"`
	// PublishedPortAddress is the host address published node ports bind to.
	PublishedPortAddress netip.Addr `toml:"published_port_address"`
	// PullAlways re-pulls every registry image before each build or deploy;
	// false uses a local copy when there is one.
	PullAlways bool `toml:"pull_always"`
	// BuildArgs override the ARG defaults, the pinned upstream inputs, of the
	// Dockerfile of each framework image Heracles builds.
	BuildArgs BuildArgs `toml:"build_args"`
}

// BuildArgs maps, per framework image, a Dockerfile ARG name to the value
// that replaces its default ([deployment.build_args.<image>]). An ARG left
// out keeps the Dockerfile's default.
type BuildArgs struct {
	// FRR are the build arguments of FRRImage.
	FRR map[string]string `toml:"frr"`
	// OpenPLC are the build arguments of OpenPLCImage.
	OpenPLC map[string]string `toml:"openplc"`
	// Runner are the build arguments of RunnerImage.
	Runner map[string]string `toml:"runner"`
	// QEMU are the build arguments of QEMUImage.
	QEMU map[string]string `toml:"qemu"`
}

// buildArgName is a Dockerfile ARG name as the framework's Dockerfiles spell
// it.
var buildArgName = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)

// validate checks every ARG name is upper-case and every value is a
// non-empty single line.
func (b BuildArgs) validate() error {
	for _, image := range []struct {
		name string
		args map[string]string
	}{{"frr", b.FRR}, {"openplc", b.OpenPLC}, {"runner", b.Runner}, {"qemu", b.QEMU}} {
		for _, arg := range slices.Sorted(maps.Keys(image.args)) {
			key := "deployment.build_args." + image.name + "." + arg
			value := image.args[arg]
			switch {
			case !buildArgName.MatchString(arg):
				return fmt.Errorf("config: %s: the name must match %s", key, buildArgName)
			case value == "":
				return fmt.Errorf("config: %s must not be empty", key)
			case strings.ContainsAny(value, "\r\n"):
				return fmt.Errorf("config: %s must be a single line", key)
			}
		}
	}
	return nil
}

// opcuaMinKeyBits and opcuaMaxKeyBits bound an RSA key of the OPC UA
// Basic256Sha256 and Aes security profiles.
const (
	opcuaMinKeyBits = 2048
	opcuaMaxKeyBits = 4096
)

// validate checks every image and build context is named, every timing and
// limit is positive, the OPC UA key size fits its profiles, and the
// addresses and paths are well formed.
func (d Deployment) validate() error {
	if err := cmp.Or(
		required("deployment.runner_image", d.RunnerImage),
		required("deployment.runner_context", d.RunnerContext),
		required("deployment.qemu_image", d.QEMUImage),
		required("deployment.qemu_context", d.QEMUContext),
		required("deployment.frr_image", d.FRRImage),
		required("deployment.frr_context", d.FRRContext),
		required("deployment.openplc_image", d.OpenPLCImage),
		required("deployment.openplc_context", d.OpenPLCContext),
		positive("deployment.openplc_step", d.OpenPLCStep),
		positive("deployment.openplc_compile_timeout", d.OpenPLCCompileTimeout),
		positive("deployment.openplc_project_max_bytes", d.OpenPLCProjectMaxBytes),
		positive("deployment.opcua_certificate_validity", d.OpcuaCertificateValidity),
		positive("deployment.stop_timeout", d.StopTimeout),
		positive("deployment.cleanup_timeout", d.CleanupTimeout),
		positive("deployment.readiness_timeout", d.ReadinessTimeout),
		positive("deployment.readiness_interval", d.ReadinessInterval),
		positive("deployment.network_attach_timeout", d.NetworkAttachTimeout),
		positive("deployment.network_attach_interval", d.NetworkAttachInterval),
		positive("deployment.failure_log_lines", d.FailureLogLines),
		positive("deployment.default_pids_limit", d.DefaultPidsLimit),
	); err != nil {
		return err
	}
	if d.OpcuaKeyBits < opcuaMinKeyBits || d.OpcuaKeyBits > opcuaMaxKeyBits {
		return fmt.Errorf("config: deployment.opcua_key_bits %d must be %d to %d, as the OPC UA RSA security profiles require", d.OpcuaKeyBits, opcuaMinKeyBits, opcuaMaxKeyBits)
	}
	if d.CleanupTimeout <= d.StopTimeout {
		return errors.New("config: deployment.cleanup_timeout must exceed deployment.stop_timeout")
	}
	if f := d.OpenPLCDockerfile; f != "" && !filepath.IsLocal(f) {
		return fmt.Errorf("config: deployment.openplc_dockerfile %q must be a path inside deployment.openplc_context", f)
	}
	if !d.PublishedPortAddress.IsValid() {
		return errors.New("config: deployment.published_port_address must be an IP address")
	}
	// An allowlist entry is absolute and narrower than the whole host
	for _, p := range d.BindMountAllowlist {
		if !strings.HasPrefix(p, "/") {
			return fmt.Errorf("config: deployment.bind_mount_allowlist entry %q must be an absolute path", p)
		}
		if filepath.Clean(p) == "/" {
			return fmt.Errorf("config: deployment.bind_mount_allowlist entry %q would allow every host path, defeating the allowlist", p)
		}
	}
	if err := d.BuildArgs.validate(); err != nil {
		return err
	}
	if !d.DNSBlackhole.Is4() {
		return errors.New("config: deployment.dns_blackhole must be an IPv4 address")
	}
	if d.DNSBlackhole.IsLoopback() {
		return fmt.Errorf("config: deployment.dns_blackhole %s must not be a loopback address: the daemon forwards to it from the host, where a resolver may listen", d.DNSBlackhole)
	}
	return nil
}

// Management holds settings for scenario import, export and file uploads.
type Management struct {
	// ImportMaxBytes caps the bytes an import extracts from an archive.
	ImportMaxBytes int64 `toml:"import_max_bytes"`
	// ExportChunkBytes is the size of each chunk of a streamed export.
	ExportChunkBytes int `toml:"export_chunk_bytes"`
	// MaxFileBytes caps one scenario file written through the API.
	MaxFileBytes int64 `toml:"max_file_bytes"`
	// NodeCodeMaxBytes caps the file a node's signals are read from: its script,
	// FMU or OpenPLC program, and each file read out of that program.
	NodeCodeMaxBytes int64 `toml:"node_code_max_bytes"`
	// VMImageMaxBytes caps one disk image uploaded into the vm library.
	VMImageMaxBytes int64 `toml:"vm_image_max_bytes"`
	// UploadDir is where upload sessions stage their bytes, one file each.
	UploadDir string `toml:"upload_dir"`
	// UploadChunkBytes is the largest slice one AppendUpload call may send.
	UploadChunkBytes int `toml:"upload_chunk_bytes"`
	// UploadTTL is the idle time after which an upload session, or an
	// orphaned staged file, is deleted.
	UploadTTL time.Duration `toml:"upload_ttl"`
	// MaxUploadSessions caps the upload sessions open at once.
	MaxUploadSessions int `toml:"max_upload_sessions"`
}

// validate checks every limit is positive and the upload directory is named.
func (m Management) validate() error {
	return cmp.Or(
		positive("management.import_max_bytes", m.ImportMaxBytes),
		positive("management.export_chunk_bytes", m.ExportChunkBytes),
		positive("management.max_file_bytes", m.MaxFileBytes),
		positive("management.node_code_max_bytes", m.NodeCodeMaxBytes),
		positive("management.vm_image_max_bytes", m.VMImageMaxBytes),
		required("management.upload_dir", m.UploadDir),
		positive("management.upload_chunk_bytes", m.UploadChunkBytes),
		positive("management.upload_ttl", m.UploadTTL),
		positive("management.max_upload_sessions", m.MaxUploadSessions),
	)
}

// Hardware is the host's inventory of real network ports and devices a
// scenario may attach by logical name. Both maps are optional.
type Hardware struct {
	// Image is the image of a hardware node's envelope container, which only
	// owns the network namespace the real port is moved into.
	Image string `toml:"image"`
	// IdleCmd is the command that keeps the envelope container alive; it must
	// run on Image.
	IdleCmd []string `toml:"idle_cmd"`
	// Ports maps a logical port name to a host interface or wiphy. A port
	// absent from it cannot be attached.
	Ports map[string]string `toml:"ports"`
	// Devices maps a logical device name to an absolute host device path,
	// with the same allowlist role as Ports.
	Devices map[string]string `toml:"devices"`
	// HandshakeTimeout bounds the wait for a hardware-in-the-loop board to
	// identify itself after its serial line is opened.
	HandshakeTimeout time.Duration `toml:"handshake_timeout"`
}

// validate checks both inventories, the envelope container once a port is
// declared, and the handshake timeout once a device is.
func (h Hardware) validate() error {
	if len(h.Ports) > 0 {
		if h.Image == "" {
			return errors.New("config: hardware.image is required when hardware.ports declares a port")
		}
		if len(h.IdleCmd) == 0 {
			return errors.New("config: hardware.idle_cmd is required when hardware.ports declares a port")
		}
		if slices.Contains(h.IdleCmd, "") {
			return errors.New("config: hardware.idle_cmd must not contain a blank entry")
		}
	}
	if err := cmp.Or(validateInventory("ports", h.Ports), validateInventory("devices", h.Devices)); err != nil {
		return err
	}
	if len(h.Devices) > 0 && h.HandshakeTimeout <= 0 {
		return errors.New("config: hardware.handshake_timeout must be positive when hardware.devices declares a device")
	}
	// A device is opened by absolute path inside a node's container
	for _, name := range slices.Sorted(maps.Keys(h.Devices)) {
		if !strings.HasPrefix(h.Devices[name], "/") {
			return fmt.Errorf("config: hardware.devices[%q] must be an absolute path, got %q", name, h.Devices[name])
		}
	}
	return nil
}

// validateInventory returns the first entry of a hardware inventory, in
// sorted order, with a blank logical name or a blank host resource.
func validateInventory(section string, inventory map[string]string) error {
	for _, name := range slices.Sorted(maps.Keys(inventory)) {
		if strings.TrimSpace(name) == "" {
			return fmt.Errorf("config: hardware.%s has an entry with a blank logical name", section)
		}
		if strings.TrimSpace(inventory[name]) == "" {
			return fmt.Errorf("config: hardware.%s[%q] must name a host resource", section, name)
		}
	}
	return nil
}

// Diagnostics holds the host prerequisites the readiness checks look for.
type Diagnostics struct {
	// WirelessBinaries are the host executables a wifi scenario needs on PATH.
	WirelessBinaries []string `toml:"wireless_binaries"`
	// HwsimModule is the kernel module a wifi scenario needs loaded.
	HwsimModule string `toml:"hwsim_module"`
	// NetworkModules are the kernel modules every wired scenario needs.
	NetworkModules []string `toml:"network_modules"`
	// CANModules are the kernel modules a CAN scenario needs.
	CANModules []string `toml:"can_modules"`
	// KVMModules are the vendor KVM modules, one of which a vm node needs.
	KVMModules []string `toml:"kvm_modules"`
	// MinFreeBytes is the free space on the scenarios' filesystem below
	// which the disk_space check warns.
	MinFreeBytes int64 `toml:"min_free_bytes"`
}

// validate checks every prerequisite list and name is set.
func (d Diagnostics) validate() error {
	return cmp.Or(
		nonEmpty("diagnostics.wireless_binaries", d.WirelessBinaries),
		nonEmpty("diagnostics.network_modules", d.NetworkModules),
		nonEmpty("diagnostics.can_modules", d.CANModules),
		nonEmpty("diagnostics.kvm_modules", d.KVMModules),
		required("diagnostics.hwsim_module", d.HwsimModule),
		positive("diagnostics.min_free_bytes", d.MinFreeBytes),
	)
}

// HostUsage holds settings for the host CPU and memory usage panel.
type HostUsage struct {
	// SampleWindow is the interval between the two /proc/stat reads a CPU
	// percentage is derived from.
	SampleWindow time.Duration `toml:"sample_window"`
}

// validate checks the sample window is positive.
func (h HostUsage) validate() error {
	return positive("host_usage.sample_window", h.SampleWindow)
}

// Logging holds the structured-logging settings of the backend, also
// compiled into every node's spec for the runner.
type Logging struct {
	// Level is the minimum level emitted: trace, debug, info, warn or error.
	Level string `toml:"level"`
	// Format is the line encoding: text (key=value) or json.
	Format string `toml:"format"`
	// Color enables ANSI colors on text output.
	Color bool `toml:"color"`
	// IOSnapshotInterval is how often a plant or controller node logs a
	// snapshot of its I/O values.
	IOSnapshotInterval time.Duration `toml:"io_snapshot_interval"`
}

// validate checks the level and format are known and the snapshot interval
// is positive.
func (l Logging) validate() error {
	if !validLogLevels[l.Level] {
		return errors.New("config: logging.level must be one of trace, debug, info, warn, error")
	}
	if !validLogFormats[l.Format] {
		return errors.New("config: logging.format must be one of text, json")
	}
	return positive("logging.io_snapshot_interval", l.IOSnapshotInterval)
}

// validLogLevels are the levels logging.level accepts.
var validLogLevels = map[string]bool{"trace": true, "debug": true, "info": true, "warn": true, "error": true}

// validLogFormats are the encodings logging.format accepts.
var validLogFormats = map[string]bool{"text": true, "json": true}
