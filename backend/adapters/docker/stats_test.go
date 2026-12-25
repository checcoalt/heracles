package docker

import (
	"testing"

	"github.com/moby/moby/api/types/container"
)

// sampleStats builds a stats response with a CPU delta of 1/4 of the system
// delta over 2 CPUs (so 50%), and 256 bytes used of 512.
func sampleStats() *container.StatsResponse {
	s := &container.StatsResponse{}
	s.CPUStats.CPUUsage.TotalUsage = 2000
	s.CPUStats.SystemUsage = 10000
	s.CPUStats.OnlineCPUs = 2
	s.PreCPUStats.CPUUsage.TotalUsage = 1000
	s.PreCPUStats.SystemUsage = 6000
	s.MemoryStats.Usage = 256
	s.MemoryStats.Limit = 512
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

// TestMetricsFrom checks the metrics of one sample: the memory leaves out the
// file cache the kernel can reclaim, on either cgroup version, unless the daemon
// reports more of it than is used.
func TestMetricsFrom(t *testing.T) {
	for name, tc := range map[string]struct {
		stats map[string]uint64
		want  uint64
	}{
		"no cache":            {nil, 256},
		"cgroup v2":           {map[string]uint64{"inactive_file": 56}, 200},
		"cgroup v1":           {map[string]uint64{"total_inactive_file": 100, "inactive_file": 56}, 156},
		"more cache than use": {map[string]uint64{"inactive_file": 300}, 256},
	} {
		s := sampleStats()
		s.MemoryStats.Stats = tc.stats
		if got, want := metricsFrom(s), (ContainerMetrics{CPUPercent: 50, OnlineCPUs: 2, MemBytes: tc.want, MemLimitBytes: 512}); got != want {
			t.Errorf("%s: metrics = %+v, want %+v", name, got, want)
		}
	}
}
