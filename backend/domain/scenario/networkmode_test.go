package scenario

import (
	"strings"
	"testing"

	"heracles/backend/schema"
)

// TestNetworkModeTakesItsSettings checks a network device takes only the
// settings of its mode, and that a refusal names the setting and the mode.
func TestNetworkModeTakesItsSettings(t *testing.T) {
	const everyMode, routed, firewall = "switch router firewall", "router firewall", "firewall"
	for setting, tc := range map[string]struct{ yaml, modes string }{
		"vlans":           {"vlans: [{iface: eth1, mode: access, vlan_ids: [10]}]", everyMode},
		"stp":             {"stp: true", everyMode},
		"mirrors":         {"mirrors: [{from: eth1, to: eth2}]", everyMode},
		"rate_limit":      {"rate_limit: [{iface: eth1, rate: 1mbit}]", everyMode},
		"custom_lines":    {"custom_lines: [echo a]", everyMode},
		"vlans addresses": {"vlans: [{iface: eth1, mode: trunk, vlan_ids: [10], addresses: [{vlan_id: 10, address: 10.0.0.1/24}]}]", routed},
		"routes":          {"routes: [{destination: 10.0.9.0/24, via: 10.0.1.2}]", routed},
		"routing":         {"routing: {vrrp: [{iface: eth1, vrid: 1, virtual_ips: [10.0.0.254/24]}]}", routed},
		"nat":             {"nat: eth0", routed},
		"dnat":            {"dnat: [{port: 80, dest_ip: 10.0.1.5, dest_port: 80}]", routed},
		"vpn":             {"vpn: {listen_port: 51820, address: 10.9.0.1/24, private_key: k}", routed},
		"forward_allow":   {"forward_allow: [{in_iface: eth1, out_iface: eth2}]", firewall},
		"log_drops":       {"log_drops: true", firewall},
	} {
		for _, mode := range strings.Fields(everyMode) {
			t.Run(mode+" "+setting, func(t *testing.T) {
				_, err := parseDevice(t, "      mode: "+mode+"\n      "+tc.yaml+"\n")
				if strings.Contains(tc.modes, mode) {
					if err != nil {
						t.Fatalf("Parse: %v", err)
					}
					return
				}
				if want := "a " + mode + " takes no " + setting; err == nil || !strings.Contains(err.Error(), want) {
					t.Fatalf("Parse error = %v, want %q", err, want)
				}
			})
		}
	}
}

// TestNetworkModeIsRequired checks a network device without a mode, or with an
// unknown one, is refused, whatever else it sets.
func TestNetworkModeIsRequired(t *testing.T) {
	for _, device := range []string{"stp: true", "nat: eth0", "mode: hub", "mode: ''"} {
		if _, err := parseDevice(t, "      "+device+"\n"); err == nil || !strings.Contains(err.Error(), "mode must be switch, router or firewall") {
			t.Errorf("%s: error = %v, want the mode asked for", device, err)
		}
	}
}

// decodeWithRouter decodes a scenario of the one node line, over a router type
// and one, bare, that has no network device.
func decodeWithRouter(t *testing.T, node string) *Descriptor {
	t.Helper()
	types, err := DecodeTypes(map[string][]byte{
		"router": []byte("runtime: network\nimage: {packages: {apt: [iproute2]}}\nnetwork_device: {mode: router, stp: true}\n"),
		"bare":   []byte("runtime: network\nimage: {packages: {apt: [iproute2]}}\n"),
	})
	if err != nil {
		t.Fatal(err)
	}
	d, err := DecodeDescriptor([]byte("nodes:\n  - "+node+"\n"), types)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// TestNodeHasTheModeOfItsType checks a node that configures its network device
// keeps the mode of its type, which its scenario.yaml never holds.
func TestNodeHasTheModeOfItsType(t *testing.T) {
	d := decodeWithRouter(t, "{name: r1, type: router, network_device: {nat: eth0}}")
	// The second round reads what the first one wrote.
	for range 2 {
		sc, err := d.Scenario()
		if err != nil {
			t.Fatal(err)
		}
		if got := sc.Nodes[0].NetworkDevice; got.Mode != schema.NetworkModeRouter || got.NAT != "eth0" || got.STP {
			t.Fatalf("network device = %+v, want the node's own in the mode of the type", got)
		}
		if err := CheckDefaults(sc.Nodes, sc.Types); err != nil {
			t.Fatal(err)
		}
		d.SetTopology(sc.Topology)
		out, err := d.Marshal()
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(out), "mode:") {
			t.Fatalf("the node holds a mode:\n%s", out)
		}
		if d, err = DecodeDescriptor(out, d.Types()); err != nil {
			t.Fatal(err)
		}
	}
}

// TestNodeCannotSetItsMode checks a node with a type is refused a mode in
// scenario.yaml, its type's included, and a device over a type that has none.
func TestNodeCannotSetItsMode(t *testing.T) {
	for node, want := range map[string]string{
		"{name: a, type: router, network_device: {mode: firewall}}": "network_device.mode is not a field a node configures",
		"{name: a, type: router, network_device: {mode: router}}":   "network_device.mode is not a field a node configures",
		"{name: a, type: bare, network_device: {nat: eth0}}":        "mode must be switch, router or firewall",
	} {
		if _, err := decodeWithRouter(t, node).Scenario(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: error = %v, want %q", node, err, want)
		}
	}
}

// TestCheckDefaultsRefusesAnotherMode checks a client cannot send a node in
// another mode than its type's, configured or not, and may leave it unset.
func TestCheckDefaultsRefusesAnotherMode(t *testing.T) {
	sc, err := decodeWithRouter(t, "{name: a, type: router, network_device: {nat: eth0}}").Scenario()
	if err != nil {
		t.Fatal(err)
	}
	for mode, ok := range map[schema.NetworkMode]bool{"": true, schema.NetworkModeRouter: true, schema.NetworkModeFirewall: false} {
		sc.Nodes[0].NetworkDevice.Mode = mode
		if err := CheckDefaults(sc.Nodes, sc.Types); (err == nil) != ok {
			t.Errorf("mode %q: error = %v, want accepted %v", mode, err, ok)
		}
	}
	unset := []schema.Node{{Name: "b", Type: "router", NetworkDevice: &schema.NetworkDeviceConfig{STP: true}}}
	if err := CheckDefaults(unset, sc.Types); err != nil {
		t.Errorf("the type's device without its mode: %v", err)
	}
}
