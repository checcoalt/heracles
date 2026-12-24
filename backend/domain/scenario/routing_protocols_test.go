package scenario

import (
	"reflect"
	"strings"
	"testing"

	"heracles/backend/schema"
	"heracles/backend/schema/render"
)

// otherProtocols is a routing block running RIP and IS-IS together, every field set.
const otherProtocols = `
      routing:
        router_id: 2.2.2.2
        rip:
          interfaces:
            - {iface: eth3}
            - {iface: eth4, passive: true}
          auth: {mode: md5, key: s3cret}
          redistribute: [static, isis]
        isis:
          net: 49.0001.0000.0000.0002.00
          level: level-2
          interfaces:
            - {iface: eth5, metric: 100, network: point-to-point}
            - {iface: eth6, passive: true}
          auth: {mode: text, key: s3cret}
          redistribute: [connected, rip]
`

// TestParseOtherProtocols checks RIP and IS-IS parse into the
// domain form and survive the encode/validate round trip unchanged.
func TestParseOtherProtocols(t *testing.T) {
	nd, err := parseDevice(t, otherProtocols)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	r := nd.Routing
	if r.RIP == nil || r.ISIS == nil || r.OSPF != nil || r.BGP != nil {
		t.Fatalf("Routing = %+v, want exactly RIP and IS-IS", r)
	}
	if !reflect.DeepEqual(r.RIP.Interfaces, []schema.RIPInterface{{Iface: "eth3"}, {Iface: "eth4", Passive: true}}) ||
		r.RIP.Auth == nil || r.RIP.Auth.Mode != schema.PasswordMD5 {
		t.Errorf("RIP = %+v", r.RIP)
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

// TestValidateOtherProtocolsRejects checks each RIP and IS-IS rule refuses its
// bad input.
func TestValidateOtherProtocolsRejects(t *testing.T) {
	block := func(body string) string { return "      routing:\n" + body }
	cases := []struct {
		name, device, want string
	}{
		{"rip redistributes itself", block("        rip: {interfaces: [{iface: eth1}], redistribute: [rip]}\n"), "redistribute"},
		{"rip on eth0", block("        rip: {interfaces: [{iface: eth0}]}\n"), "management interface"},
		{"rip iface twice", block("        rip: {interfaces: [{iface: eth1}, {iface: eth1}]}\n"), "twice"},
		{"rip bad mode", block("        rip: {interfaces: [{iface: eth1}], auth: {mode: sha, key: k}}\n"), "mode"},
		{"rip key too long", block("        rip: {interfaces: [{iface: eth1}], auth: {mode: text, key: abcdefghijklmnopq}}\n"), "at most 16"},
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

// TestRenderParsedOtherProtocols checks RIP and IS-IS render into frr.conf with
// their daemons, authentication, interfaces and redistribution.
func TestRenderParsedOtherProtocols(t *testing.T) {
	nd, err := parseDevice(t, otherProtocols)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	got := render.NetworkScript(nd)
	for _, want := range []string{
		"sed -i 's/^ripd=no$/ripd=yes/' /etc/frr/daemons",
		"sed -i 's/^isisd=no$/isisd=yes/' /etc/frr/daemons",
		"interface eth3\n ip rip authentication mode md5\n ip rip authentication string s3cret\n!",
		"router rip\n version 2\n network eth3\n network eth4\n passive-interface eth4\n redistribute static\n redistribute isis\n!",
		"interface eth5\n ip router isis HERACLES\n isis network point-to-point\n isis metric 100\n isis password clear s3cret\n!",
		"interface eth6\n ip router isis HERACLES\n isis passive\n",
		"router isis HERACLES\n net 49.0001.0000.0000.0002.00\n is-type level-2-only\n metric-style wide\n log-adjacency-changes\n" +
			" area-password clear s3cret\n domain-password clear s3cret\n" +
			" redistribute ipv4 connected level-2 route-map HERACLES-CONNECTED\n" +
			" redistribute ipv4 rip level-2\n!",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("NetworkScript() missing %q\ngot:\n%s", want, got)
		}
	}
	for _, banned := range []string{"ospfd=yes", "bgpd=yes"} {
		if strings.Contains(got, banned) {
			t.Errorf("NetworkScript() must not contain %q\ngot:\n%s", banned, got)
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
