package session

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"heracles/backend/domain/capture"
	"heracles/backend/domain/deployment"
	"heracles/backend/domain/medium/canbus"
	"heracles/backend/domain/medium/ethernet"
	"heracles/backend/domain/medium/wifi"
	"heracles/backend/orchestration/observer"
	"heracles/backend/schema"
)

// nodeOp is one of the operations that reset or stop a single node.
type nodeOp struct {
	name string
	call func(*Session, string) error
}

// freshOps are the operations that hand a node a fresh namespace.
var freshOps = []nodeOp{
	{"restart", func(s *Session, n string) error { return s.RestartNode(context.Background(), n) }},
	{"reset", func(s *Session, n string) error { return s.ResetNode(context.Background(), n) }},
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
	return &schema.Scenario{Topology: schema.Topology{Nodes: nodes, Links: links}}
}

// runningSession is a hand-built running session over sc's nodes deployed
// on dep, with sc's links wired through lnk.
func runningSession(t *testing.T, sc *schema.Scenario, dep deployment.Deployer, lnk *recordingLinker) (*Session, *deployment.Manager) {
	t.Helper()
	return runningWith(t, testSessionConfig(sc, t.TempDir(), dep, lnk), Prepared{Scenario: sc, WifiMgr: noWifi(), HardwareMgr: noHardware()})
}

// capturedSession is runningSession writing into run, its captures opened by opener.
func capturedSession(t *testing.T, sc *schema.Scenario, dep deployment.Deployer, lnk *recordingLinker, run *observer.Run, opener capture.Opener) *Session {
	t.Helper()
	c := testSessionConfig(sc, t.TempDir(), dep, lnk)
	c.Capturer = opener
	s, _ := runningWith(t, c, Prepared{Scenario: sc, WifiMgr: noWifi(), HardwareMgr: noHardware(), Run: run})
	t.Cleanup(s.captures.Stop)
	return s
}

// runningWith is a hand-built running session over c and what its preparation
// gave: p's nodes deployed and attached to every medium.
func runningWith(t *testing.T, c Config, p Prepared) (*Session, *deployment.Manager) {
	t.Helper()
	specDir := t.TempDir()
	mgr := newDeploymentManagerForTest(t, c.Deployment, c.Deployer, p.Scenario.Nodes, p.Scenario.Links, specDir)
	c.ReadyInterval = time.Millisecond
	s := New(c)
	s.specDir = specDir
	s.adopt(p)
	s.ph, s.mgr = PhaseRunning, mgr
	if faults := s.attachNodes(t.Context(), mgr); len(faults) != 0 {
		t.Fatalf("attach: %+v", faults)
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

// TestFreshNodeRewiresItsLinks checks restarting or resetting a node
// drops its link and wires it again in the node's new namespace, leaving the
// neighbour's container alone.
func TestFreshNodeRewiresItsLinks(t *testing.T) {
	for _, op := range freshOps {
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
// container and wires it in its new namespace, and a reset replaces it.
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
	if err := s.ResetNode(context.Background(), "sim1"); err != nil {
		t.Fatalf("ResetNode: %v", err)
	}
	deployed, removed := dep.snapshot()
	if !slices.Equal(removed, []string{"id-heracles-testhome-demo-sim1"}) || len(deployed) != 3 {
		t.Fatalf("removed = %v, deployed %d, want sim1's container replaced", removed, len(deployed))
	}
	if _, ok := mgr.ContainerID("sim1"); !ok {
		t.Fatal("sim1 has no container after the reset")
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
	sc := &schema.Scenario{Topology: schema.Topology{Nodes: []schema.Node{hardwareNode, radioNode, linkedToHardware}, Links: []schema.Link{hardwareLink}}}

	ops := append(slices.Clone(freshOps), nodeOp{"stop", func(s *Session, n string) error { return s.StopNode(context.Background(), n) }})
	cases := []struct {
		name  string
		node  string
		phase Phase
		want  error
	}{
		{"scenario not running", "plc1", PhasePaused, ErrWrongPhase},
		{"unknown node", "ghost", PhaseRunning, ErrNodeNotFound},
		{"hardware node", "plc-real", PhaseRunning, ErrHardwareNode},
		{"node with a real radio", "maint-router", PhaseRunning, ErrHardwareNode},
	}
	for _, op := range ops {
		for _, tc := range cases {
			t.Run(op.name+"/"+tc.name, func(t *testing.T) {
				s := newTestSession(sc, t.TempDir(), &recordingDeployer{}, &recordingLinker{})
				s.ph = tc.phase
				s.mgr = &deployment.Manager{}
				s.ethernetMgr = ethernet.NewManager(&recordingLinker{}, nil, nil, nil, nil)
				if err := op.call(s, tc.node); !errors.Is(err, tc.want) {
					t.Fatalf("%s(%s) = %v, want %v", op.name, tc.node, err, tc.want)
				}
			})
		}
	}
}

// wifiSession is a running session over ap1, an access point, sta1, its station,
// and their radios.
func wifiSession(t *testing.T, dep deployment.Deployer) (*Session, *fakeRadio) {
	t.Helper()
	radioIface := func(role schema.RadioRole) schema.Interface {
		return schema.Interface{Name: "wlan0", Radio: &schema.Radio{Role: role, SSID: "net", FrequencyMHz: 2412}}
	}
	nodes := []schema.Node{imageNode("ap1", radioIface(schema.RadioRoleAP)), imageNode("sta1", radioIface(schema.RadioRoleStation))}
	sc := &schema.Scenario{Topology: schema.Topology{Nodes: nodes, Links: []schema.Link{{A: schema.Endpoint{Node: "ap1", Iface: "wlan0"}, B: schema.Endpoint{Node: "sta1", Iface: "wlan0"}, Wireless: true}}}}
	radio := &fakeRadio{}
	s, _ := runningWith(t, testSessionConfig(sc, t.TempDir(), dep, &recordingLinker{}),
		Prepared{Scenario: sc, WifiMgr: wifi.NewManager(radio, radio, wifi.BuildPlan(nodes)), HardwareMgr: noHardware()})
	radio.moved, radio.startedAPs, radio.startedSta = nil, nil, nil
	return s, radio
}

// TestFreshNodeRestoresItsRadio checks a restarted or reset station
// gets its radio and daemon back, and the access point is left alone.
func TestFreshNodeRestoresItsRadio(t *testing.T) {
	for _, op := range freshOps {
		t.Run(op.name, func(t *testing.T) {
			s, radio := wifiSession(t, &recordingDeployer{})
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

// canSession is a running session over nodes joined by one CAN bus through medium.
func canSession(t *testing.T, dep deployment.Deployer, medium canbus.Medium, nodes ...string) *Session {
	t.Helper()
	sc := &schema.Scenario{Topology: schema.Topology{Buses: []schema.Bus{{Name: "can", Kind: schema.BusKindCAN, Members: nodes}}}}
	for _, n := range nodes {
		sc.Nodes = append(sc.Nodes, imageNode(n))
	}
	c := testSessionConfig(sc, t.TempDir(), dep, &recordingLinker{})
	c.CANMedium, c.CANDefaultBitrate, c.CANTxQueueFrames, c.CANRestart = medium, 500_000, 16, 100*time.Millisecond
	s, _ := runningWith(t, c, Prepared{Scenario: sc, WifiMgr: noWifi(), HardwareMgr: noHardware()})
	return s
}

// TestStoppedNodeIsOffItsRadioAndItsBus checks a node that is stopped, and one that
// exits by itself, leaves the air and its CAN bus, which goes on between the
// members that run.
func TestStoppedNodeIsOffItsRadioAndItsBus(t *testing.T) {
	ways := map[string]func(t *testing.T, s *Session, dep *recordingDeployer, node string){
		"stop": func(t *testing.T, s *Session, _ *recordingDeployer, node string) {
			if err := s.StopNode(t.Context(), node); err != nil {
				t.Fatalf("StopNode: %v", err)
			}
		},
		"exit": func(t *testing.T, s *Session, dep *recordingDeployer, node string) {
			dep.exit(containerOf(node), 1)
			s.containerStopped(t.Context(), node, s.exitGen[node], 1, nil)
		},
	}
	for name, end := range ways {
		t.Run(name, func(t *testing.T) {
			dep := &recordingDeployer{}
			s, radio := wifiSession(t, dep)
			end(t, s, dep, "ap1")
			if _, _, _, _, _, stopped := radio.snapshot(); !slices.Equal(stopped, []string{"ap1"}) {
				t.Fatalf("daemons stopped = %v, want ap1's", stopped)
			}

			dep, medium := &recordingDeployer{}, &recordingCanMedium{}
			s = canSession(t, dep, medium, "ecu1", "ecu2", "ecu3")
			end(t, s, dep, "ecu1")
			created, removed := medium.snapshot()
			if len(removed) != 3 || len(created) != 3+2 {
				t.Fatalf("vcan removed/created = %d/%d, want the bus rebuilt between ecu2 and ecu3", len(removed), len(created))
			}
			for _, c := range created[3:] {
				if strings.Contains(c, containerOf("ecu1")) {
					t.Fatalf("bus rebuilt with %s, want ecu1 off it", c)
				}
			}
		})
	}
}

// TestNodeReleasesEveryMediumBeforeItsRadioReturns checks a node on a radio and on a
// CAN bus gives both back before its radio is looked for: an open socket of the
// relay would keep the radio in the namespace of the container that ended.
func TestNodeReleasesEveryMediumBeforeItsRadioReturns(t *testing.T) {
	node := imageNode("gw", schema.Interface{Name: "wlan0", Radio: &schema.Radio{Role: schema.RadioRoleAP, SSID: "net", FrequencyMHz: 2412}})
	sc := &schema.Scenario{Topology: schema.Topology{Nodes: []schema.Node{node, imageNode("ecu")}, Buses: []schema.Bus{{Name: "can", Kind: schema.BusKindCAN, Members: []string{"gw", "ecu"}}}}}
	medium := &recordingCanMedium{}
	radio := &fakeRadio{}
	var held int
	radio.onFind = func() { _, removed := medium.snapshot(); held = 2 - len(removed) }
	c := testSessionConfig(sc, t.TempDir(), &recordingDeployer{}, &recordingLinker{})
	c.CANMedium, c.CANDefaultBitrate, c.CANTxQueueFrames, c.CANRestart = medium, 500_000, 16, 100*time.Millisecond
	s, _ := runningWith(t, c, Prepared{Scenario: sc, WifiMgr: wifi.NewManager(radio, radio, wifi.BuildPlan(sc.Nodes)), HardwareMgr: noHardware()})
	if err := s.RestartNode(t.Context(), "gw"); err != nil {
		t.Fatalf("RestartNode: %v", err)
	}
	if held != 0 {
		t.Fatalf("%d interfaces of the CAN bus still held when the radio was looked for", held)
	}
}

// TestFreshNodeRewiresItsCANBus checks a restarted or reset bus
// member is on its bus again, with its peer.
func TestFreshNodeRewiresItsCANBus(t *testing.T) {
	for _, op := range freshOps {
		t.Run(op.name, func(t *testing.T) {
			medium := &recordingCanMedium{}
			s := canSession(t, &recordingDeployer{}, medium, "ecu1", "ecu2")
			if err := op.call(s, "ecu1"); err != nil {
				t.Fatalf("%s: %v", op.name, err)
			}
			created, _ := medium.snapshot()
			last := created[len(created)-2:]
			if !strings.Contains(last[0], containerOf("ecu1")) || !strings.Contains(last[1], containerOf("ecu2")) {
				t.Fatalf("bus rebuilt between %v, want both members", last)
			}
		})
	}
}

// unconfined is a host boundary that cannot isolate a port once broken is set.
type unconfined struct {
	openBoundary
	broken *bool
}

// IsolatePort fails once broken is set.
func (u unconfined) IsolatePort(context.Context, string) error {
	if *u.broken {
		return errors.New("bridge refused")
	}
	return nil
}

// TestNodeThatCannotBeIsolatedIsStopped checks a node whose management port cannot
// be isolated again does not go on running without its boundary.
func TestNodeThatCannotBeIsolatedIsStopped(t *testing.T) {
	for _, op := range freshOps {
		t.Run(op.name, func(t *testing.T) {
			dep, broken := &recordingDeployer{}, false
			c := testSessionConfig(linkedScenario(), t.TempDir(), dep, &recordingLinker{})
			c.Deployment.Egress = unconfined{broken: &broken}
			s, mgr := runningWith(t, c, Prepared{Scenario: c.Scenario, WifiMgr: noWifi(), HardwareMgr: noHardware()})
			broken = true
			if err := op.call(s, "sim1"); err == nil || !strings.Contains(err.Error(), "bridge refused") {
				t.Fatalf("%s = %v, want the isolation error", op.name, err)
			}
			if running, _ := mgr.RunningNamespaces(t.Context(), []string{"sim1"}); len(running) != 0 {
				t.Fatalf("sim1 runs without its boundary")
			}
		})
	}
}

// TestNeighbourOfAHardwareNode checks a node cabled to one that lends a host port can
// be stopped, restarted and reset, and that the port's end of the cable joins
// the bridge that carries the port again.
func TestNeighbourOfAHardwareNode(t *testing.T) {
	lender := schema.Node{Name: "real", Runtime: schema.RuntimeHardware, Interfaces: []schema.Interface{{Name: "eth1", Address: "10.0.0.2/24"}},
		Hardware: &schema.HardwareSpec{Kind: schema.HardwareKindEthernet, Port: "uplink-a", Mode: schema.HardwareModeMacvlan}}
	sc := &schema.Scenario{Topology: schema.Topology{Nodes: []schema.Node{imageNode("plc", schema.Interface{Name: "eth1", Address: "10.0.0.1/24"}), lender}, Links: []schema.Link{wiredLink("plc:eth1", "real:eth1")}}}
	lnk := &recordingLinker{}
	s, mgr := runningSession(t, sc, &recordingDeployer{}, lnk)
	if err := s.StopNode(t.Context(), "plc"); err != nil {
		t.Fatalf("StopNode: %v", err)
	}
	for _, op := range freshOps {
		if err := op.call(s, "plc"); err != nil {
			t.Fatalf("%s: %v", op.name, err)
		}
	}
	if got := lnk.interfaces(t, mgr, sc.Nodes); got["plc:eth1"] != "cable" || got["real:eth1"] != "cable" {
		t.Fatalf("interfaces = %v, want the cable back", got)
	}
	created, _ := lnk.snapshot()
	if end := created[len(created)-1].B; end.Bridge != "hwbr0" {
		t.Fatalf("the hardware node's end joins bridge %q, want hwbr0", end.Bridge)
	}
}

// TestFreshNodeReportsARewireFailure checks a node whose links cannot
// be wired again keeps its new container and reports the failure.
func TestFreshNodeReportsARewireFailure(t *testing.T) {
	for _, op := range freshOps {
		t.Run(op.name, func(t *testing.T) {
			lnk := &recordingLinker{}
			s, mgr := deployedSession(t, &recordingDeployer{}, lnk)
			evs, _ := follow(t, s)
			lnk.mu.Lock()
			lnk.createErr = errors.New("veth create failed")
			lnk.mu.Unlock()

			if err := op.call(s, "sim1"); err == nil {
				t.Fatalf("%s = nil, want the rewiring error", op.name)
			}
			waitEvent(t, evs, `node "sim1": attach links`)
			if _, ok := mgr.ContainerID("sim1"); !ok {
				t.Fatal("sim1 lost its container, want the container step kept")
			}
		})
	}
}

// TestRestartNodeFailureLeavesTheNodeOff checks a container that does not start again
// leaves its node stopped and off its links, and that a later start wires it back.
func TestRestartNodeFailureLeavesTheNodeOff(t *testing.T) {
	dep, lnk := &recordingDeployer{restartErr: errors.New("daemon busy")}, &recordingLinker{}
	sc := starScenario()
	s, mgr := runningSession(t, sc, dep, lnk)
	if err := s.RestartNode(t.Context(), "left"); !errors.Is(err, dep.restartErr) {
		t.Fatalf("RestartNode = %v, want the restart error", err)
	}
	if got, want := lnk.interfaces(t, mgr, sc.Nodes), starInterfaces("left:eth1", "", "hub:eth1", "no cable"); !maps.Equal(got, want) {
		t.Fatalf("interfaces = %v, want %v", got, want)
	}
	dep.restartErr = nil
	if err := s.RestartNode(t.Context(), "left"); err != nil {
		t.Fatalf("second RestartNode: %v", err)
	}
	if got := lnk.interfaces(t, mgr, sc.Nodes); !maps.Equal(got, starInterfaces()) {
		t.Fatalf("interfaces after the second start = %v", got)
	}
}

// TestResetNodeFailure checks a failed reset leaves the node
// without a container and its neighbour untouched.
func TestResetNodeFailure(t *testing.T) {
	dep := &recordingDeployer{}
	s, mgr := deployedSession(t, dep, &recordingLinker{})
	dep.mu.Lock()
	dep.deployErr = errors.New("daemon unreachable")
	dep.mu.Unlock()

	if err := s.ResetNode(context.Background(), "sim1"); err == nil {
		t.Fatal("ResetNode = nil, want the deploy error")
	}
	if _, ok := mgr.ContainerID("sim1"); ok {
		t.Fatal("sim1 has a container after a failed reset")
	}
	if _, ok := mgr.ContainerID("plc1"); !ok {
		t.Fatal("plc1 lost its container")
	}
	if err := s.RestartNode(t.Context(), "sim1"); !errors.Is(err, ErrNoContainer) {
		t.Fatalf("RestartNode of a node without a container = %v, want ErrNoContainer", err)
	}
	if err := s.StopNode(t.Context(), "sim1"); err != nil {
		t.Fatalf("StopNode of a node without a container = %v, want nothing to stop", err)
	}
}

// TestStartingAVMNodeWaitsForItsGuest checks a restarted and a reset vm node are probed
// until the guest is ready, and a guest that never is fails the operation.
func TestStartingAVMNodeWaitsForItsGuest(t *testing.T) {
	cases := []struct {
		name       string
		readyAfter int
		timeout    time.Duration
		wantErr    bool
	}{
		{"guest ready on the second probe", 2, time.Second, false},
		{"guest never ready", 1 << 30, 20 * time.Millisecond, true},
	}
	for _, op := range freshOps {
		for _, tc := range cases {
			t.Run(op.name+"/"+tc.name, func(t *testing.T) {
				dep := &recordingDeployer{execReadyAfter: tc.readyAfter}
				nodes, links := vmNodeAndLink("workstation")
				nodes = append(nodes, imageNode("plc", schema.Interface{Name: "eth1", Address: "10.10.0.6/24"}))
				s, _ := runningSession(t, &schema.Scenario{Topology: schema.Topology{Nodes: nodes, Links: links}}, dep, &recordingLinker{})
				s.cfg.ReadyTimeout = tc.timeout

				err := op.call(s, "workstation")
				if (err != nil) != tc.wantErr {
					t.Fatalf("%s = %v, want error %v", op.name, err, tc.wantErr)
				}
				if dep.execCalls < 1 {
					t.Fatal("the guest was never probed")
				}
			})
		}
	}
}

// TestStopNodeDisconnectsItsLinks checks a stopped node loses its link once its
// container has stopped, and a restart wires it back once.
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

// TestStopThatFailsChangesNothing checks a node whose container does not stop stays as
// it was, whatever the operation: wired, not restarted and not replaced.
func TestStopThatFailsChangesNothing(t *testing.T) {
	ops := append(slices.Clone(freshOps), nodeOp{"stop", func(s *Session, n string) error { return s.StopNode(context.Background(), n) }})
	for _, op := range ops {
		t.Run(op.name, func(t *testing.T) {
			dep, lnk := &recordingDeployer{stopErr: errors.New("daemon unreachable")}, &recordingLinker{}
			s, _ := deployedSession(t, dep, lnk)
			if err := op.call(s, "sim1"); !errors.Is(err, dep.stopErr) {
				t.Fatalf("%s = %v, want the stop error", op.name, err)
			}
			if created, removed := lnk.snapshot(); len(created) != 1 || len(removed) != 0 {
				t.Fatalf("created/removed = %d/%d, want the link untouched", len(created), len(removed))
			}
			if deployed, removed := dep.snapshot(); len(deployed) != 2 || len(removed) != 0 || len(dep.restarted) != 0 {
				t.Fatalf("deployed %d, removed %v, restarted %v; want the container untouched", len(deployed), removed, dep.restarted)
			}
		})
	}
}
