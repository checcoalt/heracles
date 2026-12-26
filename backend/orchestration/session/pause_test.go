package session

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"heracles/backend/orchestration/events"
)

// refusing fails a call on node's container with err.
func refusing(node string, err error) func(context.Context, string) error {
	return func(_ context.Context, id string) error {
		if id == containerOf(node) {
			return err
		}
		return nil
	}
}

// noProblem checks that evs, whose stream has ended, holds no event above info.
func noProblem(t *testing.T, evs <-chan events.Event) {
	t.Helper()
	for e := range evs {
		if e.Level > 0 {
			t.Fatalf("event %v %q, want none above info", e.Level, e.Message)
		}
	}
}

// TestPauseAndResume checks a pause freezes every container in place and a
// resume thaws it: no container stops or restarts, every node keeps its
// namespace and links, and the exit watch armed at deploy still reports a node
// that exits after the resume.
func TestPauseAndResume(t *testing.T) {
	dep, lnk := &recordingDeployer{}, &recordingLinker{}
	s, mgr := deployedSession(t, dep, lnk)
	s.watchCtx = t.Context()
	s.containersStarted(mgr)
	evs, _ := follow(t, s)
	before, err := mgr.RunningNamespaces(t.Context(), []string{"plc1", "sim1"})
	if err != nil {
		t.Fatalf("Namespaces: %v", err)
	}
	created, removed := lnk.snapshot()

	if err := s.Pause(context.Background()); err != nil || s.Phase() != PhasePaused {
		t.Fatalf("Pause = %v, phase %v; want paused", err, s.Phase())
	}
	if got := dep.frozenNodes(); !slices.Equal(got, []string{"plc1", "sim1"}) {
		t.Fatalf("frozen = %v, want both nodes", got)
	}
	if err := s.Resume(context.Background()); err != nil || s.Phase() != PhaseRunning {
		t.Fatalf("Resume = %v, phase %v; want running", err, s.Phase())
	}
	if got := dep.frozenNodes(); len(got) != 0 || len(dep.stopped) != 0 || len(dep.restarted) != 0 {
		t.Fatalf("frozen %v, stopped %v, restarted %v; want every node thawed, none stopped", got, dep.stopped, dep.restarted)
	}
	after, err := mgr.RunningNamespaces(t.Context(), []string{"plc1", "sim1"})
	if err != nil || !maps.Equal(after, before) {
		t.Fatalf("namespaces %v -> %v (%v), want unchanged", before, after, err)
	}
	if c, r := lnk.snapshot(); len(c) != len(created) || len(r) != len(removed) {
		t.Fatalf("links created/removed %d/%d -> %d/%d, want untouched", len(created), len(removed), len(c), len(r))
	}
	dep.exit(containerOf("sim1"), 3)
	waitEvent(t, evs, `node "sim1" exited with code 3`)
}

// TestPauseThatFailsFreezesNobody checks a pause that some nodes refuse thaws the
// others and leaves the scenario running, its error naming every node that
// refused, and that it can be asked for again.
func TestPauseThatFailsFreezesNobody(t *testing.T) {
	boom := errors.New("freezer busy")
	dep := &recordingDeployer{onPause: func(_ context.Context, id string) error {
		if id == containerOf("left") || id == containerOf("alone") {
			return boom
		}
		return nil
	}}
	s, _ := runningSession(t, starScenario(), dep, &recordingLinker{})
	evs, _ := follow(t, s)

	err := s.Pause(t.Context())
	if !errors.Is(err, boom) || !strings.Contains(err.Error(), `node "left"`) || !strings.Contains(err.Error(), `node "alone"`) {
		t.Fatalf("Pause = %v, want the failure of left and of alone", err)
	}
	if got := dep.frozenNodes(); len(got) != 0 || s.Phase() != PhaseRunning {
		t.Fatalf("frozen = %v, phase %v; want nobody frozen and running", got, s.Phase())
	}
	waitEvent(t, evs, "freezer busy")

	dep.onPause = nil
	if err := s.Pause(t.Context()); err != nil || s.Phase() != PhasePaused {
		t.Fatalf("second Pause = %v, phase %v; want paused", err, s.Phase())
	}
}

// TestPauseThatCannotBeUndoneStaysPaused checks a failed pause whose thaw fails too
// leaves the scenario paused, so a resume can be tried again.
func TestPauseThatCannotBeUndoneStaysPaused(t *testing.T) {
	stuck := errors.New("cannot thaw")
	dep := &recordingDeployer{onPause: refusing("left", errors.New("freezer busy")), onUnpause: refusing("hub", stuck)}
	s, _ := runningSession(t, starScenario(), dep, &recordingLinker{})
	if err := s.Pause(t.Context()); !errors.Is(err, stuck) || s.Phase() != PhasePaused {
		t.Fatalf("Pause = %v, phase %v; want both failures and paused", err, s.Phase())
	}
	dep.onUnpause = nil
	if err := s.Resume(t.Context()); err != nil || s.Phase() != PhaseRunning || len(dep.frozenNodes()) != 0 {
		t.Fatalf("Resume = %v, phase %v, frozen %v; want running", err, s.Phase(), dep.frozenNodes())
	}
}

// TestResumeThatFailsCanBeRetried checks a resume that a node refuses thaws the
// others and leaves the scenario paused, and that a second one ends it.
func TestResumeThatFailsCanBeRetried(t *testing.T) {
	dep := &recordingDeployer{onUnpause: refusing("hub", errors.New("cannot thaw"))}
	s, _ := runningSession(t, starScenario(), dep, &recordingLinker{})
	if err := s.Pause(t.Context()); err != nil {
		t.Fatalf("Pause: %v", err)
	}
	if err := s.Resume(t.Context()); err == nil || !strings.Contains(err.Error(), `node "hub"`) || s.Phase() != PhasePaused {
		t.Fatalf("Resume = %v, phase %v; want hub's failure and paused", err, s.Phase())
	}
	if got := dep.frozenNodes(); !slices.Equal(got, []string{"hub"}) {
		t.Fatalf("frozen = %v, want hub alone", got)
	}
	dep.onUnpause = nil
	if err := s.Resume(t.Context()); err != nil || s.Phase() != PhaseRunning || len(dep.frozenNodes()) != 0 {
		t.Fatalf("second Resume = %v, phase %v, frozen %v; want running", err, s.Phase(), dep.frozenNodes())
	}
}

// TestPauseLeavesOutNodesThatEnded checks containers that have exited, and one that
// exits as it is being frozen or while it is, fail neither a pause nor a resume.
func TestPauseLeavesOutNodesThatEnded(t *testing.T) {
	dep := &recordingDeployer{}
	s, _ := runningSession(t, starScenario(), dep, &recordingLinker{})
	dep.exit(containerOf("left"), 1)
	dep.onPause = func(_ context.Context, id string) error {
		if id == containerOf("alone") {
			dep.exit(id, 1)
		}
		return nil
	}
	if err := s.Pause(t.Context()); err != nil || s.Phase() != PhasePaused {
		t.Fatalf("Pause = %v, phase %v; want paused", err, s.Phase())
	}
	if got := dep.frozenNodes(); !slices.Equal(got, []string{"hub", "right"}) {
		t.Fatalf("frozen = %v, want the two that run", got)
	}
	dep.exit(containerOf("right"), 137)
	if err := s.Resume(t.Context()); err != nil || s.Phase() != PhaseRunning {
		t.Fatalf("Resume = %v, phase %v; want running", err, s.Phase())
	}
}

// TestStopDuringAPauseOrAResume checks stopping the scenario while its nodes are
// being frozen or thawed is a plain stop: no failure is told, and the call that was
// cut short ends as cancelled.
func TestStopDuringAPauseOrAResume(t *testing.T) {
	for _, during := range []string{"pause", "resume"} {
		t.Run(during, func(t *testing.T) {
			dep := &recordingDeployer{}
			s := newTestSession(exitScenario(), t.TempDir(), dep, &recordingLinker{})
			evs, closeStream := follow(t, s)
			stop := runSession(t, s)
			entered := make(chan struct{})
			// As the Docker client, which answers a cancelled call with its context's cause
			hang := func(ctx context.Context, _ string) error {
				close(entered)
				<-ctx.Done()
				return context.Cause(ctx)
			}
			call := s.Pause
			if during == "pause" {
				dep.onPause = hang
			} else {
				if err := s.Pause(t.Context()); err != nil {
					t.Fatalf("Pause: %v", err)
				}
				dep.onUnpause, call = hang, s.Resume
			}
			cut := make(chan error, 1)
			go func() { cut <- call(context.Background()) }()
			<-entered
			if err := stop(); err != nil || s.Phase() != PhaseStopped {
				t.Fatalf("Run = %v, phase %v; want a clean stop", err, s.Phase())
			}
			if err := <-cut; !errors.Is(err, context.Canceled) {
				t.Fatalf("%s = %v, want it cancelled", during, err)
			}
			closeStream()
			noProblem(t, evs)
		})
	}
}

// TestPauseIsBounded checks a daemon that never answers a freeze fails the pause
// at the time limit of a Docker call, and holds no other operation.
func TestPauseIsBounded(t *testing.T) {
	dep := &recordingDeployer{onPause: func(ctx context.Context, _ string) error {
		<-ctx.Done()
		return context.Cause(ctx)
	}}
	c := testSessionConfig(linkedScenario(), t.TempDir(), dep, &recordingLinker{})
	c.Deployment.CleanupTimeout = 10 * time.Millisecond
	s, _ := runningWith(t, c, Prepared{Scenario: c.Scenario, WifiMgr: noWifi(), HardwareMgr: noHardware()})
	done := make(chan error, 1)
	go func() { done <- s.Pause(context.Background()) }()
	select {
	case err := <-done:
		if !errors.Is(err, context.DeadlineExceeded) || s.Phase() != PhaseRunning {
			t.Fatalf("Pause = %v, phase %v; want the time limit and running", err, s.Phase())
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Pause waits for a daemon that never answers")
	}
}

// TestStoppingAPausedScenario checks a paused scenario tears down cleanly, each
// container stopped, then removed.
func TestStoppingAPausedScenario(t *testing.T) {
	dep := &recordingDeployer{}
	s := newTestSession(exitScenario(), t.TempDir(), dep, &recordingLinker{})
	stop := runSession(t, s)
	if err := s.Pause(context.Background()); err != nil {
		t.Fatalf("Pause: %v", err)
	}
	if err := stop(); err != nil || s.Phase() != PhaseStopped {
		t.Fatalf("Run = %v, phase %v; want a clean stop", err, s.Phase())
	}
	if want := []string{"pause " + exitNodeID, "stop " + exitNodeID, "remove " + exitNodeID}; !slices.Equal(dep.lifecycle, want) {
		t.Fatalf("lifecycle = %v, want %v", dep.lifecycle, want)
	}
}
