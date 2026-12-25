package orchestration

import (
	"context"
	"errors"
	"net/netip"
	"reflect"
	"strings"
	"sync"
	"testing"

	"heracles/backend/domain/deployment"
	"heracles/backend/domain/scenario"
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
id: demo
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

// claimFor records binding (addr:port/proto) of node as held by scenario.
func claimFor(t *testing.T, o *Orchestrator, scenarioID, node, addr string, port uint16, proto schema.PortProto) {
	t.Helper()
	b := deployment.NodeBinding{Node: node, HostBinding: deployment.HostBinding{Addr: netip.MustParseAddr(addr), Port: port, Proto: proto}}
	if c := o.portClaims.Claim(scenarioID, []deployment.NodeBinding{b}); c != nil {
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
	// The other scenario binds the wildcard, which covers 127.0.0.1
	claimFor(t, o, "plant", "historian", "0.0.0.0", 8086, schema.PortTCP)
	problems, err := o.CheckScenario(context.Background(), "demo")
	if err != nil {
		t.Fatalf("CheckScenario: %v", err)
	}
	want := []ScenarioProblem{
		scenario.HostPortTakenProblem("influx", "127.0.0.1:8086/tcp", `scenario "plant", node "historian"`),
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
	claimFor(t, o, "demo", "influx", "127.0.0.1", 8086, schema.PortTCP)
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
	if _, err := o.hostPortProblems(ctx, "demo", []schema.Node{{Name: "influx", PublishedPorts: []schema.PublishedPort{{HostPort: 8086, ContainerPort: 8086, Proto: schema.PortTCP}}}}); !errors.Is(err, context.Canceled) {
		t.Fatalf("hostPortProblems = %v, want context.Canceled", err)
	}
}

// TestDeployRefusesTakenHostPort refuses the deploy with ErrNotDeployable,
// naming the port and its holder, before anything is registered or claimed.
func TestDeployRefusesTakenHostPort(t *testing.T) {
	o := newPortOrch(t, &fakePortProbe{taken: map[string]bool{"127.0.0.1:3000/tcp": true}})
	_, err := o.Deploy(context.Background(), "demo", revisionFor(o, "demo"), false)
	if !errors.Is(err, ErrNotDeployable) || !strings.Contains(err.Error(), "127.0.0.1:3000/tcp") || !strings.Contains(err.Error(), otherProgram) {
		t.Fatalf("Deploy = %v, want ErrNotDeployable naming 127.0.0.1:3000/tcp", err)
	}
	if o.registry.IsRunning("demo") {
		t.Error("a refused deploy left the scenario registered")
	}
	if _, held := o.portClaims.Holder(deployment.HostBinding{Addr: netip.MustParseAddr("127.0.0.1"), Port: 8086, Proto: schema.PortTCP}); held {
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
	waitOrchPhase(t, o, "running")
	influx := deployment.HostBinding{Addr: netip.MustParseAddr("127.0.0.1"), Port: 8086, Proto: schema.PortTCP}
	if h, ok := o.portClaims.Holder(influx); !ok || h.Scenario != "demo" {
		t.Fatalf("Holder = %+v, %v; want scenario demo", h, ok)
	}
	err := o.claimHostPorts("plant", &schema.Scenario{Topology: schema.Topology{Nodes: []schema.Node{{Name: "historian", PublishedPorts: []schema.PublishedPort{{HostPort: 8086, ContainerPort: 80, Proto: schema.PortTCP}}}}}})
	if !errors.Is(err, ErrNotDeployable) || !strings.Contains(err.Error(), `scenario "demo", node "influx"`) {
		t.Fatalf("claim of a held port = %v", err)
	}
	if err := destroy(ctx, o); err != nil {
		t.Fatalf("Destroy: %v", err)
	}
	if _, ok := o.portClaims.Holder(influx); ok {
		t.Fatal("teardown left the port claimed")
	}
	if _, err := o.Deploy(ctx, "demo", revisionFor(o, "demo"), false); err != nil {
		t.Fatalf("redeploy: %v", err)
	}
	waitOrchPhase(t, o, "running")
	if err := destroy(ctx, o); err != nil {
		t.Fatalf("Destroy: %v", err)
	}
}
