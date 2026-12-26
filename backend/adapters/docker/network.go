package docker

import (
	"context"
	"errors"
	"fmt"
	"net/netip"

	"heracles/backend/logging"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"
)

// bridgeDriver is the network driver of a scenario network.
const bridgeDriver = "bridge"

// noICC is the bridge driver's option by which the containers of a scenario
// network exchange no packet from the moment each one starts; the isolation of
// their ports (deployment.EgressRules) covers the frames below IP too.
var noICC = map[string]string{"com.docker.network.bridge.enable_icc": "false"}

// Network is a scenario's bridge network, as the daemon made it.
type Network struct {
	ID string
	// Subnet is its IPv4 subnet, and Gateway the host's address there.
	Subnet  netip.Prefix
	Gateway netip.Addr
	// Bridge is the host's interface the containers hang off.
	Bridge string
}

// EnsureNetwork returns the bridge network name, creating it when missing,
// closed between its containers (noICC), with labels, the owner's HomeLabel and
// ScenarioLabel. An existing network is adopted as it is, and only when it is a
// bridge with an IPv4 subnet and gateway.
func (c *Client) EnsureNetwork(ctx context.Context, name string, labels map[string]string) (Network, error) {
	found, err := c.api.NetworkInspect(ctx, name, client.NetworkInspectOptions{})
	missing := cerrdefs.IsNotFound(err)
	if missing {
		if _, err := c.api.NetworkCreate(ctx, name, client.NetworkCreateOptions{Driver: bridgeDriver, Labels: labels, Options: noICC}); err != nil {
			return Network{}, fmt.Errorf("create network %q: %w", name, err)
		}
		// The daemon assigns the subnet during creation
		found, err = c.api.NetworkInspect(ctx, name, client.NetworkInspectOptions{})
	}
	if err != nil {
		return Network{}, fmt.Errorf("inspect network %q: %w", name, err)
	}
	n, err := scenarioNetwork(found.Network.Network)
	if err != nil {
		return Network{}, fmt.Errorf("network %q: %w", name, err)
	}
	logging.Trace(ctx, nil, "network ready", "network", name, "network_id", n.ID, "subnet", n.Subnet, "created", missing)
	return n, nil
}

// scenarioNetwork reads the daemon's network n, refusing one that is not a
// bridge or has no IPv4 subnet with a gateway.
func scenarioNetwork(n network.Network) (Network, error) {
	if n.Driver != bridgeDriver {
		return Network{}, fmt.Errorf("driver %q, want %q", n.Driver, bridgeDriver)
	}
	for _, cfg := range n.IPAM.Config {
		if cfg.Subnet.Addr().Is4() && cfg.Gateway.IsValid() {
			// The daemon names the bridge so, and tells it nowhere
			return Network{ID: n.ID, Subnet: cfg.Subnet, Gateway: cfg.Gateway, Bridge: fmt.Sprintf("br-%.12s", n.ID)}, nil
		}
	}
	return Network{}, errors.New("no IPv4 subnet with a gateway")
}

// RemoveNetwork removes a network by id; one already gone counts as removed,
// so a repeated teardown succeeds.
func (c *Client) RemoveNetwork(ctx context.Context, id string) error {
	if _, err := c.api.NetworkRemove(ctx, id, client.NetworkRemoveOptions{}); err != nil && !cerrdefs.IsNotFound(err) {
		return fmt.Errorf("remove network %q: %w", id, err)
	}
	logging.Trace(ctx, nil, "removed network", "network_id", id)
	return nil
}
