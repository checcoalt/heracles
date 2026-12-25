package orchestration

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"

	"heracles/backend/config"
	"heracles/backend/domain/nodesignals"
	"heracles/backend/domain/scenario"
	"heracles/backend/domain/scenario/storage"
	"heracles/backend/domain/tutorial"
	domainvcs "heracles/backend/domain/vcs"
	"heracles/backend/domain/vmimage"
	"heracles/backend/orchestration/sources"
)

// NewSourceCoordinator builds the process's single source coordinator over
// cfg's scenario and node-type roots and its protocol library, which it reads
// here, once, refusing a missing or invalid one. It removes leftover stagings
// under ctx, recovers branch moves through stores and warns on logger about
// long waits for its locks. The composition root hands it to New and
// management.NewLibrary, so deploys and management writes serialize on the
// same per-scenario locks.
func NewSourceCoordinator(ctx context.Context, cfg *config.AppConfig, stores domainvcs.StoreOpener, logger *slog.Logger) (*sources.Coordinator, error) {
	protocols, err := storage.ReadProtocols(ctx, cfg.Paths.ProtocolTypesDir)
	if err != nil {
		return nil, err
	}
	root, err := filepath.Abs(cfg.Paths.ScenariosDir)
	if err != nil {
		return nil, fmt.Errorf("resolve the scenarios directory: %w", err)
	}
	repo := storage.NewRepository(root, cfg.Paths.NodeTypesDir, cfg.Paths.CustomNodeTypesDir, protocols)
	return sources.New(ctx, repo, stores, logger, cfg.Orchestration.SourceLockWarnAfter)
}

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

// NodeSignal aliases nodesignals.Signal.
type NodeSignal = nodesignals.Signal

// SignalDirection aliases nodesignals.Direction.
type SignalDirection = nodesignals.Direction

// Signal directions re-exported from domain/nodesignals.
const (
	SignalDirectionInput  = nodesignals.DirectionInput
	SignalDirectionOutput = nodesignals.DirectionOutput
	SignalDirectionMemory = nodesignals.DirectionMemory
)

// VMImageInfo aliases vmimage.Info: what a vm image's first bytes say.
type VMImageInfo = vmimage.Info

// VMImageFile aliases vmimage.File: a vm image as it is on disk.
type VMImageFile = vmimage.File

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
