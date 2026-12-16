package scenario

import (
	"reflect"
	"strings"
	"testing"

	"heracles/backend/schema"
)

// TestParseWiredHardwareNode checks a wired hardware node parses whole, now
// that the attachment medium is wired into the deployment lifecycle.
func TestParseWiredHardwareNode(t *testing.T) {
	sc, err := Parse([]byte(`
id: s
nodes:
  - name: plc-reale
    runtime: hardware
    hardware: {kind: ethernet, port: uplink-a}
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	want := schema.HardwareSpec{Kind: schema.HardwareKindEthernet, Port: "uplink-a", Mode: schema.HardwareModeMacvlan}
	if sc.Nodes[0].Hardware == nil || *sc.Nodes[0].Hardware != want {
		t.Fatalf("Hardware = %+v, want %+v", sc.Nodes[0].Hardware, want)
	}
}

// TestHardwareLinkSideIsABridgePort checks a hardware node's side of a link
// may carry no address opposite an addressed peer, as a switch port does: the
// node bridges its links onto the real port, so the address belongs to the
// device behind it. A node that does not bridge still needs both or neither.
func TestHardwareLinkSideIsABridgePort(t *testing.T) {
	if _, err := Parse([]byte(`
id: s
nodes:
    - name: plc-reale
      runtime: hardware
      hardware: {kind: ethernet, port: uplink-a}
      interfaces:
        - name: eth1
    - {name: rio, image: img, interfaces: [{name: eth1, address: 10.40.0.10/24}]}
links:
    - endpoints: [{node: rio, iface: eth1}, {node: plc-reale, iface: eth1}]
`)); err != nil {
		t.Fatalf("Parse: %v", err)
	}
	_, err := Parse([]byte(`
id: s
nodes:
    - {name: a, image: img, interfaces: [{name: eth1, address: 10.40.0.10/24}]}
    - {name: b, image: img, interfaces: [{name: eth1}]}
links:
    - endpoints: [{node: a, iface: eth1}, {node: b, iface: eth1}]
`))
	if err == nil || !strings.Contains(err.Error(), "two addressed interfaces or two unaddressed ones") {
		t.Fatalf("Parse(non-bridging peer without address) = %v, want the both-or-neither error", err)
	}
}

// realRadioScenario is a router whose wlan0 is a real radio serving plant-wifi,
// with security and the extra node fields substituted in.
func realRadioScenario(security, extra string) string {
	return `
id: s
nodes:
    - name: maint-router
      image: img
      gateway: 10.30.2.254
      interfaces:
        - name: wlan0
          address: 10.30.2.1/24
          radio: {role: ap, port: lab-radio, ssid: plant-wifi, frequency_mhz: 2437` + security + `}
` + extra
}

// TestParseRealRadio checks an interface whose radio names a host port parses
// as a real access point, keeping its address and the node's gateway.
func TestParseRealRadio(t *testing.T) {
	sc, err := Parse([]byte(realRadioScenario(", security: {mode: wpa2-psk, passphrase: labpass1}", "")))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	n := sc.Nodes[0]
	iface, ok := n.Interface("wlan0")
	if !ok || !iface.RealRadio() {
		t.Fatalf("wlan0 = %+v, want a real radio", iface)
	}
	want := schema.Radio{
		Port: "lab-radio", Role: schema.RadioRoleAP, SSID: "plant-wifi", FrequencyMHz: 2437,
		Security: schema.RadioSecurity{Mode: schema.SecurityWPA2PSK, Passphrase: "labpass1"},
	}
	if !reflect.DeepEqual(*iface.Radio, want) {
		t.Fatalf("radio = %+v, want %+v", *iface.Radio, want)
	}
	if iface.Address != "10.30.2.1/24" || n.Gateway != "10.30.2.254" {
		t.Fatalf("address %q gateway %q, want the authored ones", iface.Address, n.Gateway)
	}
	if !n.HoldsHostHardware() {
		t.Fatal("HoldsHostHardware = false for a node with a real radio")
	}
}

// TestParseRealRadioRejections checks the rules a real radio adds: it must be
// protected, serve as an access point, name a clean port, and reach its
// clients over the air rather than through a scenario link.
func TestParseRealRadioRejections(t *testing.T) {
	const psk = ", security: {mode: wpa2-psk, passphrase: labpass1}"
	cases := []struct {
		name, yaml, want string
	}{
		{
			name: "open network",
			yaml: realRadioScenario("", ""),
			want: "a real radio requires security",
		},
		{
			name: "station role",
			yaml: `
id: s
nodes:
    - {name: sta, image: img, interfaces: [{name: wlan0, radio: {role: station, port: lab-radio, ssid: net, frequency_mhz: 2412, security: {mode: wpa2-psk, passphrase: labpass1}}}]}
`,
			want: "port is only valid for role ap",
		},
		{
			name: "whitespace in port",
			yaml: `
id: s
nodes:
    - {name: ap, image: img, interfaces: [{name: wlan0, radio: {role: ap, port: "lab radio", ssid: net, frequency_mhz: 2412, security: {mode: wpa2-psk, passphrase: labpass1}}}]}
`,
			want: "without whitespace",
		},
		{
			name: "wireless link",
			yaml: realRadioScenario(psk, `    - {name: sta, image: img, interfaces: [{name: wlan0, address: 10.30.2.9/24, radio: {role: station, ssid: plant-wifi, frequency_mhz: 2437, security: {mode: wpa2-psk, passphrase: labpass1}}}]}
links:
    - endpoints: [{node: maint-router, iface: wlan0}, {node: sta, iface: wlan0}]
`),
			want: "is a real radio",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse([]byte(tc.yaml))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Parse error = %v, want one containing %q", err, tc.want)
			}
		})
	}
}

// TestParseRetiredWifiAPKind checks the retired hardware kind is refused, so a
// scenario still using it fails loudly instead of losing its access point.
func TestParseRetiredWifiAPKind(t *testing.T) {
	_, err := Parse([]byte(`
id: s
nodes:
  - name: ap-reale
    runtime: hardware
    hardware: {kind: wifi_ap, port: lab-radio}
`))
	if err == nil || !strings.Contains(err.Error(), "wifi_ap") {
		t.Fatalf("Parse error = %v, want a refusal of the retired kind", err)
	}
}

// TestHardwareGrammarRoundTrips checks every hardware kind validates and
// survives the save path, defaults written explicitly.
func TestHardwareGrammarRoundTrips(t *testing.T) {
	cases := []struct {
		name string
		raw  rawHardwareSpec
		want schema.HardwareSpec
		// wantRaw is what the save path writes back, with defaults made explicit.
		wantRaw rawHardwareSpec
	}{
		{
			name:    "wired port defaults to macvlan",
			raw:     rawHardwareSpec{Kind: "ethernet", Port: "uplink-a"},
			want:    schema.HardwareSpec{Kind: schema.HardwareKindEthernet, Port: "uplink-a", Mode: schema.HardwareModeMacvlan},
			wantRaw: rawHardwareSpec{Kind: "ethernet", Port: "uplink-a", Mode: "macvlan"},
		},
		{
			name:    "wired port claimed whole",
			raw:     rawHardwareSpec{Kind: "ethernet", Port: "uplink-a", Mode: "passthrough"},
			want:    schema.HardwareSpec{Kind: schema.HardwareKindEthernet, Port: "uplink-a", Mode: schema.HardwareModePassthrough},
			wantRaw: rawHardwareSpec{Kind: "ethernet", Port: "uplink-a", Mode: "passthrough"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.raw.validate()
			if err != nil {
				t.Fatalf("rawHardwareSpec.validate: %v", err)
			}
			if got != tc.want {
				t.Fatalf("validate = %+v, want %+v", got, tc.want)
			}

			// The save path must round-trip: what it writes has to validate
			// back to the same spec, so a scenario exported and re-imported
			// means the same thing.
			back := hardwareSpecToRaw(&got)
			if back == nil || !reflect.DeepEqual(*back, tc.wantRaw) {
				t.Fatalf("toRaw = %+v, want %+v", back, tc.wantRaw)
			}
			again, err := back.validate()
			if err != nil {
				t.Fatalf("re-validating the saved shape: %v", err)
			}
			if again != tc.want {
				t.Fatalf("round trip = %+v, want %+v", again, tc.want)
			}
		})
	}

	if hardwareSpecToRaw(nil) != nil {
		t.Fatal("toRaw of a nil spec must stay nil, like the other optional blocks")
	}
}

// TestHardwareSpecInvalid checks every malformed attachment is rejected at
// authoring time rather than at deploy, when the host resource is already being
// claimed.
func TestHardwareSpecInvalid(t *testing.T) {
	cases := []struct {
		name string
		raw  rawHardwareSpec
	}{
		{name: "no kind", raw: rawHardwareSpec{Port: "uplink-a"}},
		{name: "unknown kind", raw: rawHardwareSpec{Kind: "serial", Port: "uplink-a"}},
		{name: "no port", raw: rawHardwareSpec{Kind: "ethernet"}},
		{name: "unknown mode", raw: rawHardwareSpec{Kind: "ethernet", Port: "uplink-a", Mode: "sriov"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := tc.raw.validate(); err == nil {
				t.Fatalf("validate accepted %s", tc.name)
			}
		})
	}
}

// TestHardwareNodeRules checks the per-runtime rules around the block itself,
// below the deploy-time guard: the block pairs with the runtime, and a hardware
// node is opaque in exactly the way a vm node is.
func TestHardwareNodeRules(t *testing.T) {
	cases := []struct {
		name string
		node string
	}{
		{name: "block without the runtime", node: "{name: n, image: img, hardware: {kind: ethernet, port: uplink-a}}"},
		{name: "runtime without the block", node: "{name: n, runtime: hardware}"},
		{name: "authored image", node: "{name: n, runtime: hardware, image: img, hardware: {kind: ethernet, port: uplink-a}}"},
		{name: "command override", node: "{name: n, runtime: hardware, cmd: [sh], hardware: {kind: ethernet, port: uplink-a}}"},
		{name: "script", node: "{name: n, runtime: hardware, script: files/x.sh, hardware: {kind: ethernet, port: uplink-a}}"},
		{name: "protocol binding", node: "{name: n, runtime: hardware, hardware: {kind: ethernet, port: uplink-a}, protocols: [{protocol: modbus_tcp, role: server}]}"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse([]byte("id: s\nnodes:\n  - " + tc.node + "\n"))
			if err == nil {
				t.Fatalf("Parse accepted %s", tc.name)
			}
		})
	}
}

// TestHardwareNodeRefusesHostAccess checks a hardware node rejects the blocks
// its envelope container cannot honour.
func TestHardwareNodeRefusesHostAccess(t *testing.T) {
	cases := map[string]string{
		"binds":           "binds: [/tmp:/tmp]",
		"published_ports": "published_ports: [\"8080:80\"]",
	}
	for name, field := range cases {
		t.Run(name, func(t *testing.T) {
			doc := "id: s\nnodes:\n  - {name: n, runtime: hardware, hardware: {kind: ethernet, port: uplink-a}, " + field + "}\n"
			if _, err := Parse([]byte(doc)); err == nil {
				t.Fatalf("Parse accepted %s on a hardware node", name)
			}
		})
	}
}
