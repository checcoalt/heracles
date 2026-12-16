package hostusage

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

// fakeProber is a scripted hostprobe.Prober that records the window it got
// and fails with ctx.Err() once the context is done.
type fakeProber struct {
	usage     Usage
	err       error
	gotWindow time.Duration
}

// Usage records sampleWindow and returns the scripted snapshot or error.
func (f *fakeProber) Usage(ctx context.Context, sampleWindow time.Duration) (Usage, error) {
	f.gotWindow = sampleWindow
	if err := ctx.Err(); err != nil {
		return Usage{}, err
	}
	return f.usage, f.err
}

// TestSampleReturnsProbeSnapshot checks Sample passes the configured window to
// the probe and returns its snapshot unchanged, with and without cores.
func TestSampleReturnsProbeSnapshot(t *testing.T) {
	tests := []struct {
		name  string
		usage Usage
	}{
		{"every field and core", Usage{
			CPUPercent:    42.5,
			CPUCores:      []CPUCore{{Index: 0, Percent: 10}, {Index: 1, Percent: 90}},
			MemUsedBytes:  1024,
			MemTotalBytes: 4096,
		}},
		{"no cores", Usage{MemTotalBytes: 100}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fake := &fakeProber{usage: tc.usage}
			svc := New(Config{SampleWindow: 250 * time.Millisecond}, fake)

			got, err := svc.Sample(context.Background())
			if err != nil {
				t.Fatalf("Sample: %v", err)
			}
			if fake.gotWindow != 250*time.Millisecond {
				t.Errorf("probe window = %s, want 250ms", fake.gotWindow)
			}
			if !reflect.DeepEqual(got, tc.usage) {
				t.Errorf("Sample() = %+v, want %+v", got, tc.usage)
			}
		})
	}
}

// TestSampleFailures checks a probe failure, including one caused by a
// cancelled ctx, comes back wrapped with a zero snapshot.
func TestSampleFailures(t *testing.T) {
	boom := errors.New("boom")
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	tests := []struct {
		name string
		ctx  context.Context
		err  error
		want error
	}{
		{"probe error", context.Background(), boom, boom},
		{"cancelled ctx", cancelled, nil, context.Canceled},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fake := &fakeProber{usage: Usage{CPUPercent: 7}, err: tc.err}
			svc := New(Config{SampleWindow: time.Second}, fake)

			got, err := svc.Sample(tc.ctx)
			if !errors.Is(err, tc.want) {
				t.Fatalf("Sample() error = %v, want it to wrap %v", err, tc.want)
			}
			if !strings.HasPrefix(err.Error(), "sample host usage: ") {
				t.Errorf("error = %q, want the prefix %q", err, "sample host usage: ")
			}
			if !reflect.DeepEqual(got, Usage{}) {
				t.Errorf("Sample() = %+v on failure, want the zero snapshot", got)
			}
		})
	}
}
