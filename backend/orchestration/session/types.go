package session

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"heracles/backend/domain/deployment"
	"heracles/backend/domain/medium/ethernet"
	"heracles/backend/domain/medium/signalloop"
	"heracles/backend/domain/scenario/storage"
)

// Sentinel errors for scenario lifecycle operations.
var (
	ErrNotRunning     = errors.New("scenario is not running")
	ErrAlreadyRunning = errors.New("scenario is already running")
	ErrNodeNotFound   = errors.New("node not found in scenario")
	ErrNotAVMNode     = errors.New("node has no guest framebuffer; display is only supported for vm nodes")
	ErrSignalNotFound = errors.New("signal not found in scenario")
	// ErrWrongPhase reports an operation asked for in a phase that does not allow it.
	ErrWrongPhase = errors.New("refused in this phase")
	// ErrHardwareNode reports an operation on a node that holds a port or a radio of the
	// host, which only a deploy can give it.
	ErrHardwareNode = errors.New("it holds real host hardware, which only a deploy can attach")
	// ErrNoContainer reports the start of a node whose reset failed after its container
	// was removed.
	ErrNoContainer = errors.New("it has no container: reset the node to make one")
	// ErrLinkNotFound reports an endpoint that terminates no wired link.
	ErrLinkNotFound = ethernet.ErrNoWiredLink
	// ErrLinkNotWired reports a wired link whose cable is out because one of
	// its nodes is down.
	ErrLinkNotWired = ethernet.ErrNotWired
	// ErrInvalidConditioning reports conditioning values a link cannot take.
	ErrInvalidConditioning = errors.New("invalid link conditioning")
	// ErrDockerUnreachable reports an operation that failed because the
	// Docker daemon could not be reached at all, not because it refused a
	// request.
	ErrDockerUnreachable = errors.New("the docker daemon cannot be reached")
	// ErrDockerRefused reports an operation the Docker daemon refused in the
	// resource's present state, such as the removal of an image in use.
	ErrDockerRefused = errors.New("the docker daemon refused")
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
// not be reached at all (deployment.DaemonUnreachable) and ErrDockerRefused
// when it refused the request (deployment.DaemonRefused), so its text names
// Docker first. Any other error, one already marked, and nil pass
// unchanged.
func DockerError(err error) error {
	switch {
	case errors.Is(err, ErrDockerUnreachable), errors.Is(err, ErrDockerRefused):
		return err
	case deployment.DaemonUnreachable(err):
		return fmt.Errorf("%w: %w", ErrDockerUnreachable, err)
	case deployment.DaemonRefused(err):
		return fmt.Errorf("%w: %w", ErrDockerRefused, err)
	}
	return err
}

// Phase is a scenario's lifecycle stage. One without a session is stopped, or
// failed while its last run is recorded as failed.
type Phase int

// PhaseStarting and the other constants in this block are the possible lifecycle
// stages, in the order a session normally moves through them.
const (
	PhaseStarting Phase = iota
	PhaseRunning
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
	UptimeSeconds int64
}

// Signal is one signal of the field bus as it is now.
type Signal = signalloop.Signal

// Summary is a light listing entry for one scenario.
type Summary struct {
	ID          string
	LinkCount   int
	Name        string
	Description string
	Icon        string
	// NodeTypes counts the nodes by library node type.
	NodeTypes []NodeTypeCount
	// Revision is the source revision the summary was read at: what a
	// client listing scenarios passes to Delete or UpdateMetadata.
	Revision string
	// GitHubRepository is the GitHub repository the scenario is linked to, zero
	// for a scenario without one.
	GitHubRepository storage.RemoteRepository
	// Phase is the scenario's lifecycle stage.
	Phase Phase
	// Failure is why the scenario is in PhaseFailed, in one line; empty in any
	// other phase.
	Failure string
	// LoadError is why the scenario could not be read, in one line; the
	// fields its descriptor fills are then empty.
	LoadError string
	// UpdatedAt is when the scenario's sources last changed, zero when
	// unknown.
	UpdatedAt time.Time
}

// NodeTypeCount is how many nodes of one library node type a scenario
// declares, with the type's category as its first node resolves it.
type NodeTypeCount struct {
	Type     string
	Category string
	Count    int
}

// LinkState is a wired link as it was deployed and as it is now.
type LinkState = ethernet.LinkState

// Status is a snapshot of one scenario.
type Status struct {
	Phase Phase
	// Failure is why the scenario is in PhaseFailed; empty in any other phase.
	Failure string
	// RunID is the observer run this execution writes into; empty for a
	// scenario with no session, one not recorded, or one that has not opened it
	// yet.
	RunID string
	// Nodes are the scenario's nodes; none without a session.
	Nodes []NodeStatus
	// Links are the wired links, once the nodes are deployed.
	Links []LinkState
}

// NodeStatus describes one node in a scenario, as its container is; every field
// but the name is empty before the nodes are deployed.
type NodeStatus struct {
	Name string
	// Image is the reference the container was created from.
	Image string
	// State is the container's lifecycle word, or "gone" for a node without one.
	State    string
	Health   string
	ExitCode int
	IP       string
}
