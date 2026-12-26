// Package deployment runs a scenario's nodes as containers. It compiles each
// node into a container spec, stages the files the spec mounts, and drives a
// Deployer (the docker adapter in production, a fake in tests) to build,
// start, restart and tear down the containers, together with the scenario's
// host boundary (EgressRules).
package deployment

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"heracles/backend/adapters/docker"
	"heracles/backend/adapters/nftables"
	"heracles/backend/domain/medium"
	"heracles/backend/logging"
	"heracles/backend/schema"
)

// Layout is where a scenario's per-node deployment artifacts live on the host.
type Layout struct {
	// Mounts are the bind mounts each medium declared, by node name.
	Mounts  map[string][]medium.Mount
	SrcDir  string
	SpecDir string
	VMDir   string
	// PKIDir holds the scenario PKI of secured OPC UA bindings (EnsureOpcuaPKI).
	PKIDir string
}

// Deployer is the container lifecycle the manager and its callers drive.
type Deployer interface {
	Build(ctx context.Context, spec docker.BuildSpec) error
	// EnsureImage makes a registry image available locally, pulling it when
	// missing, or every time when always is set.
	EnsureImage(ctx context.Context, ref string, always bool) error
	// ImageID returns ref's local image id, empty when absent.
	ImageID(ctx context.Context, ref string) (string, error)
	Deploy(ctx context.Context, spec docker.ContainerSpec) (string, error)
	// EnsureNetwork returns the bridge network name, creating it with labels
	// when missing.
	EnsureNetwork(ctx context.Context, name string, labels map[string]string) (id string, subnet string, err error)
	RemoveNetwork(ctx context.Context, id string) error
	Stop(ctx context.Context, id string) error
	Restart(ctx context.Context, id string) error
	// Pause freezes a running container in place, keeping its namespaces;
	// Unpause thaws it. A frozen container still counts as running.
	Pause(ctx context.Context, id string) error
	Unpause(ctx context.Context, id string) error
	// Wait blocks until the container stops running and returns its exit status.
	Wait(ctx context.Context, id string) (int, error)
	Remove(ctx context.Context, id string) error
	Logs(ctx context.Context, id string, follow bool, tail int) (io.ReadCloser, error)
	// CopyFrom returns a path inside a container as a tar stream.
	CopyFrom(ctx context.Context, id, path string) (io.ReadCloser, error)
	Inspect(ctx context.Context, id string) (docker.ContainerState, error)
	Stats(ctx context.Context, id string) (ContainerMetrics, error)
	// RemoveByLabels force-removes every container carrying all of labels.
	RemoveByLabels(ctx context.Context, labels map[string]string) (int, error)
	Exec(ctx context.Context, id string, argv []string) (int, string, error)
	// OpenShell opens a TTY exec session running argv, a shell, which ends with
	// its foreground program when the session closes.
	OpenShell(ctx context.Context, id string, argv []string) (ShellSession, error)
	// OpenBridge opens an exec session without a TTY running argv as user,
	// or as the image's default user when user is empty; the process sees
	// EOF on stdin when the session closes.
	OpenBridge(ctx context.Context, id, user string, argv []string) (io.ReadWriteCloser, error)
	HostInventory(ctx context.Context) (docker.HostInventory, error)
	// RemoveResource removes one of the host's resources by id, whoever made it.
	RemoveResource(ctx context.Context, kind docker.ResourceKind, id string) error
	// Prune removes the host's unused resources of kind.
	Prune(ctx context.Context, kind docker.ResourceKind) (docker.PruneResult, error)
}

// What a Deployer answers with, as orchestration names it.
type (
	// ShellSession is docker.ShellSession.
	ShellSession = docker.ShellSession
	// ContainerMetrics is docker.ContainerMetrics.
	ContainerMetrics = docker.ContainerMetrics
	// HostInventory is docker.HostInventory.
	HostInventory = docker.HostInventory
	// PruneResult is docker.PruneResult.
	PruneResult = docker.PruneResult
	// ResourceKind is docker.ResourceKind.
	ResourceKind = docker.ResourceKind
)

// The kinds of host resource, as docker names them.
const (
	KindContainers = docker.KindContainers
	KindImages     = docker.KindImages
	KindBuildCache = docker.KindBuildCache
	KindVolumes    = docker.KindVolumes
	KindNetworks   = docker.KindNetworks
)

// DaemonUnreachable reports whether err, returned by a Deployer, means the
// Docker daemon could not be reached at all (docker.DaemonUnreachable),
// rather than a request it answered with an error.
func DaemonUnreachable(err error) bool {
	return docker.DaemonUnreachable(err)
}

// ContainerGone reports whether err, returned by a Deployer, says that the daemon
// has no such container (docker.NotFound).
func ContainerGone(err error) bool {
	return docker.NotFound(err)
}

// DaemonRefused reports whether err, returned by a Deployer, is the Docker
// daemon refusing a request in the resource's present state (docker.Refused).
func DaemonRefused(err error) bool {
	return docker.Refused(err)
}

// container is one started node: its name and its container id, empty when
// a reset failed to replace it.
type container struct {
	node, id string
}

// Manager runs one deploy of a scenario: it starts its nodes through a Deployer
// and owns the containers, network and host boundary it created for them until
// Teardown. Its caller makes one of the calls that change them at a time.
type Manager struct {
	dep        Deployer
	scenarioID string
	cfg        ManagerConfig

	mu            sync.RWMutex
	containers    []container // in deployment order
	networkID     string
	networkSubnet string
	pinned        map[string]string // egress allow hostname -> the IPv4 address this deploy pinned
}

// NewManager builds a manager over dep for scenario scenarioID.
func NewManager(dep Deployer, scenarioID string, cfg ManagerConfig) *Manager {
	return &Manager{dep: dep, scenarioID: scenarioID, cfg: cfg}
}

// Sweep removes the containers an earlier run of the scenario left on the host,
// which would hold the names and the published ports a deploy needs.
func (m *Manager) Sweep(ctx context.Context) error {
	if m.cfg.Home == "" {
		return errNoHome
	}
	if _, err := m.dep.RemoveByLabels(ctx, m.ownerLabels()); err != nil {
		return fmt.Errorf("sweep stale containers: %w", err)
	}
	return nil
}

// Deploy starts every node on the scenario's network, behind its host
// boundary, mounting what layout declares for each, and reports each step to
// report, from several goroutines at once. A container that exits does not stop
// it. After a failure the caller calls Teardown, which removes what was started.
func (m *Manager) Deploy(ctx context.Context, nodes []schema.Node, links []schema.Link, buses []schema.Bus, layout Layout, report func(string)) error {
	if err := m.prepare(ctx, nodes, report); err != nil {
		return err
	}
	// The boundary alone, before any node runs: it replaces a crashed run's rules
	if _, err := m.applyEgressRules(ctx, nil, ""); err != nil {
		return fmt.Errorf("apply egress boundary: %w", err)
	}
	if err := m.BuildImages(ctx, nodes, report); err != nil {
		return fmt.Errorf("build images: %w", err)
	}
	if err := m.startNodes(ctx, nodes, links, buses, layout, report); err != nil {
		return err
	}
	_, err := m.refreshEgressRules(ctx, nodes, "")
	return err
}

// prepare pins the egress hostnames and ensures the scenario's network,
// reporting it ready.
func (m *Manager) prepare(ctx context.Context, nodes []schema.Node, report func(string)) error {
	if err := m.pinHosts(ctx, nodes); err != nil {
		return fmt.Errorf("resolve egress hosts: %w", err)
	}
	netID, subnet, err := m.dep.EnsureNetwork(ctx, m.networkName(), m.ownerLabels())
	if err != nil {
		return fmt.Errorf("ensure network: %w", err)
	}
	m.mu.Lock()
	m.networkID, m.networkSubnet = netID, subnet
	m.mu.Unlock()
	report("network " + m.networkName() + " ready (" + subnet + ")")
	return nil
}

// startNodes creates and starts the nodes' containers, nodesAtOnce together,
// isolates each one's management port and reports it started. On a failure no
// other start begins, and it returns once the ones under way have ended, so a
// teardown finds every container.
func (m *Manager) startNodes(ctx context.Context, nodes []schema.Node, links []schema.Link, buses []schema.Bus, layout Layout, report func(string)) error {
	specs := make([]docker.ContainerSpec, len(nodes))
	containers := make([]container, len(nodes))
	for i, node := range nodes {
		spec, err := m.specFor(ctx, node, nodes, links, buses, layout)
		if err != nil {
			return fmt.Errorf("node %q spec: %w", node.Name, err)
		}
		specs[i], containers[i] = spec, container{node: node.Name}
	}
	m.mu.Lock()
	m.containers = containers
	m.mu.Unlock()
	return atOnce(ctx, nodesAtOnce, len(nodes), func(ctx context.Context, i int) error {
		name := nodes[i].Name
		id, err := m.dep.Deploy(ctx, specs[i])
		if err != nil {
			return fmt.Errorf("deploy node %q: %w", name, err)
		}
		m.mu.Lock()
		m.containers[i].id = id
		m.mu.Unlock()
		m.recordCopies(ctx, name, specs[i].Files)
		if err := m.isolate(ctx, id); err != nil {
			return fmt.Errorf("node %q: %w", name, err)
		}
		report("node " + name + " started")
		return nil
	})
}

// applyEgressRules replaces the scenario's host rules with the boundary plus
// the grant of each node of nodes that has a container; with no nodes it
// installs the boundary alone. A node that does not run gets no grant, so none
// outlives it at an address another node may take. With a node named required, that
// one must run, and another whose rule cannot be made loses its grant, and is returned.
func (m *Manager) applyEgressRules(ctx context.Context, nodes []schema.Node, required string) (lost []medium.Fault, err error) {
	m.mu.RLock()
	subnet, networkID := m.networkSubnet, m.networkID
	m.mu.RUnlock()
	prefix, err := netip.ParsePrefix(subnet)
	if err != nil {
		return nil, fmt.Errorf("scenario subnet %q: %w", subnet, err)
	}
	gateway, err := m.hostGateway()
	if err != nil {
		return nil, err
	}
	rules := make([]nftables.NodeEgress, 0, len(nodes))
	for _, node := range nodes {
		id, ok := m.ContainerID(node.Name)
		if !ok {
			continue
		}
		var rule nftables.NodeEgress
		grant := func() (err error) {
			rule, err = m.nodeRule(ctx, node, id, gateway)
			return err
		}
		running := true
		if node.Name == required {
			err = grant()
		} else {
			running, err = m.ifRunning(ctx, id, grant)
		}
		if err != nil && required != "" && node.Name != required && ctx.Err() == nil {
			lost = append(lost, medium.Fault{Nodes: []string{node.Name}, Err: fmt.Errorf("node %q has no egress until its rule can be made: %w", node.Name, err)})
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("node %q: %w", node.Name, err)
		}
		if !running {
			logging.FromContext(ctx, nil).Debug("node not running, no egress grant", "node", node.Name)
			continue
		}
		rules = append(rules, rule)
	}
	return lost, m.cfg.Egress.ApplyScenarioRules(ctx, m.scenarioID, nftables.ScenarioNetwork{Subnet: prefix, Bridge: bridgeOf(networkID)}, rules)
}

// ifRunning calls do, which needs container id to run, and reports whether it
// does. A do that fails is an error only if the container still runs, since one
// can stop at any moment.
func (m *Manager) ifRunning(ctx context.Context, id string, do func() error) (running bool, err error) {
	if netns, err := m.netns(ctx, id); err != nil || netns == "" {
		return false, err
	}
	if err = do(); err == nil {
		return true, nil
	}
	// The namespace of a process that ended goes before the daemon says so: with it
	// missing, wait for the daemon's word
	stopped, missing := false, errors.Is(err, fs.ErrNotExist)
	_ = poll(ctx, m.cfg.NetworkAttachTimeout, m.cfg.NetworkAttachInterval, func(ctx context.Context) (bool, error) {
		netns, stateErr := m.netns(ctx, id)
		stopped = stateErr == nil && netns == ""
		return stopped || !missing, nil
	})
	if stopped {
		return false, nil
	}
	return true, err
}

// netns returns the path of container id's network namespace, empty when it has
// no process, frozen or not, or is one the daemon no longer knows.
func (m *Manager) netns(ctx context.Context, id string) (string, error) {
	state, err := m.dep.Inspect(ctx, id)
	if docker.NotFound(err) {
		return "", nil
	}
	return state.Netns, err
}

// nodeRule is node's egress grant at its container's current address. A
// granted node's rule is anchored to its host-side veth.
func (m *Manager) nodeRule(ctx context.Context, node schema.Node, id, gateway string) (nftables.NodeEgress, error) {
	state, err := m.waitForAddress(ctx, id)
	if err != nil {
		return nftables.NodeEgress{}, err
	}
	rule, err := m.nodeEgress(node, state.IP, gateway)
	if err != nil || rule.Mode == nftables.EgressNone {
		return rule, err
	}
	rule.Veth, err = m.cfg.Egress.HostVeth(ctx, state.Netns, rule.IP)
	return rule, err
}

// nodeEgress resolves node's egress into its rule grant at ip; entries aimed
// at gateway, the host itself, become host access.
func (m *Manager) nodeEgress(node schema.Node, ip, gateway string) (nftables.NodeEgress, error) {
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return nftables.NodeEgress{}, fmt.Errorf("address %q: %w", ip, err)
	}
	rule := nftables.NodeEgress{IP: addr, Mode: nftables.EgressNone}
	egress := m.egressOf(node)
	if egress == nil {
		return rule, nil
	}
	rule.Mode = nftables.EgressMode(egress.Mode)
	allow, err := m.resolvedAllow(egress.Allow)
	if err != nil {
		return nftables.NodeEgress{}, err
	}
	forward, host := splitHostEntries(allow, gateway)
	if rule.Allow, err = destinations(forward); err != nil {
		return nftables.NodeEgress{}, err
	}
	if rule.HostAccess, err = destinations(host); err != nil {
		return nftables.NodeEgress{}, err
	}
	return rule, nil
}

// destinations parses resolved "address:port" entries.
func destinations(entries []string) ([]nftables.Destination, error) {
	var out []nftables.Destination
	for _, entry := range entries {
		d, err := nftables.ParseDestination(entry)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, nil
}

// bridgeOf names the host bridge Docker creates for a user-defined bridge
// network: "br-" and the first 12 characters of its id.
func bridgeOf(networkID string) string {
	if networkID == "" {
		return ""
	}
	return "br-" + networkID[:min(12, len(networkID))]
}

// waitForAddress polls Inspect until the container has an address on the
// scenario's network, for up to NetworkAttachTimeout. A container that exits
// meanwhile fails at once, quoting its log tail.
func (m *Manager) waitForAddress(ctx context.Context, id string) (docker.ContainerState, error) {
	var state docker.ContainerState
	err := poll(ctx, m.cfg.NetworkAttachTimeout, m.cfg.NetworkAttachInterval, func(ctx context.Context) (bool, error) {
		var err error
		if state, err = m.dep.Inspect(ctx, id); err != nil || state.IP != "" {
			return state.IP != "", err
		}
		if state.Netns == "" {
			return false, m.exitedError(ctx, id, state)
		}
		return false, nil
	})
	if errors.Is(err, errTimedOut) {
		err = fmt.Errorf("no address on network %q", m.networkName())
	}
	return state, err
}

// exitedError reports a container that stopped before it got an address,
// with its exit code and the tail of its log.
func (m *Manager) exitedError(ctx context.Context, id string, state docker.ContainerState) error {
	err := fmt.Errorf("container %s %s with code %d before getting an address on network %q", id, state.State, state.ExitCode, m.networkName())
	if logs, logsErr := readLogs(ctx, m.dep, id, m.cfg.FailureLogLines); logsErr == nil && logs != "" {
		return fmt.Errorf("%w\ncontainer logs:\n%s", err, logs)
	}
	return err
}

// RunningNamespaces returns the network namespace path of each of nodes that
// is running, leaving out the ones that are not. Every node is tried: a
// failed lookup leaves its node out too and joins the returned error.
func (m *Manager) RunningNamespaces(ctx context.Context, nodes []string) (map[string]string, error) {
	out := make(map[string]string, len(nodes))
	var errs []error
	for _, node := range nodes {
		id, ok := m.ContainerID(node)
		if !ok {
			continue
		}
		netns, err := m.netns(ctx, id)
		if err != nil {
			errs = append(errs, fmt.Errorf("node %q (%s): %w", node, id, err))
		}
		if netns != "" {
			out[node] = netns
		}
	}
	return out, errors.Join(errs...)
}

// readLogs returns the trimmed last lines of container id's log, with bytes
// that are not UTF-8 replaced: it is quoted in messages sent to clients.
func readLogs(ctx context.Context, dep Deployer, id string, lines int) (string, error) {
	rc, err := dep.Logs(ctx, id, false, lines)
	if err != nil || rc == nil {
		return "", err
	}
	defer func() { _ = rc.Close() }()
	b, err := io.ReadAll(rc)
	if err != nil {
		return "", fmt.Errorf("read the log of container %s: %w", id, err)
	}
	return strings.TrimSpace(strings.ToValidUTF8(string(b), "\uFFFD")), nil
}

// ContainerID returns node's container id, and false when node has none.
func (m *Manager) ContainerID(node string) (string, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, c := range m.containers {
		if c.node == node {
			return c.id, c.id != ""
		}
	}
	return "", false
}

// setContainer makes id node's container, empty for none.
func (m *Manager) setContainer(node, id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.containers {
		if m.containers[i].node == node {
			m.containers[i].id = id
		}
	}
}

// PauseAll freezes every node that runs, all at once. The frozen containers keep
// their namespaces, so every medium wired into them survives. The error names each
// node that may run on; frozen reports whether any is frozen, or may be.
func (m *Manager) PauseAll(ctx context.Context) (frozen bool, err error) {
	return m.moveAll(ctx, docker.StatusRunning, m.dep.Pause)
}

// ResumeAll thaws every node that is frozen, all at once. The error names each node
// that stays frozen, which a later ResumeAll tries again.
func (m *Manager) ResumeAll(ctx context.Context) error {
	_, err := m.moveAll(ctx, docker.StatusPaused, m.dep.Unpause)
	return err
}

// moveAll calls move on every container, all at once, to take it out of state from.
// One that move fails on without being in that state, such as one that has exited or
// is gone, has nothing to do. moved reports whether any left it for another live state, or may
// have: Docker answered neither the call nor what became of it.
func (m *Manager) moveAll(ctx context.Context, from docker.ContainerStatus, move func(context.Context, string) error) (moved bool, err error) {
	var some atomic.Bool
	_, errs := m.onEach(func(c container) error {
		if c.id == "" {
			return nil
		}
		err := m.bounded(ctx, c.id, move)
		if err == nil {
			some.Store(true)
			return nil
		}
		var state docker.ContainerState
		stateErr := m.bounded(ctx, c.id, func(ctx context.Context, id string) (err error) {
			state, err = m.dep.Inspect(ctx, id)
			return err
		})
		if docker.NotFound(stateErr) || stateErr == nil && state.State != from {
			// Frozen already, or by a call that ended too late
			if state.State == docker.StatusPaused {
				some.Store(true)
			}
			return nil
		}
		if stateErr != nil && !docker.DaemonUnreachable(err) {
			some.Store(true)
		}
		return fmt.Errorf("node %q: %w", c.node, err)
	})
	return some.Load(), errors.Join(errs...)
}

// onEach calls do on every container, all at once, and returns the containers with
// what do returned for each.
func (m *Manager) onEach(do func(container) error) ([]container, []error) {
	m.mu.RLock()
	containers := slices.Clone(m.containers)
	m.mu.RUnlock()
	errs := make([]error, len(containers))
	var wg sync.WaitGroup
	for i, c := range containers {
		wg.Go(func() { errs[i] = do(c) })
	}
	wg.Wait()
	return containers, errs
}

// Stop stops node's container, if it has one, giving it Docker's grace period.
func (m *Manager) Stop(ctx context.Context, node string) error {
	id, _ := m.ContainerID(node)
	if id == "" {
		return nil
	}
	return m.bounded(ctx, id, m.dep.Stop)
}

// Restart starts node's container id again, stopping it first if it runs, behind the
// scenario's boundary: nodes is the scenario's node list. It returns the other nodes that
// lost their egress grant. After a failure the container does not run.
func (m *Manager) Restart(ctx context.Context, node, id string, nodes []schema.Node) (lost []medium.Fault, err error) {
	err = m.bounded(ctx, id, m.dep.Restart)
	if err == nil {
		lost, err = m.confine(ctx, node, id, nodes)
	}
	return lost, m.stopUnconfined(ctx, id, err)
}

// confine puts node's container id, just started, behind the scenario's boundary: it
// has a new management veth and maybe a new address, so its port is isolated and the
// egress rules of nodes, the scenario's node list, are written again. The other nodes
// need not run; those that lost their grant are returned.
func (m *Manager) confine(ctx context.Context, node, id string, nodes []schema.Node) (lost []medium.Fault, err error) {
	if err := m.isolate(ctx, id); err != nil {
		return nil, err
	}
	return m.refreshEgressRules(ctx, nodes, node)
}

// stopUnconfined stops container id when err kept its start from ending behind the
// scenario's boundary, and returns err. Docker may have started it after the time limit
// of the call.
func (m *Manager) stopUnconfined(ctx context.Context, id string, err error) error {
	if err == nil {
		return nil
	}
	return errors.Join(err, m.bounded(context.WithoutCancel(ctx), id, m.dep.Stop))
}

// refreshEgressRules rewrites the scenario's egress rules for nodes in one
// replacing batch, as applyEgressRules does.
func (m *Manager) refreshEgressRules(ctx context.Context, nodes []schema.Node, required string) ([]medium.Fault, error) {
	lost, err := m.applyEgressRules(ctx, nodes, required)
	if err != nil {
		err = fmt.Errorf("refresh egress rules: %w", err)
	}
	return lost, err
}

// isolate isolates the port of the scenario's management bridge that container
// id hangs off, so its node reaches the others only through the scenario's links;
// a container that does not run has none.
func (m *Manager) isolate(ctx context.Context, id string) error {
	_, err := m.ifRunning(ctx, id, func() error {
		state, err := m.waitForAddress(ctx, id)
		if err != nil {
			return err
		}
		ip, err := netip.ParseAddr(state.IP)
		if err != nil {
			return err
		}
		veth, err := m.cfg.Egress.HostVeth(ctx, state.Netns, ip)
		if err != nil {
			return err
		}
		return m.cfg.Egress.IsolatePort(ctx, veth)
	})
	if err != nil {
		return fmt.Errorf("isolate management network: %w", err)
	}
	return nil
}

// Teardown stops and removes every container this manager started, all at
// once, each Docker call bounded by CleanupTimeout; one that does not stop cleanly
// but is removed is a warning. When a container survives,
// the boundary and the network that confine it stay too: the next deploy sweeps
// the container and takes both over.
func (m *Manager) Teardown(ctx context.Context) error {
	m.revokeActors()
	if survivors, err := m.removeContainers(ctx); err != nil {
		return fmt.Errorf("%d containers survive, boundary kept: %w", survivors, err)
	}
	return m.releaseScenario(ctx)
}

// removeContainers stops and removes every container, all at once, keeping
// the ones it could not remove, and returns how many those are and why.
func (m *Manager) removeContainers(ctx context.Context) (survivors int, err error) {
	containers, errs := m.onEach(func(c container) error { return m.removeContainer(ctx, c.id) })
	var kept []container
	for i, c := range containers {
		if errs[i] != nil {
			kept = append(kept, c)
		}
	}
	m.mu.Lock()
	m.containers = kept
	m.mu.Unlock()
	return len(kept), errors.Join(errs...)
}

// removeContainer stops and removes container id, if any; an error means that it
// survives. Docker thaws a frozen container as it stops it, so its processes get the
// grace period too.
func (m *Manager) removeContainer(ctx context.Context, id string) error {
	if id == "" {
		return nil
	}
	stopErr := m.bounded(ctx, id, m.dep.Stop)
	if err := m.bounded(ctx, id, m.dep.Remove); err != nil {
		return errors.Join(stopErr, err)
	}
	if stopErr != nil {
		logging.FromContext(ctx, nil).Warn("container removed without a clean stop", "container", id, "error", stopErr)
	}
	return nil
}

// releaseScenario removes the boundary and network that confined the
// containers.
func (m *Manager) releaseScenario(ctx context.Context) error {
	m.mu.RLock()
	networkID := m.networkID
	m.mu.RUnlock()

	var errs []error
	if err := m.cfg.Egress.Teardown(ctx, m.scenarioID); err != nil {
		errs = append(errs, err)
	}
	if networkID != "" {
		if err := m.bounded(ctx, networkID, m.dep.RemoveNetwork); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// bounded runs one Docker call on id within CleanupTimeout.
func (m *Manager) bounded(ctx context.Context, id string, call func(context.Context, string) error) error {
	ctx, cancel := context.WithTimeout(ctx, m.cfg.CleanupTimeout)
	defer cancel()
	return call(ctx, id)
}

// Reset replaces node's container, which its caller has stopped, with a new one made from
// node, behind the scenario's boundary, and returns its id and the other nodes that lost
// their egress grant: allNodes is the scenario's node list. A node whose spec cannot be
// made keeps its container; after a later failure it has none, or one that does not run.
func (m *Manager) Reset(ctx context.Context, node schema.Node, allNodes []schema.Node, links []schema.Link, buses []schema.Bus, layout Layout) (id string, lost []medium.Fault, err error) {
	spec, err := m.specFor(ctx, node, allNodes, links, buses, layout)
	if err != nil {
		return "", nil, err
	}
	oldID, _ := m.ContainerID(node.Name)
	if oldID != "" {
		if err := m.bounded(ctx, oldID, m.dep.Remove); err != nil {
			return "", nil, fmt.Errorf("remove old container: %w", err)
		}
	}
	m.setContainer(node.Name, "")
	id, err = m.dep.Deploy(ctx, spec)
	if err != nil {
		return "", nil, err
	}
	m.setContainer(node.Name, id)
	m.recordCopies(ctx, node.Name, spec.Files)
	lost, err = m.confine(ctx, node.Name, id, allNodes)
	return id, lost, m.stopUnconfined(ctx, id, err)
}
