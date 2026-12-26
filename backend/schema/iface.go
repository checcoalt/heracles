package schema

import (
	"encoding/binary"
	"net"
	"slices"
	"unicode/utf16"
	"unicode/utf8"
)

// Interface is one network interface a node declares: a wired one, or a radio
// when Radio is set. It belongs to the node and is the single owner of its
// address and MAC; a link only names it (Endpoint), and a wired one no link
// plugs into exists all the same, without a cable.
type Interface struct {
	// Name is the interface name inside the node, unique on the node.
	Name string
	// Address is the interface's CIDR address; empty carries no IP.
	Address string
	// MAC is the authored hardware address; empty takes DerivedMAC.
	MAC string
	// Radio makes the interface wireless; nil for any other.
	Radio *Radio
	// CAN makes it a CAN interface, which a bus joins and which has no address,
	// MAC or radio.
	CAN bool
}

// Wireless reports whether i is a radio.
func (i Interface) Wireless() bool {
	return i.Radio != nil
}

// Wired reports whether i is an Ethernet interface.
func (i Interface) Wired() bool {
	return i.Radio == nil && !i.CAN
}

// Interface returns the interface n declares under name.
func (n Node) Interface(name string) (Interface, bool) {
	for _, i := range n.Interfaces {
		if i.Name == name {
			return i, true
		}
	}
	return Interface{}, false
}

// EffectiveMAC returns the MAC the deploy gives n's interface i: the authored
// one, or the one derived from the node and interface names. A real radio
// keeps its card's own MAC unless one is authored, so it has no derived one
// (""), and a CAN interface has none at all.
func (n Node) EffectiveMAC(i Interface) string {
	if i.MAC != "" || i.RealRadio() || i.CAN {
		return i.MAC
	}
	return DerivedMAC(n.Name, i.Name)
}

// DerivedMAC is the deterministic, locally administered unicast MAC of
// (node, iface): 02, the low three bytes of FNV-1a 32 over the UTF-16 code
// units of "node\x00iface", and the low two of the same hash over that seed
// followed by 0xff.
func DerivedMAC(node, iface string) string {
	seed := node + "\x00" + iface
	var h [8]byte
	binary.BigEndian.PutUint32(h[:4], fnv1a32UTF16(seed))
	binary.BigEndian.PutUint32(h[4:], fnv1a32UTF16(seed+"\xff"))
	return net.HardwareAddr{0x02, h[1], h[2], h[3], h[6], h[7]}.String()
}

// fnv1a32UTF16 is FNV-1a 32 over s's UTF-16 code units, as JavaScript's
// charCodeAt walks a string. A byte of s that is not valid UTF-8 (the 0xff
// suffix) counts as its own value, as the editor's "\xff" escape does.
func fnv1a32UTF16(s string) uint32 {
	h := uint32(2166136261)
	for _, u := range codeUnits(s) {
		h ^= uint32(u)
		h *= 16777619
	}
	return h
}

// codeUnits splits s into UTF-16 code units, taking each invalid UTF-8 byte
// as the unit of the same value.
func codeUnits(s string) []uint16 {
	var out []uint16
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			out = append(out, uint16(s[i]))
			i++
			continue
		}
		out = append(out, utf16.Encode([]rune{r})...)
		i += size
	}
	return out
}

// RealRadio reports whether i is a real host radio (Radio.Port set), not a
// simulated one.
func (i Interface) RealRadio() bool {
	return i.Radio != nil && i.Radio.Port != ""
}

// HoldsHostHardware reports whether n takes host hardware whole into its
// namespace -- a hardware node's port or a real radio -- which cannot follow
// the node into a new namespace.
func (n Node) HoldsHostHardware() bool {
	return n.Hardware != nil || slices.ContainsFunc(n.Interfaces, Interface.RealRadio)
}

// InSubnet reports whether ip lies in the subnet of the CIDR address; an empty
// or malformed address holds nothing.
func InSubnet(address, ip string) bool {
	_, subnet, err := net.ParseCIDR(address)
	return err == nil && subnet.Contains(net.ParseIP(ip))
}

// GatewayRoutes returns the destinations n sends through its gateway over its
// interface of the CIDR address, and whether there are any: the gateway must
// lie in that interface's subnet. A node without egress sends it everything
// (nil: the default route). A node granted egress, or a proxy, which reaches its
// upstream outside, keeps its default route on the management network, so its
// gateway carries only the subnets of nodes that n is not on itself, sorted. A
// node without a gateway sends nothing.
func (n Node) GatewayRoutes(address string, nodes []Node) ([]string, bool) {
	if !InSubnet(address, n.Gateway) {
		return nil, false
	}
	if n.Runtime != RuntimeProxy && (n.Egress == nil || n.Egress.Mode == EgressNone) {
		return nil, true
	}
	own := subnets([]Node{n})
	routes := slices.DeleteFunc(subnets(nodes), func(s string) bool { return slices.Contains(own, s) })
	if len(routes) == 0 {
		return nil, false
	}
	return routes, true
}

// subnets returns the distinct subnets the addressed interfaces of nodes are
// on, in CIDR form, sorted.
func subnets(nodes []Node) []string {
	var out []string
	for _, n := range nodes {
		for _, i := range n.Interfaces {
			if _, subnet, err := net.ParseCIDR(i.Address); err == nil {
				out = append(out, subnet.String())
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}
