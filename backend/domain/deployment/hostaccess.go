package deployment

import (
	"fmt"
	"path/filepath"
	"strings"

	"heracles/backend/domain/scenario"
	"heracles/backend/schema"
)

// HostProblems reports what keeps the nodes of sc from deploying as scenario id
// under cfg: a bind of a host path the allowlist does not permit, an actor
// without the model proxy, a hardware-in-the-loop device the inventory lacks or
// another node holds, and a vm whose guest cannot get its network.
func HostProblems(id string, sc *schema.Scenario, cfg ManagerConfig) []scenario.Problem {
	var out []scenario.Problem
	devices := map[string]string{} // the node of sc each device goes to
	for _, n := range sc.Nodes {
		for _, b := range n.Binds {
			if !filepath.IsAbs(b) {
				continue
			}
			if err := validateAuthoredBind(b, cfg.BindMountAllowlist); err != nil {
				out = append(out, nodeProblem(scenario.CodeBindRefused, n, b, scenario.SectionContainer, err.Error(),
					"Remove the bind, or mount a path this host allows."))
			}
		}
		if n.Actor && cfg.Actor == nil {
			out = append(out, nodeProblem(scenario.CodeActorWithoutModelProxy, n, "", scenario.SectionActor,
				"it is an actor, but the model proxy it reaches its models through is off",
				"Turn on observer.model_proxy.enabled in the settings and restart Heracles, or make the node no actor."))
		}
		if n.Plant != nil && n.Plant.Device != "" {
			device := n.Plant.Device
			holder, held := cfg.DeviceClaims.holder(device)
			if _, ok := cfg.Hardware.Devices[device]; !ok {
				out = append(out, scenario.HardwareMissingProblem(n.Name, device))
			} else if other, ok := devices[device]; ok {
				out = append(out, scenario.HardwareTakenProblem(n.Name, "device "+device, fmt.Sprintf("node %q", other)))
			} else if held && holder.scenario != id {
				out = append(out, scenario.HardwareTakenProblem(n.Name, "device "+device, fmt.Sprintf("scenario %q", holder.scenario)))
			}
			devices[device] = n.Name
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

// FileProblems reports each seed file and relative bind of nodes that is not a
// file under srcDir, the scenario's source directory.
func FileProblems(srcDir string, nodes []schema.Node) []scenario.Problem {
	var out []scenario.Problem
	for _, n := range nodes {
		check := func(rel, what string) {
			if _, _, err := srcFile(srcDir, rel, what); err != nil {
				out = append(out, nodeProblem(scenario.CodeNodeFileUnusable, n, rel, scenario.SectionContainer, err.Error(),
					"Add the file to the scenario, or remove it from the node."))
			}
		}
		for _, s := range n.SeedFiles {
			check(s.Src, "seed file")
		}
		for _, b := range n.Binds {
			if host, _, _ := strings.Cut(b, ":"); !filepath.IsAbs(host) {
				check(host, "bind")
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
