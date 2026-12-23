package session

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"heracles/backend/orchestration/events"
	"heracles/backend/schema"
)

func newTestSession(sc *schema.Scenario, dir string, dep *recordingDeployer, lnk *recordingLinker) *Session {
	return New(Config{
		ID:             "demo",
		Scenario:       sc,
		Dir:            dir,
		SrcDir:         filepath.Join(dir, "src"),
		Deployer:       dep,
		Linker:         lnk,
		WifiMgr:        noWifi(),
		HardwareMgr:    noHardware(),
		Bus:            events.NewEventBus[events.Event](16),
		Deployment:     testDeployment(),
		VMDir:          "vm",
		ReadyTimeout:   time.Second,
		ReadyInterval:  10 * time.Millisecond,
		SignalMaxConns: 64,
	})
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

	evs, _ := s.Events()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()

	waitPhase(t, s)
	st := s.Status(context.Background())
	if st.ScenarioID != "demo" || st.Phase != "running" {
		t.Fatalf("status = %+v, want demo/running", st)
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("run() = %v", err)
	}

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

	evs, _ := s.Events()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()

	waitPhase(t, s)
	cancel()
	if err := <-done; err == nil {
		t.Fatal("run() = nil, want the teardown error")
	}
	if s.Phase().String() != "failed" {
		t.Errorf("phase = %q, want failed", s.Phase())
	}

	var sawWarning, sawCleanStop bool
	for e := range evs {
		if e.Kind == events.EventWarning {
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

// TestSessionDeployFailure checks a deploy error drives the session to "failed".
func TestSessionDeployFailure(t *testing.T) {
	sc := oneSignalScenario()
	sc.Nodes = []schema.Node{{Name: "n", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "img"}}}
	s := New(Config{
		ID:             "demo",
		Scenario:       sc,
		Dir:            t.TempDir(),
		SrcDir:         t.TempDir(),
		Deployer:       &recordingDeployer{deployErr: errors.New("deploy boom")},
		Linker:         &recordingLinker{},
		WifiMgr:        noWifi(),
		HardwareMgr:    noHardware(),
		Bus:            events.NewEventBus[events.Event](16),
		Deployment:     testDeployment(),
		VMDir:          "vm",
		ReadyTimeout:   time.Second,
		ReadyInterval:  10 * time.Millisecond,
		SignalMaxConns: 64,
	})

	evs, _ := s.Events()

	if err := s.Run(context.Background()); err == nil {
		t.Fatal("run() = nil, want a deploy error")
	}
	if s.Phase().String() != "failed" {
		t.Errorf("phase = %q, want failed", s.Phase())
	}

	var sawError bool
	for e := range evs {
		if e.Kind == events.EventError {
			sawError = true
		}
	}
	if !sawError {
		t.Error("expected an error event on the stream")
	}
}

// TestSessionDeployFailureReportsAFailedMedium checks a deploy error carries
// the error of a medium that had already stopped, which is usually its cause:
// a serial front that cannot listen leaves its members without a socket.
func TestSessionDeployFailureReportsAFailedMedium(t *testing.T) {
	sc := oneSignalScenario()
	sc.Nodes = []schema.Node{{Name: "n", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "img"}}}
	failed := make(chan struct{})
	s := New(Config{
		ID:             "demo",
		Scenario:       sc,
		Dir:            t.TempDir(),
		SrcDir:         t.TempDir(),
		Deployer:       afterDeployer{&recordingDeployer{deployErr: errors.New("deploy boom")}, failed},
		Linker:         &recordingLinker{},
		WifiMgr:        noWifi(),
		HardwareMgr:    noHardware(),
		Bus:            events.NewEventBus[events.Event](16),
		Deployment:     testDeployment(),
		VMDir:          "vm",
		ReadyTimeout:   time.Second,
		ReadyInterval:  10 * time.Millisecond,
		SignalMaxConns: 64,
	})
	s.media = []mediumEntry{{Name: "serial bus", Manager: &signallingRunner{err: errors.New("socket path too long"), done: failed}}}

	err := s.Run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "deploy boom") || !strings.Contains(err.Error(), "serial bus: socket path too long") {
		t.Fatalf("run() = %v, want the deploy error with the medium's", err)
	}
}

// TestAttachAllStopsAtFirstFailure checks a failing Attach ends the loop immediately.
func TestAttachAllStopsAtFirstFailure(t *testing.T) {
	first := &fakeAttacher{err: errors.New("attach boom")}
	second := &fakeAttacher{}
	media := []mediumEntry{
		{Name: "first", AttachMsg: "applying first", Manager: first},
		{Name: "second", AttachMsg: "applying second", Manager: second},
	}
	var emitted []string
	emit := func(_ events.EventKind, msg string) { emitted = append(emitted, msg) }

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
		{Name: "first", AttachMsg: "wiring first", Manager: &fakeAttacher{progress: "first wired"}},
		{Name: "second", AttachMsg: "wiring second", Manager: &fakeAttacher{progress: "second wired"}},
	}
	var emitted []string
	emit := func(kind events.EventKind, msg string) {
		if kind != events.EventInfo {
			t.Errorf("%q emitted as %v, want info", msg, kind)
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

// TestAttachAllSkipsNonAttachers checks a medium not implementing medium.Attacher is skipped.
func TestAttachAllSkipsNonAttachers(t *testing.T) {
	only := &fakeAttacher{}
	media := []mediumEntry{
		{Name: "no-attach medium", Manager: &fakeRunner{}},
		{Name: "attaches", Manager: only},
	}
	netns := map[string]string{"n": "/proc/1/ns/net"}
	if err := attachAll(t.Context(), media, netns, func(events.EventKind, string) {}); err != nil {
		t.Fatalf("attachAll() = %v, want no error", err)
	}
	if !only.called {
		t.Fatal("the only Attacher in the list was never called")
	}
	if only.netnses["n"] != "/proc/1/ns/net" {
		t.Fatalf("netnsByNode passed to Attach = %v, want it forwarded verbatim", only.netnses)
	}
}

// TestSessionMediumFailureEndsScenario checks a medium that stops ends the
// scenario in the failed phase, with its error.
func TestSessionMediumFailureEndsScenario(t *testing.T) {
	s := newTestSession(oneSignalScenario(), t.TempDir(), &recordingDeployer{}, &recordingLinker{})
	s.media = []mediumEntry{
		{Name: "medium", Manager: &fakeRunner{err: errors.New("medium boom")}},
		{Name: "idle medium", Manager: &fakeRunner{}},
	}

	evs, _ := s.Events()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()

	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "medium boom") {
			t.Fatalf("run() = %v, want the fatal service's own error", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("run did not return after the fatal service failed on its own")
	}
	if s.Phase().String() != "failed" {
		t.Errorf("phase = %q, want failed", s.Phase())
	}

	var sawError bool
	for e := range evs {
		if e.Kind == events.EventError && strings.Contains(e.Message, "medium stopped: medium boom") {
			sawError = true
		}
	}
	if !sawError {
		t.Error("expected an error event naming the fatal service's failure")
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
	s := New(Config{
		ID: "demo", Scenario: sc, Dir: t.TempDir(), Deployer: &recordingDeployer{}, Linker: &recordingLinker{},
		CANMedium: canMedium, WifiMgr: noWifi(), HardwareMgr: noHardware(),
		Bus: events.NewEventBus[events.Event](64), Deployment: testDeployment(), SignalMaxConns: 64,
		CANDefaultBitrate: 500_000, CANTxQueueFrames: 16, CANRestart: 100 * time.Millisecond,
	})
	evs, _ := s.Events()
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
