package session

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"heracles/backend/orchestration/observer"
	"heracles/backend/schema"
)

// observedSession is a running session over linkedScenario that records into a run,
// whose node sim1 gets a copy of files/config.txt.
func observedSession(t *testing.T, dep *recordingDeployer) (*Session, func() observer.RunInfo) {
	t.Helper()
	dir := t.TempDir()
	sc := linkedScenario()
	c := testSessionConfig(sc, dir, dep, &recordingLinker{})
	run := openTestRun(t, dir)
	s, _ := runningWith(t, c, Prepared{Scenario: sc, WifiMgr: noWifi(), HardwareMgr: noHardware(), Run: run})
	t.Cleanup(s.stopLogs)
	if err := os.MkdirAll(filepath.Join(c.SrcDir, "files"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(c.SrcDir, "files", "config.txt"), []byte("authored"), 0o600); err != nil {
		t.Fatal(err)
	}
	sc.Nodes[1].Binds = []schema.Bind{{Source: "files/config.txt", Path: "/etc/config.txt", Mode: schema.BindCopy}}
	return s, func() observer.RunInfo {
		info, err := observer.ReadRun(t.Context(), dir, run.ID)
		if err != nil {
			t.Fatalf("ReadRun: %v", err)
		}
		return info
	}
}

// TestRunListsNodeActions checks the run holds each stop, start and reset with its
// times, a failed one with its error, and nothing of one that was refused; the
// scenario's events tell them too.
func TestRunListsNodeActions(t *testing.T) {
	dep := &recordingDeployer{copied: tarOf(t, "config.txt", "changed")}
	s, info := observedSession(t, dep)
	evs, _ := follow(t, s)
	before := time.Now()
	for _, call := range []func(context.Context, string) error{s.StopNode, s.RestartNode, s.ResetNode} {
		if err := call(t.Context(), "sim1"); err != nil {
			t.Fatalf("node operation: %v", err)
		}
	}
	dep.restartErr = errors.New("daemon busy")
	if err := s.RestartNode(t.Context(), "plc1"); err == nil {
		t.Fatal("RestartNode = nil, want the restart error")
	}
	if err := s.StopNode(t.Context(), "ghost"); !errors.Is(err, ErrNodeNotFound) {
		t.Fatalf("StopNode(ghost) = %v, want ErrNodeNotFound", err)
	}

	got := info()
	want := []observer.NodeAction{
		{Node: "sim1", Action: "stop"}, {Node: "sim1", Action: "start"}, {Node: "sim1", Action: "reset"},
		{Node: "plc1", Action: "start", Error: "daemon busy"},
	}
	if len(got.NodeActions) != len(want) || len(got.NodeExits) != 0 || len(got.Notes) != 0 {
		t.Fatalf("actions %+v, exits %v, notes %v; want the four actions alone", got.NodeActions, got.NodeExits, got.Notes)
	}
	for i, a := range got.NodeActions {
		if a.Node != want[i].Node || a.Action != want[i].Action || !strings.Contains(a.Error, want[i].Error) || (a.Error == "") != (want[i].Error == "") {
			t.Errorf("action %d = %+v, want %+v", i, a, want[i])
		}
		if a.Start.Before(before.Truncate(0)) || a.End == nil || a.End.Before(a.Start) || a.End.After(time.Now()) {
			t.Errorf("action %d from %v to %v, want it within the test", i, a.Start, a.End)
		}
	}
	for _, msg := range []string{`stop node "sim1": done`, `start node "sim1": done`, `reset node "sim1": done`, `start node "plc1": daemon busy`} {
		waitEvent(t, evs, msg)
	}
}

// TestRunHoldsAnActionFromItsStart checks an operation is in the run while it goes on, so
// a crash of the backend leaves it there.
func TestRunHoldsAnActionFromItsStart(t *testing.T) {
	dir, sc := t.TempDir(), linkedScenario()
	dep := &blockingRestartDeployer{recordingDeployer: &recordingDeployer{}, entered: make(chan struct{})}
	run := openTestRun(t, dir)
	s, _ := runningWith(t, testSessionConfig(sc, dir, dep, &recordingLinker{}), Prepared{Scenario: sc, WifiMgr: noWifi(), HardwareMgr: noHardware(), Run: run})
	t.Cleanup(s.stopLogs)
	ctx, cancel := context.WithCancel(t.Context())
	s.watchCtx = ctx
	ended := make(chan struct{})
	go func() { defer close(ended); _ = s.RestartNode(context.Background(), "sim1") }()
	<-dep.entered
	info, err := observer.ReadRun(t.Context(), dir, run.ID)
	if err != nil || len(info.NodeActions) != 1 || info.NodeActions[0].Action != "start" || info.NodeActions[0].End != nil {
		t.Errorf("actions while the start goes on = %+v, %v; want it with no end", info.NodeActions, err)
	}
	cancel()
	<-ended
}

// TestResetKeepsTheOldFilesInTheRun checks a reset copies the node's files out of the
// container it stopped, before removing it, apart from those of the containers that
// follow, and leaves the neighbour alone.
func TestResetKeepsTheOldFilesInTheRun(t *testing.T) {
	dep := &recordingDeployer{copied: tarOf(t, "config.txt", "first")}
	s, info := observedSession(t, dep)
	if err := s.ResetNode(t.Context(), "sim1"); err != nil {
		t.Fatalf("ResetNode: %v", err)
	}
	sim := containerOf("sim1")
	if want := []string{"stop " + sim, "copy " + sim, "remove " + sim}; !slices.Equal(dep.lifecycle, want) {
		t.Fatalf("lifecycle = %v, want %v", dep.lifecycle, want)
	}
	dep.copied = tarOf(t, "config.txt", "second")
	if err := s.ResetNode(t.Context(), "sim1"); err != nil {
		t.Fatalf("second ResetNode: %v", err)
	}
	dep.copied = tarOf(t, "config.txt", "last")
	s.collectEvidence(t.Context(), s.mgr)

	run := filepath.Join(s.cfg.Dir, observer.DirName, info().ID)
	for path, want := range map[string]string{
		"resets/sim1/1/etc/config.txt": "first",
		"resets/sim1/2/etc/config.txt": "second",
		"files/sim1/etc/config.txt":    "last",
	} {
		got, err := os.ReadFile(filepath.Join(run, path)) // #nosec G304 -- a file of the test's own run.
		if err != nil || string(got) != want {
			t.Errorf("%s = %q, %v; want %q", path, got, err, want)
		}
	}
}

// TestRunRecordsPauses checks the run holds each interval the nodes were frozen in: a
// pause and its resume, a pause that was undone, and one still going on; a resume that
// failed does not end its pause. None is a note.
func TestRunRecordsPauses(t *testing.T) {
	dep := &recordingDeployer{}
	s, info := observedSession(t, dep)
	must := func(what string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	}
	must("Pause", s.Pause(t.Context()))
	if got := info().Pauses; len(got) != 1 || got[0].Start.IsZero() || got[0].End != nil {
		t.Fatalf("pauses while paused = %+v, want one with no end", got)
	}
	dep.onUnpause = refusing("sim1", errors.New("cannot thaw"))
	if err := s.Resume(t.Context()); err == nil || info().Pauses[0].End != nil {
		t.Fatalf("Resume = %v, pauses %+v; want the failure and the pause going on", err, info().Pauses)
	}
	dep.onUnpause = nil
	must("Resume", s.Resume(t.Context()))

	dep.onPause = refusing("sim1", errors.New("freezer busy"))
	if err := s.Pause(t.Context()); err == nil {
		t.Fatal("Pause = nil, want the failure")
	}
	dep.onPause = nil
	must("Pause", s.Pause(t.Context()))

	got := info()
	if len(got.Pauses) != 3 || len(got.Notes) != 0 {
		t.Fatalf("pauses = %+v, notes %v; want three pauses and no note", got.Pauses, got.Notes)
	}
	if got.Pauses[0].Error != "" || !strings.Contains(got.Pauses[1].Error, "freezer busy") || got.Pauses[2].Error != "" {
		t.Errorf("pauses = %+v, want the undone one alone to say why", got.Pauses)
	}
	for i, p := range got.Pauses[:2] {
		if p.End == nil || p.End.Before(p.Start) || p.End.After(got.Pauses[i+1].Start) {
			t.Errorf("pause %d = %+v, want it ended before the next", i, p)
		}
	}
	if got.Pauses[2].End != nil {
		t.Errorf("last pause = %+v, want it going on", got.Pauses[2])
	}
}

// TestWrongPhaseIsNamed checks an operation refused for the scenario's phase names it.
func TestWrongPhaseIsNamed(t *testing.T) {
	s, _ := deployedSession(t, &recordingDeployer{}, &recordingLinker{})
	if err := s.Resume(t.Context()); !errors.Is(err, ErrWrongPhase) || !strings.Contains(err.Error(), "it is running, not paused") {
		t.Fatalf("Resume while running = %v, want the phase named", err)
	}
	if err := s.Pause(t.Context()); err != nil {
		t.Fatalf("Pause: %v", err)
	}
	for name, err := range map[string]error{"Pause": s.Pause(t.Context()), "StopNode": s.StopNode(t.Context(), "sim1"), "ResetNode": s.ResetNode(t.Context(), "sim1")} {
		if !errors.Is(err, ErrWrongPhase) || !strings.Contains(err.Error(), "it is paused, not running") {
			t.Errorf("%s while paused = %v, want the phase named", name, err)
		}
	}
}
