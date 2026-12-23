package orchestration

import (
	"context"
	"log/slog"

	"heracles/backend/config"
	"heracles/backend/domain/nodesignals"
	"heracles/backend/domain/openplc"
	"heracles/backend/domain/scenario"
	"heracles/backend/domain/scenario/storage"
	"heracles/backend/domain/tutorial"
	domainvcs "heracles/backend/domain/vcs"
	"heracles/backend/domain/vmimage"
	"heracles/backend/orchestration/management"
	"heracles/backend/orchestration/sources"
)

// NewSourceCoordinator builds the process's single source coordinator over
// cfg's scenario and node-type roots, removing leftover stagings under ctx,
// recovering branch moves through stores, warning on logger about long
// waits for its locks. The composition root hands it to New and
// management.NewLibrary, so deploys and management writes serialize on the
// same per-scenario locks.
func NewSourceCoordinator(ctx context.Context, cfg *config.AppConfig, stores domainvcs.StoreOpener, logger *slog.Logger) (*sources.Coordinator, error) {
	repo := storage.NewRepository(cfg.Paths.ScenariosDir, cfg.Paths.NodeTypesDir, cfg.Paths.CustomNodeTypesDir,
		storage.WithSecretKeys(management.SecretKeysIn(cfg.Paths.ProtocolTypesDir)))
	return sources.New(ctx, repo, stores, logger, cfg.Orchestration.SourceLockWarnAfter)
}

// Source-coordination errors re-exported from the sources subpackage.
var (
	ErrRevisionRequired = sources.ErrRevisionRequired
	ErrStaleRevision    = sources.ErrStaleRevision
	ErrSourceUnstable   = sources.ErrSourceUnstable
	ErrExternalChange   = sources.ErrExternalChange
	ErrTooManyWatchers  = sources.ErrTooManyWatchers
	ErrScenarioRemoved  = sources.ErrScenarioRemoved
)

// SourceChange aliases sources.Change: one step of a watched scenario's
// sources.
type SourceChange = sources.Change

// SourcePart aliases sources.Part: the areas a source change touched.
type SourcePart = sources.Part

// Source areas re-exported from the sources subpackage.
const (
	SourcePartDescriptor = sources.PartDescriptor
	SourcePartFiles      = sources.PartFiles
	SourcePartNodeTypes  = sources.PartNodeTypes
	SourcePartOther      = sources.PartOther
)

// Sentinel errors re-exported from management subpackage.
var (
	ErrScenarioExists       = management.ErrScenarioExists
	ErrInvalidScenarioID    = management.ErrInvalidScenarioID
	ErrScenarioRunning      = management.ErrScenarioRunning
	ErrNodeTypeExists       = management.ErrNodeTypeExists
	ErrNodeTypeNotFound     = management.ErrNodeTypeNotFound
	ErrNodeTypeStale        = management.ErrNodeTypeStale
	ErrVMImageExists        = management.ErrVMImageExists
	ErrVMImageNotFound      = management.ErrVMImageNotFound
	ErrVMImageHeaderTooLong = management.ErrVMImageHeaderTooLong
	ErrScenarioFileNotFound = management.ErrScenarioFileNotFound
	ErrScenarioFileNotEmpty = management.ErrScenarioFileNotEmpty
	ErrScenarioFileNotText  = management.ErrScenarioFileNotText
	ErrScenarioFileExists   = management.ErrScenarioFileExists
	ErrScenarioFileUnsafe   = management.ErrScenarioFileUnsafe
	ErrTemplateNotFound     = management.ErrTemplateNotFound
	ErrChapterNotFound      = management.ErrChapterNotFound
	ErrNotInTrash           = management.ErrNotInTrash
	ErrNotOpenPLCProgram    = management.ErrNotOpenPLCProgram
	ErrOpenPLCCompile       = management.ErrOpenPLCCompile
	ErrUploadNotFound       = management.ErrUploadNotFound
	ErrUploadOffset         = management.ErrUploadOffset
	ErrNodeNotInScenario    = management.ErrNodeNotInScenario
	ErrNodeSignals          = management.ErrNodeSignals
)

// UploadKind aliases management.UploadKind.
type UploadKind = management.UploadKind

// Upload kinds re-exported from management subpackage.
const (
	UploadKindScenarioImport = management.UploadKindScenarioImport
	UploadKindVMImage        = management.UploadKindVMImage
)

// FileEntry aliases storage.FileEntry.
type FileEntry = storage.FileEntry

// ValidScenarioID reports whether id is a valid scenario identifier.
func ValidScenarioID(id string) bool {
	return scenario.ValidID(id)
}

// TutorialSection aliases tutorial.Section.
type TutorialSection = tutorial.Section

// TutorialChapter aliases tutorial.Chapter.
type TutorialChapter = tutorial.Chapter

// TutorialImage aliases tutorial.Image.
type TutorialImage = tutorial.Image

// OpenPLCVariable aliases openplc.Variable.
type OpenPLCVariable = openplc.Variable

// NodeSignal aliases nodesignals.Signal.
type NodeSignal = nodesignals.Signal

// NodeSignals aliases management.NodeSignals.
type NodeSignals = management.NodeSignals

// SignalDirection aliases nodesignals.Direction.
type SignalDirection = nodesignals.Direction

// Signal directions re-exported from domain/nodesignals.
const (
	SignalDirectionInput  = nodesignals.DirectionInput
	SignalDirectionOutput = nodesignals.DirectionOutput
	SignalDirectionMemory = nodesignals.DirectionMemory
)

// TypeChangedEvent aliases storage.TypeChangedEvent.
type TypeChangedEvent = storage.TypeChangedEvent

// Management aliases management.Management.
type Management = management.Management

// VMImage aliases management.VMImage.
type VMImage = management.VMImage

// VMImageListing aliases management.VMImageListing.
type VMImageListing = management.VMImageListing

// VMImageInspection aliases management.VMImageInspection.
type VMImageInspection = management.VMImageInspection

// VMImageUser aliases management.VMImageUser.
type VMImageUser = management.VMImageUser

// VMImageUserKind aliases management.VMImageUserKind.
type VMImageUserKind = management.VMImageUserKind

// VM image user kinds re-exported from management subpackage.
const (
	VMImageUserNodeType = management.VMImageUserNodeType
	VMImageUserScenario = management.VMImageUserScenario
)

// VMImageInfo aliases vmimage.Info: what a vm image's first bytes say.
type VMImageInfo = vmimage.Info

// VMImageFormat aliases vmimage.Format.
type VMImageFormat = vmimage.Format

// VM image formats re-exported from the vmimage package.
const (
	VMImageFormatUnknown = vmimage.FormatUnknown
	VMImageFormatQcow2   = vmimage.FormatQcow2
	VMImageFormatELF     = vmimage.FormatELF
	VMImageFormatISO     = vmimage.FormatISO
	VMImageFormatRaw     = vmimage.FormatRaw
	VMImageFormatVMDK    = vmimage.FormatVMDK
	VMImageFormatVDI     = vmimage.FormatVDI
	VMImageFormatVHDX    = vmimage.FormatVHDX
	VMImageFormatGzip    = vmimage.FormatGzip
	VMImageFormatXZ      = vmimage.FormatXZ
	VMImageFormatZstd    = vmimage.FormatZstd
	VMImageFormatLinux   = vmimage.FormatLinuxKernel
)

// VMImageRole aliases vmimage.Role.
type VMImageRole = vmimage.Role

// VM image roles re-exported from the vmimage package.
const (
	VMImageRoleDisk   = vmimage.RoleDisk
	VMImageRoleKernel = vmimage.RoleKernel
	VMImageRoleUSB    = vmimage.RoleUSB
)

// VMImageFix aliases vmimage.Fix.
type VMImageFix = vmimage.Fix

// VM image fixes re-exported from the vmimage package.
const (
	VMImageFixNone       = vmimage.FixNone
	VMImageFixConvert    = vmimage.FixConvert
	VMImageFixFlatten    = vmimage.FixFlatten
	VMImageFixDecompress = vmimage.FixDecompress
)
