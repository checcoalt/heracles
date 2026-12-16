package nodesignals

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"slices"

	"heracles/backend/domain/scenario"
	"heracles/backend/schema"
)

// Resolve reads every node's signals from its code and writes them into sc:
// a plant's sensors and actuators, a controller's inputs and outputs, an
// openplc node's io map with its field-bus inputs and outputs (the
// supported %I and %Q variables whose name is a declared signal; every
// supported variable joins the io map, for the protocol bindings). A node
// whose code does not say is left as it was and reported as a problem:
// script_signals_missing, script_signals_conflict, or
// openplc_variable_unsupported for an unsupported or unknown variable a
// declared signal or a binding needs. A host failure (an unreadable file,
// a program that does not compile) is the error.
func Resolve(ctx context.Context, sc *schema.Scenario, src Sources) ([]scenario.Problem, error) {
	declared := make(map[string]bool, len(sc.Signals))
	for _, s := range sc.Signals {
		declared[s.ID] = true
	}
	var problems []scenario.Problem
	for i := range sc.Nodes {
		n := &sc.Nodes[i]
		var (
			found []scenario.Problem
			err   error
		)
		switch {
		case n.Plant != nil || n.Controller != nil:
			found, err = resolveScript(ctx, n, src)
		case n.OpenPLC != nil && len(n.OpenPLC.IO) == 0:
			found, err = resolveOpenPLC(ctx, n, src, declared)
		}
		if err != nil {
			return nil, fmt.Errorf("node %q: %w", n.Name, err)
		}
		problems = append(problems, found...)
	}
	return problems, nil
}

// resolveScript sets a plant's or controller's lists from its code, or
// returns the problem that keeps it from being read.
func resolveScript(ctx context.Context, n *schema.Node, src Sources) ([]scenario.Problem, error) {
	signals, err := Of(ctx, *n, src)
	if problem, ok := codeProblem(n, err); ok {
		return []scenario.Problem{problem}, nil
	}
	if err != nil {
		return nil, err
	}
	var inputs, outputs []string
	for _, s := range signals {
		if s.Direction == DirectionInput {
			inputs = append(inputs, s.Name)
		} else {
			outputs = append(outputs, s.Name)
		}
	}
	if n.Plant != nil {
		p := *n.Plant
		p.Sensors, p.Actuators = outputs, inputs
		n.Plant = &p
		return nil, nil
	}
	c := *n.Controller
	c.Inputs, c.Outputs = inputs, outputs
	n.Controller = &c
	return nil, nil
}

// codeProblem turns an error about the node's code into its problem; ok is
// false for any other error, or none.
func codeProblem(n *schema.Node, err error) (scenario.Problem, bool) {
	section, file := scenario.SectionGeneral, ""
	if n.Plant != nil {
		section, file = scenario.SectionPlant, n.Plant.Script+n.Plant.FMU
	} else if n.Controller != nil {
		file = n.Controller.Script
	}
	var scriptErr *ScriptError
	switch {
	case err == nil:
		return scenario.Problem{}, false
	case errors.Is(err, fs.ErrNotExist):
		return signalProblem(scenario.CodeScriptSignalsMissing, n, section,
			fmt.Sprintf("Node %q: %s does not exist, so its signals cannot be read.", n.Name, file),
			"Add the file under the scenario's files, or point the node at an existing one."), true
	case errors.Is(err, ErrConstantMissing):
		return signalProblem(scenario.CodeScriptSignalsMissing, n, section,
			fmt.Sprintf("Node %q: %s does not declare its signals.", n.Name, file),
			"Declare them in the script as module constants: "+constantsHint(n)+"."), true
	case errors.As(err, &scriptErr):
		return signalProblem(scenario.CodeScriptSignalsMissing, n, section,
			fmt.Sprintf("Node %q: the signals of %s cannot be read: %s.", n.Name, file, err),
			"Assign each constant once, at module level, a tuple or list of string literals: "+constantsHint(n)+"."), true
	case errors.Is(err, ErrNotFMU):
		return signalProblem(scenario.CodeScriptSignalsMissing, n, section,
			fmt.Sprintf("Node %q: the signals of %s cannot be read: %s.", n.Name, file, err),
			"Use an FMI 2.0 or 3.0 FMU with a readable modelDescription.xml."), true
	case errors.Is(err, ErrLegacyConflict):
		return signalProblem(scenario.CodeScriptSignalsConflict, n, section,
			fmt.Sprintf("Node %q: %s.", n.Name, err),
			"Remove the lists from the scenario file: the code is the one source of the node's signals."), true
	}
	return scenario.Problem{}, false
}

// constantsHint names the constants a node's script declares.
func constantsHint(n *schema.Node) string {
	if n.Plant != nil {
		return PlantSensors + " = (...) and " + PlantActuators + " = (...)"
	}
	return ControllerInputs + " = (...) and " + ControllerOutputs + " = (...)"
}

// signalProblem builds a problem on node n, fixed in section.
func signalProblem(code string, n *schema.Node, section, message, remedy string) scenario.Problem {
	return scenario.Problem{
		Code:    code,
		Target:  scenario.ProblemTarget{Kind: scenario.TargetNode, Name: n.Name},
		Section: section,
		Message: message,
		Remedy:  remedy,
	}
}

// resolveOpenPLC derives an openplc node's io map and field-bus lists from
// its program, reporting each needed variable the bridge cannot map.
func resolveOpenPLC(ctx context.Context, n *schema.Node, src Sources, declared map[string]bool) ([]scenario.Problem, error) {
	signals, err := openPLCSignals(ctx, *n.OpenPLC, src)
	if err != nil {
		return nil, err
	}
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
				problems = append(problems, signalProblem(scenario.CodeOpenPLCVariableUnsupported, n, scenario.SectionSignals,
					fmt.Sprintf("Node %q: variable %s at %s cannot be bridged: %s.", n.Name, s.Name, s.Address, s.reason),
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
			problems = append(problems, signalProblem(scenario.CodeOpenPLCVariableUnsupported, n, scenario.SectionProtocols,
				fmt.Sprintf("Node %q: a binding maps %q, which is not a located variable of the program.", n.Name, name),
				"Map a located variable of the program (its name in lower case), or declare it in the program."))
		}
	}
	if len(o.IO) == 0 {
		o.IO = nil
	}
	n.OpenPLC = &o
	return problems, nil
}
