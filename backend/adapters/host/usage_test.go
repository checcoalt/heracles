package host

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestParseCPUFields splits the eight tick columns into busy and idle
// (idle+iowait), ignores guest columns, and reports short or malformed lines.
func TestParseCPUFields(t *testing.T) {
	cases := []struct {
		name    string
		fields  string
		want    cpuSample
		wantErr bool
	}{
		{name: "eight columns", fields: "100 0 200 300 50 0 0 0", want: cpuSample{busy: 300, idle: 350}},
		{name: "guest columns ignored", fields: "100 0 200 300 50 0 0 0 999 999", want: cpuSample{busy: 300, idle: 350}},
		{name: "irq softirq steal are busy", fields: "1 2 3 4 5 6 7 8", want: cpuSample{busy: 27, idle: 9}},
		{name: "too few columns is an error", fields: "100 0 200", wantErr: true},
		{name: "non-numeric column is an error", fields: "100 0 200 x 50 0 0 0", wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseCPUFields(strings.Fields(tc.fields))
			if (err != nil) != tc.wantErr || got != tc.want {
				t.Fatalf("parseCPUFields(%q) = %+v, %v; want %+v, error %v", tc.fields, got, err, tc.want, tc.wantErr)
			}
		})
	}
}

// TestParseCPUSamples keeps only cpuN lines, skips blank, aggregate and
// non-numeric labels, and stops before an over-long intr line.
func TestParseCPUSamples(t *testing.T) {
	stat := "\n" +
		"cpu  400 0 400 600 100 0 0 0\n" +
		"cpu0 200 0 200 300 50 0 0 0\n" +
		"cpuX 1 1 1 1 1 1 1 1\n" +
		"cpu1 200 0 200 300 50 0 0 0\n" +
		"intr " + strings.Repeat("0 ", 40*1024) + "\n" +
		"cpu9 not parsed after the block\n"
	got, err := parseCPUSamples(strings.NewReader(stat))
	if err != nil {
		t.Fatalf("parseCPUSamples: %v", err)
	}
	want := cpuSample{busy: 400, idle: 350}
	if len(got) != 2 || got[0] != want || got[1] != want {
		t.Fatalf("parseCPUSamples = %+v; want cores 0 and 1 at %+v", got, want)
	}
}

// TestParseCPUSamplesErrors reports a malformed core line, a stream with no
// core line, and a read failure.
func TestParseCPUSamplesErrors(t *testing.T) {
	cases := []struct {
		name string
		in   string
	}{
		{"malformed core line", "cpu0 x 0 0 0 0 0 0 0\n"},
		{"no per-core line", "cpu  400 0 400 600 100 0 0 0\nintr 0\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := parseCPUSamples(strings.NewReader(tc.in)); err == nil {
				t.Fatalf("parseCPUSamples(%q) = nil error, want an error", tc.in)
			}
		})
	}
	want := errors.New("boom")
	if _, err := parseCPUSamples(errReader{err: want}); !errors.Is(err, want) {
		t.Fatalf("parseCPUSamples(errReader) = %v; want %v", err, want)
	}
}

// TestCPUUsageFromSamples derives per-core and aggregate percentages from the
// deltas, skips cores without a usable delta, and fails when none is left.
func TestCPUUsageFromSamples(t *testing.T) {
	cases := []struct {
		name          string
		before, after map[int]cpuSample
		wantAggregate float64
		wantCores     []CPUCore
		wantErr       bool
	}{
		{
			name:          "per-core and aggregate busy share, core missing before skipped",
			before:        map[int]cpuSample{0: {busy: 100, idle: 100}, 1: {busy: 100, idle: 100}},
			after:         map[int]cpuSample{0: {busy: 150, idle: 150}, 1: {busy: 200, idle: 100}, 2: {busy: 10, idle: 10}},
			wantAggregate: 75,
			wantCores:     []CPUCore{{Index: 0, Percent: 50}, {Index: 1, Percent: 100}},
		},
		{
			name:          "decreasing idle counts as no idle time",
			before:        map[int]cpuSample{0: {busy: 100, idle: 500}},
			after:         map[int]cpuSample{0: {busy: 200, idle: 490}},
			wantAggregate: 100,
			wantCores:     []CPUCore{{Index: 0, Percent: 100}},
		},
		{
			name:          "core whose busy counter went back is skipped",
			before:        map[int]cpuSample{0: {busy: 1000, idle: 100}, 1: {busy: 100, idle: 100}},
			after:         map[int]cpuSample{0: {busy: 10, idle: 200}, 1: {busy: 150, idle: 150}},
			wantAggregate: 50,
			wantCores:     []CPUCore{{Index: 1, Percent: 50}},
		},
		{
			name:          "window without ticks is zero percent",
			before:        map[int]cpuSample{0: {busy: 5, idle: 5}},
			after:         map[int]cpuSample{0: {busy: 5, idle: 5}},
			wantAggregate: 0,
			wantCores:     []CPUCore{{Index: 0, Percent: 0}},
		},
		{
			name:    "disjoint samples are an error",
			before:  map[int]cpuSample{0: {busy: 1}},
			after:   map[int]cpuSample{1: {busy: 1}},
			wantErr: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			aggregate, cores, err := cpuUsageFromSamples(context.Background(), tc.before, tc.after)
			if (err != nil) != tc.wantErr || aggregate != tc.wantAggregate || !slices.Equal(cores, tc.wantCores) {
				t.Fatalf("cpuUsageFromSamples = %v, %+v, %v; want %v, %+v, error %v",
					aggregate, cores, err, tc.wantAggregate, tc.wantCores, tc.wantErr)
			}
		})
	}
}

// TestParseMemUsage derives used as total minus available, in bytes, clamps
// available to total, and reports missing or malformed fields.
func TestParseMemUsage(t *testing.T) {
	cases := []struct {
		name    string
		meminfo string
		want    memUsage
		wantErr bool
	}{
		{
			name:    "used is total minus available, short lines skipped",
			meminfo: "MemTotal:       16384000 kB\nHugePages\nMemFree:         1000000 kB\nMemAvailable:    10000000 kB\n",
			want:    memUsage{used: (16384000 - 10000000) * 1024, total: 16384000 * 1024},
		},
		{
			name:    "available above total is clamped",
			meminfo: "MemTotal: 1000 kB\nMemAvailable: 2000 kB\n",
			want:    memUsage{used: 0, total: 1000 * 1024},
		},
		{name: "missing MemAvailable is an error", meminfo: "MemTotal: 1000 kB\n", wantErr: true},
		{name: "missing MemTotal is an error", meminfo: "MemAvailable: 1000 kB\n", wantErr: true},
		{name: "empty meminfo is an error", meminfo: "", wantErr: true},
		{name: "malformed MemTotal is an error", meminfo: "MemTotal: x kB\nMemAvailable: 1 kB\n", wantErr: true},
		{name: "malformed MemAvailable is an error", meminfo: "MemTotal: 1 kB\nMemAvailable: x kB\n", wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseMemUsage(strings.NewReader(tc.meminfo))
			if (err != nil) != tc.wantErr || got != tc.want {
				t.Fatalf("parseMemUsage(%q) = %+v, %v; want %+v, error %v", tc.meminfo, got, err, tc.want, tc.wantErr)
			}
		})
	}
	want := errors.New("boom")
	if _, err := parseMemUsage(errReader{err: want}); !errors.Is(err, want) {
		t.Fatalf("parseMemUsage(errReader) = %v; want %v", err, want)
	}
}

// TestUsageFixture samples fixture files end to end.
func TestUsageFixture(t *testing.T) {
	p := New()
	p.paths.procStat = writeFixture(t, "stat", "cpu0 100 0 0 100 0 0 0 0\n")
	p.paths.procMeminfo = writeFixture(t, "meminfo", "MemTotal: 2 kB\nMemAvailable: 1 kB\n")
	got, err := p.Usage(context.Background(), time.Millisecond)
	if err != nil {
		t.Fatalf("Usage: %v", err)
	}
	want := Usage{CPUPercent: 0, CPUCores: []CPUCore{{Index: 0}}, MemUsedBytes: 1024, MemTotalBytes: 2048}
	if got.CPUPercent != want.CPUPercent || !slices.Equal(got.CPUCores, want.CPUCores) ||
		got.MemUsedBytes != want.MemUsedBytes || got.MemTotalBytes != want.MemTotalBytes {
		t.Fatalf("Usage = %+v, want %+v", got, want)
	}
}

// TestUsageRealHost checks the shape of a real sample.
func TestUsageRealHost(t *testing.T) {
	got, err := New().Usage(context.Background(), 50*time.Millisecond)
	if err != nil {
		t.Fatalf("Usage: %v", err)
	}
	if len(got.CPUCores) == 0 || got.CPUPercent < 0 || got.CPUPercent > 100 || got.MemTotalBytes == 0 || got.MemUsedBytes > got.MemTotalBytes {
		t.Fatalf("Usage = %+v, want at least one core, a percentage in [0,100] and used <= total", got)
	}
}

// TestUsageErrors rejects a non-positive window and reports each unreadable
// file and a cancelled context.
func TestUsageErrors(t *testing.T) {
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	cases := []struct {
		name    string
		ctx     context.Context
		window  time.Duration
		setup   func(t *testing.T, p *Probe)
		wantErr error
	}{
		{name: "zero window", ctx: context.Background(), window: 0},
		{name: "negative window", ctx: context.Background(), window: -time.Second},
		{
			name: "missing /proc/stat", ctx: context.Background(), window: time.Millisecond,
			setup: func(t *testing.T, p *Probe) { p.paths.procStat = filepath.Join(t.TempDir(), "absent") },
		},
		{
			name: "missing /proc/meminfo", ctx: context.Background(), window: time.Millisecond,
			setup: func(t *testing.T, p *Probe) { p.paths.procMeminfo = filepath.Join(t.TempDir(), "absent") },
		},
		{name: "cancelled context", ctx: cancelled, window: time.Hour, wantErr: context.Canceled},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := New()
			if tc.setup != nil {
				tc.setup(t, p)
			}
			_, err := p.Usage(tc.ctx, tc.window)
			if err == nil || (tc.wantErr != nil && !errors.Is(err, tc.wantErr)) {
				t.Fatalf("Usage() = %v; want an error matching %v", err, tc.wantErr)
			}
		})
	}
}
