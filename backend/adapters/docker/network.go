package docker

import (
	"context"
	"fmt"
	"maps"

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

// scenarioNetworkMarker is the value of NetworkLabel on every scenario
// network; only the label's presence matters to the sweep.
const scenarioNetworkMarker = "scenario"

// EnsureNetwork returns the id and IPv4 subnet (CIDR) of the bridge network
// name, creating it when missing, closed between its containers (noICC), with
// labels (the owner's HomeLabel and ScenarioLabel) plus the NetworkLabel marker,
// so the startup sweep and the host inventory can name its owner. An existing network is adopted as it
// is, and only when it is a bridge with an IPv4 subnet.
func (c *Client) EnsureNetwork(ctx context.Context, name string, labels map[string]string) (id string, subnet string, err error) {
	// Adopt an existing network of that name, if it is a usable bridge
	existing, inspectErr := c.api.NetworkInspect(ctx, name, client.NetworkInspectOptions{})
	if inspectErr == nil {
		subnet, err := checkedSubnet(name, existing.Network.Driver, existing.Network.IPAM)
		if err != nil {
			return "", "", err
		}
		logging.FromContext(ctx, nil).Debug("network reused", "network", name, "network_id", existing.Network.ID, "subnet", subnet)
		return existing.Network.ID, subnet, nil
	}
	if !cerrdefs.IsNotFound(inspectErr) {
		return "", "", fmt.Errorf("inspect network %q: %w", name, inspectErr)
	}

	// Create it, labelled for the startup sweep and with its owner
	created, err := c.api.NetworkCreate(ctx, name, client.NetworkCreateOptions{
		Driver:  bridgeDriver,
		Labels:  networkLabels(labels),
		Options: noICC,
	})
	if err != nil {
		return "", "", fmt.Errorf("create network %q: %w", name, err)
	}
	// The daemon assigns the subnet during creation
	inspected, err := c.api.NetworkInspect(ctx, created.ID, client.NetworkInspectOptions{})
	if err != nil {
		return "", "", fmt.Errorf("inspect created network %q: %w", name, err)
	}
	subnet, err = checkedSubnet(name, inspected.Network.Driver, inspected.Network.IPAM)
	if err != nil {
		return "", "", err
	}
	logging.Trace(ctx, nil, "network created", "network", name, "network_id", created.ID, "subnet", subnet)
	return created.ID, subnet, nil
}

// networkLabels is labels plus the NetworkLabel marker, in a new map.
func networkLabels(labels map[string]string) map[string]string {
	out := make(map[string]string, len(labels)+1)
	maps.Copy(out, labels)
	out[NetworkLabel] = scenarioNetworkMarker
	return out
}

// checkedSubnet returns the network's IPv4 subnet, refusing a non-bridge
// network or one without an IPv4 subnet.
func checkedSubnet(name, driver string, ipam network.IPAM) (string, error) {
	if driver != bridgeDriver {
		return "", fmt.Errorf("network %q: driver %q, want %q", name, driver, bridgeDriver)
	}
	subnet := firstIPv4Subnet(ipam)
	if subnet == "" {
		return "", fmt.Errorf("network %q has no IPv4 subnet", name)
	}
	return subnet, nil
}

// firstIPv4Subnet returns the CIDR of a network's first IPv4 IPAM entry, or "".
func firstIPv4Subnet(ipam network.IPAM) string {
	for _, cfg := range ipam.Config {
		if cfg.Subnet.Addr().Is4() {
			return cfg.Subnet.String()
		}
	}
	return ""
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
