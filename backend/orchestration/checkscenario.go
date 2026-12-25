package orchestration

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"heracles/backend/domain/deployment"
	"heracles/backend/domain/medium"
	"heracles/backend/domain/nodesignals"
	"heracles/backend/domain/scenario"
	"heracles/backend/domain/scenario/storage"
	"heracles/backend/logging"
	"heracles/backend/schema"
)

// ErrScenarioNotFound reports a scenario id with no scenario behind it.
var ErrScenarioNotFound = storage.ErrScenarioNotFound

// ErrInvalidSource reports a scenario whose source does not decode or validate.
var ErrInvalidSource = storage.ErrInvalidSource

// ScenarioProblem aliases scenario.Problem.
type ScenarioProblem = scenario.Problem

// ProblemTarget aliases scenario.ProblemTarget.
type ProblemTarget = scenario.ProblemTarget

// ProblemTargetKind aliases scenario.TargetKind.
type ProblemTargetKind = scenario.TargetKind

// Problem target kinds re-exported from domain/scenario.
const (
	ProblemTargetUnspecified = scenario.TargetUnspecified
	ProblemTargetNode        = scenario.TargetNode
	ProblemTargetBus         = scenario.TargetBus
)

// CheckScenario returns every problem that keeps scenario id from deploying,
// as Deploy would refuse it (deployProblems). The sources are read under the
// scenario's lock and judged after it is released, since an OpenPLC project the
// check does not remember is compiled first, which may build the openplc-runner
// image. A Docker daemon the compile cannot reach fails it with
// session.ErrDockerUnreachable.
func (o *Orchestrator) CheckScenario(ctx context.Context, id string) ([]ScenarioProblem, error) {
	var (
		sc           *schema.Scenario
		code         nodesignals.Code
		fileProblems []ScenarioProblem
	)
	if _, err := o.sources.Read(ctx, id, func() error {
		var err error
		if sc, err = o.sources.Repo().Load(ctx, id); err != nil {
			return err
		}
		srcDir, err := o.sources.Repo().SrcDir(id)
		if err != nil {
			return err
		}
		code, fileProblems, err = o.readNodeFiles(ctx, srcDir, sc.Nodes)
		return err
	}); err != nil {
		return nil, fmt.Errorf("scenario %q: %w", id, err)
	}
	problems, err := o.deployProblems(ctx, id, sc, code, fileProblems)
	if err != nil {
		return nil, fmt.Errorf("scenario %q: %w", id, err)
	}
	logging.FromContext(ctx, o.logger).Debug("scenario checked", "scenario_id", id, "problems", len(problems))
	return problems, nil
}

// readNodeFiles reads what the deploy rules need of the files nodes name, some
// of them under srcDir, a scenario's src/ or a deploy snapshot's: the nodes'
// code, and the problems of their vm images, seed files and relative binds.
func (o *Orchestrator) readNodeFiles(ctx context.Context, srcDir string, nodes []schema.Node) (nodesignals.Code, []ScenarioProblem, error) {
	code, err := nodesignals.ReadCode(ctx, srcDir, nodes, o.cfg.Management.NodeCodeMaxBytes, o.OpenPLCProgram)
	if err != nil {
		return nodesignals.Code{}, nil, err
	}
	imageProblems, err := o.vmImageProblems(ctx, srcDir, nodes)
	return code, append(imageProblems, deployment.FileProblems(srcDir, nodes)...), err
}

// deployProblems returns every problem that keeps sc from deploying as scenario
// id: its nodes' code's, whose signals it writes into sc (nodesignals.Resolve),
// the descriptor's (scenario.DeployProblems), those readNodeFiles found, then
// what this host refuses or other running scenarios hold
// (deployment.HostProblems, ports and radios, published ports).
func (o *Orchestrator) deployProblems(ctx context.Context, id string, sc *schema.Scenario, code nodesignals.Code, fileProblems []ScenarioProblem) ([]ScenarioProblem, error) {
	codeProblems, err := nodesignals.Resolve(ctx, sc, code)
	if err != nil {
		return nil, err
	}
	media, hardwareProblems, err := o.planMedia(sc)
	if err != nil {
		return nil, err
	}
	portProblems, err := o.hostPortProblems(ctx, id, sc.Nodes)
	if err != nil {
		return nil, err
	}
	return slices.Concat(
		codeProblems,
		scenario.DeployProblems(sc, o.sources.Repo().Protocols()),
		fileProblems,
		deployment.HostProblems(id, sc, o.deploymentConfig()),
		hardwareProblems,
		conflictProblems(o.hostClaims.Conflicts(id, media.claims)),
		portProblems,
	), nil
}

// conflictProblems reports each port or radio another scenario holds.
func conflictProblems(conflicts []medium.Conflict) []ScenarioProblem {
	var out []ScenarioProblem
	for _, c := range conflicts {
		out = append(out, scenario.HardwareTakenProblem(c.Node, c.Resource, fmt.Sprintf("scenario %q", c.Holder)))
	}
	return out
}

// notDeployable returns the refusal of a deploy with problems, each problem
// joined under ErrNotDeployable, or nil without any.
func notDeployable(problems []ScenarioProblem) error {
	if len(problems) == 0 {
		return nil
	}
	errs := make([]error, len(problems))
	for i, p := range problems {
		errs[i] = p
	}
	return fmt.Errorf("%w: %w", ErrNotDeployable, errors.Join(errs...))
}
