package session

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"heracles/backend/domain/deployment"
	"heracles/backend/domain/medium/canbus"
	"heracles/backend/domain/medium/ethernet"
	"heracles/backend/domain/medium/signalloop"
	"heracles/backend/domain/medium/wifi"
	"heracles/backend/orchestration/events"
	"heracles/backend/schema"
)

// nodeOp is one of the operations that rebuild or stop a single node.
type nodeOp struct {
	name string
	call func(*Session, string) error
}

// rebuildOps are the operations that hand a node a fresh namespace.
var rebuildOps = []nodeOp{
	{"restart", func(s *Session, n string) error { return s.RestartNode(context.Background(), n) }},
	{"remove", func(s *Session, n string) error { return s.RemoveNode(context.Background(), n) }},
}

// linkedScenario is two image nodes, plc1 and sim1, joined by one link.
func linkedScenario() *schema.Scenario {
	nodes := []schema.Node{
		{Name: "plc1", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "img"}, Interfaces: []schema.Interface{{Name: "eth1", Address: "10.0.0.1/24"}}},
		{Name: "sim1", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "img"}, Interfaces: []schema.Interface{{Name: "eth1", Address: "10.0.0.2/24"}}},
	}
	links := []schema.Link{
		{A: schema.Endpoint{Node: "plc1", Iface: "eth1"}, B: schema.Endpoint{Node: "sim1", Iface: "eth1"}},
	}
	return &schema.Scenario{ID: "demo", Topology: schema.Topology{Nodes: nodes, Links: links}}
}

// runningSession is a hand-built running session over sc's nodes deployed
// on dep, with sc's links wired through lnk.
func runningSession(t *testing.T, sc *schema.Scenario, dep deployment.Deployer, lnk *recordingLinker) (*Session, *deployment.Manager) {
	t.Helper()
	specDir := t.TempDir()
	mgr := newDeploymentManagerForTest(t, dep, sc.Nodes, sc.Links, specDir)
	ethernetMgr := ethernet.NewManager(lnk, sc.Links, sc.Nodes, deployment.GuestBridges(sc.Nodes))
	netnsByNode, err := resolveNamespaces(t.Context(), mgr, sc)
	if err != nil {
		t.Fatalf("Namespaces: %v", err)
	}
	if err := ethernetMgr.Attach(t.Context(), netnsByNode, nil); err != nil {
		t.Fatalf("Attach: %v", err)
	}
	wifiMgr := noWifi()
	s := &Session{
		id:            "demo",
		sc:            sc,
		wifiMgr:       wifiMgr,
		media:         testMedia(wifiMgr),
		bus:           events.NewEventBus(64),
		readyTimeout:  time.Second,
		readyInterval: time.Millisecond,
		specDir:       specDir,
		vmDir:         "vm",
		ph:            PhaseRunning,
		startupDone:   make(chan struct{}),
		mgr:           mgr,
		ethernetMgr:   ethernetMgr,
		canMgr:        noCanBus(),
		sigMgr:        signalloop.Build(sc, specDir, 1),
		deployer:      dep,
	}
	s.vmMonitorTimeout = time.Second
	s.qmpGreetingTimeout = time.Second
	s.qmpCallLimit = 10 * time.Second
	return s, mgr
}

// deployedSession is a running session over linkedScenario.
func deployedSession(t *testing.T, dep *recordingDeployer, lnk *recordingLinker) (*Session, *deployment.Manager) {
	t.Helper()
	sc := linkedScenario()
	return runningSession(t, sc, dep, lnk)
}

// TestRebuildingANodeRewiresItsLinks checks restarting or rebuilding a node
// drops its link and wires it again in the node's new namespace, leaving the
// neighbour's container alone.
func TestRebuildingANodeRewiresItsLinks(t *testing.T) {
	for _, op := range rebuildOps {
		t.Run(op.name, func(t *testing.T) {
			dep, lnk := &recordingDeployer{}, &recordingLinker{}
			s, mgr := deployedSession(t, dep, lnk)
			before, _ := mgr.ContainerID("plc1")

			if err := op.call(s, "sim1"); err != nil {
				t.Fatalf("%s: %v", op.name, err)
			}

			if after, _ := mgr.ContainerID("plc1"); after != before {
				t.Fatalf("neighbour container = %q, want it untouched (%q)", after, before)
			}
			created, removed := lnk.snapshot()
			if len(removed) != 1 || len(created) != 2 {
				t.Fatalf("links removed/created = %d/%d, want 1/2 (the old link, the initial one and its rewire)", len(removed), len(created))
			}
		})
	}
}

// TestRestartNodeRestartsTheSameContainer checks a restart keeps the
// container and wires it in its new namespace, and a rebuild replaces it.
func TestRestartNodeRestartsTheSameContainer(t *testing.T) {
	dep, lnk := &recordingDeployer{}, &recordingLinker{}
	s, mgr := deployedSession(t, dep, lnk)
	if err := s.RestartNode(context.Background(), "sim1"); err != nil {
		t.Fatalf("RestartNode: %v", err)
	}
	if !slices.Equal(dep.restarted, []string{"id-heracles-testhome-demo-sim1"}) {
		t.Fatalf("restarted = %v, want sim1's container", dep.restarted)
	}
	if created, _ := lnk.snapshot(); created[0].B.Netns == created[1].B.Netns {
		t.Fatalf("rewired link reused sim1's old namespace %q", created[1].B.Netns)
	}
	if err := s.RemoveNode(context.Background(), "sim1"); err != nil {
		t.Fatalf("RemoveNode: %v", err)
	}
	deployed, removed := dep.snapshot()
	if !slices.Equal(removed, []string{"id-heracles-testhome-demo-sim1"}) || len(deployed) != 3 {
		t.Fatalf("removed = %v, deployed %d, want sim1's container replaced", removed, len(deployed))
	}
	if _, ok := mgr.ContainerID("sim1"); !ok {
		t.Fatal("sim1 has no container after the rebuild")
	}
}

// TestNodeOperationsRefuse checks every single-node operation refuses a
// scenario that is not running, an unknown node, and a node bound to host
// hardware, with their sentinels.
func TestNodeOperationsRefuse(t *testing.T) {
	hardwareNode := schema.Node{Name: "plc-real", Runtime: schema.RuntimeHardware,
		Hardware:   &schema.HardwareSpec{Kind: schema.HardwareKindEthernet, Port: "uplink-a", Mode: schema.HardwareModeMacvlan},
		Interfaces: []schema.Interface{{Name: "eth1", Address: "10.0.0.2/24"}}}
	radioNode := schema.Node{Name: "maint-router", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "img"},
		Interfaces: []schema.Interface{{Name: "wlan0", Address: "10.30.2.1/24", Radio: &schema.Radio{Port: "lab-radio", Role: schema.RadioRoleAP, SSID: "plant-wifi", FrequencyMHz: 2437}}}}
	linkedToHardware := schema.Node{Name: "plc1", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "img"},
		Interfaces: []schema.Interface{{Name: "eth1", Address: "10.0.0.1/24"}}}
	hardwareLink := schema.Link{A: schema.Endpoint{Node: "plc1", Iface: "eth1"}, B: schema.Endpoint{Node: "plc-real", Iface: "eth1"}}
	sc := &schema.Scenario{ID: "demo", Topology: schema.Topology{Nodes: []schema.Node{hardwareNode, radioNode, linkedToHardware}, Links: []schema.Link{hardwareLink}}}

	ops := append(slices.Clone(rebuildOps), nodeOp{"stop", func(s *Session, n string) error { return s.StopNode(context.Background(), n) }})
	cases := []struct {
		name  string
		node  string
		phase Phase
		want  error
	}{
		{"scenario not running", "plc1", PhasePaused, ErrNotRunning},
		{"unknown node", "ghost", PhaseRunning, ErrNodeNotFound},
		{"hardware node", "plc-real", PhaseRunning, ErrHardwareNode},
		{"node with a real radio", "maint-router", PhaseRunning, ErrHardwareNode},
		{"node linked to a hardware node", "plc1", PhaseRunning, ErrHardwareNode},
	}
	for _, op := range ops {
		for _, tc := range cases {
			t.Run(op.name+"/"+tc.name, func(t *testing.T) {
				s := newTestSession(sc, t.TempDir(), &recordingDeployer{}, &recordingLinker{})
				s.ph = tc.phase
				s.mgr = &deployment.Manager{}
				s.ethernetMgr = ethernet.NewManager(&recordingLinker{}, nil, nil, nil)
				if err := op.call(s, tc.node); !errors.Is(err, tc.want) {
					t.Fatalf("%s(%s) = %v, want %v", op.name, tc.node, err, tc.want)
				}
			})
		}
	}
}

// TestRebuildingANodeReappliesItsWifi checks a restarted or rebuilt station
// gets its radio and daemon back, and the access point is left alone.
func TestRebuildingANodeReappliesItsWifi(t *testing.T) {
	nodes := []schema.Node{
		{Name: "ap1", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "img"},
			Interfaces: []schema.Interface{{Name: "wlan0", Radio: &schema.Radio{Role: schema.RadioRoleAP, SSID: "net", FrequencyMHz: 2412}}}},
		{Name: "sta1", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "img"},
			Interfaces: []schema.Interface{{Name: "wlan0", Radio: &schema.Radio{Role: schema.RadioRoleStation, SSID: "net", FrequencyMHz: 2412}}}},
	}
	links := []schema.Link{{A: schema.Endpoint{Node: "ap1", Iface: "wlan0"}, B: schema.Endpoint{Node: "sta1", Iface: "wlan0"}, Wireless: true}}
	for _, op := range rebuildOps {
		t.Run(op.name, func(t *testing.T) {
			plan, err := wifi.BuildPlan(nodes, links)
			if err != nil {
				t.Fatalf("BuildPlan: %v", err)
			}
			radio := &fakeRadio{}
			s, _ := runningSession(t, &schema.Scenario{ID: "demo", Topology: schema.Topology{Nodes: nodes, Links: links}}, &recordingDeployer{}, &recordingLinker{})
			s.wifiMgr = wifi.NewManager(radio, radio, plan)
			netnsByNode, err := resolveNamespaces(t.Context(), s.mgr, s.sc)
			if err != nil {
				t.Fatalf("resolveNamespaces: %v", err)
			}
			if err := s.wifiMgr.Attach(t.Context(), netnsByNode, nil); err != nil {
				t.Fatalf("Attach: %v", err)
			}
			radio.moved, radio.startedAPs, radio.startedSta = nil, nil, nil

			if err := op.call(s, "sta1"); err != nil {
				t.Fatalf("%s: %v", op.name, err)
			}
			_, _, moved, ap, sta, stopped := radio.snapshot()
			if !slices.Equal(stopped, []string{"sta1"}) || !slices.Equal(sta, []string{"sta1"}) || len(ap) != 0 || len(moved) != 1 {
				t.Fatalf("stopped %v, stations %v, APs %v, moved %v; want only sta1's radio moved and restarted", stopped, sta, ap, moved)
			}
		})
	}
}

// TestResolveNamespacesReachesALoneRadio checks a node whose only interface is
// an unlinked radio, as a monitor's, gets its namespace.
func TestResolveNamespacesReachesALoneRadio(t *testing.T) {
	sc := linkedScenario()
	sc.Nodes = append(sc.Nodes, schema.Node{
		Name: "sniffer", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "img"},
		Interfaces: []schema.Interface{{Name: "wlan0", Radio: &schema.Radio{Role: schema.RadioRoleMonitor, FrequencyMHz: 2412}}},
	})
	mgr := newDeploymentManagerForTest(t, &recordingDeployer{}, sc.Nodes, sc.Links, t.TempDir())
	netnsByNode, err := resolveNamespaces(t.Context(), mgr, sc)
	if err != nil || netnsByNode["sniffer"] == "" || len(netnsByNode) != 3 {
		t.Fatalf("resolveNamespaces = %v, %v; want all three nodes", netnsByNode, err)
	}
}

// TestRebuildingANodeRewiresItsCANBus checks a restarted or rebuilt bus
// member gets the whole bus rebuilt, its peer's interface included.
func TestRebuildingANodeRewiresItsCANBus(t *testing.T) {
	nodes := []schema.Node{
		{Name: "ecu1", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "img"}},
		{Name: "ecu2", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "img"}},
	}
	buses := []schema.Bus{{Kind: schema.BusKindCAN, Members: []string{"ecu1", "ecu2"}}}
	for _, op := range rebuildOps {
		t.Run(op.name, func(t *testing.T) {
			canMedium := &recordingCanMedium{}
			s, mgr := runningSession(t, &schema.Scenario{ID: "demo", Topology: schema.Topology{Nodes: nodes, Buses: buses}}, &recordingDeployer{}, &recordingLinker{})
			s.canMgr = canbus.NewManager(canMedium, buses, 500_000, 16, 100*time.Millisecond, nil)
			netnsByNode, err := mgr.Namespaces(t.Context(), []string{"ecu1", "ecu2"})
			if err != nil {
				t.Fatalf("Namespaces: %v", err)
			}
			if err := s.canMgr.Attach(t.Context(), netnsByNode, nil); err != nil {
				t.Fatalf("Attach: %v", err)
			}

			if err := op.call(s, "ecu1"); err != nil {
				t.Fatalf("%s: %v", op.name, err)
			}
			created, removed := canMedium.snapshot()
			if len(removed) != 2 || len(created) != 4 {
				t.Fatalf("vcan removed/created = %d/%d, want 2/4: the whole bus is rebuilt", len(removed), len(created))
			}
		})
	}
}

// TestRebuildingANodeReportsARewireFailure checks a node whose links cannot
// be wired again keeps its new container and reports the failure.
func TestRebuildingANodeReportsARewireFailure(t *testing.T) {
	for _, op := range rebuildOps {
		t.Run(op.name, func(t *testing.T) {
			lnk := &recordingLinker{}
			s, mgr := deployedSession(t, &recordingDeployer{}, lnk)
			evs, _ := s.Events()
			lnk.mu.Lock()
			lnk.createErr = errors.New("veth create failed")
			lnk.mu.Unlock()

			if err := op.call(s, "sim1"); err == nil {
				t.Fatalf("%s = nil, want the rewiring error", op.name)
			}
			waitEvent(t, evs, `node "sim1": rewire`)
			if _, ok := mgr.ContainerID("sim1"); !ok {
				t.Fatal("sim1 lost its container, want the container step kept")
			}
		})
	}
}

// TestRestartNodeFailureKeepsTheLinks checks a failed restart leaves the
// still-good links in place.
func TestRestartNodeFailureKeepsTheLinks(t *testing.T) {
	dep, lnk := &recordingDeployer{restartErr: errors.New("daemon unreachable")}, &recordingLinker{}
	s, _ := deployedSession(t, dep, lnk)
	if err := s.RestartNode(context.Background(), "sim1"); err == nil {
		t.Fatal("RestartNode = nil, want the restart error")
	}
	if _, removed := lnk.snapshot(); len(removed) != 0 {
		t.Fatalf("removed links = %v, want none", removed)
	}
}

// TestRemoveNodeRedeployFailure checks a failed rebuild leaves the node
// without a container and its neighbour untouched.
func TestRemoveNodeRedeployFailure(t *testing.T) {
	dep := &recordingDeployer{}
	s, mgr := deployedSession(t, dep, &recordingLinker{})
	dep.mu.Lock()
	dep.deployErr = errors.New("daemon unreachable")
	dep.mu.Unlock()

	if err := s.RemoveNode(context.Background(), "sim1"); err == nil {
		t.Fatal("RemoveNode = nil, want the deploy error")
	}
	if _, ok := mgr.ContainerID("sim1"); ok {
		t.Fatal("sim1 has a container after a failed rebuild")
	}
	if _, ok := mgr.ContainerID("plc1"); !ok {
		t.Fatal("plc1 lost its container")
	}
}

// TestRemoveNodeWaitsForAVMGuest checks a rebuilt vm node is probed until
// its guest is ready, and a guest that never is fails the rebuild.
func TestRemoveNodeWaitsForAVMGuest(t *testing.T) {
	cases := []struct {
		name       string
		readyAfter int
		timeout    time.Duration
		wantErr    bool
	}{
		{"guest ready on the second probe", 2, time.Second, false},
		{"guest never ready", 1 << 30, 20 * time.Millisecond, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dep := &recordingDeployer{execReadyAfter: tc.readyAfter}
			nodes, links := vmNodeAndLink("workstation")
			nodes = append(nodes, schema.Node{Name: "plc", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "img"}})
			s, _ := runningSession(t, &schema.Scenario{ID: "demo", Topology: schema.Topology{Nodes: nodes, Links: links}}, dep, &recordingLinker{})
			s.readyTimeout = tc.timeout

			err := s.RemoveNode(context.Background(), "workstation")
			if (err != nil) != tc.wantErr {
				t.Fatalf("RemoveNode = %v, want error %v", err, tc.wantErr)
			}
			if dep.execCalls < 1 {
				t.Fatal("the rebuilt guest was never probed")
			}
		})
	}
}

// TestRemoveNodeNeedsNoOldNamespace checks a node whose namespace cannot be
// resolved is still rebuilt, and a retry once namespaces resolve wires it.
func TestRemoveNodeNeedsNoOldNamespace(t *testing.T) {
	dep, lnk := &recordingDeployer{}, &recordingLinker{}
	s, _ := deployedSession(t, dep, lnk)
	dep.mu.Lock()
	dep.netnsErr = errors.New("container is not running")
	dep.mu.Unlock()

	// The rebuild runs; only the rewire, which needs the new namespaces, fails
	if err := s.RemoveNode(context.Background(), "sim1"); err == nil {
		t.Fatal("RemoveNode = nil, want the rewire lookup error")
	}
	if deployed, removed := dep.snapshot(); len(deployed) != 3 || len(removed) != 1 {
		t.Fatalf("deployed/removed = %d/%v, want sim1 rebuilt", len(deployed), removed)
	}

	dep.mu.Lock()
	dep.netnsErr = nil
	dep.mu.Unlock()
	if err := s.RemoveNode(context.Background(), "sim1"); err != nil {
		t.Fatalf("retried RemoveNode = %v", err)
	}
	if created, _ := lnk.snapshot(); len(created) != 2 {
		t.Fatalf("created links = %d, want the initial one and its rewire", len(created))
	}
}

// TestStopNodeDisconnectsItsLinks checks a stopped node loses its link
// before its container stops, and a restart wires it back once.
func TestStopNodeDisconnectsItsLinks(t *testing.T) {
	dep, lnk := &recordingDeployer{}, &recordingLinker{}
	s, _ := deployedSession(t, dep, lnk)
	if err := s.StopNode(context.Background(), "sim1"); err != nil {
		t.Fatalf("StopNode: %v", err)
	}
	if created, removed := lnk.snapshot(); len(created) != 1 || len(removed) != 1 || !slices.Equal(dep.stopped, []string{"id-heracles-testhome-demo-sim1"}) {
		t.Fatalf("created/removed = %d/%d, stopped %v; want the link removed and sim1 stopped", len(created), len(removed), dep.stopped)
	}
	if err := s.RestartNode(context.Background(), "sim1"); err != nil {
		t.Fatalf("RestartNode: %v", err)
	}
	if created, removed := lnk.snapshot(); len(created) != 2 || len(removed) != 1 {
		t.Fatalf("created/removed = %d/%d, want the link restored once", len(created), len(removed))
	}
}

// TestStopNodeFailureWiresTheNodeBack checks a container that cannot be
// stopped gets its links back and the failure reported.
func TestStopNodeFailureWiresTheNodeBack(t *testing.T) {
	dep, lnk := &recordingDeployer{stopErr: errors.New("daemon unreachable")}, &recordingLinker{}
	s, _ := deployedSession(t, dep, lnk)
	if err := s.StopNode(context.Background(), "sim1"); err == nil || !errors.Is(err, dep.stopErr) {
		t.Fatalf("StopNode = %v, want the stop error", err)
	}
	if created, removed := lnk.snapshot(); len(created) != 2 || len(removed) != 1 {
		t.Fatalf("created/removed = %d/%d, want the link removed then wired back", len(created), len(removed))
	}
}

// TestPauseAndResume checks a pause freezes every container in place and
// a resume thaws it: no container stops or restarts, every node keeps its
// namespace and links, the run notes both moments, and the exit watch armed
// at deploy still reports a node that exits after the resume.
func TestPauseAndResume(t *testing.T) {
	t.Run("round trip", func(t *testing.T) {
		dep, lnk := &recordingDeployer{}, &recordingLinker{}
		s, mgr := deployedSession(t, dep, lnk)
		dir := t.TempDir()
		s.run = openTestRun(t, dir)
		// Watched from the deploy on, as Run does
		s.watchCtx = t.Context()
		s.containersStarted(mgr)
		evs, _ := s.Events()
		before, err := mgr.Namespaces(t.Context(), []string{"plc1", "sim1"})
		if err != nil {
			t.Fatalf("Namespaces: %v", err)
		}
		created, removed := lnk.snapshot()

		if err := s.Resume(context.Background()); !errors.Is(err, ErrNotPaused) {
			t.Fatalf("Resume while running = %v, want ErrNotPaused", err)
		}
		if err := s.Pause(context.Background()); err != nil || s.Phase() != PhasePaused {
			t.Fatalf("Pause = %v, phase %v; want paused", err, s.Phase())
		}
		if err := s.Pause(context.Background()); !errors.Is(err, ErrNotRunning) {
			t.Fatalf("Pause while paused = %v, want ErrNotRunning", err)
		}
		if err := s.Resume(context.Background()); err != nil || s.Phase() != PhaseRunning {
			t.Fatalf("Resume = %v, phase %v; want running", err, s.Phase())
		}

		dep.mu.Lock()
		paused, unpaused, stopped, restarted := slices.Clone(dep.paused), slices.Clone(dep.unpaused), slices.Clone(dep.stopped), slices.Clone(dep.restarted)
		dep.mu.Unlock()
		if len(paused) != 2 || !slices.Equal(unpaused, paused) || len(stopped) != 0 || len(restarted) != 0 {
			t.Fatalf("paused %v, unpaused %v, stopped %v, restarted %v; want both frozen and thawed, none stopped", paused, unpaused, stopped, restarted)
		}
		after, err := mgr.Namespaces(t.Context(), []string{"plc1", "sim1"})
		if err != nil || !maps.Equal(after, before) {
			t.Fatalf("namespaces %v -> %v (%v), want unchanged", before, after, err)
		}
		if c, r := lnk.snapshot(); len(c) != len(created) || len(r) != len(removed) {
			t.Fatalf("links created/removed %d/%d -> %d/%d, want untouched", len(created), len(removed), len(c), len(r))
		}
		notes := runNotes(t, dir, s.run)
		if len(notes) != 2 || !strings.HasPrefix(notes[0], "scenario paused at ") || !strings.HasPrefix(notes[1], "scenario resumed at ") {
			t.Fatalf("run notes = %v, want the pause and the resume", notes)
		}

		dep.exit("id-heracles-testhome-demo-sim1", 3)
		waitEvent(t, evs, `node "sim1" exited with code 3`)
	})
	t.Run("pause failure", func(t *testing.T) {
		s, _ := deployedSession(t, &recordingDeployer{pauseErr: errors.New("pause boom")}, &recordingLinker{})
		if err := s.Pause(context.Background()); err == nil || s.Phase() != PhaseFailed {
			t.Fatalf("Pause = %v, phase %v; want the error and failed", err, s.Phase())
		}
	})
	t.Run("resume failure", func(t *testing.T) {
		s, _ := deployedSession(t, &recordingDeployer{unpauseErr: errors.New("unpause boom")}, &recordingLinker{})
		if err := s.Pause(context.Background()); err != nil {
			t.Fatalf("Pause: %v", err)
		}
		if err := s.Resume(context.Background()); err == nil || s.Phase() != PhaseFailed {
			t.Fatalf("Resume = %v, phase %v; want the error and failed", err, s.Phase())
		}
	})
}

// TestStoppingAPausedScenario checks a paused scenario tears down cleanly:
// each container is thawed before it is stopped and removed.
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
	dep.mu.Lock()
	defer dep.mu.Unlock()
	if want := []string{"unpause id-heracles-testhome-demo-n", "stop id-heracles-testhome-demo-n", "remove id-heracles-testhome-demo-n"}; !slices.Equal(dep.lifecycle, want) {
		t.Fatalf("lifecycle = %v, want %v", dep.lifecycle, want)
	}
}

// TestMemberNodes checks the nodes on links and CAN buses come once each, in
// first-seen order, and that non-CAN buses are ignored.
func TestMemberNodes(t *testing.T) {
	links := []schema.Link{
		{A: schema.Endpoint{Node: "a"}, B: schema.Endpoint{Node: "b"}},
		{A: schema.Endpoint{Node: "b"}, B: schema.Endpoint{Node: "c"}},
	}
	buses := []schema.Bus{
		{Kind: schema.BusKindCAN, Members: []string{"c", "d"}},
		{Kind: schema.BusKind("serial"), Members: []string{"e"}},
	}
	cases := []struct {
		name  string
		links []schema.Link
		buses []schema.Bus
		want  []string
	}{
		{"links and buses", links, buses, []string{"a", "b", "c", "d"}},
		{"links only", links, nil, []string{"a", "b", "c"}},
		{"nothing", nil, nil, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := memberNodes(tc.links, tc.buses); !slices.Equal(got, tc.want) {
				t.Fatalf("memberNodes = %v, want %v", got, tc.want)
			}
		})
	}
}
