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
	"heracles/backend/domain/scenario"
	"heracles/backend/domain/scenario/storage"
	"heracles/backend/domain/tutorial"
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
	// ErrInvalidContent re-exports scenario.ErrInvalidContent: what the caller
	// asked to store is refused.
	ErrInvalidContent = scenario.ErrInvalidContent
	// ErrNodeTypeExists re-exports storage.ErrTypeExists: the node type id is
	// taken.
	ErrNodeTypeExists = storage.ErrTypeExists
	// ErrNodeNotInScenario is returned when a scenario has no node of that name.
	ErrNodeNotInScenario = errors.New("no such node in the scenario")
	// ErrNodeTypeNotFound is returned when a node type is not found.
	ErrNodeTypeNotFound = errors.New("node type not found")
	// ErrNodeTypeStale re-exports storage.ErrTypeStale: an expected revision
	// that is no longer the type's current one.
	ErrNodeTypeStale = storage.ErrTypeStale
	// ErrScenarioFileNotFound re-exports storage.ErrFileNotFound: nothing is at
	// a path of src/files/.
	ErrScenarioFileNotFound = storage.ErrFileNotFound
	// ErrScenarioFileNotEditable re-exports storage.ErrNotEditable: the file is
	// not text an editor could save back.
	ErrScenarioFileNotEditable = storage.ErrNotEditable
	// ErrScenarioFileNotEmpty re-exports storage.ErrDirNotEmpty: the directory
	// to delete has entries.
	ErrScenarioFileNotEmpty = storage.ErrDirNotEmpty
	// ErrScenarioFileExists re-exports storage.ErrFileExists: the target is
	// taken.
	ErrScenarioFileExists = storage.ErrFileExists
	// ErrScenarioFileUnsafe re-exports storage.ErrUnsafePath: a path that names
	// no entry of src/files/.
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
)

// TrashedScenario is storage.TrashedScenario.
type TrashedScenario = storage.TrashedScenario

// FileEntry is storage.SourceEntry.
type FileEntry = storage.SourceEntry

// FileListing is what a scenario's src/files/ holds.
type FileListing struct {
	// Entries are its files and directories, sorted by path.
	Entries []FileEntry
	// MaxFileBytes is the largest file a write takes, and an editor reads.
	MaxFileBytes int64
}

// RemovalGuard decides whether a scenario may be removed
// (orchestration/vcs.Service).
type RemovalGuard interface {
	// GuardRemoval runs remove, after clearing what the last run of scenario id left
	// on the host, unless the scenario is deployed or is sending something to GitHub. The caller holds the scenario lock.
	GuardRemoval(ctx context.Context, id string, remove func() error) error
}

// OpenPLCCompiler returns the program the OpenPLC runtime runs out of an
// openplc node's archive, compiling an Editor project
// (deployment.OpenPLCCompiler).
type OpenPLCCompiler interface {
	OpenPLCProgram(ctx context.Context, archive []byte) ([]byte, error)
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
	// KVMUsable reports whether a vm node finds the KVM device, as the last run
	// of the check found it.
	KVMUsable() bool
}

// Management is the surface for authoring and cataloging scenarios. Every
// read of a scenario's sources returns the revision its content belongs to;
// every mutation requires the revision the caller last saw and returns the
// one it produced.
type Management interface {
	Export(ctx context.Context, scenarioID string, includeSecrets bool) (io.ReadCloser, error)
	BeginImport(ctx context.Context, scenarioID string, size int64) (string, int, error)
	BeginVMImageUpload(ctx context.Context, name string, size int64) (string, int, error)
	AppendUpload(ctx context.Context, uploadID string, offset int64, chunk []byte) error
	CommitUpload(ctx context.Context, uploadID string) ([]string, error)
	AbortUpload(ctx context.Context, uploadID string) error
	CreateScenario(ctx context.Context, scenarioID, name, description, icon, template string) error
	DuplicateScenario(ctx context.Context, sourceID, scenarioID, name string) error
	Template(ctx context.Context, templateID string) (*schema.Scenario, error)
	Tutorials() []tutorial.Section
	TutorialChapterImages(slug string) ([]tutorial.Image, error)
	GetScenario(ctx context.Context, scenarioID string) (*schema.Scenario, string, error)
	PutTopology(ctx context.Context, scenarioID, expectedRevision string, topology schema.Topology) (string, error)
	Delete(ctx context.Context, scenarioID, expectedRevision string) error
	ListTrash(ctx context.Context) ([]TrashedScenario, error)
	RestoreFromTrash(ctx context.Context, name, scenarioID string) error
	PurgeFromTrash(ctx context.Context, name string) error
	UpdateMetadata(ctx context.Context, scenarioID, expectedRevision, description, icon string) (string, error)
	WatchScenario(ctx context.Context, scenarioID string, emit func(revision string) error) error
	ListNodeTypes(ctx context.Context) ([]schema.NodeType, error)
	CreateNodeType(ctx context.Context, id string, node schema.Node) error
	UpdateNodeType(ctx context.Context, id, expectedRevision string, node schema.Node) (string, error)
	RenderNodeType(ctx context.Context, id string, node schema.Node) (string, error)
	DeleteNodeType(ctx context.Context, id, expectedRevision string) error
	ProtocolTypes() []schema.ProtocolType
	GetScenarioFile(ctx context.Context, scenarioID, path string) (string, string, error)
	PutScenarioFile(ctx context.Context, scenarioID, expectedRevision, path string, content []byte) (string, error)
	DownloadScenarioFile(ctx context.Context, scenarioID, path string) (io.ReadCloser, error)
	ListNodeSignals(ctx context.Context, scenarioID, node string) ([]NodeSignals, error)
	ListScenarioFiles(ctx context.Context, scenarioID string) (FileListing, string, error)
	DeleteScenarioFile(ctx context.Context, scenarioID, expectedRevision, path string) (string, error)
	MakeScenarioDirectory(ctx context.Context, scenarioID, expectedRevision, path string) (string, error)
	RenameScenarioFile(ctx context.Context, scenarioID, expectedRevision, oldPath, newPath string) (string, error)
	ListVMImages(ctx context.Context) (VMImageListing, error)
	InspectVMImage(ctx context.Context, name string, header []byte) (VMImageInspection, error)
	DeleteVMImage(ctx context.Context, name string) error
}

// Library is the implementation of Management.
type Library struct {
	cfg    *config.AppConfig
	logger *slog.Logger
	// sources is shared with the orchestrator, so a deploy and a
	// management write never interleave on one scenario.
	sources  *sources.Coordinator
	guard    RemovalGuard
	compiler OpenPLCCompiler
	disk     DiskProbe
	kvm      KVMProbe
	uploads  *uploads
	// types serializes the writes to the custom node types.
	types sync.Mutex
	// tutorials locates the templates a scenario can be created from.
	tutorials *tutorial.Catalog
}

var _ Management = (*Library)(nil)

// NewLibrary builds a Library over cfg, the shared source coordinator, the
// guard of a scenario's removal, the OpenPLC project compiler, the tutorial
// catalog whose templates a scenario can be created from, the probe of the
// disks uploads are staged on and the probe of the host's KVM. It removes the
// uploads an earlier run left, so one Library at a time serves a home.
func NewLibrary(cfg *config.AppConfig, logger *slog.Logger, coord *sources.Coordinator, guard RemovalGuard, compiler OpenPLCCompiler, tutorials *tutorial.Catalog, disk DiskProbe, kvm KVMProbe) (*Library, error) {
	if cfg == nil || logger == nil || coord == nil || guard == nil || compiler == nil || tutorials == nil || disk == nil || kvm == nil {
		return nil, errors.New("management: NewLibrary needs every collaborator")
	}
	removeLeftoverUploads(logger, cfg.Management.UploadDir, cfg.Paths.VMDir)
	return &Library{
		cfg:       cfg,
		logger:    logger,
		sources:   coord,
		guard:     guard,
		compiler:  compiler,
		disk:      disk,
		kvm:       kvm,
		uploads:   &uploads{sessions: map[string]*uploadSession{}, limits: cfg.Management},
		tutorials: tutorials,
	}, nil
}

// repo returns the process's single scenario repository.
func (o *Library) repo() *storage.Repository {
	return o.sources.Repo()
}
