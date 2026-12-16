package session

import (
	"context"
	"errors"
	"fmt"
	"time"

	"heracles/backend/domain/deployment"
	"heracles/backend/orchestration/events"
)

// containersStarted hands every container mgr runs to containerStarted, once
// the scenario's containers have all started.
func (s *Session) containersStarted(mgr *deployment.Manager) {
	for _, n := range s.sc.Nodes {
		if id, ok := mgr.ContainerID(n.Name); ok {
			s.containerStarted(n.Name, id)
		}
	}
}

// containerStarted begins following node's container, at deploy and again
// after a restart or redeploy: its log goes into the run and its exit is
// watched. A pause freezes the container without ending either.
func (s *Session) containerStarted(node, containerID string) {
	s.followLog(node, containerID)
	s.watchExit(node, containerID)
}

// watchExit waits, in the background, for node's container to stop and
// reports the stop as a node exit unless the session caused it. A no-op
// before the nodes are deployed.
func (s *Session) watchExit(node, containerID string) {
	s.mu.Lock()
	ctx := s.watchCtx
	gen := s.exitGen[node]
	s.mu.Unlock()
	if ctx == nil {
		return
	}
	go func() {
		code, err := s.deployer.Wait(ctx, containerID)
		s.containerStopped(ctx, node, gen, code, err)
	}()
}

// quietExit marks node's coming stop as the session's own doing -- a stop,
// restart or redeploy -- so the watcher it wakes stays silent.
func (s *Session) quietExit(node string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.exitGen == nil {
		s.exitGen = make(map[string]uint64)
	}
	s.exitGen[node]++
}

// quietExits marks every node's coming stop as the session's own doing: a
// teardown or a rollback stops them all.
func (s *Session) quietExits() {
	for _, n := range s.sc.Nodes {
		s.quietExit(n.Name)
	}
}

// exitIsCurrent reports whether a watcher of node armed at generation gen
// still speaks for it: no quietExit since, and the session still running.
func (s *Session) exitIsCurrent(ctx context.Context, node string, gen uint64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.exitGen[node] == gen && ctx.Err() == nil
}

// containerStopped reports node's container stopping, seen by a watcher
// armed at generation gen: it disconnects the node's links, records the exit
// in the run, then announces it. A stale watcher reports nothing.
func (s *Session) containerStopped(ctx context.Context, node string, gen uint64, code int, err error) {
	if !s.exitIsCurrent(ctx, node, gen) {
		return
	}
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			s.Emit(events.EventWarning, fmt.Sprintf("node %q: cannot watch its container: %v", node, err))
		}
		return
	}
	// Recheck under the operation lock: a delayed watcher must not disconnect a replacement
	s.ops.Lock()
	defer s.ops.Unlock()
	if !s.exitIsCurrent(ctx, node, gen) {
		return
	}
	if _, ethernetMgr := s.deployed(); ethernetMgr != nil {
		if err := s.disconnectWired(ctx, node, ethernetMgr.NodeLinks(node)); err != nil {
			s.Emit(events.EventWarning, fmt.Sprintf("node %q: disconnect after exit: %v", node, err))
		}
	}
	// Recorded before it is announced, so a reader woken by the event finds it in the run
	if s.run != nil {
		if err := s.run.RecordNodeExit(ctx, node, code, time.Now()); err != nil {
			s.observerWarning(err.Error())
		}
	}
	kind := events.EventWarning
	if code == 0 {
		kind = events.EventInfo
	}
	s.Emit(kind, fmt.Sprintf("node %q exited with code %d (scenario continues)", node, code))
}
