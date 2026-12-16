// Package wifi is the Wi-Fi medium: BuildPlan derives a scenario's simulated
// radios and their associations, and Manager realises the plan on
// mac80211_hwsim radios through the Driver and Links ports.
package wifi

import (
	"fmt"
	"net"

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

// Association is one wireless link's pair of radios, each keyed by (node,
// interface). An ap/station link has the access point in A and the station
// in B; a mesh link keeps the link's own endpoint order.
type Association struct {
	NodeA, RadioA string
	NodeB, RadioB string
}

// Plan is a scenario's derived wireless shape: every simulated radio, in
// hwsim load order, and every wireless link's association.
type Plan struct {
	Radios       []RadioSpec
	Associations []Association
}

// hasAccessPoint reports whether the station radio (node, radio) is the B
// side of some association.
func (p Plan) hasAccessPoint(node, radio string) bool {
	for _, a := range p.Associations {
		if a.NodeB == node && a.RadioB == radio {
			return true
		}
	}
	return false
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

// radioKey identifies a radio by node and interface name.
type radioKey struct{ node, radio string }

// BuildPlan derives the wireless plan of nodes and links: one RadioSpec per
// simulated wireless interface, in node-then-interface order, and one
// Association per wireless link. A radio no link references still gets a
// RadioSpec. It fails when a wireless link names an undeclared radio or is
// not one ap and one station, or two mesh radios.
func BuildPlan(nodes []schema.Node, links []schema.Link) (Plan, error) {
	plan := Plan{}
	index := make(map[radioKey]int)

	// Collect the simulated radios; a real radio belongs to the hardware medium
	for _, n := range nodes {
		routes, routed := n.GatewayRoutes(nodes)
		for _, i := range n.Interfaces {
			if !i.Wireless() || i.RealRadio() {
				continue
			}
			idx := len(plan.Radios)
			spec := RadioSpec{
				Node:     n.Name,
				MAC:      hwsimMAC(idx),
				Name:     i.Name,
				IfaceMAC: n.EffectiveMAC(i),
				Radio:    *i.Radio,
				Address:  i.Address,
			}
			// A monitor radio carries no IP traffic, and a gateway would raise
			// it before iw retypes it, which needs it down
			if routed && i.Radio.Role != schema.RadioRoleMonitor && inSubnet(i.Address, n.Gateway) {
				spec.Gateway, spec.Routes = n.Gateway, routes
			}
			plan.Radios = append(plan.Radios, spec)
			index[radioKey{n.Name, i.Name}] = idx
		}
	}

	// Pair the two radios of every wireless link
	for _, l := range links {
		if l.Kind() != schema.LinkKindWifi {
			continue
		}
		a, b, err := linkRadios(plan.Radios, index, l)
		if err != nil {
			return Plan{}, err
		}
		plan.Associations = append(plan.Associations, Association{
			NodeA: a.Node, RadioA: a.Name,
			NodeB: b.Node, RadioB: b.Name,
		})
	}
	return plan, nil
}

// linkRadios returns the two radios of wireless link l in Association order:
// (ap, station), or (l.A, l.B) for two mesh radios. Any other pairing, or an
// endpoint naming no collected radio, is an error.
func linkRadios(radios []RadioSpec, index map[radioKey]int, l schema.Link) (a, b RadioSpec, err error) {
	ia, aOK := index[radioKey{l.A.Node, l.A.Iface}]
	ib, bOK := index[radioKey{l.B.Node, l.B.Iface}]
	if !aOK || !bOK {
		return RadioSpec{}, RadioSpec{}, fmt.Errorf("wireless link %q-%q references an undeclared radio", l.A.Node, l.B.Node)
	}
	a, b = radios[ia], radios[ib]
	switch {
	case a.Radio.Role == schema.RadioRoleAP && b.Radio.Role == schema.RadioRoleStation:
		return a, b, nil
	case b.Radio.Role == schema.RadioRoleAP && a.Radio.Role == schema.RadioRoleStation:
		return b, a, nil
	case a.Radio.Role == schema.RadioRoleMesh && b.Radio.Role == schema.RadioRoleMesh:
		return a, b, nil
	default:
		return RadioSpec{}, RadioSpec{}, fmt.Errorf(
			"wireless link between %q and %q is not a valid pairing (want one ap and one station, or two mesh)", l.A.Node, l.B.Node)
	}
}

// inSubnet reports whether ip lies in the subnet of the CIDR address; an
// empty or malformed address contains nothing.
func inSubnet(address, ip string) bool {
	_, subnet, err := net.ParseCIDR(address)
	return err == nil && subnet.Contains(net.ParseIP(ip))
}
