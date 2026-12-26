package session

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"heracles/backend/adapters/docker"
	"heracles/backend/domain/deployment"
	"heracles/backend/orchestration/events"
	"heracles/backend/orchestration/observer"
	"heracles/backend/schema"
)

// testSessionConfig is the configuration of a test session over sc, in dir, that is
// prepared at once with no radio, no hardware and no run.
func testSessionConfig(sc *schema.Scenario, dir string, dep deployment.Deployer, lnk *recordingLinker) Config {
	return Config{
		ID:                   "demo",
		Scenario:             sc,
		Prepare:              ready(Prepared{Scenario: sc, WifiMgr: noWifi(), HardwareMgr: noHardware()}),
		Dir:                  dir,
		SrcDir:               filepath.Join(dir, "src"),
		Sources:              fakeSources{},
		Deployer:             dep,
		Linker:               lnk,
		Deployment:           testDeployment(),
		VMDir:                "vm",
		ReadyTimeout:         time.Second,
		ReadyInterval:        10 * time.Millisecond,
		VMMonitorTimeout:     time.Second,
		VMSnapshotTimeout:    10 * time.Second,
		SignalSampleInterval: time.Second,
		MediaQueueRecords:    16,
		Capturer:             &openerLog{},
		EvidenceTimeout:      time.Second,
		SignalMaxConns:       64,
		Space:                SpaceConfig{Free: func(context.Context, string) (uint64, error) { return 1 << 40, nil }, Low: 2, Reserve: 1, CheckInterval: time.Second},
		Logger:               slog.New(slog.DiscardHandler),
	}
}

// ready is a Prepare that answers p.
func ready(p Prepared) func(context.Context) (Prepared, error) {
	return func(context.Context) (Prepared, error) { return p, nil }
}

// newTestSession is a session over testSessionConfig.
func newTestSession(sc *schema.Scenario, dir string, dep deployment.Deployer, lnk *recordingLinker) *Session {
	return New(testSessionConfig(sc, dir, dep, lnk))
}

// recordedSession is newTestSession writing into run.
func recordedSession(sc *schema.Scenario, dir string, dep deployment.Deployer, run *observer.Run) *Session {
	c := testSessionConfig(sc, dir, dep, &recordingLinker{})
	c.Prepare = ready(Prepared{Scenario: sc, WifiMgr: noWifi(), HardwareMgr: noHardware(), Run: run})
	return New(c)
}

// follow makes s publish its events, from here on, and returns them with the
// function that ends the stream; call it before s runs.
func follow(t *testing.T, s *Session) (<-chan events.Event, func()) {
	t.Helper()
	bus := events.NewEventBus(nil)
	s.cfg.Logger = events.NewEventLogger(slog.New(slog.DiscardHandler), bus.Publish)
	return bus.Follow(t.Context(), 0, nil), func() { _ = bus.Close() }
}

// runToEnd runs s until it ends and returns why it failed, if it did.
func runToEnd(ctx context.Context, s *Session) error {
	_ = s.Run(ctx) //nolint:errcheck // the cause of the end, not a failure
	return s.Failure()
}

// breakSignalBus makes the signal bus of a session in dir fail as it starts: a
// directory that is not empty stands where its socket goes.
func breakSignalBus(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, socketRel, "taken"), 0o750); err != nil {
		t.Fatal(err)
	}
}

// TestPhaseString checks every phase renders, including an out-of-range value.
func TestPhaseString(t *testing.T) {
	cases := map[Phase]string{
		PhaseStarting: "starting",
		PhaseRunning:  "running",
		PhasePausing:  "pausing",
		PhasePaused:   "paused",
		PhaseStopping: "stopping",
		PhaseStopped:  "stopped",
		PhaseFailed:   "failed",
		Phase(99):     "unknown",
	}
	for p, want := range cases {
		if got := p.String(); got != want {
			t.Errorf("phase(%d).String() = %q, want %q", int(p), got, want)
		}
	}
}

// TestSessionLifecycle runs a session, checks it reaches "running" with a status
// that reflects the descriptor, then cancels and checks it stops cleanly.
func TestSessionLifecycle(t *testing.T) {
	s := newTestSession(oneSignalScenario(), t.TempDir(), &recordingDeployer{}, &recordingLinker{})

	evs, end := follow(t, s)
	stopped := errors.New("asked to stop")
	ctx, cancel := context.WithCancelCause(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()

	waitPhase(t, s)
	<-s.Up()
	cancel(stopped)
	if cause := <-done; cause != stopped || s.Failure() != nil || s.LeftBehind() != nil { //nolint:errorlint // the very cause comes back
		t.Fatalf("Run() = %v, failure %v, left behind %v; want a clean stop with its cause", cause, s.Failure(), s.LeftBehind())
	}
	end()

	var sawRunning, sawStopped bool
	for e := range evs {
		switch e.Message {
		case "running":
			sawRunning = true
		case "stopped":
			sawStopped = true
		}
	}
	if !sawRunning || !sawStopped {
		t.Errorf("event stream missing transitions: running=%v stopped=%v", sawRunning, sawStopped)
	}
}

// TestSessionTeardownFailureIsVisible checks a teardown that leaves containers
// behind is reported as a failed phase with a warning.
func TestSessionTeardownFailureIsVisible(t *testing.T) {
	sc := oneSignalScenario()
	sc.Nodes = []schema.Node{{Name: "n", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "img"}}}
	dep := &recordingDeployer{removeErr: errors.New("remove boom")}
	s := newTestSession(sc, t.TempDir(), dep, &recordingLinker{})

	evs, end := follow(t, s)
	stop := runSession(t, s)
	if err := stop(); err == nil || s.LeftBehind() == nil {
		t.Fatalf("failure = %v, left behind %v; want the teardown error", err, s.LeftBehind())
	}
	end()
	if s.Phase().String() != "failed" {
		t.Errorf("phase = %q, want failed", s.Phase())
	}

	var sawWarning, sawCleanStop bool
	for e := range evs {
		if e.Level == slog.LevelWarn {
			sawWarning = true
		}
		if e.Message == "stopped" {
			sawCleanStop = true
		}
	}
	if !sawWarning {
		t.Error("expected a teardown warning event on the stream")
	}
	if sawCleanStop {
		t.Error("stream reported a clean stop despite the teardown failure")
	}
}

// TestSessionDeployFailure checks a deploy error drives the session to "failed",
// with nothing left behind, and that it says so once the startup is undone.
func TestSessionDeployFailure(t *testing.T) {
	dep := &recordingDeployer{deployErr: errors.New("deploy boom")}
	s := newTestSession(exitScenario(), t.TempDir(), dep, &recordingLinker{})
	evs, end := follow(t, s)
	if cause := s.Run(t.Context()); cause != nil {
		t.Fatalf("Run() = %v, want no cause: it broke by itself", cause)
	}
	end()
	if err := s.Failure(); s.Phase() != PhaseFailed || err == nil || !strings.Contains(err.Error(), "deploy boom") || s.LeftBehind() != nil {
		t.Errorf("phase %v, failure %v, left behind %v; want the deploy's failure alone", s.Phase(), err, s.LeftBehind())
	}
	var last events.Event
	for e := range evs {
		last = e
	}
	if last.Level != slog.LevelError || !strings.Contains(last.Message, "deploy boom") {
		t.Errorf("last event = %+v, want the failure", last)
	}
	select {
	case <-s.Up():
		t.Error("a startup that failed says the scenario is up")
	default:
	}
}

// TestSessionRefusedByItsPreparation checks a scenario its preparation refuses
// deploys nothing and fails with the refusal.
func TestSessionRefusedByItsPreparation(t *testing.T) {
	dep := &recordingDeployer{}
	c := testSessionConfig(exitScenario(), t.TempDir(), dep, &recordingLinker{})
	refused := errors.New("not deployable")
	c.Prepare = func(context.Context) (Prepared, error) { return Prepared{}, refused }
	s := New(c)
	if err := runToEnd(t.Context(), s); !errors.Is(err, refused) || len(dep.deployed) != 0 {
		t.Fatalf("failure = %v with %d nodes deployed, want the refusal alone", err, len(dep.deployed))
	}
}

// TestSessionDeployFailureReportsAFailedBus checks a deploy error carries the error
// of the signal bus when it had already stopped, which is usually its cause: its
// members have no socket.
func TestSessionDeployFailureReportsAFailedBus(t *testing.T) {
	dir := t.TempDir()
	breakSignalBus(t, dir)
	wait := make(chan struct{})
	time.AfterFunc(100*time.Millisecond, func() { close(wait) })
	dep := afterDeployer{&recordingDeployer{deployErr: errors.New("deploy boom")}, wait}
	err := runToEnd(context.Background(), newTestSession(exitScenario(), dir, dep, &recordingLinker{}))
	if err == nil || !strings.Contains(err.Error(), "deploy boom") || !strings.Contains(err.Error(), "the signal bus had already stopped") {
		t.Fatalf("failure = %v, want the deploy error with the bus's", err)
	}
}

// TestSessionLeavesOutANodeThatExited checks a node that exits as it starts, on a
// link, does not stop the deploy: its neighbour keeps its interface with no cable,
// and the exit is told.
func TestSessionLeavesOutANodeThatExited(t *testing.T) {
	sc, dep, lnk := linkedScenario(), &recordingDeployer{}, &recordingLinker{}
	s := newTestSession(sc, t.TempDir(), exitedAtStart{dep, "id-heracles-testhome-demo-sim1"}, lnk)
	evs, _ := follow(t, s)
	stop := runSession(t, s)
	waitEvent(t, evs, `node "sim1" exited with code 1`)
	if got, want := lnk.interfaces(t, s.deployed(), sc.Nodes), map[string]string{"plc1:eth1": "no cable"}; !maps.Equal(got, want) {
		t.Errorf("interfaces = %v, want %v", got, want)
	}
	if err := stop(); err != nil {
		t.Fatalf("failure = %v", err)
	}
}

// exitedAtStart is a deployer whose container id exits with code 1 as it starts.
type exitedAtStart struct {
	*recordingDeployer
	id string
}

// Deploy starts the container and stops it when it is the one.
func (d exitedAtStart) Deploy(ctx context.Context, spec docker.ContainerSpec) (string, error) {
	id, err := d.recordingDeployer.Deploy(ctx, spec)
	if id == d.id {
		d.exit(id, 1)
	}
	return id, err
}

// TestAttachAllStopsAtFirstFailure checks a failing Attach ends the loop immediately.
func TestAttachAllStopsAtFirstFailure(t *testing.T) {
	first := &fakeAttacher{err: errors.New("attach boom")}
	second := &fakeAttacher{}
	media := []mediumEntry{
		{Name: "first", AttachMsg: "applying first", wirer: first},
		{Name: "second", AttachMsg: "applying second", wirer: second},
	}
	var emitted []string
	emit := func(_ slog.Level, msg string) { emitted = append(emitted, msg) }

	err := attachAll(t.Context(), media, map[string]string{"n": "/proc/1/ns/net"}, emit)
	if err == nil || !strings.Contains(err.Error(), "attach boom") {
		t.Fatalf("attachAll() = %v, want the first medium's own error", err)
	}
	if !first.called {
		t.Fatal("the failing medium's Attach was never called")
	}
	if second.called {
		t.Fatal("attachAll called a later medium's Attach after an earlier one failed")
	}
	for _, msg := range emitted {
		if msg == "applying second" {
			t.Fatal("attachAll emitted the second medium's attachMsg despite never reaching it")
		}
	}
}

// TestAttachAllEmitsEachMediumsProgress checks attachAll announces each
// medium, then the resources it reports wiring, at info and in order.
func TestAttachAllEmitsEachMediumsProgress(t *testing.T) {
	media := []mediumEntry{
		{Name: "first", AttachMsg: "wiring first", wirer: &fakeAttacher{progress: "first wired"}},
		{Name: "second", AttachMsg: "wiring second", wirer: &fakeAttacher{progress: "second wired"}},
	}
	var emitted []string
	emit := func(level slog.Level, msg string) {
		if level != slog.LevelInfo {
			t.Errorf("%q emitted as %v, want info", msg, level)
		}
		emitted = append(emitted, msg)
	}
	if err := attachAll(t.Context(), media, nil, emit); err != nil {
		t.Fatalf("attachAll() = %v", err)
	}
	if want := []string{"wiring first", "first wired", "wiring second", "second wired"}; !slices.Equal(emitted, want) {
		t.Fatalf("emitted %q, want %q", emitted, want)
	}
}

// TestSessionSignalBusFailureEndsScenario checks a signal bus that stops ends the
// scenario in the failed phase, with its error.
func TestSessionSignalBusFailureEndsScenario(t *testing.T) {
	dir := t.TempDir()
	breakSignalBus(t, dir)
	s := newTestSession(oneSignalScenario(), dir, &recordingDeployer{}, &recordingLinker{})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if cause := s.Run(ctx); cause != nil {
		t.Fatalf("Run() = %v, want it to end by itself", cause)
	}
	if err := s.Failure(); s.Phase() != PhaseFailed || err == nil || !strings.HasPrefix(err.Error(), "signal bus stopped: ") {
		t.Errorf("phase %v, failure %v; want the bus's", s.Phase(), err)
	}
}

// TestSessionRunsACANBus checks a scenario with a CAN bus gets a vcan
// interface in each member's namespace while it runs, removed at teardown.
func TestSessionRunsACANBus(t *testing.T) {
	sc := oneSignalScenario()
	sc.Nodes = []schema.Node{
		{Name: "ecu1", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "img"}},
		{Name: "ecu2", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "img"}},
	}
	sc.Buses = []schema.Bus{{Name: "can0", Kind: schema.BusKindCAN, Members: []string{"ecu1", "ecu2"}}}
	canMedium := &recordingCanMedium{}
	c := testSessionConfig(sc, t.TempDir(), &recordingDeployer{}, &recordingLinker{})
	c.CANMedium, c.CANDefaultBitrate, c.CANTxQueueFrames, c.CANRestart = canMedium, 500_000, 16, 100*time.Millisecond
	s := New(c)
	evs, _ := follow(t, s)
	stop := runSession(t, s)
	waitEvent(t, evs, "CAN bus can0 wired: ecu1, ecu2")
	if created, _ := canMedium.snapshot(); len(created) != 2 {
		t.Fatalf("vcan interfaces created = %v, want one per member", created)
	}
	if err := stop(); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if _, removed := canMedium.snapshot(); len(removed) != 2 {
		t.Fatalf("vcan interfaces removed = %v, want both", removed)
	}
}
