package observer

import (
	"bufio"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// readLines decodes every JSON line of one stream chunk.
func readLines(t *testing.T, path string) []map[string]any {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	defer func() { _ = f.Close() }()
	var out []map[string]any
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var m map[string]any
		if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
			t.Fatalf("decode %q: %v", sc.Text(), err)
		}
		out = append(out, m)
	}
	return out
}

// hostClock reads the host's wall clock; the monotonic time does not matter.
func hostClock() (time.Time, time.Duration, error) {
	return time.Now(), 0, nil
}

// oneSignal samples a single signal "x" at value.
func oneSignal(value float64) func() map[string]SignalSample {
	return func() map[string]SignalSample { return map[string]SignalSample{"x": {Value: value}} }
}

// TestSamplerWritesLines checks every tick writes a line of the signals
// stream with its time on both clocks and the samples, and Stop is
// idempotent.
func TestSamplerWritesLines(t *testing.T) {
	r := openTestRun(t, Limits{ChunkBytes: 1 << 20, MaxRunBytes: 1 << 30})
	var mu sync.Mutex
	n := 0
	ticked := make(chan struct{}, 10)
	fixedClock := func() (time.Time, time.Duration, error) { return at, 4761299449337, nil }
	s := r.StartSignalSampler(time.Millisecond, fixedClock, func() map[string]SignalSample {
		mu.Lock()
		defer mu.Unlock()
		n++
		// Never block the sampler: Stop waits for it
		select {
		case ticked <- struct{}{}:
		default:
		}
		return map[string]SignalSample{"level": {Value: 0.5, Seq: uint64(n)}}
	}, func(string) { t.Error("unexpected warning") })
	for range 3 {
		<-ticked
	}
	s.Stop()
	s.Stop()

	lines := readLines(t, filepath.Join(r.Dir, "signals-000001.jsonl"))
	if len(lines) < 3 {
		t.Fatalf("got %d lines, want at least 3", len(lines))
	}
	if lines[0]["time"] != at.Format(time.RFC3339) || lines[0]["monotonic_ns"] != float64(4761299449337) {
		t.Fatalf("time = %v, monotonic_ns = %v", lines[0]["time"], lines[0]["monotonic_ns"])
	}
	third := lines[2]["values"].(map[string]any)["level"].(map[string]any)
	if third["value"] != 0.5 || third["seq"] != float64(3) {
		t.Fatalf("third tick = %v", third)
	}
}

// TestSamplerStopsOnBudgetAndEncodeErrors checks running out of budget ends
// the sampler quietly, while an unencodable sample ends it with a warning.
func TestSamplerStopsOnBudgetAndEncodeErrors(t *testing.T) {
	r := openTestRun(t, Limits{ChunkBytes: 1 << 20, MaxRunBytes: 10})
	quiet := r.StartSignalSampler(time.Millisecond, hostClock, oneSignal(1), func(string) { t.Error("truncation warned") })
	select {
	case <-quiet.done:
	case <-time.After(2 * time.Second):
		t.Fatal("the sampler did not stop on truncation")
	}
	quiet.Stop()

	warned := make(chan string, 1)
	r2 := openTestRun(t, Limits{ChunkBytes: 1 << 20, MaxRunBytes: 1 << 30})
	bad := r2.StartSignalSampler(time.Millisecond, hostClock, oneSignal(math.NaN()), func(m string) { warned <- m })
	select {
	case <-warned:
	case <-time.After(2 * time.Second):
		t.Fatal("an unencodable sample was not reported")
	}
	bad.Stop()
}

// TestSamplerWarnsOnWriteError checks a stream that cannot be written ends
// the sampler with a warning.
func TestSamplerWarnsOnWriteError(t *testing.T) {
	r := openTestRun(t, Limits{ChunkBytes: 1 << 20, MaxRunBytes: 1 << 30})
	if err := os.Chmod(r.Dir, 0o500); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(r.Dir, 0o750) }()
	if os.Geteuid() == 0 {
		t.Skip("root writes through a read-only directory")
	}
	warned := make(chan string, 1)
	s := r.StartSignalSampler(time.Millisecond, hostClock, oneSignal(1), func(m string) { warned <- m })
	select {
	case <-warned:
	case <-time.After(2 * time.Second):
		t.Fatal("the write error was not reported")
	}
	s.Stop()
}

// TestSamplerWarnsOnClockError checks a clock that cannot be read ends the
// sampler with a warning and writes no line.
func TestSamplerWarnsOnClockError(t *testing.T) {
	r := openTestRun(t, Limits{ChunkBytes: 1 << 20, MaxRunBytes: 1 << 30})
	warned := make(chan string, 1)
	broken := func() (time.Time, time.Duration, error) { return time.Time{}, 0, errors.New("no clock") }
	s := r.StartSignalSampler(time.Millisecond, broken, oneSignal(1), func(m string) { warned <- m })
	select {
	case m := <-warned:
		if !strings.Contains(m, "no clock") {
			t.Fatalf("warning = %q, want the clock error", m)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the clock error was not reported")
	}
	s.Stop()
	if _, err := os.Stat(filepath.Join(r.Dir, "signals-000001.jsonl")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stat the stream = %v, want no line written", err)
	}
}
