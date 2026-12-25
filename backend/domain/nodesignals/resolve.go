package nodesignals

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"slices"

	"heracles/backend/domain/openplc"
	"heracles/backend/domain/scenario"
	"heracles/backend/schema"
)

// Resolve reads every node's signals from its code and writes them into sc:
// a plant's sensors and actuators, a controller's inputs and outputs, an
// openplc node's io map with its field-bus inputs and outputs (the
// supported %I and %Q variables whose name is a declared signal; every
// supported variable joins the io map, for the protocol bindings). An authored
// io map stays as it is, its program still read. A node whose code does not
// say is left with no field-bus signal and reported as a problem
// (script_signals_missing or openplc_program_unusable), so no other rule
// judges what it does not know. A plant that declares no signal is
// plant_without_io, and an unsupported or unknown variable a declared signal
// or a binding needs openplc_variable_unsupported. A host failure is the error.
func Resolve(ctx context.Context, sc *schema.Scenario, code Code) ([]scenario.Problem, error) {
	declared := make(map[string]bool, len(sc.Signals))
	for _, s := range sc.Signals {
		declared[s.ID] = true
	}
	var problems []scenario.Problem
	for i := range sc.Nodes {
		n := &sc.Nodes[i]
		signals, err := codeSignals(ctx, *n, code)
		var problem scenario.Problem
		switch {
		case errors.As(err, &problem):
			setFieldBus(n, nil, nil)
			problems = append(problems, problem)
		case err != nil:
			return nil, err
		case n.OpenPLC != nil && len(n.OpenPLC.IO) == 0:
			problems = append(problems, resolveOpenPLC(n, signals, declared)...)
		case n.Plant != nil || n.Controller != nil:
			setFieldBus(n, namesOf(signals, DirectionInput), namesOf(signals, DirectionOutput))
			if n.Plant != nil && len(signals) == 0 {
				problems = append(problems, signalProblem(scenario.CodePlantWithoutIO, *n, scenario.SectionPlant,
					"the plant has no sensor and no actuator.", "Give the plant at least one sensor or actuator."))
			}
		}
	}
	return problems, nil
}

// namesOf returns the names of the signals of direction d, in order.
func namesOf(signals []codeSignal, d Direction) []string {
	var out []string
	for _, s := range signals {
		if s.Direction == d {
			out = append(out, s.Name)
		}
	}
	return out
}

// setFieldBus writes the signals node reads from and writes to the field bus
// into a copy of its runtime block, which the loaded scenario may share.
func setFieldBus(n *schema.Node, inputs, outputs []string) {
	switch {
	case n.Plant != nil:
		p := *n.Plant
		p.Sensors, p.Actuators = outputs, inputs
		n.Plant = &p
	case n.Controller != nil:
		c := *n.Controller
		c.Inputs, c.Outputs = inputs, outputs
		n.Controller = &c
	case n.OpenPLC != nil:
		o := *n.OpenPLC
		o.Inputs, o.Outputs = inputs, outputs
		n.OpenPLC = &o
	}
}

// codeProblem turns an error about the code of n into its problem; ok is
// false for an error of the host.
func codeProblem(n schema.Node, err error) (scenario.Problem, bool) {
	code, section, file := scenario.CodeScriptSignalsMissing, scenario.SectionGeneral, codePath(n)
	switch {
	case n.Plant != nil:
		section = scenario.SectionPlant
	case n.OpenPLC != nil:
		code = scenario.CodeOpenPLCProgramUnusable
	}
	var (
		scriptErr       *ScriptError
		message, remedy string
	)
	// The file first: a missing Docker socket is a missing file too
	switch {
	case errors.Is(err, errFile) && errors.Is(err, fs.ErrNotExist):
		message = file + " does not exist, so its signals cannot be read."
		remedy = "Add the file under the scenario's files, or point the node at an existing one."
	case errors.Is(err, errFile):
		message = fmt.Sprintf("%s %s.", file, err)
		remedy = "Replace the file, or point the node at another one."
	case errors.Is(err, ErrConstantMissing):
		message = file + " does not declare its signals."
		remedy = "Declare them in the script as module constants: " + constantsHint(n) + "."
	case errors.As(err, &scriptErr):
		message = fmt.Sprintf("the signals of %s cannot be read: %s.", file, err)
		remedy = "Assign each constant once, at module level, a tuple or list of string literals: " + constantsHint(n) + "."
	case errors.Is(err, ErrNotFMU):
		message = fmt.Sprintf("the signals of %s cannot be read: %s.", file, err)
		remedy = "Use an FMI 2.0 or 3.0 FMU with a readable modelDescription.xml."
	case errors.Is(err, openplc.ErrNotProgram):
		message = fmt.Sprintf("%s cannot run: %s.", file, err)
		remedy = "Use an OpenPLC Editor v4.3 project, or the program it compiled."
	case errors.Is(err, openplc.ErrCompile):
		message = fmt.Sprintf("%s: %s", file, err)
		remedy = "Fix the project in the OpenPLC Editor, then replace the file."
	default:
		return scenario.Problem{}, false
	}
	return signalProblem(code, n, section, message, remedy), true
}

// constantsHint names the constants a node's script declares.
func constantsHint(n schema.Node) string {
	if n.Plant != nil {
		return PlantSensors + " = (...) and " + PlantActuators + " = (...)"
	}
	return ControllerInputs + " = (...) and " + ControllerOutputs + " = (...)"
}

// signalProblem builds a problem on node n, fixed in section; message follows
// the node's name.
func signalProblem(code string, n schema.Node, section, message, remedy string) scenario.Problem {
	return scenario.Problem{
		Code:    code,
		Target:  scenario.ProblemTarget{Kind: scenario.TargetNode, Name: n.Name},
		Section: section,
		Message: fmt.Sprintf("Node %q: %s", n.Name, message),
		Remedy:  remedy,
	}
}

// resolveOpenPLC derives an openplc node's io map and field-bus lists from the
// variables of its program, returning a problem for each needed one the bridge
// cannot map.
func resolveOpenPLC(n *schema.Node, signals []codeSignal, declared map[string]bool) []scenario.Problem {
	bound := map[string]bool{}
	for _, b := range n.Protocols {
		for name := range b.Signals {
			bound[name] = true
		}
	}
	o := *n.OpenPLC
	o.IO, o.Inputs, o.Outputs = map[string]string{}, nil, nil
	var problems []scenario.Problem
	known := map[string]bool{}
	for _, s := range signals {
		known[s.Name] = true
		needed := declared[s.Name] || bound[s.Name]
		if s.reason != "" {
			if needed {
				problems = append(problems, signalProblem(scenario.CodeOpenPLCVariableUnsupported, *n, scenario.SectionSignals,
					fmt.Sprintf("variable %s at %s cannot be bridged: %s.", s.Name, s.Address, s.reason),
					"Declare it in the program with a type the bridge maps at that address, or stop using it."))
			}
			continue
		}
		o.IO[s.Name] = s.Address + ":" + s.Type
		switch {
		case !declared[s.Name]:
		case s.Direction == DirectionInput:
			o.Inputs = append(o.Inputs, s.Name)
		case s.Direction == DirectionOutput:
			o.Outputs = append(o.Outputs, s.Name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(bound)) {
		if !known[name] {
			problems = append(problems, signalProblem(scenario.CodeOpenPLCVariableUnsupported, *n, scenario.SectionProtocols,
				fmt.Sprintf("a binding maps %q, which is not a located variable of the program.", name),
				"Map a located variable of the program (its name in lower case), or declare it in the program."))
		}
	}
	if len(o.IO) == 0 {
		o.IO = nil
	}
	n.OpenPLC = &o
	return problems
}
