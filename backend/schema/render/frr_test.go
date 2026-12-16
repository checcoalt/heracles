package render

import (
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"heracles/backend/schema"
)

// TestFRRDaemons checks each protocol enables its daemon and nil routing
// enables none.
func TestFRRDaemons(t *testing.T) {
	if got := frrDaemons(nil); got != nil {
		t.Fatalf("frrDaemons(nil) = %v, want nil", got)
	}
	r := &schema.RoutingConfig{
		OSPF: &schema.OSPFConfig{}, OSPF6: &schema.OSPF6Config{}, BGP: &schema.BGPConfig{},
		RIP: &schema.RIPConfig{}, RIPng: &schema.RIPngConfig{}, ISIS: &schema.ISISConfig{},
		VRRP: []schema.VRRPInstance{{Iface: "eth1", VRID: 1}},
	}
	want := []string{"ospfd", "ospf6d", "bgpd", "ripd", "ripngd", "isisd", "vrrpd"}
	if got := frrDaemons(r); !reflect.DeepEqual(got, want) {
		t.Fatalf("frrDaemons() = %v, want %v", got, want)
	}
}

// TestStaticRouteLine checks each family gets its own FRR command, whatever
// spelling the prefix length uses.
func TestStaticRouteLine(t *testing.T) {
	cases := []struct{ dst, via, want string }{
		{"10.0.0.0/24", "10.0.1.1", "ip route 10.0.0.0/24 10.0.1.1"},
		{"fd00::/64", "fd00:1::1", "ipv6 route fd00::/64 fd00:1::1"},
		{"fd00::/064", "fd00:1::1", "ipv6 route fd00::/064 fd00:1::1"},
	}
	for _, tc := range cases {
		if got := staticRouteLine(schema.RouteRule{Destination: tc.dst, Via: tc.via}); got != tc.want {
			t.Errorf("staticRouteLine(%s) = %q, want %q", tc.dst, got, tc.want)
		}
	}
}

// TestRedistributesConnected checks the eth0 route-map is rendered exactly
// when some protocol redistributes connected routes.
func TestRedistributesConnected(t *testing.T) {
	connected := []schema.RouteSource{schema.RouteSourceStatic, schema.RouteSourceConnected}
	static := []schema.RouteSource{schema.RouteSourceStatic}
	cases := []struct {
		name string
		r    *schema.RoutingConfig
		want bool
	}{
		{"no protocol", &schema.RoutingConfig{}, false},
		{"static only", &schema.RoutingConfig{RIP: &schema.RIPConfig{Redistribute: static}, BGP: &schema.BGPConfig{Redistribute: static}}, false},
		{"ospf", &schema.RoutingConfig{OSPF: &schema.OSPFConfig{Redistribute: connected}}, true},
		{"ospf6", &schema.RoutingConfig{OSPF6: &schema.OSPF6Config{Redistribute: connected}}, true},
		{"bgp", &schema.RoutingConfig{BGP: &schema.BGPConfig{Redistribute: connected}}, true},
		{"rip", &schema.RoutingConfig{RIP: &schema.RIPConfig{Redistribute: connected}}, true},
		{"ripng", &schema.RoutingConfig{RIPng: &schema.RIPngConfig{Redistribute: connected}}, true},
		{"isis", &schema.RoutingConfig{ISIS: &schema.ISISConfig{Redistribute: connected}}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := redistributesConnected(tc.r); got != tc.want {
				t.Fatalf("redistributesConnected() = %v, want %v", got, tc.want)
			}
			got := strings.Contains(strings.Join(routingConf(tc.r), "\n"), "route-map HERACLES-CONNECTED deny 10\n match interface eth0")
			if got != tc.want {
				t.Fatalf("routingConf() renders the eth0 route-map = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestISISConfPasswords checks both password modes render their FRR keyword
// on circuits, area and domain.
func TestISISConfPasswords(t *testing.T) {
	for mode, keyword := range map[schema.PasswordAuthMode]string{schema.PasswordMD5: "md5", schema.PasswordText: "clear"} {
		got := strings.Join(isisConf(&schema.ISISConfig{
			NET:        "49.0001.0000.0000.0001.00",
			Interfaces: []schema.ISISInterface{{Iface: "eth1"}},
			Auth:       &schema.PasswordAuth{Mode: mode, Key: "s3cret"},
		}), "\n")
		for _, want := range []string{" isis password " + keyword + " s3cret", " area-password " + keyword + " s3cret", " domain-password " + keyword + " s3cret"} {
			if !strings.Contains(got, want) {
				t.Errorf("mode %s: missing %q\n%s", mode, want, got)
			}
		}
	}
}

// TestISISLevels checks each level's is-type and redistribution level.
func TestISISLevels(t *testing.T) {
	cases := []struct {
		level            schema.ISISLevel
		isType, redLevel string
	}{
		{schema.ISISLevel1, "level-1", "level-1"},
		{schema.ISISLevel2, "level-2-only", "level-2"},
		{schema.ISISLevel12, "level-1-2", "level-2"},
		{"", "level-1-2", "level-2"},
	}
	for _, tc := range cases {
		if got := isisType(tc.level); got != tc.isType {
			t.Errorf("isisType(%q) = %q, want %q", tc.level, got, tc.isType)
		}
		if got := isisRedistributeLevel(tc.level); got != tc.redLevel {
			t.Errorf("isisRedistributeLevel(%q) = %q, want %q", tc.level, got, tc.redLevel)
		}
	}
}

// TestVRRPConfDefaults checks an instance with no version runs the default,
// and preemption is disabled unless asked for.
func TestVRRPConfDefaults(t *testing.T) {
	got := vrrpConf(schema.VRRPInstance{Iface: "eth1", VRID: 5, VirtualIPs: []string{"10.0.0.254/24"}})
	want := []string{"interface eth1", " vrrp 5 version 3", " no vrrp 5 preempt", " vrrp 5 ip 10.0.0.254", "!"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("vrrpConf() = %q, want %q", got, want)
	}
}

// TestVRRPMacvlans checks one macvlan per family with addresses, IPv4
// first, with the RFC 5798 virtual MACs.
func TestVRRPMacvlans(t *testing.T) {
	v4 := vrrpMacvlan{parent: "eth1", name: "vrrp4-16", mac: "00:00:5e:00:01:10", addrs: []string{"10.0.0.254/24", "10.0.1.254/24"}}
	v6 := vrrpMacvlan{parent: "eth1", name: "vrrp6-16", mac: "00:00:5e:00:02:10", addrs: []string{"fd00::1/64"}}
	cases := []struct {
		name string
		vips []string
		want []vrrpMacvlan
	}{
		{"no address", nil, nil},
		{"ipv6 only", []string{"fd00::1/64"}, []vrrpMacvlan{v6}},
		{"dual stack", []string{"fd00::1/64", "10.0.0.254/24", "10.0.1.254/24"}, []vrrpMacvlan{v4, v6}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := vrrpMacvlans(schema.VRRPInstance{Iface: "eth1", VRID: 16, VirtualIPs: tc.vips})
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("vrrpMacvlans() = %+v, want %+v", got, tc.want)
			}
		})
	}
}

// TestBGPAddressFamily checks a family with no neighbor or network renders
// nothing, and a redistributed source enters only the families it carries.
func TestBGPAddressFamily(t *testing.T) {
	b := &schema.BGPConfig{
		ASN:          65001,
		Neighbors:    []schema.BGPNeighbor{{Address: "10.0.0.2", RemoteASN: 65002, MaxPrefix: 10}},
		Redistribute: []schema.RouteSource{schema.RouteSourceOSPF6, schema.RouteSourceOSPF},
	}
	if got := bgpAddressFamily(b, ipFamilies[1]); got != nil {
		t.Fatalf("ipv6 family = %q, want nil", got)
	}
	want := []string{
		" address-family ipv4 unicast",
		"  neighbor 10.0.0.2 activate",
		"  neighbor 10.0.0.2 maximum-prefix 10",
		"  redistribute ospf",
		" exit-address-family",
	}
	if got := bgpAddressFamily(b, ipFamilies[0]); !reflect.DeepEqual(got, want) {
		t.Fatalf("ipv4 family = %q, want %q", got, want)
	}
}

// TestFRRConfFull checks a router authoring every protocol renders the
// golden frr.conf in testdata.
func TestFRRConfFull(t *testing.T) {
	want, err := os.ReadFile("testdata/full_frr.conf")
	if err != nil {
		t.Fatalf("read golden: %v", err)
	}
	if got := strings.Join(frrConf(fullRoutingDevice()), "\n") + "\n"; got != string(want) {
		t.Fatalf("frrConf() =\n%s\nwant\n%s", got, want)
	}
}

// TestFRRBlock checks FRR is guarded, its daemons enabled, the config
// written through a quoted heredoc and its log followed.
func TestFRRBlock(t *testing.T) {
	if got := frrBlock(&schema.NetworkDeviceConfig{}); got != nil {
		t.Fatalf("frrBlock() without routes = %q, want nil", got)
	}
	got := strings.Join(frrBlock(fullRoutingDevice()), "\n")
	for _, want := range []string{
		"[ -x /usr/lib/frr/frrinit.sh ] ||",
		"sed -i 's/^ospfd=no$/ospfd=yes/' /etc/frr/daemons",
		"sed -i 's/^vrrpd=no$/vrrpd=yes/' /etc/frr/daemons",
		"cat > /etc/frr/frr.conf <<'EOF'\nfrr defaults traditional",
		"!\nEOF\n/usr/lib/frr/frrinit.sh start\n(tail -F /var/log/frr/frr.log 2>/dev/null) &",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("frrBlock() missing %q\n%s", want, got)
		}
	}
}

// TestManagementDefaultRemoval checks the eth0 default is dropped only in
// the families an authored default route covers, in any spelling, and before
// FRR starts.
func TestManagementDefaultRemoval(t *testing.T) {
	const (
		v4 = "ip route del default dev eth0 2>/dev/null || true"
		v6 = "ip -6 route del default dev eth0 2>/dev/null || true"
	)
	cases := []struct {
		name string
		dsts []string
		want []string
	}{
		{"no route", nil, nil},
		{"no default route", []string{"10.1.0.0/16", "fd00::/64"}, nil},
		{"ipv4 default", []string{"0.0.0.0/0"}, []string{v4}},
		{"ipv6 default", []string{"::/0"}, []string{v6}},
		{"both, ipv4 first", []string{"::/0", "0.0.0.0/0"}, []string{v4, v6}},
		{"ipv6 default spelled out", []string{"0::/0"}, []string{v6}},
		{"zero-padded lengths", []string{"0.0.0.0/00", "::/00"}, []string{v4, v6}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var routes []schema.RouteRule
			for _, d := range tc.dsts {
				routes = append(routes, schema.RouteRule{Destination: d, Via: "10.0.0.1"})
			}
			if got := managementDefaultRemoval(routes); !slices.Equal(got, tc.want) {
				t.Fatalf("managementDefaultRemoval(%v) = %q, want %q", tc.dsts, got, tc.want)
			}
		})
	}
	block := strings.Join(frrBlock(&schema.NetworkDeviceConfig{Routes: []schema.RouteRule{{Destination: "0.0.0.0/0", Via: "10.0.0.1"}}}), "\n")
	if del, start := strings.Index(block, v4), strings.Index(block, "frrinit.sh start"); del < 0 || del > start {
		t.Fatalf("frrBlock() must drop the eth0 default before FRR starts\n%s", block)
	}
}
