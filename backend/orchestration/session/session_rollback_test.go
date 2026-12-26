package session

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"heracles/backend/domain/medium"
	"heracles/backend/domain/medium/hardware"
	"heracles/backend/domain/medium/wifi"
	"heracles/backend/schema"
)

// failingHost fails every host query, so hardware's Prepare fails.
type failingHost struct{}

// InterfaceExists fails.
func (failingHost) InterfaceExists(context.Context, string) (bool, error) {
	return false, errors.New("host unreadable")
}

// DefaultRouteInterfaces fails.
func (failingHost) DefaultRouteInterfaces(context.Context) ([]string, error) {
	return nil, errors.New("host unreadable")
}

// InterfaceForAddress fails.
func (failingHost) InterfaceForAddress(context.Context, string) (string, error) {
	return "", errors.New("host unreadable")
}

// TestRunUnloadsWifiWhenHardwarePrepareFails gives the hwsim radios back
// when the hardware check fails after wifi was already provisioned.
func TestRunUnloadsWifiWhenHardwarePrepareFails(t *testing.T) {
	radio := &fakeRadio{}
	plan := wifi.Plan{Radios: []wifi.RadioSpec{{Node: "ap", MAC: "02:00:00:00:00:00",
		Name: "wlan0", Radio: schema.Radio{Role: schema.RadioRoleAP, SSID: "net", FrequencyMHz: 2412}}}}
	hwPlan := hardware.Plan{Attachments: []hardware.Attachment{{Node: "plc", Port: "enp3s0", Mode: schema.HardwareModeMacvlan}}}

	sc := oneSignalScenario()
	c := testSessionConfig(sc, t.TempDir(), &recordingDeployer{}, &recordingLinker{})
	c.Prepare = ready(Prepared{Scenario: sc, WifiMgr: wifi.NewManager(radio, radio, plan), HardwareMgr: hardware.NewManager(nil, failingHost{}, nil, hwPlan, "")})
	s := New(c)
	evs, _ := follow(t, s)

	if err := runToEnd(context.Background(), s); err == nil {
		t.Fatal("Run succeeded although the hardware check failed")
	}
	waitEvent(t, evs, "provisioning wifi")
	waitEvent(t, evs, "checking host hardware")
	if loaded, unloaded, _, _, _, _ := radio.snapshot(); loaded != 1 || !unloaded {
		t.Fatalf("loaded = %d, unloaded = %v; want the radios loaded then given back", loaded, unloaded)
	}
}

// failingWirer attaches nothing and fails every Teardown with err.
type failingWirer struct{ err error }

// Attach does nothing.
func (failingWirer) Attach(context.Context, map[string]string, func(string)) ([]schema.Link, []medium.Fault) {
	return nil, nil
}

// DetachNode does nothing.
func (failingWirer) DetachNode(context.Context, string, map[string]string) []medium.Fault { return nil }

// Teardown fails with f.err.
func (f failingWirer) Teardown(context.Context) error { return f.err }

// TestTeardownMediaJoinsEveryFailure checks every medium is torn down and
// each failure reaches the returned error and a warning.
func TestTeardownMediaJoinsEveryFailure(t *testing.T) {
	media := []mediumEntry{
		{Name: "links", LeftBehind: "links", wirer: failingWirer{errors.New("links boom")}},
		{Name: "wifi", wirer: failingWirer{}},
		{Name: "CAN bus", LeftBehind: "vcan interfaces", wirer: failingWirer{errors.New("can boom")}},
	}
	var warnings []string
	emit := func(level slog.Level, msg string) {
		if level == slog.LevelWarn {
			warnings = append(warnings, msg)
		}
	}
	err := teardownMedia(t.Context(), media, emit)
	if err == nil || !strings.Contains(err.Error(), "teardown links: links boom") || !strings.Contains(err.Error(), "teardown CAN bus: can boom") {
		t.Fatalf("teardownMedia() = %v, want both failures", err)
	}
	if len(warnings) != 2 {
		t.Fatalf("warnings = %v, want one per failed medium", warnings)
	}
}

// TestRunJoinsTheRollbackErrorToTheCause checks a startup failure whose
// rollback leaves containers behind returns both errors.
func TestRunJoinsTheRollbackErrorToTheCause(t *testing.T) {
	sc := linkedScenario()
	sc.Signals = oneSignalScenario().Signals
	dep := &recordingDeployer{removeErr: errors.New("remove boom")}
	s := newTestSession(sc, t.TempDir(), dep, &recordingLinker{createErr: errors.New("veth boom")})

	err := runToEnd(context.Background(), s)
	if err == nil || !strings.Contains(err.Error(), "veth boom") || !strings.Contains(err.Error(), "remove boom") {
		t.Fatalf("Run() = %v, want the wiring error joined with the rollback's", err)
	}
	if s.Phase() != PhaseFailed {
		t.Fatalf("phase = %v, want failed", s.Phase())
	}
}

// TestRunJoinsTheTeardownErrorToAFailedBus checks a signal bus that stops by
// itself, with a teardown that leaves containers behind, gives both errors, and what
// was left behind alone in LeftBehind.
func TestRunJoinsTheTeardownErrorToAFailedBus(t *testing.T) {
	dir := t.TempDir()
	breakSignalBus(t, dir)
	s := newTestSession(exitScenario(), dir, &recordingDeployer{removeErr: errors.New("remove boom")}, &recordingLinker{})
	err := runToEnd(context.Background(), s)
	if err == nil || !strings.Contains(err.Error(), "signal bus stopped") || !strings.Contains(err.Error(), "remove boom") || s.Phase() != PhaseFailed {
		t.Fatalf("phase %v, failure %v; want the bus's error joined with the teardown's", s.Phase(), err)
	}
	if left := s.LeftBehind(); left == nil || strings.Contains(left.Error(), "signal bus") {
		t.Errorf("left behind = %v, want the teardown's error alone", left)
	}
}

// TestAStopDoesNotHideAFailure checks a startup that failed for a reason of its own as a
// stop came is failed for that reason: the stop did not end it.
func TestAStopDoesNotHideAFailure(t *testing.T) {
	ctx, cancel := context.WithCancelCause(context.Background())
	s := newTestSession(linkedScenario(), t.TempDir(), &recordingDeployer{}, &recordingLinker{onCreate: func() { cancel(errors.New("asked to stop")) }, createErr: errors.New("link boom")})
	if cause := s.Run(ctx); cause != nil || s.Phase() != PhaseFailed || !strings.Contains(fmt.Sprint(s.Failure()), "link boom") {
		t.Fatalf("Run() = %v, phase %v, failure %v; want it failed by itself", cause, s.Phase(), s.Failure())
	}
}

// TestAStopDoesNotHideAFailedBus checks a startup whose signal bus had stopped is failed
// for that, also when a stop then cut it short.
func TestAStopDoesNotHideAFailedBus(t *testing.T) {
	dir := t.TempDir()
	breakSignalBus(t, dir)
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, cancel)
	wait := make(chan struct{})
	dep := afterDeployer{&recordingDeployer{deployErr: context.Canceled}, wait}
	context.AfterFunc(ctx, func() { close(wait) })
	if err := runToEnd(ctx, newTestSession(exitScenario(), dir, dep, &recordingLinker{})); err == nil || !strings.Contains(err.Error(), "signal bus stopped") {
		t.Fatalf("failure = %v, want the bus's", err)
	}
}

// TestBroken checks a bus that stopped by itself is a failure even when a stop came
// too, and one the stop ended is not.
func TestBroken(t *testing.T) {
	stopped, cancel := context.WithCancel(context.Background())
	cancel()
	ended := make(chan struct{})
	close(ended)
	boom := errors.New("accept boom")
	for name, c := range map[string]struct {
		bus  *background
		want error
	}{
		"broke before the stop": {&background{ended: ended, err: boom}, boom},
		"ended by the stop":     {&background{ended: ended}, nil},
		"still running":         {&background{ended: make(chan struct{})}, nil},
	} {
		for range 20 {
			if err := (&Session{}).broken(stopped, c.bus); !errors.Is(err, c.want) || c.want == nil && err != nil {
				t.Fatalf("%s: broken() = %v, want %v", name, err, c.want)
			}
		}
	}
}

// TestAStoppedStartupDidNotFail checks a startup its context cuts short stops with
// that cause and no failure, unless it leaves something behind.
func TestAStoppedStartupDidNotFail(t *testing.T) {
	stop := errors.New("asked to stop")
	for name, removeErr := range map[string]error{"all undone": nil, "something left": errors.New("remove boom")} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancelCause(context.Background())
			dep := &recordingDeployer{removeErr: removeErr}
			s := newTestSession(linkedScenario(), t.TempDir(), dep, &recordingLinker{onCreate: func() { cancel(stop) }, createErr: context.Canceled})
			if cause := s.Run(ctx); cause != stop { //nolint:errorlint // the very cause comes back
				t.Fatalf("Run() = %v, want the stop's cause", cause)
			}
			want := PhaseStopped
			if removeErr != nil {
				want = PhaseFailed
			}
			if err := s.Failure(); s.Phase() != want || (err != nil) != (removeErr != nil) || err != nil && strings.Contains(err.Error(), "canceled") {
				t.Errorf("phase %v, failure %v; want %v", s.Phase(), err, want)
			}
		})
	}
}

// causeDeployer fails as the Docker client does once its context has ended: with
// the cause of the cancellation, not with context.Canceled.
type causeDeployer struct {
	*recordingDeployer
	stop func()
}

func (d causeDeployer) EnsureNetwork(ctx context.Context, _ string, _ map[string]string) (id, subnet string, err error) {
	d.stop()
	<-ctx.Done()
	return "", "", context.Cause(ctx)
}

// TestAStopReportedByItsCauseIsAStop checks a call that a Stop cut short does not
// make the scenario failed, whichever error the call returns.
func TestAStopReportedByItsCauseIsAStop(t *testing.T) {
	stop := errors.New("asked to stop")
	ctx, cancel := context.WithCancelCause(context.Background())
	s := newTestSession(linkedScenario(), t.TempDir(), causeDeployer{&recordingDeployer{}, func() { cancel(stop) }}, &recordingLinker{})
	if cause := s.Run(ctx); cause != stop || s.Phase() != PhaseStopped { //nolint:errorlint // the very cause comes back
		t.Fatalf("Run() = %v, phase %v, failure %v; want stopped", cause, s.Phase(), s.Failure())
	}
}

// TestACancelledCallWithNoStopIsAFailure checks an error that says cancelled while
// nobody asked for a stop still ends the scenario as failed.
func TestACancelledCallWithNoStopIsAFailure(t *testing.T) {
	s := newTestSession(linkedScenario(), t.TempDir(), &recordingDeployer{}, &recordingLinker{createErr: context.Canceled})
	if cause := s.Run(t.Context()); cause != nil || s.Phase() != PhaseFailed || s.Failure() == nil {
		t.Fatalf("Run() = %v, phase %v, failure %v; want failed with a reason", cause, s.Phase(), s.Failure())
	}
}

// TestSocketPathTooLongStartsNothing checks a scenario directory too long for
// the signal bus's socket fails the startup before any node is deployed.
func TestSocketPathTooLongStartsNothing(t *testing.T) {
	dep := &recordingDeployer{}
	dir := filepath.Join(t.TempDir(), strings.Repeat("a", 100))
	sc := &schema.Scenario{Topology: schema.Topology{Nodes: []schema.Node{{Name: "n", Runtime: schema.RuntimeImage}}}}
	err := runToEnd(t.Context(), newTestSession(sc, dir, dep, &recordingLinker{}))
	if err == nil || !strings.Contains(err.Error(), "limit of a Unix socket") {
		t.Fatalf("Run = %v, want the socket path refused", err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("scenario directory = %v, want nothing created", err)
	}
}
