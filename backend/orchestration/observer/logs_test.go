package observer

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/iotest"
	"time"
)

// fakeLogs serves one log per container: its current content, then either
// EOF or, for a live container, a stream that stays open until cancelled.
type fakeLogs struct {
	mu      sync.Mutex
	content map[string]string
	live    map[string]bool
}

// open returns the container's log as a stream.
func (f *fakeLogs) open(ctx context.Context, id string) (io.ReadCloser, error) {
	f.mu.Lock()
	content, ok := f.content[id]
	live := f.live[id]
	f.mu.Unlock()
	if !ok {
		return nil, errors.New("no such container")
	}
	if !live {
		return io.NopCloser(strings.NewReader(content)), nil
	}
	// A live stream: the content, then blocked until the follower is cancelled
	pr, pw := io.Pipe()
	go func() {
		_, _ = io.WriteString(pw, content)
		<-ctx.Done()
		_ = pw.CloseWithError(ctx.Err())
	}()
	return pr, nil
}

// readPLCLog returns the concatenated chunks of node plc's log under the run.
func readPLCLog(t *testing.T, r *Run) string {
	t.Helper()
	const node = "plc"
	entries, err := os.ReadDir(filepath.Join(r.Dir, logsDir, node))
	if err != nil {
		t.Fatalf("read logs of %s: %v", node, err)
	}
	var b strings.Builder
	for _, e := range entries {
		b.WriteString(readChunk(t, filepath.Join(r.Dir, logsDir, node, e.Name())))
	}
	return b.String()
}

// waitFollowerDone waits for node's current follower to finish.
func waitFollowerDone(t *testing.T, l *LogFollowers, node string) {
	t.Helper()
	l.mu.Lock()
	f := l.nodes[node]
	l.mu.Unlock()
	select {
	case <-f.done:
	case <-time.After(2 * time.Second):
		t.Fatalf("the follower of %s did not finish", node)
	}
}

// TestLogFollowersRestartSkipsWrittenLines checks re-following the same
// container (a restart keeps its log) writes only what is new, while a new
// container (a reset node) is written from its start.
func TestLogFollowersRestartSkipsWrittenLines(t *testing.T) {
	r := openTestRun(t, 1<<20)
	logs := &fakeLogs{content: map[string]string{"c1": "boot\nready\n"}}
	l := NewLogFollowers(t.Context(), r, logs.open, func(m string) { t.Errorf("warning: %s", m) })

	l.Follow("plc", "c1")
	waitFollowerDone(t, l, "plc")
	// The restarted container's log holds the old lines and the new ones
	logs.mu.Lock()
	logs.content["c1"] = "boot\nready\nboot\nready\n"
	logs.content["c2"] = "fresh\n"
	logs.mu.Unlock()
	l.Follow("plc", "c1")
	waitFollowerDone(t, l, "plc")
	l.Follow("plc", "c2")
	l.Stop()

	if got := readPLCLog(t, r); got != "boot\nready\nboot\nready\nfresh\n" {
		t.Fatalf("log = %q", got)
	}
}

// TestDrainWaitsForTheWholeLog checks Drain returns once the log of a container that
// stopped is written, gives up on one that goes on when its context ends, and has
// nothing to wait for on a node nobody follows.
func TestDrainWaitsForTheWholeLog(t *testing.T) {
	r := openTestRun(t, 1<<20)
	logs := &fakeLogs{content: map[string]string{"c1": "last words\n", "c2": ""}, live: map[string]bool{"c2": true}}
	l := NewLogFollowers(t.Context(), r, logs.open, func(m string) { t.Errorf("warning: %s", m) })
	defer l.Stop()
	if !l.Drain(t.Context(), "plc") {
		t.Fatal("Drain waits for a node nobody follows")
	}
	l.Follow("plc", "c1")
	if !l.Drain(t.Context(), "plc") {
		t.Fatal("Drain gave up on a log that ended")
	}
	if got := readPLCLog(t, r); got != "last words\n" {
		t.Fatalf("log after Drain = %q", got)
	}
	l.Follow("plc", "c2")
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	if l.Drain(ctx, "plc") {
		t.Fatal("Drain says a live log is whole")
	}
}

// TestLogFollowersStopEndsLiveStreams checks Stop ends a follower whose
// container is still running, after writing what it had.
func TestLogFollowersStopEndsLiveStreams(t *testing.T) {
	r := openTestRun(t, 1<<20)
	logs := &fakeLogs{content: map[string]string{"c1": "line\n"}, live: map[string]bool{"c1": true}}
	l := NewLogFollowers(t.Context(), r, logs.open, func(string) {})
	l.Follow("plc", "c1")
	// Wait for the line to land before stopping
	deadline := time.Now().Add(2 * time.Second)
	for {
		l.mu.Lock()
		n := l.nodes["plc"].written
		l.mu.Unlock()
		if n == int64(len("line\n")) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the live line was never written")
		}
		time.Sleep(time.Millisecond)
	}
	l.Stop()
	if got := readPLCLog(t, r); got != "line\n" {
		t.Fatalf("log = %q", got)
	}
}

// TestLogFollowersTellFailures checks a log that cannot be opened, one that cannot be
// written and one that breaks before its container stops are told.
func TestLogFollowersTellFailures(t *testing.T) {
	var mu sync.Mutex
	var told []string
	tell := func(m string) { mu.Lock(); told = append(told, m); mu.Unlock() }
	r := openTestRun(t, 1<<20)
	// A regular file where the node's log directory belongs
	if err := os.WriteFile(filepath.Join(r.Dir, logsDir), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	logs := &fakeLogs{content: map[string]string{"c1": "x\n"}}
	open := func(ctx context.Context, id string) (io.ReadCloser, error) {
		if id == "broken" {
			return io.NopCloser(iotest.ErrReader(errors.New("connection reset"))), nil
		}
		return logs.open(ctx, id)
	}
	l := NewLogFollowers(t.Context(), r, open, tell)
	for _, id := range []string{"missing", "c1", "broken"} {
		l.Follow(id, id)
		waitFollowerDone(t, l, id)
	}
	l.Stop()
	mu.Lock()
	defer mu.Unlock()
	want := []string{"the log of missing cannot be followed: ", "logs/c1/c1: records are missing from ", "logs/c1/c1: 1 records are missing, ", "the log of broken ended before its container: connection reset"}
	if !slices.EqualFunc(told, want, strings.HasPrefix) {
		t.Fatalf("told %q, want %q", told, want)
	}
}

// TestLogFollowersGoOnAfterAFullDisk checks lines the disk had no room for are not
// written later in the wrong place, when their container is followed again.
func TestLogFollowersGoOnAfterAFullDisk(t *testing.T) {
	if !alone(t) {
		return
	}
	r := openTestRun(t, 1<<20)
	logs := &fakeLogs{content: map[string]string{"c1": "boot\nlost line\n"}}
	l := NewLogFollowers(t.Context(), r, logs.open, func(string) {})
	lift := limitFileSize(t, 8)
	l.Follow("plc", "c1")
	waitFollowerDone(t, l, "plc")
	lift()
	logs.mu.Lock()
	logs.content["c1"] += "after\n"
	logs.mu.Unlock()
	l.Follow("plc", "c1")
	l.Stop()
	if got := readPLCLog(t, r); got != "boot\nafter\n" {
		t.Fatalf("log = %q", got)
	}
}

// TestLogFollowersWriteALineLongerThanTheBuffer copies a log with no newline
// whole, in pieces, instead of holding it in memory.
func TestLogFollowersWriteALineLongerThanTheBuffer(t *testing.T) {
	r := openTestRun(t, 1<<20)
	long := strings.Repeat("x", 3*4096+17)
	logs := &fakeLogs{content: map[string]string{"c1": long + "\nend\n"}}
	l := NewLogFollowers(t.Context(), r, logs.open, func(m string) { t.Errorf("warning: %s", m) })
	l.Follow("plc", "c1")
	waitFollowerDone(t, l, "plc")
	l.Stop()
	if got := readPLCLog(t, r); got != long+"\nend\n" {
		t.Fatalf("log has %d bytes, want %d", len(got), len(long)+5)
	}
}

// TestLogFollowersRestartAfterAPartialLine checks re-following the same
// container resumes after the bytes already written, so a last line written
// without its newline is not written twice.
func TestLogFollowersRestartAfterAPartialLine(t *testing.T) {
	r := openTestRun(t, 1<<20)
	logs := &fakeLogs{content: map[string]string{"c1": "boot\npro"}}
	l := NewLogFollowers(t.Context(), r, logs.open, func(m string) { t.Errorf("warning: %s", m) })
	l.Follow("plc", "c1")
	waitFollowerDone(t, l, "plc")
	logs.mu.Lock()
	logs.content["c1"] = "boot\nprompt\nnext\n"
	logs.mu.Unlock()
	l.Follow("plc", "c1")
	l.Stop()
	if got := readPLCLog(t, r); got != "boot\nprompt\nnext\n" {
		t.Fatalf("log = %q", got)
	}
}

// TestLogFollowersRestartOnAShorterLog checks re-following a container whose
// log is now shorter than what was written (rotated away) writes nothing.
func TestLogFollowersRestartOnAShorterLog(t *testing.T) {
	r := openTestRun(t, 1<<20)
	logs := &fakeLogs{content: map[string]string{"c1": "boot\nready\n"}}
	l := NewLogFollowers(t.Context(), r, logs.open, func(m string) { t.Errorf("warning: %s", m) })
	l.Follow("plc", "c1")
	waitFollowerDone(t, l, "plc")
	logs.mu.Lock()
	logs.content["c1"] = "new\n"
	logs.mu.Unlock()
	l.Follow("plc", "c1")
	l.Stop()
	if got := readPLCLog(t, r); got != "boot\nready\n" {
		t.Fatalf("log = %q", got)
	}
}
