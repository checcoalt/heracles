package session

import (
	"context"
	"errors"
	"fmt"
	"maps"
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

// changeContext bounds an operation that changes the running scenario. The
// client that asked for it may leave before it ends: once begun, only the
// session's teardown cancels it, so no node is left stopped or half wired.
func (s *Session) changeContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return s.opContext(context.WithoutCancel(ctx))
}

// beginChange takes the operation lock for the client's ctx and returns its
// release. It refuses a client that left while waiting for the lock.
func (s *Session) beginChange(ctx context.Context) (func(), error) {
	s.ops.Lock()
	if err := ctx.Err(); err != nil {
		s.ops.Unlock()
		return nil, fmt.Errorf("scenario %q: %w", s.id, err)
	}
	return s.ops.Unlock, nil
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
// a fresh network namespace, so the node's interfaces, links, radios and CAN
// buses are wired again afterwards, as far as its neighbours run. A failed
// restart leaves the links as they are; RemoveNode rebuilds a node the
// restart left without a container.
func (s *Session) RestartNode(ctx context.Context, node string) error {
	end, err := s.beginChange(ctx)
	if err != nil {
		return err
	}
	defer end()
	ctx, cancel := s.changeContext(ctx)
	defer cancel()
	mgr, target, links, err := s.rebuildable(node)
	if err != nil {
		return err
	}
	id, err := s.containerID(node)
	if err != nil {
		return err
	}

	s.quietExit(node)
	started, err := mgr.Restart(ctx, node, s.sc.Nodes)
	if err != nil {
		err = fmt.Errorf("scenario %q: restart node %q: %w", s.id, node, err)
	}
	if !started {
		// It runs on, or stopped for good: its watch tells which
		s.watchExit(node, id)
		return err
	}
	// The stop ended the log stream and the exit watch: start both again
	s.containerStarted(node, id)
	return errors.Join(err, s.rewireNode(ctx, "restart", mgr, target, links))
}

// RemoveNode rebuilds one node's container from the session's definition
// and rewires its media; for a vm node it then waits for the guest, and for
// an OpenPLC node it loads and starts the program, as the deploy does. It needs
// no namespace of the old container, so it also rebuilds a node that exited
// or whose restart failed.
func (s *Session) RemoveNode(ctx context.Context, node string) error {
	end, err := s.beginChange(ctx)
	if err != nil {
		return err
	}
	defer end()
	ctx, cancel := s.changeContext(ctx)
	defer cancel()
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
		err = fmt.Errorf("scenario %q: %w", s.id, err)
	}
	if newID == "" {
		return errors.Join(err, s.settleFailedRebuild(ctx, mgr, node, links))
	}
	// A new container: its log starts from the first line
	s.containerStarted(node, newID)
	if err := errors.Join(err, s.rewireNode(ctx, "remove", mgr, target, links)); err != nil {
		return err
	}
	if err := s.awaitRebuilt(ctx, mgr, target); err != nil {
		err = DockerError(err)
		s.Emit(events.EventError, fmt.Sprintf("remove node %q: %v", node, err))
		return fmt.Errorf("scenario %q: %w", s.id, err)
	}
	s.Emit(events.EventInfo, "removed and rebuilt "+node)
	return nil
}

// settleFailedRebuild follows a rebuild that started no container: an old
// container still there is watched again, and with none the node's links are
// disconnected, its neighbours keeping their interfaces.
func (s *Session) settleFailedRebuild(ctx context.Context, mgr *deployment.Manager, node string, links []schema.Link) error {
	if id, ok := mgr.ContainerID(node); ok {
		s.watchExit(node, id)
		return nil
	}
	return s.disconnectWired(ctx, node, links)
}

// awaitRebuilt brings a rebuilt node's inside up as the deploy does: it waits
// for a vm's guest and provisions an OpenPLC node's program.
func (s *Session) awaitRebuilt(ctx context.Context, mgr *deployment.Manager, target schema.Node) error {
	if target.Runtime == schema.RuntimeVM {
		s.Emit(events.EventInfo, fmt.Sprintf("waiting for guest %q", target.Name))
		if err := mgr.WaitReady(ctx, target.Name, s.readyTimeout, s.readyInterval); err != nil {
			return err
		}
		s.Emit(events.EventInfo, fmt.Sprintf("guest %q ready", target.Name))
	}
	return mgr.ProvisionOpenPLCNodes(ctx, []schema.Node{target}, s.srcDir, s.readyTimeout, s.readyInterval, s.progress)
}

// StopNode disconnects a single node's links, then stops its container; its
// neighbours keep their interfaces, without a cable. A failed stop wires the
// node back.
func (s *Session) StopNode(ctx context.Context, node string) error {
	end, err := s.beginChange(ctx)
	if err != nil {
		return err
	}
	defer end()
	ctx, cancel := s.changeContext(ctx)
	defer cancel()
	mgr, target, links, err := s.rebuildable(node)
	if err != nil {
		return err
	}
	id, err := s.containerID(node)
	if err != nil {
		return err
	}

	// Disconnect while the original namespace is still there
	_, ethernetMgr := s.deployed()
	if err := s.disconnectWired(ctx, node, links); err != nil {
		err = fmt.Errorf("scenario %q: disconnect node %q: %w", s.id, node, err)
		return errors.Join(err, s.rewireLinks(ctx, mgr, ethernetMgr, target, links))
	}
	s.quietExit(node)
	if err := s.deployer.Stop(ctx, id); err != nil {
		// The container still runs: wire it back and watch it again
		restoreErr := s.rewireLinks(ctx, mgr, ethernetMgr, target, links)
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
// its interfaces and links, its radios and its CAN buses. verb names the
// operation in the events and errors. A medium that fails does not keep the
// others from being tried; the errors are joined.
func (s *Session) rewireNode(ctx context.Context, verb string, mgr *deployment.Manager, target schema.Node, links []schema.Link) error {
	_, ethernetMgr := s.deployed()
	node := target.Name
	var errs []error
	try := func(what string, err error) {
		if err == nil {
			return
		}
		s.Emit(events.EventError, fmt.Sprintf("%s node %q: %s: %v", verb, node, what, err))
		errs = append(errs, fmt.Errorf("scenario %q: %s node %q: %s: %w", s.id, verb, node, what, err))
	}
	try("rewire", s.rewireLinks(ctx, mgr, ethernetMgr, target, links))
	if slices.ContainsFunc(target.Interfaces, schema.Interface.Wireless) {
		s.Emit(events.EventInfo, "reapplying wifi for "+node)
		try("reapply wifi", reapplyWifi(ctx, mgr, s.wifiMgr, node))
	}
	try("rewire CAN bus", s.rewireCanBuses(ctx, mgr, s.canMgr, node))
	return errors.Join(errs...)
}

// rewireLinks gives target its wired interfaces again after an operation
// handed it a fresh namespace, wires the links whose other node runs, and
// restarts their captures. The other links stay out until that node is
// restarted, both ends' interfaces without a cable.
func (s *Session) rewireLinks(ctx context.Context, mgr *deployment.Manager, ethernetMgr *ethernet.Manager, target schema.Node, links []schema.Link) error {
	if len(links) == 0 && !hasWired(target) {
		return nil
	}
	node := target.Name
	netnsByNode, lookupErr := namespacesAround(ctx, mgr, node, memberNodes(links, nil))
	if _, ok := netnsByNode[node]; !ok {
		return errors.Join(lookupErr, ethernetMgr.DetachNode(ctx, node, netnsByNode))
	}
	if err := ethernetMgr.AttachNode(ctx, node, netnsByNode, s.progress); err != nil {
		return errors.Join(lookupErr, err)
	}
	// The recreated veths ended their captures on both ends
	wired := slices.DeleteFunc(ethernetMgr.NodeLinks(node), func(l schema.Link) bool {
		return netnsByNode[l.A.Node] == "" || netnsByNode[l.B.Node] == ""
	})
	s.recapture(ctx, wired, netnsByNode)
	return lookupErr
}

// namespacesAround returns the namespaces of node and of those of peers that
// run. A node that does not run is an error, joined with the failed lookups;
// the map holds what was found.
func namespacesAround(ctx context.Context, mgr *deployment.Manager, node string, peers []string) (map[string]string, error) {
	names := peers
	if !slices.Contains(names, node) {
		names = append(slices.Clone(peers), node)
	}
	netnsByNode, err := mgr.RunningNamespaces(ctx, names)
	if _, ok := netnsByNode[node]; !ok && err == nil {
		err = fmt.Errorf("node %q: its container is not running", node)
	}
	return netnsByNode, err
}

// hasWired reports whether n declares a wired interface.
func hasWired(n schema.Node) bool {
	return slices.ContainsFunc(n.Interfaces, func(i schema.Interface) bool { return !i.Wireless() })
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
// fresh namespace. A bus's relay spans all its members, so every running
// member of those buses is briefly disconnected and wired again; one that is
// stopped joins when its own restart rebuilds the bus. A node on no CAN bus is
// a no-op.
func (s *Session) rewireCanBuses(ctx context.Context, mgr *deployment.Manager, canMgr *canbus.Manager, node string) error {
	busIdx, members, err := canMgr.RemoveNodeBuses(ctx, node)
	if err != nil {
		s.Emit(events.EventWarning, fmt.Sprintf("node %q: unwire old CAN bus: %v", node, err))
	}
	if len(busIdx) == 0 {
		return nil
	}
	netnsByNode, err := namespacesAround(ctx, mgr, node, members)
	return errors.Join(err, canMgr.AttachBuses(ctx, busIdx, netnsByNode))
}

// disconnectWired stops the captures on links, node's links, and removes
// node's interfaces and cables; its running neighbours keep their interfaces,
// without a cable. It needs no namespace of node's, so it also serves a
// container that exited.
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
	mgr, ethernetMgr := s.deployed()
	if ethernetMgr == nil {
		return nil
	}
	peers := slices.DeleteFunc(memberNodes(links, nil), func(peer string) bool { return peer == node })
	netnsByNode, err := mgr.RunningNamespaces(ctx, peers)
	return errors.Join(err, ethernetMgr.DetachNode(ctx, node, netnsByNode))
}

// Pause freezes every container of a running scenario in place. The
// containers keep their namespaces, so links, radios, CAN interfaces, lent
// ports and captures stay as they are; their exit watches and log streams
// stay open. The run notes the moment.
func (s *Session) Pause(ctx context.Context) error {
	end, err := s.beginChange(ctx)
	if err != nil {
		return err
	}
	defer end()
	ctx, cancel := s.changeContext(ctx)
	defer cancel()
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
	end, err := s.beginChange(ctx)
	if err != nil {
		return err
	}
	defer end()
	ctx, cancel := s.changeContext(ctx)
	defer cancel()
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

// resolveNamespaces returns the network namespace of every node sc's media
// reach: those on links or on a CAN bus, which must run, and those that only
// declare interfaces, a lone radio included, left out when they already exited.
func resolveNamespaces(ctx context.Context, mgr *deployment.Manager, sc *schema.Scenario) (map[string]string, error) {
	members := memberNodes(sc.Links, sc.Buses)
	netnsByNode, err := mgr.Namespaces(ctx, members)
	if err != nil {
		return nil, err
	}
	var others []string
	for _, n := range sc.Nodes {
		if len(n.Interfaces) > 0 && !slices.Contains(members, n.Name) {
			others = append(others, n.Name)
		}
	}
	unlinked, err := mgr.RunningNamespaces(ctx, others)
	if err != nil {
		return nil, err
	}
	maps.Copy(netnsByNode, unlinked)
	return netnsByNode, nil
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
