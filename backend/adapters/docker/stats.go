package docker

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"heracles/backend/logging"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
)

// ContainerMetrics is an observed resource snapshot of one container: CPU usage,
// memory, cumulative network bytes, and uptime.
type ContainerMetrics struct {
	// CPUPercent is the container's CPU usage as a percentage of all online CPUs
	// (100 means one full core).
	CPUPercent float64
	// MemBytes is the current memory usage; MemLimitBytes is its limit.
	MemBytes      uint64
	MemLimitBytes uint64
	// NetRxBytes and NetTxBytes are cumulative received/transmitted bytes across
	// every network interface.
	NetRxBytes uint64
	NetTxBytes uint64
	// UptimeSeconds is how long the container has been running.
	UptimeSeconds int64
}

// Stats reports a container's resource metrics from one daemon sample that
// includes the previous one, so CPU usage is a real delta. It blocks about a
// second while the daemon collects both samples.
func (c *Client) Stats(ctx context.Context, id string) (ContainerMetrics, error) {
	info, err := c.api.ContainerInspect(ctx, id, client.ContainerInspectOptions{})
	if err != nil {
		return ContainerMetrics{}, fmt.Errorf("inspect container %s: %w", id, err)
	}
	startedAt := ""
	if info.Container.State != nil {
		startedAt = info.Container.State.StartedAt
	}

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
	metrics := metricsFrom(&s, startedAt, time.Now())
	logging.Trace(ctx, nil, "sampled container stats", "container_id", id, "cpu_percent", metrics.CPUPercent, "mem_bytes", metrics.MemBytes)
	return metrics, nil
}

// metricsFrom assembles a ContainerMetrics from a daemon stats sample and the
// container's RFC3339 start time.
func metricsFrom(s *container.StatsResponse, startedAt string, now time.Time) ContainerMetrics {
	rx, tx := netTotals(s)
	return ContainerMetrics{
		CPUPercent:    cpuPercent(s),
		MemBytes:      s.MemoryStats.Usage,
		MemLimitBytes: s.MemoryStats.Limit,
		NetRxBytes:    rx,
		NetTxBytes:    tx,
		UptimeSeconds: uptimeSeconds(startedAt, now),
	}
}

// cpuPercent computes CPU usage as a percentage of all online CPUs from the
// delta between the current and previous samples, as `docker stats` does; it
// is 0 when either delta is non-positive.
func cpuPercent(s *container.StatsResponse) float64 {
	cpuDelta := float64(s.CPUStats.CPUUsage.TotalUsage) - float64(s.PreCPUStats.CPUUsage.TotalUsage)
	systemDelta := float64(s.CPUStats.SystemUsage) - float64(s.PreCPUStats.SystemUsage)
	if cpuDelta <= 0 || systemDelta <= 0 {
		return 0
	}

	// Older daemons report no online-CPU count
	cpus := float64(s.CPUStats.OnlineCPUs)
	if cpus == 0 {
		cpus = float64(len(s.CPUStats.CPUUsage.PercpuUsage))
	}
	if cpus == 0 {
		cpus = 1
	}

	return (cpuDelta / systemDelta) * cpus * 100
}

// netTotals sums received and transmitted bytes across all of a container's
// network interfaces.
func netTotals(s *container.StatsResponse) (rx, tx uint64) {
	for _, n := range s.Networks {
		rx += n.RxBytes
		tx += n.TxBytes
	}
	return rx, tx
}

// uptimeSeconds is how long the container has been running, from its RFC3339
// start time to now. It is 0 when the time is unset, unparseable, or in the
// future, so an odd clock never yields a negative uptime.
func uptimeSeconds(startedAt string, now time.Time) int64 {
	if startedAt == "" {
		return 0
	}

	t, err := time.Parse(time.RFC3339Nano, startedAt)
	if err != nil || t.IsZero() {
		return 0
	}
	secs := int64(now.Sub(t).Seconds())
	if secs < 0 {
		return 0
	}
	return secs
}
