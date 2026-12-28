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
    interfaces: [{name: eth1}]
`
	radio := func(r string) string {
		return "nodes:\n  - {name: a, image: img, interfaces: [{name: wlan0, radio: " + r + "}]}\n"
	}
	cases := []struct {
		name, yaml, want string
	}{
		{"unknown field seed_files", "nodes:\n  - {name: a, image: img, seed_files: [{src: a, dst: /x}]}\n", "seed_files"},
		{"unknown egress mode", "nodes:\n  - {name: a, image: img, egress: {mode: bogus}}\n", "egress mode"},
		{"resolver on hardware", "nodes:\n  - {name: a, runtime: hardware, hardware: {port: p}, resolver: 1.1.1.1}\n", "must not set resolver"},
		{"resources on hardware", "nodes:\n  - {name: a, runtime: hardware, hardware: {port: p}, resources: {cpu: 1}}\n", "runtime hardware must not set resources"},
		{"unknown field url", "nodes:\n  - {name: a, image: img, url: http://localhost:80}\n", "field url not found"},
		{"unknown field userns_mode", "nodes:\n  - {name: a, image: img, security: {userns_mode: host}}\n", "field userns_mode not found"},
		{"unknown field hardware kind", "nodes:\n  - {name: a, runtime: hardware, hardware: {kind: ethernet, port: p}}\n", "field kind not found"},
		{"unknown annotation field", "annotations: [{id: s, kind: zone, geometry: ellipse}]\n", "field geometry not found"},
		{"unknown annotation kind", "annotations: [{id: s, kind: shape}]\n", `unknown kind "shape"`},
		{"frequency on a station", radio("{role: station, ssid: n, frequency_mhz: 2412}"), "frequency_mhz is not valid for role station"},
		{"image on a bus runtime", "nodes:\n  - {name: b, runtime: bus, image: img}\n", "takes no image"},
		{"openplc io without a name", "nodes:\n  - {name: p, runtime: openplc, openplc: {io: {'': '%ID0'}}}\n", "io entry needs a signal name"},
		{"openplc duplicate input", "nodes:\n  - {name: p, runtime: openplc, openplc: {io: {a: '%ID0'}, inputs: [a, a]}}\n", "duplicate input"},
		{"openplc duplicate output", "nodes:\n  - {name: p, runtime: openplc, openplc: {io: {a: '%QD0'}, outputs: [a, a]}}\n", "duplicate output"},
		{"openplc zero step", "nodes:\n  - {name: p, runtime: openplc, openplc: {io: {a: '%ID0'}, step: 0s}}\n", "step must be positive"},
		{"rip auth mode", "nodes:" + router + "    network_device: {mode: router, routing: {rip: {interfaces: [{iface: eth1}], auth: {mode: bogus, key: k}}}}\n", "auth: mode must be"},
		{"rip redistributes a protocol it does not run", "nodes:" + router + "    network_device: {mode: router, routing: {rip: {interfaces: [{iface: eth1}], redistribute: [bgp]}}}\n", "redistribute \"bgp\""},
		{"isis key with a space", "nodes:" + router + "    network_device: {mode: router, routing: {isis: {net: 49.0001.0000.0000.0001.00, interfaces: [{iface: eth1}], auth: {mode: md5, key: 'a b'}}}}\n", "printable ASCII"},
		{"ssid with a quote", radio(`{role: station, ssid: 'a"b'}`), "double quote"},
		{"enterprise mesh", radio("{role: mesh, ssid: m, frequency_mhz: 2412, security: {mode: wpa3-enterprise}}"), "not valid for role mesh"},
		{"open network with a passphrase", radio("{role: station, ssid: n, security: {mode: open, passphrase: secret12}}"), "must not set a passphrase"},
		{"enterprise with a passphrase", radio("{role: ap, ssid: n, frequency_mhz: 2412, security: {mode: wpa2-enterprise, passphrase: secret12}}"), "not by a shared passphrase"},
		{"enterprise without its block", radio("{role: ap, ssid: n, frequency_mhz: 2412, security: {mode: wpa2-enterprise}}"), "requires an enterprise block"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := Parse([]byte(c.yaml)); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("Parse = %v, want an error containing %q", err, c.want)
			}
		})
	}
}

// TestParseRefusesFieldsWithoutEffect checks a vm and a hardware node are refused
// each field nothing of theirs uses, and that an empty list, which configures
// nothing, is not.
func TestParseRefusesFieldsWithoutEffect(t *testing.T) {
	runtimes := map[string]string{
		"vm":       "runtime: vm, vm: {disk: d.qcow2, cpu: 1, memory_mib: 64}",
		"hardware": "runtime: hardware, hardware: {port: p}",
	}
	fields := map[string]string{
		"env": "[A=1]", "cmd": "[sh]", "binds": "[files/a:/a]", "published_ports": "['80:80']", "egress": "{mode: internet}", "security": "{user: root}",
	}
	for runtime, node := range runtimes {
		for field, value := range fields {
			t.Run(runtime+" "+field, func(t *testing.T) {
				_, err := Parse([]byte("nodes:\n  - {name: a, " + node + ", " + field + ": " + value + "}\n"))
				if want := "runtime " + runtime + " must not set " + field; err == nil || !strings.Contains(err.Error(), want) {
					t.Fatalf("Parse = %v, want an error containing %q", err, want)
				}
			})
		}
		if _, err := Parse([]byte("nodes:\n  - {name: a, " + node + ", env: [], published_ports: []}\n")); err != nil {
			t.Errorf("%s with empty lists: %v", runtime, err)
		}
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
			_, err := Parse([]byte("nodes:\n  - {name: '" + name + "', image: img}\n"))
			if ok && err != nil {
				t.Fatalf("Parse = %v, want the name accepted", err)
			}
			if !ok && (err == nil || !strings.Contains(err.Error(), "node name "+strconv.Quote(name))) {
				t.Fatalf("Parse = %v, want an error naming node %q", err, name)
			}
		})
	}
}

// TestDeployProblemsAcceptsCanopenPair checks a slave and a master
// wired to one CAN bus, each on it and the master polling the slave, deploy.
func TestDeployProblemsAcceptsCanopenPair(t *testing.T) {
	sc, err := Parse([]byte(`
nodes:
  - name: plc
    runtime: controller
    controller: {script: c.py, step: 10ms}
    interfaces: [{name: can0, can: true}]
    protocols: [{protocol: canopen, role: slave, config: {iface: can0, node_id: "7"}, signals: {level: "sdo:0x2000"}}]
  - name: gw
    runtime: controller
    controller: {script: c.py, step: 10ms}
    interfaces: [{name: can0, can: true}]
    protocols: [{protocol: canopen, role: master, config: {iface: can0, node_id: "7"}, signals: {level: "sdo:0x2000"}}]
buses:
  - {name: can0, members: [{node: plc, iface: can0}, {node: gw, iface: can0}]}
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if err := refusal(DeployProblems(sc, libraryProtocolTypes(t))); err != nil {
		t.Fatalf("DeployProblems = %v, want nil", err)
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
