package nodesignals

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"heracles/backend/domain/scenario"
	"heracles/backend/schema"
)

// TestFieldBus checks which signals a scenario's code puts on the field bus, and
// every problem that keeps it from deploying: Resolve's and the deploy rules' over
// what Resolve wrote.
func TestFieldBus(t *testing.T) {
	files := map[string]string{
		"files/tank.py":     "SENSORS = ('level',)\nACTUATORS = ('inflow',)\n",
		"files/drain.py":    "SENSORS = ('level', 'spare')\nACTUATORS = ()\n",
		"files/plc.py":      "INPUTS = ('level',)\nOUTPUTS = ('inflow',)\n",
		"files/typo.py":     "INPUTS = ('levl',)\nOUTPUTS = ('inflow',)\n",
		"files/reads.py":    "INPUTS = ('level',)\nOUTPUTS = ()\n",
		"files/hmi.py":      "INPUTS = ()\nOUTPUTS = ()\n",
		"files/raw.py":      "SENSORS = ('raw',)\nACTUATORS = ('flag',)\n",
		"files/p.zip":       compiledProgram(t), // %I level, %Q inflow, and an unsupported %I raw
		"files/sender.zip":  zipOf(t, map[string]string{"configuration.cpp": "// LEVEL AT %QX0.0\n", "debug-map.json": `{"leaves": [{"path": "main.level", "type": "bool"}]}`}),
		"files/both.zip":    readsAndWritesLevel(t),
		"files/untyped.zip": zipOf(t, map[string]string{"configuration.cpp": "// FLAG AT %QB1\n// RAW AT %IB2\n"}),
	}
	plant := func(name, script string) schema.Node {
		return schema.Node{Name: name, Runtime: schema.RuntimePlant, Plant: &schema.Plant{Script: "files/" + script}}
	}
	controller := func(name, script string, bindings ...schema.ProtocolBinding) schema.Node {
		return schema.Node{Name: name, Runtime: schema.RuntimeController, Controller: &schema.Controller{Script: "files/" + script}, Protocols: bindings}
	}
	openPLC := func(name, program string, bindings ...schema.ProtocolBinding) schema.Node {
		return schema.Node{Name: name, Runtime: schema.RuntimeOpenPLC, OpenPLC: &schema.OpenPLCSource{Program: "files/" + program}, Protocols: bindings}
	}
	levelFromModbus := schema.ProtocolBinding{Protocol: "modbus_tcp", Role: "client", Config: map[string]string{"host": "10.0.0.1"}, Signals: map[string]string{"level": "ir:0:input"}}

	protocols := []schema.ProtocolType{{ID: "modbus_tcp", Roles: []schema.ProtocolRole{{ID: "client"}}, Config: []schema.FieldSpec{{Key: "host", Kind: schema.FieldKindString}}}}

	cases := []struct {
		name     string
		nodes    []schema.Node
		bus      []string // "<node> reads|writes <signal>", in scenario order
		problems []string // "<code> <node> <field>"
	}{
		{"a script plant and its controller", []schema.Node{plant("tank", "tank.py"), controller("plc", "plc.py")},
			[]string{"tank reads inflow", "tank writes level", "plc reads level", "plc writes inflow"}, nil},
		{"outputs nobody reads", []schema.Node{plant("tank", "drain.py")},
			[]string{"tank writes level", "tank writes spare"}, nil},
		{"an input nobody writes", []schema.Node{plant("tank", "tank.py"), controller("plc", "typo.py")},
			[]string{"tank reads inflow", "tank writes level", "plc reads levl", "plc writes inflow"},
			[]string{"signal_unwritten plc levl"}},
		{"an actuator nobody writes", []schema.Node{plant("tank", "tank.py")},
			[]string{"tank reads inflow", "tank writes level"}, []string{"signal_unwritten tank inflow"}},
		{"two writers", []schema.Node{plant("tank", "drain.py"), plant("twin", "drain.py")},
			[]string{"tank writes level", "tank writes spare", "twin writes level", "twin writes spare"},
			[]string{"signal_two_writers twin level", "signal_two_writers twin spare"}},
		{"an input the node's own binding feeds", []schema.Node{controller("hmi", "reads.py", levelFromModbus)},
			[]string{"hmi reads level"}, []string{"input_also_protocol_fed hmi level"}},
		{"a controller with protocol signals only", []schema.Node{controller("hmi", "hmi.py", levelFromModbus)}, nil, nil},
		// The unread node may be the one that writes level
		{"a reader beside code that does not say", []schema.Node{plant("tank", "missing.py"), controller("plc", "reads.py")},
			[]string{"plc reads level"}, []string{"script_signals_missing tank "}},

		{"an OpenPLC program in the place of the controller", []schema.Node{plant("tank", "tank.py"), openPLC("plc", "p.zip")},
			[]string{"tank reads inflow", "tank writes level", "plc reads level", "plc writes inflow"}, nil},
		{"an OpenPLC output nobody reads", []schema.Node{plant("tank", "drain.py"), openPLC("plc", "p.zip")},
			[]string{"tank writes level", "tank writes spare", "plc reads level"}, nil},
		{"an OpenPLC input its own binding feeds", []schema.Node{plant("tank", "drain.py"), openPLC("plc", "p.zip", levelFromModbus)},
			[]string{"tank writes level", "tank writes spare"}, nil},
		{"an OpenPLC node with no program yet", []schema.Node{plant("tank", "tank.py"), {Name: "plc", OpenPLC: &schema.OpenPLCSource{}}},
			[]string{"tank reads inflow", "tank writes level"}, []string{"signal_unwritten tank inflow"}},
		{"OpenPLC variables no other node names", []schema.Node{openPLC("plc", "p.zip")}, nil, nil},
		{"an OpenPLC program that reads the name it writes", []schema.Node{openPLC("a", "both.zip")}, nil, nil},
		{"two OpenPLC nodes with one program", []schema.Node{openPLC("a", "p.zip"), openPLC("b", "p.zip")}, nil, nil},
		{"an OpenPLC output another OpenPLC reads", []schema.Node{openPLC("a", "sender.zip"), openPLC("b", "p.zip")},
			[]string{"a writes level", "b reads level"}, nil},
		{"an OpenPLC output another OpenPLC takes from its binding", []schema.Node{openPLC("a", "sender.zip"), openPLC("b", "p.zip", levelFromModbus)}, nil, nil},
		{"an OpenPLC output a plant also writes", []schema.Node{plant("tank", "drain.py"), openPLC("a", "sender.zip")},
			[]string{"tank writes level", "tank writes spare", "a writes level"}, []string{"signal_two_writers a level"}},
		{"OpenPLC variables the bridge cannot map", []schema.Node{plant("tank", "raw.py"), openPLC("plc", "untyped.zip")},
			[]string{"tank reads flag", "tank writes raw"},
			[]string{"openplc_variable_unsupported plc ", "openplc_variable_unsupported plc "}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sc := &schema.Scenario{Topology: schema.Topology{Nodes: tc.nodes}}
			found, err := Resolve(t.Context(), sc, readCode(t, files, asIs, sc.Nodes...))
			if err != nil {
				t.Fatalf("Resolve: %v", err)
			}
			var problems []string
			for _, p := range append(found, scenario.DeployProblems(sc, protocols)...) {
				problems = append(problems, fmt.Sprintf("%s %s %s", p.Code, p.Target.Name, p.Target.Field))
				if !strings.Contains(p.Message, fmt.Sprintf("%q", p.Target.Name)) || p.Remedy == "" {
					t.Errorf("texts = %q / %q, want the node named and a remedy", p.Message, p.Remedy)
				}
			}
			if !slices.Equal(problems, tc.problems) {
				t.Errorf("problems = %q, want %q", problems, tc.problems)
			}
			if bus := busUses(sc.Nodes); !slices.Equal(bus, tc.bus) {
				t.Errorf("field bus = %q, want %q", bus, tc.bus)
			}
		})
	}
}

// readsAndWritesLevel is a program with one name at an input and at an output, as two
// of its POUs may have.
func readsAndWritesLevel(t *testing.T) string {
	t.Helper()
	return zipOf(t, map[string]string{
		"configuration.cpp": "// LEVEL AT %ID0\n// LEVEL AT %QD0\n",
		"debug-map.json":    `{"leaves": [{"path": "main.level", "type": "real"}]}`,
	})
}

// TestFieldBusOfTwoWriters checks a name one program both reads and writes, and
// another writes, is on the bus every time, whichever writer is found first.
func TestFieldBusOfTwoWriters(t *testing.T) {
	files := map[string]string{
		"files/both.zip":   readsAndWritesLevel(t),
		"files/sender.zip": zipOf(t, map[string]string{"configuration.cpp": "// LEVEL AT %QD0\n", "debug-map.json": `{"leaves": [{"path": "main.level", "type": "real"}]}`}),
	}
	want := []string{"a reads level", "a writes level", "b writes level"}
	for range 50 {
		sc := &schema.Scenario{Topology: schema.Topology{Nodes: []schema.Node{
			{Name: "a", OpenPLC: &schema.OpenPLCSource{Program: "files/both.zip"}},
			{Name: "b", OpenPLC: &schema.OpenPLCSource{Program: "files/sender.zip"}},
		}}}
		if _, err := Resolve(t.Context(), sc, readCode(t, files, asIs, sc.Nodes...)); err != nil {
			t.Fatalf("Resolve: %v", err)
		}
		if bus := busUses(sc.Nodes); !slices.Equal(bus, want) {
			t.Fatalf("field bus = %q, want %q", bus, want)
		}
	}
}

// TestSignalNamesTheBusCannotCarry checks an empty name, or one with whitespace, a
// control character, "=" or a character outside ASCII, is an error on its node, from
// a script, an FMU, a device plant or an authored io map, and that a name off the bus
// is not judged.
func TestSignalNamesTheBusCannotCarry(t *testing.T) {
	files := map[string]string{
		"files/plc.py": "INPUTS = ('',)\nOUTPUTS = ('a b', 'livell\u00f2', 'fine.name')\n",
		"files/t.fmu":  zipOf(t, map[string]string{"modelDescription.xml": `<fmiModelDescription fmiVersion="2.0"><ModelVariables><ScalarVariable name="a=b" causality="output"><Real/></ScalarVariable></ModelVariables></fmiModelDescription>`}),
	}
	sc := &schema.Scenario{Topology: schema.Topology{Nodes: []schema.Node{
		{Name: "plc", Controller: &schema.Controller{Script: "files/plc.py"}},
		{Name: "fmu", Plant: &schema.Plant{FMU: "files/t.fmu"}},
		{Name: "board", Plant: &schema.Plant{Device: "mcu", Sensors: []string{"tab\there", "level"}, Actuators: []string{"x\x1cy"}}},
		{Name: "openplc", OpenPLC: &schema.OpenPLCSource{IO: map[string]string{"c d": "%QD0", "off bus": "%MD0"}, Outputs: []string{"c d"}}},
	}}}
	problems, err := Resolve(t.Context(), sc, readCode(t, files, asIs, sc.Nodes...))
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	var got []string
	for _, p := range problems {
		if p.Severity() == scenario.SeverityError {
			got = append(got, fmt.Sprintf("%s %s %q", p.Code, p.Target.Name, p.Target.Field))
		}
	}
	want := []string{
		`signal_name_invalid plc ""`, `signal_name_invalid plc "a b"`, "signal_name_invalid plc \"livell\u00f2\"", `signal_name_invalid fmu "a=b"`,
		`signal_name_invalid board "x\x1cy"`, `signal_name_invalid board "tab\there"`, `signal_name_invalid openplc "c d"`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("errors = %q, want %q", got, want)
	}
}

// busUses lists what each node reads from and writes to the field bus, as
// "<node> reads|writes <signal>".
func busUses(nodes []schema.Node) []string {
	var out []string
	for _, n := range nodes {
		for _, id := range n.ReadSignals() {
			out = append(out, n.Name+" reads "+id)
		}
		for _, id := range n.WrittenSignals() {
			out = append(out, n.Name+" writes "+id)
		}
	}
	return out
}

// TestUnwrittenSignalMessage checks the problem of a mistyped name says which node
// reads it, the name as the code has it, and where a writer is declared.
func TestUnwrittenSignalMessage(t *testing.T) {
	sc := &schema.Scenario{Topology: schema.Topology{Nodes: []schema.Node{{Name: "plc", Controller: &schema.Controller{Script: "files/plc.py"}}}}}
	problems, err := Resolve(t.Context(), sc, readCode(t, map[string]string{"files/plc.py": "INPUTS = ('levl',)\nOUTPUTS = ()\n"}, asIs, sc.Nodes...))
	if err != nil || len(problems) != 1 {
		t.Fatalf("Resolve = %+v, %v; want one problem", problems, err)
	}
	p := problems[0]
	if p.Message != `Node "plc": it reads signal "levl", which no node writes, so its value stays at 0.` || p.Section != scenario.SectionSignals {
		t.Errorf("message = %q in %q", p.Message, p.Section)
	}
	for _, place := range []string{"SENSORS", "OUTPUTS", "%Q"} {
		if !strings.Contains(p.Remedy, place) {
			t.Errorf("remedy %q does not say a writer is declared in %s", p.Remedy, place)
		}
	}
}
