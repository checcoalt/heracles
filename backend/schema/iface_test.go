package schema

import (
	"slices"
	"testing"
)

// TestDerivedMACMatchesTheEditor checks DerivedMAC against vectors computed
// by the editor's deriveMac (frontend/tests/domain/mac.test.ts holds the
// same), so the MAC the canvas shows is the one deployed.
func TestDerivedMACMatchesTheEditor(t *testing.T) {
	cases := map[string]struct{ node, iface, want string }{
		"ascii names":         {"plc1", "eth1", "02:29:15:41:3a:1a"},
		"long node name":      {"dam-power-openplc", "eth1", "02:86:da:f1:44:0a"},
		"wireless interface":  {"ap", "wlan0", "02:d9:7f:8c:a2:09"},
		"non-ascii node name": {"node-é", "eth0", "02:79:cf:e0:0d:cd"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if got := DerivedMAC(tc.node, tc.iface); got != tc.want {
				t.Errorf("DerivedMAC(%q, %q) = %s, want %s", tc.node, tc.iface, got, tc.want)
			}
		})
	}
}

// TestNodeEffectiveMAC checks an authored MAC wins, an unauthored one is
// derived, and a real radio without an authored MAC keeps its card's ("").
func TestNodeEffectiveMAC(t *testing.T) {
	n := Node{Name: "plc1"}
	cases := map[string]struct {
		iface Interface
		want  string
	}{
		"derived when not authored":       {Interface{Name: "eth1"}, "02:29:15:41:3a:1a"},
		"authored wins":                   {Interface{Name: "eth2", MAC: "02:00:00:00:00:09"}, "02:00:00:00:00:09"},
		"simulated radio is derived":      {Interface{Name: "eth1", Radio: &Radio{}}, "02:29:15:41:3a:1a"},
		"real radio keeps the card's MAC": {Interface{Name: "wlan1", Radio: &Radio{Port: "radio0"}}, ""},
		"a CAN interface has none":        {Interface{Name: "can0", CAN: true}, ""},
		"real radio with authored MAC":    {Interface{Name: "wlan1", MAC: "02:00:00:00:00:07", Radio: &Radio{Port: "radio0"}}, "02:00:00:00:00:07"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if got := n.EffectiveMAC(tc.iface); got != tc.want {
				t.Errorf("EffectiveMAC() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestNodeInterface checks Interface finds a declared interface by name and
// reports an undeclared one as missing.
func TestNodeInterface(t *testing.T) {
	n := Node{Interfaces: []Interface{{Name: "eth1", Address: "10.0.0.1/24"}, {Name: "wlan0", Radio: &Radio{}}}}
	cases := map[string]struct {
		name         string
		found, radio bool
	}{
		"wired interface":    {"eth1", true, false},
		"wireless interface": {"wlan0", true, true},
		"undeclared":         {"eth9", false, false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			i, ok := n.Interface(tc.name)
			if ok != tc.found || i.Wireless() != tc.radio || (ok && i.Name != tc.name) {
				t.Errorf("Interface(%q) = %+v, %v", tc.name, i, ok)
			}
		})
	}
}

// TestInterfaceRealRadio checks a radio is real only when it names a host
// port.
func TestInterfaceRealRadio(t *testing.T) {
	cases := map[string]struct {
		iface Interface
		want  bool
	}{
		"wired":           {Interface{Name: "eth0"}, false},
		"simulated radio": {Interface{Name: "wlan0", Radio: &Radio{Role: RadioRoleAP}}, false},
		"real radio":      {Interface{Name: "wlan1", Radio: &Radio{Role: RadioRoleAP, Port: "radio0"}}, true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if got := tc.iface.RealRadio(); got != tc.want {
				t.Errorf("RealRadio() = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestNodeHoldsHostHardware checks a node holds host hardware through either
// a hardware block or a real radio.
func TestNodeHoldsHostHardware(t *testing.T) {
	sim := Interface{Name: "wlan0", Radio: &Radio{}}
	card := Interface{Name: "wlan1", Radio: &Radio{Port: "radio0"}}
	cases := map[string]struct {
		node Node
		want bool
	}{
		"wired and simulated radio": {Node{Interfaces: []Interface{{Name: "eth0"}, sim}}, false},
		"real radio":                {Node{Interfaces: []Interface{sim, card}}, true},
		"hardware block":            {Node{Hardware: &HardwareSpec{Port: "uplink-a"}}, true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if got := tc.node.HoldsHostHardware(); got != tc.want {
				t.Errorf("HoldsHostHardware() = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestNodeGatewayRoutes checks what a node's gateway carries: the default
// route for a node without egress; for one granted egress, and for a proxy, only
// the scenario subnets it is not on, deduplicated and sorted; nothing without a
// gateway or a foreign subnet.
func TestNodeGatewayRoutes(t *testing.T) {
	c2 := Node{Name: "c2", Gateway: "10.10.22.1", Interfaces: []Interface{{Name: "eth1", Address: "10.10.22.30/24"}}}
	router := Node{Name: "ext-router", Interfaces: []Interface{
		{Name: "eth1", Address: "10.10.22.1/24"},
		{Name: "eth2", Address: "10.10.10.1/24"},
		{Name: "eth3", Address: "192.168.5.1/16"},
	}}
	plc := Node{Name: "plc", Interfaces: []Interface{{Name: "eth1", Address: "10.10.10.5/24"}, {Name: "mon0"}}}
	scenario := []Node{c2, router, plc}

	internet := c2
	internet.Egress = &Egress{Mode: EgressInternet}
	allowlist := c2
	allowlist.Egress = &Egress{Mode: EgressAllowlist, Allow: []string{"example.org:443"}}
	none := c2
	none.Egress = &Egress{Mode: EgressNone}
	proxy := c2
	proxy.Runtime = RuntimeProxy
	noGateway := c2
	noGateway.Gateway = ""
	elsewhere := c2
	elsewhere.Gateway = "10.10.10.1"
	unaddressed := c2
	unaddressed.Interfaces = []Interface{{Name: "eth1"}}

	cases := map[string]struct {
		node       Node
		nodes      []Node
		wantRoutes []string
		wantOK     bool
	}{
		"no egress takes the default route":         {c2, scenario, nil, true},
		"egress none takes the default route":       {none, scenario, nil, true},
		"internet egress routes only the scenario":  {internet, scenario, []string{"10.10.10.0/24", "192.168.0.0/16"}, true},
		"allowlist egress routes only the scenario": {allowlist, scenario, []string{"10.10.10.0/24", "192.168.0.0/16"}, true},
		"a proxy routes only the scenario":          {proxy, scenario, []string{"10.10.10.0/24", "192.168.0.0/16"}, true},
		"egress node with no foreign subnet":        {internet, []Node{internet}, nil, false},
		"no gateway":                                {noGateway, scenario, nil, false},
		"gateway on another subnet":                 {elsewhere, scenario, nil, false},
		"interface without an address":              {unaddressed, scenario, nil, false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			routes, ok := tc.node.GatewayRoutes(tc.node.Interfaces[0].Address, tc.nodes)
			if ok != tc.wantOK || !slices.Equal(routes, tc.wantRoutes) || (tc.wantRoutes == nil) != (routes == nil) {
				t.Fatalf("GatewayRoutes() = %#v, %v; want %#v, %v", routes, ok, tc.wantRoutes, tc.wantOK)
			}
		})
	}
}
