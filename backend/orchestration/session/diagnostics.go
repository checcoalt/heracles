package session

import (
	"cmp"
	"context"
	"fmt"
	"slices"

	"heracles/backend/domain/medium/ethernet"
	"heracles/backend/schema"
)

// Status returns a snapshot of the scenario: its declared nodes and links,
// its phase and, once deployed, each node's container state. A node whose
// container is missing or cannot be inspected is "gone".
func (s *Session) Status(ctx context.Context) Status {
	st := declaredStatus(s.id, s.sc)
	st.Phase = s.Phase().String()
	mgr, _ := s.deployed()
	if mgr == nil {
		return st
	}
	for i := range st.Nodes {
		n := &st.Nodes[i]
		id, ok := mgr.ContainerID(n.Name)
		if !ok {
			n.State = "gone"
			continue
		}
		cs, err := s.deployer.Inspect(ctx, id)
		if err != nil {
			n.State = "gone"
			continue
		}
		n.State, n.Health, n.ExitCode, n.IP = string(cs.State), cs.Health, cs.ExitCode, cs.IP
	}
	return st
}

// Metrics reports node's container resource usage.
func (s *Session) Metrics(ctx context.Context, node string) (NodeMetrics, error) {
	id, err := s.containerID(node)
	if err != nil {
		return NodeMetrics{}, err
	}
	m, err := s.deployer.Stats(ctx, id)
	if err != nil {
		return NodeMetrics{}, s.nodeErr(node, err)
	}
	return NodeMetrics{
		Node:          node,
		CPUPercent:    m.CPUPercent,
		MemBytes:      m.MemBytes,
		MemLimitBytes: m.MemLimitBytes,
		NetRxBytes:    m.NetRxBytes,
		NetTxBytes:    m.NetTxBytes,
		UptimeSeconds: m.UptimeSeconds,
	}, nil
}

// LinkDiagnostics reports the kernel packet counters of node's iface, read
// in its container's namespace.
func (s *Session) LinkDiagnostics(ctx context.Context, node, iface string) (LinkDiagnostics, error) {
	id, err := s.containerID(node)
	if err != nil {
		return LinkDiagnostics{}, err
	}
	nsPath, err := s.deployer.Netns(ctx, id)
	if err != nil {
		return LinkDiagnostics{}, s.nodeErr(node, err)
	}
	stats, err := s.linker.Statistics(ctx, ethernet.IfaceRef{Netns: nsPath, Iface: iface})
	if err != nil {
		return LinkDiagnostics{}, s.nodeErr(node, err)
	}
	return LinkDiagnostics{
		TxPackets: stats.TxPackets,
		RxPackets: stats.RxPackets,
		TxDropped: stats.TxDropped,
		RxDropped: stats.RxDropped,
	}, nil
}

// SignalDiagnostics reports the current value of the signal signalID on the
// signal bus, or ErrSignalNotFound.
func (s *Session) SignalDiagnostics(signalID string) (SignalDiagnostics, error) {
	value, seq, ok := s.sigMgr.Read(signalID)
	if !ok {
		return SignalDiagnostics{}, fmt.Errorf("scenario %q signal %q: %w", s.id, signalID, ErrSignalNotFound)
	}
	return SignalDiagnostics{Value: value, Seq: seq}, nil
}

// Summarize builds the listing entry of scenario id from its descriptor;
// Revision, GitHubRepository, Phase and UpdatedAt are left to the caller,
// which owns the sources and the live sessions.
func Summarize(id string, sc *schema.Scenario) Summary {
	return Summary{
		ID:            id,
		NodeCount:     len(sc.Nodes),
		LinkCount:     len(sc.Links),
		SignalCount:   len(sc.Signals),
		Name:          sc.Name,
		Description:   sc.Description,
		Icon:          sc.Icon,
		RuntimeCounts: countRuntimes(sc.Nodes),
		NodeTypes:     countNodeTypes(sc.Nodes),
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

// countRuntimes tallies nodes by runtime kind, most numerous first, ties in
// name order.
func countRuntimes(nodes []schema.Node) []RuntimeCount {
	tally := make(map[string]int)
	for _, n := range nodes {
		tally[string(n.Runtime)]++
	}
	counts := make([]RuntimeCount, 0, len(tally))
	for runtime, count := range tally {
		counts = append(counts, RuntimeCount{Runtime: runtime, Count: count})
	}
	slices.SortFunc(counts, func(a, b RuntimeCount) int {
		return cmp.Or(cmp.Compare(b.Count, a.Count), cmp.Compare(a.Runtime, b.Runtime))
	})
	return counts
}

// declaredStatus is the part of scenario id's Status its descriptor sc
// gives: the nodes with their images and the links as node pairs.
func declaredStatus(id string, sc *schema.Scenario) Status {
	st := Status{ScenarioID: id}
	for _, n := range sc.Nodes {
		st.Nodes = append(st.Nodes, NodeStatus{Name: n.Name, Image: n.Image.Display()})
	}
	for _, l := range sc.Links {
		st.Links = append(st.Links, LinkStatus{A: l.A.Node, B: l.B.Node})
	}
	return st
}
