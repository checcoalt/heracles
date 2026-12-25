package deployment

import (
	"context"
	"net/netip"

	"heracles/backend/adapters/netlink"
	"heracles/backend/adapters/nftables"
)

// EgressRules programs and removes one scenario's host boundary: its
// firewall rules and the isolation of its management bridge's ports.
type EgressRules interface {
	// ApplyScenarioRules replaces scenarioID's rules with the boundary of
	// network plus each node's grant, in one batch.
	ApplyScenarioRules(ctx context.Context, scenarioID string, network nftables.ScenarioNetwork, nodes []nftables.NodeEgress) error
	// Teardown removes every rule of scenarioID, also when none was applied.
	Teardown(ctx context.Context, scenarioID string) error
	// IsolatePort isolates the bridge port named port, a container's host-side
	// veth, from the bridge's other isolated ports.
	IsolatePort(ctx context.Context, port string) error
	// HostVeth names the host-side veth of the interface holding ip in the
	// namespace at netnsPath.
	HostVeth(ctx context.Context, netnsPath string, ip netip.Addr) (string, error)
}

// HostBoundary is the production EgressRules: the nftables client programs
// the firewall rules, Ports handles the management bridge.
type HostBoundary struct {
	*nftables.Client
	Ports *netlink.Client
}

// IsolatePort delegates to Ports.
func (b HostBoundary) IsolatePort(ctx context.Context, port string) error {
	return b.Ports.IsolatePort(ctx, port)
}

// HostVeth delegates to Ports.
func (b HostBoundary) HostVeth(ctx context.Context, netnsPath string, ip netip.Addr) (string, error) {
	return b.Ports.HostVeth(ctx, netnsPath, ip)
}
