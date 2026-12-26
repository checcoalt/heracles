package scenario

import (
	"fmt"
	"slices"
	"strings"

	"heracles/backend/schema"
)

// containerIfaces returns the interfaces n's container has without declaring
// them, by name, each with what holds it. It is the one list of them: a declared
// interface may not take these names, and a rule of the node may name them.
func containerIfaces(n schema.Node) map[string]string {
	held := map[string]string{"lo": "the loopback", "eth0": "Docker's management interface"}
	if n.Hardware != nil {
		held["hw0"] = "the lent host port"
		held["hwbr0"] = "the bridge of the lent host port"
	}
	for _, i := range n.Interfaces {
		if i.Wireless() && i.Radio.Bridge != "" {
			// hostapd makes the bridge unless the node has it
			if _, declared := n.Interface(i.Radio.Bridge); !declared {
				held[i.Radio.Bridge] = "the bridge of the radio " + i.Name
			}
		}
	}
	d := n.NetworkDevice
	if d == nil {
		return held
	}
	if d.Mode == schema.NetworkModeSwitch {
		held["br0"] = "the switch's own bridge"
	}
	if d.VPN != nil {
		held["wg0"] = "the WireGuard tunnel"
	}
	for _, v := range d.Vlans {
		for _, a := range v.Addresses {
			held[vlanIface(v, a)] = fmt.Sprintf("the sub-interface of VLAN %d", a.VlanID)
		}
	}
	if d.Routing != nil {
		for _, v := range d.Routing.VRRP {
			held[fmt.Sprintf("%s%d", vrrpMacvlanPrefix, v.VRID)] = fmt.Sprintf("the VRRP instance %d", v.VRID)
		}
	}
	return held
}

// vlanIface names the sub-interface a router creates for the address a of v.
func vlanIface(v schema.VlanRule, a schema.VlanAddress) string {
	return fmt.Sprintf("%s.%d", v.Iface, a.VlanID)
}

// interfaceNameProblems reports each declared interface named like one its
// node's container already has, which the deploy could not create.
func interfaceNameProblems(nodes []schema.Node) []Problem {
	var out []Problem
	for _, n := range nodes {
		held := containerIfaces(n)
		for _, i := range n.Interfaces {
			if holder, taken := held[i.Name]; taken {
				out = append(out, interfaceProblem(CodeInterfaceNameReserved, n.Name, i.Name,
					fmt.Sprintf("Node %q: interface name %s is already taken in the container by %s.", n.Name, i.Name, holder),
					"Rename the interface."))
			}
		}
	}
	return out
}

// unknownInterfaceProblems reports each interface the settings of a network
// device or a GOOSE binding name and their node does not have, once per name. One
// that the custom lines name may be made by them, so it is not judged.
func unknownInterfaceProblems(nodes []schema.Node) []Problem {
	var out []Problem
	for _, n := range nodes {
		section, customLines := SectionProtocols, []string(nil)
		if n.NetworkDevice != nil {
			section, customLines = SectionNetwork, n.NetworkDevice.CustomLines
		}
		held := containerIfaces(n)
		var missing []string
		settings := map[string][]string{} // by missing name
		for _, use := range ifaceUses(n) {
			_, declared := n.Interface(use.iface)
			made := slices.ContainsFunc(customLines, func(l string) bool { return strings.Contains(l, use.iface) })
			if declared || made || held[use.iface] != "" {
				continue
			}
			if settings[use.iface] == nil {
				missing = append(missing, use.iface)
			}
			if !slices.Contains(settings[use.iface], use.setting) {
				settings[use.iface] = append(settings[use.iface], use.setting)
			}
		}
		for _, iface := range missing {
			out = append(out, Problem{
				Code:    CodeInterfaceUnknown,
				Target:  ProblemTarget{Kind: TargetNode, Name: n.Name, Field: iface},
				Section: section,
				Message: fmt.Sprintf("Node %q has no interface %s (named in %s).", n.Name, iface, strings.Join(settings[iface], ", ")),
				Remedy:  "Name one of the node's interfaces there, or add this one to the node.",
			})
		}
	}
	return out
}

// ifaceUse is an interface a setting names.
type ifaceUse struct{ setting, iface string }

// ifaceUses returns every interface that the GOOSE bindings of n and the settings of
// its network device name, in the order of its fields.
func ifaceUses(n schema.Node) []ifaceUse {
	var out []ifaceUse
	for _, b := range n.Protocols {
		if iface := b.Config["iface"]; iface != "" && (b.Protocol == GooseProtocol || b.Protocol == GooseIcdProtocol) {
			out = append(out, ifaceUse{b.Protocol, iface})
		}
	}
	d := n.NetworkDevice
	if d == nil {
		return out
	}
	for _, v := range d.Vlans {
		out = append(out, ifaceUse{"vlans", v.Iface})
	}
	for _, m := range d.Mirrors {
		out = append(out, ifaceUse{"mirrors", m.From}, ifaceUse{"mirrors", m.To})
	}
	if d.NAT != "" {
		out = append(out, ifaceUse{"nat", d.NAT})
	}
	for _, f := range d.ForwardAllow {
		out = append(out, ifaceUse{"forward_allow", f.InIface}, ifaceUse{"forward_allow", f.OutIface})
	}
	for _, r := range d.RateLimit {
		out = append(out, ifaceUse{"rate_limit", r.Iface})
	}
	r := d.Routing
	if r == nil {
		return out
	}
	if r.OSPF != nil {
		for _, i := range r.OSPF.Interfaces {
			out = append(out, ifaceUse{"routing.ospf", i.Iface})
		}
	}
	if r.RIP != nil {
		for _, i := range r.RIP.Interfaces {
			out = append(out, ifaceUse{"routing.rip", i.Iface})
		}
	}
	if r.ISIS != nil {
		for _, i := range r.ISIS.Interfaces {
			out = append(out, ifaceUse{"routing.isis", i.Iface})
		}
	}
	for _, v := range r.VRRP {
		out = append(out, ifaceUse{"routing.vrrp", v.Iface})
	}
	return out
}
