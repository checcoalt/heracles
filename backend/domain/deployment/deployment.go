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
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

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
	Ping(ctx context.Context) error
	Build(ctx context.Context, spec docker.BuildSpec) error
	// EnsureImage makes a registry image available locally, pulling it when
	// missing, or every time when always is set.
	EnsureImage(ctx context.Context, ref string, always bool) error
	// ImageExists reports whether ref is present locally; absence is not an
	// error.
	ImageExists(ctx context.Context, ref string) (bool, error)
	// ImageID returns ref's local image id, empty when absent.
	ImageID(ctx context.Context, ref string) (string, error)
	Deploy(ctx context.Context, spec docker.ContainerSpec) (string, error)
	// EnsureNetwork returns the bridge network name, creating it with labels
	// when missing.
	EnsureNetwork(ctx context.Context, name string, labels map[string]string) (id string, subnet string, err error)
	RemoveNetwork(ctx context.Context, id string) error
	Netns(ctx context.Context, id string) (string, error)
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
	Stats(ctx context.Context, id string) (docker.ContainerMetrics, error)
	// RemoveByLabels force-removes every container carrying all of labels.
	RemoveByLabels(ctx context.Context, labels map[string]string) (int, error)
	Exec(ctx context.Context, id string, argv []string) (int, string, error)
	OpenShell(ctx context.Context, id string, argv []string) (docker.ShellSession, error)
	// OpenBridge opens an exec session without a TTY running argv as user,
	// or as the image's default user when user is empty; the process sees
	// EOF on stdin when the session closes.
	OpenBridge(ctx context.Context, id, user string, argv []string) (docker.ShellSession, error)
	HostInventory(ctx context.Context) (docker.HostInventory, error)
	RemoveImage(ctx context.Context, id string, force bool) error
	RemoveVolume(ctx context.Context, name string) error
	// Prune removes the host's unused resources of kind (a docker.ResourceKind).
	Prune(ctx context.Context, kind string) (docker.PruneResult, error)
}

// The host's Docker resources and what a prune reclaimed, as the daemon
// reports them.
type (
	// HostInventory is docker.HostInventory.
	HostInventory = docker.HostInventory
	// HostContainer is docker.HostContainerInfo.
	HostContainer = docker.HostContainerInfo
	// HostImage is docker.HostImageInfo.
	HostImage = docker.HostImageInfo
	// HostVolume is docker.HostVolumeInfo.
	HostVolume = docker.HostVolumeInfo
	// HostNetwork is docker.HostNetworkInfo.
	HostNetwork = docker.HostNetworkInfo
	// BuildCache is docker.BuildCacheInfo.
	BuildCache = docker.BuildCacheInfo
	// PruneResult is docker.PruneResult.
	PruneResult = docker.PruneResult
)

// DaemonUnreachable reports whether err, returned by a Deployer, means the
// Docker daemon could not be reached at all (docker.DaemonUnreachable),
// rather than a request it answered with an error.
func DaemonUnreachable(err error) bool {
	return docker.DaemonUnreachable(err)
}

// container is one started node: its name and its container id, empty when
// a redeploy failed to replace it.
type container struct {
	node, id string
}

// Manager deploys one scenario's nodes through a Deployer and owns the
// containers, network and host boundary it created for them.
type Manager struct {
	dep        Deployer
	scenarioID string
	cfg        ManagerConfig

	mu            sync.RWMutex
	containers    []container // in deployment order
	networkID     string
	networkSubnet string
	pinned        map[string]string // egress allow hostname -> the IPv4 address this deploy pinned
	paused        []string          // ids PauseAll froze and no Unpause has thawed yet
}

// NewManager builds a manager over dep for scenario scenarioID.
func NewManager(dep Deployer, scenarioID string, cfg ManagerConfig) *Manager {
	if cfg.DeviceClaims == nil {
		cfg.DeviceClaims = &DeviceClaims{}
	}
	return &Manager{dep: dep, scenarioID: scenarioID, cfg: cfg}
}

// Deploy starts every node on the scenario's network, behind its host
// boundary, mounting what layout declares for each, and reports each step to
// report (nil discards them). On failure it tears down whatever it started.
func (m *Manager) Deploy(ctx context.Context, nodes []schema.Node, links []schema.Link, buses []schema.Bus, layout Layout, report func(string)) error {
	report = oneAtATime(report)
	if err := m.prepare(ctx, nodes, report); err != nil {
		return err
	}
	if err := m.installBoundary(ctx); err != nil {
		return m.rollback(ctx, err)
	}
	if err := m.BuildImages(ctx, nodes, report); err != nil {
		return m.rollback(ctx, fmt.Errorf("build images: %w", err))
	}
	if err := m.startNodes(ctx, nodes, links, buses, layout, report); err != nil {
		return m.rollback(ctx, err)
	}
	if err := m.refreshEgressRules(ctx, nodes, everyNode); err != nil {
		return m.rollback(ctx, err)
	}
	return nil
}

// prepare clears what a crashed earlier run of this home may have left,
// pins the egress hostnames and ensures the scenario's network, reporting it
// ready.
func (m *Manager) prepare(ctx context.Context, nodes []schema.Node, report func(string)) error {
	if m.cfg.Home == "" {
		return errNoHome
	}
	if _, err := m.dep.RemoveByLabels(ctx, m.ownerLabels()); err != nil {
		return fmt.Errorf("sweep stale containers: %w", err)
	}
	m.revokeActors()
	m.mu.Lock()
	m.containers, m.pinned = nil, nil
	m.mu.Unlock()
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

// installBoundary installs the subnet-wide boundary alone, replacing a
// crashed run's rules before any node starts; a no-op without EgressRules.
func (m *Manager) installBoundary(ctx context.Context) error {
	if m.cfg.Egress == nil {
		return nil
	}
	if err := m.applyEgressRules(ctx, nil, everyNode); err != nil {
		return fmt.Errorf("apply egress boundary: %w", err)
	}
	return nil
}

// startNodes creates and starts the nodes' containers, nodesAtOnce together,
// and reports each one started. The management network is isolated again
// after each start. On a failure no other start begins, and it returns once
// the ones under way have ended, so a rollback finds every container.
func (m *Manager) startNodes(ctx context.Context, nodes []schema.Node, links []schema.Link, buses []schema.Bus, layout Layout, report func(string)) error {
	// The specs share the spec directory and the device claims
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
	return atOnce(ctx, nodesAtOnce, len(nodes), func(i int) error {
		name := nodes[i].Name
		id, err := m.dep.Deploy(ctx, specs[i])
		if err != nil {
			return fmt.Errorf("deploy node %q: %w", name, err)
		}
		m.mu.Lock()
		m.containers[i].id = id
		m.mu.Unlock()
		m.recordSeeds(ctx, name, specs[i].Files)
		if err := m.isolateManagement(ctx); err != nil {
			return fmt.Errorf("node %q: %w", name, err)
		}
		report("node " + name + " started")
		return nil
	})
}

// everyNode requires every node to run when the egress rules are written.
func everyNode(string) bool { return true }

// onlyNode requires node alone to run when the egress rules are written.
func onlyNode(node string) func(string) bool {
	return func(name string) bool { return name == node }
}

// applyEgressRules replaces the scenario's host rules with the boundary plus
// the grant of each node of nodes that has a container; with no nodes it
// installs the boundary alone. A node that is not required and does not run
// gets no grant, so none outlives it at an address another node may take.
func (m *Manager) applyEgressRules(ctx context.Context, nodes []schema.Node, required func(node string) bool) error {
	m.mu.RLock()
	subnet, networkID := m.networkSubnet, m.networkID
	m.mu.RUnlock()
	prefix, err := netip.ParsePrefix(subnet)
	if err != nil {
		return fmt.Errorf("scenario subnet %q: %w", subnet, err)
	}
	gateway, err := m.hostGateway()
	if err != nil {
		return err
	}
	rules := make([]nftables.NodeEgress, 0, len(nodes))
	for _, node := range nodes {
		id, ok := m.ContainerID(node.Name)
		if !ok {
			continue
		}
		grant := func() (nftables.NodeEgress, error) { return m.nodeRule(ctx, node, id, gateway) }
		var rule nftables.NodeEgress
		running := true
		if required(node.Name) {
			rule, err = grant()
		} else {
			rule, running, err = whileRunning(ctx, m, id, grant)
		}
		if err != nil {
			return fmt.Errorf("node %q: %w", node.Name, err)
		}
		if !running {
			logging.FromContext(ctx, nil).Debug("node not running, no egress grant", "node", node.Name)
			continue
		}
		rules = append(rules, rule)
	}
	return m.cfg.Egress.ApplyScenarioRules(ctx, m.scenarioID, nftables.ScenarioNetwork{Subnet: prefix, Bridge: bridgeOf(networkID)}, rules)
}

// whileRunning returns what read reads from container id, or false when the
// container does not run. A failed read is an error only if the container
// still runs, since one can stop between the two.
func whileRunning[T any](ctx context.Context, m *Manager, id string, read func() (T, error)) (value T, running bool, err error) {
	if running, err = m.running(ctx, id); err != nil || !running {
		return value, false, err
	}
	value, err = read()
	if err == nil {
		return value, true, nil
	}
	if still, stateErr := m.running(ctx, id); stateErr == nil && !still {
		return value, false, nil
	}
	return value, true, err
}

// running reports whether container id has a process, frozen or not; one the
// daemon no longer knows has none.
func (m *Manager) running(ctx context.Context, id string) (bool, error) {
	state, err := m.dep.Inspect(ctx, id)
	if docker.NotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return state.State != docker.StatusExited && state.State != docker.StatusDead, nil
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
	netnsPath, err := m.dep.Netns(ctx, id)
	if err != nil {
		return nftables.NodeEgress{}, err
	}
	if rule.Veth, err = m.cfg.Egress.HostVeth(ctx, netnsPath, rule.IP); err != nil {
		return nftables.NodeEgress{}, err
	}
	return rule, nil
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
// scenario's network, for up to NetworkAttachTimeout (one check when it is
// not positive). A container that exits meanwhile fails at once, quoting
// its log tail.
func (m *Manager) waitForAddress(ctx context.Context, id string) (docker.ContainerState, error) {
	deadline := time.Now().Add(m.cfg.NetworkAttachTimeout)
	interval := m.cfg.NetworkAttachInterval
	if interval <= 0 {
		interval = m.cfg.NetworkAttachTimeout
	}
	for {
		state, err := m.dep.Inspect(ctx, id)
		if err != nil {
			return state, err
		}
		if state.IP != "" {
			return state, nil
		}
		if state.State == docker.StatusExited || state.State == docker.StatusDead {
			return state, m.exitedError(ctx, id, state)
		}
		if time.Now().After(deadline) {
			return state, fmt.Errorf("no address on network %q", m.networkName())
		}
		logging.FromContext(ctx, nil).Debug("container has no address yet, retrying", "container", id, "interval", interval)
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return state, ctx.Err()
		case <-timer.C:
		}
	}
}

// exitedError reports a container that stopped before it got an address,
// with its exit code and the tail of its log.
func (m *Manager) exitedError(ctx context.Context, id string, state docker.ContainerState) error {
	err := fmt.Errorf("container %s %s with code %d before getting an address on network %q", id, state.State, state.ExitCode, m.networkName())
	return m.withLogs(ctx, id, err)
}

// withLogs appends the tail of container id's log to err, when there is one.
func (m *Manager) withLogs(ctx context.Context, id string, err error) error {
	if logs := m.lastLogs(ctx, id); logs != "" {
		return fmt.Errorf("%w\ncontainer logs:\n%s", err, logs)
	}
	return err
}

// Namespaces returns the network namespace path of each of nodes.
func (m *Manager) Namespaces(ctx context.Context, nodes []string) (map[string]string, error) {
	ids := make([]string, len(nodes))
	for i, node := range nodes {
		id, ok := m.ContainerID(node)
		if !ok {
			return nil, fmt.Errorf("namespace for unknown node %q", node)
		}
		ids[i] = id
	}
	out := make(map[string]string, len(nodes))
	for i, node := range nodes {
		ns, err := m.dep.Netns(ctx, ids[i])
		if err != nil {
			return nil, m.withLogs(ctx, ids[i], fmt.Errorf("node %q (%s): %w", node, ids[i], err))
		}
		out[node] = ns
	}
	return out, nil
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
		ns, running, err := whileRunning(ctx, m, id, func() (string, error) { return m.dep.Netns(ctx, id) })
		if err != nil {
			errs = append(errs, fmt.Errorf("node %q (%s): %w", node, id, err))
			continue
		}
		if running {
			out[node] = ns
		}
	}
	return out, errors.Join(errs...)
}

// lastLogs is the trimmed tail (FailureLogLines lines) of container id's
// log, or "" when it is disabled or unreadable.
func (m *Manager) lastLogs(ctx context.Context, id string) string {
	if m.cfg.FailureLogLines <= 0 {
		return ""
	}
	logs, err := readLogs(ctx, m.dep, id, m.cfg.FailureLogLines)
	if err != nil {
		return ""
	}
	return logs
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
	id, deployed := m.slot(node)
	return id, deployed && id != ""
}

// slot returns node's container id, empty when a redeploy failed, and
// whether node was deployed at all.
func (m *Manager) slot(node string) (string, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, c := range m.containers {
		if c.node == node {
			return c.id, true
		}
	}
	return "", false
}

// containerIDs returns the non-empty container ids in deployment order.
func (m *Manager) containerIDs() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]string, 0, len(m.containers))
	for _, c := range m.containers {
		if c.id != "" {
			out = append(out, c.id)
		}
	}
	return out
}

// PauseAll freezes every running container this manager started, leaving
// an exited one as it is. The frozen containers keep their namespaces, so
// every medium wired into them survives. Each failure is reported to report
// and the first is returned.
func (m *Manager) PauseAll(ctx context.Context, report func(string)) error {
	var errs firstError
	for _, id := range m.containerIDs() {
		state, err := m.dep.Inspect(ctx, id)
		if err != nil {
			errs.add(fmt.Errorf("pause container: %w", err), report)
			continue
		}
		if state.State != docker.StatusRunning {
			continue
		}
		if err := m.dep.Pause(ctx, id); err != nil {
			errs.add(fmt.Errorf("pause container: %w", err), report)
			continue
		}
		m.mu.Lock()
		m.paused = append(m.paused, id)
		m.mu.Unlock()
	}
	return errs.err
}

// ResumeAll thaws every container PauseAll froze. One that fails to thaw
// stays frozen, for a later ResumeAll or the teardown; each failure is
// reported to report and the first is returned.
func (m *Manager) ResumeAll(ctx context.Context, report func(string)) error {
	var errs firstError
	for _, id := range m.pausedIDs() {
		if err := m.dep.Unpause(ctx, id); err != nil {
			errs.add(fmt.Errorf("unpause container: %w", err), report)
			continue
		}
		m.thawed(id)
	}
	return errs.err
}

// pausedIDs returns the ids of the containers frozen now.
func (m *Manager) pausedIDs() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return slices.Clone(m.paused)
}

// thawed forgets that container id is frozen.
func (m *Manager) thawed(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.paused = slices.DeleteFunc(m.paused, func(p string) bool { return p == id })
}

// firstError keeps the first of a batch of errors.
type firstError struct {
	err error
}

// add reports err to report, when set, and keeps it if it is the first.
func (f *firstError) add(err error, report func(string)) {
	if report != nil {
		report(err.Error())
	}
	if f.err == nil {
		f.err = err
	}
}

// Restart restarts node's container. Docker gives it a new management veth,
// maybe a new address, so the management network is isolated again and the
// egress rules of nodes, the scenario's node list, are rewritten; the other
// nodes need not run. started reports whether the container runs again, which
// it also does when one of those later steps fails.
func (m *Manager) Restart(ctx context.Context, node string, nodes []schema.Node) (started bool, err error) {
	id, ok := m.ContainerID(node)
	if !ok {
		return false, fmt.Errorf("restart node %q: it has no container", node)
	}
	if err := m.dep.Restart(ctx, id); err != nil {
		return false, fmt.Errorf("restart container: %w", err)
	}
	if err := m.isolateManagement(ctx); err != nil {
		return true, err
	}
	return true, m.refreshEgressRules(ctx, nodes, onlyNode(node))
}

// refreshEgressRules rewrites the scenario's egress rules for nodes in one
// replacing batch, those required having to run; a no-op without EgressRules.
func (m *Manager) refreshEgressRules(ctx context.Context, nodes []schema.Node, required func(node string) bool) error {
	if m.cfg.Egress == nil {
		return nil
	}
	if err := m.applyEgressRules(ctx, nodes, required); err != nil {
		return fmt.Errorf("refresh egress rules: %w", err)
	}
	return nil
}

// isolateManagement isolates every port of the scenario's management bridge,
// so nodes reach each other only through the scenario's links; a no-op
// without EgressRules.
func (m *Manager) isolateManagement(ctx context.Context) error {
	if m.cfg.Egress == nil {
		return nil
	}
	m.mu.RLock()
	subnet := m.networkSubnet
	m.mu.RUnlock()
	if err := m.cfg.Egress.IsolateBridgePorts(ctx, subnet); err != nil {
		return fmt.Errorf("isolate management network: %w", err)
	}
	return nil
}

// Teardown stops and removes every container this manager started, all at
// once, each Docker call bounded by CleanupTimeout. When a container
// survives, it stays owned together with the boundary, network and device
// claims that confine it, so a later Teardown retries.
func (m *Manager) Teardown(ctx context.Context) error {
	m.revokeActors()
	errs, survivors := m.removeContainers(ctx)
	if survivors > 0 {
		return fmt.Errorf("%d containers survive, boundary kept: %w", survivors, errors.Join(errs...))
	}
	return errors.Join(append(errs, m.releaseScenario(ctx))...)
}

// removeContainers stops and removes every container, all at once, keeping
// the ones it could not remove, and returns the errors met and how many it
// kept.
func (m *Manager) removeContainers(ctx context.Context) ([]error, int) {
	m.mu.RLock()
	containers := append([]container(nil), m.containers...)
	m.mu.RUnlock()

	errs := make([]error, len(containers))
	removed := make([]bool, len(containers))
	var wg sync.WaitGroup
	for i, c := range containers {
		wg.Go(func() { removed[i], errs[i] = m.removeContainer(ctx, c.id) })
	}
	wg.Wait()
	var kept []container
	for i, c := range containers {
		if !removed[i] {
			kept = append(kept, c)
		}
	}
	m.mu.Lock()
	m.containers = kept
	m.mu.Unlock()
	return errs, len(kept)
}

// removeContainer stops and removes container id, if any, and reports whether
// it is gone.
func (m *Manager) removeContainer(ctx context.Context, id string) (bool, error) {
	if id == "" {
		return true, nil
	}
	// A frozen container is thawed first, so it gets the stop's grace period
	thawErr := m.thaw(ctx, id)
	// A failed graceful stop is reported; the forced remove still runs
	stopErr := m.cleanup(ctx, id, m.dep.Stop)
	if err := m.cleanup(ctx, id, m.dep.Remove); err != nil {
		return false, errors.Join(stopErr, err, thawErr)
	}
	return true, stopErr
}

// releaseScenario removes the boundary and network that confined the
// containers, releases their devices and forgets the deploy's state.
func (m *Manager) releaseScenario(ctx context.Context) error {
	m.mu.RLock()
	networkID := m.networkID
	m.mu.RUnlock()

	var errs []error
	if m.cfg.Egress != nil {
		if err := m.cfg.Egress.Teardown(ctx, m.scenarioID); err != nil {
			errs = append(errs, err)
		}
	}
	if networkID != "" {
		if err := m.cleanup(ctx, networkID, m.dep.RemoveNetwork); err != nil {
			errs = append(errs, err)
		}
	}
	m.cfg.DeviceClaims.release(m.scenarioID)
	m.mu.Lock()
	m.networkID, m.networkSubnet = "", ""
	m.pinned = nil
	m.mu.Unlock()
	return errors.Join(errs...)
}

// thaw unpauses container id if PauseAll froze it. Its error matters only
// if the container then survives the removal.
func (m *Manager) thaw(ctx context.Context, id string) error {
	if !slices.Contains(m.pausedIDs(), id) {
		return nil
	}
	if err := m.cleanup(ctx, id, m.dep.Unpause); err != nil {
		return fmt.Errorf("unpause container: %w", err)
	}
	m.thawed(id)
	return nil
}

// cleanup runs one Docker cleanup call on id, bounded by CleanupTimeout when
// it is positive.
func (m *Manager) cleanup(ctx context.Context, id string, call func(context.Context, string) error) error {
	if m.cfg.CleanupTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, m.cfg.CleanupTimeout)
		defer cancel()
	}
	return call(ctx, id)
}

// rollback tears down a failed deploy and returns cause, joined with what the
// teardown could not undo. It outlives ctx's cancellation.
func (m *Manager) rollback(ctx context.Context, cause error) error {
	if err := m.Teardown(context.WithoutCancel(ctx)); err != nil {
		return errors.Join(cause, fmt.Errorf("rollback: %w", err))
	}
	return cause
}

// RedeployNode replaces node's container with a fresh one built from node
// and returns its id. allNodes is the scenario's node list: every running
// node's egress rule is rewritten, since the new container may get a new
// address. An error with an id means the new container runs but a later step
// failed; with an empty id, there is none.
func (m *Manager) RedeployNode(ctx context.Context, node schema.Node, allNodes []schema.Node, links []schema.Link, buses []schema.Bus, layout Layout) (string, error) {
	newID, err := m.redeploy(ctx, node, allNodes, links, buses, layout)
	if err != nil {
		return newID, fmt.Errorf("redeploy node %q: %w", node.Name, err)
	}
	return newID, nil
}

// redeploy is RedeployNode without the node's name on its errors.
func (m *Manager) redeploy(ctx context.Context, node schema.Node, allNodes []schema.Node, links []schema.Link, buses []schema.Bus, layout Layout) (string, error) {
	oldID, deployed := m.slot(node.Name)
	if !deployed {
		return "", errors.New("node was not deployed")
	}
	if err := m.pinHosts(ctx, []schema.Node{node}); err != nil {
		return "", err
	}
	spec, err := m.specFor(ctx, node, allNodes, links, buses, layout)
	if err != nil {
		return "", err
	}
	if oldID != "" {
		if err := m.dep.Remove(ctx, oldID); err != nil {
			return "", fmt.Errorf("remove old container: %w", err)
		}
	}
	newID, err := m.replaceContainer(ctx, node.Name, spec)
	if err != nil {
		return "", err
	}
	m.recordSeeds(ctx, node.Name, spec.Files)
	if err := m.isolateManagement(ctx); err != nil {
		return newID, err
	}
	return newID, m.refreshEgressRules(ctx, allNodes, onlyNode(node.Name))
}

// replaceContainer starts spec and records it as node's container. When a
// Teardown forgot node meanwhile, the new container is removed instead.
func (m *Manager) replaceContainer(ctx context.Context, node string, spec docker.ContainerSpec) (string, error) {
	newID, err := m.dep.Deploy(ctx, spec)
	m.mu.Lock()
	current := false
	for i := range m.containers {
		if m.containers[i].node == node {
			m.containers[i].id, current = newID, true
		}
	}
	m.mu.Unlock()
	if err != nil {
		return "", err
	}
	if !current {
		err := errors.New("the scenario was torn down meanwhile")
		if rerr := m.cleanup(context.WithoutCancel(ctx), newID, m.dep.Remove); rerr != nil {
			err = errors.Join(err, rerr)
		}
		return "", err
	}
	return newID, nil
}
