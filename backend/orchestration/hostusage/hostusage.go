// Package hostusage samples the host's CPU, memory and scenarios disk for the
// resource usage panel.
package hostusage

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"time"

	"heracles/backend/logging"
)

// Usage is a snapshot of how busy the host is.
type Usage struct {
	// CPUPercent is the busy time of all cores together, 0 to 100.
	CPUPercent float64
	// CPUCores is the per-core breakdown, ordered by Index.
	CPUCores []CPUCore
	// MemUsedBytes and MemTotalBytes are the host's used and total memory.
	MemUsedBytes, MemTotalBytes uint64
	// Disk is the filesystem that holds the scenarios, nil when it cannot be
	// read.
	Disk *Disk
}

// CPUCore is one logical core's usage over the sampled window.
type CPUCore struct {
	// Index is the core's number; an offline core leaves a gap.
	Index int
	// Percent is the core's busy time as a percentage of the window.
	Percent float64
}

// Disk is the size of a filesystem and what is left of it, in bytes.
type Disk struct {
	Total uint64
	// Free is the space an unprivileged writer can still use.
	Free uint64
	// MinFree is Config.MinFreeBytes.
	MinFree uint64
}

// Probe is the slice of the host adapter the service reads.
type Probe interface {
	// CPU samples the busy percentage of all cores together and of each one by
	// number over window; a cancelled ctx is an error.
	CPU(ctx context.Context, window time.Duration) (percent float64, cores map[int]float64, err error)
	// Memory returns the used and total memory in bytes.
	Memory(ctx context.Context) (used, total uint64, err error)
	// DiskUsage reports the size of the filesystem holding path and the
	// bytes an unprivileged writer can still use on it.
	DiskUsage(ctx context.Context, path string) (total, free uint64, err error)
}

// Config carries the service's settings from config.toml.
type Config struct {
	// SampleWindow is the interval between the two CPU counter reads a
	// percentage is derived from.
	SampleWindow time.Duration
	// ScenariosDir is the directory whose filesystem is measured.
	ScenariosDir string
	// MinFreeBytes is the free space on it below which diagnostics warns.
	MinFreeBytes uint64
}

// Service samples host-wide resource usage.
type Service struct {
	cfg   Config
	probe Probe
}

// New builds a Service over the given configuration and probe.
func New(cfg Config, probe Probe) *Service {
	return &Service{cfg: cfg, probe: probe}
}

// Sample returns one host-wide snapshot, blocking for the configured sample
// window. A CPU or memory probe failure, including a cancelled ctx, is
// returned wrapped; a disk that cannot be read only leaves its figures out.
func (s *Service) Sample(ctx context.Context) (Usage, error) {
	percent, cores, err := s.probe.CPU(ctx, s.cfg.SampleWindow)
	if err != nil {
		return Usage{}, fmt.Errorf("sample host cpu: %w", err)
	}
	u := Usage{CPUPercent: percent}
	for _, i := range slices.Sorted(maps.Keys(cores)) {
		u.CPUCores = append(u.CPUCores, CPUCore{Index: i, Percent: cores[i]})
	}
	if u.MemUsedBytes, u.MemTotalBytes, err = s.probe.Memory(ctx); err != nil {
		return Usage{}, fmt.Errorf("sample host memory: %w", err)
	}
	total, free, err := s.probe.DiskUsage(ctx, s.cfg.ScenariosDir)
	if err != nil {
		logging.FromContext(ctx, nil).Debug("host usage without its disk figures", "error", err)
		return u, nil
	}
	u.Disk = &Disk{Total: total, Free: free, MinFree: s.cfg.MinFreeBytes}
	return u, nil
}
