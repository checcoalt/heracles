package scenario

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"heracles/backend/schema"
)

// TestContainerIfaces checks which names a node's container already has: the
// loopback and Docker's interface everywhere, and what each block of the node
// creates only where it is.
func TestContainerIfaces(t *testing.T) {
	network := func(d schema.NetworkDeviceConfig) schema.Node { return schema.Node{Name: "n", NetworkDevice: &d} }
	subIfaces := []schema.VlanRule{
		{Iface: "eth1", Mode: schema.VlanModeTrunk, VlanIDs: []int{10, 20, 30}, Addresses: []schema.VlanAddress{{VlanID: 10}, {VlanID: 20}}},
	}
	for name, tc := range map[string]struct {
		node schema.Node
		want []string
	}{
		"any node":  {schema.Node{Name: "n"}, nil},
		"a switch":  {network(schema.NetworkDeviceConfig{Mode: schema.NetworkModeSwitch}), []string{"br0"}},
		"a router":  {network(schema.NetworkDeviceConfig{Mode: schema.NetworkModeRouter}), nil},
		"a tunnel":  {network(schema.NetworkDeviceConfig{Mode: schema.NetworkModeRouter, VPN: &schema.VpnConfig{}}), []string{"wg0"}},
		"vlans":     {network(schema.NetworkDeviceConfig{Mode: schema.NetworkModeRouter, Vlans: subIfaces}), []string{"eth1.10", "eth1.20"}},
		"vrrp":      {network(schema.NetworkDeviceConfig{Mode: schema.NetworkModeRouter, Routing: &schema.RoutingConfig{VRRP: []schema.VRRPInstance{{VRID: 7}}}}), []string{"vrrp4-7"}},
		"a segment": {schema.Node{Name: "n", Hardware: &schema.HardwareSpec{}}, []string{"hw0", "hwbr0"}},
	} {
		held := containerIfaces(tc.node)
		for _, iface := range append([]string{"eth0", "lo"}, tc.want...) {
			if held[iface].holder == "" {
				t.Errorf("%s: %s is free, want it held", name, iface)
			}
		}
		if len(held) != len(tc.want)+2 {
			t.Errorf("%s: held %v, want only %v beside lo and eth0", name, held, tc.want)
		}
	}
}

// TestInterfaceNamesTheRendererTakes checks a declared interface may not have the
// name of the tunnel or of a VLAN sub-interface of its node.
func TestInterfaceNamesTheRendererTakes(t *testing.T) {
	sc := parseScenario(t, `
nodes:
  - name: r
    runtime: network
    image: img
    interfaces: [{name: eth1}, {name: wg0}, {name: eth1.10}, {name: eth1.20}]
    network_device:
      mode: router
      vlans: [{iface: eth1, mode: trunk, vlan_ids: [10, 20], addresses: [{vlan_id: 10, address: 10.0.10.1/24}]}]
      vpn: {listen_port: 51820, address: 10.9.0.1/24, private_key: k}
`)
	want := []problemKey{
		{CodeInterfaceNameReserved, ProblemTarget{TargetNode, "r", "wg0"}, SectionInterfaces},
		{CodeInterfaceNameReserved, ProblemTarget{TargetNode, "r", "eth1.10"}, SectionInterfaces},
	}
	if got := keysOf(DeployProblems(sc, nil)); !slices.Equal(got, want) {
		t.Fatalf("DeployProblems = %+v, want %+v", got, want)
	}
}

// TestInterfaceUnknown checks each rule of a network device that names an
// interface the node lacks is reported, once per name, and that the names the
// node has without declaring them, or may create in its custom lines, are not.
func TestInterfaceUnknown(t *testing.T) {
	for name, tc := range map[string]struct {
		device string
		want   []string // the missing name and the settings that name it
	}{
		"declared": {"mode: firewall, nat: eth1, forward_allow: [{in_iface: eth1, out_iface: eth2}], rate_limit: [{iface: eth2, rate: 1mbit}]", nil},
		"what the node has by itself": {"mode: firewall, nat: eth0, vpn: {listen_port: 51820, address: 10.9.0.1/24, private_key: k}, " +
			"vlans: [{iface: eth1, mode: trunk, vlan_ids: [10], addresses: [{vlan_id: 10, address: 10.0.10.1/24}]}], " +
			"forward_allow: [{in_iface: wg0, out_iface: eth1.10}]", nil},
		"made by a custom line":       {"mode: router, nat: tun0, custom_lines: [\"ip tuntap add tun0 mode tun\"]", nil},
		"nat":                         {"mode: router, nat: eth9", []string{"eth9 (nat)"}},
		"no tunnel, no sub-interface": {"mode: firewall, forward_allow: [{in_iface: wg0, out_iface: eth1.10}]", []string{"wg0 (forward_allow)", "eth1.10 (forward_allow)"}},
		"one name in two settings":    {"mode: firewall, nat: eth9, forward_allow: [{in_iface: eth9, out_iface: eth1}, {in_iface: eth1, out_iface: eth9}]", []string{"eth9 (nat, forward_allow)"}},
		"rate_limit":                  {"mode: switch, rate_limit: [{iface: eth9, rate: 1mbit}]", []string{"eth9 (rate_limit)"}},
		"vlans":                       {"mode: switch, vlans: [{iface: eth9, mode: access, vlan_ids: [10]}]", []string{"eth9 (vlans)"}},
		"mirrors":                     {"mode: switch, mirrors: [{from: eth8, to: eth9}]", []string{"eth8 (mirrors)", "eth9 (mirrors)"}},
		"ospf":                        {"mode: router, routing: {ospf: {interfaces: [{iface: eth9, area: \"0\"}]}}", []string{"eth9 (routing.ospf)"}},
		"rip":                         {"mode: router, routing: {rip: {interfaces: [{iface: eth9}]}}", []string{"eth9 (routing.rip)"}},
		"isis":                        {"mode: router, routing: {isis: {net: 49.0001.0000.0000.0001.00, interfaces: [{iface: eth9}]}}", []string{"eth9 (routing.isis)"}},
		"the bridge of a radio":       {"mode: router, nat: br-lan", nil},
		"vrrp":                        {"mode: router, routing: {vrrp: [{iface: eth9, vrid: 7, virtual_ips: [10.0.0.254/24]}]}", []string{"eth9 (routing.vrrp)"}},
	} {
		t.Run(name, func(t *testing.T) {
			image := "img"
			if strings.Contains(tc.device, "routing") {
				image = "{packages: {apt: [iproute2]}}"
			}
			sc := parseScenario(t, fmt.Sprintf(`
nodes:
  - {name: gw, runtime: network, image: %s, interfaces: [{name: eth1}, {name: eth2}, {name: wlan0, radio: {role: ap, ssid: p, frequency_mhz: 2412, bridge: br-lan}}], network_device: {%s}}
`, image, tc.device))
			var got []string
			for _, p := range DeployProblems(sc, nil) {
				if p.Code != CodeInterfaceUnknown || p.Section != SectionNetwork || p.Severity() != SeverityError || p.Remedy == "" ||
					!strings.Contains(p.Message, `Node "gw" has no interface `+p.Target.Field) {
					t.Errorf("problem = %+v", p)
				}
				got = append(got, strings.TrimSuffix(strings.TrimPrefix(p.Message, `Node "gw" has no interface `), "."))
			}
			for i := range tc.want {
				tc.want[i] = strings.Replace(tc.want[i], "(", "(named in ", 1)
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("missing = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestInterfaceUnknownToGoose checks a GOOSE binding on an interface its node lacks
// is reported in Protocols, and one on an interface it has is not.
func TestInterfaceUnknownToGoose(t *testing.T) {
	for _, protocol := range []string{GooseProtocol, GooseIcdProtocol} {
		node := schema.Node{Name: "relay", Interfaces: []schema.Interface{{Name: "eth1"}}, Protocols: []schema.ProtocolBinding{
			{Protocol: protocol, Config: map[string]string{"iface": "eth1"}},
			{Protocol: protocol, Config: map[string]string{"iface": "eth9"}},
			{Protocol: protocol, Config: map[string]string{}},
		}}
		want := []problemKey{{CodeInterfaceUnknown, ProblemTarget{TargetNode, "relay", "eth9"}, SectionProtocols}}
		if got := keysOf(unknownInterfaceProblems([]schema.Node{node})); !slices.Equal(got, want) {
			t.Errorf("%s: %+v, want %+v", protocol, got, want)
		}
	}
}
