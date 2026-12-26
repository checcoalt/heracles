package nodesignals

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"reflect"
	"strings"
	"testing"

	"heracles/backend/domain/openplc"
	"heracles/backend/domain/scenario"
	"heracles/backend/schema"
)

// zipOf returns a zip archive holding files.
func zipOf(t *testing.T, files map[string]string) string {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for name, content := range files {
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

// fmi2 is an FMI 2.0 description with one input, one output and a parameter.
const fmi2 = `<?xml version="1.0"?>
<fmiModelDescription fmiVersion="2.0" modelName="tank" guid="{x}">
  <CoSimulation modelIdentifier="tank"/>
  <ModelVariables>
    <ScalarVariable name="inflow" valueReference="0" causality="input"><Real start="0"/></ScalarVariable>
    <ScalarVariable name="tank.level" valueReference="1" causality="output"><Real/></ScalarVariable>
    <ScalarVariable name="area" valueReference="2" causality="parameter"><Real start="1"/></ScalarVariable>
    <ScalarVariable name="on" valueReference="3" causality="output"><Boolean/></ScalarVariable>
  </ModelVariables>
</fmiModelDescription>`

// fmi3 is an FMI 3.0 description, one element per type.
const fmi3 = `<fmiModelDescription fmiVersion="3.0" modelName="tank" instantiationToken="x">
  <ModelVariables>
    <Float64 name="level" valueReference="1" causality="output"/>
    <Float64 name="inflow" valueReference="2" causality="input"/>
    <Int32 name="mode" valueReference="3" causality="local"/>
  </ModelVariables>
</fmiModelDescription>`

// fmuOf returns an FMU of FMI version holding the given ScalarVariable elements.
func fmuOf(t *testing.T, version, variables string) string {
	t.Helper()
	return zipOf(t, map[string]string{"modelDescription.xml": `<fmiModelDescription fmiVersion="` + version + `"><ModelVariables>` + variables + `</ModelVariables></fmiModelDescription>`})
}

// TestFMUVariables checks the inputs and outputs of an FMI 2.0 description, of
// every type a signal may have, in order, other causalities left out whatever
// their type.
func TestFMUVariables(t *testing.T) {
	cases := map[string]struct {
		fmu  string
		want []FMUVariable
	}{
		"a tank": {zipOf(t, map[string]string{"modelDescription.xml": fmi2}),
			[]FMUVariable{{"inflow", true, "Real"}, {"tank.level", false, "Real"}, {"on", false, "Boolean"}}},
		"a revision of 2.0, the other types": {fmuOf(t, "2.0.4", `<ScalarVariable name="n" causality="output"><Integer/></ScalarVariable>
			<ScalarVariable name="mode" causality="input"><Enumeration/></ScalarVariable>
			<ScalarVariable name="file" causality="parameter"><String/></ScalarVariable>`),
			[]FMUVariable{{"n", false, "Integer"}, {"mode", true, "Enumeration"}}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := FMUVariables([]byte(tc.fmu), 1<<20)
			if err != nil {
				t.Fatalf("FMUVariables: %v", err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

// TestFMUVariablesRefuses checks every FMU a plant cannot run is ErrNotFMU.
func TestFMUVariablesRefuses(t *testing.T) {
	entity := `<!DOCTYPE m [<!ENTITY e SYSTEM "file:///etc/passwd">]><fmiModelDescription fmiVersion="2.0"><ModelVariables><ScalarVariable name="&e;" causality="output"/></ModelVariables></fmiModelDescription>`
	cases := []struct {
		name, data string
		max        int64
	}{
		{"not a zip", "plain text", 1 << 20},
		{"no description", zipOf(t, map[string]string{"binaries/x.so": "x"}), 1 << 20},
		{"description too big", zipOf(t, map[string]string{"modelDescription.xml": fmi2}), 16},
		{"malformed xml", zipOf(t, map[string]string{"modelDescription.xml": "<fmiModelDescription"}), 1 << 20},
		{"fmi 1.0", fmuOf(t, "1.0", ""), 1 << 20},
		{"fmi 3.0", zipOf(t, map[string]string{"modelDescription.xml": fmi3}), 1 << 20},
		{"a String output", fmuOf(t, "2.0", `<ScalarVariable name="state" causality="output"><String/></ScalarVariable>`), 1 << 20},
		{"an input of no type", fmuOf(t, "2.0", `<ScalarVariable name="state" causality="input"/>`), 1 << 20},
		{"external entity", zipOf(t, map[string]string{"modelDescription.xml": entity}), 1 << 20},
		{"output without a name", fmuOf(t, "2.0", `<ScalarVariable causality="output"><Real/></ScalarVariable>`), 1 << 20},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := FMUVariables([]byte(tc.data), tc.max); !errors.Is(err, ErrNotFMU) {
				t.Fatalf("err = %v, want ErrNotFMU", err)
			}
		})
	}
}

// problemOf returns the problem err is, zero for no error; it fails the test on
// any other error.
func problemOf(t *testing.T, err error) scenario.Problem {
	t.Helper()
	var problem scenario.Problem
	if err != nil && !errors.As(err, &problem) {
		t.Fatalf("err = %v, want a problem of the node", err)
	}
	return problem
}

// plantNode returns a script plant node with the lists of an old scenario file.
func plantNode(sensors, actuators []string) schema.Node {
	return schema.Node{Name: "tank", Runtime: schema.RuntimePlant, Plant: &schema.Plant{Script: "files/tank.py", Sensors: sensors, Actuators: actuators}}
}

// TestOfScriptPlant checks a script plant's constants, sensors first, whatever
// lists the scenario file still holds: they never stand in for the constants.
func TestOfScriptPlant(t *testing.T) {
	declared := "SENSORS = ('level',)\nACTUATORS = ('inflow',)\n"
	want := []Signal{{Name: "level", Direction: DirectionOutput, Source: "files/tank.py"}, {Name: "inflow", Direction: DirectionInput, Source: "files/tank.py"}}
	cases := []struct {
		name, script    string
		sensors, actors []string
		want            []Signal
		problem         string // the message; empty for none
	}{
		{"constants", declared, nil, nil, want, ""},
		{"constants and other lists", declared, []string{"level", "temp"}, []string{"inflow"}, want, ""},
		{"lists alone", "x = 1\n", []string{"level"}, []string{"inflow"}, nil, "does not declare its signals"},
		{"no constants, no lists", "x = 1\n", nil, nil, nil, "does not declare its signals"},
		{"one constant and lists", "SENSORS = ('level',)\n", []string{"level"}, []string{"inflow"}, nil, "does not declare its signals"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			node := plantNode(tc.sensors, tc.actors)
			got, err := Of(t.Context(), node, readCode(t, map[string]string{"files/tank.py": tc.script}, asIs, node))
			if problem := problemOf(t, err); (tc.problem == "") != (problem.Code == "") || !strings.Contains(problem.Message, tc.problem) {
				t.Fatalf("err = %v, want a problem saying %q", err, tc.problem)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

// TestOfOtherRuntimes checks a controller's constants, an FMU plant's
// variables, a device plant's authored lists, and a node with no signals.
func TestOfOtherRuntimes(t *testing.T) {
	files := map[string]string{
		"files/plc.py":   "INPUTS = ['level']\nOUTPUTS = ('inflow', 'alarm')\n",
		"files/tank.fmu": zipOf(t, map[string]string{"modelDescription.xml": fmi2}),
	}
	cases := []struct {
		name string
		node schema.Node
		want []Signal
	}{
		{"controller", schema.Node{Controller: &schema.Controller{Script: "files/plc.py"}}, []Signal{
			{Name: "inflow", Direction: DirectionOutput, Source: "files/plc.py"},
			{Name: "alarm", Direction: DirectionOutput, Source: "files/plc.py"},
			{Name: "level", Direction: DirectionInput, Source: "files/plc.py"},
		}},
		{"fmu plant", schema.Node{Plant: &schema.Plant{FMU: "files/tank.fmu"}}, []Signal{
			{Name: "tank.level", Direction: DirectionOutput, Type: "Real", Source: "files/tank.fmu"},
			{Name: "on", Direction: DirectionOutput, Type: "Boolean", Source: "files/tank.fmu"},
			{Name: "inflow", Direction: DirectionInput, Type: "Real", Source: "files/tank.fmu"},
		}},
		{"device plant", schema.Node{Plant: &schema.Plant{Device: "mcu", Sensors: []string{"level"}, Actuators: []string{"pump"}}}, []Signal{
			{Name: "level", Direction: DirectionOutput, Source: AuthoredSource},
			{Name: "pump", Direction: DirectionInput, Source: AuthoredSource},
		}},
		{"image node", schema.Node{Runtime: schema.RuntimeImage}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Of(t.Context(), tc.node, readCode(t, files, asIs, tc.node))
			if err != nil {
				t.Fatalf("Of: %v", err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

// TestOfProblems checks each fault of a node's code is that node's problem,
// saying what is wrong and what to do: a missing or unreadable file, code that
// does not say, an archive that is no program and a project that does not
// compile, with the compiler's text.
func TestOfProblems(t *testing.T) {
	files := map[string]string{"files/bad.fmu": "not a zip", "files/new.fmu": zipOf(t, map[string]string{"modelDescription.xml": fmi3}),
		"files/text.fmu": fmuOf(t, "2.0", `<ScalarVariable name="state" causality="output"><String/></ScalarVariable>`), "files/dir/x": "", "files/bad.py": "INPUTS = (f'x',)\nOUTPUTS = ()\n", "files/p.zip": "project"}
	openplcNode := func(program string) schema.Node {
		return schema.Node{Name: "n", OpenPLC: &schema.OpenPLCSource{Program: program}}
	}
	fails := func(err error) func(context.Context, []byte) ([]byte, error) {
		return func(context.Context, []byte) ([]byte, error) { return nil, err }
	}
	cases := []struct {
		name                           string
		node                           schema.Node
		program                        func(context.Context, []byte) ([]byte, error)
		code, section, message, remedy string
	}{
		{"missing script", schema.Node{Name: "n", Plant: &schema.Plant{Script: "files/none.py"}}, asIs,
			scenario.CodeScriptSignalsMissing, scenario.SectionPlant, "files/none.py does not exist", "Add the file"},
		{"missing fmu", schema.Node{Name: "n", Plant: &schema.Plant{FMU: "files/none.fmu"}}, asIs,
			scenario.CodeScriptSignalsMissing, scenario.SectionPlant, "files/none.fmu does not exist", "Add the file"},
		{"a directory", schema.Node{Name: "n", Controller: &schema.Controller{Script: "files/dir"}}, asIs,
			scenario.CodeScriptSignalsMissing, scenario.SectionGeneral, "files/dir cannot be read", "Replace the file"},
		{"malformed constant", schema.Node{Name: "n", Controller: &schema.Controller{Script: "files/bad.py"}}, asIs,
			scenario.CodeScriptSignalsMissing, scenario.SectionGeneral, "files/bad.py:1", "INPUTS = (...)"},
		{"not an fmu", schema.Node{Name: "n", Plant: &schema.Plant{FMU: "files/bad.fmu"}}, asIs,
			scenario.CodeScriptSignalsMissing, scenario.SectionPlant, "files/bad.fmu cannot run", "FMI 2.0"},
		{"an fmi 3.0 fmu", schema.Node{Name: "n", Plant: &schema.Plant{FMU: "files/new.fmu"}}, asIs,
			scenario.CodeScriptSignalsMissing, scenario.SectionPlant, `FMI "3.0"`, "FMI 2.0 FMU"},
		{"a String of an fmu", schema.Node{Name: "n", Plant: &schema.Plant{FMU: "files/text.fmu"}}, asIs,
			scenario.CodeScriptSignalsMissing, scenario.SectionPlant, `"state" is a String`, "Boolean"},
		{"missing program", openplcNode("files/none.zip"), asIs,
			scenario.CodeOpenPLCProgramUnusable, scenario.SectionGeneral, "files/none.zip does not exist", "Add the file"},
		{"not a program", openplcNode("files/p.zip"), fails(openplc.ErrNotProgram),
			scenario.CodeOpenPLCProgramUnusable, scenario.SectionGeneral, "files/p.zip cannot run: neither", "OpenPLC Editor v4.3"},
		{"a compiled program without variables to read", openplcNode("files/p.zip"), asIs,
			scenario.CodeOpenPLCProgramUnusable, scenario.SectionGeneral, "files/p.zip cannot run: neither", "OpenPLC Editor v4.3"},
		{"does not compile", openplcNode("files/p.zip"), fails(fmt.Errorf("%w:\nmain.st:3:7: Unexpected", openplc.ErrCompile)),
			scenario.CodeOpenPLCProgramUnusable, scenario.SectionGeneral, "does not compile:\nmain.st:3:7: Unexpected", "Fix the project"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Of(t.Context(), tc.node, readCode(t, files, tc.program, tc.node))
			p := problemOf(t, err)
			if got != nil || p.Code != tc.code || p.Section != tc.section || p.Target != (scenario.ProblemTarget{Kind: scenario.TargetNode, Name: "n"}) {
				t.Fatalf("Of = %+v, %+v; want %s on n in %s", got, p, tc.code, tc.section)
			}
			if !strings.HasPrefix(p.Message, `Node "n": `) || !strings.Contains(p.Message, tc.message) || !strings.Contains(p.Remedy, tc.remedy) {
				t.Errorf("texts = %q / %q, want %q / %q", p.Message, p.Remedy, tc.message, tc.remedy)
			}
		})
	}
}

// TestHostErrorsAreNoProblem checks a compile the host could not run is an error
// naming the node, never the node's problem: a missing Docker socket is no
// missing file of the node, and a cancelled call no fault of its code.
func TestHostErrorsAreNoProblem(t *testing.T) {
	node := schema.Node{Name: "plc", OpenPLC: &schema.OpenPLCSource{Program: "files/p.zip"}}
	for _, host := range []error{fmt.Errorf("dial unix docker.sock: %w", fs.ErrNotExist), context.Canceled} {
		code := readCode(t, map[string]string{"files/p.zip": "project"}, func(context.Context, []byte) ([]byte, error) { return nil, host }, node)
		_, ofErr := Of(t.Context(), node, code)
		_, resolveErr := Resolve(t.Context(), &schema.Scenario{Topology: schema.Topology{Nodes: []schema.Node{node}}}, code)
		for name, err := range map[string]error{"Of": ofErr, "Resolve": resolveErr} {
			var problem scenario.Problem
			if errors.As(err, &problem) || !errors.Is(err, host) || !strings.Contains(err.Error(), `node "plc"`) {
				t.Errorf("%s = %v, want the host's error naming the node", name, err)
			}
		}
	}
}

// TestOfOpenPLC checks a program's supported variables, lower case, with
// their direction by area, and an io map read as authored.
func TestOfOpenPLC(t *testing.T) {
	files := map[string]string{"files/p.zip": compiledProgram(t)}
	node := schema.Node{OpenPLC: &schema.OpenPLCSource{Program: "files/p.zip"}}
	got, err := Of(t.Context(), node, readCode(t, files, asIs, node))
	if err != nil {
		t.Fatalf("Of: %v", err)
	}
	want := []Signal{
		{Name: "level", Direction: DirectionInput, Address: "%ID0", Type: "REAL", Source: "files/p.zip"},
		{Name: "inflow", Direction: DirectionOutput, Address: "%QD0", Type: "REAL", Source: "files/p.zip"},
		{Name: "count", Direction: DirectionMemory, Address: "%MD1", Type: "DINT", Source: "files/p.zip"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("program: got %+v, want %+v", got, want)
	}
	node.OpenPLC = &schema.OpenPLCSource{Program: "files/p.zip", IO: map[string]string{"LIT101.level": "%ID0", "cmd": "%QD0:REAL", "spare": "%MW0"}, Inputs: []string{"LIT101.level"}, Outputs: []string{"cmd"}}
	got, err = Of(t.Context(), node, readCode(t, files, asIs, node))
	if err != nil {
		t.Fatalf("Of(authored io map): %v", err)
	}
	want = []Signal{
		{Name: "LIT101.level", Direction: DirectionInput, Address: "%ID0", Source: AuthoredSource},
		{Name: "cmd", Direction: DirectionOutput, Address: "%QD0", Type: "REAL", Source: AuthoredSource},
		{Name: "spare", Direction: DirectionMemory, Address: "%MW0", Source: AuthoredSource},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("authored io map: got %+v, want %+v", got, want)
	}
	if _, err := Of(t.Context(), node, readCode(t, nil, asIs, node)); problemOf(t, err).Code != scenario.CodeOpenPLCProgramUnusable {
		t.Errorf("authored io map without its program: err = %v, want the program's problem", err)
	}
	node.OpenPLC = &schema.OpenPLCSource{IO: map[string]string{"cmd": "%QD0:REAL"}, Outputs: []string{"cmd"}}
	if got, err := Of(t.Context(), node, readCode(t, nil, asIs, node)); err != nil || len(got) != 1 || got[0].Name != "cmd" {
		t.Errorf("authored io map without a program = %+v, %v; want its entry", got, err)
	}
	node.OpenPLC = &schema.OpenPLCSource{}
	if got, err := Of(t.Context(), node, readCode(t, files, asIs, node)); err != nil || got != nil {
		t.Errorf("no program: got %v, %v; want nothing", got, err)
	}
}

// TestOfLeavesOutAFedInput checks an input the node's own binding writes is no signal
// the node takes from the field bus, while one it only serves is.
func TestOfLeavesOutAFedInput(t *testing.T) {
	files := map[string]string{"files/p.zip": compiledProgram(t)}
	for role, want := range map[string][]string{"client": {"inflow", "count"}, "server": {"level", "inflow", "count"}} {
		node := schema.Node{OpenPLC: &schema.OpenPLCSource{Program: "files/p.zip"}, Protocols: []schema.ProtocolBinding{
			{Protocol: "modbus_tcp", Role: role, Signals: map[string]string{"level": "ir:0:input"}},
		}}
		signals, err := Of(t.Context(), node, readCode(t, files, asIs, node))
		if err != nil {
			t.Fatalf("Of: %v", err)
		}
		var got []string
		for _, s := range signals {
			got = append(got, s.Name)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: signals = %q, want %q", role, got, want)
		}
	}
}

// TestResolve checks a whole scenario: lists filled from the code, the
// openplc io map and its field-bus pins, one problem per node whose
// code does not say, and a plant that declares nothing.
func TestResolve(t *testing.T) {
	sc := &schema.Scenario{
		Topology: schema.Topology{
			Nodes: []schema.Node{
				plantNode(nil, nil),
				{Name: "plc", Controller: &schema.Controller{Script: "files/plc.py"}},
				{Name: "nolists", Controller: &schema.Controller{Script: "files/empty.py"}},
				{Name: "broken", Controller: &schema.Controller{Script: "files/broken.py"}},
				{Name: "stale", Plant: &schema.Plant{Script: "files/tank.py", Sensors: []string{"other"}}},
				{Name: "fmu", Plant: &schema.Plant{FMU: "files/bad.fmu"}},
				{Name: "openplc", OpenPLC: &schema.OpenPLCSource{Program: "files/p.zip"}, Protocols: []schema.ProtocolBinding{
					{Protocol: "modbus_tcp", Signals: map[string]string{"count": "hr:0", "ghost": "hr:1"}},
				}},
				{Name: "renamed", OpenPLC: &schema.OpenPLCSource{Program: "files/p.zip", IO: map[string]string{"x": "%ID0"}, Inputs: []string{"x"}}},
				{Name: "web", Runtime: schema.RuntimeImage},
				{Name: "silent", Plant: &schema.Plant{Script: "files/silent.py"}},
				{Name: "gone", OpenPLC: &schema.OpenPLCSource{Program: "files/none.zip", IO: map[string]string{"x": "%ID0"}, Inputs: []string{"x"}}},
			},
		},
	}
	files := map[string]string{
		"files/tank.py":   "SENSORS = ('level',)\nACTUATORS = ('inflow',)\n",
		"files/plc.py":    "INPUTS = ('level',)\nOUTPUTS = ('inflow',)\n",
		"files/empty.py":  "def scan(io, dt):\n    pass\n",
		"files/broken.py": "INPUTS = (f'x',)\nOUTPUTS = ()\n",
		"files/silent.py": "SENSORS = ()\nACTUATORS = ()\n",
		"files/bad.fmu":   "nope",
		"files/p.zip":     compiledProgram(t),
	}
	problems, err := Resolve(t.Context(), sc, readCode(t, files, asIs, sc.Nodes...))
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if p := sc.Nodes[0].Plant; !reflect.DeepEqual(p.Sensors, []string{"level"}) || !reflect.DeepEqual(p.Actuators, []string{"inflow"}) {
		t.Errorf("plant lists = %q / %q", p.Sensors, p.Actuators)
	}
	if p := sc.Nodes[4].Plant; !reflect.DeepEqual(p.Sensors, []string{"level"}) {
		t.Errorf("stale list = %q, want the script's", p.Sensors)
	}
	if c := sc.Nodes[1].Controller; !reflect.DeepEqual(c.Inputs, []string{"level"}) || !reflect.DeepEqual(c.Outputs, []string{"inflow"}) {
		t.Errorf("controller lists = %q / %q", c.Inputs, c.Outputs)
	}
	o := sc.Nodes[6].OpenPLC
	wantIO := map[string]string{"level": "%ID0:REAL", "inflow": "%QD0:REAL", "count": "%MD1:DINT"}
	if !reflect.DeepEqual(o.IO, wantIO) || !reflect.DeepEqual(o.Inputs, []string{"level"}) || !reflect.DeepEqual(o.Outputs, []string{"inflow"}) {
		t.Errorf("openplc = %+v", o)
	}
	if o := sc.Nodes[7].OpenPLC; !reflect.DeepEqual(o.IO, map[string]string{"x": "%ID0"}) || !reflect.DeepEqual(o.Inputs, []string{"x"}) {
		t.Errorf("authored io map changed: %+v", o)
	}
	// What the field bus rules would judge is gone with the code that says it
	if o := sc.Nodes[10].OpenPLC; o.Inputs != nil {
		t.Errorf("inputs of an unread program = %q, want none", o.Inputs)
	}
	var got []string
	for _, p := range problems {
		got = append(got, p.Target.Name+" "+p.Code+" "+p.Section)
		if p.Message == "" || p.Remedy == "" || p.Target.Kind != scenario.TargetNode {
			t.Errorf("problem %+v lacks its texts or target", p)
		}
	}
	want := []string{
		"nolists script_signals_missing general",
		"broken script_signals_missing general",
		"fmu script_signals_missing plant",
		"silent plant_without_io plant",
		"gone openplc_program_unusable general",
		"openplc openplc_variable_unsupported protocols",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("problems:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if !strings.Contains(problems[1].Message, "files/broken.py:1") {
		t.Errorf("parse problem %q does not name the file and line", problems[1].Message)
	}
}
