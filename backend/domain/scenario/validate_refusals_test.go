package scenario

import (
	"strconv"
	"strings"
	"testing"
)

// TestParseRefusesWithReason checks refusals not covered by the per-area
// tables, each by the reason its error names.
func TestParseRefusesWithReason(t *testing.T) {
	const router = `
  - name: r
    runtime: network
    image: {packages: {apt: [frr]}}
    interfaces: [{name: eth1}]
`
	const radioPair = `
id: s
nodes:
  - {name: ap, image: img, interfaces: [{name: wlan0, address: 10.0.0.1/24, radio: {role: ap, ssid: net, frequency_mhz: 2412, security: %s}}]}
  - {name: sta, image: img, interfaces: [{name: wlan0, address: 10.0.0.2/24, radio: {role: station, ssid: net, frequency_mhz: %s}}]}
links:
  - endpoints: [{node: ap, iface: wlan0}, {node: sta, iface: wlan0}]
`
	radio := func(r string) string {
		return "id: s\nnodes:\n  - {name: a, image: img, interfaces: [{name: wlan0, radio: " + r + "}]}\n"
	}
	cases := []struct {
		name, yaml, want string
	}{
		{"seed file without src", "id: s\nnodes:\n  - {name: a, image: img, seed_files: [{src: '', dst: /x}]}\n", "src and dst must both be set"},
		{"unknown egress mode", "id: s\nnodes:\n  - {name: a, image: img, egress: {mode: bogus}}\n", "egress mode"},
		{"resolver on hardware", "id: s\nnodes:\n  - {name: a, runtime: hardware, hardware: {kind: ethernet, port: p}, resolver: 1.1.1.1}\n", "must not set a resolver"},
		{"image on a bus runtime", "id: s\nnodes:\n  - {name: b, runtime: bus, image: img}\n", "shared medium"},
		{"openplc io without a name", "id: s\nnodes:\n  - {name: p, runtime: openplc, openplc: {io: {'': '%ID0'}}}\n", "io entry needs a signal name"},
		{"openplc duplicate input", "id: s\nnodes:\n  - {name: p, runtime: openplc, openplc: {io: {a: '%ID0'}, inputs: [a, a]}}\n", "duplicate input"},
		{"openplc duplicate output", "id: s\nnodes:\n  - {name: p, runtime: openplc, openplc: {io: {a: '%QD0'}, outputs: [a, a]}}\n", "duplicate output"},
		{"openplc zero step", "id: s\nnodes:\n  - {name: p, runtime: openplc, openplc: {io: {a: '%ID0'}, step: 0s}}\n", "step must be positive"},
		{"rip auth mode", "id: s\nnodes:" + router + "    network_device: {routing: {rip: {interfaces: [{iface: eth1}], auth: {mode: bogus, key: k}}}}\n", "auth: mode must be"},
		{"rip redistributes a protocol it does not run", "id: s\nnodes:" + router + "    network_device: {routing: {rip: {interfaces: [{iface: eth1}], redistribute: [bgp]}}}\n", "redistribute \"bgp\""},
		{"isis key with a space", "id: s\nnodes:" + router + "    network_device: {routing: {isis: {net: 49.0001.0000.0000.0001.00, interfaces: [{iface: eth1}], auth: {mode: md5, key: 'a b'}}}}\n", "printable ASCII"},
		{"ssid with a quote", radio(`{role: station, ssid: 'a"b', frequency_mhz: 2412}`), "double quote"},
		{"enterprise mesh", radio("{role: mesh, ssid: m, frequency_mhz: 2412, security: {mode: wpa3-enterprise}}"), "not valid for role mesh"},
		{"open network with a passphrase", radio("{role: station, ssid: n, frequency_mhz: 2412, security: {mode: open, passphrase: secret12}}"), "must not set a passphrase"},
		{"enterprise with a passphrase", radio("{role: ap, ssid: n, frequency_mhz: 2412, security: {mode: wpa2-enterprise, passphrase: secret12}}"), "not by a shared passphrase"},
		{"enterprise without its block", radio("{role: ap, ssid: n, frequency_mhz: 2412, security: {mode: wpa2-enterprise}}"), "requires an enterprise block"},
		{"radio link on two channels", strings.Replace(strings.Replace(radioPair, "%s", "{mode: open}", 1), "%s", "2437", 1), "disagree on frequency_mhz"},
		{"radio link on two schemes", strings.Replace(strings.Replace(radioPair, "%s", "{mode: wpa2-psk, passphrase: secret12}", 1), "%s", "2412", 1), "disagree on security mode"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := Parse([]byte(c.yaml)); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("Parse = %v, want an error containing %q", err, c.want)
			}
		})
	}
}

// TestNodeNameIsADockerName checks a node name is accepted only in the
// charset Docker allows in the container name deploy derives from it.
func TestNodeNameIsADockerName(t *testing.T) {
	for name, ok := range map[string]bool{
		"plc-1":    true,
		"PLC_2.v3": true,
		"7":        true,
		".":        false,
		"..":       false,
		"-a":       false,
		"_a":       false,
		".a":       false,
		"a b":      false,
		"a:b":      false,
		"a/b":      false,
		`a\b`:      false,
		"naïve":    false,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Parse([]byte("id: s\nnodes:\n  - {name: '" + name + "', image: img}\n"))
			if ok && err != nil {
				t.Fatalf("Parse = %v, want the name accepted", err)
			}
			if !ok && (err == nil || !strings.Contains(err.Error(), "node name "+strconv.Quote(name))) {
				t.Fatalf("Parse = %v, want an error naming node %q", err, name)
			}
		})
	}
}

// TestValidateDeployReadyAcceptsCanopenPair checks a slave and a master
// wired to one CAN bus, each on it and the master polling the slave, deploy.
func TestValidateDeployReadyAcceptsCanopenPair(t *testing.T) {
	sc, err := Parse([]byte(`
id: s
nodes:
  - name: plc
    runtime: controller
    controller: {script: c.py, step: 10ms}
    protocols: [{protocol: canopen, role: slave, config: {bus: can0}, signals: {level: "sdo:0x2000"}}]
  - name: gw
    runtime: controller
    controller: {script: c.py, step: 10ms}
    protocols: [{protocol: canopen, role: master, config: {bus: can0, target: plc}, signals: {level: "sdo:0x2000"}}]
buses:
  - {name: can0, kind: can, members: [plc, gw]}
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if err := ValidateDeployReady(sc, libraryProtocolTypes(t)); err != nil {
		t.Fatalf("ValidateDeployReady = %v, want nil", err)
	}
}

// TestSecretsStayOutOfErrors checks a refused WireGuard key or OPC UA user
// entry is named by position, never quoted: errors reach the API and logs.
func TestSecretsStayOutOfErrors(t *testing.T) {
	const secret = "s3cr3t"
	vpn := rawVpnConfig{ListenPort: 51820, Address: "10.9.0.1/24", PrivateKey: secret + "\n"}
	if _, err := validateVPN(&vpn); err == nil || strings.Contains(err.Error(), secret) {
		t.Fatalf("vpn validate = %v, want an error without the key", err)
	}
	for _, protocol := range []string{OpcuaProtocol, MqttProtocol} {
		b := rawProtocolBinding{Protocol: protocol, Role: "server", Config: map[string]string{"users": "op:pw, " + secret}}
		if protocol == MqttProtocol {
			b.Role = MqttRoleBroker
		}
		err := validateBinding(b)
		if err == nil || strings.Contains(err.Error(), secret) || !strings.Contains(err.Error(), "entry 1") {
			t.Fatalf("%s validate = %v, want an error naming entry 1 without its text", protocol, err)
		}
	}
}
