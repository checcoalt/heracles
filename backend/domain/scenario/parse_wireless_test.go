package scenario

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"heracles/backend/schema"

	"gopkg.in/yaml.v3"
)

// TestParseWirelessLink checks a well-formed wireless link parses into an
// AP/station pair of independently-authored Radio blocks, with their radio
// positions, and that export round-trips it back to the same YAML shape.
func TestParseWirelessLink(t *testing.T) {
	sc, err := Parse([]byte(`
id: s
nodes:
    - name: ap
      image: img
      interfaces:
        - name: wlan0
          radio: {role: ap, ssid: plant-wifi, frequency_mhz: 2412}
    - name: sta
      image: img
      interfaces:
        - name: wlan0
          radio: {role: station, ssid: plant-wifi, frequency_mhz: 2412}
links:
    - endpoints:
        - node: ap
          iface: wlan0
        - node: sta
          iface: wlan0
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	ap, sta := sc.Nodes[0], sc.Nodes[1]
	if len(ap.Interfaces) != 1 || !ap.Interfaces[0].Wireless() || ap.Interfaces[0].Radio.Role != schema.RadioRoleAP {
		t.Fatalf("ap.Interfaces = %+v, want one ap radio", ap.Interfaces)
	}
	if len(sta.Interfaces) != 1 || !sta.Interfaces[0].Wireless() || sta.Interfaces[0].Radio.Role != schema.RadioRoleStation {
		t.Fatalf("sta.Interfaces = %+v, want one station radio", sta.Interfaces)
	}
	// An unauthored security block validates to an explicitly open network,
	// not to an empty mode: a validated value never carries a blank enum.
	want := schema.Radio{
		Role:         schema.RadioRoleAP,
		SSID:         "plant-wifi",
		FrequencyMHz: 2412,
		Security:     schema.RadioSecurity{Mode: schema.SecurityOpen},
	}
	if !reflect.DeepEqual(*ap.Interfaces[0].Radio, want) {
		t.Fatalf("ap radio = %+v, want %+v", *ap.Interfaces[0].Radio, want)
	}
	if !sc.Links[0].Wireless || sc.Links[0].A.Iface != "wlan0" || sc.Links[0].B.Iface != "wlan0" {
		t.Fatalf("link = %+v, want a wireless link between the two wlan0", sc.Links[0])
	}

	raw := rawScenario{ID: sc.ID, Nodes: toRawNodes(sc.Nodes), Links: toRawLinks(sc.Links)}
	out, err := yaml.Marshal(raw)
	if err != nil {
		t.Fatalf("marshal exported yaml: %v", err)
	}
	sc2, err := Parse(out)
	if err != nil {
		t.Fatalf("re-Parse exported yaml: %v", err)
	}
	if !reflect.DeepEqual(sc2.Nodes[0].Interfaces, ap.Interfaces) {
		t.Fatalf("round-trip node mismatch: %+v", sc2.Nodes[0])
	}
	if !reflect.DeepEqual(sc2.Links[0], sc.Links[0]) {
		t.Fatalf("round-trip link mismatch: %+v", sc2.Links[0])
	}
}

// TestParseRadioLink checks a minimal well-formed wireless link (one ap radio,
// one station radio) is valid and dispatches to LinkKindWifi.
func TestParseRadioLink(t *testing.T) {
	sc, err := Parse([]byte(`
id: s
nodes:
    - {name: ap, image: img, interfaces: [{name: wlan0, radio: {role: ap, ssid: net, frequency_mhz: 2412}}]}
    - {name: sta, image: img, interfaces: [{name: wlan0, radio: {role: station, ssid: net, frequency_mhz: 2412}}]}
links:
    - endpoints:
        - node: ap
          iface: wlan0
        - node: sta
          iface: wlan0
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if sc.Links[0].Kind() != schema.LinkKindWifi {
		t.Fatalf("Kind() = %q, want %q", sc.Links[0].Kind(), schema.LinkKindWifi)
	}
}

// TestParseEnterpriseRadioLink checks a wpa2-enterprise link validates with
// the RADIUS settings on the access point and the credentials on the
// station, and that a wrong passphrase on a station is a valid scenario.
func TestParseEnterpriseRadioLink(t *testing.T) {
	_, err := Parse([]byte(`
id: s
nodes:
    - name: ap
      image: img
      interfaces:
        - name: wlan0
          radio:
            role: ap
            ssid: corp-wifi
            frequency_mhz: 2412
            security:
                mode: wpa2-enterprise
                enterprise:
                    radius_server_addr: 10.0.0.1:1812
                    radius_shared_secret: testing123
    - name: sta
      image: img
      interfaces:
        - name: wlan0
          radio:
            role: station
            ssid: corp-wifi
            frequency_mhz: 2412
            security:
                mode: wpa2-enterprise
                enterprise:
                    eap_method: peap-mschapv2
                    identity: station
                    password: hunter2
links:
    - endpoints:
        - node: ap
          iface: wlan0
        - node: sta
          iface: wlan0
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	_, err = Parse([]byte(`
id: s
nodes:
    - {name: ap, image: img, interfaces: [{name: wlan0, radio: {role: ap, ssid: net, frequency_mhz: 2412, security: {mode: wpa2-psk, passphrase: labpass1}}}]}
    - {name: sta, image: img, interfaces: [{name: wlan0, radio: {role: station, ssid: net, frequency_mhz: 2412, security: {mode: wpa2-psk, passphrase: wrongpass}}}]}
links:
    - endpoints:
        - node: ap
          iface: wlan0
        - node: sta
          iface: wlan0
`))
	if err != nil {
		t.Fatalf("Parse with a wrong station passphrase: %v", err)
	}
}

// TestParseMonitorRadio checks a monitor radio parses with no
// ssid/security/bridge, terminates no link, and round-trips through export.
func TestParseMonitorRadio(t *testing.T) {
	sc, err := Parse([]byte(`
id: s
nodes:
    - name: sniffer
      image: img
      interfaces:
        - name: wlan0
          radio: {role: monitor, frequency_mhz: 2412}
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	radios := radiosOf(sc.Nodes[0])
	want := schema.Radio{Role: schema.RadioRoleMonitor, FrequencyMHz: 2412, Security: schema.RadioSecurity{Mode: schema.SecurityOpen}}
	if len(radios) != 1 || !reflect.DeepEqual(radios[0], want) {
		t.Fatalf("Radios = %+v, want [%+v]", radios, want)
	}

	raw := rawScenario{ID: sc.ID, Nodes: toRawNodes(sc.Nodes)}
	out, err := yaml.Marshal(raw)
	if err != nil {
		t.Fatalf("marshal exported yaml: %v", err)
	}
	sc2, err := Parse(out)
	if err != nil {
		t.Fatalf("re-Parse exported yaml: %v", err)
	}
	if len(radiosOf(sc2.Nodes[0])) != 1 || !reflect.DeepEqual(radiosOf(sc2.Nodes[0])[0], want) {
		t.Fatalf("round-trip radio mismatch: %+v", radiosOf(sc2.Nodes[0]))
	}
}

// TestParseMeshLink checks two mesh radios may link, still requiring the same
// ssid, frequency and security.
func TestParseMeshLink(t *testing.T) {
	sc, err := Parse([]byte(`
id: s
nodes:
    - name: mp1
      image: img
      interfaces:
        - name: wlan0
          radio: {role: mesh, ssid: backhaul, frequency_mhz: 2412}
    - name: mp2
      image: img
      interfaces:
        - name: wlan0
          radio: {role: mesh, ssid: backhaul, frequency_mhz: 2412}
links:
    - endpoints:
        - node: mp1
          iface: wlan0
        - node: mp2
          iface: wlan0
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(sc.Links) != 1 {
		t.Fatalf("Links = %+v, want exactly one mesh link", sc.Links)
	}
	for _, n := range sc.Nodes {
		if len(radiosOf(n)) != 1 || radiosOf(n)[0].Role != schema.RadioRoleMesh {
			t.Fatalf("node %q radios = %+v, want one mesh radio", n.Name, radiosOf(n))
		}
	}
}

// TestParseHiddenSSIDAndMACAllowlist checks an ap radio's hidden_ssid and
// mac_allowlist author and round-trip through export unchanged.
func TestParseHiddenSSIDAndMACAllowlist(t *testing.T) {
	sc, err := Parse([]byte(`
id: s
nodes:
    - name: ap
      image: img
      interfaces:
        - name: wlan0
          mac: 02:00:00:00:00:00
          radio: {role: ap, ssid: plant-wifi, frequency_mhz: 2412, hidden_ssid: true, mac_allowlist: ["aa:bb:cc:dd:ee:01", "aa:bb:cc:dd:ee:02"]}
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	radio := radiosOf(sc.Nodes[0])[0]
	if !radio.HiddenSSID {
		t.Fatalf("HiddenSSID = false, want true")
	}
	want := []string{"aa:bb:cc:dd:ee:01", "aa:bb:cc:dd:ee:02"}
	if !reflect.DeepEqual(radio.MACAllowlist, want) {
		t.Fatalf("MACAllowlist = %+v, want %+v", radio.MACAllowlist, want)
	}
	if radio.MACDenylist != nil {
		t.Fatalf("MACDenylist = %+v, want nil", radio.MACDenylist)
	}

	raw := rawScenario{ID: sc.ID, Nodes: toRawNodes(sc.Nodes)}
	out, err := yaml.Marshal(raw)
	if err != nil {
		t.Fatalf("marshal exported yaml: %v", err)
	}
	sc2, err := Parse(out)
	if err != nil {
		t.Fatalf("re-Parse exported yaml: %v", err)
	}
	if !reflect.DeepEqual(radiosOf(sc2.Nodes[0])[0], radio) {
		t.Fatalf("round-trip radio mismatch: %+v, want %+v", radiosOf(sc2.Nodes[0])[0], radio)
	}
}

// TestParseRadioACLRejectsNonAP checks hidden_ssid and the MAC lists are
// rejected on a role that is not ap, the same way Bridge already is.
func TestParseRadioACLRejectsNonAP(t *testing.T) {
	cases := []struct {
		name   string
		radio  string
		errSub string
	}{
		{"hidden_ssid on station", `{role: station, ssid: net, frequency_mhz: 2412, hidden_ssid: true}`, "hidden_ssid is only valid for role ap"},
		{"mac_allowlist on station", `{role: station, ssid: net, frequency_mhz: 2412, mac_allowlist: ["aa:bb:cc:dd:ee:01"]}`, "mac_allowlist/mac_denylist are only valid for role ap"},
		{"both allow and deny lists", `{role: ap, ssid: net, frequency_mhz: 2412, mac_allowlist: ["aa:bb:cc:dd:ee:01"], mac_denylist: ["aa:bb:cc:dd:ee:02"]}`, "mutually exclusive"},
		{"malformed mac", `{role: ap, ssid: net, frequency_mhz: 2412, mac_allowlist: ["not-a-mac"]}`, "invalid mac address"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse([]byte(fmt.Sprintf(`
id: s
nodes:
  - name: n
    image: img
    interfaces: [{name: wlan0, radio: %s}]
`, tc.radio)))
			if err == nil || !strings.Contains(err.Error(), tc.errSub) {
				t.Fatalf("Parse error = %v, want containing %q", err, tc.errSub)
			}
		})
	}
}

// TestParseRadioSecurity checks each authored security mode reaches the domain
// with its passphrase, and that an omitted block is an explicitly open network.
func TestParseRadioSecurity(t *testing.T) {
	cases := []struct {
		name       string
		block      string
		wantMode   schema.SecurityMode
		wantPhrase string
		wantPmf    bool
	}{
		{"omitted", "", schema.SecurityOpen, "", false},
		{"open", ", security: {mode: open}", schema.SecurityOpen, "", false},
		{"wep 40", ", security: {mode: wep, passphrase: abcde}", schema.SecurityWEP, "abcde", false},
		{"wep 104", ", security: {mode: wep, passphrase: abcdefghijklm}", schema.SecurityWEP, "abcdefghijklm", false},
		{"wep key held in local metadata", `, security: {mode: wep, passphrase: "` + schema.RedactedSecret + `"}`, schema.SecurityWEP, schema.RedactedSecret, false},
		{"wpa2", ", security: {mode: wpa2-psk, passphrase: labpass1}", schema.SecurityWPA2PSK, "labpass1", false},
		{"wpa2 pmf", ", security: {mode: wpa2-psk, passphrase: labpass1, pmf: true}", schema.SecurityWPA2PSK, "labpass1", true},
		{"wpa3", ", security: {mode: wpa3-sae, passphrase: labpass1}", schema.SecurityWPA3SAE, "labpass1", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sc, err := Parse([]byte(`
id: s
nodes:
  - {name: ap, image: img, interfaces: [{name: wlan0, radio: {role: ap, ssid: net, frequency_mhz: 2412` + tc.block + `}}]}
  - {name: sta, image: img, interfaces: [{name: wlan0, radio: {role: station, ssid: net, frequency_mhz: 2412` + tc.block + `}}]}
links:
  - endpoints: [{node: ap, iface: wlan0}, {node: sta, iface: wlan0}]
`))
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			got := radiosOf(sc.Nodes[0])[0].Security
			if got.Mode != tc.wantMode || got.Passphrase != tc.wantPhrase || got.Pmf != tc.wantPmf {
				t.Fatalf("Security = %+v, want mode %q passphrase %q pmf %v", got, tc.wantMode, tc.wantPhrase, tc.wantPmf)
			}
		})
	}
}

// TestParseRadioSecurityInvalid checks a malformed security block is refused at
// authoring, where the author can act on it, rather than surfacing at deploy as
// a daemon that will not start.
func TestParseRadioSecurityInvalid(t *testing.T) {
	cases := []struct{ name, block string }{
		{"unknown mode", "{mode: wpa4}"},
		{"passphrase on an open network", "{mode: open, passphrase: something}"},
		{"passphrase with no mode", "{passphrase: something}"},
		{"wep key of the wrong length", "{mode: wep, passphrase: abcd}"},
		{"wpa2 passphrase too short", "{mode: wpa2-psk, passphrase: short}"},
		{"wpa3 passphrase too long", "{mode: wpa3-sae, passphrase: " + strings.Repeat("x", 64) + "}"},
		{"pmf on an open network", "{mode: open, pmf: true}"},
		{"pmf on wep", "{mode: wep, passphrase: abcde, pmf: true}"},
		{"pmf on wpa3-sae", "{mode: wpa3-sae, passphrase: labpass1, pmf: true}"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse([]byte(`
id: s
nodes:
  - {name: ap, image: img, interfaces: [{name: wlan0, radio: {role: ap, ssid: net, frequency_mhz: 2412, security: ` + tc.block + `}}]}
`))
			if err == nil || !strings.Contains(err.Error(), "security") {
				t.Fatalf("Parse = %v, want a refusal of the security block", err)
			}
		})
	}
}

// TestRadioSecurityRoundTrip checks an authored security block survives
// save+load, and that an open network does not grow one it never had.
func TestRadioSecurityRoundTrip(t *testing.T) {
	protected := schema.RadioSecurity{Mode: schema.SecurityWPA2PSK, Passphrase: "labpass1"}
	if raw := radioSecurityToRaw(protected); raw == nil || raw.Mode != "wpa2-psk" || raw.Passphrase != "labpass1" {
		t.Fatalf("toRaw = %+v, want the authored mode and passphrase", raw)
	}
	if raw := radioSecurityToRaw(schema.RadioSecurity{Mode: schema.SecurityOpen}); raw != nil {
		t.Fatalf("toRaw = %+v, want no block for an open network", raw)
	}
	pmf := schema.RadioSecurity{Mode: schema.SecurityWPA2PSK, Passphrase: "labpass1", Pmf: true}
	if raw := radioSecurityToRaw(pmf); raw == nil || !raw.Pmf {
		t.Fatalf("toRaw = %+v, want pmf carried through", raw)
	}
}

// TestPmfWithoutWPA2IsRefusedWhenWritten checks a radio sent with management-frame
// protection on an open network is refused, not written as a plain open one.
func TestPmfWithoutWPA2IsRefusedWhenWritten(t *testing.T) {
	for _, mode := range []schema.SecurityMode{"", schema.SecurityOpen} {
		d, err := DecodeDescriptor([]byte("id: s\n"), nil)
		if err != nil {
			t.Fatal(err)
		}
		d.SetTopology(schema.Topology{Nodes: []schema.Node{{
			Name: "ap", Image: &schema.ImageSource{Ref: "img"},
			Interfaces: []schema.Interface{{Name: "wlan0", Radio: &schema.Radio{
				Role: schema.RadioRoleAP, SSID: "net", FrequencyMHz: 2412,
				Security: schema.RadioSecurity{Mode: mode, Pmf: true},
			}}},
		}}})
		if _, err := d.Scenario(); err == nil || !strings.Contains(err.Error(), "pmf") {
			t.Errorf("mode %q: Scenario = %v, want pmf refused", mode, err)
		}
	}
}

// radiosOf returns the radios of n's wireless interfaces, in order.
func radiosOf(n schema.Node) []schema.Radio {
	var out []schema.Radio
	for _, i := range n.Interfaces {
		if i.Radio != nil {
			out = append(out, *i.Radio)
		}
	}
	return out
}
