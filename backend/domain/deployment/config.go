package deployment

import (
	"net/netip"
	"time"
)

// FrameworkImageKey names one of the images the framework itself supplies,
// as opposed to an image an author brings for a node.
type FrameworkImageKey string

const (
	// FrameworkRunner is the node runner for plant and controller nodes, and
	// the base of a runner-based node's packages layer.
	FrameworkRunner FrameworkImageKey = "runner"
	// FrameworkQemu is the QEMU launcher every vm node runs.
	FrameworkQemu FrameworkImageKey = "qemu"
	// FrameworkFRR is the base image of routing network nodes, and of a
	// network node's packages layer that names no base.
	FrameworkFRR FrameworkImageKey = "frr"
	// FrameworkOpenPLC is the OpenPLC runtime with the Heracles bridge.
	FrameworkOpenPLC FrameworkImageKey = "openplc"
	// FrameworkHardware is the envelope image a hardware node's container runs.
	FrameworkHardware FrameworkImageKey = "hardware"
)

// FrameworkImage is one framework image: its reference, and the build
// context it is built from (empty for an image pulled from a registry).
type FrameworkImage struct {
	Ref        string
	ContextDir string
	// Dockerfile is the Dockerfile relative to ContextDir; empty means the
	// context's own.
	Dockerfile string
	// Cmd is the container's command when the runtime stages none.
	Cmd []string
	// BuildArgs override the Dockerfile's ARG defaults, by name; each must
	// name an ARG the Dockerfile declares.
	BuildArgs map[string]string
}

// HardwareConfig is the host's hardware-in-the-loop inventory ([hardware]).
type HardwareConfig struct {
	// Devices maps a plant's logical device name to this host's device path;
	// a name missing here cannot be deployed.
	Devices map[string]string
	// HandshakeMs is how long a hardware-in-the-loop runner waits for its
	// board to identify itself.
	HandshakeMs int64
}

// LoggingConfig is the logging the node runners take from [logging].
type LoggingConfig struct {
	Level                string
	Format               string
	IOSnapshotIntervalMs int64
}

// ManagerConfig is everything a Manager needs beyond its Deployer and
// scenario id, mostly from config.toml's [deployment] section.
type ManagerConfig struct {
	// Home is the instance's home id (HomeID): it prefixes every container
	// and network name and labels each one, so instances sharing a daemon
	// never name, sweep or adopt each other's. A deploy refuses an empty one.
	Home      string
	Framework map[FrameworkImageKey]FrameworkImage
	Hardware  HardwareConfig
	Logging   LoggingConfig
	// FailureLogLines is how many log lines of a failed container an error quotes.
	FailureLogLines int
	// OpenPLCStep is an openplc node's bus sync step when it sets none.
	OpenPLCStep time.Duration
	// BusExchangeTimeout bounds a runner's request to the field bus.
	BusExchangeTimeout time.Duration
	// OpenPLCCompileTimeout bounds one compile of an OpenPLC Editor project.
	OpenPLCCompileTimeout time.Duration
	// OpenPLCProjectMaxBytes bounds how far an Editor project may unpack.
	OpenPLCProjectMaxBytes int64
	// DefaultPidsLimit is a node's process limit when it sets none.
	DefaultPidsLimit int64
	// BindMountAllowlist lists the host path prefixes an authored absolute
	// bind may target; empty denies every one.
	BindMountAllowlist []string
	// Egress programs the scenario's host boundary; nil skips it.
	Egress EgressRules
	// Resolver pins the hostnames egress allowlists name; nil fails a
	// deploy that names one.
	Resolver HostResolver
	// DNSBlackhole is the DNS upstream of every node without internet
	// egress; the zero value keeps Docker's.
	DNSBlackhole netip.Addr
	// PublishAddress is the host address published ports bind to.
	PublishAddress netip.Addr
	// PullAlways re-pulls every registry image at each deploy.
	PullAlways bool
	// Actor wires actor nodes to the model proxy; nil fails an actor node.
	Actor *ActorConfig
	// Recorder receives the seeded and staged files; nil records nothing.
	Recorder Recorder
	// DeviceClaims is the host-wide record of held hardware devices; nil
	// checks only within the scenario.
	DeviceClaims *DeviceClaims
	// NetworkAttachTimeout and NetworkAttachInterval bound the wait for a
	// started container's address.
	NetworkAttachTimeout  time.Duration
	NetworkAttachInterval time.Duration
	// CleanupTimeout bounds each Docker call of a teardown.
	CleanupTimeout time.Duration
}
