package docker

import (
	"context"
	"encoding/json"
	"fmt"

	"heracles/backend/logging"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
)

// ContainerMetrics is an observed snapshot of what one container uses, in the
// numbers `docker stats` shows.
type ContainerMetrics struct {
	// CPUPercent is the container's CPU usage as a percentage of one core: two
	// full cores are 200.
	CPUPercent float64
	// OnlineCPUs is how many cores the host has, zero for a stopped container.
	OnlineCPUs uint32
	// MemBytes is the current memory usage without the file cache the kernel can
	// reclaim; MemLimitBytes is its limit, the host's memory when it has none.
	MemBytes      uint64
	MemLimitBytes uint64
}

// Stats reports a container's resource metrics from one daemon sample that
// includes the previous one, so CPU usage is a real delta. It blocks about a
// second while the daemon collects both samples.
func (c *Client) Stats(ctx context.Context, id string) (ContainerMetrics, error) {
	res, err := c.api.ContainerStats(ctx, id, client.ContainerStatsOptions{
		Stream:                false,
		IncludePreviousSample: true,
	})
	if err != nil {
		return ContainerMetrics{}, fmt.Errorf("stats for container %s: %w", id, err)
	}
	defer func() { _ = res.Body.Close() }()

	var s container.StatsResponse
	if err := json.NewDecoder(res.Body).Decode(&s); err != nil {
		return ContainerMetrics{}, fmt.Errorf("decode stats for container %s: %w", id, err)
	}
	metrics := metricsFrom(&s)
	logging.Trace(ctx, nil, "sampled container stats", "container_id", id, "cpu_percent", metrics.CPUPercent, "mem_bytes", metrics.MemBytes)
	return metrics, nil
}

// metricsFrom assembles a ContainerMetrics from a daemon stats sample.
func metricsFrom(s *container.StatsResponse) ContainerMetrics {
	return ContainerMetrics{
		CPUPercent:    cpuPercent(s),
		OnlineCPUs:    s.CPUStats.OnlineCPUs,
		MemBytes:      memoryInUse(s.MemoryStats),
		MemLimitBytes: s.MemoryStats.Limit,
	}
}

// memoryInUse is the memory usage without the inactive file cache, which cgroup v1
// reports as total_inactive_file and v2 as inactive_file.
func memoryInUse(m container.MemoryStats) uint64 {
	cache, v1 := m.Stats["total_inactive_file"]
	if !v1 {
		cache = m.Stats["inactive_file"]
	}
	if cache > m.Usage {
		return m.Usage
	}
	return m.Usage - cache
}

// cpuPercent computes CPU usage as a percentage of one core from the delta
// between the current and previous samples; it is 0 when either delta is
// non-positive, as for a stopped container.
func cpuPercent(s *container.StatsResponse) float64 {
	cpuDelta := float64(s.CPUStats.CPUUsage.TotalUsage) - float64(s.PreCPUStats.CPUUsage.TotalUsage)
	systemDelta := float64(s.CPUStats.SystemUsage) - float64(s.PreCPUStats.SystemUsage)
	if cpuDelta <= 0 || systemDelta <= 0 {
		return 0
	}
	return cpuDelta / systemDelta * float64(s.CPUStats.OnlineCPUs) * 100
}
