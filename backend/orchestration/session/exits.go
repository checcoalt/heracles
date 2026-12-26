package session

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"heracles/backend/domain/deployment"
)

// containersStarted begins following every container mgr runs, once the scenario's
// containers have all started: its log goes into the run and its exit is watched. A
// pause freezes a container without ending either.
func (s *Session) containersStarted(mgr *deployment.Manager) {
	for _, n := range s.cfg.Scenario.Nodes {
		if id, ok := mgr.ContainerID(n.Name); ok {
			s.followLog(n.Name, id)
			s.watchExit(n.Name, id)
		}
	}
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
		code, err := s.cfg.Deployer.Wait(ctx, containerID)
		s.containerStopped(ctx, node, gen, code, err)
	}()
}

// quietExit marks node's stop as the session's own doing -- an operation on the node
// or the teardown -- so the watcher it wakes stays silent.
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
	for _, n := range s.cfg.Scenario.Nodes {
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

// containerStopped reports node's container stopping, seen by a watcher armed at
// generation gen: it records the exit in the run and announces it, then takes the node
// off its media. A stale watcher reports nothing.
func (s *Session) containerStopped(ctx context.Context, node string, gen uint64, code int, err error) {
	if !s.exitIsCurrent(ctx, node, gen) {
		return
	}
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			s.Emit(slog.LevelWarn, fmt.Sprintf("node %q: cannot watch its container: %v", node, err))
		}
		return
	}
	// Before the lock, which an operation may hold until the scenario stops; recorded
	// before it is announced, so a reader woken by the event finds it in the run
	if s.run != nil {
		s.warnObserver(s.run.RecordNodeExit(ctx, node, code, time.Now()))
	}
	level := slog.LevelWarn
	if code == 0 {
		level = slog.LevelInfo
	}
	s.Emit(level, fmt.Sprintf("node %q exited with code %d (scenario continues)", node, code))
	s.sigMgr.NodeExited(node)

	// A replacement, started while this waited for the lock, stays wired
	s.ops.Lock()
	defer s.ops.Unlock()
	if !s.exitIsCurrent(ctx, node, gen) {
		return
	}
	if err := s.detachNode(ctx, s.deployed(), node); err != nil {
		s.warnInRun(ctx, fmt.Sprintf("node %q: detach after exit: %v", node, err))
	}
}
