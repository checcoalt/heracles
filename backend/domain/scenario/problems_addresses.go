package scenario

import (
	"fmt"
	"net/netip"
	"slices"
	"strings"

	"heracles/backend/schema"
)

// port is an interface of a node with its address, not valid without one, and
// the layer-2 segment it is on. vague is whether it may lead to what the scenario
// does not say: real hardware, VLANs, a bridge or an address the node makes itself.
type port struct {
	node    schema.Node
	iface   string
	prefix  netip.Prefix
	segment int
	vague   bool
}

// problem builds the problem code on field of p's node.
func (p port) problem(code, field, wrong, remedy string) Problem {
	return interfaceProblem(code, p.node.Name, field, fmt.Sprintf("Node %q: %s.", p.node.Name, wrong), remedy)
}

// addressProblems reports the conflicts of addresses of sc: warnings, since Linux
// accepts them and an experiment may want one, but for a gateway it refuses.
func addressProblems(sc *schema.Scenario) []Problem {
	var out []Problem
	ports := segmentPorts(sc)
	for _, p := range ports {
		if what := notHost(p.prefix, p.prefix.Addr()); what != "" {
			out = append(out, p.problem(CodeAddressNotHost, p.iface, fmt.Sprintf("%s has %s, %s", p.iface, p.prefix, what),
				"Give the interface the address of a host, unless the experiment wants this one."))
		}
		if gateway, _ := netip.ParseAddr(p.node.Gateway); notHost(p.prefix, gateway) == broadcast {
			out = append(out, p.problem(CodeGatewayRefused, "gateway", fmt.Sprintf("its gateway %s is the broadcast address of the subnet of %s, which Linux refuses", gateway, p.iface),
				"Name the address of a router on that segment."))
		}
	}
	for s := range ports {
		on := slices.DeleteFunc(slices.Clone(ports), func(p port) bool { return p.segment != s })
		out = append(out, segmentProblems(on)...)
	}
	return out
}

// segmentPorts returns the interfaces of sc, each with its segment: a link joins
// its two ends, and a switch all its ports, unless its VLANs or custom lines may part
// them.
func segmentPorts(sc *schema.Scenario) []port {
	var ports []port
	for _, n := range sc.Nodes {
		first := len(ports)
		for _, i := range n.Interfaces {
			prefix, _ := parseIPv4Prefix(i.Address)
			d, e := n.NetworkDevice, schema.Endpoint{Node: n.Name, Iface: i.Name}
			p := port{node: n, iface: i.Name, prefix: prefix, segment: len(ports)}
			switch {
			case i.RealRadio() || i.Wireless() && i.Radio.Bridge != "":
				p.vague = true
			case n.Runtime == schema.RuntimeNetwork:
				p.vague = d == nil || len(d.Vlans) > 0 || len(d.CustomLines) > 0
			default:
				p.vague = n.Hardware != nil || i.Address == "" ||
					!slices.ContainsFunc(sc.Links, func(l schema.Link) bool { return l.A == e || l.B == e })
			}
			if bridges(n) && (d == nil || len(d.Vlans)+len(d.CustomLines) == 0) {
				p.segment = first
			}
			ports = append(ports, p)
		}
	}
	segment := func(e schema.Endpoint) int {
		return ports[slices.IndexFunc(ports, func(p port) bool { return p.node.Name == e.Node && p.iface == e.Iface })].segment
	}
	for _, l := range sc.Links {
		from, to := segment(l.A), segment(l.B)
		for i := range ports {
			if ports[i].segment == from {
				ports[i].segment = to
			}
		}
	}
	return ports
}

// segmentProblems reports, of the ports on one segment, the addresses given
// twice and, when none of the ports is vague, each subnet no node joins to the first
// and the gateways nobody has.
func segmentProblems(on []port) []Problem {
	var out []Problem
	vague := slices.ContainsFunc(on, func(p port) bool { return p.vague })
	var hosts []port // the ports before p a host's address is on
	for _, p := range on {
		if !p.prefix.IsValid() || notHost(p.prefix, p.prefix.Addr()) != "" {
			continue
		}
		twin := slices.IndexFunc(hosts, func(h port) bool { return h.prefix.Addr() == p.prefix.Addr() })
		if twin >= 0 {
			out = append(out, p.problem(CodeAddressDuplicate, p.iface, fmt.Sprintf("%s has the address %s of %s.%s, on the same segment", p.iface, p.prefix.Addr(), hosts[twin].node.Name, hosts[twin].iface),
				"Give one of the two another address, unless the experiment wants the conflict."))
		}
		told := slices.ContainsFunc(hosts, func(h port) bool { return h.prefix.Overlaps(p.prefix) })
		if !vague && len(hosts) > 0 && !told && !routed(on, hosts[0].prefix, p.prefix) {
			out = append(out, p.problem(CodeSubnetsUnjoined, p.iface, fmt.Sprintf("%s has %s, and %s.%s on the same segment has %s: no router joins the two subnets", p.iface, p.prefix, hosts[0].node.Name, hosts[0].iface, hosts[0].prefix),
				"Give them addresses of one subnet, or a router with an address in each, unless the experiment wants them apart."))
		}
		hosts = append(hosts, p)
		gateway, _ := netip.ParseAddr(p.node.Gateway)
		held := slices.ContainsFunc(on, func(q port) bool { return q.node.Name != p.node.Name && q.answers(gateway) })
		if !vague && p.prefix.Contains(gateway) && notHost(p.prefix, gateway) != broadcast && !held {
			out = append(out, p.problem(CodeGatewayUnknown, "gateway", fmt.Sprintf("its gateway %s is the address of no other node on the segment of %s", gateway, p.iface),
				"Name the address of a router on that segment, or connect the one that has it, unless the experiment wants no way out."))
		}
	}
	return out
}

// answers reports whether addr is p's, or one its node shares by VRRP.
func (p port) answers(addr netip.Addr) bool {
	d := p.node.NetworkDevice
	return p.prefix.Addr() == addr || d != nil && d.Routing != nil && slices.ContainsFunc(d.Routing.VRRP, func(v schema.VRRPInstance) bool {
		return slices.ContainsFunc(v.VirtualIPs, func(ip string) bool { return strings.HasPrefix(ip, addr.String()+"/") })
	})
}

// routed reports whether a node has a port on in the subnet of each.
func routed(on []port, one, other netip.Prefix) bool {
	return slices.ContainsFunc(on, func(p port) bool {
		return p.prefix.Overlaps(one) &&
			slices.ContainsFunc(on, func(q port) bool { return q.node.Name == p.node.Name && q.prefix.Overlaps(other) })
	})
}

// broadcast says what the last address of a subnet is.
const broadcast = "the broadcast address of its subnet"

// notHost says what addr is in the subnet p when no host may have it, else "".
func notHost(p netip.Prefix, addr netip.Addr) string {
	switch {
	case !addr.IsValid():
		return ""
	case addr.IsUnspecified():
		return "which is no address"
	case addr.IsLoopback():
		return "a loopback address"
	case addr.IsMulticast():
		return "a multicast address"
	case p.Bits() < 31 && addr == p.Masked().Addr():
		return "the network address of its subnet"
	case p.Bits() < 31 && p.Contains(addr) && !p.Contains(addr.Next()):
		return broadcast
	}
	return ""
}
