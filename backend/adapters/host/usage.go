package host

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"heracles/backend/logging"
)

// CPUCore is one logical core's busy percentage over the sampled window.
type CPUCore struct {
	// Index is the core's number, as in /proc/stat ("cpu0" -> 0).
	Index int
	// Percent is the core's busy time as a percentage of the window.
	Percent float64
}

// Usage is a snapshot of host-wide CPU and memory usage.
type Usage struct {
	// CPUPercent is the aggregate busy percentage across all cores.
	CPUPercent float64
	// CPUCores is the per-core breakdown, ordered by Index.
	CPUCores []CPUCore
	// MemUsedBytes is MemTotal minus MemAvailable.
	MemUsedBytes uint64
	// MemTotalBytes is MemTotal.
	MemTotalBytes uint64
}

// cpuSample is one core's cumulative tick counters at a point in time.
type cpuSample struct {
	// busy is user+nice+system+irq+softirq+steal, which never decreases.
	busy uint64
	// idle is idle+iowait; iowait may decrease.
	idle uint64
}

// memUsage is the host's used and total memory in bytes.
type memUsage struct {
	// used is MemTotal minus MemAvailable.
	used uint64
	// total is MemTotal.
	total uint64
}

// Usage samples host CPU over sampleWindow and memory at its end; a
// non-positive window, a cancelled ctx or an unreadable file is an error.
func (p *Probe) Usage(ctx context.Context, sampleWindow time.Duration) (Usage, error) {
	if sampleWindow <= 0 {
		return Usage{}, fmt.Errorf("sample window must be positive, got %s", sampleWindow)
	}
	cpuPercent, cores, err := p.sampleCPU(ctx, sampleWindow)
	if err != nil {
		return Usage{}, err
	}
	mem, err := parseFile(p.paths.procMeminfo, parseMemUsage)
	if err != nil {
		return Usage{}, err
	}
	logging.Trace(ctx, nil, "sampled host resource usage",
		"cpu_percent", cpuPercent, "cores", len(cores),
		"mem_used_bytes", mem.used, "mem_total_bytes", mem.total)
	return Usage{CPUPercent: cpuPercent, CPUCores: cores, MemUsedBytes: mem.used, MemTotalBytes: mem.total}, nil
}

// sampleCPU reads /proc/stat twice, window apart, and returns the aggregate
// and per-core busy percentage between the two reads.
func (p *Probe) sampleCPU(ctx context.Context, window time.Duration) (float64, []CPUCore, error) {
	before, err := parseFile(p.paths.procStat, parseCPUSamples)
	if err != nil {
		return 0, nil, err
	}
	if err := waitWindow(ctx, window); err != nil {
		return 0, nil, err
	}
	after, err := parseFile(p.paths.procStat, parseCPUSamples)
	if err != nil {
		return 0, nil, err
	}
	return cpuUsageFromSamples(ctx, before, after)
}

// waitWindow waits d, or returns ctx's error if it ends first.
func waitWindow(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// parseCPUSamples returns one sample per cpuN line keyed by N, skipping the
// aggregate line; no per-core line is an error. It stops after the per-core
// block, so an over-long intr line after it does not fail the read.
func parseCPUSamples(r io.Reader) (map[int]cpuSample, error) {
	samples := make(map[int]cpuSample)
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) == 0 {
			continue
		}
		// Stop at the first other line once the per-core block was read
		label := fields[0]
		idxStr, isCPU := strings.CutPrefix(label, "cpu")
		if !isCPU {
			if len(samples) > 0 {
				break
			}
			continue
		}
		idx, err := strconv.Atoi(idxStr)
		if err != nil {
			continue
		}
		sample, err := parseCPUFields(fields[1:])
		if err != nil {
			return nil, fmt.Errorf("parse %s line: %w", label, err)
		}
		samples[idx] = sample
	}
	// An over-long line after the per-core block ends the read early
	if err := scanner.Err(); err != nil && (len(samples) == 0 || !errors.Is(err, bufio.ErrTooLong)) {
		return nil, fmt.Errorf("read cpu samples: %w", err)
	}
	if len(samples) == 0 {
		return nil, errors.New("no per-core CPU lines found in /proc/stat")
	}
	return samples, nil
}

// parseCPUFields reads the first eight tick columns of a /proc/stat CPU line
// (user nice system idle iowait irq softirq steal) into a sample; guest
// columns are already inside user and nice.
func parseCPUFields(fields []string) (cpuSample, error) {
	const minFields, idleCol, iowaitCol = 8, 3, 4
	if len(fields) < minFields {
		return cpuSample{}, fmt.Errorf("expected at least %d tick columns, got %d", minFields, len(fields))
	}
	var s cpuSample
	for i := range minFields {
		v, err := strconv.ParseUint(fields[i], 10, 64)
		if err != nil {
			return cpuSample{}, fmt.Errorf("parse tick column %d (%q): %w", i, fields[i], err)
		}
		if i == idleCol || i == iowaitCol {
			s.idle += v
		} else {
			s.busy += v
		}
	}
	return s, nil
}

// cpuUsageFromSamples returns the aggregate and per-core busy percentage
// between two samples. A core missing from either sample, or whose busy
// counter decreased, is skipped; a decreasing idle counter counts as no idle
// time. None left is an error.
func cpuUsageFromSamples(ctx context.Context, before, after map[int]cpuSample) (aggregatePercent float64, cores []CPUCore, err error) {
	var busyTotal, idleTotal uint64
	for _, idx := range slices.Sorted(maps.Keys(after)) {
		b, ok := before[idx]
		a := after[idx]
		if !ok || a.busy < b.busy {
			logging.Trace(ctx, nil, "skipped core without a usable delta", "core", idx)
			continue
		}
		busy := a.busy - b.busy
		var idle uint64
		if a.idle > b.idle {
			idle = a.idle - b.idle
		}
		busyTotal += busy
		idleTotal += idle
		cores = append(cores, CPUCore{Index: idx, Percent: percentBusy(busy, idle)})
	}
	if len(cores) == 0 {
		return 0, nil, errors.New("no CPU core present in both samples with a non-decreasing counter")
	}
	return percentBusy(busyTotal, idleTotal), cores, nil
}

// percentBusy converts a busy/idle tick delta pair into a busy percentage, 0
// when the window produced no ticks.
func percentBusy(busyDelta, idleDelta uint64) float64 {
	total := busyDelta + idleDelta
	if total == 0 {
		return 0
	}
	return float64(busyDelta) / float64(total) * 100
}

// parseMemUsage returns used (MemTotal minus MemAvailable, as free reports)
// and total memory in bytes; a missing or malformed field is an error.
func parseMemUsage(r io.Reader) (memUsage, error) {
	var total, available uint64
	var err error
	var haveTotal, haveAvailable bool
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 2 {
			continue
		}
		// Keep MemTotal and MemAvailable, in kB
		switch key := strings.TrimSuffix(fields[0], ":"); key {
		case "MemTotal":
			if total, err = parseKiB(key, fields[1]); err != nil {
				return memUsage{}, err
			}
			haveTotal = true
		case "MemAvailable":
			if available, err = parseKiB(key, fields[1]); err != nil {
				return memUsage{}, err
			}
			haveAvailable = true
		}
	}
	if err := scanner.Err(); err != nil {
		return memUsage{}, fmt.Errorf("read meminfo: %w", err)
	}
	if !haveTotal || !haveAvailable {
		return memUsage{}, errors.New("MemTotal/MemAvailable not found in meminfo")
	}
	available = min(available, total)
	return memUsage{used: total - available, total: total}, nil
}

// parseKiB parses a meminfo kB value into bytes.
func parseKiB(key, val string) (uint64, error) {
	v, err := strconv.ParseUint(val, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("parse %s %q: %w", key, val, err)
	}
	return v * 1024, nil
}
