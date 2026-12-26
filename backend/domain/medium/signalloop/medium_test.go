package signalloop

import (
	"context"
	"errors"
	"maps"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"heracles/backend/schema"
)

// testManager builds a medium over the signals sc's nodes write on a temporary socket.
func testManager(t *testing.T, sc *schema.Scenario) *Manager {
	t.Helper()
	return Build(sc, filepath.Join(t.TempDir(), "m.sock"), testMaxConns)
}

// TestManagerRead checks Read returns every signal a node reads or writes with its value, how
// many times it was written and the node that writes it, zero before the first write, for ever
// and with no writer for one that nodes only read.
func TestManagerRead(t *testing.T) {
	m := testManager(t, &schema.Scenario{Topology: schema.Topology{
		Nodes: []schema.Node{
			{Name: "tank", Plant: &schema.Plant{Sensors: []string{"level", "spare"}, Actuators: []string{"valve", "unwritten"}}},
			{Name: "ctl", Controller: &schema.Controller{Inputs: []string{"level"}, Outputs: []string{"valve"}}},
			{Name: "plc", OpenPLC: &schema.OpenPLCSource{Inputs: []string{"unwritten", "level"}, Outputs: []string{"alarm"}}},
			{Name: "sw"},
		},
	}})
	m.front.setAll("level=4")
	m.front.setAll("level=4.5")
	want := map[string]Signal{
		"level":     {Value: 4.5, Seq: 2, Writer: "tank"},
		"valve":     {Writer: "ctl"},
		"alarm":     {Writer: "plc"},
		"spare":     {Writer: "tank"},
		"unwritten": {},
	}
	if got := m.Read(); !maps.Equal(got, want) {
		t.Fatalf("Read() = %+v, want %+v", got, want)
	}
}

// TestManagerRunServesTheSignals checks a value written through the running
// front is what Read returns, and Run returns nil once its context ends.
func TestManagerRunServesTheSignals(t *testing.T) {
	m := testManager(t, &schema.Scenario{Topology: schema.Topology{Nodes: []schema.Node{{Name: "tank", Plant: &schema.Plant{Sensors: []string{"s"}}}}}})
	ctx, cancel := context.WithCancel(context.Background())
	runDone := make(chan error, 1)
	go func() { runDone <- m.Run(ctx) }()

	client := dialFront(t, m.front.path)
	if got := client.do(t, "SET_ALL s=10"); got != "OK" {
		t.Fatalf("SET_ALL = %q, want OK", got)
	}
	if got := m.Read()["s"]; got.Value != 10 || got.Seq != 1 {
		t.Fatalf("Read()[s] = %+v, want 10 written once", got)
	}

	cancel()
	select {
	case err := <-runDone:
		if err != nil {
			t.Fatalf("Run = %v, want nil after cancel", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return after cancel")
	}
}

// TestGuestMounts checks the socket directory is mounted at /bus only into a node
// that runs the node-runner, never into one that could read the process ground
// truth around the network, an openplc node with no io map included.
func TestGuestMounts(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "var", "bus", "m.sock")
	m := Build(&schema.Scenario{}, sock, testMaxConns)

	tests := map[string]struct {
		node      schema.Node
		wantMount bool
	}{
		"plant":              {schema.Node{Runtime: schema.RuntimePlant}, true},
		"openplc":            {schema.Node{Runtime: schema.RuntimeOpenPLC, OpenPLC: &schema.OpenPLCSource{IO: map[string]string{"level": "%ID0"}}}, true},
		"openplc without io": {schema.Node{Runtime: schema.RuntimeOpenPLC, OpenPLC: &schema.OpenPLCSource{Program: "files/p.zip"}}, false},
		"image":              {schema.Node{Runtime: schema.RuntimeImage}, false},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			mounts := m.GuestMounts(tt.node)
			if !tt.wantMount {
				if mounts != nil {
					t.Fatalf("GuestMounts = %+v, want none", mounts)
				}
				return
			}
			if len(mounts) != 1 || mounts[0].ContainerPath != "/bus" || mounts[0].HostPath != filepath.Dir(sock) {
				t.Fatalf("GuestMounts = %+v, want one mount at /bus from %q", mounts, filepath.Dir(sock))
			}
		})
	}
}

// TestStartNodesWithNoNodeIsMarginFromNow checks, with no node to wait for,
// the start falls margin after the call on both clocks, and a later call
// keeps it.
func TestStartNodesWithNoNodeIsMarginFromNow(t *testing.T) {
	m := testManager(t, &schema.Scenario{})
	const margin = 3 * time.Second
	monoBefore, err := MonotonicNow()
	if err != nil {
		t.Fatalf("MonotonicNow: %v", err)
	}
	wallBefore := time.Now()
	start, missing, err := m.StartNodes(t.Context(), nil, margin, time.Hour)
	if err != nil || missing != nil {
		t.Fatalf("StartNodes = %v, %v; want no missing node", missing, err)
	}
	monoAfter, _ := MonotonicNow()
	wallAfter := time.Now()
	if start.Monotonic < monoBefore+margin || start.Monotonic > monoAfter+margin {
		t.Errorf("Monotonic = %v, want within [%v, %v]", start.Monotonic, monoBefore+margin, monoAfter+margin)
	}
	if start.Wall.Before(wallBefore.Add(margin)) || start.Wall.After(wallAfter.Add(margin)) {
		t.Errorf("Wall = %v, want within [%v, %v]", start.Wall, wallBefore.Add(margin), wallAfter.Add(margin))
	}

	again, _, err := m.StartNodes(t.Context(), nil, time.Hour, time.Hour)
	if err != nil || again != start {
		t.Errorf("second StartNodes = %+v, %v; want the first %+v", again, err, start)
	}
}

// startResult is what one StartNodes call returned.
type startResult struct {
	start   Start
	missing []string
	err     error
}

// serveManager runs m until the test ends and returns a function that sends
// WAIT_START for node on a connection of its own and yields the answer.
func serveManager(t *testing.T, m *Manager) func(node string) <-chan string {
	t.Helper()
	serveFront(t, m.front, nil)
	return func(node string) <-chan string {
		client := dialFront(t, m.front.path)
		answer := make(chan string, 1)
		go func() {
			if _, err := client.conn.Write([]byte("WAIT_START " + node + "\n")); err != nil {
				return
			}
			if line, err := client.r.ReadString('\n'); err == nil {
				answer <- strings.TrimSpace(line)
			}
		}()
		return answer
	}
}

// startNodes runs StartNodes over nodes in the background and yields its result.
func startNodes(m *Manager, nodes []string, timeout time.Duration) <-chan startResult {
	out := make(chan startResult, 1)
	go func() {
		start, missing, err := m.StartNodes(context.Background(), nodes, time.Millisecond, timeout)
		out <- startResult{start, missing, err}
	}()
	return out
}

// TestStartNodesDoesNotWaitForAnExitedNode checks a node that exited holds the
// start no longer and is not missing, and that it gets the same instant when it
// asks after being started again.
func TestStartNodesDoesNotWaitForAnExitedNode(t *testing.T) {
	m := testManager(t, &schema.Scenario{})
	waitStart := serveManager(t, m)
	result := startNodes(m, []string{"tank"}, time.Minute)
	m.NodeExited("tank")
	r := <-result
	if r.err != nil || r.missing != nil {
		t.Fatalf("StartNodes = %+v, want no node missing", r)
	}
	if got, want := <-waitStart("tank"), "START "+strconv.FormatInt(int64(r.start.Monotonic), 10); got != want {
		t.Errorf("answer after the restart = %q, want %q", got, want)
	}
}

// TestStartNodesWaitsForEveryNode checks the start is set only once every
// expected node has asked, that each gets it, and that a restarted node
// asking again gets the same instant.
func TestStartNodesWaitsForEveryNode(t *testing.T) {
	m := testManager(t, &schema.Scenario{})
	waitStart := serveManager(t, m)
	result := startNodes(m, []string{"tank", "plc"}, time.Minute)

	tank := waitStart("tank")
	select {
	case r := <-result:
		t.Fatalf("start set with plc still missing: %+v", r)
	case <-time.After(100 * time.Millisecond):
	}
	plc := waitStart("plc")
	r := <-result
	if r.err != nil || r.missing != nil {
		t.Fatalf("StartNodes = %+v, want every node in", r)
	}
	want := "START " + strconv.FormatInt(int64(r.start.Monotonic), 10)
	for name, answer := range map[string]<-chan string{"tank": tank, "plc": plc, "restarted tank": waitStart("tank")} {
		if got := <-answer; got != want {
			t.Errorf("%s answer = %q, want %q", name, got, want)
		}
	}
}

// TestStartNodesTimesOutNamingTheMissing checks a node that never asks does
// not hold the start past the timeout: the start is set, the node is named,
// and it gets the same instant when it asks later.
func TestStartNodesTimesOutNamingTheMissing(t *testing.T) {
	m := testManager(t, &schema.Scenario{})
	waitStart := serveManager(t, m)
	tank := waitStart("tank")
	r := <-startNodes(m, []string{"tank", "plc"}, 100*time.Millisecond)
	if r.err != nil || len(r.missing) != 1 || r.missing[0] != "plc" {
		t.Fatalf("StartNodes = %+v, want plc missing", r)
	}
	want := "START " + strconv.FormatInt(int64(r.start.Monotonic), 10)
	if got := <-tank; got != want {
		t.Errorf("tank answer = %q, want %q", got, want)
	}
	if got := <-waitStart("plc"); got != want {
		t.Errorf("late plc answer = %q, want %q", got, want)
	}
}

// TestStartNodesEndsWithItsContext checks a cancelled wait returns the
// context's error and sets no start.
func TestStartNodesEndsWithItsContext(t *testing.T) {
	m := testManager(t, &schema.Scenario{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := m.StartNodes(ctx, []string{"tank"}, time.Millisecond, time.Minute); !errors.Is(err, context.Canceled) {
		t.Fatalf("StartNodes = %v, want context.Canceled", err)
	}
	select {
	case <-m.front.started:
		t.Fatal("a cancelled StartNodes set the start")
	default:
	}
}

// TestMonotonicNowAdvances checks the clock reads a positive instant that
// advances at least as much as a sleep.
func TestMonotonicNowAdvances(t *testing.T) {
	first, err := MonotonicNow()
	if err != nil || first <= 0 {
		t.Fatalf("MonotonicNow = %v, %v; want a positive instant", first, err)
	}
	time.Sleep(time.Millisecond)
	second, _ := MonotonicNow()
	if second < first+time.Millisecond {
		t.Errorf("MonotonicNow advanced %v over a 1ms sleep", second-first)
	}
}
