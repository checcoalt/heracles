package render

import (
	"os"
	"reflect"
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
		OSPF: &schema.OSPFConfig{}, BGP: &schema.BGPConfig{},
		RIP: &schema.RIPConfig{}, ISIS: &schema.ISISConfig{},
		VRRP: []schema.VRRPInstance{{Iface: "eth1", VRID: 1}},
	}
	want := []string{"ospfd", "bgpd", "ripd", "isisd", "vrrpd"}
	if got := frrDaemons(r); !reflect.DeepEqual(got, want) {
		t.Fatalf("frrDaemons() = %v, want %v", got, want)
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
		{"bgp", &schema.RoutingConfig{BGP: &schema.BGPConfig{Redistribute: connected}}, true},
		{"rip", &schema.RoutingConfig{RIP: &schema.RIPConfig{Redistribute: connected}}, true},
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

// TestManagementDefaultGivesWay checks Docker's default route via eth0 is
// dropped, before FRR starts, only when the node authors one of its own.
func TestManagementDefaultGivesWay(t *testing.T) {
	const removal = "ip route del default dev eth0 2>/dev/null || true"
	for dst, want := range map[string]bool{"0.0.0.0/0": true, "10.1.0.0/16": false} {
		block := strings.Join(frrBlock(&schema.NetworkDeviceConfig{Routes: []schema.RouteRule{{Destination: dst, Via: "10.0.0.1"}}}), "\n")
		at, start := strings.Index(block, removal), strings.Index(block, "frrinit.sh start")
		if (at >= 0) != want || at > start {
			t.Errorf("route to %s: removal at %d, start at %d, want it %v\n%s", dst, at, start, want, block)
		}
	}
}
