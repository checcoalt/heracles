// Package wifi is the Wi-Fi medium: BuildPlan derives a scenario's simulated
// radios, and Manager realises the plan on mac80211_hwsim radios through the
// Driver and Links ports. Which station joins which access point is decided on
// the air, by SSID and security.
package wifi

import (
	"fmt"

	"heracles/backend/schema"
)

// RadioSpec is one simulated wireless interface of a node: its hwsim
// identity, the authored interface and radio, and its addressing.
type RadioSpec struct {
	// Node is the scenario node the radio belongs to.
	Node string
	// MAC is the deterministic hwsim MAC that finds the radio on the host.
	MAC string
	// Name is the interface name inside the node.
	Name string
	// IfaceMAC is the interface's effective MAC (schema.Node.EffectiveMAC).
	IfaceMAC string
	// Radio is the authored radio: role, channel, security, access lists.
	Radio schema.Radio
	// Address is the interface's CIDR address; Gateway is the node's gateway
	// when it lies in that subnet, and Routes the destinations it carries
	// (schema.Node.GatewayRoutes). All may be empty.
	Address, Gateway string
	Routes           []string
}

// Plan is a scenario's simulated radios, in hwsim load order.
type Plan struct {
	Radios []RadioSpec
}

// radiosOf returns the radios of node, in plan order.
func (p Plan) radiosOf(node string) []RadioSpec {
	var radios []RadioSpec
	for _, r := range p.Radios {
		if r.Node == node {
			radios = append(radios, r)
		}
	}
	return radios
}

// hwsimMACPrefix is the prefix of the MAC mac80211_hwsim gives each radio;
// the fifth octet is the radio's load-order index.
const hwsimMACPrefix = "02:00:00:00:"

// hwsimMAC returns the hwsim MAC of the radio at load-order index idx.
func hwsimMAC(idx int) string {
	return fmt.Sprintf("%s%02x:00", hwsimMACPrefix, idx)
}

// BuildPlan derives the wireless plan of nodes: one RadioSpec per simulated
// wireless interface, in node-then-interface order, whether or not a link names
// it. A real radio belongs to the hardware medium.
func BuildPlan(nodes []schema.Node) Plan {
	plan := Plan{}
	for _, n := range nodes {
		for _, i := range n.Interfaces {
			if !i.Wireless() || i.RealRadio() {
				continue
			}
			spec := RadioSpec{
				Node:     n.Name,
				MAC:      hwsimMAC(len(plan.Radios)),
				Name:     i.Name,
				IfaceMAC: n.EffectiveMAC(i),
				Radio:    *i.Radio,
				Address:  i.Address,
			}
			// A monitor radio carries no IP traffic, and a gateway would raise
			// it before iw retypes it, which needs it down
			if routes, routed := n.GatewayRoutes(i.Address, nodes); routed && i.Radio.Role != schema.RadioRoleMonitor {
				spec.Gateway, spec.Routes = n.Gateway, routes
			}
			plan.Radios = append(plan.Radios, spec)
		}
	}
	return plan
}
