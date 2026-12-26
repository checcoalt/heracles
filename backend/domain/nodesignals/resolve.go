package nodesignals

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strings"

	"heracles/backend/domain/openplc"
	"heracles/backend/domain/scenario"
	"heracles/backend/schema"
)

// Resolve reads every node's signals from its code and writes the field-bus ones
// into sc: a plant's sensors and actuators, a controller's inputs and outputs, and
// the inputs and outputs of an openplc node, those of its variables another node
// names (busSignals). An openplc node's io map takes every supported variable, for
// the protocol bindings; an authored one stays as it is, its program still read.
//
// The problems it returns are the nodes whose code does not say, each left with no
// field-bus signal (script_signals_missing or openplc_program_unusable), a plant
// that declares no signal (plant_without_io), an unsupported or unknown variable
// the bus or a binding needs (openplc_variable_unsupported), a name the bus cannot
// carry (signal_name_invalid) and, once every node's code says, each signal a node reads and none writes (signal_unwritten). A host
// failure is the error.
func Resolve(ctx context.Context, sc *schema.Scenario, code Code) ([]scenario.Problem, error) {
	var problems []scenario.Problem
	unread := false
	programs := map[int][]codeSignal{} // by node index
	for i := range sc.Nodes {
		n := &sc.Nodes[i]
		signals, err := codeSignals(ctx, *n, code)
		var problem scenario.Problem
		switch {
		case errors.As(err, &problem):
			setFieldBus(n, nil, nil)
			problems = append(problems, problem)
			unread = true
		case err != nil:
			return nil, err
		case n.OpenPLC != nil && len(n.OpenPLC.IO) == 0:
			programs[i] = signals
		case n.Plant != nil || n.Controller != nil:
			setFieldBus(n, namesOf(signals, DirectionInput), namesOf(signals, DirectionOutput))
			if n.Plant != nil && len(signals) == 0 {
				problems = append(problems, signalProblem(scenario.CodePlantWithoutIO, *n, scenario.SectionPlant,
					"the plant has no sensor and no actuator.", "Give the plant at least one sensor or actuator."))
			}
		}
	}
	// The programs last: what they put on the bus depends on every other node
	bus := busSignals(sc.Nodes, programs)
	for _, i := range slices.Sorted(maps.Keys(programs)) {
		problems = append(problems, resolveOpenPLC(&sc.Nodes[i], programs[i], bus)...)
	}
	problems = append(problems, nameProblems(sc.Nodes)...)
	if unread {
		return problems, nil
	}
	return append(problems, unwrittenProblems(sc.Nodes, programs)...), nil
}

// busSignals returns the names on the field bus: those the plants, the controllers
// and the authored io maps in nodes declare, and those one of programs writes and
// the program of another node reads.
func busSignals(nodes []schema.Node, programs map[int][]codeSignal) map[string]bool {
	bus := map[string]bool{}
	for _, n := range nodes {
		for _, name := range slices.Concat(n.ReadSignals(), n.WrittenSignals()) {
			bus[name] = true
		}
	}
	writers := map[string][]int{}
	for i, signals := range programs {
		for _, name := range namesOf(signals, DirectionOutput) {
			writers[name] = append(writers[name], i)
		}
	}
	for i, signals := range programs {
		fed := scenario.ProtocolFed(nodes[i])
		for _, name := range namesOf(signals, DirectionInput) {
			another := slices.ContainsFunc(writers[name], func(w int) bool { return w != i })
			if another && fed[name] == "" {
				bus[name] = true
			}
		}
	}
	return bus
}

// nameProblems reports each field-bus signal of nodes whose name the bus cannot
// carry: its lines are ASCII, with spaces between the signals and "=" before a value.
func nameProblems(nodes []schema.Node) []scenario.Problem {
	var problems []scenario.Problem
	for _, n := range nodes {
		for _, name := range slices.Concat(n.ReadSignals(), n.WrittenSignals()) {
			if name != "" && !strings.ContainsFunc(name, func(r rune) bool { return r <= ' ' || r == '=' || r > '~' }) {
				continue
			}
			p := signalProblem(scenario.CodeSignalNameInvalid, n, scenario.SectionSignals,
				fmt.Sprintf("%q cannot be the name of a signal.", name),
				"Give it a name of ASCII letters, digits and signs, without spaces and \"=\", in every node that uses it.")
			p.Target.Field = name
			problems = append(problems, p)
		}
	}
	return problems
}

// unwrittenProblems reports each signal one of nodes reads from the field bus and
// none writes, not even as a variable of programs the bridge cannot map, which is
// reported as such. One the node's own binding feeds is scenario.DeployProblems's.
func unwrittenProblems(nodes []schema.Node, programs map[int][]codeSignal) []scenario.Problem {
	written := map[string]bool{}
	for i, n := range nodes {
		for _, name := range slices.Concat(n.WrittenSignals(), namesOf(programs[i], DirectionOutput)) {
			written[name] = true
		}
	}
	var problems []scenario.Problem
	for _, n := range nodes {
		fed := scenario.ProtocolFed(n)
		for _, name := range n.ReadSignals() {
			if written[name] || fed[name] != "" {
				continue
			}
			p := signalProblem(scenario.CodeSignalUnwritten, n, scenario.SectionSignals,
				fmt.Sprintf("it reads signal %q, which no node writes, so its value stays at 0.", name),
				"Correct the name here or where it is written (a plant's SENSORS, a controller's OUTPUTS, an OpenPLC %Q variable), or add the node that writes it.")
			p.Target.Field = name
			problems = append(problems, p)
		}
	}
	return problems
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
		message = fmt.Sprintf("%s cannot run: %s.", file, err)
		remedy = "Use an FMI 2.0 FMU with a readable modelDescription.xml, whose inputs and outputs are Real, Integer, Enumeration or Boolean."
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

// resolveOpenPLC derives an openplc node's io map from the variables of its program
// and its field-bus lists from those on bus, except an input its own binding feeds,
// returning a problem for each needed one the bridge cannot map.
func resolveOpenPLC(n *schema.Node, signals []codeSignal, bus map[string]bool) []scenario.Problem {
	fed := scenario.ProtocolFed(*n)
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
		needed := bus[s.Name] || bound[s.Name]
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
		case !bus[s.Name]:
		case s.Direction == DirectionInput && fed[s.Name] == "":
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
