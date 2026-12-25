package scenario

import (
	"strings"
	"testing"

	"heracles/backend/schema"
)

// targetNodes is a small topology: dns-1 and proxy-github with one addressed
// interface each, hmi-1 with two (eth1 addressed, eth2 not), and a node whose
// name holds a dot next to a VLAN sub-interface.
func targetNodes() []schema.Node {
	return []schema.Node{
		{Name: "dns-1", Runtime: schema.RuntimeDNS, Interfaces: []schema.Interface{{Name: "eth1", Address: "10.0.9.2/24"}}},
		{Name: "proxy-github", Runtime: schema.RuntimeProxy, Interfaces: []schema.Interface{{Name: "eth1", Address: "10.0.5.2/24"}}},
		{Name: "hmi-1", Runtime: schema.RuntimeImage, Interfaces: []schema.Interface{{Name: "eth1", Address: "10.0.3.2/24"}, {Name: "eth2"}}},
		{Name: "plc.a", Runtime: schema.RuntimeImage, Interfaces: []schema.Interface{{Name: "eth1.10", Address: "10.0.10.5/24"}}},
		{Name: "sw", Runtime: schema.RuntimeNetwork, Interfaces: []schema.Interface{{Name: "eth1"}, {Name: "eth2"}}},
	}
}

// TestTargetAddress checks every accepted target form resolves to the right
// address and reports the node it names.
func TestTargetAddress(t *testing.T) {
	for target, want := range map[string][2]string{
		"1.1.1.1":       {"1.1.1.1", ""},
		"dns-1":         {"10.0.9.2", "dns-1"},
		"dns-1.eth1":    {"10.0.9.2", "dns-1"},
		"hmi-1":         {"10.0.3.2", "hmi-1"},
		"hmi-1.eth1":    {"10.0.3.2", "hmi-1"},
		"plc.a.eth1.10": {"10.0.10.5", "plc.a"},
		"proxy-github":  {"10.0.5.2", "proxy-github"},
	} {
		addr, node, err := TargetAddress(target, targetNodes())
		if err != nil || addr != want[0] || node != want[1] {
			t.Errorf("TargetAddress(%q) = %q, %q, %v, want %q, %q", target, addr, node, err, want[0], want[1])
		}
	}
}

// TestTargetAddressErrors checks each way a target can fail to designate one
// fixed address.
func TestTargetAddressErrors(t *testing.T) {
	nodes := append(targetNodes(),
		schema.Node{Name: "bad", Interfaces: []schema.Interface{{Name: "eth1", Address: "junk"}}},
		schema.Node{Name: "twin", Interfaces: []schema.Interface{{Name: "eth1", Address: "10.0.1.2/24"}, {Name: "eth2", Address: "10.0.2.2/24"}}},
	)
	for target, want := range map[string]string{
		"2606:4700::1111": "not an IPv4 address",
		"ghost":           "neither an IPv4 address nor a node",
		"twin":            "has 2 addressed interfaces",
		"sw":              "has no interface with a static address",
		"hmi-1.eth2":      "has no static address",
		"bad.eth1":        "is not an IPv4 address",
	} {
		_, _, err := TargetAddress(target, nodes)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("TargetAddress(%q) = %v, want an error containing %q", target, err, want)
		}
	}
}

// TestValidateTargetSyntax checks the per-node syntax check a target passes
// before the nodes are known.
func TestValidateTargetSyntax(t *testing.T) {
	for _, ok := range []string{"1.1.1.1", "dns-1", "plc.a.eth1.10"} {
		if err := validateTargetSyntax(ok); err != nil {
			t.Errorf("validateTargetSyntax(%q) = %v", ok, err)
		}
	}
	for _, bad := range []string{"", "a,b", "a b", "::1"} {
		if err := validateTargetSyntax(bad); err == nil {
			t.Errorf("validateTargetSyntax(%q): expected an error", bad)
		}
	}
}

// TestNameTargetProblems checks a record and a resolver that designate an
// address are no problem: each that does not is one of
// TestConflictsBetweenNodesAreSaved.
func TestNameTargetProblems(t *testing.T) {
	nodes := targetNodes()
	nodes[0].DNS = &schema.DNSConfig{Records: map[string]string{"github.com": "proxy-github"}}
	nodes[2].Resolver = "dns-1"
	nodes = append(nodes, schema.Node{Name: "plc-9", Runtime: schema.RuntimeImage, Resolver: "1.1.1.1"})
	if got := nameTargetProblems(nodes); got != nil {
		t.Fatalf("problems = %+v, want none", got)
	}
}
