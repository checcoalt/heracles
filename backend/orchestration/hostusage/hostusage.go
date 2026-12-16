// Package hostusage samples host-wide CPU and memory usage for the resource
// usage panel, through the domain/hostprobe port.
package hostusage

import (
	"context"
	"fmt"
	"time"

	"heracles/backend/domain/hostprobe"
)

type (
	// Usage is a snapshot of host-wide CPU and memory usage.
	Usage = hostprobe.Usage
	// CPUCore is one logical core's usage over the sampled window.
	CPUCore = hostprobe.CPUCore
)

// Config carries the service's settings from config.toml.
type Config struct {
	// SampleWindow is the interval between the two CPU counter reads a
	// percentage is derived from.
	SampleWindow time.Duration
}

// Service samples host-wide resource usage.
type Service struct {
	cfg   Config
	probe hostprobe.Prober
}

// New builds a Service over the given configuration and probe.
func New(cfg Config, probe hostprobe.Prober) *Service {
	return &Service{cfg: cfg, probe: probe}
}

// Sample returns one host-wide CPU and memory snapshot, blocking for the
// configured sample window. A probe failure, including a cancelled ctx, is
// returned wrapped.
func (s *Service) Sample(ctx context.Context) (Usage, error) {
	u, err := s.probe.Usage(ctx, s.cfg.SampleWindow)
	if err != nil {
		return Usage{}, fmt.Errorf("sample host usage: %w", err)
	}
	return u, nil
}
