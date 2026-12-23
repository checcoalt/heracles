// Package management implements scenario authoring and the shared libraries
// (node types, protocol types, VM images, uploads) over the scenario store.
package management

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"

	"heracles/backend/config"
	"heracles/backend/domain/deployment"
	"heracles/backend/domain/nodesignals"
	"heracles/backend/domain/openplc"
	"heracles/backend/domain/scenario/storage"
	"heracles/backend/domain/tutorial"
	"heracles/backend/orchestration/events"
	"heracles/backend/orchestration/sources"
	"heracles/backend/schema"
)

var (
	// ErrScenarioExists re-exports storage.ErrExists: the scenario id is
	// taken.
	ErrScenarioExists = storage.ErrExists
	// ErrInvalidScenarioID re-exports storage.ErrInvalidID: the scenario id
	// is empty, too long, or uses disallowed characters.
	ErrInvalidScenarioID = storage.ErrInvalidID
	// ErrScenarioRunning is returned when a scenario is running.
	ErrScenarioRunning = errors.New("scenario is running")
	// ErrNodeTypeExists is returned when a node type already exists.
	ErrNodeTypeExists = errors.New("node type already exists")
	// ErrNodeNotInScenario is returned when a scenario has no node of that name.
	ErrNodeNotInScenario = errors.New("no such node in the scenario")
	// ErrNodeSignals wraps why a node's signals cannot be read from its code.
	ErrNodeSignals = errors.New("the node's signals cannot be read from its code")
	// ErrNodeTypeNotFound is returned when a node type is not found.
	ErrNodeTypeNotFound = errors.New("node type not found")
	// ErrNodeTypeStale re-exports storage.ErrTypeStale: an expected revision
	// that is no longer the type's current one.
	ErrNodeTypeStale = storage.ErrTypeStale
	// ErrScenarioFileNotFound is returned when a src/files/ entry is absent.
	ErrScenarioFileNotFound = errors.New("scenario file not found")
	// ErrNotOpenPLCProgram re-exports openplc.ErrNotProgram.
	ErrNotOpenPLCProgram = openplc.ErrNotProgram
	// ErrOpenPLCCompile re-exports deployment.ErrOpenPLCCompile.
	ErrOpenPLCCompile = deployment.ErrOpenPLCCompile
	// ErrScenarioFileNotText re-exports storage.ErrNotText: the file cannot
	// be read as text.
	ErrScenarioFileNotText = storage.ErrNotText
	// ErrScenarioFileNotEmpty is returned when deleting a non-empty
	// directory under src/files/.
	ErrScenarioFileNotEmpty = errors.New("scenario directory not empty")
	// ErrScenarioFileExists is returned when a src/files/ target exists.
	ErrScenarioFileExists = errors.New("scenario file already exists")
	// ErrScenarioFileUnsafe re-exports storage.ErrUnsafePath: a file path
	// that leaves src/files/, lexically or through a symlink.
	ErrScenarioFileUnsafe = storage.ErrUnsafePath
	// ErrNotInTrash re-exports storage.ErrNotInTrash: no deleted scenario
	// has the name.
	ErrNotInTrash = storage.ErrNotInTrash
	// ErrTemplateNotFound re-exports tutorial.ErrTemplateNotFound: no
	// tutorial chapter embeds the template id.
	ErrTemplateNotFound = tutorial.ErrTemplateNotFound
	// ErrChapterNotFound re-exports tutorial.ErrChapterNotFound: the
	// catalog has no chapter with the slug.
	ErrChapterNotFound = tutorial.ErrChapterNotFound
	// errClosed is returned by WatchNodeTypes once the Library is closed.
	errClosed = errors.New("management: library is closed")
)

// TrashedScenario is storage.TrashedScenario.
type TrashedScenario = storage.TrashedScenario

// RemovalGuard checks, under the scenario lock the caller holds, that a
// scenario may be removed (orchestration/vcs.Service).
type RemovalGuard interface {
	// GuardRemoval refuses while another editing session or unsaved work is
	// open on scenario id, and checks token against the inspected state.
	GuardRemoval(ctx context.Context, id, token, requester string) error
}

// RunningChecker reports whether a scenario is registered in the runtime.
type RunningChecker interface {
	IsRunning(id string) bool
}

// OpenPLCCompiler compiles an OpenPLC Editor project archive into the
// program archive the OpenPLC runtime runs (deployment.OpenPLCCompiler).
type OpenPLCCompiler interface {
	CompileOpenPLCProject(ctx context.Context, project []byte) ([]byte, error)
}

// DiskProbe reads a filesystem's free space (the host adapter's Probe).
type DiskProbe interface {
	// DiskUsage reports the size of the filesystem holding path and the
	// bytes an unprivileged writer can still use on it.
	DiskUsage(ctx context.Context, path string) (total, free uint64, err error)
}

// KVMProbe tells whether the host can run vm nodes under KVM (the
// diagnostics service, through its kvm check).
type KVMProbe interface {
	// KVMUsable reports whether a vm node will find a working KVM.
	KVMUsable(ctx context.Context) bool
}

// Management is the surface for authoring and cataloging scenarios. Every
// read of a scenario's sources returns the revision its content belongs to;
// every mutation requires the revision the caller last saw and returns the
// one it produced.
type Management interface {
	Export(ctx context.Context, scenarioID string, includeSecrets bool) (io.ReadCloser, error)
	BeginUpload(ctx context.Context, kind UploadKind, target string) (string, int, error)
	AppendUpload(ctx context.Context, uploadID string, offset int64, chunk []byte) (int64, error)
	CommitUpload(ctx context.Context, uploadID string) error
	AbortUpload(ctx context.Context, uploadID string) error
	CreateScenario(ctx context.Context, scenarioID, name, description, icon, template string) (string, error)
	DuplicateScenario(ctx context.Context, sourceID, expectedRevision, scenarioID, name string) (string, error)
	Template(ctx context.Context, templateID string) (*schema.Scenario, error)
	Tutorials() []tutorial.Section
	TutorialChapterImages(ctx context.Context, slug string) ([]tutorial.Image, error)
	GetTopology(ctx context.Context, scenarioID string) (schema.Topology, string, error)
	PutTopology(ctx context.Context, scenarioID, expectedRevision string, topology schema.Topology) (string, error)
	Delete(ctx context.Context, scenarioID, expectedRevision, removalToken, editingSession string) error
	ListTrash(ctx context.Context) ([]TrashedScenario, error)
	RestoreFromTrash(ctx context.Context, name, scenarioID string) (string, error)
	PurgeFromTrash(ctx context.Context, name string) error
	UpdateMetadata(ctx context.Context, scenarioID, expectedRevision, description, icon string) (string, error)
	WatchScenario(ctx context.Context, scenarioID string, emit func(sources.Change) error) error
	ListNodeTypes(ctx context.Context, scenarioID string) ([]schema.NodeType, error)
	WatchNodeTypes(ctx context.Context, scenarioID string) (<-chan storage.TypeChangedEvent, error)
	CreateNodeType(ctx context.Context, id string, node schema.Node) error
	UpdateNodeType(ctx context.Context, id, expectedRevision string, node schema.Node) (string, error)
	RenderNodeType(ctx context.Context, id string, node schema.Node) (string, error)
	DeleteNodeType(ctx context.Context, id, expectedRevision string) error
	ListProtocolTypes(ctx context.Context) ([]schema.ProtocolType, error)
	GetScenarioFile(ctx context.Context, scenarioID, srcPath string) (string, string, error)
	PutScenarioFile(ctx context.Context, scenarioID, expectedRevision, srcPath, content string) (string, error)
	DownloadScenarioFile(ctx context.Context, scenarioID, filesPath string) (io.ReadCloser, string, error)
	ListOpenPLCVariables(ctx context.Context, scenarioID, filesPath string) ([]openplc.Variable, error)
	ListNodeSignals(ctx context.Context, scenarioID, node string) ([]nodesignals.Signal, error)
	// ListAllSignals returns the signals of every node that declares some.
	ListAllSignals(ctx context.Context, scenarioID string) ([]NodeSignals, error)
	ListScenarioFiles(ctx context.Context, scenarioID string) ([]storage.FileEntry, string, error)
	UploadScenarioFile(ctx context.Context, scenarioID, expectedRevision, filesPath string, src io.Reader) (string, error)
	DeleteScenarioFile(ctx context.Context, scenarioID, expectedRevision, filesPath string) (string, error)
	MakeScenarioDirectory(ctx context.Context, scenarioID, expectedRevision, filesPath string) (string, error)
	RenameScenarioFile(ctx context.Context, scenarioID, expectedRevision, oldPath, newPath string) (string, error)
	ListVMImages(ctx context.Context) (VMImageListing, error)
	InspectVMImage(ctx context.Context, name string, header []byte) (VMImageInspection, error)
	DeleteVMImage(ctx context.Context, name string) error
}

// Library is the implementation of Management.
type Library struct {
	cfg     *config.AppConfig
	logger  *slog.Logger
	running RunningChecker
	// sources is shared with the orchestrator, so a deploy and a
	// management write never interleave on one scenario.
	sources  *sources.Coordinator
	guard    RemovalGuard
	compiler OpenPLCCompiler
	disk     DiskProbe
	kvm      KVMProbe
	uploads  *uploads
	// vmDetected remembers what each vm image is between listings.
	vmDetected *vmImageCache
	// tutorials locates the templates a scenario can be created from.
	tutorials *tutorial.Catalog

	// The node-type watcher holds an OS resource and a goroutine, so it is
	// started on the first WatchNodeTypes and kept until Close.
	watchMu    sync.Mutex
	watcher    *storage.TypeWatcher
	typeEvents *events.EventBus[storage.TypeChangedEvent]
	closed     bool
}

var _ Management = (*Library)(nil)

// NewLibrary builds a Library over cfg, the runtime registry view, the
// shared source coordinator, the removal guard of linked scenarios, the
// OpenPLC project compiler, the tutorial catalog whose templates a scenario
// can be created from, the probe of the vm library's disk and the probe of
// the host's KVM.
func NewLibrary(cfg *config.AppConfig, logger *slog.Logger, running RunningChecker, coord *sources.Coordinator, guard RemovalGuard, compiler OpenPLCCompiler, tutorials *tutorial.Catalog, disk DiskProbe, kvm KVMProbe) (*Library, error) {
	if cfg == nil || logger == nil || running == nil || coord == nil || guard == nil || compiler == nil || tutorials == nil || disk == nil || kvm == nil {
		return nil, errors.New("management: NewLibrary needs every collaborator")
	}
	return &Library{
		cfg:        cfg,
		logger:     logger,
		running:    running,
		sources:    coord,
		guard:      guard,
		compiler:   compiler,
		disk:       disk,
		kvm:        kvm,
		uploads:    newUploads(cfg.Management),
		tutorials:  tutorials,
		vmDetected: newVMImageCache(),
	}, nil
}

// Close stops the node-type watcher, if one was started, and refuses every
// later WatchNodeTypes; the subscribers' channels then close.
func (o *Library) Close() error {
	o.watchMu.Lock()
	defer o.watchMu.Unlock()
	o.closed = true
	if o.watcher == nil {
		return nil
	}
	err := o.watcher.Close()
	o.watcher, o.typeEvents = nil, nil
	return err
}

// repo returns the process's single scenario repository.
func (o *Library) repo() *storage.Repository {
	return o.sources.Repo()
}
