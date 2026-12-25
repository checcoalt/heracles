package session

import (
	"cmp"
	"context"
	"fmt"
	"slices"

	"heracles/backend/domain/deployment"
	"heracles/backend/schema"
)

// Status returns a snapshot of the scenario: its phase, why it failed, its run and
// its nodes, each with its container's state once deployed; a node whose container
// is missing is "gone". A container that cannot be inspected for any other reason
// is the error.
func (s *Session) Status(ctx context.Context) (Status, error) {
	s.mu.Lock()
	st, mgr := Status{Phase: s.ph}, s.mgr
	if s.ph == PhaseFailed {
		st.Failure = s.failure.Error()
	}
	if s.run != nil {
		st.RunID = s.run.ID
	}
	nodes := s.cfg.Scenario.Nodes
	s.mu.Unlock()
	for _, n := range nodes {
		node := NodeStatus{Name: n.Name}
		if mgr != nil {
			var err error
			if node, err = s.nodeStatus(ctx, mgr, n.Name); err != nil {
				return Status{}, s.nodeErr(n.Name, err)
			}
		}
		st.Nodes = append(st.Nodes, node)
	}
	return st, nil
}

// nodeStatus reads the state of node's container.
func (s *Session) nodeStatus(ctx context.Context, mgr *deployment.Manager, node string) (NodeStatus, error) {
	gone := NodeStatus{Name: node, State: "gone"}
	id, ok := mgr.ContainerID(node)
	if !ok {
		return gone, nil
	}
	c, err := s.cfg.Deployer.Inspect(ctx, id)
	if deployment.ContainerGone(err) {
		return gone, nil
	}
	return NodeStatus{Name: node, Image: c.Image, State: string(c.State), Health: c.Health, ExitCode: c.ExitCode, IP: c.IP}, err
}

// Metrics reports node's container resource usage.
func (s *Session) Metrics(ctx context.Context, node string) (NodeMetrics, error) {
	id, err := s.containerID(node)
	if err != nil {
		return NodeMetrics{}, err
	}
	m, err := s.cfg.Deployer.Stats(ctx, id)
	if err != nil {
		return NodeMetrics{}, s.nodeErr(node, err)
	}
	return NodeMetrics{
		Node:          node,
		CPUPercent:    m.CPUPercent,
		MemBytes:      m.MemBytes,
		MemLimitBytes: m.MemLimitBytes,
		UptimeSeconds: m.UptimeSeconds,
	}, nil
}

// SignalDiagnostics reports the current value of the signal signalID on the
// signal bus: ErrNotRunning before the nodes are deployed, ErrSignalNotFound for
// one the scenario lacks.
func (s *Session) SignalDiagnostics(signalID string) (SignalDiagnostics, error) {
	if s.deployed() == nil {
		return SignalDiagnostics{}, fmt.Errorf("scenario %q: %w", s.cfg.ID, ErrNotRunning)
	}
	value, seq, ok := s.sigMgr.Read(signalID)
	if !ok {
		return SignalDiagnostics{}, fmt.Errorf("scenario %q signal %q: %w", s.cfg.ID, signalID, ErrSignalNotFound)
	}
	return SignalDiagnostics{Value: value, Seq: seq}, nil
}

// Summarize builds the listing entry of scenario id from its descriptor;
// Revision, GitHubRepository, Phase and UpdatedAt are left to the caller,
// which owns the sources and the live sessions.
func Summarize(id string, sc *schema.Scenario) Summary {
	return Summary{
		ID:          id,
		LinkCount:   len(sc.Links),
		Name:        sc.Name,
		Description: sc.Description,
		Icon:        sc.Icon,
		NodeTypes:   countNodeTypes(sc.Nodes),
	}
}

// countNodeTypes tallies nodes by library node type, most numerous first,
// ties in type id order; each type carries its first node's category.
func countNodeTypes(nodes []schema.Node) []NodeTypeCount {
	index := make(map[string]int)
	var counts []NodeTypeCount
	for _, n := range nodes {
		i, ok := index[n.Type]
		if !ok {
			i = len(counts)
			index[n.Type] = i
			counts = append(counts, NodeTypeCount{Type: n.Type, Category: n.Category})
		}
		counts[i].Count++
	}
	slices.SortFunc(counts, func(a, b NodeTypeCount) int {
		return cmp.Or(cmp.Compare(b.Count, a.Count), cmp.Compare(a.Type, b.Type))
	})
	return counts
}
