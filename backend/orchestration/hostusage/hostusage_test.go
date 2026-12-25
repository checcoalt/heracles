package hostusage

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"
)

// fakeProbe is a scripted Probe; it records the window and the path it got.
type fakeProbe struct {
	cores                   map[int]float64
	cpuErr, memErr, diskErr error
	gotWindow               time.Duration
	gotPath                 string
}

// CPU returns 42.5 percent over the scripted cores, or an error.
func (f *fakeProbe) CPU(ctx context.Context, window time.Duration) (float64, map[int]float64, error) {
	f.gotWindow = window
	return 42.5, f.cores, errors.Join(ctx.Err(), f.cpuErr)
}

// Memory returns 1024 of 4096 bytes, or memErr.
func (f *fakeProbe) Memory(context.Context) (used, total uint64, err error) {
	return 1024, 4096, f.memErr
}

// DiskUsage returns 30 free of 100 bytes, or diskErr.
func (f *fakeProbe) DiskUsage(_ context.Context, path string) (total, free uint64, err error) {
	f.gotPath = path
	return 100, 30, f.diskErr
}

// testConfig is the configuration of every test.
var testConfig = Config{SampleWindow: 250 * time.Millisecond, ScenariosDir: "/srv/scenarios", MinFreeBytes: 20}

// TestSample checks a snapshot joins the three probes, its cores in number
// order with their gaps, and leaves out only a disk that cannot be read.
func TestSample(t *testing.T) {
	want := Usage{
		CPUPercent: 42.5, CPUCores: []CPUCore{{Index: 0, Percent: 10}, {Index: 2, Percent: 90}, {Index: 10, Percent: 5}},
		MemUsedBytes: 1024, MemTotalBytes: 4096, Disk: &Disk{Total: 100, Free: 30, MinFree: 20},
	}
	probe := &fakeProbe{cores: map[int]float64{10: 5, 0: 10, 2: 90}}
	got, err := New(testConfig, probe).Sample(t.Context())
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("Sample = %+v, %v; want %+v", got, err, want)
	}
	if probe.gotWindow != testConfig.SampleWindow || probe.gotPath != testConfig.ScenariosDir {
		t.Fatalf("probed %s over %s, want the configured ones", probe.gotPath, probe.gotWindow)
	}

	probe.diskErr, want.Disk = errors.New("statfs failed"), nil
	if got, err := New(testConfig, probe).Sample(t.Context()); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("Sample without a disk = %+v, %v; want %+v", got, err, want)
	}
}

// TestSampleFailures checks a CPU or memory failure and a cancelled ctx come
// back wrapped, with a zero snapshot.
func TestSampleFailures(t *testing.T) {
	boom := errors.New("boom")
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	for _, tc := range []struct {
		name  string
		ctx   context.Context
		probe fakeProbe
		want  error
	}{
		{"cpu", t.Context(), fakeProbe{cpuErr: boom}, boom},
		{"memory", t.Context(), fakeProbe{memErr: boom}, boom},
		{"cancelled", cancelled, fakeProbe{}, context.Canceled},
	} {
		if got, err := New(testConfig, &tc.probe).Sample(tc.ctx); !errors.Is(err, tc.want) || !reflect.DeepEqual(got, Usage{}) {
			t.Errorf("%s: Sample = %+v, %v; want the zero snapshot and %v", tc.name, got, err, tc.want)
		}
	}
}
