package session

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"heracles/backend/domain/capture"
	"heracles/backend/domain/deployment"
	"heracles/backend/domain/medium/canbus"
	"heracles/backend/domain/medium/ethernet"
	"heracles/backend/domain/medium/wifi"
	"heracles/backend/logging"
	"heracles/backend/orchestration/events"
	"heracles/backend/schema"
)

// opContext bounds an operation by ctx and by the session's run, so a
// teardown cancels the operation it would otherwise wait for; it carries the
// session's logger.
func (s *Session) opContext(ctx context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(logging.IntoContext(ctx, s.logger))
	s.mu.Lock()
	run := s.watchCtx
	s.mu.Unlock()
	if run == nil {
		return ctx, cancel
	}
	stop := context.AfterFunc(run, cancel)
	return ctx, func() { stop(); cancel() }
}

// containerID returns node's container id: ErrNotRunning before the deploy,
// ErrNodeNotFound for a node without a container.
func (s *Session) containerID(node string) (string, error) {
	mgr, _ := s.deployed()
	if mgr == nil {
		return "", fmt.Errorf("scenario %q: %w", s.id, ErrNotRunning)
	}
	id, ok := mgr.ContainerID(node)
	if !ok {
		return "", s.nodeErr(node, ErrNodeNotFound)
	}
	return id, nil
}

// nodeErr wraps err with the scenario and node it concerns.
func (s *Session) nodeErr(node string, err error) error {
	return fmt.Errorf("scenario %q node %q: %w", s.id, node, err)
}

// RestartNode restarts a single node's container. A restarted container gets
// a fresh network namespace, so the node's links, radios and CAN buses are
// wired again afterwards. A failed restart leaves the links as they are;
// RemoveNode rebuilds a node the restart left without a container.
func (s *Session) RestartNode(ctx context.Context, node string) error {
	ctx, cancel := s.opContext(ctx)
	defer cancel()
	s.ops.Lock()
	defer s.ops.Unlock()
	mgr, target, links, err := s.rebuildable(node)
	if err != nil {
		return err
	}
	id, err := s.containerID(node)
	if err != nil {
		return err
	}

	s.quietExit(node)
	if err := mgr.Restart(ctx, id, s.sc.Nodes); err != nil {
		return fmt.Errorf("scenario %q: restart node %q: %w", s.id, node, err)
	}
	// The stop ended the log stream and the exit watch: start both again
	s.containerStarted(node, id)
	return s.rewireNode(ctx, "restart", mgr, target, links)
}

// RemoveNode rebuilds one node's container from the session's definition
// and rewires its media; for a vm node it then waits for the guest. It needs
// no namespace of the old container, so it also rebuilds a node that exited
// or whose restart failed.
func (s *Session) RemoveNode(ctx context.Context, node string) error {
	ctx, cancel := s.opContext(ctx)
	defer cancel()
	s.ops.Lock()
	defer s.ops.Unlock()
	mgr, target, links, err := s.rebuildable(node)
	if err != nil {
		return err
	}

	s.Emit(events.EventInfo, "removing "+node)
	// The rebuilt container reads its files from the snapshot again
	s.noteSourceChanges(ctx, "rebuilding "+node)
	s.quietExit(node)
	newID, err := mgr.RedeployNode(ctx, target, s.sc.Nodes, s.sc.Links, s.sc.Buses, s.layout([]schema.Node{target}))
	if err != nil {
		err = DockerError(err)
		s.Emit(events.EventError, fmt.Sprintf("remove node %q: %v", node, err))
		return fmt.Errorf("scenario %q: %w", s.id, err)
	}
	// A new container: its log starts from the first line
	s.containerStarted(node, newID)
	if err := s.rewireNode(ctx, "remove", mgr, target, links); err != nil {
		return err
	}

	if target.Runtime == schema.RuntimeVM {
		s.Emit(events.EventInfo, fmt.Sprintf("waiting for guest %q", node))
		if err := DockerError(mgr.WaitReady(ctx, node, s.readyTimeout, s.readyInterval)); err != nil {
			s.Emit(events.EventError, fmt.Sprintf("remove node %q: %v", node, err))
			return fmt.Errorf("scenario %q: %w", s.id, err)
		}
		s.Emit(events.EventInfo, fmt.Sprintf("guest %q ready", node))
	}
	s.Emit(events.EventInfo, "removed and rebuilt "+node)
	return nil
}

// StopNode disconnects a single node's links, then stops its container. A
// failed stop wires the node back.
func (s *Session) StopNode(ctx context.Context, node string) error {
	ctx, cancel := s.opContext(ctx)
	defer cancel()
	s.ops.Lock()
	defer s.ops.Unlock()
	mgr, _, links, err := s.rebuildable(node)
	if err != nil {
		return err
	}
	id, err := s.containerID(node)
	if err != nil {
		return err
	}

	// Disconnect while the original namespace is still there
	if err := s.disconnectWired(ctx, node, links); err != nil {
		return fmt.Errorf("scenario %q: disconnect node %q: %w", s.id, node, err)
	}
	s.quietExit(node)
	if err := s.deployer.Stop(ctx, id); err != nil {
		// The container still runs: wire it back and watch it again
		_, ethernetMgr := s.deployed()
		restoreErr := s.rewireLinks(ctx, mgr, ethernetMgr, node, links)
		s.watchExit(node, id)
		return errors.Join(fmt.Errorf("scenario %q: stop node %q: %w", s.id, node, err), restoreErr)
	}
	return nil
}

// rebuildable returns the running scenario's deployment manager, node and
// the links it carries, refusing a scenario that is not running, an unknown
// node, a node holding host hardware (a hardware port or a real radio), and
// a node linked to a hardware node, whose claimed port cannot follow a new
// namespace.
func (s *Session) rebuildable(node string) (*deployment.Manager, schema.Node, []schema.Link, error) {
	s.mu.Lock()
	ph, mgr := s.ph, s.mgr
	s.mu.Unlock()
	if ph != PhaseRunning {
		return nil, schema.Node{}, nil, fmt.Errorf("scenario %q: %w", s.id, ErrNotRunning)
	}
	target, ok := findNode(s.sc.Nodes, node)
	if !ok {
		return nil, schema.Node{}, nil, s.nodeErr(node, ErrNodeNotFound)
	}
	if target.HoldsHostHardware() {
		return nil, schema.Node{}, nil, s.nodeErr(node, ErrHardwareNode)
	}
	links := nodeLinks(s.sc.Links, node)
	for _, l := range links {
		for _, peer := range []string{l.A.Node, l.B.Node} {
			if p, ok := findNode(s.sc.Nodes, peer); ok && p.Hardware != nil {
				return nil, schema.Node{}, nil, fmt.Errorf("scenario %q node %q is linked to hardware node %q: %w", s.id, node, peer, ErrHardwareNode)
			}
		}
	}
	return mgr, target, links, nil
}

// rewireNode reconnects a node that got a fresh namespace to every medium:
// its links, its radios and its CAN buses. verb names the operation in the
// events and errors.
func (s *Session) rewireNode(ctx context.Context, verb string, mgr *deployment.Manager, target schema.Node, links []schema.Link) error {
	_, ethernetMgr := s.deployed()
	node := target.Name
	fail := func(what string, err error) error {
		s.Emit(events.EventError, fmt.Sprintf("%s node %q: %s: %v", verb, node, what, err))
		return fmt.Errorf("scenario %q: %s node %q: %s: %w", s.id, verb, node, what, err)
	}
	if err := s.rewireLinks(ctx, mgr, ethernetMgr, node, links); err != nil {
		return fail("rewire", err)
	}
	if slices.ContainsFunc(target.Interfaces, schema.Interface.Wireless) {
		s.Emit(events.EventInfo, "reapplying wifi for "+node)
		if err := reapplyWifi(ctx, mgr, s.wifiMgr, node); err != nil {
			return fail("reapply wifi", err)
		}
	}
	if err := s.rewireCanBuses(ctx, mgr, s.canMgr, node); err != nil {
		return fail("rewire CAN bus", err)
	}
	return nil
}

// rewireLinks wires node's links again after an operation handed it a fresh
// namespace: the old veth pairs are dropped by node name, the old namespace
// may be gone, then wired through the namespaces of node and its peers, and
// their captures restart. A node carrying no links is a no-op.
func (s *Session) rewireLinks(ctx context.Context, mgr *deployment.Manager, ethernetMgr *ethernet.Manager, node string, links []schema.Link) error {
	if len(links) == 0 {
		return nil
	}
	if err := ethernetMgr.RemoveNodeLinks(ctx, node); err != nil {
		return fmt.Errorf("node %q: unwire old links: %w", node, err)
	}
	netnsByNode, err := mgr.Namespaces(ctx, memberNodes(links, nil))
	if err != nil {
		return fmt.Errorf("rewire node %q: %w", node, err)
	}
	if err := ethernetMgr.AttachNode(ctx, node, netnsByNode, s.progress); err != nil {
		return err
	}
	// The recreated veths ended their captures on both ends
	s.recapture(ctx, ethernetMgr.NodeLinks(node), netnsByNode)
	return nil
}

// reapplyWifi places node's radios again in its new namespace.
func reapplyWifi(ctx context.Context, mgr *deployment.Manager, wifiMgr *wifi.Manager, node string) error {
	netns, err := mgr.Namespaces(ctx, []string{node})
	if err != nil {
		return fmt.Errorf("reapply wifi node %q: %w", node, err)
	}
	return wifiMgr.Reapply(ctx, node, netns[node])
}

// rewireCanBuses rebuilds every CAN bus node belongs to after node got a
// fresh namespace. A bus's relay spans all its members, so every member of
// those buses is briefly disconnected and wired again; a node on no CAN bus
// is a no-op.
func (s *Session) rewireCanBuses(ctx context.Context, mgr *deployment.Manager, canMgr *canbus.Manager, node string) error {
	busIdx, members, err := canMgr.RemoveNodeBuses(ctx, node)
	if err != nil {
		s.Emit(events.EventWarning, fmt.Sprintf("node %q: unwire old CAN bus: %v", node, err))
	}
	if len(busIdx) == 0 {
		return nil
	}
	netnsByNode, err := mgr.Namespaces(ctx, members)
	if err != nil {
		return fmt.Errorf("rewire CAN buses for node %q: %w", node, err)
	}
	return canMgr.AttachBuses(ctx, busIdx, netnsByNode)
}

// disconnectWired stops the captures on links and removes node's wired
// links. It needs no namespace of node's, so it also serves a container that
// exited.
func (s *Session) disconnectWired(ctx context.Context, node string, links []schema.Link) error {
	if s.captures != nil {
		// Captures are keyed by endpoint, so no namespace is needed
		names := make(map[string]string)
		for _, l := range links {
			names[l.A.Node] = ""
			names[l.B.Node] = ""
		}
		s.captures.StopTargets(capture.Targets(links, names))
	}
	if _, ethernetMgr := s.deployed(); ethernetMgr != nil {
		return ethernetMgr.RemoveNodeLinks(ctx, node)
	}
	return nil
}

// Pause freezes every container of a running scenario in place. The
// containers keep their namespaces, so links, radios, CAN interfaces, lent
// ports and captures stay as they are; their exit watches and log streams
// stay open. The run notes the moment.
func (s *Session) Pause(ctx context.Context) error {
	ctx, cancel := s.opContext(ctx)
	defer cancel()
	s.ops.Lock()
	defer s.ops.Unlock()
	mgr, err := s.enter(PhaseRunning, PhasePausing, ErrNotRunning)
	if err != nil {
		return err
	}
	s.Emit(events.EventInfo, "pausing")

	if err := mgr.PauseAll(ctx, s.warnPrefixed("pause: ")); err != nil {
		err = DockerError(fmt.Errorf("scenario %q: pause: %w", s.id, err))
		s.fail(fmt.Sprintf("paused with errors: %v", err), err)
		return err
	}
	s.noteInRun(ctx, "scenario paused at "+time.Now().UTC().Format(time.RFC3339Nano))
	s.transition(PhasePaused, events.EventInfo, "paused")
	return nil
}

// Resume thaws every container of a paused scenario; the run notes the
// moment.
func (s *Session) Resume(ctx context.Context) error {
	ctx, cancel := s.opContext(ctx)
	defer cancel()
	s.ops.Lock()
	defer s.ops.Unlock()
	mgr, err := s.enter(PhasePaused, PhaseStarting, ErrNotPaused)
	if err != nil {
		return err
	}
	s.Emit(events.EventInfo, "resuming")

	if err := mgr.ResumeAll(ctx, s.warnPrefixed("resume: ")); err != nil {
		err = DockerError(fmt.Errorf("scenario %q: resume: %w", s.id, err))
		s.fail(fmt.Sprintf("resume failed: %v", err), err)
		return err
	}
	s.noteInRun(ctx, "scenario resumed at "+time.Now().UTC().Format(time.RFC3339Nano))
	s.transition(PhaseRunning, events.EventInfo, "running")
	return nil
}

// enter moves the session from phase from to phase to and returns its
// deployment manager; in any other phase it fails with notIn.
func (s *Session) enter(from, to Phase, notIn error) (*deployment.Manager, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ph != from {
		return nil, fmt.Errorf("scenario %q: %w", s.id, notIn)
	}
	s.ph = to
	return s.mgr, nil
}

// warnPrefixed returns a reporter emitting each message as a warning,
// after prefix.
func (s *Session) warnPrefixed(prefix string) func(string) {
	return func(msg string) { s.Emit(events.EventWarning, prefix+msg) }
}

// findNode returns the node of nodes named name.
func findNode(nodes []schema.Node, name string) (schema.Node, bool) {
	i := slices.IndexFunc(nodes, func(n schema.Node) bool { return n.Name == name })
	if i < 0 {
		return schema.Node{}, false
	}
	return nodes[i], true
}

// nodeLinks returns the links of links touching node name.
func nodeLinks(links []schema.Link, name string) []schema.Link {
	var out []schema.Link
	for _, l := range links {
		if l.A.Node == name || l.B.Node == name {
			out = append(out, l)
		}
	}
	return out
}

// resolveNamespaces returns the network namespace of every node on links or
// on a CAN bus of buses, nil when there is none.
func resolveNamespaces(ctx context.Context, mgr *deployment.Manager, links []schema.Link, buses []schema.Bus) (map[string]string, error) {
	nodes := memberNodes(links, buses)
	if len(nodes) == 0 {
		return nil, nil
	}
	return mgr.Namespaces(ctx, nodes)
}

// memberNodes returns the nodes on links and on the CAN buses of buses, once
// each, in first-seen order.
func memberNodes(links []schema.Link, buses []schema.Bus) []string {
	var nodes []string
	seen := make(map[string]bool)
	add := func(name string) {
		if !seen[name] {
			seen[name] = true
			nodes = append(nodes, name)
		}
	}
	for _, l := range links {
		add(l.A.Node)
		add(l.B.Node)
	}
	for _, b := range buses {
		if b.Kind != schema.BusKindCAN {
			continue
		}
		for _, name := range b.Members {
			add(name)
		}
	}
	return nodes
}

// addrInGuestNodes marks the nodes whose addresses are set inside the guest,
// the vm nodes, which the wired medium leaves unaddressed.
func addrInGuestNodes(nodes []schema.Node) map[string]bool {
	out := make(map[string]bool)
	for _, n := range nodes {
		if n.Runtime == schema.RuntimeVM {
			out[n.Name] = true
		}
	}
	return out
}
