package session

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"heracles/backend/orchestration/observer"
)

// fakeSources reports a fixed set of changed source files, or fails.
type fakeSources struct {
	changed []string
	err     error
}

func (f fakeSources) Changed(context.Context) ([]string, error) { return f.changed, f.err }

// openTestRun opens an observer run under dir.
func openTestRun(t *testing.T, dir string) *observer.Run {
	t.Helper()
	run, err := observer.Open(t.Context(), dir, "demo", nil, time.Now(), 1<<20)
	if err != nil {
		t.Fatalf("observer.Open: %v", err)
	}
	return run
}

// runNotes reads the notes of run under dir.
func runNotes(t *testing.T, dir string, run *observer.Run) []string {
	t.Helper()
	info, err := observer.ReadRun(t.Context(), dir, run.ID)
	if err != nil {
		t.Fatalf("ReadRun: %v", err)
	}
	return info.Notes
}

// runPauses returns the pauses recorded in run, under dir.
func runPauses(t *testing.T, dir string, run *observer.Run) []observer.Pause {
	t.Helper()
	info, err := observer.ReadRun(t.Context(), dir, run.ID)
	if err != nil {
		t.Fatalf("ReadRun: %v", err)
	}
	return info.Pauses
}

// TestResetNodeNotesChangedSources checks resetting a node notes the
// source files changed in place since the deploy, with a warning, and that
// a failed check is noted too while the reset goes on.
func TestResetNodeNotesChangedSources(t *testing.T) {
	dir := t.TempDir()
	s, _ := deployedSession(t, &recordingDeployer{}, &recordingLinker{})
	s.run = openTestRun(t, dir)
	evs, _ := follow(t, s)

	// Nothing changed is nothing to note
	s.cfg.Sources = fakeSources{}
	if err := s.ResetNode(context.Background(), "sim1"); err != nil {
		t.Fatalf("ResetNode: %v", err)
	}
	if notes := runNotes(t, dir, s.run); len(notes) != 0 {
		t.Fatalf("notes with unchanged sources = %v", notes)
	}

	s.cfg.Sources = fakeSources{changed: []string{"files/run.py", "scenario.yaml"}}
	if err := s.ResetNode(context.Background(), "sim1"); err != nil {
		t.Fatalf("ResetNode: %v", err)
	}
	want := "sources changed in place since the deploy, resetting sim1: files/run.py, scenario.yaml"
	waitEvent(t, evs, "observer: "+want)
	if notes := runNotes(t, dir, s.run); !slices.Equal(notes, []string{want}) {
		t.Fatalf("notes = %v, want [%s]", notes, want)
	}

	s.cfg.Sources = fakeSources{err: errors.New("permission denied")}
	if err := s.ResetNode(context.Background(), "plc1"); err != nil {
		t.Fatalf("ResetNode with a failing check: %v", err)
	}
	if notes := runNotes(t, dir, s.run); !slices.Contains(notes, "sources not checked resetting plc1: permission denied") {
		t.Fatalf("notes = %v, want the failed check", notes)
	}
}

// TestTeardownNotesChangedSources checks the teardown notes the source
// files changed in place during the run, binds read live included.
func TestTeardownNotesChangedSources(t *testing.T) {
	dir := t.TempDir()
	run := openTestRun(t, dir)
	s := recordedSession(exitScenario(), dir, &recordingDeployer{}, run)
	s.cfg.Sources = fakeSources{changed: []string{"files/model.fmu"}}
	stop := runSession(t, s)
	if notes := runNotes(t, dir, run); len(notes) != 0 {
		t.Fatalf("notes while running = %v", notes)
	}
	if err := stop(); err != nil {
		t.Fatalf("Run: %v", err)
	}
	want := "sources changed in place since the deploy, at teardown: files/model.fmu"
	if notes := runNotes(t, dir, run); !slices.Equal(notes, []string{want}) {
		t.Fatalf("notes = %v, want [%s]", notes, want)
	}
}
