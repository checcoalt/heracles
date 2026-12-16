package docker

import (
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
)

// sampleStats builds a stats response with a CPU delta of 1/4 of the system
// delta over 2 CPUs (so 50%), 256 MiB used of 512, and two network interfaces.
func sampleStats() *container.StatsResponse {
	s := &container.StatsResponse{}
	s.CPUStats.CPUUsage.TotalUsage = 2000
	s.CPUStats.SystemUsage = 10000
	s.CPUStats.OnlineCPUs = 2
	s.PreCPUStats.CPUUsage.TotalUsage = 1000
	s.PreCPUStats.SystemUsage = 6000
	s.MemoryStats.Usage = 256
	s.MemoryStats.Limit = 512
	s.Networks = map[string]container.NetworkStats{
		"eth0": {RxBytes: 100, TxBytes: 40},
		"eth1": {RxBytes: 5, TxBytes: 2},
	}
	return s
}

// TestCPUPercent checks the delta formula and the non-positive-delta guard.
func TestCPUPercent(t *testing.T) {
	// cpuDelta=1000, systemDelta=4000, cpus=2 -> (1000/4000)*2*100 = 50.
	if got := cpuPercent(sampleStats()); got != 50 {
		t.Errorf("cpuPercent = %v, want 50", got)
	}
	// A missing previous sample (zero deltas guard) reports 0, not a spike.
	flat := &container.StatsResponse{}
	flat.CPUStats.CPUUsage.TotalUsage = 5000
	if got := cpuPercent(flat); got != 0 {
		t.Errorf("cpuPercent(no prev) = %v, want 0", got)
	}
}

// TestCPUPercentFallsBackToPercpu checks the per-CPU list sizes the core count when OnlineCPUs is 0.
func TestCPUPercentFallsBackToPercpu(t *testing.T) {
	s := sampleStats()
	s.CPUStats.OnlineCPUs = 0
	s.CPUStats.CPUUsage.PercpuUsage = []uint64{1, 1, 1, 1} // 4 CPUs
	// (1000/4000)*4*100 = 100.
	if got := cpuPercent(s); got != 100 {
		t.Errorf("cpuPercent(percpu fallback) = %v, want 100", got)
	}
}

// TestCPUPercentFallsBackToOneCPU checks a stats sample reporting neither
// OnlineCPUs nor a per-CPU usage breakdown still yields a usable percentage,
// treating the host as a single CPU rather than dividing by zero.
func TestCPUPercentFallsBackToOneCPU(t *testing.T) {
	s := sampleStats()
	s.CPUStats.OnlineCPUs = 0
	s.CPUStats.CPUUsage.PercpuUsage = nil
	// (1000/4000)*1*100 = 25.
	if got := cpuPercent(s); got != 25 {
		t.Errorf("cpuPercent(no cpu count at all) = %v, want 25", got)
	}
}

// TestNetTotals checks byte counters are summed across interfaces.
func TestNetTotals(t *testing.T) {
	rx, tx := netTotals(sampleStats())
	if rx != 105 || tx != 42 {
		t.Errorf("netTotals = %d/%d, want 105/42", rx, tx)
	}
}

// TestUptimeSeconds checks unset, malformed and future start times give 0.
func TestUptimeSeconds(t *testing.T) {
	now := time.Date(2026, 6, 27, 12, 0, 30, 0, time.UTC)
	started := now.Add(-30 * time.Second).Format(time.RFC3339Nano)
	if got := uptimeSeconds(started, now); got != 30 {
		t.Errorf("uptimeSeconds = %d, want 30", got)
	}
	if got := uptimeSeconds("", now); got != 0 {
		t.Errorf("uptimeSeconds(unset) = %d, want 0", got)
	}
	if got := uptimeSeconds("not-a-time", now); got != 0 {
		t.Errorf("uptimeSeconds(bad) = %d, want 0", got)
	}
	// A start time in the future yields 0, never negative.
	future := now.Add(time.Minute).Format(time.RFC3339Nano)
	if got := uptimeSeconds(future, now); got != 0 {
		t.Errorf("uptimeSeconds(future) = %d, want 0", got)
	}
	// Docker's zero-time sentinel for a container that was created but never
	// started; without the IsZero guard this overflows time.Duration and
	// yields a huge bogus uptime instead of 0.
	if got := uptimeSeconds("0001-01-01T00:00:00Z", now); got != 0 {
		t.Errorf("uptimeSeconds(zero sentinel) = %d, want 0", got)
	}
}

// TestMetricsFrom checks every metric is assembled from one sample.
func TestMetricsFrom(t *testing.T) {
	now := time.Now()
	started := now.Add(-10 * time.Second).Format(time.RFC3339Nano)
	m := metricsFrom(sampleStats(), started, now)
	if m.CPUPercent != 50 || m.MemBytes != 256 || m.MemLimitBytes != 512 {
		t.Errorf("metrics cpu/mem wrong: %+v", m)
	}
	if m.NetRxBytes != 105 || m.NetTxBytes != 42 || m.UptimeSeconds != 10 {
		t.Errorf("metrics net/uptime wrong: %+v", m)
	}
}
