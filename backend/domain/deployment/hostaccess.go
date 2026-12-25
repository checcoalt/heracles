package deployment

import (
	"fmt"

	"heracles/backend/domain/scenario"
	"heracles/backend/schema"
)

// HostProblems reports what keeps the nodes of sc from deploying under cfg: a bind
// of a host path the allowlist does not permit, an actor without the model proxy, a
// hardware-in-the-loop device the inventory lacks or another node of sc holds, and
// a vm whose guest cannot get its network.
func HostProblems(sc *schema.Scenario, cfg ManagerConfig) []scenario.Problem {
	var out []scenario.Problem
	devices := map[string]string{} // the node of sc each device path goes to
	for _, n := range sc.Nodes {
		for _, b := range n.Binds {
			if !b.FromHost() {
				continue
			}
			if err := validateHostBind(b, cfg); err != nil {
				out = append(out, nodeProblem(scenario.CodeBindRefused, n, b.String(), scenario.SectionContainer, err.Error(),
					"Remove the bind, or mount a path this host allows."))
			}
		}
		if n.Actor && cfg.Actor == nil {
			out = append(out, nodeProblem(scenario.CodeActorWithoutModelProxy, n, "", scenario.SectionActor,
				"it is an actor, but the model proxy it reaches its models through is off",
				"Turn on observer.model_proxy.enabled in the settings and restart Heracles, or make the node no actor."))
		}
		if n.Plant != nil && n.Plant.Device != "" {
			path, ok := cfg.Hardware.Devices[n.Plant.Device]
			if !ok {
				out = append(out, scenario.HardwareMissingProblem(n.Name, n.Plant.Device))
			} else if other, taken := devices[path]; taken {
				out = append(out, scenario.HardwareTakenProblem(n.Name, "device "+path, fmt.Sprintf("node %q", other)))
			} else {
				devices[path] = n.Name
			}
		}
		if n.VM != nil {
			// scenario.DeployProblems reports an unknown resolver
			n.Resolver = ""
			if _, _, err := vmInterfaces(n, sc.Nodes, sc.Links); err != nil {
				out = append(out, nodeProblem(scenario.CodeVMNetworkUnusable, n, "", scenario.SectionInterfaces, err.Error(),
					"Correct the addresses of the node's wired interfaces or its gateway."))
			}
		}
	}
	return out
}

// FileProblems reports what nodes name and is not a file under srcDir, the
// scenario's source directory: the scenario files of their binds, and the GOOSE
// models and trusted OPC UA certificates of their protocol bindings.
func FileProblems(srcDir string, nodes []schema.Node) []scenario.Problem {
	var out []scenario.Problem
	for _, n := range nodes {
		check := func(rel, desc, section string) {
			if _, _, err := srcFile(srcDir, rel, desc); err != nil {
				out = append(out, nodeProblem(scenario.CodeNodeFileUnusable, n, rel, section, err.Error(),
					"Add the file to the scenario, or remove it from the node."))
			}
		}
		for _, b := range n.Binds {
			if !b.FromHost() {
				check(b.Source, "bind", scenario.SectionContainer)
			}
		}
		for _, b := range n.Protocols {
			if model := gooseIcdModel(b); model != "" {
				check(model, gooseIcdModelDesc, scenario.SectionProtocols)
			}
			if opcuaSecured(b) {
				for _, rel := range scenario.OpcuaTrusted(b.Config) {
					check(rel, opcuaTrustedDesc, scenario.SectionProtocols)
				}
			}
		}
	}
	return out
}

// nodeProblem builds a problem on the field of node n, fixed in section; why
// follows the node's name.
func nodeProblem(code string, n schema.Node, field, section string, why, remedy string) scenario.Problem {
	return scenario.Problem{
		Code:    code,
		Target:  scenario.ProblemTarget{Kind: scenario.TargetNode, Name: n.Name, Field: field},
		Section: section,
		Message: fmt.Sprintf("Node %q: %s.", n.Name, why),
		Remedy:  remedy,
	}
}
