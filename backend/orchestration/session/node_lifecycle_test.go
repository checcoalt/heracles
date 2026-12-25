package session

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"heracles/backend/adapters/docker"
	"heracles/backend/domain/medium/canbus"
	"heracles/backend/orchestration/observer"
	"heracles/backend/schema"
)

// imageNode is an image node named name with the wired interfaces ifaces.
func imageNode(name string, ifaces ...schema.Interface) schema.Node {
	return schema.Node{Name: name, Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "img"}, Interfaces: ifaces}
}

// wiredLink joins two endpoints named "node:iface".
func wiredLink(a, b string) schema.Link {
	at := func(s string) schema.Endpoint {
		node, iface, _ := strings.Cut(s, ":")
		return schema.Endpoint{Node: node, Iface: iface}
	}
	return schema.Link{A: at(a), B: at(b)}
}

// starScenario is hub cabled to left and to right, with a spare interface no
// link plugs into, and alone, which has no link at all.
func starScenario() *schema.Scenario {
	return &schema.Scenario{
		ID: "demo",
		Topology: schema.Topology{
			Nodes: []schema.Node{
				imageNode("hub", schema.Interface{Name: "eth1", Address: "10.0.1.1/24"}, schema.Interface{Name: "eth2", Address: "10.0.2.1/24"}, schema.Interface{Name: "eth3", Address: "10.0.3.1/24"}),
				imageNode("left", schema.Interface{Name: "eth1", Address: "10.0.1.2/24"}),
				imageNode("right", schema.Interface{Name: "eth1", Address: "10.0.2.2/24"}),
				imageNode("alone", schema.Interface{Name: "eth1", Address: "10.0.4.1/24"}),
			},
			Links: []schema.Link{wiredLink("hub:eth1", "left:eth1"), wiredLink("hub:eth2", "right:eth1")},
		},
	}
}

// starInterfaces is what stands at starScenario's interfaces with every node
// running, changed by the "node:iface", state pairs of changes; the state ""
// removes one.
func starInterfaces(changes ...string) map[string]string {
	want := map[string]string{
		"hub:eth1": "cable", "hub:eth2": "cable", "hub:eth3": "no cable",
		"left:eth1": "cable", "right:eth1": "cable", "alone:eth1": "no cable",
	}
	for i := 0; i < len(changes); i += 2 {
		if changes[i+1] == "" {
			delete(want, changes[i])
			continue
		}
		want[changes[i]] = changes[i+1]
	}
	return want
}

// containerOf is the container id the fake gives node.
func containerOf(node string) string { return "id-heracles-testhome-demo-" + node }

// TestInterfacesFollowTheNodeNotTheCable takes a scenario through stops,
// exits, restarts and rebuilds: every running node keeps all its interfaces,
// a cable stands only between two running nodes, and it comes back with the
// node that took it away.
func TestInterfacesFollowTheNodeNotTheCable(t *testing.T) {
	sc := starScenario()
	lnk, dep := &recordingLinker{}, &recordingDeployer{}
	s, mgr := runningSession(t, sc, dep, lnk)
	ctx := context.Background()
	check := func(step string, err error, want map[string]string) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", step, err)
		}
		if got := lnk.interfaces(t, mgr, sc.Nodes); !maps.Equal(got, want) {
			t.Fatalf("%s: interfaces = %v, want %v", step, got, want)
		}
	}
	leftDown := starInterfaces("left:eth1", "", "hub:eth1", "no cable")

	check("deploy", nil, starInterfaces())
	check("stop left", s.StopNode(ctx, "left"), leftDown)
	for _, op := range rebuildOps {
		// The neighbour left is still down: right's cable comes back alone
		check(op.name+" hub", op.call(s, "hub"), leftDown)
		check(op.name+" right", op.call(s, "right"), leftDown)
		check(op.name+" alone", op.call(s, "alone"), leftDown)
	}
	check("restart left", s.RestartNode(ctx, "left"), starInterfaces())

	// An exit on its own does the same as a stop
	dep.exit(containerOf("right"), 1)
	s.containerStopped(ctx, "right", s.exitGen["right"], 1, nil)
	rightDown := starInterfaces("right:eth1", "", "hub:eth2", "no cable")
	check("right exits", nil, rightDown)
	check("rebuild right", s.RemoveNode(ctx, "right"), starInterfaces())
}

// TestStopFailureKeepsTheSpareInterface checks a node that could not be
// stopped gets back every interface, the uncabled ones included.
func TestStopFailureKeepsTheSpareInterface(t *testing.T) {
	sc := starScenario()
	lnk := &recordingLinker{}
	s, mgr := runningSession(t, sc, &recordingDeployer{stopErr: errors.New("daemon busy")}, lnk)
	for _, node := range []string{"hub", "alone"} {
		if err := s.StopNode(t.Context(), node); err == nil {
			t.Fatalf("StopNode(%s) = nil, want the stop error", node)
		}
		if got := lnk.interfaces(t, mgr, sc.Nodes); !maps.Equal(got, starInterfaces()) {
			t.Fatalf("interfaces after a failed stop of %s = %v", node, got)
		}
	}
}

// TestFailedRebuildLeavesNeighboursTheirInterfaces checks a rebuild that
// removed the container and started none pulls its cables out of the
// neighbours, which keep their interfaces, and a later rebuild plugs them in.
func TestFailedRebuildLeavesNeighboursTheirInterfaces(t *testing.T) {
	sc := starScenario()
	lnk, dep := &recordingLinker{}, &recordingDeployer{}
	s, mgr := runningSession(t, sc, dep, lnk)
	dep.mu.Lock()
	dep.deployErr = errors.New("no space left")
	dep.mu.Unlock()
	if err := s.RemoveNode(t.Context(), "left"); err == nil {
		t.Fatal("RemoveNode = nil, want the deploy error")
	}
	if got, want := lnk.interfaces(t, mgr, sc.Nodes), starInterfaces("left:eth1", "", "hub:eth1", "no cable"); !maps.Equal(got, want) {
		t.Fatalf("interfaces = %v, want %v", got, want)
	}
	dep.mu.Lock()
	dep.deployErr = nil
	dep.mu.Unlock()
	if err := s.RemoveNode(t.Context(), "left"); err != nil {
		t.Fatalf("RemoveNode: %v", err)
	}
	if got := lnk.interfaces(t, mgr, sc.Nodes); !maps.Equal(got, starInterfaces()) {
		t.Fatalf("interfaces after the second rebuild = %v", got)
	}
}

// TestFailedNodeOperationKeepsWatching checks a restart or a rebuild that
// touched nothing leaves the node's container watched: its exit is reported.
func TestFailedNodeOperationKeepsWatching(t *testing.T) {
	for _, op := range rebuildOps {
		t.Run(op.name, func(t *testing.T) {
			dep := &recordingDeployer{restartErr: errors.New("daemon busy"), removeErr: errors.New("daemon busy")}
			s, mgr := deployedSession(t, dep, &recordingLinker{})
			s.watchCtx = t.Context()
			s.containersStarted(mgr)
			evs, _ := s.Events()
			if err := op.call(s, "sim1"); err == nil {
				t.Fatalf("%s = nil, want the daemon's error", op.name)
			}
			dep.exit(containerOf("sim1"), 7)
			waitEvent(t, evs, `node "sim1" exited with code 7`)
		})
	}
}

// TestConditionLinkWithoutItsCable checks a link whose far node is stopped
// refuses new conditioning with its sentinel, from either end.
func TestConditionLinkWithoutItsCable(t *testing.T) {
	s, _ := runningSession(t, starScenario(), &recordingDeployer{}, &recordingLinker{})
	if err := s.StopNode(t.Context(), "left"); err != nil {
		t.Fatalf("StopNode: %v", err)
	}
	loss := schema.Conditioning{LossPercent: 5}
	for _, node := range []string{"hub", "left"} {
		if err := s.ConditionLink(t.Context(), node, "eth1", loss, schema.Conditioning{}); !errors.Is(err, ErrLinkNotWired) {
			t.Errorf("ConditionLink(%s) = %v, want ErrLinkNotWired", node, err)
		}
	}
	if err := s.ConditionLink(t.Context(), "hub", "eth2", loss, schema.Conditioning{}); err != nil {
		t.Errorf("ConditionLink on the cabled link = %v", err)
	}
}

// TestRestartCapturesOnlyCabledLinks checks a restart opens the captures of
// the links it wired and none on an interface left without a cable.
func TestRestartCapturesOnlyCabledLinks(t *testing.T) {
	s, _ := runningSession(t, starScenario(), &recordingDeployer{}, &recordingLinker{})
	run := openTestRun(t, t.TempDir())
	opener := &openerLog{}
	s.captures = observer.NewCaptures(run, opener, s.observerWarning)
	t.Cleanup(s.captures.Stop)
	if err := s.StopNode(t.Context(), "left"); err != nil {
		t.Fatalf("StopNode: %v", err)
	}
	if err := s.RestartNode(t.Context(), "hub"); err != nil {
		t.Fatalf("RestartNode: %v", err)
	}
	got := opener.snapshot()
	slices.Sort(got)
	if !slices.Equal(got, []string{"eth1", "eth2"}) {
		t.Fatalf("captures opened = %v, want hub's eth2 and right's eth1", got)
	}
}

// TestCANBusRunsWithoutAStoppedMember checks restarting or rebuilding a bus
// member while another is stopped brings the bus up between the running ones,
// and the stopped one joins again when it is restarted.
func TestCANBusRunsWithoutAStoppedMember(t *testing.T) {
	buses := []schema.Bus{{Kind: schema.BusKindCAN, Members: []string{"ecu1", "ecu2", "ecu3"}}}
	for _, op := range rebuildOps {
		t.Run(op.name, func(t *testing.T) {
			sc := &schema.Scenario{ID: "demo", Topology: schema.Topology{Nodes: []schema.Node{imageNode("ecu1"), imageNode("ecu2"), imageNode("ecu3")}, Buses: buses}}
			medium := &recordingCanMedium{}
			s, mgr := runningSession(t, sc, &recordingDeployer{}, &recordingLinker{})
			s.canMgr = canbus.NewManager(medium, buses, 500_000, 16, 100*time.Millisecond, nil)
			netnsByNode, err := mgr.Namespaces(t.Context(), buses[0].Members)
			if err != nil {
				t.Fatalf("Namespaces: %v", err)
			}
			if err := s.canMgr.Attach(t.Context(), netnsByNode, nil); err != nil {
				t.Fatalf("Attach: %v", err)
			}
			if err := s.StopNode(t.Context(), "ecu1"); err != nil {
				t.Fatalf("StopNode: %v", err)
			}

			if err := op.call(s, "ecu2"); err != nil {
				t.Fatalf("%s: %v", op.name, err)
			}
			if created, _ := medium.snapshot(); len(created) != 3+2 {
				t.Fatalf("vcan interfaces created = %v, want the bus rebuilt between ecu2 and ecu3", created[3:])
			}
			if err := s.RestartNode(t.Context(), "ecu1"); err != nil {
				t.Fatalf("RestartNode(ecu1): %v", err)
			}
			if created, _ := medium.snapshot(); len(created) != 3+2+3 {
				t.Fatalf("vcan interfaces created = %v, want the whole bus again", created[5:])
			}
		})
	}
}

// departingDeployer is a recordingDeployer whose client leaves as soon as a
// container operation begins, and which, as the Docker client does, fails
// every call made with a cancelled context.
type departingDeployer struct {
	*recordingDeployer
	leave context.CancelFunc
}

// after runs the client's departure, then reports ctx's own error over err.
func (d departingDeployer) after(ctx context.Context, err error) error {
	if d.leave != nil {
		d.leave()
	}
	return errors.Join(ctx.Err(), err)
}

// Restart restarts id while the client leaves.
func (d departingDeployer) Restart(ctx context.Context, id string) error {
	return d.after(ctx, d.recordingDeployer.Restart(ctx, id))
}

// Remove removes id while the client leaves.
func (d departingDeployer) Remove(ctx context.Context, id string) error {
	return d.after(ctx, d.recordingDeployer.Remove(ctx, id))
}

// Stop stops id while the client leaves.
func (d departingDeployer) Stop(ctx context.Context, id string) error {
	return d.after(ctx, d.recordingDeployer.Stop(ctx, id))
}

// Pause pauses id while the client leaves.
func (d departingDeployer) Pause(ctx context.Context, id string) error {
	return d.after(ctx, d.recordingDeployer.Pause(ctx, id))
}

// Unpause thaws id while the client leaves.
func (d departingDeployer) Unpause(ctx context.Context, id string) error {
	return d.after(ctx, d.recordingDeployer.Unpause(ctx, id))
}

// Deploy fails for a client that left.
func (d departingDeployer) Deploy(ctx context.Context, spec docker.ContainerSpec) (string, error) {
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	return d.recordingDeployer.Deploy(ctx, spec)
}

// Netns fails for a client that left.
func (d departingDeployer) Netns(ctx context.Context, id string) (string, error) {
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	return d.recordingDeployer.Netns(ctx, id)
}

// Inspect fails for a client that left.
func (d departingDeployer) Inspect(ctx context.Context, id string) (docker.ContainerState, error) {
	if ctx.Err() != nil {
		return docker.ContainerState{}, ctx.Err()
	}
	return d.recordingDeployer.Inspect(ctx, id)
}

// TestOperationOutlivesItsClient checks an operation whose client disconnects
// halfway still ends whole: the node wired, the scenario in its phase. One
// whose client left before it began is refused and touches nothing.
func TestOperationOutlivesItsClient(t *testing.T) {
	leftDown := starInterfaces("left:eth1", "", "hub:eth1", "no cable")
	cases := []struct {
		name  string
		phase Phase
		call  func(*Session, context.Context) error
		want  map[string]string
		after Phase
	}{
		{"restart", PhaseRunning, func(s *Session, ctx context.Context) error { return s.RestartNode(ctx, "left") }, starInterfaces(), PhaseRunning},
		{"rebuild", PhaseRunning, func(s *Session, ctx context.Context) error { return s.RemoveNode(ctx, "left") }, starInterfaces(), PhaseRunning},
		{"stop", PhaseRunning, func(s *Session, ctx context.Context) error { return s.StopNode(ctx, "left") }, leftDown, PhaseRunning},
		{"pause", PhaseRunning, func(s *Session, ctx context.Context) error { return s.Pause(ctx) }, starInterfaces(), PhasePaused},
		{"resume", PhasePaused, func(s *Session, ctx context.Context) error { return s.Resume(ctx) }, starInterfaces(), PhaseRunning},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sc := starScenario()
			lnk := &recordingLinker{}
			ctx, leave := context.WithCancel(t.Context())
			defer leave()
			armed := false
			dep := departingDeployer{&recordingDeployer{}, func() {
				if armed {
					leave()
				}
			}}
			s, mgr := runningSession(t, sc, dep, lnk)
			s.watchCtx = t.Context()
			if tc.phase == PhasePaused {
				if err := s.Pause(t.Context()); err != nil {
					t.Fatalf("Pause: %v", err)
				}
			}
			armed = true
			if err := tc.call(s, ctx); err != nil {
				t.Fatalf("%s: %v", tc.name, err)
			}
			if got := lnk.interfaces(t, mgr, sc.Nodes); !maps.Equal(got, tc.want) || s.Phase() != tc.after {
				t.Fatalf("interfaces = %v, phase %v; want %v, %v", got, s.Phase(), tc.want, tc.after)
			}

			// The same client, gone by now, starts nothing more
			s.ph = tc.phase
			if err := tc.call(s, ctx); !errors.Is(err, context.Canceled) {
				t.Fatalf("%s for a client that left = %v, want it refused", tc.name, err)
			}
			if got := lnk.interfaces(t, mgr, sc.Nodes); !maps.Equal(got, tc.want) || s.Phase() != tc.phase {
				t.Fatalf("a refused %s changed interfaces to %v, phase to %v", tc.name, got, s.Phase())
			}
		})
	}
}

// openPLCDeployer is a recordingDeployer whose containers all answer at ip.
type openPLCDeployer struct {
	*recordingDeployer
	ip string
}

// Inspect reports a running container at ip.
func (d openPLCDeployer) Inspect(context.Context, string) (docker.ContainerState, error) {
	return docker.ContainerState{State: docker.StatusRunning, IP: d.ip}, nil
}

// openPLCRuntime serves the runtime's REST API on ip and returns the calls it
// took so far.
func openPLCRuntime(t *testing.T, ip string) func() []string {
	t.Helper()
	answers := map[string]string{
		"/api/create-user": `{"id":1}`, "/api/login": `{"access_token":"jwt"}`,
		"/api/upload-file":        `{"UploadFileFail":"","CompilationStatus":"COMPILING"}`,
		"/api/compilation-status": `{"status":"SUCCESS","logs":[]}`,
		"/api/start-plc":          `{"status":"START:OK"}`,
	}
	var mu sync.Mutex
	var calls []string
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls = append(calls, strings.TrimPrefix(r.URL.Path, "/api/"))
		mu.Unlock()
		body, ok := answers[r.URL.Path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = io.WriteString(w, body)
	}))
	// The port is the runtime's own, on a loopback address of this test alone
	l, err := new(net.ListenConfig).Listen(t.Context(), "tcp", net.JoinHostPort(ip, "8443"))
	if err != nil {
		t.Skipf("cannot listen as an OpenPLC runtime: %v", err)
	}
	_ = srv.Listener.Close()
	srv.Listener = l
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(calls)
	}
}

// TestRebuiltOpenPLCNodeRunsItsProgram checks rebuilding an OpenPLC node
// uploads its program to the new container and starts it, and a program that
// cannot be read fails the rebuild.
func TestRebuiltOpenPLCNodeRunsItsProgram(t *testing.T) {
	const ip = "127.83.7.1"
	calls := openPLCRuntime(t, ip)
	src := t.TempDir()
	writeCompiledProgram(t, src, "files/program.zip")
	node := schema.Node{Name: "plc", Runtime: schema.RuntimeOpenPLC, OpenPLC: &schema.OpenPLCSource{Program: "files/program.zip"}}
	s, _ := runningSession(t, &schema.Scenario{ID: "demo", Topology: schema.Topology{Nodes: []schema.Node{node}}}, openPLCDeployer{&recordingDeployer{}, ip}, &recordingLinker{})
	s.srcDir = src

	if err := s.RemoveNode(t.Context(), "plc"); err != nil {
		t.Fatalf("RemoveNode: %v", err)
	}
	if got := calls(); !slices.Contains(got, "upload-file") || len(got) == 0 || got[len(got)-1] != "start-plc" {
		t.Fatalf("runtime calls = %v, want the program uploaded, then started", got)
	}
	if err := os.Remove(filepath.Join(src, "files", "program.zip")); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveNode(t.Context(), "plc"); err == nil {
		t.Fatal("RemoveNode = nil with its program missing, want an error")
	}
}

// writeCompiledProgram writes, under src, a program archive as the OpenPLC
// Editor compiles it.
func writeCompiledProgram(t *testing.T, src, name string) {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	if _, err := w.Create("configuration.cpp"); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(src, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}
