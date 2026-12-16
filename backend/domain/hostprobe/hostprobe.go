// Package hostprobe is the port through which orchestration reaches the host
// adapter's resource-usage probe, so orchestration never imports
// adapters/host directly.
package hostprobe

import (
	"context"
	"time"

	"heracles/backend/adapters/host"
)

type (
	// Usage is a host-wide CPU and memory snapshot, owned by adapters/host.
	Usage = host.Usage
	// CPUCore is one logical core's busy percentage, owned by adapters/host.
	CPUCore = host.CPUCore
)

// Prober samples host usage; the host adapter's Probe satisfies it.
type Prober interface {
	// Usage samples CPU over sampleWindow and memory at its end; a
	// non-positive window, a cancelled ctx or an unreadable source is an error.
	Usage(ctx context.Context, sampleWindow time.Duration) (Usage, error)
}

// The host adapter's Probe must keep satisfying Prober.
var _ Prober = (*host.Probe)(nil)
