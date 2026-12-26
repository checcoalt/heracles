package config

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"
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

// CheckDirectories refuses a directory the next start could not use: a
// read-only catalog that is missing, or a storage directory this process cannot
// write into. A missing one is created at the start, so its parent must be
// there, or its disk is probably not mounted, and writable.
func (p Paths) CheckDirectories() error {
	return cmp.Or(
		directory("paths.node_types_dir", p.NodeTypesDir),
		directory("paths.protocol_types_dir", p.ProtocolTypesDir),
		directory("paths.tutorials_dir", p.TutorialsDir),
		storage("paths.scenarios_dir", p.ScenariosDir),
		storage("paths.custom_node_types_dir", p.CustomNodeTypesDir),
		storage("paths.vm_dir", p.VMDir),
	)
}

// directory refuses a value of key that is not a directory.
func directory(key, path string) error {
	switch info, err := os.Stat(path); {
	case err != nil:
		return fmt.Errorf("config: %s: %w", key, err)
	case !info.IsDir():
		return fmt.Errorf("config: %s: %s is not a directory", key, path)
	}
	return nil
}

// storage refuses a value of key that is neither a writable directory nor one
// to create in a writable parent; a dangling link is neither.
func storage(key, path string) error {
	if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
		path = filepath.Dir(path)
	}
	if err := directory(key, path); err != nil {
		return err
	}
	if err := unix.Access(path, unix.W_OK|unix.X_OK); err != nil {
		return fmt.Errorf("config: %s: %s is not writable: %w", key, path, err)
	}
	return nil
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
	// TeardownTimeout bounds the teardown of every running scenario at exit.
	TeardownTimeout time.Duration `toml:"teardown_timeout"`
	// EvidenceTimeout bounds the copy of a scenario's observed files out of
	// its containers at teardown.
	EvidenceTimeout time.Duration `toml:"evidence_timeout"`
	// SourceLockWarnAfter is how long an operation may wait for a scenario's
	// sources, or the node-type library, before a warning names the holder.
	SourceLockWarnAfter time.Duration `toml:"source_lock_warn_after"`
}

// validate checks every budget is positive.
func (o Orchestration) validate() error {
	return cmp.Or(
		positive("orchestration.teardown_timeout", o.TeardownTimeout),
		positive("orchestration.evidence_timeout", o.EvidenceTimeout),
		positive("orchestration.source_lock_warn_after", o.SourceLockWarnAfter),
	)
}

// Deployment holds settings for deploying a scenario's node containers.
type Deployment struct {
	// Images are the images Heracles builds the nodes from.
	Images Images `toml:"images"`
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
	// CleanupTimeout bounds each Docker call that stops, removes, starts again,
	// freezes or thaws a container; it must exceed StopTimeout.
	CleanupTimeout time.Duration `toml:"cleanup_timeout"`
	// ReadinessTimeout bounds the wait for a vm node's guest to be ready.
	ReadinessTimeout time.Duration `toml:"readiness_timeout"`
	// ReadinessInterval is how often a vm node's guest is re-probed.
	ReadinessInterval time.Duration `toml:"readiness_interval"`
	// VMMonitorTimeout bounds how long a snapshot call waits for a vm that is
	// still booting.
	VMMonitorTimeout time.Duration `toml:"vm_monitor_timeout"`
	// VMSnapshotTimeout bounds a whole snapshot call, minutes for a large guest; it
	// must exceed VMMonitorTimeout.
	VMSnapshotTimeout time.Duration `toml:"vm_snapshot_timeout"`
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
}

// Images are the framework images, one [deployment.images.<image>] table each.
type Images struct {
	// Runner runs plant and controller nodes.
	Runner Image `toml:"runner"`
	// QEMU runs every vm node.
	QEMU Image `toml:"qemu"`
	// FRR is the base of routing network nodes.
	FRR Image `toml:"frr"`
	// OpenPLC runs every openplc node.
	OpenPLC Image `toml:"openplc"`
}

// All returns every image by the name of its table.
func (i *Images) All() map[string]*Image {
	return map[string]*Image{"runner": &i.Runner, "qemu": &i.QEMU, "frr": &i.FRR, "openplc": &i.OpenPLC}
}

// Image is one image Heracles builds when the daemon lacks it.
type Image struct {
	// Image is the reference the image is built as and run by.
	Image string `toml:"image"`
	// Context is the directory it is built from.
	Context string `toml:"context"`
	// Dockerfile is its Dockerfile, relative to Context; empty means the
	// context's own.
	Dockerfile string `toml:"dockerfile"`
	// BuildArgs map an ARG of the Dockerfile, a pinned upstream input, to the
	// value that replaces its default.
	BuildArgs map[string]string `toml:"build_args"`
}

// buildArgName is a Dockerfile ARG name as the framework's Dockerfiles spell
// it.
var buildArgName = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)

// validate checks the image and its context are named, the Dockerfile is inside
// the context, every ARG name is upper-case and every value is a non-empty
// single line. table is the image's table.
func (i Image) validate(table string) error {
	if err := cmp.Or(required(table+".image", i.Image), required(table+".context", i.Context)); err != nil {
		return err
	}
	if i.Dockerfile != "" && !filepath.IsLocal(i.Dockerfile) {
		return fmt.Errorf("config: %s.dockerfile %q must be a path inside the context", table, i.Dockerfile)
	}
	for _, arg := range slices.Sorted(maps.Keys(i.BuildArgs)) {
		key := table + ".build_args." + arg
		switch value := i.BuildArgs[arg]; {
		case !buildArgName.MatchString(arg):
			return fmt.Errorf("config: %s: the name must match %s", key, buildArgName)
		case strings.TrimSpace(value) == "":
			return required(key, value)
		case strings.ContainsAny(value, "\r\n"):
			return fmt.Errorf("config: %s must be a single line", key)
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

// validate checks every image, that every timing and
// limit is positive, the OPC UA key size fits its profiles, and the
// addresses and paths are well formed.
func (d Deployment) validate() error {
	images := d.Images.All()
	for _, name := range slices.Sorted(maps.Keys(images)) {
		if err := images[name].validate("deployment.images." + name); err != nil {
			return err
		}
	}
	if err := cmp.Or(
		wholeMilliseconds("deployment.openplc_step", d.OpenPLCStep),
		positive("deployment.openplc_compile_timeout", d.OpenPLCCompileTimeout),
		positive("deployment.openplc_project_max_bytes", d.OpenPLCProjectMaxBytes),
		positive("deployment.opcua_certificate_validity", d.OpcuaCertificateValidity),
		positive("deployment.stop_timeout", d.StopTimeout),
		positive("deployment.cleanup_timeout", d.CleanupTimeout),
		positive("deployment.readiness_timeout", d.ReadinessTimeout),
		positive("deployment.readiness_interval", d.ReadinessInterval),
		positive("deployment.vm_monitor_timeout", d.VMMonitorTimeout),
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
	if d.VMSnapshotTimeout <= d.VMMonitorTimeout {
		return errors.New("config: deployment.vm_snapshot_timeout must exceed deployment.vm_monitor_timeout")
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
	// ImportMaxBytes caps an archive uploaded to be imported; what it unpacks to
	// has the limits of any scenario (VCS.SubtreeMax*).
	ImportMaxBytes int64 `toml:"import_max_bytes"`
	// DownloadChunkBytes is the size of each chunk of a streamed download, and of
	// the longest line of a node's log sent whole.
	DownloadChunkBytes int `toml:"download_chunk_bytes"`
	// MaxFileBytes caps one scenario file written through the API.
	MaxFileBytes int64 `toml:"max_file_bytes"`
	// NodeCodeMaxBytes caps the file a node's signals are read from: its script,
	// FMU or OpenPLC program, and each file read out of that program.
	NodeCodeMaxBytes int64 `toml:"node_code_max_bytes"`
	// VMImageMaxBytes caps one disk image uploaded into the vm library.
	VMImageMaxBytes int64 `toml:"vm_image_max_bytes"`
	// UploadDir is where uploaded archives are staged, one file each. A disk image
	// is staged in the vm library.
	UploadDir string `toml:"upload_dir"`
	// UploadChunkBytes is the largest slice one AppendUpload call may send.
	UploadChunkBytes int `toml:"upload_chunk_bytes"`
	// UploadTTL is the idle time after which an upload session is deleted with
	// its bytes.
	UploadTTL time.Duration `toml:"upload_ttl"`
	// MaxUploadSessions caps the upload sessions open at once.
	MaxUploadSessions int `toml:"max_upload_sessions"`
}

// validate checks every limit is positive and the upload directory is named.
func (m Management) validate() error {
	return cmp.Or(
		positive("management.import_max_bytes", m.ImportMaxBytes),
		positive("management.download_chunk_bytes", m.DownloadChunkBytes),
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

// validate checks the envelope container, the handshake timeout and both
// inventories.
func (h Hardware) validate() error {
	if err := cmp.Or(
		required("hardware.image", h.Image),
		wholeMilliseconds("hardware.handshake_timeout", h.HandshakeTimeout),
		validateInventory("ports", h.Ports),
		validateInventory("devices", h.Devices),
	); err != nil {
		return err
	}
	if len(h.IdleCmd) == 0 || slices.Contains(h.IdleCmd, "") {
		return errors.New("config: hardware.idle_cmd must name a command, without a blank entry")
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

// Diagnostics holds the settings of the host-readiness checks.
type Diagnostics struct {
	// HwsimModule is the kernel module a wifi scenario needs loaded.
	HwsimModule string `toml:"hwsim_module"`
	// MinFreeBytes is the free space on the scenarios' filesystem below
	// which the disk_space check warns, and a recorded scenario too.
	MinFreeBytes int64 `toml:"min_free_bytes"`
	// CheckTimeout bounds each check.
	CheckTimeout time.Duration `toml:"check_timeout"`
}

// validate checks the module is named and the bounds are positive.
func (d Diagnostics) validate() error {
	return cmp.Or(
		required("diagnostics.hwsim_module", d.HwsimModule),
		positive("diagnostics.min_free_bytes", d.MinFreeBytes),
		positive("diagnostics.check_timeout", d.CheckTimeout),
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
	return wholeMilliseconds("logging.io_snapshot_interval", l.IOSnapshotInterval)
}

// validLogLevels are the levels logging.level accepts.
var validLogLevels = map[string]bool{"trace": true, "debug": true, "info": true, "warn": true, "error": true}

// validLogFormats are the encodings logging.format accepts.
var validLogFormats = map[string]bool{"text": true, "json": true}
