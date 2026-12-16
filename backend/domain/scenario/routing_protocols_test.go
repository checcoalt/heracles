package scenario

import (
	"reflect"
	"strings"
	"testing"

	"heracles/backend/schema"
	"heracles/backend/schema/render"
)

// otherProtocols is a routing block running OSPFv3, RIPv2, RIPng and IS-IS
// together, every field set.
const otherProtocols = `
      routing:
        router_id: 2.2.2.2
        ospf6:
          interfaces:
            - {iface: eth1, area: 0.0.0.0, cost: 10, network: point-to-point}
            - {iface: eth2, area: "0", passive: true}
          auth: {key_id: 300, algorithm: hmac-sha-256, key: s3cret}
          redistribute: [connected, ripng, isis]
        rip:
          interfaces:
            - {iface: eth3}
            - {iface: eth4, passive: true}
          auth: {mode: md5, key: s3cret}
          redistribute: [static, isis]
        ripng:
          interfaces: [{iface: eth3}]
          redistribute: [ospf6]
        isis:
          net: 49.0001.0000.0000.0002.00
          level: level-2
          interfaces:
            - {iface: eth5, metric: 100, network: point-to-point}
            - {iface: eth6, passive: true}
          auth: {mode: text, key: s3cret}
          redistribute: [connected, rip, ospf6]
`

// TestParseOtherProtocols checks OSPFv3, RIP, RIPng and IS-IS parse into the
// domain form and survive the encode/validate round trip unchanged.
func TestParseOtherProtocols(t *testing.T) {
	nd, err := parseDevice(t, otherProtocols)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	r := nd.Routing
	if r.OSPF6 == nil || r.RIP == nil || r.RIPng == nil || r.ISIS == nil || r.OSPF != nil || r.BGP != nil {
		t.Fatalf("Routing = %+v, want exactly OSPFv3, RIP, RIPng and IS-IS", r)
	}
	if r.OSPF6.Auth == nil || *r.OSPF6.Auth != (schema.OSPF6Auth{KeyID: 300, Algorithm: "hmac-sha-256", Key: "s3cret"}) {
		t.Errorf("OSPF6.Auth = %+v", r.OSPF6.Auth)
	}
	if !reflect.DeepEqual(r.RIP.Interfaces, []schema.RIPInterface{{Iface: "eth3"}, {Iface: "eth4", Passive: true}}) ||
		r.RIP.Auth == nil || r.RIP.Auth.Mode != schema.PasswordMD5 {
		t.Errorf("RIP = %+v", r.RIP)
	}
	if !reflect.DeepEqual(r.RIPng.Interfaces, []schema.RIPngInterface{{Iface: "eth3"}}) {
		t.Errorf("RIPng = %+v", r.RIPng)
	}
	wantISIS := []schema.ISISInterface{{Iface: "eth5", Metric: 100, Network: schema.NetworkPointToPoint}, {Iface: "eth6", Passive: true}}
	if r.ISIS.NET != "49.0001.0000.0000.0002.00" || r.ISIS.Level != schema.ISISLevel2 || !reflect.DeepEqual(r.ISIS.Interfaces, wantISIS) ||
		r.ISIS.Auth == nil || r.ISIS.Auth.Mode != schema.PasswordText {
		t.Errorf("ISIS = %+v", r.ISIS)
	}
	again, err := networkDeviceToRaw(nd).validate()
	if err != nil {
		t.Fatalf("re-validate encoded config: %v", err)
	}
	if !reflect.DeepEqual(again, nd) {
		t.Errorf("round trip changed the config:\n got %+v\nwant %+v", again.Routing, nd.Routing)
	}
}

// TestValidateOtherProtocolsRejects checks each OSPFv3, RIP, RIPng and IS-IS
// rule refuses its bad input, including redistribution across families.
func TestValidateOtherProtocolsRejects(t *testing.T) {
	block := func(body string) string { return "      routing:\n" + body }
	const ospf6Iface = "        ospf6:\n          interfaces: [{iface: eth1, area: 0}]\n"
	cases := []struct {
		name, device, want string
	}{
		{"ospf6 without interfaces", block("        ospf6: {redistribute: [static]}\n"), "at least one interface"},
		{"ospf6 key id too large", block(ospf6Iface + "          auth: {key_id: 70000, algorithm: hmac-sha-1, key: k}\n"), "key_id"},
		{"ospf6 md5 algorithm", block(ospf6Iface + "          auth: {key_id: 1, algorithm: md5, key: k}\n"), "algorithm"},
		{"ospf6 key too long", block(ospf6Iface + "          auth: {key_id: 1, algorithm: hmac-sha-1, key: " + strings.Repeat("k", 129) + "}\n"), "at most 128"},
		{"ospf6 redistributes ipv4 rip", block(ospf6Iface + "          redistribute: [rip]\n        rip: {interfaces: [{iface: eth2}]}\n"), "redistribute"},
		{"ospf redistributes ipv6 ripng", block("        ospf:\n          interfaces: [{iface: eth1, area: 0}]\n          redistribute: [ripng]\n        ripng: {interfaces: [{iface: eth2}]}\n"), "redistribute"},
		{"rip on eth0", block("        rip: {interfaces: [{iface: eth0}]}\n"), "management interface"},
		{"rip iface twice", block("        rip: {interfaces: [{iface: eth1}, {iface: eth1}]}\n"), "twice"},
		{"rip bad mode", block("        rip: {interfaces: [{iface: eth1}], auth: {mode: sha, key: k}}\n"), "mode"},
		{"rip key too long", block("        rip: {interfaces: [{iface: eth1}], auth: {mode: text, key: abcdefghijklmnopq}}\n"), "at most 16"},
		{"ripng on wg0", block("        ripng: {interfaces: [{iface: wg0}]}\n"), "WireGuard"},
		{"ripng redistributes itself", block("        ripng: {interfaces: [{iface: eth1}], redistribute: [ripng]}\n"), "redistribute"},
		{"isis bad net", block("        isis: {net: 49.0001.00, interfaces: [{iface: eth1}]}\n"), "network entity title"},
		{"isis net without selector", block("        isis: {net: 49.0001.0000.0000.0001.01, interfaces: [{iface: eth1}]}\n"), "network entity title"},
		{"isis bad level", block("        isis: {net: 49.0001.0000.0000.0001.00, level: level-3, interfaces: [{iface: eth1}]}\n"), "level"},
		{"isis without interfaces", block("        isis: {net: 49.0001.0000.0000.0001.00}\n"), "at least one interface"},
		{"isis metric too large", block("        isis: {net: 49.0001.0000.0000.0001.00, interfaces: [{iface: eth1, metric: 16777216}]}\n"), "metric"},
		{"isis bad network", block("        isis: {net: 49.0001.0000.0000.0001.00, interfaces: [{iface: eth1, network: nbma}]}\n"), "network"},
		{"isis redistributes bgp it does not run", block("        isis: {net: 49.0001.0000.0000.0001.00, interfaces: [{iface: eth1}], redistribute: [bgp]}\n"), "redistribute"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parseDevice(t, tc.device)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Parse err = %v, want one containing %q", err, tc.want)
			}
		})
	}
}

// TestRenderParsedOtherProtocols checks OSPFv3, RIP, RIPng and IS-IS render
// into frr.conf with their daemons, authentication, interfaces and
// per-family redistribution.
func TestRenderParsedOtherProtocols(t *testing.T) {
	nd, err := parseDevice(t, otherProtocols)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	got := render.NetworkScript(nd)
	for _, want := range []string{
		"sed -i 's/^ospf6d=no$/ospf6d=yes/' /etc/frr/daemons",
		"sed -i 's/^ripd=no$/ripd=yes/' /etc/frr/daemons",
		"sed -i 's/^ripngd=no$/ripngd=yes/' /etc/frr/daemons",
		"sed -i 's/^isisd=no$/isisd=yes/' /etc/frr/daemons",
		"interface eth1\n ipv6 ospf6 area 0.0.0.0\n ipv6 ospf6 network point-to-point\n ipv6 ospf6 cost 10\n" +
			" ipv6 ospf6 authentication key-id 300 hash-algo hmac-sha-256 key s3cret\n!",
		"interface eth2\n ipv6 ospf6 area 0\n ipv6 ospf6 passive\n",
		"router ospf6\n ospf6 router-id 2.2.2.2\n log-adjacency-changes\n" +
			" redistribute connected route-map HERACLES-CONNECTED\n redistribute ripng\n redistribute isis\n!",
		"interface eth3\n ip rip authentication mode md5\n ip rip authentication string s3cret\n!",
		"router rip\n version 2\n network eth3\n network eth4\n passive-interface eth4\n redistribute static\n redistribute isis\n!",
		"router ripng\n network eth3\n redistribute ospf6\n!",
		"interface eth5\n ip router isis HERACLES\n ipv6 router isis HERACLES\n isis network point-to-point\n isis metric 100\n isis password clear s3cret\n!",
		"interface eth6\n ip router isis HERACLES\n ipv6 router isis HERACLES\n isis passive\n",
		"router isis HERACLES\n net 49.0001.0000.0000.0002.00\n is-type level-2-only\n metric-style wide\n log-adjacency-changes\n" +
			" area-password clear s3cret\n domain-password clear s3cret\n" +
			" redistribute ipv4 connected level-2 route-map HERACLES-CONNECTED\n redistribute ipv6 connected level-2 route-map HERACLES-CONNECTED\n" +
			" redistribute ipv4 rip level-2\n redistribute ipv6 ospf6 level-2\n!",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("NetworkScript() missing %q\ngot:\n%s", want, got)
		}
	}
	for _, banned := range []string{"ospfd=yes", "bgpd=yes", "redistribute ipv6 rip ", "redistribute ipv4 ospf6"} {
		if strings.Contains(got, banned) {
			t.Errorf("NetworkScript() must not contain %q\ngot:\n%s", banned, got)
		}
	}
}

// TestRenderParsedBGPRedistributesByFamily checks BGP imports each source
// only into the families it carries: OSPFv2 and RIP into IPv4, OSPFv3 and
// RIPng into IPv6, IS-IS into both.
func TestRenderParsedBGPRedistributesByFamily(t *testing.T) {
	nd, err := parseDevice(t, `
      routing:
        ospf: {interfaces: [{iface: eth1, area: 0}]}
        ospf6: {interfaces: [{iface: eth1, area: 0}]}
        isis: {net: 49.0001.0000.0000.0003.00, interfaces: [{iface: eth2}]}
        bgp:
          asn: 65001
          neighbors: [{address: 10.0.0.2, remote_asn: 2}, {address: "fd00::2", remote_asn: 2}]
          redistribute: [ospf, ospf6, isis]
`)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	got := render.NetworkScript(nd)
	v4 := " address-family ipv4 unicast\n  neighbor 10.0.0.2 activate\n  redistribute ospf\n  redistribute isis\n exit-address-family"
	v6 := " address-family ipv6 unicast\n  neighbor fd00::2 activate\n  redistribute ospf6\n  redistribute isis\n exit-address-family"
	for _, want := range []string{v4, v6} {
		if !strings.Contains(got, want) {
			t.Errorf("NetworkScript() missing %q\ngot:\n%s", want, got)
		}
	}
}

// TestISISLevelKeywords checks each authored level maps to FRR's is-type and
// to the level redistributed routes enter.
func TestISISLevelKeywords(t *testing.T) {
	cases := []struct {
		level, isType, into string
	}{
		{"", "level-1-2", "level-2"},
		{"level-1", "level-1", "level-1"},
		{"level-2", "level-2-only", "level-2"},
		{"level-1-2", "level-1-2", "level-2"},
	}
	for _, tc := range cases {
		t.Run("level "+tc.level, func(t *testing.T) {
			level := ""
			if tc.level != "" {
				level = ", level: " + tc.level
			}
			nd, err := parseDevice(t, "      routing:\n        isis: {net: 49.0001.0000.0000.0001.00"+level+", interfaces: [{iface: eth1}], redistribute: [static]}\n")
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			got := render.NetworkScript(nd)
			if !strings.Contains(got, " is-type "+tc.isType+"\n") || !strings.Contains(got, " redistribute ipv4 static "+tc.into+"\n") {
				t.Errorf("level %q: want is-type %s and redistribution into %s\ngot:\n%s", tc.level, tc.isType, tc.into, got)
			}
		})
	}
}
