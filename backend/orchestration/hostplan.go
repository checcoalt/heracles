package orchestration

import (
	"context"
	"fmt"
	"slices"

	"heracles/backend/domain/deployment"
	"heracles/backend/domain/medium"
	"heracles/backend/domain/medium/hardware"
	"heracles/backend/domain/medium/wifi"
	"heracles/backend/domain/scenario"
	"heracles/backend/logging"
	"heracles/backend/schema"
)

// otherProgram names a holder of a host port that is not a scenario of this
// instance.
const otherProgram = "another program on the host"

// hostPlan is what a scenario takes on the host: what its wireless and hardware
// mediums do, the ports its nodes publish, and a claim on each resource all of them
// and the hardware-in-the-loop plants take.
type hostPlan struct {
	wifi     wifi.Plan
	hardware hardware.Plan
	ports    []deployment.NodeBinding
	claims   []medium.Claim
}

// planHost derives sc's hostPlan, with a problem for each port or radio this host's
// inventory cannot give it.
func (o *Orchestrator) planHost(sc *schema.Scenario) (hostPlan, []ScenarioProblem) {
	hw, problems := hardware.BuildPlan(sc.Nodes, sc.Links, o.cfg.Hardware.Ports)
	p := hostPlan{
		wifi:     wifi.BuildPlan(sc.Nodes),
		hardware: hw,
		ports:    deployment.HostBindings(sc.Nodes, o.cfg.Deployment.PublishedPortAddress),
	}
	p.claims = append(hw.Claims(), deployment.DeviceClaims(sc.Nodes, o.cfg.Hardware.Devices)...)
	if len(p.wifi.Radios) > 0 {
		// mac80211_hwsim is one module for the whole host
		p.claims = append(p.claims, medium.Claim{Node: p.wifi.Radios[0].Node, Resource: "the simulated wifi radios", Exclusive: true})
	}
	for _, b := range p.ports {
		p.claims = append(p.claims, medium.Claim{Node: b.Node, Resource: b.String(), Exclusive: true})
	}
	return p, problems
}

// conflictProblems reports each resource of p another scenario holds.
func (p hostPlan) conflictProblems(conflicts []medium.Conflict) []ScenarioProblem {
	var out []ScenarioProblem
	for _, c := range conflicts {
		problem := scenario.HardwareTakenProblem
		if slices.ContainsFunc(p.ports, func(b deployment.NodeBinding) bool { return b.String() == c.Resource }) {
			problem = scenario.HostPortTakenProblem
		}
		out = append(out, problem(c.Node, c.Resource, fmt.Sprintf("scenario %q", c.Holder)))
	}
	return out
}

// portProblems returns one problem per binding that a program other than a scenario
// of this instance has open on the host. One a scenario holds is not asked about:
// it is open because that scenario, maybe the very one asked for, runs. A probe that
// fails is logged and skipped: the deploy reports the port if Docker cannot bind it.
func (o *Orchestrator) portProblems(ctx context.Context, bindings []deployment.NodeBinding) ([]ScenarioProblem, error) {
	var problems []ScenarioProblem
	for _, b := range bindings {
		if o.claims.Held(b.String()) {
			continue
		}
		inUse, err := o.portProbe.PortInUse(ctx, string(b.Proto), b.AddrPort())
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil {
			logging.FromContext(ctx, o.logger).Warn("cannot probe host port", "binding", b.String(), "error", err)
		}
		if inUse {
			problems = append(problems, scenario.HostPortTakenProblem(b.Node, b.String(), otherProgram))
		}
	}
	return problems, nil
}
