package session

import (
	"context"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"heracles/backend/adapters/docker"
	"heracles/backend/adapters/dot11"
	"heracles/backend/domain/medium/wifi"
	"heracles/backend/orchestration/observer"
	"heracles/backend/schema"
)

// lostRadio is a fakeRadio that finds no radio once lost is set.
type lostRadio struct {
	fakeRadio
	lost bool
}

// FindRadios finds nothing once lost is set.
func (r *lostRadio) FindRadios(ctx context.Context, macs []string) (map[string]dot11.Radio, error) {
	if r.lost {
		return nil, errors.New("not in the host's namespace")
	}
	return r.fakeRadio.FindRadios(ctx, macs)
}

// TestARadioFaultKeepsNobodyOffTheirLinks checks a node whose radio does not come back
// is started with the error and with its cable, and that a healthy node starts without
// one.
func TestARadioFaultKeepsNobodyOffTheirLinks(t *testing.T) {
	radioIface := schema.Interface{Name: "wlan0", Radio: &schema.Radio{Role: schema.RadioRoleStation, SSID: "net", FrequencyMHz: 2412}}
	sc := &schema.Scenario{Topology: schema.Topology{
		Nodes: []schema.Node{
			imageNode("sta", radioIface, schema.Interface{Name: "eth1", Address: "10.0.0.1/24"}),
			imageNode("plc", schema.Interface{Name: "eth1", Address: "10.0.0.2/24"}, schema.Interface{Name: "eth2", Address: "10.0.1.2/24"}),
			imageNode("hmi", schema.Interface{Name: "eth1", Address: "10.0.1.3/24"}),
		},
		Links: []schema.Link{wiredLink("sta:eth1", "plc:eth1"), wiredLink("plc:eth2", "hmi:eth1")},
	}}
	radio, lnk := &lostRadio{}, &recordingLinker{}
	s, mgr := runningWith(t, testSessionConfig(sc, t.TempDir(), &recordingDeployer{}, lnk),
		Prepared{Scenario: sc, WifiMgr: wifi.NewManager(radio, radio, wifi.BuildPlan(sc.Nodes)), HardwareMgr: noHardware()})
	cabled := map[string]string{"sta:eth1": "cable", "plc:eth1": "cable", "plc:eth2": "cable", "hmi:eth1": "cable"}
	radio.lost = true
	if err := s.RestartNode(t.Context(), "sta"); err == nil || !strings.Contains(err.Error(), "not in the host's namespace") {
		t.Fatalf("RestartNode(sta) = %v, want its radio's fault", err)
	}
	if got := lnk.interfaces(t, mgr, sc.Nodes); !maps.Equal(got, cabled) {
		t.Fatalf("interfaces after sta's start = %v, want %v", got, cabled)
	}
	if err := s.RestartNode(t.Context(), "hmi"); err != nil {
		t.Fatalf("RestartNode(hmi) = %v, want no fault of its own", err)
	}
	if got := lnk.interfaces(t, mgr, sc.Nodes); !maps.Equal(got, cabled) {
		t.Fatalf("interfaces after hmi's start = %v, want %v", got, cabled)
	}
}

// blindDeployer is a recordingDeployer that cannot tell the state of one container.
type blindDeployer struct {
	*recordingDeployer
	blind string
}

// Inspect fails for the blind container.
func (d *blindDeployer) Inspect(ctx context.Context, id string) (docker.ContainerState, error) {
	if id == d.blind {
		return docker.ContainerState{}, errors.New("inspect timed out")
	}
	return d.recordingDeployer.Inspect(ctx, id)
}

// TestAFaultElsewhereIsAWarning checks the stop, the start and the reset of a node go on
// when the state of another cannot be read: that is a warning, and the other node stays
// on its bus.
func TestAFaultElsewhereIsAWarning(t *testing.T) {
	ops := append(slices.Clone(freshOps), nodeOp{"stop", func(s *Session, n string) error { return s.StopNode(context.Background(), n) }})
	for _, op := range ops {
		t.Run(op.name, func(t *testing.T) {
			dep, medium := &blindDeployer{recordingDeployer: &recordingDeployer{}}, &recordingCanMedium{}
			s := canSession(t, dep, medium, "ecu1", "ecu2")
			s.cfg.Scenario.Nodes = append(s.cfg.Scenario.Nodes, imageNode("other"))
			dir := t.TempDir()
			s.run = openTestRun(t, dir)
			evs, _ := follow(t, s)
			dep.blind = containerOf("ecu2")
			if err := op.call(s, "ecu1"); err != nil {
				t.Fatalf("%s = %v, want ecu2's fault to be a warning", op.name, err)
			}
			waitEvent(t, evs, "inspect timed out")
			created, _ := medium.snapshot()
			if last := created[len(created)-1]; !strings.Contains(last, containerOf("ecu2")) {
				t.Fatalf("bus last wired with %v, want ecu2 on it", created)
			}
			notes := strings.Join(runNotes(t, dir, s.run), "\n")
			if !strings.Contains(notes, `node "ecu2"`) || !strings.Contains(notes, "inspect timed out") {
				t.Fatalf("run notes = %q, want ecu2's fault", notes)
			}
			if lost := strings.Contains(notes, `node "ecu2" has no egress`); lost != (op.name != "stop") {
				t.Fatalf("run notes = %q, egress lost %v; want it with a container that starts", notes, lost)
			}
		})
	}
}

// TestExitDuringAnOperationIsInTheRun checks a node that crashes while an operation
// holds the scenario, which is then stopped, is in the run.
func TestExitDuringAnOperationIsInTheRun(t *testing.T) {
	dep, dir, sc := &recordingDeployer{}, t.TempDir(), linkedScenario()
	run := openTestRun(t, dir)
	s := recordedSession(sc, dir, dep, run)
	stop := runSession(t, s)
	entered := make(chan struct{})
	dep.onPause = func(ctx context.Context, id string) error {
		if id == containerOf("plc1") {
			close(entered)
			<-ctx.Done()
			return context.Cause(ctx)
		}
		return nil
	}
	paused := make(chan struct{})
	go func() { defer close(paused); _ = s.Pause(context.Background()) }()
	<-entered
	dep.exit(containerOf("sim1"), 139)
	time.Sleep(100 * time.Millisecond)
	if err := stop(); err != nil {
		t.Fatalf("Run: %v", err)
	}
	<-paused
	info, err := observer.ReadRun(t.Context(), dir, run.ID)
	if err != nil || len(info.NodeExits) != 1 || info.NodeExits[0].Node != "sim1" || info.NodeExits[0].ExitCode != 139 {
		t.Fatalf("node exits = %+v, %v; want sim1's crash", info.NodeExits, err)
	}
}

// lateDeployer is a recordingDeployer whose Restart and Stop do their work after the
// client gave up waiting, when late is set.
type lateDeployer struct {
	*recordingDeployer
	late string
}

// Restart starts id, late or not.
func (d *lateDeployer) Restart(ctx context.Context, id string) error {
	err := d.recordingDeployer.Restart(ctx, id)
	if d.late == "restart" {
		return context.DeadlineExceeded
	}
	return err
}

// Stop stops id, late or not.
func (d *lateDeployer) Stop(ctx context.Context, id string) error {
	err := d.recordingDeployer.Stop(ctx, id)
	if d.late == "stop" {
		return context.DeadlineExceeded
	}
	return err
}

// TestAStartDockerFinishesLateIsStopped checks a container Docker starts after the
// client's time limit does not run without its isolation.
func TestAStartDockerFinishesLateIsStopped(t *testing.T) {
	dep := &lateDeployer{recordingDeployer: &recordingDeployer{}, late: "restart"}
	s, mgr := runningSession(t, linkedScenario(), dep, &recordingLinker{})
	if err := s.RestartNode(t.Context(), "sim1"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("RestartNode = %v, want the time limit", err)
	}
	if running, _ := mgr.RunningNamespaces(t.Context(), []string{"sim1"}); len(running) != 0 {
		t.Fatal("sim1 runs without its isolation")
	}
}

// TestAStopDockerFinishesLateIsAStop checks a container that is down although Docker's
// answer to its stop came too late counts as stopped: off its cable, and no exit of its
// own.
func TestAStopDockerFinishesLateIsAStop(t *testing.T) {
	dep, lnk := &lateDeployer{recordingDeployer: &recordingDeployer{}}, &recordingLinker{}
	s, mgr := runningSession(t, linkedScenario(), dep, lnk)
	s.watchCtx = t.Context()
	s.containersStarted(mgr)
	evs, _ := follow(t, s)
	dep.late = "stop"
	if err := s.StopNode(t.Context(), "sim1"); err != nil {
		t.Fatalf("StopNode = %v, want the node stopped", err)
	}
	noEvent(t, evs)
	if _, removed := lnk.snapshot(); len(removed) != 1 {
		t.Fatalf("cables removed = %d, want sim1's", len(removed))
	}
}

// TestPauseWithoutDockerStaysRunning checks a pause that froze nobody, not even
// undoable, leaves the scenario running.
func TestPauseWithoutDockerStaysRunning(t *testing.T) {
	t.Setenv("DOCKER_HOST", "unix://"+filepath.Join(t.TempDir(), "absent.sock"))
	client, err := docker.New(time.Second)
	if err != nil {
		t.Fatalf("docker.New: %v", err)
	}
	defer func() { _ = client.Close() }()
	_, _, down := client.ServerInfo(t.Context())
	refuse := func(context.Context, string) error { return down }
	dep := &recordingDeployer{onPause: refuse, onUnpause: refuse}
	s, _ := deployedSession(t, dep, &recordingLinker{})
	dep.inspectErr = down
	if err := s.Pause(t.Context()); !errors.Is(err, down) || s.Phase() != PhaseRunning {
		t.Fatalf("Pause = %v, phase %v; want the error and running", err, s.Phase())
	}
}

// TestAPauseDockerNeverAnsweredCanBeResumed checks a scenario whose nodes may be frozen,
// since Docker answered neither the pause nor what became of it, is paused, and that a
// resume brings it back.
func TestAPauseDockerNeverAnsweredCanBeResumed(t *testing.T) {
	dep := &recordingDeployer{}
	s, _ := deployedSession(t, dep, &recordingLinker{})
	late := func(context.Context, string) error { return context.DeadlineExceeded }
	dep.onPause = func(_ context.Context, id string) error {
		dep.mu.Lock()
		defer dep.mu.Unlock()
		if dep.frozen == nil {
			dep.frozen = map[string]bool{}
		}
		dep.frozen[id] = true
		return context.DeadlineExceeded
	}
	dep.onUnpause, dep.inspectErr = late, context.DeadlineExceeded
	if err := s.Pause(t.Context()); !errors.Is(err, context.DeadlineExceeded) || s.Phase() != PhasePaused {
		t.Fatalf("Pause = %v, phase %v; want the time limit and paused", err, s.Phase())
	}
	dep.onUnpause, dep.inspectErr = nil, nil
	if err := s.Resume(t.Context()); err != nil || s.Phase() != PhaseRunning || len(dep.frozenNodes()) != 0 {
		t.Fatalf("Resume = %v, phase %v, frozen %v; want running", err, s.Phase(), dep.frozenNodes())
	}
}

// TestAStartNeedsItsNeighbours checks a node cabled to one whose state cannot be read
// does not start as if it had its cable: the start fails, and works once Docker answers.
func TestAStartNeedsItsNeighbours(t *testing.T) {
	sc, dep, lnk := starScenario(), &blindDeployer{recordingDeployer: &recordingDeployer{}}, &recordingLinker{}
	s, mgr := runningSession(t, sc, dep, lnk)
	dep.blind = containerOf("hub")
	if err := s.RestartNode(t.Context(), "left"); err == nil || !strings.Contains(err.Error(), "inspect timed out") {
		t.Fatalf("RestartNode(left) = %v, want hub's fault", err)
	}
	if err := s.RestartNode(t.Context(), "alone"); err != nil {
		t.Fatalf("RestartNode(alone) = %v, want no fault of its own", err)
	}
	dep.blind = ""
	if err := s.RestartNode(t.Context(), "left"); err != nil {
		t.Fatalf("second RestartNode(left): %v", err)
	}
	if got := lnk.interfaces(t, mgr, sc.Nodes); !maps.Equal(got, starInterfaces()) {
		t.Fatalf("interfaces = %v, want every cable back", got)
	}
}

// TestACrashedNodeThatStaysOnAMediumIsNoted checks what the detach of a node that crashed
// could not do is a warning and a note of the run.
func TestACrashedNodeThatStaysOnAMediumIsNoted(t *testing.T) {
	s, info := observedSession(t, &recordingDeployer{})
	evs, _ := follow(t, s)
	s.media = []mediumEntry{{Name: "links", wirer: &fakeAttacher{detachErr: errors.New("cable stuck")}}}
	s.containerStopped(t.Context(), "sim1", s.exitGen["sim1"], 139, nil)
	waitEvent(t, evs, "cable stuck")
	if notes := info().Notes; len(notes) != 1 || !strings.Contains(notes[0], `node "sim1"`) || !strings.Contains(notes[0], "cable stuck") {
		t.Fatalf("notes = %q, want the detach that failed", notes)
	}
}

// loggingDeployer is a recordingDeployer that serves log as every container's log, and
// holds the stream open until release closes, when set.
type loggingDeployer struct {
	*recordingDeployer
	log     string
	release chan struct{}
}

// Logs returns log, its end held until release.
func (d *loggingDeployer) Logs(ctx context.Context, _ string, _ bool, _ int) (io.ReadCloser, error) {
	pr, pw := io.Pipe()
	log, release := d.log, d.release
	go func() {
		if release != nil {
			select {
			case <-release:
			case <-ctx.Done():
			}
		}
		_, _ = io.WriteString(pw, log)
		_ = pw.Close()
	}()
	return pr, nil
}

// loggedSession is an observedSession whose containers log through dep.
func loggedSession(t *testing.T, dep *loggingDeployer) (*Session, func() string) {
	t.Helper()
	dir := t.TempDir()
	sc := linkedScenario()
	run := openTestRun(t, dir)
	s, _ := runningWith(t, testSessionConfig(sc, dir, dep, &recordingLinker{}), Prepared{Scenario: sc, WifiMgr: noWifi(), HardwareMgr: noHardware(), Run: run})
	t.Cleanup(s.stopLogs)
	return s, func() string {
		var log strings.Builder
		files, _ := filepath.Glob(filepath.Join(run.Dir, "logs", "sim1", "*.log"))
		for _, f := range files {
			b, err := os.ReadFile(f) // #nosec G304 -- a file of the test's own run.
			if err != nil {
				t.Fatal(err)
			}
			log.Write(b)
		}
		return log.String()
	}
}

// TestARestartedNodeIsStillLogged checks what a node logs after a start is in the run,
// after what it had logged, once.
func TestARestartedNodeIsStillLogged(t *testing.T) {
	dep := &loggingDeployer{recordingDeployer: &recordingDeployer{}, log: "first\n"}
	s, log := loggedSession(t, dep)
	s.followLog("sim1", containerOf("sim1"))
	s.logs.Drain(t.Context(), "sim1")
	dep.log = "first\nsecond\n"
	if err := s.RestartNode(t.Context(), "sim1"); err != nil {
		t.Fatalf("RestartNode: %v", err)
	}
	s.logs.Drain(t.Context(), "sim1")
	if got := log(); got != "first\nsecond\n" {
		t.Fatalf("log = %q, want both lines once", got)
	}
}

// TestAResetWaitsForTheOldLog checks a reset lets the log of the container it stopped
// reach the run before removing it, and notes a log it could not wait for.
func TestAResetWaitsForTheOldLog(t *testing.T) {
	dep := &loggingDeployer{recordingDeployer: &recordingDeployer{}, log: "last words\n", release: make(chan struct{})}
	s, log := loggedSession(t, dep)
	s.followLog("sim1", containerOf("sim1"))
	time.AfterFunc(50*time.Millisecond, func() { close(dep.release) })
	if err := s.ResetNode(t.Context(), "sim1"); err != nil {
		t.Fatalf("ResetNode: %v", err)
	}
	if got := log(); !strings.HasPrefix(got, "last words\n") {
		t.Fatalf("log = %q, want the last words of the old container", got)
	}

	s.logs.Drain(t.Context(), "sim1")
	dep.release = make(chan struct{})
	s.followLog("sim1", "another")
	s.cfg.EvidenceTimeout = 10 * time.Millisecond
	if err := s.ResetNode(t.Context(), "sim1"); err != nil {
		t.Fatalf("second ResetNode: %v", err)
	}
	if notes := runNotes(t, s.cfg.Dir, s.run); len(notes) != 1 || !strings.Contains(notes[0], "log of sim1") {
		t.Fatalf("notes = %q, want the log that was cut", notes)
	}
}
