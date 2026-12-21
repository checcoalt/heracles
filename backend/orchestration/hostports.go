package orchestration

import (
	"context"
	"errors"
	"fmt"

	"heracles/backend/domain/deployment"
	"heracles/backend/domain/scenario"
	"heracles/backend/logging"
	"heracles/backend/schema"
)

// otherProgram names a holder of a host port that is not a scenario of this
// instance.
const otherProgram = "another program on the host"

// hostPortProblems returns one host_port_taken problem per host binding
// nodes' published ports open that is already taken: by another running
// scenario of this instance (its port claim) or, failing that, by any
// socket on the host (the port probe). A binding scenario id itself holds
// is skipped, so checking a running scenario does not find its own ports.
// A probe that fails is logged and skipped: the deploy reports the port if
// Docker cannot bind it.
func (o *Orchestrator) hostPortProblems(ctx context.Context, id string, nodes []schema.Node) ([]ScenarioProblem, error) {
	bindings, err := deployment.HostBindings(nodes, o.cfg.Deployment.PublishedPortAddress)
	if err != nil {
		return nil, err
	}
	var problems []ScenarioProblem
	probed := make(map[deployment.HostBinding]bool, len(bindings))
	for _, b := range bindings {
		if holder, ok := o.portClaims.Holder(b.HostBinding); ok {
			if holder.Scenario != id {
				problems = append(problems, portTakenProblem(b, holder))
			}
			continue
		}
		inUse, seen := probed[b.HostBinding]
		if !seen {
			if inUse, err = o.portInUse(ctx, b.HostBinding); err != nil {
				return nil, err
			}
			probed[b.HostBinding] = inUse
		}
		if inUse {
			problems = append(problems, scenario.HostPortTakenProblem(b.Node, b.String(), otherProgram))
		}
	}
	return problems, nil
}

// portInUse probes b on the host; false without a probe. A probe failure
// other than a cancelled ctx is logged and reads as free.
func (o *Orchestrator) portInUse(ctx context.Context, b deployment.HostBinding) (bool, error) {
	if o.portProbe == nil {
		return false, nil
	}
	inUse, err := o.portProbe.PortInUse(ctx, string(b.Proto), b.AddrPort())
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return false, ctxErr
		}
		logging.FromContext(ctx, o.logger).Warn("cannot probe host port", "binding", b.String(), "error", err)
		return false, nil
	}
	return inUse, nil
}

// claimHostPorts records the host bindings sc's published ports open as
// held by scenario id, refusing with ErrNotDeployable, and recording none,
// when another running scenario holds one: the claim closes the window
// between two deploys' checks.
func (o *Orchestrator) claimHostPorts(id string, sc *schema.Scenario) error {
	bindings, err := deployment.HostBindings(sc.Nodes, o.cfg.Deployment.PublishedPortAddress)
	if err != nil {
		return err
	}
	conflicts := o.portClaims.Claim(id, bindings)
	if len(conflicts) == 0 {
		return nil
	}
	errs := make([]error, len(conflicts))
	for i, c := range conflicts {
		errs[i] = portTakenProblem(c.Binding, c.Holder)
	}
	return fmt.Errorf("%w: %w", ErrNotDeployable, errors.Join(errs...))
}

// portTakenProblem reports b taken by holder, a scenario of this instance.
func portTakenProblem(b deployment.NodeBinding, holder deployment.PortHolder) ScenarioProblem {
	return scenario.HostPortTakenProblem(b.Node, b.String(), fmt.Sprintf("scenario %q, node %q", holder.Scenario, holder.Node))
}
