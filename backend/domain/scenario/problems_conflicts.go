package scenario

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"heracles/backend/schema"
)

// The conflicts between nodes, links and buses. Each is written one element at a
// time, so a scenario that has some is saved, and does not deploy.

// macProblems reports each interface whose MAC, authored or derived, an earlier
// one has: on one layer-2 segment they would take each other's frames, and two
// vm interfaces would share a DHCP reservation.
func macProblems(nodes []schema.Node) []Problem {
	owner := map[string]string{}
	var out []Problem
	for _, n := range nodes {
		for _, i := range n.Interfaces {
			mac := strings.ToLower(n.EffectiveMAC(i))
			if mac == "" {
				continue
			}
			first, seen := owner[mac]
			if !seen {
				owner[mac] = n.Name + "." + i.Name
				continue
			}
			out = append(out, interfaceProblem(CodeMACDuplicate, n.Name, i.Name,
				fmt.Sprintf("Node %q: %s has the MAC %s of %s.", n.Name, i.Name, mac, first),
				"Give one of the two interfaces a MAC of its own."))
		}
	}
	return out
}

// interfaceProblem builds a problem on an interface of node.
func interfaceProblem(code, node, iface, message, remedy string) Problem {
	return Problem{
		Code:    code,
		Target:  ProblemTarget{Kind: TargetNode, Name: node, Field: iface},
		Section: SectionInterfaces,
		Message: message,
		Remedy:  remedy,
	}
}

// linkEnd is one end of a link with the interface it is on.
type linkEnd struct {
	schema.Endpoint
	node  schema.Node
	iface schema.Interface
}

// problem builds a problem on the end e of a link to other: what is wrong, and
// what to do.
func (e linkEnd) problem(code string, other linkEnd, wrong, remedy string) Problem {
	return interfaceProblem(code, e.Node, e.Iface,
		fmt.Sprintf("Node %q: %s %s, linked to %s %s.", e.Node, e.Iface, wrong, other.Node, other.Iface), remedy)
}

// linkProblems reports what keeps each link from joining its two ends: a wired
// interface with another cable, a radio at one end alone, radios that do not
// associate, an end without the address the other has.
func linkProblems(nodes []schema.Node, links []schema.Link) []Problem {
	byName := make(map[string]schema.Node, len(nodes))
	for _, n := range nodes {
		byName[n.Name] = n
	}
	endOf := func(e schema.Endpoint) linkEnd {
		node := byName[e.Node]
		iface, _ := node.Interface(e.Iface)
		return linkEnd{Endpoint: e, node: node, iface: iface}
	}
	var out []Problem
	cabled := map[schema.Endpoint]bool{}
	for _, l := range links {
		a, b := endOf(l.A), endOf(l.B)
		if !l.Wireless {
			for _, ends := range [][2]linkEnd{{a, b}, {b, a}} {
				if !ends[0].iface.Wireless() && cabled[ends[0].Endpoint] {
					out = append(out, ends[0].problem(CodeInterfaceTwoLinks, ends[1], "already has a cable", "Remove one of its links: a wired interface takes one."))
				}
				cabled[ends[0].Endpoint] = true
			}
		}
		out = append(out, mediumProblems(l, a, b)...)
		if l.Wireless {
			out = append(out, radioProblems(a, b)...)
		}
		out = append(out, missingAddressProblems(a, b)...)
	}
	return out
}

// busProblems reports what keeps each bus from joining its members: fewer than
// two, an interface that is not CAN, or one that another bus joins.
func busProblems(nodes []schema.Node, buses []schema.Bus) []Problem {
	isCAN := map[schema.Endpoint]bool{}
	for _, n := range nodes {
		for _, i := range n.Interfaces {
			isCAN[schema.Endpoint{Node: n.Name, Iface: i.Name}] = i.CAN
		}
	}
	joined := map[schema.Endpoint]string{}
	var out []Problem
	for _, b := range buses {
		if len(b.Members) < 2 {
			out = append(out, Problem{
				Code:    CodeBusTooFewMembers,
				Target:  ProblemTarget{Kind: TargetBus, Name: b.Name},
				Section: SectionBus,
				Message: fmt.Sprintf("Bus %q has %d members; a bus needs at least 2.", b.Name, len(b.Members)),
				Remedy:  "Connect at least two nodes to the bus.",
			})
		}
		for _, m := range b.Members {
			if !isCAN[m] {
				out = append(out, interfaceProblem(CodeLinkMediumMismatch, m.Node, m.Iface,
					fmt.Sprintf("Node %q: %s is on bus %q and is not a CAN interface.", m.Node, m.Iface, b.Name),
					"Put a CAN interface of the node on the bus."))
			}
			if first, taken := joined[m]; taken {
				out = append(out, interfaceProblem(CodeInterfaceTwoLinks, m.Node, m.Iface,
					fmt.Sprintf("Node %q: %s is on bus %q and on bus %q.", m.Node, m.Iface, first, b.Name),
					"Take it off one of them: a CAN interface joins one bus."))
				continue
			}
			joined[m] = b.Name
		}
	}
	return out
}

// mediumProblems reports a link of a CAN interface, or of a radio to a wired
// interface, and a conditioned link between radios, which has no veth to carry netem.
func mediumProblems(l schema.Link, a, b linkEnd) []Problem {
	switch {
	case a.iface.CAN:
		return []Problem{a.problem(CodeLinkMediumMismatch, b, "is a CAN interface", "Remove the link: a CAN interface joins a bus.")}
	case b.iface.CAN:
		return []Problem{b.problem(CodeLinkMediumMismatch, a, "is a CAN interface", "Remove the link: a CAN interface joins a bus.")}
	case a.iface.Wireless() && !b.iface.Wireless():
		return []Problem{a.problem(CodeLinkMediumMismatch, b, "is a radio", "Link two wired interfaces, or two radios.")}
	case b.iface.Wireless() && !a.iface.Wireless():
		return []Problem{b.problem(CodeLinkMediumMismatch, a, "is a radio", "Link two wired interfaces, or two radios.")}
	case l.Wireless && l.Conditioned():
		return []Problem{b.problem(CodeLinkMediumMismatch, a, "is a radio with link conditions, which only a wired link takes", "Remove the link's conditions.")}
	}
	return nil
}

// radioProblems reports what keeps the two radios of a wireless link from
// associating: one that takes no link, roles that do not pair, or another
// network, security scheme or, between mesh radios, channel. Credentials are each end's own, so a
// station with a wrong passphrase is an experiment, which fails at run time.
func radioProblems(a, b linkEnd) []Problem {
	var out []Problem
	for _, ends := range [][2]linkEnd{{a, b}, {b, a}} {
		switch radio := ends[0].iface.Radio; {
		case radio.Port != "":
			out = append(out, ends[0].problem(CodeRadioMismatch, ends[1], "is a real radio, which reaches its clients over the air", "Remove the link."))
		case radio.Role == schema.RadioRoleMonitor:
			out = append(out, ends[0].problem(CodeRadioMismatch, ends[1], "has role monitor, which associates with nothing", "Remove the link, or give the radio another role."))
		}
	}
	if len(out) > 0 {
		return out
	}
	ra, rb := a.iface.Radio, b.iface.Radio
	differs := func(what string, of, other any, remedy string) {
		out = append(out, b.problem(CodeRadioMismatch, a, fmt.Sprintf("has %s %v, not %v", what, of, other), remedy))
	}
	pairs := map[schema.RadioRole]schema.RadioRole{
		schema.RadioRoleAP: schema.RadioRoleStation, schema.RadioRoleStation: schema.RadioRoleAP, schema.RadioRoleMesh: schema.RadioRoleMesh,
	}
	if rb.Role != pairs[ra.Role] {
		differs("role", rb.Role, pairs[ra.Role], "Link an ap and a station, or two mesh radios.")
	}
	if ra.SSID != rb.SSID {
		differs("ssid", rb.SSID, ra.SSID, "Give the two radios one ssid.")
	}
	if ra.Role == rb.Role && ra.FrequencyMHz != rb.FrequencyMHz {
		differs("frequency", rb.FrequencyMHz, ra.FrequencyMHz, "Put the two radios on one channel.")
	}
	if ra.Security.Mode != rb.Security.Mode {
		differs("security", rb.Security.Mode, ra.Security.Mode, "Give the two radios one security mode.")
	} else if ra.Security.Pmf != rb.Security.Pmf {
		differs("pmf", rb.Security.Pmf, ra.Security.Pmf, "Turn management-frame protection on or off on both radios.")
	}
	return out
}

// missingAddressProblems reports an end of a link without an address opposite
// one that has it: only a bridge port may have none, and a CAN interface never has one.
func missingAddressProblems(a, b linkEnd) []Problem {
	for _, ends := range [][2]linkEnd{{a, b}, {b, a}} {
		at, other := ends[0], ends[1]
		if at.iface.Address == "" && !at.iface.CAN && other.iface.Address != "" && !bridges(at.node) {
			return []Problem{at.problem(CodeLinkAddressMissing, other, "has no address", "Give it an address in the subnet of "+other.iface.Address+".")}
		}
	}
	return nil
}

// nameTargetProblems reports each resolver and dns record that designates no
// address of the scenario, and a resolver naming a node that is no dns node.
func nameTargetProblems(nodes []schema.Node) []Problem {
	var out []Problem
	report := func(node, field, section, wrong string) {
		out = append(out, Problem{
			Code:    CodeNameTargetUnresolved,
			Target:  ProblemTarget{Kind: TargetNode, Name: node, Field: field},
			Section: section,
			Message: fmt.Sprintf("Node %q: %s.", node, wrong),
			Remedy:  "Name an IPv4 address, or a node or node.iface that has one.",
		})
	}
	for _, n := range nodes {
		if n.Resolver != "" {
			_, target, err := TargetAddress(n.Resolver, nodes)
			isDNS := slices.ContainsFunc(nodes, func(o schema.Node) bool { return o.Name == target && o.Runtime == schema.RuntimeDNS })
			if err != nil {
				report(n.Name, "resolver", SectionInterfaces, "resolver: "+err.Error())
			} else if target != "" && !isDNS {
				report(n.Name, "resolver", SectionInterfaces, fmt.Sprintf("resolver %q is node %q, which is not a dns node", n.Resolver, target))
			}
		}
		if n.DNS == nil {
			continue
		}
		for _, name := range slices.Sorted(maps.Keys(n.DNS.Records)) {
			if _, _, err := TargetAddress(n.DNS.Records[name], nodes); err != nil {
				report(n.Name, name, SectionDNS, fmt.Sprintf("dns record %q: %s", name, err))
			}
		}
	}
	return out
}
