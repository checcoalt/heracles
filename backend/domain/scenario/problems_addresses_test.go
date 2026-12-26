package scenario

import (
	"net/netip"
	"slices"
	"strings"
	"testing"
)

// host writes a node with its interface eth1, more being other fields of it.
func host(name, address, more string) string {
	return "  - {name: " + name + ", image: img, interfaces: [{name: eth1, address: \"" + address + "\"}]" + more + "}\n"
}

// switchNode writes a switch with ports p1 to p4, device being other settings of it.
func switchNode(name, device string) string {
	return "  - {name: " + name + ", runtime: network, image: img, interfaces: [{name: p1}, {name: p2}, {name: p3}, {name: p4}], network_device: {mode: switch" + device + "}}\n"
}

// routerNode writes a router with the addresses of its interfaces eth1 and eth2.
func routerNode(name, one, two string) string {
	return "  - {name: " + name + ", runtime: network, image: img, interfaces: [{name: eth1, address: \"" + one + "\"}, {name: eth2, address: \"" + two + "\"}], network_device: {mode: router}}\n"
}

// cables writes the links of a scenario, each "node.iface node.iface".
func cables(links ...string) string {
	end := func(s string) string {
		node, iface, _ := strings.Cut(s, ".")
		return "{node: " + node + ", iface: " + iface + "}"
	}
	lines := []string{"links:"}
	for _, l := range links {
		a, b, _ := strings.Cut(l, " ")
		lines = append(lines, "  - endpoints: ["+end(a)+", "+end(b)+"]")
	}
	return strings.Join(lines, "\n") + "\n"
}

// TestAddressProblems checks the conflicts of addresses on the segments the
// scenario tells whole, and that nothing is said of the others: each case lists
// its problems as "code node.field".
func TestAddressProblems(t *testing.T) {
	a, b, c := host("a", "10.0.0.1/24", ""), host("b", "10.0.0.2/24", ""), host("c", "10.0.0.3/24", "")
	twin, stranger, second := host("b", "10.0.0.1/24", ""), host("b", "10.0.1.2/24", ""), host("c", "10.0.1.3/24", "")
	lost, router := host("a", "10.0.0.1/24", ", gateway: 10.0.0.254"), routerNode("r", "10.0.0.254/24", "10.0.1.254/24")
	sw, cable, both := switchNode("sw", ""), cables("a.eth1 b.eth1"), cables("a.eth1 sw.p1", "b.eth1 sw.p2")
	all := cables("a.eth1 sw.p1", "b.eth1 sw.p2", "c.eth1 sw.p3")
	twins, unjoined, unknown := []string{"address_duplicate b.eth1"}, []string{"subnets_unjoined b.eth1"}, []string{"gateway_unknown a.gateway"}
	radio := func(name, role, address string) string {
		return "  - {name: " + name + ", image: img, interfaces: [{name: wlan0, address: " + address + ", radio: {frequency_mhz: 2412, ssid: plant, role: " + role + "}}]}\n"
	}
	// ap is a router with an access point and a gateway
	ap := func(option string) string {
		return "  - {name: c, runtime: network, image: img, gateway: 10.0.0.254, network_device: {mode: router}, interfaces: [{name: wlan0, address: 10.0.0.3/24, radio: {frequency_mhz: 2412, ssid: plant, role: ap, " + option + "}}]}\n"
	}
	vrrp := strings.Replace(strings.Replace(routerNode("r", "10.0.0.253/24", ""), "mode: router", "mode: router, routing: {vrrp: [{iface: eth1, vrid: 7, virtual_ips: [10.0.0.254/24]}]}", 1), "image: img", "image: {packages: {apt: [iproute2]}}", 1)

	for name, tc := range map[string]struct {
		body string
		want []string
	}{
		"sound":                                {a + b + sw + both, nil},
		"one address on a cable":               {a + twin + cable, twins},
		"one address over two switches":        {a + twin + sw + switchNode("sx", "") + cables("a.eth1 sw.p1", "sw.p4 sx.p4", "sx.p1 b.eth1"), twins},
		"one address on two stations":          {radio("ap", "ap", "10.0.0.9/24") + radio("s1", "station", "10.0.0.1/24") + radio("s2", "station", "10.0.0.1/24") + cables("ap.wlan0 s1.wlan0", "ap.wlan0 s2.wlan0"), []string{"address_duplicate s2.wlan0"}},
		"one address twice on a node":          {strings.Replace(a, "}]}", "}, {name: eth2, address: 10.0.0.1/24}]}", 1) + sw + cables("a.eth1 sw.p1", "a.eth2 sw.p2"), []string{"address_duplicate a.eth2"}},
		"one address on two segments":          {a + twin + router + cables("a.eth1 r.eth1", "b.eth1 r.eth2"), []string{"subnets_unjoined r.eth2"}},
		"one address with no cable":            {a + twin, nil},
		"a switch with vlans":                  {a + twin + switchNode("sw", ", vlans: [{iface: p1, mode: access, vlan_ids: [10]}]") + both, nil},
		"a switch with custom lines":           {a + twin + switchNode("sw", ", custom_lines: [\"true\"]") + both, nil},
		"beside a node without an address":     {a + twin + host("c", "", "") + sw + all, twins},
		"two subnets beside such a node":       {a + stranger + host("c", "", "") + sw + all, nil},
		"a gateway beside such a node":         {lost + b + host("c", "", "") + sw + all, nil},
		"beside a real segment":                {a + twin + "  - {name: c, runtime: hardware, hardware: {kind: ethernet, port: uplink}, interfaces: [{name: eth1}]}\n" + sw + all, twins},
		"two subnets on a cable":               {a + stranger + cable, unjoined},
		"two subnets, said once":               {a + stranger + second + sw + all, unjoined},
		"two subnets a node joins":             {a + stranger + sw + strings.Replace(host("c", "10.0.0.3/24", ""), "}]}", "}, {name: eth2, address: 10.0.1.3/24}]}", 1) + cables("a.eth1 sw.p1", "b.eth1 sw.p2", "c.eth1 sw.p3", "c.eth2 sw.p4"), nil},
		"one subnet, a wrong mask":             {a + host("b", "10.0.5.2/16", "") + cable, nil},
		"two subnets a router joins":           {a + stranger + sw + router + cables("a.eth1 sw.p1", "b.eth1 sw.p2", "r.eth1 sw.p3", "r.eth2 sw.p4"), nil},
		"a gateway on a router":                {lost + b + sw + router + cables("a.eth1 sw.p1", "b.eth1 sw.p2", "r.eth1 sw.p3"), nil},
		"beside a radio with a bridge":         {ap("bridge: br0") + strings.Replace(radio("s1", "station", "10.0.0.1/24"), "image: img", "image: img, gateway: 10.0.0.254", 1) + cables("c.wlan0 s1.wlan0"), nil},
		"on a real radio":                      {ap("port: uplink, security: {mode: wpa2-psk, passphrase: longenough}"), nil},
		"a gateway beside a switch with vlans": {lost + b + switchNode("sw", ", vlans: [{iface: p1, mode: access, vlan_ids: [10]}]") + cables("a.eth1 sw.p1"), nil},
		"a gateway beside custom lines":        {lost + b + switchNode("sw", ", custom_lines: [\"true\"]") + cables("a.eth1 sw.p1"), nil},
		"a gateway beside a real segment":      {lost + b + "  - {name: c, runtime: hardware, hardware: {kind: ethernet, port: uplink}, interfaces: [{name: eth1, address: 10.0.0.3/24}]}\n" + sw + all, nil},
		"beside a node that runs a script":     {lost + b + "  - {name: c, runtime: network, image: img, script: files/c.sh, interfaces: [{name: eth1, address: 10.0.0.3/24}]}\n" + sw + all, nil},
		"a gateway by vrrp":                    {lost + vrrp + cables("a.eth1 r.eth1"), nil},
		"a gateway nobody has":                 {lost + b + c + sw + all, unknown},
		"a gateway on another segment":         {lost + b + router + cable, unknown},
		"its own gateway":                      {host("a", "10.0.0.1/24", ", gateway: 10.0.0.1") + b + cable, unknown},
		"a gateway with no cable yet":          {lost, nil},
		"a gateway Linux refuses":              {host("a", "10.0.0.1/24", ", gateway: 10.0.0.255") + b + cable, []string{"gateway_refused a.gateway"}},
		"a gateway Linux refuses, no cable":    {host("a", "10.0.0.1/24", ", gateway: 10.0.0.255"), []string{"gateway_refused a.gateway"}},
		"the address of no host, on its cable": {a + host("b", "127.0.0.1/8", "") + cable, []string{"address_not_host b.eth1"}},
	} {
		t.Run(name, func(t *testing.T) {
			var got []string
			for _, p := range DeployProblems(parseScenario(t, "nodes:\n"+tc.body), nil) {
				got = append(got, p.Code+" "+p.Target.Name+"."+p.Target.Field)
				if (p.Severity() == SeverityError) != (p.Code == CodeGatewayRefused) || p.Section != SectionInterfaces || p.Remedy == "" || !strings.Contains(p.Message, `Node "`+p.Target.Name+`"`) {
					t.Errorf("problem = %+v", p)
				}
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("problems = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestNotHost checks which addresses of a subnet no host may have.
func TestNotHost(t *testing.T) {
	for cidr, want := range map[string]string{
		"10.0.0.0/24": "network", "10.0.0.255/24": "broadcast", "224.0.0.5/24": "multicast", "127.0.0.1/8": "loopback", "0.0.0.0/32": "no address",
		"10.0.0.1/24": "", "10.0.0.255/16": "", "10.0.0.0/31": "", "10.0.0.1/31": "", "10.0.0.255/32": "",
	} {
		p := netip.MustParsePrefix(cidr)
		if got := notHost(p, p.Addr()); (got == "") != (want == "") || !strings.Contains(got, want) {
			t.Errorf("%s: %q, want %q", cidr, got, want)
		}
	}
}
