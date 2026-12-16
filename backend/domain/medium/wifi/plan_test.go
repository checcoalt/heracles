package wifi

import (
	"reflect"
	"strings"
	"testing"

	"heracles/backend/schema"
)

// radioIface returns a simulated wireless interface with the given role on
// SSID "net" at 2412 MHz.
func radioIface(name string, role schema.RadioRole) schema.Interface {
	return schema.Interface{Name: name, Radio: &schema.Radio{Role: role, SSID: "net", FrequencyMHz: 2412}}
}

// node returns a node with the given interfaces.
func node(name string, ifaces ...schema.Interface) schema.Node {
	return schema.Node{Name: name, Interfaces: ifaces}
}

// wirelessLink returns a wireless link between the wlan0 radios of a and b.
func wirelessLink(a, b string) schema.Link {
	return schema.Link{
		A:        schema.Endpoint{Node: a, Iface: "wlan0"},
		B:        schema.Endpoint{Node: b, Iface: "wlan0"},
		Wireless: true,
	}
}

// radioSummary is the identity of one RadioSpec a test compares.
type radioSummary struct {
	node, name, mac string
	role            schema.RadioRole
	freq            float64
}

// summarize returns the identity of every radio in plan.
func summarize(plan Plan) []radioSummary {
	var out []radioSummary
	for _, r := range plan.Radios {
		out = append(out, radioSummary{r.Node, r.Name, r.MAC, r.Radio.Role, r.Radio.FrequencyMHz})
	}
	return out
}

// TestBuildPlanCollectsSimulatedRadios checks which interfaces become radios,
// in which order and with which hwsim MAC.
func TestBuildPlanCollectsSimulatedRadios(t *testing.T) {
	realCard := radioIface("wlan1", schema.RadioRoleAP)
	realCard.Radio.Port = "lab-radio"
	fiveGHz := radioIface("wlan1", schema.RadioRoleAP)
	fiveGHz.Radio.FrequencyMHz = 5180
	wired := schema.Interface{Name: "eth0", Address: "10.0.0.1/24"}

	cases := []struct {
		name  string
		nodes []schema.Node
		want  []radioSummary
	}{
		{
			name:  "one radio per node in declaration order",
			nodes: []schema.Node{node("ap", radioIface("wlan0", schema.RadioRoleAP)), node("sta", radioIface("wlan0", schema.RadioRoleStation))},
			want: []radioSummary{
				{"ap", "wlan0", "02:00:00:00:00:00", schema.RadioRoleAP, 2412},
				{"sta", "wlan0", "02:00:00:00:01:00", schema.RadioRoleStation, 2412},
			},
		},
		{
			name:  "two radios on one node keep their own channels",
			nodes: []schema.Node{node("repeater", radioIface("wlan0", schema.RadioRoleStation), fiveGHz)},
			want: []radioSummary{
				{"repeater", "wlan0", "02:00:00:00:00:00", schema.RadioRoleStation, 2412},
				{"repeater", "wlan1", "02:00:00:00:01:00", schema.RadioRoleAP, 5180},
			},
		},
		{
			name:  "unlinked monitor radio is collected",
			nodes: []schema.Node{node("sniffer", radioIface("wlan0", schema.RadioRoleMonitor))},
			want:  []radioSummary{{"sniffer", "wlan0", "02:00:00:00:00:00", schema.RadioRoleMonitor, 2412}},
		},
		{
			name:  "real radio and wired interface are skipped",
			nodes: []schema.Node{node("router", wired, radioIface("wlan0", schema.RadioRoleAP), realCard)},
			want:  []radioSummary{{"router", "wlan0", "02:00:00:00:00:00", schema.RadioRoleAP, 2412}},
		},
		{
			name:  "wired-only scenario has no radio",
			nodes: []schema.Node{node("a", wired)},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			plan, err := BuildPlan(tc.nodes, nil)
			if err != nil {
				t.Fatalf("BuildPlan: %v", err)
			}
			if got := summarize(plan); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("radios = %+v, want %+v", got, tc.want)
			}
			if len(plan.Associations) != 0 {
				t.Fatalf("Associations = %+v, want none without links", plan.Associations)
			}
		})
	}
}

// TestBuildPlanPairsWirelessLinks checks the associations derived from the
// links, and their slot order.
func TestBuildPlanPairsWirelessLinks(t *testing.T) {
	apSta := []schema.Node{node("ap", radioIface("wlan0", schema.RadioRoleAP)), node("sta", radioIface("wlan0", schema.RadioRoleStation))}
	cases := []struct {
		name  string
		nodes []schema.Node
		links []schema.Link
		want  []Association
	}{
		{
			name:  "access point first",
			nodes: apSta,
			links: []schema.Link{wirelessLink("ap", "sta")},
			want:  []Association{{NodeA: "ap", RadioA: "wlan0", NodeB: "sta", RadioB: "wlan0"}},
		},
		{
			name:  "station as endpoint A still puts the access point in A",
			nodes: apSta,
			links: []schema.Link{wirelessLink("sta", "ap")},
			want:  []Association{{NodeA: "ap", RadioA: "wlan0", NodeB: "sta", RadioB: "wlan0"}},
		},
		{
			name:  "mesh pair keeps endpoint order",
			nodes: []schema.Node{node("mp2", radioIface("wlan0", schema.RadioRoleMesh)), node("mp1", radioIface("wlan0", schema.RadioRoleMesh))},
			links: []schema.Link{wirelessLink("mp1", "mp2")},
			want:  []Association{{NodeA: "mp1", RadioA: "wlan0", NodeB: "mp2", RadioB: "wlan0"}},
		},
		{
			name: "one access point serves two stations",
			nodes: []schema.Node{
				node("ap", radioIface("wlan0", schema.RadioRoleAP)),
				node("sta1", radioIface("wlan0", schema.RadioRoleStation)),
				node("sta2", radioIface("wlan0", schema.RadioRoleStation)),
			},
			links: []schema.Link{wirelessLink("ap", "sta1"), wirelessLink("ap", "sta2")},
			want: []Association{
				{NodeA: "ap", RadioA: "wlan0", NodeB: "sta1", RadioB: "wlan0"},
				{NodeA: "ap", RadioA: "wlan0", NodeB: "sta2", RadioB: "wlan0"},
			},
		},
		{
			name:  "wired link is ignored",
			nodes: apSta,
			links: []schema.Link{{A: schema.Endpoint{Node: "ap", Iface: "eth1"}, B: schema.Endpoint{Node: "sta", Iface: "eth1"}}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			plan, err := BuildPlan(tc.nodes, tc.links)
			if err != nil {
				t.Fatalf("BuildPlan: %v", err)
			}
			if !reflect.DeepEqual(plan.Associations, tc.want) {
				t.Fatalf("Associations = %+v, want %+v", plan.Associations, tc.want)
			}
		})
	}
}

// TestBuildPlanRejectsInvalidLinks checks a wireless link that is not one
// ap and one station, or two mesh radios, or that names an undeclared radio.
func TestBuildPlanRejectsInvalidLinks(t *testing.T) {
	cases := []struct {
		name    string
		roleA   schema.RadioRole
		roleB   schema.RadioRole
		link    schema.Link
		wantErr string
	}{
		{"two stations", schema.RadioRoleStation, schema.RadioRoleStation, wirelessLink("a", "b"), "not a valid pairing"},
		{"two access points", schema.RadioRoleAP, schema.RadioRoleAP, wirelessLink("a", "b"), "not a valid pairing"},
		{"mesh with access point", schema.RadioRoleAP, schema.RadioRoleMesh, wirelessLink("a", "b"), "not a valid pairing"},
		{
			"undeclared radio", schema.RadioRoleAP, schema.RadioRoleStation,
			schema.Link{A: schema.Endpoint{Node: "a", Iface: "wlan1"}, B: schema.Endpoint{Node: "b", Iface: "wlan0"}, Wireless: true},
			"undeclared radio",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			nodes := []schema.Node{node("a", radioIface("wlan0", tc.roleA)), node("b", radioIface("wlan0", tc.roleB))}
			plan, err := BuildPlan(nodes, []schema.Link{tc.link})
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("BuildPlan = %v, want an error containing %q", err, tc.wantErr)
			}
			if !reflect.DeepEqual(plan, Plan{}) {
				t.Fatalf("plan = %+v, want the zero Plan on error", plan)
			}
		})
	}
}

// TestBuildPlanAddressesTheRadios checks the address, interface MAC, gateway
// and routes each RadioSpec carries.
func TestBuildPlanAddressesTheRadios(t *testing.T) {
	cases := []struct {
		name        string
		iface       schema.Interface
		gateway     string
		egress      *schema.Egress
		wantMAC     string
		wantGateway string
		wantRoutes  []string
	}{
		{
			name:    "no gateway keeps the derived MAC",
			iface:   schema.Interface{Name: "wlan0", Address: "10.0.0.2/24", Radio: &schema.Radio{Role: schema.RadioRoleStation}},
			wantMAC: schema.DerivedMAC("sta", "wlan0"),
		},
		{
			name:        "gateway in the subnet is the default route",
			iface:       schema.Interface{Name: "wlan0", Address: "10.0.0.2/24", MAC: "02:00:00:00:aa:01", Radio: &schema.Radio{Role: schema.RadioRoleStation}},
			gateway:     "10.0.0.1",
			wantMAC:     "02:00:00:00:aa:01",
			wantGateway: "10.0.0.1",
		},
		{
			name:        "egress node routes only the other subnets",
			iface:       schema.Interface{Name: "wlan0", Address: "10.0.0.2/24", Radio: &schema.Radio{Role: schema.RadioRoleStation}},
			gateway:     "10.0.0.1",
			egress:      &schema.Egress{Mode: schema.EgressInternet},
			wantMAC:     schema.DerivedMAC("sta", "wlan0"),
			wantGateway: "10.0.0.1",
			wantRoutes:  []string{"10.9.0.0/24"},
		},
		{
			name:    "gateway outside the subnet is not taken",
			iface:   schema.Interface{Name: "wlan0", Address: "10.5.0.2/24", Radio: &schema.Radio{Role: schema.RadioRoleStation}},
			gateway: "10.0.0.1",
			wantMAC: schema.DerivedMAC("sta", "wlan0"),
		},
		{
			name:    "unaddressed radio takes no gateway",
			iface:   schema.Interface{Name: "wlan0", Radio: &schema.Radio{Role: schema.RadioRoleStation}},
			gateway: "10.0.0.1",
			wantMAC: schema.DerivedMAC("sta", "wlan0"),
		},
		{
			name:    "monitor radio takes no gateway",
			iface:   schema.Interface{Name: "wlan0", Address: "10.0.0.9/24", Radio: &schema.Radio{Role: schema.RadioRoleMonitor}},
			gateway: "10.0.0.1",
			wantMAC: schema.DerivedMAC("sta", "wlan0"),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sta := node("sta", tc.iface)
			sta.Gateway, sta.Egress = tc.gateway, tc.egress
			other := node("ap", schema.Interface{Name: "eth1", Address: "10.9.0.1/24"})
			plan, err := BuildPlan([]schema.Node{sta, other}, nil)
			if err != nil {
				t.Fatalf("BuildPlan: %v", err)
			}
			got := plan.Radios[0]
			if got.Address != tc.iface.Address || got.IfaceMAC != tc.wantMAC || got.Gateway != tc.wantGateway || !reflect.DeepEqual(got.Routes, tc.wantRoutes) {
				t.Fatalf("radio = %+v, want address %q, MAC %q, gateway %q, routes %v",
					got, tc.iface.Address, tc.wantMAC, tc.wantGateway, tc.wantRoutes)
			}
			if got.MAC != "02:00:00:00:00:00" {
				t.Fatalf("hwsim MAC = %q, want it independent of the interface MAC", got.MAC)
			}
		})
	}
}

// TestPlanRadiosOf checks radiosOf returns only the node's radios, in order.
func TestPlanRadiosOf(t *testing.T) {
	plan := Plan{Radios: []RadioSpec{{Node: "a", Name: "wlan0"}, {Node: "b", Name: "wlan0"}, {Node: "a", Name: "wlan1"}}}
	want := []RadioSpec{{Node: "a", Name: "wlan0"}, {Node: "a", Name: "wlan1"}}
	if got := plan.radiosOf("a"); !reflect.DeepEqual(got, want) {
		t.Fatalf("radiosOf(a) = %+v, want %+v", got, want)
	}
	if got := plan.radiosOf("missing"); got != nil {
		t.Fatalf("radiosOf(missing) = %+v, want nil", got)
	}
}

// TestPlanHasAccessPoint checks a station radio is matched by node and
// interface on the B side of an association.
func TestPlanHasAccessPoint(t *testing.T) {
	plan := Plan{Associations: []Association{{NodeA: "ap", RadioA: "wlan0", NodeB: "sta", RadioB: "wlan1"}}}
	cases := []struct {
		node, radio string
		want        bool
	}{
		{"sta", "wlan1", true},
		{"sta", "wlan0", false},
		{"ap", "wlan0", false},
	}
	for _, tc := range cases {
		if got := plan.hasAccessPoint(tc.node, tc.radio); got != tc.want {
			t.Errorf("hasAccessPoint(%s, %s) = %v, want %v", tc.node, tc.radio, got, tc.want)
		}
	}
}
