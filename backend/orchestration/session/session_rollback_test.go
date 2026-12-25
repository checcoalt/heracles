package session

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"heracles/backend/domain/medium/hardware"
	"heracles/backend/domain/medium/wifi"
	"heracles/backend/orchestration/events"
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

	s := New(Config{
		ID: "demo", Scenario: oneSignalScenario(), Dir: t.TempDir(), Deployer: &recordingDeployer{}, Linker: &recordingLinker{},
		WifiMgr:     wifi.NewManager(radio, radio, plan),
		HardwareMgr: hardware.NewManager(nil, failingHost{}, nil, hwPlan, ""),
		Bus:         events.NewEventBus(16), Deployment: testDeployment(), SignalMaxConns: 64,
	})
	evs, _ := s.Events()

	if err := s.Run(context.Background()); err == nil {
		t.Fatal("Run succeeded although the hardware check failed")
	}
	waitEvent(t, evs, "provisioning wifi")
	waitEvent(t, evs, "checking host hardware")
	if loaded, unloaded, _, _, _, _ := radio.snapshot(); loaded != 1 || !unloaded {
		t.Fatalf("loaded = %d, unloaded = %v; want the radios loaded then given back", loaded, unloaded)
	}
}

// failingTeardowner fails every Teardown with err.
type failingTeardowner struct{ err error }

// Teardown fails with f.err.
func (f failingTeardowner) Teardown(context.Context) error { return f.err }

// TestTeardownMediaJoinsEveryFailure checks every medium is torn down and
// each failure reaches the returned error and a warning.
func TestTeardownMediaJoinsEveryFailure(t *testing.T) {
	media := []mediumEntry{
		{Name: "links", LeftBehind: "links", Manager: failingTeardowner{errors.New("links boom")}},
		{Name: "signal bus", Manager: &fakeRunner{}},
		{Name: "CAN bus", LeftBehind: "vcan interfaces", Manager: failingTeardowner{errors.New("can boom")}},
	}
	var warnings []string
	emit := func(kind events.EventKind, msg string) {
		if kind == events.EventWarning {
			warnings = append(warnings, msg)
		}
	}
	err := teardownMedia(t.Context(), media, "teardown", emit)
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

	err := s.Run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "veth boom") || !strings.Contains(err.Error(), "remove boom") {
		t.Fatalf("Run() = %v, want the wiring error joined with the rollback's", err)
	}
	if s.Phase() != PhaseFailed {
		t.Fatalf("phase = %v, want failed", s.Phase())
	}
}

// TestRunJoinsTheTeardownErrorToAFailedMedium checks media that stop on
// their own, with a teardown that leaves containers behind, return every
// error.
func TestRunJoinsTheTeardownErrorToAFailedMedium(t *testing.T) {
	dep := &recordingDeployer{removeErr: errors.New("remove boom")}
	s := newTestSession(exitScenario(), t.TempDir(), dep, &recordingLinker{})
	s.media = []mediumEntry{
		{Name: "signal bus", Manager: &fakeRunner{err: errors.New("bus boom")}},
		{Name: "second bus", Manager: &fakeRunner{err: errors.New("second boom")}},
	}

	err := s.Run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "bus boom") || !strings.Contains(err.Error(), "second boom") || !strings.Contains(err.Error(), "remove boom") {
		t.Fatalf("Run() = %v, want the medium's error joined with the teardown's", err)
	}
	if s.Phase() != PhaseFailed {
		t.Fatalf("phase = %v, want failed", s.Phase())
	}
}

// TestStartupFailureIsAStartupError checks a failed startup returns a
// StartupError and keeps its message for Failure, while a medium stopping
// under a running scenario fails the session without being one.
func TestStartupFailureIsAStartupError(t *testing.T) {
	sc := linkedScenario()
	sc.Signals = oneSignalScenario().Signals
	s := newTestSession(sc, t.TempDir(), &recordingDeployer{}, &recordingLinker{createErr: errors.New("veth boom")})
	if got := s.Failure(); got != "" {
		t.Fatalf("Failure() before Run = %q, want none", got)
	}
	err := s.Run(context.Background())
	var startup *StartupError
	if !errors.As(err, &startup) || !strings.Contains(startup.Error(), "veth boom") {
		t.Fatalf("Run() = %v, want a StartupError carrying the wiring error", err)
	}
	if got := s.Failure(); !strings.Contains(got, "veth boom") {
		t.Fatalf("Failure() = %q, want the startup failure", got)
	}

	running := newTestSession(exitScenario(), t.TempDir(), &recordingDeployer{}, &recordingLinker{})
	running.media = []mediumEntry{{Name: "signal bus", Manager: &fakeRunner{err: errors.New("bus boom")}}}
	err = running.Run(context.Background())
	if err == nil || errors.As(err, &startup) {
		t.Fatalf("Run() = %v, want a failure that is not a StartupError", err)
	}
	if got := running.Failure(); !strings.Contains(got, "bus boom") {
		t.Fatalf("Failure() = %q, want the medium's failure", got)
	}
}

// TestSocketPathTooLongStartsNothing checks a scenario directory too long for
// the signal bus's socket fails the startup before any node is deployed.
func TestSocketPathTooLongStartsNothing(t *testing.T) {
	dep := &recordingDeployer{}
	dir := filepath.Join(t.TempDir(), strings.Repeat("a", 100))
	err := newTestSession(&schema.Scenario{ID: "demo", Topology: schema.Topology{Nodes: []schema.Node{{Name: "n", Runtime: schema.RuntimeImage}}}}, dir, dep, &recordingLinker{}).Run(t.Context())
	if err == nil || !strings.Contains(err.Error(), "limit of a Unix socket") {
		t.Fatalf("Run = %v, want the socket path refused", err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("scenario directory = %v, want nothing created", err)
	}
}
