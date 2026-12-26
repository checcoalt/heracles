package orchestration

import (
	"context"
	"errors"
	"io"

	"heracles/backend/orchestration/events"
	"heracles/backend/orchestration/observer"
	"heracles/backend/orchestration/session"
	"heracles/backend/schema"
)

// Control's lifecycle errors, sentinels the api layer maps to status codes.
var (
	// ErrNotDeployable ends the deploy of a scenario with any of the errors
	// CheckScenario lists.
	ErrNotDeployable = errors.New("scenario is not deployable")
	// ErrShuttingDown refuses a deploy once the backend's shutdown started.
	ErrShuttingDown = errors.New("backend is shutting down")
)

// Control is what clients may drive from outside, through the api layer:
// a scenario's lifecycle, its observation, the host's Docker resources and
// the backend's configuration. It speaks Go types, not wire formats.
type Control interface {
	// List summarises every scenario available to run.
	List(ctx context.Context) ([]session.Summary, error)
	// Build builds every image a scenario's nodes need, as its sources are now,
	// without deploying it, until ctx ends.
	Build(ctx context.Context, scenarioID string) (Progress, error)
	// Deploy starts a scenario, recording it into an observer run when
	// record is set or the scenario has an actor node. Its events, from the first
	// check on, close once it is fully up, or has failed or been stopped and its
	// startup is undone.
	Deploy(ctx context.Context, scenarioID, expectedRevision string, record bool) (Progress, error)
	// CheckScenario returns every problem of a scenario, the errors before the
	// warnings; it may deploy when none is an error. Unknown ids are
	// ErrScenarioNotFound.
	CheckScenario(ctx context.Context, scenarioID string) ([]ScenarioProblem, error)
	// Destroy stops a scenario, running or still starting, and releases its host
	// resources; its events close when the scenario can be deployed again. The
	// Progress ends with what was left on the host, if anything.
	Destroy(ctx context.Context, scenarioID string) (Progress, error)
	// Pause freezes every node of a running scenario in place, keeping its links,
	// wireless radios and other media; when one cannot be frozen, none stays frozen.
	Pause(ctx context.Context, scenarioID string) error
	// Resume thaws every node of a paused scenario, bringing it back to running; when
	// one cannot be thawed the scenario stays paused. session.ErrNoSpace refuses it while
	// the disk of the scenario's run is too full.
	Resume(ctx context.Context, scenarioID string) error
	// Status reports a scenario's phase and, while it runs, its nodes, its run and its
	// wired links.
	Status(ctx context.Context, scenarioID string) (session.Status, error)
	// Events streams the events of a scenario that is starting, runs or is
	// stopping, from the first of its deploy; the channel closes when it has stopped.
	Events(ctx context.Context, scenarioID string) (<-chan events.Event, error)
	// Logs streams one node's container log, as the node wrote it.
	Logs(ctx context.Context, scenarioID, node string, follow bool, tail int) (io.ReadCloser, error)
	// RestartNode starts one node's container again, after a stop if it runs, and puts
	// the node back on its links, radios and buses.
	RestartNode(ctx context.Context, scenarioID, node string) error
	// StopNode stops one node's container and takes the node off its links, radios and
	// buses; RestartNode starts it again.
	StopNode(ctx context.Context, scenarioID, node string) error
	// ResetNode starts one node again from its image, erasing what it wrote.
	ResetNode(ctx context.Context, scenarioID, node string) error
	// ConditionLink changes, on a running or paused scenario's wired link ending at
	// node's iface, what the frames leaving (outbound) and arriving at
	// (inbound) that endpoint are subjected to, until teardown; nil leaves a
	// direction as it is, and a zero value lifts its conditioning.
	ConditionLink(ctx context.Context, scenarioID, node, iface string, outbound, inbound *schema.Conditioning) error
	// Snapshot saves a vm node's running guest state under name (QEMU savevm);
	// session.ErrInvalidSnapshotName refuses a name QEMU would misread.
	Snapshot(ctx context.Context, scenarioID, node, name string) error
	// RestoreSnapshot loads a vm node's snapshot previously written by
	// Snapshot, replacing its current running state with it;
	// session.ErrSnapshotNotFound answers a name the guest does not hold. A load
	// that fails leaves the node stopped.
	RestoreSnapshot(ctx context.Context, scenarioID, node, name string) error
	// ListSnapshots lists a vm node's snapshots, newest first. They live in
	// the node's temporary disk overlay, so they end when the node stops.
	ListSnapshots(ctx context.Context, scenarioID, node string) ([]session.SnapshotInfo, error)
	// Shell opens an interactive shell inside a node's container, or a vm's serial
	// console; closing it ends what runs in the shell, as a terminal does.
	Shell(ctx context.Context, scenarioID, node string) (session.ShellSession, error)
	// Display opens an interactive bridge onto a vm node's guest framebuffer.
	Display(ctx context.Context, scenarioID, node string) (io.ReadWriteCloser, error)
	// Metrics reports one node's observed resource usage.
	Metrics(ctx context.Context, scenarioID, node string) (session.NodeMetrics, error)
	// ReadSignals returns the signals signalIDs of a running scenario, all of them when
	// there are none, by id and as they are at one instant.
	ReadSignals(ctx context.Context, scenarioID string, signalIDs []string) (map[string]session.Signal, error)
	// ListDockerResources lists every Docker resource on the host, with sizes.
	ListDockerResources(ctx context.Context) (DockerInventory, error)
	// PruneDocker removes the host's unused resources of kind.
	PruneDocker(ctx context.Context, kind DockerResourceKind) (PruneResult, error)
	// RemoveDockerResource removes one host resource of kind by id.
	RemoveDockerResource(ctx context.Context, kind DockerResourceKind, id string) error
	// DownloadDeployLog returns the events of a scenario's last deploy, kept until
	// the next one.
	DownloadDeployLog(ctx context.Context, scenarioID string) ([]events.Event, error)
	// ListObservedRuns lists the observer runs of scenarioID, or of every
	// scenario when it is empty, newest first.
	ListObservedRuns(ctx context.Context, scenarioID string) ([]ObservedRun, error)
	// GetObservedRun returns one observer run with every file of it.
	GetObservedRun(ctx context.Context, scenarioID, runID string) (ObservedRun, []observer.FileInfo, error)
	// DownloadObservedFile opens one file GetObservedRun listed, from its byte offset
	// on.
	DownloadObservedFile(ctx context.Context, scenarioID, runID, path string, offset int64) (io.ReadCloser, error)
	// DownloadObservedRun opens one run whole, as a gzip-compressed tar of
	// its files; a run in progress yields a snapshot.
	DownloadObservedRun(ctx context.Context, scenarioID, runID string) (io.ReadCloser, error)
	// DeleteObservedRuns deletes the runs named in refs, refusing all of
	// them when one is in progress, and returns the bytes freed. One already gone
	// counts as deleted.
	DeleteObservedRuns(ctx context.Context, refs []ObservedRunRef) (int64, error)
	// GetConfig returns the backend's saved configuration and the one the
	// running process uses.
	GetConfig() ConfigView
	// PutConfig sets the scalar fields in updates and the list fields in
	// lists (both keyed by dotted path, such as "logging.level"), removes the
	// map and table entries named by removals, validates the result and saves
	// it to config.toml; it returns what GetConfig then does. The running
	// process keeps its boot configuration until the next restart.
	PutConfig(ctx context.Context, updates map[string]string, lists map[string][]string, removals []string) (ConfigView, error)
}

// Progress is the event stream of a build, a deploy or a destroy, and how the
// operation ended.
type Progress struct {
	// Events carries the operation's progress and closes once it has ended.
	Events <-chan events.Event
	// outcome returns why the operation failed.
	outcome func() error
}

// NewProgress returns the Progress of an operation whose events are events
// and whose failure, once they have closed, outcome returns.
func NewProgress(events <-chan events.Event, outcome func() error) Progress {
	return Progress{Events: events, outcome: outcome}
}

// Err returns, once Events has closed, why the operation failed, nil when it
// succeeded. It wraps session.ErrDockerUnreachable when the Docker daemon could not
// be reached.
func (p Progress) Err() error {
	return p.outcome()
}
