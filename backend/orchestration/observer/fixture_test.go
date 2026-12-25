package observer

import (
	"bytes"
	"errors"
	"flag"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"
)

// updateFixture rewrites the shared run fixture instead of checking it.
var updateFixture = flag.Bool("update", false, "rewrite the observed-run fixture the Python SDK's tests read")

// fixtureDir is a recorded run the Python SDK's tests read: the SDK parses
// these files, so the observer is their only author.
const fixtureDir = "../../../sdk/python/tests/fixtures/observed/20261007T120000Z"

// fixtureRun records a small, fully deterministic run through the
// observer's own writers: run.json with the source of a clean linked
// scenario, closed by a destroy with one note, one node exit, one conditioning
// change, a reset, a stop that failed, a pause, one that was undone and one the run ended in, three lines of
// the signals stream, one seed and an actor's workspace, before its reset and at the end.
func fixtureRun(t *testing.T) *Run {
	t.Helper()
	at := time.Date(2026, 10, 7, 12, 0, 0, 0, time.UTC)
	source := &Source{Tree: "8f9d2e1c0b7a6f5e4d3c2b1a0f9e8d7c6b5a4f3e", Commit: "1a2b3c4d5e6f708192a3b4c5d6e7f8091a2b3c4d", Clean: true}
	r, err := Open(t.Context(), t.TempDir(), "demo", "rev-1", source, at, Limits{ChunkBytes: 1 << 20, MaxRunBytes: 1 << 30})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.RecordStart(t.Context(), 4761299449337*time.Nanosecond, at.Add(500*time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	signals := r.newChunkWriter(".", signalsStream, jsonlExt, nil)
	for i, level := range []float64{0.5, 0.75, 0.25} {
		values := map[string]SignalSample{
			"level": {Value: level, Seq: uint64(i + 1)},
			"flow":  {Value: 2, Seq: uint64(i + 1)},
		}
		// The sampler runs from before the start: the first line falls 500ms ahead of it
		offset := time.Duration(i) * time.Second
		line, err := encodeSample(at.Add(offset), 4760799449337*time.Nanosecond+offset, values)
		if err != nil {
			t.Fatal(err)
		}
		if err := signals.write(line); err != nil {
			t.Fatal(err)
		}
	}
	if err := signals.close(); err != nil {
		t.Fatal(err)
	}
	if err := r.RecordSeed(t.Context(), "attacker", "/home/agent/policy.json", []byte(`{"strategy": 1}`)); err != nil {
		t.Fatal(err)
	}
	if err := r.RecordSpec(t.Context(), "plc.json", []byte(`{"name": "plc"}`)); err != nil {
		t.Fatal(err)
	}
	workspace := tarOf(t, [2]string{"workspace/", ""}, [2]string{"workspace/trajectory.json", `{"strategy": 1}`})
	if err := r.CollectFiles(t.Context(), FilesDir("attacker"), "/home/agent/workspace", workspace); err != nil {
		t.Fatal(err)
	}
	before := tarOf(t, [2]string{"workspace/", ""}, [2]string{"workspace/trajectory.json", `{"strategy": 0}`})
	ms := func(n int) time.Time { return at.Add(time.Duration(n) * time.Millisecond) }
	if err := errors.Join(
		r.StartNodeAction(t.Context(), "attacker", ActionReset, ms(1200)),
		r.CollectFiles(t.Context(), r.ResetDir("attacker"), "/home/agent/workspace", before),
		r.EndNodeAction(t.Context(), ms(1500), nil),
		r.StartNodeAction(t.Context(), "rtu", ActionStop, ms(1600)),
		r.EndNodeAction(t.Context(), ms(1700), errors.New("stop container: timeout")),
		r.StartPause(t.Context(), ms(1750)),
		r.EndPause(t.Context(), ms(1800), nil),
		r.StartPause(t.Context(), ms(1900)),
		r.EndPause(t.Context(), ms(1950), errors.New(`node "rtu": freezer busy`)),
		r.StartPause(t.Context(), ms(2500)),
	); err != nil {
		t.Fatal(err)
	}
	if err := r.RecordNodeExit(t.Context(), "attacker", 1, at.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	change := ConditioningChange{
		Node: "rtu", Iface: "eth1",
		Outbound: LinkConditioning{Delay: 300 * time.Millisecond, Jitter: 20 * time.Millisecond, RateBitsPerSec: 256000},
		Inbound:  LinkConditioning{LossPercent: 1.5, CorruptPercent: 0.1},
		At:       at.Add(time.Second),
	}
	if err := r.RecordConditioning(t.Context(), change); err != nil {
		t.Fatal(err)
	}
	if err := r.Note(t.Context(), "defender:/home/agent/workspace not copied: no such path"); err != nil {
		t.Fatal(err)
	}
	if err := r.Close(t.Context(), CloseDestroy, at.Add(3*time.Second)); err != nil {
		t.Fatal(err)
	}
	return r
}

// treeOf maps every regular file under root to its content, by slash path.
func treeOf(t *testing.T, root string) map[string][]byte {
	t.Helper()
	files := map[string][]byte{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		// #nosec G304 -- p was walked from the test's own directories.
		content, err := os.ReadFile(p)
		files[filepath.ToSlash(rel)] = content
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// TestObservedRunFixture checks the observer still writes exactly the run
// the Python SDK's tests read: a format change fails here until the fixture
// is regenerated (go test -run TestObservedRunFixture -update) and, if the
// change breaks old readers, FormatVersion is bumped.
func TestObservedRunFixture(t *testing.T) {
	got := treeOf(t, fixtureRun(t).Dir)
	if *updateFixture {
		if err := os.RemoveAll(fixtureDir); err != nil {
			t.Fatal(err)
		}
		for rel, content := range got {
			target := filepath.Join(fixtureDir, filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(target, content, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		return
	}
	want := treeOf(t, fixtureDir)
	paths := map[string]bool{}
	for p := range got {
		paths[p] = true
	}
	for p := range want {
		paths[p] = true
	}
	sorted := make([]string, 0, len(paths))
	for p := range paths {
		sorted = append(sorted, p)
	}
	sort.Strings(sorted)
	for _, p := range sorted {
		if !bytes.Equal(got[p], want[p]) {
			t.Errorf("%s differs from the fixture:\nwritten:\n%s\nfixture:\n%s", p, got[p], want[p])
		}
	}
}
