package session

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"time"

	"heracles/backend/domain/deployment"
	"heracles/backend/domain/medium/ethernet"
	"heracles/backend/domain/medium/wifi"
	"heracles/backend/domain/scenario/storage"
)

// Sentinel errors for scenario lifecycle operations.
var (
	ErrNotRunning     = errors.New("scenario is not running")
	ErrAlreadyRunning = errors.New("scenario is already running")
	ErrNotPaused      = errors.New("scenario is not paused")
	ErrNodeNotFound   = errors.New("node not found in scenario")
	ErrHardwareNode   = errors.New("node attaches real host hardware; remove is not supported for hardware nodes")
	ErrNotAVMNode     = errors.New("node has no guest framebuffer; display is only supported for vm nodes")
	ErrSignalNotFound = errors.New("signal not found in scenario")
	ErrWifiBusy       = wifi.ErrHostBusy
	// ErrLinkNotFound reports an endpoint that terminates no wired link.
	ErrLinkNotFound = ethernet.ErrNoWiredLink
	// ErrLinkNotWired reports a wired link whose cable is out because one of
	// its nodes is down.
	ErrLinkNotWired = ethernet.ErrNotWired
	// ErrInvalidConditioning reports conditioning values a link cannot take.
	ErrInvalidConditioning = ethernet.ErrInvalidConditioning
	// ErrDockerUnreachable reports an operation that failed because the
	// Docker daemon could not be reached at all, not because it refused a
	// request.
	ErrDockerUnreachable = errors.New("the docker daemon cannot be reached")
	// ErrVMNotReady reports a QMP operation on a vm whose monitor did not
	// answer within vmMonitorTimeout, most likely because QEMU is still
	// starting; the caller may try again later.
	ErrVMNotReady = errors.New("the vm's monitor is not up yet; try again when the vm has booted")
	// ErrVMMonitorBusy reports a QMP operation whose bridge reached the
	// vm's monitor but got no greeting: QEMU serves one monitor client at a
	// time and another one holds it.
	ErrVMMonitorBusy = errors.New("the vm's monitor is held by another client")
)

// DockerError marks err, the outcome of an operation that goes through the
// deployment layer, with ErrDockerUnreachable when the Docker daemon could
// not be reached at all (deployment.DaemonUnreachable), so its text names
// Docker first. Any other error, one already marked, and nil pass
// unchanged.
func DockerError(err error) error {
	if err == nil || errors.Is(err, ErrDockerUnreachable) || !deployment.DaemonUnreachable(err) {
		return err
	}
	return fmt.Errorf("%w: %w", ErrDockerUnreachable, err)
}

// StartupError is the failure Run returns when the scenario never came up:
// a failed deploy, as opposed to a failure of a scenario that was running.
type StartupError struct {
	// Err is the startup failure, joined with the rollback's.
	Err error
}

// Error returns the startup failure's own text.
func (e *StartupError) Error() string { return e.Err.Error() }

// Unwrap returns the startup failure, so errors.Is and As see through.
func (e *StartupError) Unwrap() error { return e.Err }

// Phase is a session's lifecycle stage.
type Phase int

// PhaseStarting and the other constants in this block are a session's
// possible lifecycle stages, in the order a session normally moves through
// them.
const (
	PhaseStarting Phase = iota
	PhaseRunning
	PhasePausing
	PhasePaused
	PhaseStopping
	PhaseStopped
	PhaseFailed
)

// String renders a phase for status snapshots and event messages.
func (p Phase) String() string {
	switch p {
	case PhaseStarting:
		return "starting"
	case PhaseRunning:
		return "running"
	case PhasePausing:
		return "pausing"
	case PhasePaused:
		return "paused"
	case PhaseStopping:
		return "stopping"
	case PhaseStopped:
		return "stopped"
	case PhaseFailed:
		return "failed"
	default:
		return "unknown"
	}
}

// ShellSession is an open interactive shell into a node's container.
type ShellSession interface {
	io.Reader
	io.Writer
	Resize(ctx context.Context, rows, cols uint) error
	io.Closer
}

// NodeMetrics is one node's observed resource usage.
type NodeMetrics struct {
	Node          string
	CPUPercent    float64
	MemBytes      uint64
	MemLimitBytes uint64
	NetRxBytes    uint64
	NetTxBytes    uint64
	UptimeSeconds int64
}

// LinkDiagnostics is one endpoint's kernel packet counters.
type LinkDiagnostics struct {
	TxPackets uint64
	RxPackets uint64
	TxDropped uint64
	RxDropped uint64
}

// SignalDiagnostics is an electrical signal's current value and the
// sampling step it comes from.
type SignalDiagnostics struct {
	Value float64
	Seq   uint64
}

// Summary is a light listing entry for one scenario.
type Summary struct {
	ID            string
	NodeCount     int
	LinkCount     int
	SignalCount   int
	Name          string
	Description   string
	Icon          string
	RuntimeCounts []RuntimeCount
	// NodeTypes breaks NodeCount down by library node type.
	NodeTypes []NodeTypeCount
	// Revision is the source revision the summary was read at: what a
	// client listing scenarios passes to Delete or UpdateMetadata.
	Revision string
	// GitHubRepository is the base repository of the scenario's GitHub
	// remote, zero for a scenario without one.
	GitHubRepository storage.RemoteRepository
	// Phase is the lifecycle stage of the scenario's session, in
	// Phase.String's vocabulary; a scenario with no session is "stopped",
	// or "failed" while its last deploy is recorded as failed.
	Phase string
	// Failure is why the scenario is in the "failed" phase, in one line;
	// empty in any other phase.
	Failure string
	// LoadError is why the scenario could not be read, in one line; the
	// fields its descriptor fills are then empty.
	LoadError string
	// UpdatedAt is when the scenario's sources last changed, zero when
	// unknown.
	UpdatedAt time.Time
}

// RuntimeCount is how many nodes of one runtime kind a scenario declares.
type RuntimeCount struct {
	Runtime string
	Count   int
}

// NodeTypeCount is how many nodes of one library node type a scenario
// declares, with the type's category as its first node resolves it.
type NodeTypeCount struct {
	Type     string
	Category string
	Count    int
}

// Status is a snapshot of one scenario; Phase is empty when it is not
// running.
type Status struct {
	ScenarioID string
	Phase      string
	// Failure is why the scenario is in the "failed" phase or, when it is
	// not running, why its last deploy failed; set by the orchestrator.
	Failure string
	// RunID is the observer run this execution writes into, set by the
	// orchestrator, which owns the runs.
	RunID string
	Nodes []NodeStatus
	Links []LinkStatus
}

// NodeStatus describes one node in a scenario.
type NodeStatus struct {
	Name     string
	Image    string
	State    string
	Health   string
	ExitCode int
	IP       string
}

// LinkStatus describes one network cable in a scenario.
type LinkStatus struct {
	A, B string
}

// LoggingConfig bundles a session's logging setup.
type LoggingConfig struct {
	Logger        *slog.Logger
	DeployLogFile io.Closer
}
