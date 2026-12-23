package orchestration

import (
	"context"
	"errors"
	"io"
	"time"

	"heracles/backend/orchestration/events"
	"heracles/backend/orchestration/observer"
	"heracles/backend/orchestration/session"
	"heracles/backend/schema"
)

// Control's lifecycle errors, sentinels the api layer maps to status codes.
var (
	ErrNotRunning     = session.ErrNotRunning
	ErrAlreadyRunning = session.ErrAlreadyRunning
	ErrNotPaused      = session.ErrNotPaused
	// ErrNotDeployable refuses a deploy of a scenario that is not ready to
	// run (a draft missing images, scripts or links).
	ErrNotDeployable = errors.New("scenario is not deployable")
	// ErrDockerUnreachable reports an operation that failed because the
	// Docker daemon could not be reached at all, not because it refused a
	// request: every method that goes through the daemon returns it over
	// the failure, and a Progress ends with it.
	ErrDockerUnreachable = session.ErrDockerUnreachable
	// ErrShuttingDown refuses a deploy once the backend's shutdown started.
	ErrShuttingDown   = errors.New("backend is shutting down")
	ErrNodeNotFound   = session.ErrNodeNotFound
	ErrHostBusy       = session.ErrHostBusy
	ErrHardwareNode   = session.ErrHardwareNode
	ErrNotAVMNode     = session.ErrNotAVMNode
	ErrSignalNotFound = session.ErrSignalNotFound
	// ErrVMNotReady reports a snapshot call on a vm whose monitor did not
	// come up in time, most likely still booting; the caller may retry.
	ErrVMNotReady = session.ErrVMNotReady
	// ErrVMMonitorBusy reports a snapshot call whose vm monitor is held by
	// another client; the caller may retry.
	ErrVMMonitorBusy = session.ErrVMMonitorBusy
	// ErrLinkNotFound reports an endpoint that terminates no wired link.
	ErrLinkNotFound = session.ErrLinkNotFound
	// ErrLinkNotWired reports a wired link whose cable is out because one of
	// its nodes is down.
	ErrLinkNotWired = session.ErrLinkNotWired
	// ErrInvalidConditioning reports conditioning values a link cannot take.
	ErrInvalidConditioning = session.ErrInvalidConditioning

	// ErrObservedRunNotFound and ErrObservedFileNotFound report a run or a
	// run file that does not exist.
	ErrObservedRunNotFound  = observer.ErrRunNotFound
	ErrObservedFileNotFound = observer.ErrFileNotFound
)

// Control is what clients may drive from outside, through the api layer:
// a scenario's lifecycle, its observation, the host's Docker resources and
// the backend's configuration. It speaks Go types, not wire formats.
type Control interface {
	// List summarises every scenario available to run.
	List(ctx context.Context) ([]Summary, error)
	// Build builds every image a scenario's nodes need, without deploying it,
	// returning a stream of progress events (one per image) that closes once
	// building is done or has failed. Like Deploy's and Destroy's, its
	// Progress ends with ErrDockerUnreachable when the daemon was not there.
	Build(ctx context.Context, scenarioID, expectedRevision string) (Progress, error)
	// Deploy starts a scenario, recording it into an observer run when
	// record is set or the scenario has an actor node, returning a stream of
	// progress events that closes once it is fully up or has failed.
	Deploy(ctx context.Context, scenarioID, expectedRevision string, record bool) (Progress, error)
	// CheckScenario returns every problem that keeps a scenario from
	// deploying, from its descriptor and from the framework images missing
	// on this host; none means it may deploy. Unknown ids are
	// ErrScenarioNotFound.
	CheckScenario(ctx context.Context, scenarioID string) ([]ScenarioProblem, error)
	// Destroy stops a running scenario and releases its host resources,
	// returning a stream of progress events that closes when teardown is done.
	Destroy(ctx context.Context, scenarioID string) (Progress, error)
	// Pause freezes every node's container in a running scenario in place,
	// keeping its links, wireless radios and other media.
	Pause(ctx context.Context, scenarioID string) error
	// Resume thaws every node's container in a paused scenario, bringing it
	// back to running.
	Resume(ctx context.Context, scenarioID string) error
	// Status reports a scenario's current runtime status.
	Status(ctx context.Context, scenarioID string) (Status, error)
	// Events streams runtime events for a running scenario; the channel closes
	// when the scenario stops.
	Events(ctx context.Context, scenarioID string) (<-chan Event, error)
	// Logs streams one node's container logs as plain text.
	Logs(ctx context.Context, scenarioID, node string, follow bool, tail int) (io.ReadCloser, error)
	// WatchModelExchanges sends emit the model calls an actor node of a
	// running scenario makes, in its current run: the recorded ones, then
	// the live ones, body bytes in slices of at most chunkBytes, until the
	// run closes or ctx ends.
	WatchModelExchanges(ctx context.Context, scenarioID, node string, chunkBytes int, emit func(ModelExchangeEvent) error) error
	// RestartNode restarts one node's container without touching the rest of the scenario.
	RestartNode(ctx context.Context, scenarioID, node string) error
	// StopNode stops one node's container without removing it (it can be restarted).
	StopNode(ctx context.Context, scenarioID, node string) error
	// RemoveNode stops, removes, and rebuilds one node's container in place.
	RemoveNode(ctx context.Context, scenarioID, node string) error
	// ConditionLink changes, on a running scenario's wired link ending at
	// node's iface, what the frames leaving (outbound) and arriving at
	// (inbound) that endpoint are subjected to, until teardown; a zero value
	// lifts a direction's conditioning.
	ConditionLink(ctx context.Context, scenarioID, node, iface string, outbound, inbound schema.Conditioning) error
	// Snapshot saves a vm node's running guest state under name (QEMU savevm).
	Snapshot(ctx context.Context, scenarioID, node, name string) error
	// RestoreSnapshot loads a vm node's snapshot previously written by
	// Snapshot, replacing its current running state with it.
	RestoreSnapshot(ctx context.Context, scenarioID, node, name string) error
	// ListSnapshots lists a vm node's snapshots, newest first. They live in
	// the node's temporary disk overlay, so a node restart drops them.
	ListSnapshots(ctx context.Context, scenarioID, node string) ([]SnapshotInfo, error)
	// Shell opens an interactive shell inside a node's container.
	Shell(ctx context.Context, scenarioID, node string) (ShellSession, error)
	// Display opens an interactive bridge onto a vm node's guest framebuffer.
	Display(ctx context.Context, scenarioID, node string) (ShellSession, error)
	// Health reports the backend's readiness as a set of named checks.
	Health(ctx context.Context) ([]Check, error)
	// Metrics reports one node's observed resource usage.
	Metrics(ctx context.Context, scenarioID, node string) (NodeMetrics, error)
	// LinkDiagnostics reports one endpoint's kernel packet counters.
	LinkDiagnostics(ctx context.Context, scenarioID, node, iface string) (LinkDiagnostics, error)
	// SignalDiagnostics reports an electrical signal's current value.
	SignalDiagnostics(ctx context.Context, scenarioID, signalID string) (SignalDiagnostics, error)
	// ListDockerResources lists every Docker resource on the host, with sizes.
	ListDockerResources(ctx context.Context) (DockerInventory, error)
	// PruneDocker removes the host's unused resources of kind.
	PruneDocker(ctx context.Context, kind DockerResourceKind) (PruneResult, error)
	// RemoveDockerContainer force-removes one host container by id.
	RemoveDockerContainer(ctx context.Context, id string) error
	// RemoveDockerImage removes one host image by id.
	RemoveDockerImage(ctx context.Context, id string) error
	// RemoveDockerVolume removes one host volume by name.
	RemoveDockerVolume(ctx context.Context, name string) error
	// RemoveDockerNetwork removes one host network by id.
	RemoveDockerNetwork(ctx context.Context, id string) error
	// DownloadDeployLog opens a scenario's var/deploy.log: the log of its
	// latest build or deploy, kept until the next one.
	DownloadDeployLog(ctx context.Context, scenarioID string) (io.ReadCloser, error)
	// ListObservedRuns lists the observer runs of scenarioID, or of every
	// scenario when it is empty, newest first; with a runID, only that run.
	ListObservedRuns(ctx context.Context, scenarioID, runID string) ([]ObservedRun, error)
	// ListObservedFiles lists every file of one observer run.
	ListObservedFiles(ctx context.Context, scenarioID, runID string) ([]ObservedFile, error)
	// DownloadObservedFile opens one file ListObservedFiles listed.
	DownloadObservedFile(ctx context.Context, scenarioID, runID, path string) (io.ReadCloser, error)
	// DownloadObservedRun opens one run whole, as a gzip-compressed tar of
	// its files; a run in progress yields a snapshot.
	DownloadObservedRun(ctx context.Context, scenarioID, runID string) (io.ReadCloser, error)
	// DeleteObservedRuns deletes the runs named in refs, refusing all of
	// them when one is in progress; with no refs, it deletes every run that
	// is not in progress and started before olderThan. It returns the runs
	// deleted and the bytes freed.
	DeleteObservedRuns(ctx context.Context, refs []ObservedRunRef, olderThan time.Time) ([]ObservedRunRef, int64, error)
	// GetConfig returns the backend's saved configuration and the one the
	// running process uses.
	GetConfig(ctx context.Context) (ConfigView, error)
	// PutConfig sets the scalar fields in updates and the list fields in
	// lists (both keyed by dotted path, such as "logging.level"), removes the
	// map and table entries named by removals, validates the result and saves
	// it to config.toml. The running process keeps its boot configuration;
	// the returned one applies at the next restart.
	PutConfig(ctx context.Context, updates map[string]string, lists map[string][]string, removals []string) (ResolvedConfig, error)
}

// Progress is the event stream of a build, a deploy or a destroy, and how
// the operation ended beyond what its events say.
type Progress struct {
	// Events carries the operation's progress and closes once it has
	// ended; a failure is its last error event.
	Events <-chan Event
	// outcome reports the dependency failure the operation ended with.
	outcome func() error
}

// NewProgress returns the Progress of an operation whose events are events
// and whose Err is outcome's answer; a nil outcome never fails.
func NewProgress(events <-chan Event, outcome func() error) Progress {
	return Progress{Events: events, outcome: outcome}
}

// Err reports, once Events has closed, whether the operation failed because
// something the backend depends on could not be reached: ErrDockerUnreachable
// over the failure. It is nil for an operation that succeeded and for any
// other failure, which the error event alone reports.
func (p Progress) Err() error {
	if p.outcome == nil {
		return nil
	}
	if err := p.outcome(); errors.Is(err, ErrDockerUnreachable) {
		return err
	}
	return nil
}

// Summary aliases session.Summary.
type Summary = session.Summary

// RuntimeCount aliases session.RuntimeCount.
type RuntimeCount = session.RuntimeCount

// SnapshotInfo aliases session.SnapshotInfo.
type SnapshotInfo = session.SnapshotInfo

// NodeTypeCount aliases session.NodeTypeCount.
type NodeTypeCount = session.NodeTypeCount

// Status aliases session.Status.
type Status = session.Status

// NodeStatus aliases session.NodeStatus.
type NodeStatus = session.NodeStatus

// LinkStatus aliases session.LinkStatus.
type LinkStatus = session.LinkStatus

// NodeMetrics aliases session.NodeMetrics.
type NodeMetrics = session.NodeMetrics

// LinkDiagnostics aliases session.LinkDiagnostics.
type LinkDiagnostics = session.LinkDiagnostics

// SignalDiagnostics aliases session.SignalDiagnostics.
type SignalDiagnostics = session.SignalDiagnostics

// ShellSession aliases session.ShellSession.
type ShellSession = session.ShellSession

// EventKind aliases events.EventKind.
type EventKind = events.EventKind

// Event aliases events.Event.
type Event = events.Event

// EventInfo and the other constants in this block are re-exported from the
// events subpackage.
const (
	EventInfo    = events.EventInfo
	EventWarning = events.EventWarning
	EventError   = events.EventError
)
