package scenario

import (
	"errors"
	"fmt"
	"net/netip"
	"strings"

	"heracles/backend/schema"
)

// TargetAddress resolves a name target to its IPv4 address and the node it
// names ("" for a literal): an IPv4 literal, "node" (its one addressed
// interface) or "node.iface", matched against the nodes' interfaces.
func TargetAddress(target string, nodes []schema.Node) (addr, node string, err error) {
	if a, err := netip.ParseAddr(target); err == nil {
		if !a.Is4() {
			return "", "", fmt.Errorf("%q is not an IPv4 address", target)
		}
		return target, "", nil
	}
	for _, n := range nodes {
		for _, i := range n.Interfaces {
			if n.Name+"."+i.Name == target {
				return interfaceAddress(n.Name, i)
			}
		}
		if n.Name != target {
			continue
		}
		var addressed []schema.Interface
		for _, i := range n.Interfaces {
			if i.Address != "" {
				addressed = append(addressed, i)
			}
		}
		switch len(addressed) {
		case 0:
			return "", "", fmt.Errorf("node %q has no interface with a static address", target)
		case 1:
			return interfaceAddress(n.Name, addressed[0])
		default:
			return "", "", fmt.Errorf("node %q has %d addressed interfaces; name one as %q", target, len(addressed), target+".<iface>")
		}
	}
	return "", "", fmt.Errorf("%q is neither an IPv4 address nor a node or node.iface", target)
}

// interfaceAddress returns node's interface i's static IPv4 address, without
// its prefix length, and the node.
func interfaceAddress(node string, i schema.Interface) (string, string, error) {
	if i.Address == "" {
		return "", "", fmt.Errorf("interface %s.%s has no static address", node, i.Name)
	}
	prefix, err := parseIPv4Prefix(i.Address)
	if err != nil {
		return "", "", fmt.Errorf("interface %s.%s: %w", node, i.Name, err)
	}
	return prefix.Addr().String(), node, nil
}

// validateTargetSyntax checks a name target is well-formed on its own; whether
// it names a real interface is nameTargetProblems's. A comma would split a dnsmasq host record.
func validateTargetSyntax(target string) error {
	if target == "" {
		return errors.New("target is required")
	}
	if strings.ContainsAny(target, ", \t\r\n") {
		return fmt.Errorf("target %q must not contain a comma or whitespace", target)
	}
	if a, err := netip.ParseAddr(target); err == nil && !a.Is4() {
		return fmt.Errorf("%q is not an IPv4 address", target)
	}
	return nil
}
