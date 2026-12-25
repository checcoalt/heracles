package orchestration

import (
	"context"
	"errors"
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"heracles/backend/domain/deployment"
	"heracles/backend/domain/medium"
	"heracles/backend/domain/scenario"
	"heracles/backend/orchestration/session"
	"heracles/backend/schema"
)

// fakePortProbe reports the bindings in taken as in use and fails those in
// failing; probed records every probe as "addr:port/network".
type fakePortProbe struct {
	mu      sync.Mutex
	taken   map[string]bool
	failing map[string]bool
	probed  []string
}

// PortInUse answers from the fake's maps.
func (p *fakePortProbe) PortInUse(_ context.Context, network string, addr netip.AddrPort) (bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	key := addr.String() + "/" + network
	p.probed = append(p.probed, key)
	if p.failing[key] {
		return false, errors.New("probe failed")
	}
	return p.taken[key], nil
}

// probes returns what was probed so far.
func (p *fakePortProbe) probes() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.probed...)
}

// hostPortYAML publishes three host ports from two nodes.
const hostPortYAML = `
signals:
  - id: s
nodes:
  - {name: influx, image: img, published_ports: ["8086:8086/tcp", "8089:8089/udp"]}
  - {name: grafana, image: img, published_ports: ["3000:3000"]}
`

// newPortOrch builds an orchestrator over scenario "demo" (hostPortYAML)
// that publishes on 127.0.0.1 and probes through probe.
func newPortOrch(t *testing.T, probe *fakePortProbe) *Orchestrator {
	t.Helper()
	root := t.TempDir()
	writeScenario(t, root, "demo", hostPortYAML)
	o, _ := newOrchAndLibrary(t, root, &recordingDeployer{})
	o.cfg.Deployment.PublishedPortAddress = netip.MustParseAddr("127.0.0.1")
	o.portProbe = probe
	return o
}

// claimPort records binding (addr:port/proto) of node as held by scenario id.
func claimPort(t *testing.T, o *Orchestrator, id, node, binding string) {
	t.Helper()
	if c := o.claims.Take(id, []medium.Claim{{Node: node, Resource: binding, Exclusive: true}}); c != nil {
		t.Fatalf("claim: %+v", c)
	}
}

// TestCheckScenarioHostPorts reports a port another running scenario holds
// (without probing it), one another program holds, and nothing for a free
// port or a probe that fails.
func TestCheckScenarioHostPorts(t *testing.T) {
	probe := &fakePortProbe{
		taken:   map[string]bool{"127.0.0.1:8089/udp": true},
		failing: map[string]bool{"127.0.0.1:3000/tcp": true},
	}
	o := newPortOrch(t, probe)
	claimPort(t, o, "plant", "historian", "127.0.0.1:8086/tcp")
	problems, err := o.CheckScenario(context.Background(), "demo")
	if err != nil {
		t.Fatalf("CheckScenario: %v", err)
	}
	want := []ScenarioProblem{
		scenario.HostPortTakenProblem("influx", "127.0.0.1:8086/tcp", `scenario "plant"`),
		scenario.HostPortTakenProblem("influx", "127.0.0.1:8089/udp", otherProgram),
	}
	if !reflect.DeepEqual(problems, want) {
		t.Fatalf("problems = %+v\nwant %+v", problems, want)
	}
	if got := probe.probes(); !reflect.DeepEqual(got, []string{"127.0.0.1:8089/udp", "127.0.0.1:3000/tcp"}) {
		t.Errorf("probed %v", got)
	}
}

// TestCheckScenarioOwnPortsNotTaken checks a running scenario's own claim
// is neither reported nor probed: its containers hold those ports.
func TestCheckScenarioOwnPortsNotTaken(t *testing.T) {
	probe := &fakePortProbe{taken: map[string]bool{"127.0.0.1:8086/tcp": true}}
	o := newPortOrch(t, probe)
	claimPort(t, o, "demo", "influx", "127.0.0.1:8086/tcp")
	problems, err := o.CheckScenario(context.Background(), "demo")
	if err != nil || len(problems) != 0 {
		t.Fatalf("CheckScenario = %+v, %v; want no problem", problems, err)
	}
	for _, p := range probe.probes() {
		if p == "127.0.0.1:8086/tcp" {
			t.Error("the scenario's own port was probed")
		}
	}
}

// TestCheckScenarioProbeCancelled fails the check when the probe fails
// because ctx ended.
func TestCheckScenarioProbeCancelled(t *testing.T) {
	o := newPortOrch(t, &fakePortProbe{failing: map[string]bool{"127.0.0.1:8086/tcp": true}})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	influx := []schema.Node{{Name: "influx", PublishedPorts: []schema.PublishedPort{{HostPort: 8086, ContainerPort: 8086, Proto: schema.PortTCP}}}}
	if _, err := o.portProblems(ctx, deployment.HostBindings(influx, netip.MustParseAddr("127.0.0.1"))); !errors.Is(err, context.Canceled) {
		t.Fatalf("portProblems = %v, want context.Canceled", err)
	}
}

// TestDeployRefusesTakenHostPort refuses the deploy with ErrNotDeployable,
// naming the port and its holder, and leaves nothing claimed.
func TestDeployRefusesTakenHostPort(t *testing.T) {
	o := newPortOrch(t, &fakePortProbe{taken: map[string]bool{"127.0.0.1:3000/tcp": true}})
	err := failedDeploy(t, o)
	if !errors.Is(err, ErrNotDeployable) || !strings.Contains(err.Error(), "127.0.0.1:3000/tcp") || !strings.Contains(err.Error(), otherProgram) {
		t.Fatalf("Deploy = %v, want ErrNotDeployable naming 127.0.0.1:3000/tcp", err)
	}
	if o.claims.Held("127.0.0.1:8086/tcp") {
		t.Error("a refused deploy left a port claimed")
	}
}

// TestDeployClaimsHostPortsUntilTeardown holds the scenario's ports while it
// runs, refuses another scenario's claim on them, and frees them at
// teardown so a redeploy of the same scenario passes.
func TestDeployClaimsHostPortsUntilTeardown(t *testing.T) {
	o := newPortOrch(t, &fakePortProbe{})
	ctx := context.Background()
	if _, err := o.Deploy(ctx, "demo", revisionFor(o, "demo"), false); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	waitOrchPhase(t, o, session.PhaseRunning)
	writeScenario(t, o.cfg.Paths.ScenariosDir, "plant", `nodes: [{name: historian, image: img, published_ports: ["8086:80"]}]`)
	other, err := o.Deploy(ctx, "plant", revisionFor(o, "plant"), false)
	if err != nil {
		t.Fatalf("Deploy(plant) = %v", err)
	}
	messages(t, other.Events, 0)
	if err := other.Err(); !errors.Is(err, ErrNotDeployable) || !strings.Contains(err.Error(), `already taken by scenario "demo"`) {
		t.Fatalf("the deploy that needs a held port ended with %v, want it refused, naming the holder", err)
	}
	if err := destroy(ctx, o); err != nil {
		t.Fatalf("Destroy: %v", err)
	}
	if o.claims.Held("127.0.0.1:8086/tcp") {
		t.Fatal("teardown left the port claimed")
	}
	if _, err := o.Deploy(ctx, "demo", revisionFor(o, "demo"), false); err != nil {
		t.Fatalf("redeploy: %v", err)
	}
	waitOrchPhase(t, o, session.PhaseRunning)
	if err := destroy(ctx, o); err != nil {
		t.Fatalf("Destroy: %v", err)
	}
}

// TestOneDeviceHasOneHolder checks a serial device is refused to a second scenario
// that knows it by another name, and free again once the first has stopped.
func TestOneDeviceHasOneHolder(t *testing.T) {
	root := t.TempDir()
	const plant = "nodes: [{name: tank, runtime: plant, plant: {device: %s, sensors: [level], step: 50ms}}]\nsignals: [{id: level}]\n"
	writeScenario(t, root, "demo", strings.Replace(plant, "%s", "mcu", 1))
	writeScenario(t, root, "other", strings.Replace(plant, "%s", "board", 1))
	o, _ := newOrchAndLibrary(t, root, &recordingDeployer{})
	o.cfg.Hardware.Devices = map[string]string{"mcu": "/dev/ttyACM0", "board": "/dev/ttyACM0"}
	sc, err := o.sources.Repo().Load(t.Context(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	plan, _ := o.planHost(sc)
	o.claims.Take("demo", plan.claims)
	taken := func() bool {
		problems, err := o.CheckScenario(t.Context(), "other")
		if err != nil {
			t.Fatal(err)
		}
		return slices.ContainsFunc(problems, func(p ScenarioProblem) bool {
			return p.Code == scenario.CodeHardwareTaken && strings.Contains(p.Message, `scenario "demo" already holds device /dev/ttyACM0`)
		})
	}
	if !taken() {
		t.Error("a device in use under another name is not a problem")
	}
	o.claims.Release("demo")
	if taken() {
		t.Error("a device given back is still a problem")
	}
}
