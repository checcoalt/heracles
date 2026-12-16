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

// fakeSources serves files and OpenPLC variables from memory.
type fakeSources struct {
	files   map[string]string
	vars    map[string][]openplc.Variable
	varsErr error
	readErr error
}

// ReadFile returns the file at rel, or fs.ErrNotExist.
func (f fakeSources) ReadFile(_ context.Context, rel string) ([]byte, error) {
	if f.readErr != nil {
		return nil, f.readErr
	}
	data, ok := f.files[rel]
	if !ok {
		return nil, fmt.Errorf("read %s: %w", rel, fs.ErrNotExist)
	}
	return []byte(data), nil
}

// OpenPLCVariables returns the variables of the program at rel.
func (f fakeSources) OpenPLCVariables(_ context.Context, rel string) ([]openplc.Variable, error) {
	if f.varsErr != nil {
		return nil, f.varsErr
	}
	return f.vars[rel], nil
}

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

// TestFMUVariables checks the inputs and outputs of FMI 2.0 and 3.0
// descriptions, typed, in order, other causalities left out.
func TestFMUVariables(t *testing.T) {
	cases := map[string]struct {
		desc string
		want []FMUVariable
	}{
		"fmi 2.0": {fmi2, []FMUVariable{{"inflow", true, "Real"}, {"tank.level", false, "Real"}, {"on", false, "Boolean"}}},
		"fmi 3.0": {fmi3, []FMUVariable{{"level", false, "Float64"}, {"inflow", true, "Float64"}}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := FMUVariables([]byte(zipOf(t, map[string]string{"modelDescription.xml": tc.desc})), 1<<20)
			if err != nil {
				t.Fatalf("FMUVariables: %v", err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

// TestFMUVariablesRefuses checks every unreadable FMU is ErrNotFMU.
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
		{"fmi 1.0", zipOf(t, map[string]string{"modelDescription.xml": `<fmiModelDescription fmiVersion="1.0"/>`}), 1 << 20},
		{"external entity", zipOf(t, map[string]string{"modelDescription.xml": entity}), 1 << 20},
		{"output without a name", zipOf(t, map[string]string{"modelDescription.xml": `<fmiModelDescription fmiVersion="2.0"><ModelVariables><ScalarVariable causality="output"/></ModelVariables></fmiModelDescription>`}), 1 << 20},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := FMUVariables([]byte(tc.data), tc.max); !errors.Is(err, ErrNotFMU) {
				t.Fatalf("err = %v, want ErrNotFMU", err)
			}
		})
	}
}

// plantNode returns a script plant node with optional legacy lists.
func plantNode(sensors, actuators []string) schema.Node {
	return schema.Node{Name: "tank", Runtime: schema.RuntimePlant, Plant: &schema.Plant{Script: "files/tank.py", Sensors: sensors, Actuators: actuators}}
}

// TestOfScriptPlant checks a script plant's constants, sensors first, and
// the legacy rules: lists alone stand in for missing constants, equal lists
// pass, different lists conflict.
func TestOfScriptPlant(t *testing.T) {
	declared := "SENSORS = ('level',)\nACTUATORS = ('inflow',)\n"
	want := []Signal{{Name: "level", Direction: DirectionOutput, Source: "files/tank.py"}, {Name: "inflow", Direction: DirectionInput, Source: "files/tank.py"}}
	legacy := []Signal{{Name: "level", Direction: DirectionOutput, Source: LegacySource}, {Name: "inflow", Direction: DirectionInput, Source: LegacySource}}
	cases := []struct {
		name, script    string
		sensors, actors []string
		want            []Signal
		err             error
	}{
		{"constants", declared, nil, nil, want, nil},
		{"constants equal to the legacy lists", declared, []string{"level"}, []string{"inflow"}, want, nil},
		{"legacy lists alone", "x = 1\n", []string{"level"}, []string{"inflow"}, legacy, nil},
		{"legacy lists differ", declared, []string{"level", "temp"}, []string{"inflow"}, nil, ErrLegacyConflict},
		{"no constants, no lists", "x = 1\n", nil, nil, nil, ErrConstantMissing},
		{"one constant and lists", "SENSORS = ('level',)\n", []string{"level"}, []string{"inflow"}, nil, ErrConstantMissing},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := fakeSources{files: map[string]string{"files/tank.py": tc.script}}
			got, err := Of(context.Background(), plantNode(tc.sensors, tc.actors), src)
			if !errors.Is(err, tc.err) {
				t.Fatalf("err = %v, want %v", err, tc.err)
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
	src := fakeSources{files: map[string]string{
		"files/plc.py":   "INPUTS = ['level']\nOUTPUTS = ('inflow', 'alarm')\n",
		"files/tank.fmu": zipOf(t, map[string]string{"modelDescription.xml": fmi3}),
	}}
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
			{Name: "level", Direction: DirectionOutput, Type: "Float64", Source: "files/tank.fmu"},
			{Name: "inflow", Direction: DirectionInput, Type: "Float64", Source: "files/tank.fmu"},
		}},
		{"device plant", schema.Node{Plant: &schema.Plant{Device: "mcu", Sensors: []string{"level"}, Actuators: []string{"pump"}}}, []Signal{
			{Name: "level", Direction: DirectionOutput, Source: LegacySource},
			{Name: "pump", Direction: DirectionInput, Source: LegacySource},
		}},
		{"image node", schema.Node{Runtime: schema.RuntimeImage}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Of(context.Background(), tc.node, src)
			if err != nil {
				t.Fatalf("Of: %v", err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

// TestOfFMUErrors checks an FMU plant's legacy conflict, an unreadable FMU
// and a missing file.
func TestOfFMUErrors(t *testing.T) {
	src := fakeSources{files: map[string]string{
		"files/tank.fmu": zipOf(t, map[string]string{"modelDescription.xml": fmi3}),
		"files/bad.fmu":  "not a zip",
	}}
	cases := map[string]struct {
		plant schema.Plant
		err   error
	}{
		"legacy conflict": {schema.Plant{FMU: "files/tank.fmu", Sensors: []string{"other"}}, ErrLegacyConflict},
		"not an fmu":      {schema.Plant{FMU: "files/bad.fmu"}, ErrNotFMU},
		"missing file":    {schema.Plant{FMU: "files/none.fmu"}, fs.ErrNotExist},
		"missing script":  {schema.Plant{Script: "files/none.py"}, fs.ErrNotExist},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			p := tc.plant
			if _, err := Of(context.Background(), schema.Node{Plant: &p}, src); !errors.Is(err, tc.err) {
				t.Fatalf("err = %v, want %v", err, tc.err)
			}
		})
	}
}

// plcVars are a program's variables: two supported I/O points, a memory
// word, and an unsupported input.
var plcVars = []openplc.Variable{
	{Name: "LEVEL", Address: "%ID0", Type: "REAL"},
	{Name: "INFLOW", Address: "%QD0", Type: "REAL"},
	{Name: "COUNT", Address: "%MD1", Type: "DINT"},
	{Name: "RAW", Address: "%IB2", Type: "", Reason: "the program does not state the variable's type"},
}

// TestOfOpenPLC checks a program's supported variables, lower case, with
// their direction by area, and a legacy io map read as authored.
func TestOfOpenPLC(t *testing.T) {
	src := fakeSources{vars: map[string][]openplc.Variable{"files/p.zip": plcVars}}
	got, err := Of(context.Background(), schema.Node{OpenPLC: &schema.OpenPLCSource{Program: "files/p.zip"}}, src)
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
	legacy := schema.OpenPLCSource{Program: "files/p.zip", IO: map[string]string{"LIT101.level": "%ID0", "cmd": "%QD0:REAL", "spare": "%MW0"}, Inputs: []string{"LIT101.level"}, Outputs: []string{"cmd"}}
	got, err = Of(context.Background(), schema.Node{OpenPLC: &legacy}, fakeSources{varsErr: errors.New("never compiled")})
	if err != nil {
		t.Fatalf("Of(legacy): %v", err)
	}
	want = []Signal{
		{Name: "LIT101.level", Direction: DirectionInput, Address: "%ID0", Source: LegacySource},
		{Name: "cmd", Direction: DirectionOutput, Address: "%QD0", Type: "REAL", Source: LegacySource},
		{Name: "spare", Direction: DirectionMemory, Address: "%MW0", Source: LegacySource},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("legacy: got %+v, want %+v", got, want)
	}
	if got, err := Of(context.Background(), schema.Node{OpenPLC: &schema.OpenPLCSource{}}, src); err != nil || got != nil {
		t.Errorf("no program: got %v, %v; want nothing", got, err)
	}
	if _, err := Of(context.Background(), schema.Node{OpenPLC: &schema.OpenPLCSource{Program: "files/p.zip"}}, fakeSources{varsErr: openplc.ErrNotProgram}); !errors.Is(err, openplc.ErrNotProgram) {
		t.Errorf("broken program: err = %v, want ErrNotProgram", err)
	}
}

// TestResolve checks a whole scenario: lists filled from the code, the
// openplc io map and its declared field-bus pins, and one problem per node
// whose code does not say.
func TestResolve(t *testing.T) {
	sc := &schema.Scenario{
		Signals: []schema.Signal{{ID: "level"}, {ID: "inflow"}, {ID: "raw"}},
		Nodes: []schema.Node{
			plantNode(nil, nil),
			{Name: "plc", Controller: &schema.Controller{Script: "files/plc.py"}},
			{Name: "nolists", Controller: &schema.Controller{Script: "files/empty.py"}},
			{Name: "broken", Controller: &schema.Controller{Script: "files/broken.py"}},
			{Name: "drift", Plant: &schema.Plant{Script: "files/tank.py", Sensors: []string{"other"}}},
			{Name: "fmu", Plant: &schema.Plant{FMU: "files/bad.fmu"}},
			{Name: "openplc", OpenPLC: &schema.OpenPLCSource{Program: "files/p.zip"}, Protocols: []schema.ProtocolBinding{
				{Protocol: "modbus_tcp", Signals: map[string]string{"count": "hr:0", "ghost": "hr:1"}},
			}},
			{Name: "legacy", OpenPLC: &schema.OpenPLCSource{IO: map[string]string{"x": "%ID0"}, Inputs: []string{"x"}}},
			{Name: "web", Runtime: schema.RuntimeImage},
		},
	}
	src := fakeSources{
		files: map[string]string{
			"files/tank.py":   "SENSORS = ('level',)\nACTUATORS = ('inflow',)\n",
			"files/plc.py":    "INPUTS = ('level',)\nOUTPUTS = ('inflow',)\n",
			"files/empty.py":  "def scan(io, dt):\n    pass\n",
			"files/broken.py": "INPUTS = (f'x',)\nOUTPUTS = ()\n",
			"files/bad.fmu":   "nope",
		},
		vars: map[string][]openplc.Variable{"files/p.zip": plcVars},
	}
	problems, err := Resolve(context.Background(), sc, src)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if p := sc.Nodes[0].Plant; !reflect.DeepEqual(p.Sensors, []string{"level"}) || !reflect.DeepEqual(p.Actuators, []string{"inflow"}) {
		t.Errorf("plant lists = %q / %q", p.Sensors, p.Actuators)
	}
	if c := sc.Nodes[1].Controller; !reflect.DeepEqual(c.Inputs, []string{"level"}) || !reflect.DeepEqual(c.Outputs, []string{"inflow"}) {
		t.Errorf("controller lists = %q / %q", c.Inputs, c.Outputs)
	}
	o := sc.Nodes[6].OpenPLC
	wantIO := map[string]string{"level": "%ID0:REAL", "inflow": "%QD0:REAL", "count": "%MD1:DINT"}
	if !reflect.DeepEqual(o.IO, wantIO) || !reflect.DeepEqual(o.Inputs, []string{"level"}) || !reflect.DeepEqual(o.Outputs, []string{"inflow"}) {
		t.Errorf("openplc = %+v", o)
	}
	if l := sc.Nodes[7].OpenPLC; !reflect.DeepEqual(l.IO, map[string]string{"x": "%ID0"}) {
		t.Errorf("legacy io map changed: %+v", l)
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
		"drift script_signals_conflict plant",
		"fmu script_signals_missing plant",
		"openplc openplc_variable_unsupported signals",
		"openplc openplc_variable_unsupported protocols",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("problems:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if !strings.Contains(problems[1].Message, "files/broken.py:1") {
		t.Errorf("parse problem %q does not name the file and line", problems[1].Message)
	}
}

// TestResolveMissingFileAndHostError checks a missing script is the node's
// problem, while a file the host cannot read fails the whole resolve,
// naming the node.
func TestResolveMissingFileAndHostError(t *testing.T) {
	sc := &schema.Scenario{Nodes: []schema.Node{plantNode(nil, nil)}}
	problems, err := Resolve(context.Background(), sc, fakeSources{})
	if err != nil || len(problems) != 1 || problems[0].Code != scenario.CodeScriptSignalsMissing || !strings.Contains(problems[0].Message, "does not exist") {
		t.Fatalf("Resolve(missing script) = %+v, %v; want one script_signals_missing problem", problems, err)
	}
	problems, err = Resolve(context.Background(), sc, fakeSources{files: map[string]string{"files/tank.py": "x = 1\n"}})
	if err != nil || len(problems) != 1 || problems[0].Section != scenario.SectionPlant || !strings.Contains(problems[0].Remedy, "SENSORS = (...)") {
		t.Fatalf("Resolve(plant without constants) = %+v, %v; want the plant's constants named", problems, err)
	}
	denied := errors.New("permission denied")
	_, err = Resolve(context.Background(), sc, fakeSources{readErr: denied})
	if !errors.Is(err, denied) || !strings.Contains(err.Error(), `node "tank"`) {
		t.Fatalf("err = %v, want the read error naming the node", err)
	}
	sc = &schema.Scenario{Nodes: []schema.Node{{Name: "p", OpenPLC: &schema.OpenPLCSource{Program: "x.zip"}}}}
	if _, err := Resolve(context.Background(), sc, fakeSources{varsErr: openplc.ErrNotProgram}); !errors.Is(err, openplc.ErrNotProgram) {
		t.Fatalf("err = %v, want ErrNotProgram", err)
	}
}
