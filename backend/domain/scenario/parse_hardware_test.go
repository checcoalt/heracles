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
nodes:
  - name: plc-reale
    runtime: hardware
    hardware: {port: uplink-a}
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	want := schema.HardwareSpec{Port: "uplink-a", Mode: schema.HardwareModeMacvlan}
	if sc.Nodes[0].Hardware == nil || *sc.Nodes[0].Hardware != want {
		t.Fatalf("Hardware = %+v, want %+v", sc.Nodes[0].Hardware, want)
	}
}

// TestHardwareLinkSideIsABridgePort checks a hardware node's side of a link
// may carry no address opposite an addressed peer, as a switch port does: the
// node bridges its links onto the real port, so the address belongs to the
// device behind it.
func TestHardwareLinkSideIsABridgePort(t *testing.T) {
	sc, err := Parse([]byte(`
nodes:
    - name: plc-reale
      runtime: hardware
      hardware: {port: uplink-a}
      interfaces:
        - name: eth1
    - {name: rio, image: img, interfaces: [{name: eth1, address: 10.40.0.10/24}]}
links:
    - endpoints: [{node: rio, iface: eth1}, {node: plc-reale, iface: eth1}]
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if got := DeployProblems(sc, libraryProtocolTypes(t)); len(got) > 0 {
		t.Fatalf("DeployProblems = %+v, want none", got)
	}
}

// realRadioScenario is a router whose wlan0 is a real radio serving plant-wifi,
// with security and the extra node fields substituted in.
func realRadioScenario(security, extra string) string {
	return `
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
// protected, serve as an access point and name a clean port.
func TestParseRealRadioRejections(t *testing.T) {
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
nodes:
    - {name: sta, image: img, interfaces: [{name: wlan0, radio: {role: station, port: lab-radio, ssid: net, security: {mode: wpa2-psk, passphrase: labpass1}}}]}
`,
			want: "port is only valid for role ap",
		},
		{
			name: "whitespace in port",
			yaml: `
nodes:
    - {name: ap, image: img, interfaces: [{name: wlan0, radio: {role: ap, port: "lab radio", ssid: net, frequency_mhz: 2412, security: {mode: wpa2-psk, passphrase: labpass1}}}]}
`,
			want: "without whitespace",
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

// TestHardwareSpecModes checks a wired port is taken by macvlan unless its mode
// is written.
func TestHardwareSpecModes(t *testing.T) {
	port := schema.HardwareSpec{Port: "uplink-a"}
	for mode, want := range map[schema.HardwareMode]schema.HardwareMode{
		"":                             schema.HardwareModeMacvlan,
		schema.HardwareModePassthrough: schema.HardwareModePassthrough,
	} {
		port.Mode = mode
		if got, err := validateHardware(port); err != nil || got.Mode != want || got.Port != port.Port {
			t.Errorf("mode %q = %+v, %v, want %q", mode, got, err, want)
		}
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
		{name: "no port"},
		{name: "unknown mode", raw: rawHardwareSpec{Port: "uplink-a", Mode: "sriov"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := validateHardware(tc.raw); err == nil {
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
		{name: "block without the runtime", node: "{name: n, image: img, hardware: {port: uplink-a}}"},
		{name: "runtime without the block", node: "{name: n, runtime: hardware}"},
		{name: "authored image", node: "{name: n, runtime: hardware, image: img, hardware: {port: uplink-a}}"},
		{name: "command override", node: "{name: n, runtime: hardware, cmd: [sh], hardware: {port: uplink-a}}"},
		{name: "protocol binding", node: "{name: n, runtime: hardware, hardware: {port: uplink-a}, protocols: [{protocol: modbus_tcp, role: server}]}"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse([]byte("nodes:\n  - " + tc.node + "\n"))
			if err == nil {
				t.Fatalf("Parse accepted %s", tc.name)
			}
		})
	}
}
