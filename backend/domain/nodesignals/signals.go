package nodesignals

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"heracles/backend/domain/openplc"
	"heracles/backend/domain/scenario"
	"heracles/backend/schema"
)

// The module constants a script declares its signals with.
const (
	PlantSensors      = "SENSORS"
	PlantActuators    = "ACTUATORS"
	ControllerInputs  = "INPUTS"
	ControllerOutputs = "OUTPUTS"
)

// AuthoredSource is the Source of a signal authored in the scenario file
// rather than read from the node's code.
const AuthoredSource = "scenario.yaml"

// Direction is which way a signal flows, seen from its node.
type Direction int

const (
	// DirectionUnspecified is the zero value; no signal has it.
	DirectionUnspecified Direction = iota
	// DirectionInput is read from the field bus: a plant's actuator, a
	// controller's input, an OpenPLC %I variable.
	DirectionInput
	// DirectionOutput is published on the field bus: a plant's sensor, a
	// controller's output, an OpenPLC %Q variable.
	DirectionOutput
	// DirectionMemory is an OpenPLC %M variable: protocol bindings reach
	// it, the field bus does not.
	DirectionMemory
)

// Signal is one signal a node's code declares: its name, its direction,
// for an OpenPLC variable its address, its type when the code states one
// (IEC for OpenPLC, FMI for an FMU), and the src-relative file it was read
// from (AuthoredSource for a list in the scenario file).
type Signal struct {
	Name      string
	Direction Direction
	Address   string
	Type      string
	Source    string
}

// Of returns the signals node's code declares, in declaration order: a
// script plant's SENSORS and ACTUATORS, an FMU plant's output and input
// variables, a device plant's authored lists, a controller's INPUTS and
// OUTPUTS, an openplc node's supported program variables (or its authored io
// map). An input the node's own binding writes is left out: the node does not take
// it from the field bus.
// An error the node's code is at fault for is the scenario.Problem that says
// so; any other is the host's.
func Of(ctx context.Context, node schema.Node, code Code) ([]Signal, error) {
	all, err := codeSignals(ctx, node, code)
	if err != nil {
		return nil, err
	}
	fed := scenario.ProtocolFed(node)
	var out []Signal
	for _, s := range all {
		if s.reason == "" && (s.Direction != DirectionInput || fed[s.Name] == "") {
			out = append(out, s.Signal)
		}
	}
	return out, nil
}

// codeSignals returns what Of does, with the variables of an OpenPLC program
// the bridge cannot map.
func codeSignals(ctx context.Context, node schema.Node, code Code) (signals []codeSignal, err error) {
	switch {
	case node.Plant != nil:
		signals, err = plantSignals(*node.Plant, code)
	case node.Controller != nil:
		signals, err = scriptSignals(code, node.Controller.Script, ControllerInputs, ControllerOutputs)
	case node.OpenPLC != nil:
		signals, err = openPLCSignals(ctx, *node.OpenPLC, code)
	}
	if err == nil {
		return signals, nil
	}
	if problem, ok := codeProblem(node, err); ok {
		return nil, problem
	}
	return nil, fmt.Errorf("node %q: %w", node.Name, err)
}

// plantSignals returns a plant's sensors (outputs) then actuators (inputs).
func plantSignals(p schema.Plant, code Code) ([]codeSignal, error) {
	switch {
	case p.Script != "":
		return scriptSignals(code, p.Script, PlantActuators, PlantSensors)
	case p.FMU != "":
		file := code.files[p.FMU]
		if file.err != nil {
			return nil, file.err
		}
		vars, err := FMUVariables(file.data, maxDescriptionBytes)
		if err != nil {
			return nil, err
		}
		var inputs, outputs []codeSignal
		for _, v := range vars {
			s := codeSignal{Signal: Signal{Name: v.Name, Type: v.Type, Source: p.FMU, Direction: DirectionOutput}}
			if v.Input {
				s.Direction = DirectionInput
				inputs = append(inputs, s)
			} else {
				outputs = append(outputs, s)
			}
		}
		return slices.Concat(outputs, inputs), nil
	}
	// A real device's signals live in its firmware, so they stay authored
	return listedSignals(p.Actuators, p.Sensors, AuthoredSource), nil
}

// maxDescriptionBytes caps an FMU's model description once decompressed,
// as node-runner does.
const maxDescriptionBytes = 64 << 20

// scriptSignals reads a script's input and output constants.
func scriptSignals(code Code, script, inName, outName string) ([]codeSignal, error) {
	file := code.files[script]
	if file.err != nil {
		return nil, file.err
	}
	consts, err := ScriptConstants(file.data, script, inName, outName)
	if err != nil {
		return nil, err
	}
	return listedSignals(consts[inName], consts[outName], script), nil
}

// listedSignals returns the names of two lists as signals read from source, the
// outputs first, as a plant lists its sensors first.
func listedSignals(inputs, outputs []string, source string) []codeSignal {
	out := make([]codeSignal, 0, len(inputs)+len(outputs))
	for _, n := range outputs {
		out = append(out, codeSignal{Signal: Signal{Name: n, Direction: DirectionOutput, Source: source}})
	}
	for _, n := range inputs {
		out = append(out, codeSignal{Signal: Signal{Name: n, Direction: DirectionInput, Source: source}})
	}
	return out
}

// codeSignal is a signal with why the bridge cannot map it, for an OpenPLC
// variable; empty when it can.
type codeSignal struct {
	Signal
	reason string
}

// openPLCSignals returns the located variables of an openplc node's program,
// supported or not, none without a program, or its io map as authored when it
// has one. The program is read either way, so one that cannot run is found.
func openPLCSignals(ctx context.Context, o schema.OpenPLCSource, code Code) ([]codeSignal, error) {
	var vars []openplc.Variable
	if o.Program != "" {
		var err error
		if vars, err = code.openPLCVariables(ctx, o.Program); err != nil {
			return nil, err
		}
	}
	if len(o.IO) > 0 {
		return authoredIOSignals(o), nil
	}
	out := make([]codeSignal, len(vars))
	for i, v := range vars {
		out[i] = codeSignal{Signal: Signal{
			Name:      PLCSignalName(v.Name),
			Direction: areaDirection(v.Address),
			Address:   v.Address,
			Type:      v.Type,
			Source:    o.Program,
		}, reason: v.Reason}
	}
	return out, nil
}

// PLCSignalName is the signal name of an OpenPLC variable: its name in
// lower case. IEC 61131-3 identifiers ignore case and the compiler records
// them in upper case, so `level AT %ID0` in the program is signal "level".
func PLCSignalName(variable string) string {
	return strings.ToLower(variable)
}

// areaDirection returns the direction of a located address by its area.
func areaDirection(address string) Direction {
	switch {
	case strings.HasPrefix(address, "%I"):
		return DirectionInput
	case strings.HasPrefix(address, "%Q"):
		return DirectionOutput
	}
	return DirectionMemory
}

// authoredIOSignals returns an io map's entries in name order: the
// direction its inputs and outputs lists give, memory for an entry in
// neither, the address and type split from the authored value.
func authoredIOSignals(o schema.OpenPLCSource) []codeSignal {
	keys := slices.Sorted(maps.Keys(o.IO))
	out := make([]codeSignal, 0, len(keys))
	for _, name := range keys {
		address, typ, _ := strings.Cut(o.IO[name], ":")
		dir := DirectionMemory
		switch {
		case slices.Contains(o.Inputs, name):
			dir = DirectionInput
		case slices.Contains(o.Outputs, name):
			dir = DirectionOutput
		}
		out = append(out, codeSignal{Signal: Signal{Name: name, Direction: dir, Address: address, Type: typ, Source: AuthoredSource}})
	}
	return out
}
