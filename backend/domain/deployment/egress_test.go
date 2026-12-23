package deployment

import (
	"context"
	"errors"
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"heracles/backend/adapters/docker"
	"heracles/backend/adapters/nftables"
	"heracles/backend/schema"
)

// fakeEgressRules records ApplyScenarioRules/Teardown calls instead of
// touching a live nftables ruleset, so Manager's rule-application wiring can
// be tested without root or a Docker daemon.
type fakeEgressRules struct {
	// mu guards isolatedSubnets: nodes start together.
	mu                sync.Mutex
	appliedScenarioID string
	appliedNetwork    nftables.ScenarioNetwork
	appliedNodes      []nftables.NodeEgress
	applyCalls        int
	teardownScenarios []string
	isolatedSubnets   []string
	// applyErrOn fails the given 1-based ApplyScenarioRules call; 0 never fails
	applyErrOn  int
	onApply     func()
	teardownErr bool
	isolateErr  bool
	// vethErr fails HostVeth; otherwise it returns "veth-<ip>".
	vethErr   bool
	vethNetns []string
}

// HostVeth returns a deterministic synthetic veth name per ip, so rule
// assertions stay stable without a live namespace.
func (f *fakeEgressRules) HostVeth(_ context.Context, netnsPath string, ip netip.Addr) (string, error) {
	if f.vethErr {
		return "", errors.New("host veth failed")
	}
	f.vethNetns = append(f.vethNetns, netnsPath)
	return "veth-" + ip.String(), nil
}

func (f *fakeEgressRules) IsolateBridgePorts(_ context.Context, subnetCIDR string) error {
	if f.isolateErr {
		return errors.New("isolate ports failed")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.isolatedSubnets = append(f.isolatedSubnets, subnetCIDR)
	return nil
}

// ApplyScenarioRules records the last call's arguments.
func (f *fakeEgressRules) ApplyScenarioRules(_ context.Context, scenarioID string, network nftables.ScenarioNetwork, nodes []nftables.NodeEgress) error {
	f.applyCalls++
	if f.onApply != nil {
		f.onApply()
	}
	if f.applyCalls == f.applyErrOn {
		return errors.New("apply rules failed")
	}
	f.appliedScenarioID = scenarioID
	f.appliedNetwork = network
	f.appliedNodes = nodes
	return nil
}

// egressRule builds the NodeEgress the deployment layer should produce.
func egressRule(t *testing.T, mode nftables.EgressMode, allow, host []string) nftables.NodeEgress {
	t.Helper()
	const ip = "10.0.0.1"
	parse := func(entries []string) []nftables.Destination {
		var out []nftables.Destination
		for _, e := range entries {
			d, err := nftables.ParseDestination(e)
			if err != nil {
				t.Fatalf("ParseDestination(%q): %v", e, err)
			}
			out = append(out, d)
		}
		return out
	}
	rule := nftables.NodeEgress{IP: netip.MustParseAddr(ip), Mode: mode, Allow: parse(allow), HostAccess: parse(host)}
	// A granted node carries the veth the fake resolver returns for its IP.
	if mode != nftables.EgressNone {
		rule.Veth = "veth-" + ip
	}
	return rule
}

func (f *fakeEgressRules) Teardown(_ context.Context, scenarioID string) error {
	f.teardownScenarios = append(f.teardownScenarios, scenarioID)
	if f.teardownErr {
		return errors.New("teardown rules failed")
	}
	return nil
}

// TestDeploySetsNetworkNameOnEverySpec checks every node's spec attaches to
// the scenario's dedicated network, never left at the daemon default.
func TestDeploySetsNetworkNameOnEverySpec(t *testing.T) {
	f := &fakeDeployer{}
	m := testManager(f)
	if err := m.Deploy(context.Background(), sampleNodes, nil, nil, Layout{}, nil); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	want := "heracles-" + testHomeID + "-" + testScenarioID + "-net"
	for _, spec := range f.deployed {
		if spec.NetworkName != want {
			t.Errorf("node %q NetworkName = %q, want %q", spec.Name, spec.NetworkName, want)
		}
	}
}

// TestDeployEnsureNetworkFailure checks a network that cannot be created
// fails Deploy before any container is started.
func TestDeployEnsureNetworkFailure(t *testing.T) {
	f := &fakeDeployer{ensureNetworkErr: true}
	m := testManager(f)
	if err := m.Deploy(context.Background(), sampleNodes, nil, nil, Layout{}, nil); err == nil {
		t.Fatal("expected an error when EnsureNetwork fails")
	}
	if len(f.deployed) != 0 {
		t.Fatalf("deployed = %v, want none", f.deployed)
	}
}

// TestDeployAppliesEgressRulesWithNodeIPs checks Deploy resolves every
// node's address (via Inspect, once the container is running) and its
// authored Egress into the rule set an EgressRules implementation receives:
// a node with no Egress authored gets "none", one with an authored mode
// carries its Allow entries through, each hostname rewritten onto the
// address this deploy pinned for it.
func TestDeployAppliesEgressRulesWithNodeIPs(t *testing.T) {
	nodes := []schema.Node{
		{Name: "plc1", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "img1"}},
		{Name: "gw1", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "img2"},
			Egress: &schema.Egress{Mode: schema.EgressAllowlist, Allow: []string{"api.example.com:443"}}},
	}
	dep := &fakeDeployer{}
	egress := &fakeEgressRules{}
	cfg := testManagerConfig()
	cfg.Egress = egress
	cfg.Resolver = &fakeResolver{answers: []string{"203.0.113.7"}}
	m := NewManager(dep, testScenarioID, cfg)
	if err := m.Deploy(context.Background(), nodes, nil, nil, Layout{}, nil); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	if egress.appliedScenarioID != testScenarioID {
		t.Errorf("appliedScenarioID = %q, want %q", egress.appliedScenarioID, testScenarioID)
	}
	wantNet := nftables.ScenarioNetwork{Subnet: netip.MustParsePrefix("172.30.0.0/16"), Bridge: "br-net-id"}
	if egress.appliedNetwork != wantNet {
		t.Errorf("appliedNetwork = %+v, want the fake deployer's subnet and bridge %+v", egress.appliedNetwork, wantNet)
	}
	want := []nftables.NodeEgress{
		egressRule(t, nftables.EgressNone, nil, nil),
		egressRule(t, nftables.EgressAllowlist, []string{"203.0.113.7:443"}, nil),
	}
	if !reflect.DeepEqual(egress.appliedNodes, want) {
		t.Fatalf("appliedNodes = %+v, want %+v", egress.appliedNodes, want)
	}
}

// TestDeployRetriesInspectUntilAddressAppears checks a node whose address is
// not yet visible on the first few Inspect calls after it started -- the
// "Docker hasn't caught up yet" race waitForAddress exists for -- still
// deploys successfully once NetworkAttachInterval/Timeout give it room to
// retry, instead of failing on the first empty-IP read.
func TestDeployRetriesInspectUntilAddressAppears(t *testing.T) {
	dep := &fakeDeployer{inspectNoIPCalls: 2}
	egress := &fakeEgressRules{}
	cfg := testManagerConfig()
	cfg.Egress = egress
	cfg.NetworkAttachTimeout = time.Second
	cfg.NetworkAttachInterval = time.Millisecond
	m := NewManager(dep, testScenarioID, cfg)
	if err := m.Deploy(context.Background(), sampleNodes, nil, nil, Layout{}, nil); err != nil {
		t.Fatalf("Deploy() = %v, want it to succeed once Inspect eventually reports an address", err)
	}
	if dep.inspectCalls < 2 {
		t.Fatalf("inspectCalls = %d, want at least the 2 scripted empty reads", dep.inspectCalls)
	}
}

// TestDeployGivesUpWaitingForAddressAfterTimeout checks a node whose address
// never appears still fails Deploy -- waitForAddress is a bounded retry, not
// an unconditional one -- and that the failure rolls the deploy back like
// any other egress-application error.
func TestDeployGivesUpWaitingForAddressAfterTimeout(t *testing.T) {
	dep := &fakeDeployer{inspectNoIP: true}
	egress := &fakeEgressRules{}
	cfg := testManagerConfig()
	cfg.Egress = egress
	cfg.NetworkAttachTimeout = 20 * time.Millisecond
	cfg.NetworkAttachInterval = 5 * time.Millisecond
	m := NewManager(dep, testScenarioID, cfg)
	err := m.Deploy(context.Background(), sampleNodes, nil, nil, Layout{}, nil)
	if err == nil {
		t.Fatal("expected an error once NetworkAttachTimeout elapses without an address")
	}
	if !strings.Contains(err.Error(), "no address on network") {
		t.Fatalf("error = %v, want it to name the no-address condition", err)
	}
	if len(m.containerIDs()) != 0 {
		t.Fatalf("ids = %v, want none after rollback", m.containerIDs())
	}
}

// TestDeployReportsExitedContainer checks a node whose container exited
// before it got an address fails the deploy at once -- not after the attach
// timeout -- with the node, the exit code and the runner's own last log
// lines, instead of a bare "no address on network".
func TestDeployReportsExitedContainer(t *testing.T) {
	code := 1
	dep := &fakeDeployer{inspectExit: &code, logsOut: "PermissionError: [Errno 13] Permission denied: '/dev/heracles-hil'"}
	cfg := testManagerConfig()
	cfg.Egress = &fakeEgressRules{}
	cfg.NetworkAttachTimeout = time.Hour
	cfg.NetworkAttachInterval = time.Hour
	m := NewManager(dep, testScenarioID, cfg)

	start := time.Now()
	err := m.Deploy(t.Context(), sampleNodes, nil, nil, Layout{}, nil)
	if err == nil {
		t.Fatal("Deploy succeeded with an exited node container")
	}
	if time.Since(start) > time.Minute {
		t.Fatalf("Deploy waited out the attach timeout for a container that had exited")
	}
	for _, want := range []string{`node "` + sampleNodes[0].Name + `"`, "exited with code 1", "Permission denied", m.networkName()} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %v, want it to contain %q", err, want)
		}
	}
	if len(m.containerIDs()) != 0 {
		t.Fatalf("ids = %v, want none after rollback", m.containerIDs())
	}
}

// TestWaitForAddressQuotesALogThatIsNotUTF8 checks the error quoting an
// exited container's log is text a message can carry.
func TestWaitForAddressQuotesALogThatIsNotUTF8(t *testing.T) {
	code := 1
	cfg := testManagerConfig()
	cfg.FailureLogLines = 5
	m := NewManager(&fakeDeployer{inspectExit: &code, logsOut: "citt\xe0 missing\n"}, testScenarioID, cfg)
	_, err := m.waitForAddress(t.Context(), "abc")
	if err == nil || !strings.HasSuffix(err.Error(), "container logs:\ncitt\uFFFD missing") {
		t.Fatalf("waitForAddress = %q", err)
	}
}

// TestWaitForAddressExitedWithoutLogs checks an exited container with no log
// to quote (log quoting disabled) still reports its exit, without a dangling
// log header.
func TestWaitForAddressExitedWithoutLogs(t *testing.T) {
	code := 137
	cfg := testManagerConfig()
	cfg.FailureLogLines = 0
	m := NewManager(&fakeDeployer{inspectExit: &code}, testScenarioID, cfg)
	state, err := m.waitForAddress(t.Context(), "abc")
	if err == nil || !strings.Contains(err.Error(), "container abc exited with code 137") {
		t.Fatalf("waitForAddress = %v, want the exit reported", err)
	}
	if strings.Contains(err.Error(), "container logs") {
		t.Fatalf("error = %v, want no log section when nothing is quoted", err)
	}
	if state.ExitCode != 137 {
		t.Fatalf("state = %+v, want the inspected state returned", state)
	}
}

// TestDeployNoEgressSkipsRuleApplication checks a Manager built with no
// EgressRules (the default -- ManagerConfig.Egress left nil) deploys
// normally without ever touching one, the same as before Egress existed.
func TestDeployNoEgressSkipsRuleApplication(t *testing.T) {
	f := &fakeDeployer{}
	m := testManager(f)
	if err := m.Deploy(context.Background(), sampleNodes, nil, nil, Layout{}, nil); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	if m.cfg.Egress != nil {
		t.Fatal("m.cfg.Egress should be nil for testManagerConfig()")
	}
}

// TestDeployEgressFailureRollsBack checks a failure applying egress rules
// tears down the containers already started, the same as a mid-sequence
// container-start failure does.
func TestDeployEgressFailureRollsBack(t *testing.T) {
	dep := &fakeDeployer{}
	egress := &fakeEgressRules{applyErrOn: 2}
	cfg := testManagerConfig()
	cfg.Egress = egress
	m := NewManager(dep, testScenarioID, cfg)
	if err := m.Deploy(context.Background(), sampleNodes, nil, nil, Layout{}, nil); err == nil {
		t.Fatal("expected an error when ApplyScenarioRules fails")
	}
	if len(m.containerIDs()) != 0 {
		t.Fatalf("ids = %v, want none after rollback", m.containerIDs())
	}
	if len(dep.removed) != len(sampleNodes) {
		t.Fatalf("removed = %v, want every started container rolled back", dep.removed)
	}
}

// TestDeployBoundaryFailureStartsNothing checks a boundary that cannot be
// installed fails Deploy before any container starts and removes the network.
func TestDeployBoundaryFailureStartsNothing(t *testing.T) {
	dep := &fakeDeployer{}
	cfg := testManagerConfig()
	cfg.Egress = &fakeEgressRules{applyErrOn: 1}
	m := NewManager(dep, testScenarioID, cfg)
	err := m.Deploy(context.Background(), sampleNodes, nil, nil, Layout{}, nil)
	if err == nil || !strings.Contains(err.Error(), "apply egress boundary") {
		t.Fatalf("Deploy() = %v, want a boundary error", err)
	}
	if len(dep.deployed) != 0 || len(dep.removedNetworks) != 1 {
		t.Fatalf("deployed %d, removed networks %v: want no container and the network removed", len(dep.deployed), dep.removedNetworks)
	}
}

// TestTeardownCallsEgressTeardownAndRemovesNetwork checks Teardown tears
// down the scenario's firewall rules and its dedicated network, in addition
// to its containers.
func TestTeardownCallsEgressTeardownAndRemovesNetwork(t *testing.T) {
	dep := &fakeDeployer{}
	egress := &fakeEgressRules{}
	cfg := testManagerConfig()
	cfg.Egress = egress
	m := NewManager(dep, testScenarioID, cfg)
	if err := m.Deploy(context.Background(), sampleNodes, nil, nil, Layout{}, nil); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	// The network is created as this scenario's, so the inventory can name it
	if dep.networkLabels[docker.ScenarioLabel] != testScenarioID {
		t.Fatalf("network labelled %v, want scenario %q", dep.networkLabels, testScenarioID)
	}
	if err := m.Teardown(context.Background()); err != nil {
		t.Fatalf("Teardown() = %v", err)
	}
	if len(egress.teardownScenarios) != 1 || egress.teardownScenarios[0] != testScenarioID {
		t.Fatalf("teardownScenarios = %v, want [%q]", egress.teardownScenarios, testScenarioID)
	}
	if m.networkID != "" || m.networkSubnet != "" {
		t.Fatalf("network state = %q/%q, want cleared after Teardown", m.networkID, m.networkSubnet)
	}
	if len(dep.removedNetworks) != 1 || dep.removedNetworks[0] != "net-id" {
		t.Fatalf("removedNetworks = %v, want [\"net-id\"]", dep.removedNetworks)
	}
}

// TestTeardownKeepsSurvivorsConfined checks a container that cannot be
// removed stays owned with its boundary and network, and a later Teardown
// retries it and then releases them.
func TestTeardownKeepsSurvivorsConfined(t *testing.T) {
	dep := &fakeDeployer{}
	egress := &fakeEgressRules{}
	cfg := testManagerConfig()
	cfg.Egress = egress
	m := NewManager(dep, testScenarioID, cfg)
	if err := m.Deploy(context.Background(), sampleNodes, nil, nil, Layout{}, nil); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}

	// First attempt: every remove fails, nothing confining them is released
	dep.removeErr = true
	if err := m.Teardown(context.Background()); err == nil {
		t.Fatal("Teardown() = nil, want the remove error")
	}
	if got := m.containerIDs(); len(got) != len(sampleNodes) {
		t.Fatalf("containerIDs() = %v, want every survivor still owned", got)
	}
	if len(egress.teardownScenarios) != 0 || len(dep.removedNetworks) != 0 {
		t.Fatalf("boundary/network released with survivors: %v %v", egress.teardownScenarios, dep.removedNetworks)
	}

	// Retry: the survivors go, then their boundary and network
	dep.removeErr = false
	if err := m.Teardown(context.Background()); err != nil {
		t.Fatalf("retried Teardown() = %v", err)
	}
	if len(m.containerIDs()) != 0 || len(egress.teardownScenarios) != 1 || len(dep.removedNetworks) != 1 {
		t.Fatalf("after retry: ids %v, teardowns %v, networks %v", m.containerIDs(), egress.teardownScenarios, dep.removedNetworks)
	}
}

// hangingStopDeployer is a fakeDeployer whose Stop blocks until its context
// ends, like a wedged daemon call.
type hangingStopDeployer struct {
	*fakeDeployer
}

// Stop waits for ctx to end and returns its error.
func (h hangingStopDeployer) Stop(ctx context.Context, _ string) error {
	<-ctx.Done()
	return ctx.Err()
}

// TestTeardownBoundsEachCall checks a wedged Stop is cut off by the cleanup
// timeout and the forced remove still runs.
func TestTeardownBoundsEachCall(t *testing.T) {
	dep := &fakeDeployer{}
	cfg := testManagerConfig()
	cfg.CleanupTimeout = 10 * time.Millisecond
	m := NewManager(hangingStopDeployer{dep}, testScenarioID, cfg)
	if err := m.Deploy(context.Background(), sampleNodes, nil, nil, Layout{}, nil); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	err := m.Teardown(context.Background())
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Teardown() = %v, want the stop deadline", err)
	}
	if len(dep.removed) != len(sampleNodes) || len(m.containerIDs()) != 0 {
		t.Fatalf("removed %v, still owned %v", dep.removed, m.containerIDs())
	}
}

// TestDeployInstallsBoundaryBeforeAnyNode checks Deploy replaces the
// scenario's rules with the bare subnet boundary before the first container
// starts, then with every node's grant: no node runs unfiltered, and a crashed
// run's rules are replaced without a separate teardown.
func TestDeployInstallsBoundaryBeforeAnyNode(t *testing.T) {
	dep := &fakeDeployer{}
	egress := &fakeEgressRules{}
	var deployedAtApply []int
	egress.onApply = func() { deployedAtApply = append(deployedAtApply, len(dep.deployed)) }
	cfg := testManagerConfig()
	cfg.Egress = egress
	m := NewManager(dep, testScenarioID, cfg)
	if err := m.Deploy(context.Background(), sampleNodes, nil, nil, Layout{}, nil); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	if !reflect.DeepEqual(deployedAtApply, []int{0, len(sampleNodes)}) {
		t.Fatalf("containers started at each apply = %v, want [0 %d]", deployedAtApply, len(sampleNodes))
	}
	if len(egress.teardownScenarios) != 0 {
		t.Fatalf("teardownScenarios = %v, want none: the apply replaces", egress.teardownScenarios)
	}
}

// TestRedeployNodeRefreshesEgressRules checks RedeployNode rebuilds every
// node's rule, since the new container may get a new IP, in one replacing
// apply with no teardown gap.
func TestRedeployNodeRefreshesEgressRules(t *testing.T) {
	dep := &fakeDeployer{}
	egress := &fakeEgressRules{}
	cfg := testManagerConfig()
	cfg.Egress = egress
	m := NewManager(dep, testScenarioID, cfg)
	if err := m.Deploy(context.Background(), sampleNodes, nil, nil, Layout{}, nil); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	appliesAfterDeploy := egress.applyCalls

	if _, err := m.RedeployNode(context.Background(), sampleNodes[1], sampleNodes, nil, nil, Layout{}); err != nil {
		t.Fatalf("RedeployNode() = %v", err)
	}
	if egress.applyCalls != appliesAfterDeploy+1 || len(egress.teardownScenarios) != 0 {
		t.Fatalf("applies = %d, teardowns = %v: want one replacing apply and no teardown", egress.applyCalls-appliesAfterDeploy, egress.teardownScenarios)
	}
	if len(egress.appliedNodes) != len(sampleNodes) {
		t.Fatalf("appliedNodes = %v, want a rule considered for every current node, not just the redeployed one", egress.appliedNodes)
	}
}

// isolatingManager deploys sampleNodes through a Manager wired with egress.
func isolatingManager(t *testing.T, dep *fakeDeployer, egress *fakeEgressRules) *Manager {
	t.Helper()
	cfg := testManagerConfig()
	cfg.Egress = egress
	m := NewManager(dep, testScenarioID, cfg)
	if err := m.Deploy(context.Background(), sampleNodes, nil, nil, Layout{}, nil); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	return m
}

// TestDeployIsolatesManagementAfterEveryNode checks the management bridge's
// ports are isolated as each node starts, on the scenario's own subnet, so a
// node already running never reaches one still being deployed.
func TestDeployIsolatesManagementAfterEveryNode(t *testing.T) {
	egress := &fakeEgressRules{}
	isolatingManager(t, &fakeDeployer{}, egress)
	want := []string{"172.30.0.0/16", "172.30.0.0/16"}
	if !reflect.DeepEqual(egress.isolatedSubnets, want) {
		t.Fatalf("isolatedSubnets = %v, want %v", egress.isolatedSubnets, want)
	}
}

// TestDeployIsolationFailureRollsBack checks a management port that cannot
// be isolated fails the deploy and removes the container already started:
// a node left reachable over the management network must not run.
func TestDeployIsolationFailureRollsBack(t *testing.T) {
	dep := &fakeDeployer{}
	cfg := testManagerConfig()
	cfg.Egress = &fakeEgressRules{isolateErr: true}
	m := NewManager(dep, testScenarioID, cfg)
	err := m.Deploy(context.Background(), sampleNodes, nil, nil, Layout{}, nil)
	if err == nil || !strings.Contains(err.Error(), "isolate management network") {
		t.Fatalf("Deploy() = %v, want an isolation error", err)
	}
	slices.Sort(dep.removed)
	if len(dep.removed) == 0 || !slices.Equal(dep.removed, dep.deployedIDs()) {
		t.Fatalf("deployed %v, removed %v: want every started container rolled back", dep.deployedIDs(), dep.removed)
	}
}

// TestRedeployNodeReisolatesManagement checks a rebuilt container's new
// management port is isolated like the others.
func TestRedeployNodeReisolatesManagement(t *testing.T) {
	egress := &fakeEgressRules{}
	m := isolatingManager(t, &fakeDeployer{}, egress)
	before := len(egress.isolatedSubnets)
	if _, err := m.RedeployNode(context.Background(), sampleNodes[1], sampleNodes, nil, nil, Layout{}); err != nil {
		t.Fatalf("RedeployNode() = %v", err)
	}
	if len(egress.isolatedSubnets) != before+1 {
		t.Fatalf("isolatedSubnets = %v, want one more call after RedeployNode", egress.isolatedSubnets)
	}
}

// TestRedeployNodeIsolationFailure checks RedeployNode reports a port it
// could not isolate, together with the new container's id.
func TestRedeployNodeIsolationFailure(t *testing.T) {
	egress := &fakeEgressRules{}
	m := isolatingManager(t, &fakeDeployer{}, egress)
	egress.isolateErr = true
	id, err := m.RedeployNode(context.Background(), sampleNodes[1], sampleNodes, nil, nil, Layout{})
	if err == nil || id == "" {
		t.Fatalf("RedeployNode() = (%q, %v), want the new id and an isolation error", id, err)
	}
}

// TestRestartReisolatesManagement checks a restart isolates the restarted
// container's new management port.
func TestRestartReisolatesManagement(t *testing.T) {
	dep := &fakeDeployer{}
	egress := &fakeEgressRules{}
	m := isolatingManager(t, dep, egress)
	before := len(egress.isolatedSubnets)
	if _, err := m.Restart(context.Background(), sampleNodes[0].Name, sampleNodes); err != nil {
		t.Fatalf("Restart() = %v", err)
	}
	if got := len(egress.isolatedSubnets) - before; got != 1 {
		t.Fatalf("isolations after a restart = %d, want 1", got)
	}
}

// TestPauseAndResumeLeaveTheBoundary checks a pause and a resume keep every
// container's management port and rules: nothing is isolated or rewritten.
func TestPauseAndResumeLeaveTheBoundary(t *testing.T) {
	egress := &fakeEgressRules{}
	m := isolatingManager(t, &fakeDeployer{}, egress)
	isolated, applied := len(egress.isolatedSubnets), egress.applyCalls
	if err := m.PauseAll(context.Background(), nil); err != nil {
		t.Fatalf("PauseAll() = %v", err)
	}
	if err := m.ResumeAll(context.Background(), nil); err != nil {
		t.Fatalf("ResumeAll() = %v", err)
	}
	if len(egress.isolatedSubnets) != isolated || egress.applyCalls != applied {
		t.Fatalf("isolations %d->%d, rule batches %d->%d; want none", isolated, len(egress.isolatedSubnets), applied, egress.applyCalls)
	}
}

// TestRestartFailures checks Restart reports a failed restart without
// isolating anything, and a restarted container it could not isolate.
func TestRestartFailures(t *testing.T) {
	dep := &fakeDeployer{}
	egress := &fakeEgressRules{}
	m := isolatingManager(t, dep, egress)
	before := len(egress.isolatedSubnets)

	if started, err := m.Restart(context.Background(), "ghost", sampleNodes); err == nil || started {
		t.Fatalf("Restart(ghost) = %v, %v, want an error", started, err)
	}
	dep.restartErr = true
	if started, err := m.Restart(context.Background(), sampleNodes[0].Name, sampleNodes); err == nil || started || !strings.Contains(err.Error(), "restart container") {
		t.Fatalf("Restart() = %v, %v, want a restart error and nothing started", started, err)
	}
	if len(egress.isolatedSubnets) != before {
		t.Fatalf("isolatedSubnets = %v, want no isolation after a failed restart", egress.isolatedSubnets)
	}

	dep.restartErr = false
	egress.isolateErr = true
	if started, err := m.Restart(context.Background(), sampleNodes[0].Name, sampleNodes); err == nil || !started || !strings.Contains(err.Error(), "isolate management network") {
		t.Fatalf("Restart() = %v, %v, want a started container and an isolation error", started, err)
	}
}

// TestRestartRefreshesEgressRules checks a restart, alone or through
// ResumeAll, rewrites the egress rules once, resolving a granted node's veth
// again: Docker gives the restarted container a new one, and a rule still
// anchored to the old veth drops the node's own traffic as spoofed.
func TestRestartRefreshesEgressRules(t *testing.T) {
	nodes := []schema.Node{
		sampleNodes[0],
		{Name: "agent", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "img3"}, Egress: &schema.Egress{Mode: schema.EgressInternet}},
	}
	egress := &fakeEgressRules{}
	m := NewManager(&fakeDeployer{}, testScenarioID, func() ManagerConfig { c := testManagerConfig(); c.Egress = egress; return c }())
	if err := m.Deploy(context.Background(), nodes, nil, nil, Layout{}, nil); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	calls, resolved := egress.applyCalls, len(egress.vethNetns)
	if _, err := m.Restart(context.Background(), nodes[1].Name, nodes); err != nil {
		t.Fatalf("Restart() = %v", err)
	}
	if egress.applyCalls != calls+1 || len(egress.vethNetns) != resolved+1 {
		t.Fatalf("after Restart: applyCalls %d->%d, veth lookups %d->%d; want one more of each", calls, egress.applyCalls, resolved, len(egress.vethNetns))
	}
	if got := egress.appliedNodes; len(got) != 2 || got[1].Veth == "" {
		t.Fatalf("appliedNodes = %+v, want both nodes with the agent's veth resolved", got)
	}
}

// TestRestartEgressFailure checks Restart reports rules it could not
// rewrite after an otherwise successful restart.
func TestRestartEgressFailure(t *testing.T) {
	egress := &fakeEgressRules{}
	m := isolatingManager(t, &fakeDeployer{}, egress)
	egress.applyErrOn = egress.applyCalls + 1
	if started, err := m.Restart(context.Background(), sampleNodes[0].Name, sampleNodes); err == nil || !started || !strings.Contains(err.Error(), "refresh egress rules") {
		t.Fatalf("Restart() = %v, %v, want a started container and a refresh error", started, err)
	}
}

// TestBridgeOf follows Docker's bridge naming and leaves an unknown network empty.
func TestBridgeOf(t *testing.T) {
	for id, want := range map[string]string{"": "", "net-id": "br-net-id", "0123456789abcdef": "br-0123456789ab"} {
		if got := bridgeOf(id); got != want {
			t.Errorf("bridgeOf(%q) = %q, want %q", id, got, want)
		}
	}
}

// TestNodeEgressRejects refuses a node address or a resolved entry the
// firewall cannot express.
func TestNodeEgressRejects(t *testing.T) {
	m := NewManager(&fakeDeployer{}, testScenarioID, testManagerConfig())
	plain := schema.Node{Name: "n"}
	if _, err := m.nodeEgress(plain, "not-an-ip", "172.30.0.1"); err == nil {
		t.Error("invalid node address: expected an error")
	}
	bad := schema.Node{Name: "n", Egress: &schema.Egress{Mode: schema.EgressAllowlist, Allow: []string{"10.0.0.0/33:22"}}}
	if _, err := m.nodeEgress(bad, "10.0.0.1", "172.30.0.1"); err == nil {
		t.Error("invalid allow entry: expected an error")
	}
	host := schema.Node{Name: "n", Egress: &schema.Egress{Mode: schema.EgressAllowlist, Allow: []string{"172.30.0.1:0"}}}
	if _, err := m.nodeEgress(host, "10.0.0.1", "172.30.0.1"); err == nil {
		t.Error("invalid host entry: expected an error")
	}
}

// TestDeployGrantedNodeAnchorFailures checks a granted node whose namespace
// or host veth cannot be resolved fails the deploy, which rolls back.
func TestDeployGrantedNodeAnchorFailures(t *testing.T) {
	granted := []schema.Node{{Name: "web", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "img"}, Egress: &schema.Egress{Mode: schema.EgressInternet}}}
	cases := []struct {
		name   string
		dep    *fakeDeployer
		egress *fakeEgressRules
	}{
		{"namespace unresolved", &fakeDeployer{netnsErr: true}, &fakeEgressRules{}},
		{"host veth unresolved", &fakeDeployer{}, &fakeEgressRules{vethErr: true}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := testManagerConfig()
			cfg.Egress = tc.egress
			m := NewManager(tc.dep, testScenarioID, cfg)
			err := m.Deploy(context.Background(), granted, nil, nil, Layout{}, nil)
			if err == nil || !strings.Contains(err.Error(), `node "web"`) {
				t.Fatalf("Deploy = %v, want the node's anchor error", err)
			}
			if ids := m.containerIDs(); len(ids) != 0 {
				t.Fatalf("containers = %v, want none after rollback", ids)
			}
		})
	}
}

// TestDeployRollbackKeepsSurvivors checks a rollback that cannot remove a
// started container returns both errors and keeps the container owned.
func TestDeployRollbackKeepsSurvivors(t *testing.T) {
	dep := &fakeDeployer{failAt: 2, removeErr: true}
	m := testManager(dep)
	err := m.Deploy(context.Background(), sampleNodes, nil, nil, Layout{}, nil)
	if err == nil || !strings.Contains(err.Error(), "deploy failed") || !strings.Contains(err.Error(), "rollback: 1 containers survive") {
		t.Fatalf("Deploy = %v, want the deploy and the rollback errors", err)
	}
	if ids := m.containerIDs(); len(ids) != 1 {
		t.Fatalf("containers = %v, want the survivor kept", ids)
	}
}

// TestNodeOperationsSkipStoppedNodes checks restarting or rebuilding a node
// while another is stopped, or gone from the daemon, rewrites the rules with
// no grant for that other node, and still fails for a running node whose
// grant cannot be made and for the target itself when it does not come up.
func TestNodeOperationsSkipStoppedNodes(t *testing.T) {
	granted := &schema.Egress{Mode: schema.EgressInternet}
	image := &schema.ImageSource{Ref: "img"}
	nodes := []schema.Node{
		{Name: "a", Runtime: schema.RuntimeImage, Image: image, Egress: granted},
		{Name: "b", Runtime: schema.RuntimeImage, Image: image, Egress: granted},
	}
	idOf := func(node string) string { return "id-heracles-" + testHomeID + "-" + testScenarioID + "-" + node }
	ops := map[string]func(*Manager) error{
		"restart": func(m *Manager) error { _, err := m.Restart(t.Context(), "a", nodes); return err },
		"rebuild": func(m *Manager) error {
			_, err := m.RedeployNode(t.Context(), nodes[0], nodes, nil, nil, Layout{})
			return err
		},
	}
	cases := []struct {
		name      string
		stop      func(*fakeDeployer, *fakeEgressRules)
		wantErr   string
		wantRules int
	}{
		{"every node running", func(*fakeDeployer, *fakeEgressRules) {}, "", 2},
		{"other node exited", func(d *fakeDeployer, _ *fakeEgressRules) { d.exited = map[string]bool{idOf("b"): true} }, "", 1},
		{"other node exits while its rule is made", func(d *fakeDeployer, _ *fakeEgressRules) {
			d.exitOnNetns = idOf("b")
		}, "", 1},
		{"other node removed from the daemon", func(d *fakeDeployer, _ *fakeEgressRules) { d.gone = map[string]bool{idOf("b"): true} }, "", 1},
		{"target exited", func(d *fakeDeployer, _ *fakeEgressRules) { d.exited = map[string]bool{idOf("a"): true} }, "exited with code", 2},
		{"anchor fails on a running node", func(_ *fakeDeployer, e *fakeEgressRules) { e.vethErr = true }, "host veth failed", 2},
	}
	for opName, op := range ops {
		for _, tc := range cases {
			t.Run(opName+"/"+tc.name, func(t *testing.T) {
				dep, egress := &fakeDeployer{}, &fakeEgressRules{}
				cfg := testManagerConfig()
				cfg.Egress = egress
				m := NewManager(dep, testScenarioID, cfg)
				if err := m.Deploy(t.Context(), nodes, nil, nil, Layout{}, nil); err != nil {
					t.Fatalf("Deploy: %v", err)
				}
				tc.stop(dep, egress)
				err := op(m)
				if (err == nil) != (tc.wantErr == "") || (err != nil && !strings.Contains(err.Error(), tc.wantErr)) {
					t.Fatalf("err = %v, want %q", err, tc.wantErr)
				}
				if len(egress.appliedNodes) != tc.wantRules {
					t.Fatalf("grants = %+v, want %d", egress.appliedNodes, tc.wantRules)
				}
			})
		}
	}
}

// TestRunningNamespaces checks the nodes that do not run are left out and a
// running node's failed lookup is an error.
func TestRunningNamespaces(t *testing.T) {
	dep := &fakeDeployer{}
	m := NewManager(dep, testScenarioID, testManagerConfig())
	if err := m.Deploy(t.Context(), sampleNodes, nil, nil, Layout{}, nil); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	up, down := sampleNodes[0].Name, sampleNodes[1].Name
	id, _ := m.ContainerID(down)
	dep.exited = map[string]bool{id: true}
	got, err := m.RunningNamespaces(t.Context(), []string{up, down, "ghost"})
	if err != nil || len(got) != 1 || got[up] == "" {
		t.Fatalf("RunningNamespaces = %v, %v, want %s alone", got, err, up)
	}
	dep.netnsErr = true
	if _, err := m.RunningNamespaces(t.Context(), []string{up}); err == nil || !strings.Contains(err.Error(), up) {
		t.Fatalf("RunningNamespaces = %v, want the running node's lookup error", err)
	}
	dep.inspectErr = true
	if _, err := m.RunningNamespaces(t.Context(), []string{up}); err == nil {
		t.Fatal("RunningNamespaces hid a failed inspect")
	}
}
