package host

import (
	"context"
	"errors"
	"io/fs"
	"maps"
	"path/filepath"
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
		wantCores     map[int]float64
		wantErr       bool
	}{
		{
			name:          "per-core and aggregate busy share, core missing before skipped",
			before:        map[int]cpuSample{0: {busy: 100, idle: 100}, 1: {busy: 100, idle: 100}},
			after:         map[int]cpuSample{0: {busy: 150, idle: 150}, 1: {busy: 200, idle: 100}, 2: {busy: 10, idle: 10}},
			wantAggregate: 75,
			wantCores:     map[int]float64{0: 50, 1: 100},
		},
		{
			name:          "core whose idle counter went back is skipped",
			before:        map[int]cpuSample{0: {busy: 100, idle: 500}, 3: {busy: 0, idle: 0}},
			after:         map[int]cpuSample{0: {busy: 200, idle: 490}, 3: {busy: 1, idle: 3}},
			wantAggregate: 25,
			wantCores:     map[int]float64{3: 25},
		},
		{
			name:          "core whose busy counter went back is skipped",
			before:        map[int]cpuSample{0: {busy: 1000, idle: 100}, 1: {busy: 100, idle: 100}},
			after:         map[int]cpuSample{0: {busy: 10, idle: 200}, 1: {busy: 150, idle: 150}},
			wantAggregate: 50,
			wantCores:     map[int]float64{1: 50},
		},
		{
			name:          "window without ticks is zero percent",
			before:        map[int]cpuSample{0: {busy: 5, idle: 5}},
			after:         map[int]cpuSample{0: {busy: 5, idle: 5}},
			wantAggregate: 0,
			wantCores:     map[int]float64{0: 0},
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
			aggregate, cores, err := cpuUsageFromSamples(tc.before, tc.after)
			if (err != nil) != tc.wantErr || aggregate != tc.wantAggregate || !maps.Equal(cores, tc.wantCores) {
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
	p.paths.procStat = writeFixture(t, "stat", "cpu0 100 0 0 100 0 0 0 0\ncpu2 1 0 0 1 0 0 0 0\n")
	p.paths.procMeminfo = writeFixture(t, "meminfo", "MemTotal: 2 kB\nMemAvailable: 1 kB\n")
	if percent, cores, err := p.CPU(t.Context(), time.Millisecond); err != nil || percent != 0 || !maps.Equal(cores, map[int]float64{0: 0, 2: 0}) {
		t.Errorf("CPU = %v, %v, %v; want cores 0 and 2 idle", percent, cores, err)
	}
	if used, total, err := p.Memory(t.Context()); err != nil || used != 1024 || total != 2048 {
		t.Errorf("Memory = %d of %d, %v; want 1024 of 2048", used, total, err)
	}
}

// TestUsageRealHost checks the shape of a real sample.
func TestUsageRealHost(t *testing.T) {
	percent, cores, err := New().CPU(t.Context(), 50*time.Millisecond)
	if err != nil || len(cores) == 0 || percent < 0 || percent > 100 {
		t.Errorf("CPU = %v over %d cores, %v; want at least one core and a percentage in [0,100]", percent, len(cores), err)
	}
	if used, total, err := New().Memory(t.Context()); err != nil || total == 0 || used > total {
		t.Errorf("Memory = %d of %d, %v; want used within a non-zero total", used, total, err)
	}
}

// TestUsageErrors reports each unreadable file and a cancelled context.
func TestUsageErrors(t *testing.T) {
	p := New()
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := p.CPU(cancelled, time.Hour); !errors.Is(err, context.Canceled) {
		t.Errorf("CPU(cancelled) = %v, want context.Canceled", err)
	}
	p.paths.procStat = filepath.Join(t.TempDir(), "absent")
	p.paths.procMeminfo = p.paths.procStat
	if _, _, err := p.CPU(t.Context(), time.Millisecond); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("CPU without /proc/stat = %v, want fs.ErrNotExist", err)
	}
	if _, _, err := p.Memory(t.Context()); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Memory without /proc/meminfo = %v, want fs.ErrNotExist", err)
	}
}
