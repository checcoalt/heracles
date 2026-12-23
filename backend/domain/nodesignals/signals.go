package nodesignals

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"heracles/backend/domain/openplc"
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

// Sources reads what a node's signals are declared in, under the
// scenario's src/ directory.
type Sources interface {
	// ReadFile returns the file at rel, relative to src/, size-capped.
	ReadFile(ctx context.Context, rel string) ([]byte, error)
	// OpenPLCVariables lists the located variables of the OpenPLC program
	// archive at rel, compiling an Editor project first.
	OpenPLCVariables(ctx context.Context, rel string) ([]openplc.Variable, error)
}

// Of returns the signals node's code declares, in declaration order: a
// script plant's SENSORS and ACTUATORS, an FMU plant's output and input
// variables, a device plant's authored lists, a controller's INPUTS and
// OUTPUTS, an openplc node's supported program variables (or its authored io
// map). Lists a scenario file still holds for a script or an FMU are ignored.
// Read failures pass through: ErrConstantMissing,
// *ScriptError and ErrNotFMU describe the node's code, anything else the
// host.
func Of(ctx context.Context, node schema.Node, src Sources) ([]Signal, error) {
	switch {
	case node.Plant != nil:
		return plantSignals(ctx, *node.Plant, src)
	case node.Controller != nil:
		c := node.Controller
		return scriptSignals(ctx, src, c.Script, ControllerInputs, ControllerOutputs)
	case node.OpenPLC != nil:
		all, err := openPLCSignals(ctx, *node.OpenPLC, src)
		if err != nil {
			return nil, err
		}
		var out []Signal
		for _, v := range all {
			if v.reason == "" {
				out = append(out, v.Signal)
			}
		}
		return out, nil
	}
	return nil, nil
}

// plantSignals returns a plant's sensors (outputs) then actuators (inputs).
func plantSignals(ctx context.Context, p schema.Plant, src Sources) ([]Signal, error) {
	switch {
	case p.Script != "":
		return scriptSignals(ctx, src, p.Script, PlantActuators, PlantSensors)
	case p.FMU != "":
		data, err := src.ReadFile(ctx, p.FMU)
		if err != nil {
			return nil, err
		}
		vars, err := FMUVariables(data, maxDescriptionBytes)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", p.FMU, err)
		}
		var inputs, outputs []Signal
		for _, v := range vars {
			s := Signal{Name: v.Name, Type: v.Type, Source: p.FMU, Direction: DirectionOutput}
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
	return authoredSignals(p.Actuators, p.Sensors), nil
}

// maxDescriptionBytes caps an FMU's model description once decompressed,
// as node-runner does.
const maxDescriptionBytes = 64 << 20

// scriptSignals reads a script's input and output constants; the outputs come
// first, as a plant lists its sensors first.
func scriptSignals(ctx context.Context, src Sources, script, inName, outName string) ([]Signal, error) {
	data, err := src.ReadFile(ctx, script)
	if err != nil {
		return nil, err
	}
	consts, err := ScriptConstants(data, script, inName, outName)
	if err != nil {
		return nil, err
	}
	out := make([]Signal, 0, len(consts[inName])+len(consts[outName]))
	for _, n := range consts[outName] {
		out = append(out, Signal{Name: n, Direction: DirectionOutput, Source: script})
	}
	for _, n := range consts[inName] {
		out = append(out, Signal{Name: n, Direction: DirectionInput, Source: script})
	}
	return out, nil
}

// authoredSignals returns authored lists as signals, outputs first.
func authoredSignals(inputs, outputs []string) []Signal {
	out := make([]Signal, 0, len(inputs)+len(outputs))
	for _, n := range outputs {
		out = append(out, Signal{Name: n, Direction: DirectionOutput, Source: AuthoredSource})
	}
	for _, n := range inputs {
		out = append(out, Signal{Name: n, Direction: DirectionInput, Source: AuthoredSource})
	}
	return out
}

// plcSignal is an OpenPLC signal with why the bridge cannot map it, empty
// when it can.
type plcSignal struct {
	Signal
	reason string
}

// openPLCSignals returns an openplc node's signals: its io map as
// authored when it has one, otherwise every located variable of its
// program, supported or not.
func openPLCSignals(ctx context.Context, o schema.OpenPLCSource, src Sources) ([]plcSignal, error) {
	if len(o.IO) > 0 {
		return authoredIOSignals(o), nil
	}
	if o.Program == "" {
		return nil, nil
	}
	vars, err := src.OpenPLCVariables(ctx, o.Program)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", o.Program, err)
	}
	out := make([]plcSignal, len(vars))
	for i, v := range vars {
		out[i] = plcSignal{Signal: Signal{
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
func authoredIOSignals(o schema.OpenPLCSource) []plcSignal {
	keys := make([]string, 0, len(o.IO))
	for k := range o.IO {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	out := make([]plcSignal, 0, len(keys))
	for _, name := range keys {
		address, typ, _ := strings.Cut(o.IO[name], ":")
		dir := DirectionMemory
		switch {
		case slices.Contains(o.Inputs, name):
			dir = DirectionInput
		case slices.Contains(o.Outputs, name):
			dir = DirectionOutput
		}
		out = append(out, plcSignal{Signal: Signal{Name: name, Direction: dir, Address: address, Type: typ, Source: AuthoredSource}})
	}
	return out
}
