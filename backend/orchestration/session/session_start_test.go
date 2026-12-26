package session

import (
	"bufio"
	"context"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"heracles/backend/domain/medium/signalloop"
	"heracles/backend/orchestration/observer"
	"heracles/backend/schema"
)

// waitStart registers node on the session's signal front the way a node
// does and returns the CLOCK_MONOTONIC nanoseconds it is answered with.
func waitStart(t *testing.T, s *Session, node string) int64 {
	t.Helper()
	return parseStart(t, <-askStart(t, s, node))
}

// askStart sends WAIT_START for node on a connection of its own and returns
// where its answer line arrives; the connection lives until the test ends.
func askStart(t *testing.T, s *Session, node string) <-chan string {
	t.Helper()
	var d net.Dialer
	conn, err := d.DialContext(t.Context(), "unix", s.socketPath)
	if err != nil {
		t.Fatalf("dial the signal front: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := conn.Write([]byte("WAIT_START " + node + "\n")); err != nil {
		t.Fatalf("write WAIT_START: %v", err)
	}
	answer := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(conn).ReadString('\n')
		answer <- line
	}()
	return answer
}

// parseStart reads the instant out of a START answer line.
func parseStart(t *testing.T, line string) int64 {
	t.Helper()
	ns, err := strconv.ParseInt(strings.TrimPrefix(strings.TrimSpace(line), "START "), 10, 64)
	if err != nil {
		t.Fatalf("WAIT_START answer = %q, want START <ns>", line)
	}
	return ns
}

// simulatedScenario is a scenario with one image node and one controller,
// the node the start waits for, its script written under dir/src.
func simulatedScenario(t *testing.T, dir string) *schema.Scenario {
	t.Helper()
	files := filepath.Join(dir, "src", "files")
	if err := os.MkdirAll(files, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(files, "plc.py"), []byte("def scan(io, dt):\n    pass\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sc := exitScenario()
	sc.Nodes = append(sc.Nodes, schema.Node{Name: "plc", Runtime: schema.RuntimeController, Controller: &schema.Controller{Script: "files/plc.py", Step: 100 * time.Millisecond}})
	return sc
}

// monotonicNanos reads CLOCK_MONOTONIC, the clock the start instant is on.
func monotonicNanos(t *testing.T) int64 {
	t.Helper()
	now, err := signalloop.MonotonicNow()
	if err != nil {
		t.Fatal(err)
	}
	return now.Nanoseconds()
}

// TestSessionStartsOnceEveryNodeIsReady checks the session stays starting
// until its controller asks the front for the start, then sets the instant
// startMargin later, records it in the run on both clocks, reports running,
// and keeps the instant for the node restarted later.
func TestSessionStartsOnceEveryNodeIsReady(t *testing.T) {
	dir := t.TempDir()
	run, err := observer.Open(t.Context(), dir, "demo", nil, time.Now(), 1<<20)
	if err != nil {
		t.Fatalf("observer.Open: %v", err)
	}
	s := recordedSession(simulatedScenario(t, dir), dir, &recordingDeployer{}, run)
	s.cfg.SignalStartMargin = 2 * time.Second
	s.cfg.SignalStartTimeout = time.Minute
	evs, _ := follow(t, s)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- runToEnd(ctx, s) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Run: %v", err)
		}
	}()

	waitEvent(t, evs, "waiting for 1 simulated nodes to be ready")
	time.Sleep(100 * time.Millisecond)
	if s.Phase() != PhaseStarting {
		t.Fatalf("phase = %v before the controller is ready, want starting", s.Phase())
	}
	before, wallBefore := monotonicNanos(t), time.Now()
	answer := askStart(t, s, "plc")
	waitPhase(t, s)
	after, wallAfter := monotonicNanos(t), time.Now()

	start := parseStart(t, <-answer)
	margin := s.cfg.SignalStartMargin.Nanoseconds()
	if start < before+margin || start > after+margin {
		t.Fatalf("start = %d, want within [%d, %d]", start, before+margin, after+margin)
	}
	info, err := observer.ReadRun(t.Context(), dir, run.ID)
	if err != nil {
		t.Fatalf("ReadRun: %v", err)
	}
	if info.Start == nil || info.Start.Monotonic.Nanoseconds() != start ||
		info.Start.At.Before(wallBefore.Add(s.cfg.SignalStartMargin)) || info.Start.At.After(wallAfter.Add(s.cfg.SignalStartMargin)) {
		t.Fatalf("recorded start = %+v, want %d on the monotonic clock and its wall-clock time", info.Start, start)
	}

	if err := s.RestartNode(context.Background(), "plc"); err != nil {
		t.Fatalf("RestartNode: %v", err)
	}
	if again := waitStart(t, s, "plc"); again != start {
		t.Fatalf("start after a restart = %d, want the same %d", again, start)
	}
}

// TestSessionDoesNotWaitForANodeThatExited checks a simulated node that ends
// before it is ready holds the start no longer than its exit.
func TestSessionDoesNotWaitForANodeThatExited(t *testing.T) {
	dir := t.TempDir()
	dep := &recordingDeployer{}
	s := newTestSession(simulatedScenario(t, dir), dir, dep, &recordingLinker{})
	s.cfg.SignalStartMargin = time.Millisecond
	s.cfg.SignalStartTimeout = time.Minute
	evs, _ := follow(t, s)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- runToEnd(ctx, s) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Run: %v", err)
		}
	}()

	waitEvent(t, evs, "waiting for 1 simulated nodes to be ready")
	dep.exit(containerOf("plc"), 1)
	waitPhase(t, s)
	waitEvent(t, evs, "simulated nodes start at")
}

// TestSessionStartsWithoutANodeNotReadyInTime checks a node that never asks
// for the start does not hold the scenario: past startTimeout the start is
// set, a warning names the node, and it gets the same instant when it asks.
func TestSessionStartsWithoutANodeNotReadyInTime(t *testing.T) {
	dir := t.TempDir()
	s := newTestSession(simulatedScenario(t, dir), dir, &recordingDeployer{}, &recordingLinker{})
	s.cfg.SignalStartMargin = time.Millisecond
	s.cfg.SignalStartTimeout = 50 * time.Millisecond
	evs, _ := follow(t, s)
	stop := runSession(t, s)

	e := waitEvent(t, evs, "simulated nodes not ready within 50ms: plc")
	if e.Level != slog.LevelWarn {
		t.Fatalf("event kind = %v, want a warning", e.Level)
	}
	start := waitStart(t, s, "plc")
	if again := waitStart(t, s, "plc"); again != start {
		t.Fatalf("second answer = %d, want the same %d", again, start)
	}
	if err := stop(); err != nil {
		t.Fatalf("Run: %v", err)
	}
}

// TestDeployStreamCarriesPerNodeProgress checks the session's event stream
// carries the deploy's per-step progress, in order: the network, each image,
// the started nodes, then each wired link, before the scenario runs.
func TestDeployStreamCarriesPerNodeProgress(t *testing.T) {
	sc := &schema.Scenario{
		Topology: schema.Topology{
			Nodes: []schema.Node{
				{Name: "a", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "img"}, Interfaces: []schema.Interface{{Name: "eth1"}}},
				{Name: "b", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "img"}, Interfaces: []schema.Interface{{Name: "eth1"}}},
			},
			Links: []schema.Link{{A: schema.Endpoint{Node: "a", Iface: "eth1"}, B: schema.Endpoint{Node: "b", Iface: "eth1"}}},
		},
	}
	s := newTestSession(sc, t.TempDir(), &recordingDeployer{}, &recordingLinker{})
	evs, _ := follow(t, s)
	stop := runSession(t, s)
	defer func() { _ = stop() }()

	for _, w := range []string{"deploying nodes", "network heracles-testhome-demo-net ready", "pulling img"} {
		waitEvent(t, evs, w)
	}
	// The nodes start in any order
	started := []string{waitEvent(t, evs, " started").Message, waitEvent(t, evs, " started").Message}
	slices.Sort(started)
	if want := []string{"node a started", "node b started"}; !slices.Equal(started, want) {
		t.Fatalf("started = %q, want %q", started, want)
	}
	for _, w := range []string{"wiring links", "link a:eth1 - b:eth1 created", "running"} {
		waitEvent(t, evs, w)
	}
}
