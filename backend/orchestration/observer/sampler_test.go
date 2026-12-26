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
	r := openTestRun(t, 1<<20)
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

// TestSamplerGoesOnAfterASampleThatFails checks a tick whose clock or whose values cannot
// be recorded is told, a tick with nothing to record is not, and neither ends the
// stream.
func TestSamplerGoesOnAfterASampleThatFails(t *testing.T) {
	r := openTestRun(t, 1<<20)
	var told []string
	w := r.newChunkWriter(".", signalsStream, jsonlExt, nil, func(m string) { told = append(told, m) })
	broken := func() (time.Time, time.Duration, error) { return time.Time{}, 0, errors.New("no clock") }
	writeSample(w, broken, oneSignal(1))
	writeSample(w, hostClock, oneSignal(math.NaN()))
	writeSample(w, hostClock, func() map[string]SignalSample { return nil })
	writeSample(w, hostClock, oneSignal(2))
	w.close()
	if lines := readLines(t, filepath.Join(r.Dir, "signals-000001.jsonl")); len(lines) != 1 {
		t.Fatalf("lines = %v, want the last sample alone", lines)
	}
	if len(told) != 2 || !strings.Contains(told[0], "no clock") || !strings.Contains(told[1], "signals: 2 records are missing") {
		t.Fatalf("told %q", told)
	}
}

// TestSamplerGoesOnAfterAWriteError checks lines that cannot be written are told, and the
// ones after are recorded.
func TestSamplerGoesOnAfterAWriteError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes through a read-only directory")
	}
	r := openTestRun(t, 1<<20)
	if err := os.Chmod(r.Dir, 0o500); err != nil {
		t.Fatal(err)
	}
	told := make(chan string, 2)
	s := r.StartSignalSampler(time.Millisecond, hostClock, oneSignal(1), func(m string) { told <- m })
	select {
	case <-told:
	case <-time.After(2 * time.Second):
		t.Fatal("the write error was not told")
	}
	if err := os.Chmod(r.Dir, 0o750); err != nil {
		t.Fatal(err)
	}
	stream := filepath.Join(r.Dir, "signals-000001.jsonl")
	for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(time.Millisecond) {
		if info, err := os.Stat(stream); err == nil && info.Size() > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the sampler did not go on")
		}
	}
	s.Stop()
	if len(readLines(t, stream)) == 0 {
		t.Fatal("no line recorded after the failure")
	}
}
