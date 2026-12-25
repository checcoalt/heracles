package session

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"heracles/backend/orchestration/events"
	"heracles/backend/orchestration/observer"
	"heracles/backend/schema"
)

// exitScenario is one image node, n, whose container is id-heracles-testhome-demo-n.
func exitScenario() *schema.Scenario {
	sc := oneSignalScenario()
	sc.Nodes = []schema.Node{{Name: "n", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "img"}}}
	return sc
}

const exitNodeID = "id-heracles-testhome-demo-n"

// waitEvent reads evs until an event whose message contains want arrives,
// failing the test after a second.
func waitEvent(t *testing.T, evs <-chan events.Event, want string) events.Event {
	t.Helper()
	deadline := time.After(time.Second)
	for {
		select {
		case e, ok := <-evs:
			if !ok {
				t.Fatalf("event stream closed before %q", want)
			}
			if strings.Contains(e.Message, want) {
				return e
			}
		case <-deadline:
			t.Fatalf("no event containing %q", want)
		}
	}
}

// noEvent checks no event containing unwanted arrives on evs within a short
// window -- long enough for a watcher woken by the operation to report.
func noEvent(t *testing.T, evs <-chan events.Event) {
	const unwanted = "exited with code"
	t.Helper()
	deadline := time.After(100 * time.Millisecond)
	for {
		select {
		case e, ok := <-evs:
			if !ok {
				return
			}
			if strings.Contains(e.Message, unwanted) {
				t.Fatalf("unexpected event %q", e.Message)
			}
		case <-deadline:
			return
		}
	}
}

// runSession starts s and waits until it is running; the returned stop
// cancels it and returns Run's error.
func runSession(t *testing.T, s *Session) func() error {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- runToEnd(ctx, s) }()
	waitPhase(t, s)
	return func() error {
		cancel()
		return <-done
	}
}

// TestNodeExitIsReportedAndRecorded checks a container stopping on its own
// is a warning on the event stream and a node exit in the run, while the
// scenario stays running.
func TestNodeExitIsReportedAndRecorded(t *testing.T) {
	dir := t.TempDir()
	run, err := observer.Open(t.Context(), dir, "demo", "rev", nil, time.Now(), observer.Limits{ChunkBytes: 1 << 20, MaxRunBytes: 1 << 30})
	if err != nil {
		t.Fatalf("observer.Open: %v", err)
	}
	dep := &recordingDeployer{}
	s := recordedSession(exitScenario(), dir, dep, run)
	evs, _ := follow(t, s)
	stop := runSession(t, s)

	dep.exit(exitNodeID, 3)
	e := waitEvent(t, evs, `node "n" exited with code 3`)
	if e.Level != slog.LevelWarn {
		t.Fatalf("event kind = %v, want a warning", e.Level)
	}
	if s.Phase() != PhaseRunning {
		t.Fatalf("phase = %v, want running: a node exit does not stop the scenario", s.Phase())
	}
	info, err := observer.ReadRun(t.Context(), dir, run.ID)
	if err != nil {
		t.Fatalf("ReadRun: %v", err)
	}
	if len(info.NodeExits) != 1 || info.NodeExits[0].Node != "n" || info.NodeExits[0].ExitCode != 3 {
		t.Fatalf("node exits = %+v, want one exit of n with code 3", info.NodeExits)
	}
	if err := stop(); err != nil {
		t.Fatalf("Run: %v", err)
	}
}

// TestNodeExitIsRecordedWhenItHappened checks an exit during a long operation, such
// as a snapshot, is recorded with the moment the container stopped, not the one the
// operation ended.
func TestNodeExitIsRecordedWhenItHappened(t *testing.T) {
	dir := t.TempDir()
	run := openTestRun(t, dir)
	dep := &recordingDeployer{}
	s := recordedSession(exitScenario(), dir, dep, run)
	evs, _ := follow(t, s)
	stop := runSession(t, s)

	s.ops.Lock()
	dep.exit(exitNodeID, 3)
	time.Sleep(200 * time.Millisecond)
	ended := time.Now()
	s.ops.Unlock()
	waitEvent(t, evs, `node "n" exited with code 3`)
	info, err := observer.ReadRun(t.Context(), dir, run.ID)
	if err != nil {
		t.Fatalf("ReadRun: %v", err)
	}
	if late := info.NodeExits[0].At.Sub(ended); late > -100*time.Millisecond {
		t.Fatalf("exit recorded %v from the end of the operation, want when it happened, about 200ms before", late)
	}
	if err := stop(); err != nil {
		t.Fatalf("Run: %v", err)
	}
}

// TestCleanNodeExitIsInfo checks a container that finishes with status 0 is
// reported as information, not as a warning.
func TestCleanNodeExitIsInfo(t *testing.T) {
	dep := &recordingDeployer{}
	s := newTestSession(exitScenario(), t.TempDir(), dep, &recordingLinker{})
	evs, _ := follow(t, s)
	stop := runSession(t, s)

	dep.exit(exitNodeID, 0)
	if e := waitEvent(t, evs, `node "n" exited with code 0`); e.Level != slog.LevelInfo {
		t.Fatalf("event kind = %v, want info", e.Level)
	}
	if err := stop(); err != nil {
		t.Fatalf("Run: %v", err)
	}
}

// TestTeardownStopsAreNotNodeExits checks the containers the teardown stops
// raise no node exit.
func TestTeardownStopsAreNotNodeExits(t *testing.T) {
	s := newTestSession(exitScenario(), t.TempDir(), &recordingDeployer{}, &recordingLinker{})
	evs, _ := follow(t, s)
	stop := runSession(t, s)
	if err := stop(); err != nil {
		t.Fatalf("Run: %v", err)
	}
	noEvent(t, evs)
}

// TestPauseIsNotANodeExitAndResumeRearms checks pausing (which stops every
// container) raises no node exit, and a container that dies after the resume
// is still reported.
func TestPauseIsNotANodeExitAndResumeRearms(t *testing.T) {
	dep := &recordingDeployer{}
	s := newTestSession(exitScenario(), t.TempDir(), dep, &recordingLinker{})
	evs, _ := follow(t, s)
	stop := runSession(t, s)

	if err := s.Pause(context.Background()); err != nil {
		t.Fatalf("Pause: %v", err)
	}
	noEvent(t, evs)
	if err := s.Resume(context.Background()); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	noEvent(t, evs)
	dep.exit(exitNodeID, 2)
	waitEvent(t, evs, `node "n" exited with code 2`)
	if err := stop(); err != nil {
		t.Fatalf("Run: %v", err)
	}
}

// TestNodeOperationsAreNotNodeExits checks the stops behind StopNode,
// RestartNode and RemoveNode raise no node exit, and that the restarted and
// the rebuilt containers are watched again.
func TestNodeOperationsAreNotNodeExits(t *testing.T) {
	dep := &recordingDeployer{}
	s, mgr := deployedSession(t, dep, &recordingLinker{})
	evs, _ := follow(t, s)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	s.watchCtx = ctx
	s.containersStarted(mgr)
	simID, _ := mgr.ContainerID("sim1")

	if err := s.RestartNode(context.Background(), "sim1"); err != nil {
		t.Fatalf("RestartNode: %v", err)
	}
	noEvent(t, evs)
	dep.exit(simID, 4)
	waitEvent(t, evs, `node "sim1" exited with code 4`)

	if err := s.RemoveNode(context.Background(), "sim1"); err != nil {
		t.Fatalf("RemoveNode: %v", err)
	}
	noEvent(t, evs)
	rebuilt, _ := mgr.ContainerID("sim1")
	dep.exit(rebuilt, 5)
	waitEvent(t, evs, `node "sim1" exited with code 5`)

	if err := s.StopNode(context.Background(), "plc1"); err != nil {
		t.Fatalf("StopNode: %v", err)
	}
	noEvent(t, evs)
}

// exitingDeployer is a recordingDeployer whose containers stop as soon as
// they are watched.
type exitingDeployer struct {
	*recordingDeployer
}

// Wait reports an immediate exit with code 1.
func (exitingDeployer) Wait(context.Context, string) (int, error) { return 1, nil }

// TestNodeExitDuringStartupIsReported checks a container that stops while
// the session is still wiring its media is reported like any exit, without a
// data race on the media the watcher disconnects it from.
func TestNodeExitDuringStartupIsReported(t *testing.T) {
	for range 10 {
		s := newTestSession(exitScenario(), t.TempDir(), &recordingDeployer{}, &recordingLinker{})
		s.cfg.Deployer = exitingDeployer{&recordingDeployer{}}
		evs, _ := follow(t, s)
		stop := runSession(t, s)
		waitEvent(t, evs, `node "n" exited with code 1`)
		if err := stop(); err != nil {
			t.Fatalf("Run: %v", err)
		}
	}
}

// failingWaitDeployer is a recordingDeployer that cannot watch its
// containers.
type failingWaitDeployer struct {
	*recordingDeployer
}

// Wait fails at once.
func (failingWaitDeployer) Wait(context.Context, string) (int, error) {
	return 0, errors.New("wait boom")
}

// TestUnwatchableContainerIsAWarning checks a container whose exit cannot be
// watched is a warning, not a node exit.
func TestUnwatchableContainerIsAWarning(t *testing.T) {
	s := newTestSession(exitScenario(), t.TempDir(), &recordingDeployer{}, &recordingLinker{})
	s.cfg.Deployer = failingWaitDeployer{&recordingDeployer{}}
	evs, _ := follow(t, s)
	stop := runSession(t, s)
	if e := waitEvent(t, evs, `node "n": cannot watch its container: wait boom`); e.Level != slog.LevelWarn {
		t.Fatalf("event kind = %v, want a warning", e.Level)
	}
	if err := stop(); err != nil {
		t.Fatalf("Run: %v", err)
	}
}
