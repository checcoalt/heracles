package scenario

import (
	"reflect"
	"strings"
	"testing"

	"heracles/backend/schema"
	"heracles/backend/schema/render"
)

// parseRouter parses one router whose network_device also has device (YAML
// indented under the key) and returns its validated config.
func parseRouter(t *testing.T, device string) (*schema.NetworkDeviceConfig, error) {
	t.Helper()
	return parseDevice(t, "      mode: router\n"+device)
}

// parseDevice parses one network node whose network_device is device (YAML
// indented under the key) and returns its validated config.
func parseDevice(t *testing.T, device string) (*schema.NetworkDeviceConfig, error) {
	t.Helper()
	y := `
nodes:
  - name: r1
    runtime: network
    image: {packages: {apt: [iproute2]}}
    network_device:
` + device
	sc, err := Parse([]byte(y))
	if err != nil {
		return nil, err
	}
	return sc.Nodes[0].NetworkDevice, nil
}

// fullRouting is a routing block exercising every OSPF and BGP field.
const fullRouting = `
      routing:
        router_id: 1.1.1.1
        ospf:
          interfaces:
            - {iface: eth1, area: 0.0.0.0, cost: 10, network: point-to-point}
            - {iface: eth2, area: "0", passive: true}
          auth: {key_id: 1, key: s3cret}
          redistribute: [connected, static, bgp]
        bgp:
          asn: 65001
          neighbors:
            - address: 10.0.12.2
              remote_asn: 65002
              password: s3cret
              prefixes_in: [10.0.9.0/24]
              prefixes_out: [10.0.1.0/24]
              max_prefix: 10
            - {address: 10.0.13.2, remote_asn: 65003, prefixes_in: [10.0.8.0/24]}
          networks: [10.0.1.0/24, 10.0.2.0/24]
          redistribute: [ospf, connected]
`

// TestParseRoutingBlock checks a full routing block parses into the domain
// form, runs FRR, and survives the encode/validate
// round trip SaveTopology relies on unchanged.
func TestParseRoutingBlock(t *testing.T) {
	nd, err := parseRouter(t, fullRouting)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	r := nd.Routing
	if r == nil || r.RouterID != "1.1.1.1" || r.OSPF == nil || r.BGP == nil {
		t.Fatalf("Routing = %+v, want router id and both protocols", r)
	}
	want := []schema.OSPFInterface{
		{Iface: "eth1", Area: "0.0.0.0", Cost: 10, Network: schema.NetworkPointToPoint},
		{Iface: "eth2", Area: "0", Passive: true},
	}
	if !reflect.DeepEqual(r.OSPF.Interfaces, want) {
		t.Errorf("OSPF.Interfaces = %+v, want %+v", r.OSPF.Interfaces, want)
	}
	if r.OSPF.Auth == nil || r.OSPF.Auth.KeyID != 1 || r.OSPF.Auth.Key != "s3cret" {
		t.Errorf("OSPF.Auth = %+v", r.OSPF.Auth)
	}
	if !reflect.DeepEqual(r.OSPF.Redistribute, []schema.RouteSource{schema.RouteSourceConnected, schema.RouteSourceStatic, schema.RouteSourceBGP}) {
		t.Errorf("OSPF.Redistribute = %v", r.OSPF.Redistribute)
	}
	n := r.BGP.Neighbors[0]
	if r.BGP.ASN != 65001 || n.RemoteASN != 65002 || n.MaxPrefix != 10 || n.Password != "s3cret" ||
		!reflect.DeepEqual(n.PrefixesIn, []string{"10.0.9.0/24"}) || len(r.BGP.Networks) != 2 {
		t.Errorf("BGP = %+v", r.BGP)
	}
	if !nd.RunsFRR() {
		t.Error("RunsFRR = false, want a node with routing to run FRR")
	}

	again, err := networkDeviceToRaw(nd).validate()
	if err != nil {
		t.Fatalf("re-validate encoded config: %v", err)
	}
	if !reflect.DeepEqual(again, nd) {
		t.Errorf("round trip changed the config:\n got %+v\nwant %+v", again.Routing, nd.Routing)
	}
}

// TestValidateRoutingRejects checks every routing rule refuses its bad input
// with an error naming the problem.
func TestValidateRoutingRejects(t *testing.T) {
	ospf := func(body string) string {
		return "      routing:\n        ospf:\n" + body
	}
	bgp := func(body string) string {
		return "      routing:\n        bgp:\n          asn: 65001\n" + body
	}
	const oneIface = "          interfaces: [{iface: eth1, area: 0}]\n"
	const oneNeighbor = "          neighbors: [{address: 10.0.0.2, remote_asn: 65002}]\n"
	cases := []struct {
		name, device, want string
	}{
		{"empty routing", "      routing: {router_id: 1.1.1.1}\n", "at least one protocol"},
		{"router id not ipv4", "      routing: {router_id: \"fd00::1\", ospf: {interfaces: [{iface: eth1, area: 0}]}}\n", "router_id: \"fd00::1\" is not an IPv4 address"},
		{"ospf without interfaces", ospf("          redistribute: [connected]\n"), "at least one interface"},
		{"ospf on eth0", ospf("          interfaces: [{iface: eth0, area: 0}]\n"), "management interface"},
		{"ospf on wg0", ospf("          interfaces: [{iface: wg0, area: 0}]\n"), "WireGuard"},
		{"ospf iface with a space", ospf("          interfaces: [{iface: \"eth1 x\", area: 0}]\n"), "invalid characters"},
		{"ospf iface twice", ospf("          interfaces: [{iface: eth1, area: 0}, {iface: eth1, area: 1}]\n"), "twice"},
		{"ospf bad area", ospf("          interfaces: [{iface: eth1, area: backbone}]\n"), "area"},
		{"ospf missing area", ospf("          interfaces: [{iface: eth1}]\n"), "area"},
		{"ospf cost too high", ospf("          interfaces: [{iface: eth1, area: 0, cost: 70000}]\n"), "cost"},
		{"ospf bad network", ospf("          interfaces: [{iface: eth1, area: 0, network: nbma}]\n"), "network"},
		{"ospf key id zero", ospf(oneIface + "          auth: {key_id: 0, key: k}\n"), "key_id"},
		{"ospf key too long", ospf(oneIface + "          auth: {key_id: 1, key: abcdefghijklmnopq}\n"), "at most 16"},
		{"ospf key with space", ospf(oneIface + "          auth: {key_id: 1, key: \"a b\"}\n"), "without spaces"},
		{"ospf redistributes bgp it does not run", ospf(oneIface + "          redistribute: [bgp]\n"), "redistribute"},
		{"ospf redistributes itself", ospf(oneIface + "          redistribute: [ospf]\n"), "redistribute"},
		{"ospf redistribute twice", ospf(oneIface + "          redistribute: [static, static]\n"), "twice"},
		{"bgp asn zero", "      routing:\n        bgp:\n          asn: 0\n" + oneNeighbor, "asn"},
		{"bgp asn too large", "      routing:\n        bgp:\n          asn: 4294967296\n" + oneNeighbor, "asn"},
		{"bgp without neighbors", bgp(""), "at least one neighbor"},
		{"bgp neighbor not an ip", bgp("          neighbors: [{address: peer, remote_asn: 65002}]\n"), "not an IPv4 address"},
		{"bgp neighbor twice", bgp("          neighbors: [{address: 10.0.0.2, remote_asn: 1}, {address: 10.0.0.2, remote_asn: 2}]\n"), "twice"},
		{"bgp remote asn missing", bgp("          neighbors: [{address: 10.0.0.2}]\n"), "remote_asn"},
		{"bgp password too long", bgp("          neighbors: [{address: 10.0.0.2, remote_asn: 1, password: " + strings.Repeat("x", 81) + "}]\n"), "at most 80"},
		{"bgp ipv6 prefix", bgp("          neighbors: [{address: 10.0.0.2, remote_asn: 1, prefixes_in: [\"fd00::/64\"]}]\n"), "not an IPv4 address"},
		{"bgp prefix with host bits", bgp("          neighbors: [{address: 10.0.0.2, remote_asn: 1, prefixes_out: [10.0.1.1/24]}]\n"), "host bits"},
		{"bgp ipv6 neighbor", bgp("          neighbors: [{address: \"fd00::2\", remote_asn: 1}]\n"), "not an IPv4 address"},
		{"bgp network not canonical", bgp(oneNeighbor + "          networks: [0.0.0.0/00]\n"), "not an IPv4 address with its prefix"},
		{"bgp max prefix negative", bgp("          neighbors: [{address: 10.0.0.2, remote_asn: 1, max_prefix: -1}]\n"), "max_prefix"},
		{"bgp network not a prefix", bgp(oneNeighbor + "          networks: [10.0.1.1]\n"), "prefix length"},
		{"bgp network twice", bgp(oneNeighbor + "          networks: [10.0.1.0/24, 10.0.1.0/24]\n"), "twice"},
		{"bgp redistributes ospf it does not run", bgp(oneNeighbor + "          redistribute: [ospf]\n"), "redistribute"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parseRouter(t, tc.device)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Parse err = %v, want one containing %q", err, tc.want)
			}
		})
	}
}

// TestRenderParsedRoutingRendersFRR checks a full routing block renders into
// frr.conf: daemons, the eth0-denying route-map, per-neighbor prefix lists,
// OSPF sections and BGP neighbors.
func TestRenderParsedRoutingRendersFRR(t *testing.T) {
	nd, err := parseRouter(t, fullRouting)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	got := render.NetworkScript(nd)
	inOrder := []string{
		"sed -i 's/^ospfd=no$/ospfd=yes/' /etc/frr/daemons",
		"sed -i 's/^bgpd=no$/bgpd=yes/' /etc/frr/daemons",
		"cat > /etc/frr/frr.conf <<'EOF'",
		"route-map HERACLES-CONNECTED deny 10\n match interface eth0\nroute-map HERACLES-CONNECTED permit 20",
		"ip prefix-list HERACLES-N1-IN seq 5 permit 10.0.9.0/24",
		"ip prefix-list HERACLES-N1-OUT seq 5 permit 10.0.1.0/24",
		"ip prefix-list HERACLES-N2-IN seq 5 permit 10.0.8.0/24",
		"interface eth1\n ip ospf area 0.0.0.0\n ip ospf network point-to-point\n ip ospf cost 10\n" +
			" ip ospf authentication message-digest\n ip ospf message-digest-key 1 md5 s3cret\n!",
		"interface eth2\n ip ospf area 0\n ip ospf passive\n ip ospf authentication message-digest",
		"router ospf\n ospf router-id 1.1.1.1\n log-adjacency-changes\n" +
			" redistribute connected route-map HERACLES-CONNECTED\n redistribute static\n redistribute bgp\n!",
		"router bgp 65001\n bgp router-id 1.1.1.1\n bgp log-neighbor-changes\n no bgp ebgp-requires-policy",
		" neighbor 10.0.12.2 remote-as 65002\n neighbor 10.0.12.2 password s3cret\n neighbor 10.0.13.2 remote-as 65003",
		" address-family ipv4 unicast\n  network 10.0.1.0/24\n  network 10.0.2.0/24\n" +
			"  neighbor 10.0.12.2 prefix-list HERACLES-N1-IN in\n  neighbor 10.0.12.2 prefix-list HERACLES-N1-OUT out\n" +
			"  neighbor 10.0.12.2 maximum-prefix 10\n  neighbor 10.0.13.2 prefix-list HERACLES-N2-IN in\n  redistribute ospf\n  redistribute connected route-map HERACLES-CONNECTED\n exit-address-family",
		"\nEOF\n",
		"/usr/lib/frr/frrinit.sh start",
	}
	last := -1
	for _, w := range inOrder {
		at := strings.Index(got, w)
		if at < 0 {
			t.Fatalf("NetworkScript() missing %q\ngot:\n%s", w, got)
		}
		if at < last {
			t.Fatalf("render.NetworkScript() has %q out of order\ngot:\n%s", w, got)
		}
		last = at
	}
	for _, banned := range []string{"ip forwarding", "ip link add br0", "network 0.0.0.0/0"} {
		if strings.Contains(got, banned) {
			t.Errorf("NetworkScript() must not contain %q\ngot:\n%s", banned, got)
		}
	}
}

// TestRenderParsedRoutingMinimal checks unauthored optional pieces (route-map,
// prefix lists, router id, OSPF) stay out of frr.conf.
func TestRenderParsedRoutingMinimal(t *testing.T) {
	nd, err := parseRouter(t, `
      routing:
        bgp:
          asn: 65001
          neighbors: [{address: 10.0.0.2, remote_asn: 65002}]
          redistribute: [static]
`)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	got := render.NetworkScript(nd)
	for _, want := range []string{
		"sed -i 's/^bgpd=no$/bgpd=yes/' /etc/frr/daemons",
		" address-family ipv4 unicast\n  redistribute static\n exit-address-family",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("NetworkScript() missing %q\ngot:\n%s", want, got)
		}
	}
	for _, banned := range []string{"route-map", "prefix-list", "ipv6", "router-id", "ospf", "password", "maximum-prefix"} {
		if strings.Contains(got, banned) {
			t.Errorf("NetworkScript() must not contain %q\ngot:\n%s", banned, got)
		}
	}
}
