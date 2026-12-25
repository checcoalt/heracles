package scenario

import (
	"strings"
	"testing"

	"heracles/backend/schema"
)

// TestAddressDirection checks the trailing direction qualifier is found in
// any order among type qualifiers, and "input" is the default.
func TestAddressDirection(t *testing.T) {
	for addr, want := range map[string]string{
		"hr:0":                       "input",
		"hr:0:output":                "output",
		"coil:3:OUTPUT":              "output",
		"Level":                      "input",
		"Level:REAL:output":          "output",
		"Level:output:REAL":          "output",
		"ns=2;s=Temp:double:input":   "input",
		"ns=2;s=Temp:output":         "output",
		"ns=2;s=A:output:B":          "input",
		"ns=6;s=::Program:var":       "input",
		"ns=2;s=Sp:output:int16":     "output",
		"Program:Main.X:DINT:output": "output",
		"Tag:output:x:input:real":    "input",
		"sdo:0x2000:output":          "output",
		"sdo:3:0x2000":               "input",
		"goose:0:bool":               "input",
		"goose_icd:IED/X.Pos.stV":    "input",
	} {
		if got := addressDirection(addr); got != want {
			t.Errorf("addressDirection(%q) = %q, want %q", addr, got, want)
		}
	}
}

// TestProtocolFeeds pins, for every protocol, which role and direction write
// a point into the node's data table.
func TestProtocolFeeds(t *testing.T) {
	cases := []struct {
		protocol, role, addr string
		want                 bool
	}{
		{"modbus_tcp", "server", "hr:0:output", true},
		{"modbus_tcp", "server", "hr:0", false},
		{"modbus_tcp", "client", "ir:0", true},
		{"modbus_tcp", "client", "hr:0:output", false},
		{"modbus_tcp", "server", "coil:1:output", true},
		{"modbus_tcp", "client", "di:1:input", true},
		{"modbus_tcp", "server", "hr:0:output:float32:0.1", true},
		{"modbus_tcp", "client", "hr:0:output:float32:0.1", false},
		{"modbus_tcp", "client", "ir:0:input:int32:0.01", true},
		{"mqtt", "client", "plant/level:float:output", true},
		{"dnp3", "outstation", "bo:0:output", true},
		{"dnp3", "outstation", "ai:0:0.01", false},
		{"dnp3", "master", "ai:0:0.01", true},
		{"dnp3", "master", "ao:0:0.1:output", false},
		{"dnp3", "outstation", "ao:0:output:0.1", true},
		{"mqtt", "client", "plant/level:float", false},
		{"mqtt", "broker", "plant/level:output", false},
		{"ethernet_ip", "server", "Setpoint:REAL:output", true},
		{"ethernet_ip", "client", "Level:REAL:input", true},
		{"ethernet_ip", "client", "Valve:BOOL:output", false},
		{"opcua", "server", "ns=2;s=Sp:float:output", true},
		{"opcua", "client", "ns=2;s=Lvl:float", true},
		{CanopenProtocol, CanopenRoleSlave, "sdo:0x2000:output", true},
		{CanopenProtocol, CanopenRoleSlave, "sdo:0x2000", false},
		{CanopenProtocol, CanopenRoleMaster, "sdo:2:0x2000:input", true},
		{CanopenProtocol, CanopenRoleMaster, "sdo:2:0x2000:output", false},
		{GooseProtocol, "subscriber", "goose:0:bool", true},
		{GooseProtocol, "publisher", "goose:0:bool", false},
		{GooseIcdProtocol, "subscriber", "goose_icd:IED/X.Pos.stVal", true},
		{GooseIcdProtocol, "publisher", "goose_icd:IED/X.Pos.stVal", false},
		// An address that does not parse writes nothing
		{"modbus_tcp", "client", "bogus", false},
		{"dnp3", "master", "bogus", false},
		{MmsProtocol, MmsRoleClient, "bogus", false},
	}
	for _, tc := range cases {
		if got := knownProtocols[tc.protocol].feeds(tc.role, tc.addr); got != tc.want {
			t.Errorf("%s %s %q feeds = %v, want %v", tc.protocol, tc.role, tc.addr, got, tc.want)
		}
	}
	for id, meta := range knownProtocols {
		if meta.feeds == nil {
			t.Errorf("protocol %q has no feeds rule", id)
		}
	}
}

// TestProtocolFed checks only the points a binding writes are reported, by
// protocol, and an unknown protocol is skipped.
func TestProtocolFed(t *testing.T) {
	n := schema.Node{Protocols: []schema.ProtocolBinding{
		{Protocol: "modbus_tcp", Role: "server", Signals: map[string]string{"level": "ir:0", "setpoint": "hr:0:output"}},
		{Protocol: "opcua", Role: "client", Signals: map[string]string{"remote": "ns=2;s=R:float"}},
		{Protocol: "unknown", Role: "x", Signals: map[string]string{"ignored": "a"}},
	}}
	got := protocolFed(n)
	if len(got) != 2 || got["setpoint"] != "modbus_tcp" || got["remote"] != "opcua" {
		t.Fatalf("protocolFed = %v, want setpoint by modbus_tcp and remote by opcua", got)
	}
}

// TestDeployProblemsRefusesProtocolFedBusInput checks a value with two
// writers -- the field bus and the node's own binding -- is refused for
// every input list, and that a published (served) input is fine.
func TestDeployProblemsRefusesProtocolFedBusInput(t *testing.T) {
	const served = `{protocol: modbus_tcp, role: server, config: {port: "502"}, signals: {level: "ir:0"}}`
	const written = `{protocol: modbus_tcp, role: server, config: {port: "502"}, signals: {setpoint: "hr:0:output"}}`
	cases := []struct {
		name, node, signals string
		refused             bool
	}{
		{"controller input written by its server", `{name: plc, runtime: controller, controller: {script: x.py, step: 10ms}, protocols: [` + written + `]}`, "plc reads setpoint", true},
		{"plant actuator written by its server", `{name: tank, runtime: plant, plant: {script: x.py, step: 10ms}, protocols: [` + written + `]}`, "tank reads setpoint", true},
		{"controller input only served", `{name: plc, runtime: controller, controller: {script: x.py, step: 10ms}, protocols: [` + served + `]}`, "plc reads level", false},
		{"controller output written by its server", `{name: plc, runtime: controller, controller: {script: x.py, step: 10ms}, protocols: [` + written + `]}`, "plc writes setpoint", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sc, err := Parse([]byte("id: s\nsignals: [{id: level}, {id: setpoint}]\nnodes:\n  - " + tc.node + "\n"))
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			err = refusal(DeployProblems(withSignals(t, sc, tc.signals), libraryProtocolTypes(t)))
			if tc.refused && (err == nil || !strings.Contains(err.Error(), "also written by the node's modbus_tcp binding")) {
				t.Fatalf("DeployProblems = %v, want the two-writer refusal", err)
			}
			if !tc.refused && err != nil {
				t.Fatalf("DeployProblems: %v", err)
			}
		})
	}
}

// TestDeployProblemsRefusesTwoPublishers checks a signal two nodes
// publish -- a sensor and an output, or two sensors -- is refused, while one
// publisher with several readers is fine.
func TestDeployProblemsRefusesTwoPublishers(t *testing.T) {
	const tank = `{name: tank, runtime: plant, plant: {script: t.py, step: 10ms}}`
	cases := []struct {
		name, other string
		signals     []string
		refused     bool
	}{
		{"controller output", `{name: plc, runtime: controller, controller: {script: c.py, step: 10ms}}`, []string{"plc writes level"}, true},
		{"second plant sensor", `{name: twin, runtime: plant, plant: {script: t.py, step: 10ms}}`, []string{"twin writes level"}, true},
		{"one publisher, two readers", `{name: plc, runtime: controller, controller: {script: c.py, step: 10ms}}`, []string{"plc reads level", "plc writes inflow"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sc, err := Parse([]byte("id: s\nsignals: [{id: level}, {id: inflow}]\nnodes:\n  - " + tank + "\n  - " + tc.other + "\n"))
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			err = refusal(DeployProblems(withSignals(t, sc, append(tc.signals, "tank writes level", "tank reads inflow")...), nil))
			if tc.refused && (err == nil || !strings.Contains(err.Error(), `Signal "level" is published by both node "tank"`)) {
				t.Fatalf("DeployProblems = %v, want the two-publisher refusal", err)
			}
			if !tc.refused && err != nil {
				t.Fatalf("DeployProblems: %v", err)
			}
		})
	}
}
