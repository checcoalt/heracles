package orchestration

import (
	"cmp"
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

// ProblemSeverity aliases scenario.Severity.
type ProblemSeverity = scenario.Severity

// Problem severities re-exported from domain/scenario.
const (
	ProblemSeverityError   = scenario.SeverityError
	ProblemSeverityWarning = scenario.SeverityWarning
)

// Problem target kinds re-exported from domain/scenario.
const (
	ProblemTargetNode = scenario.TargetNode
	ProblemTargetBus  = scenario.TargetBus
)

// CheckScenario returns every problem of scenario id, those Deploy would refuse it
// for first, then the warnings (deployProblems). The sources are read under the
// scenario's lock and judged after it is released, since an OpenPLC project the
// check does not remember is compiled first, which may build the openplc-runner
// image. A Docker daemon the compile cannot reach fails it with
// session.ErrDockerUnreachable.
func (o *Orchestrator) CheckScenario(ctx context.Context, id string) ([]ScenarioProblem, error) {
	var (
		sc    *schema.Scenario
		files nodeFiles
	)
	if _, err := o.sources.Read(ctx, id, func() error {
		var err error
		if sc, err = o.sources.Repo().Load(ctx, id); err != nil {
			return err
		}
		sc.Nodes = scenario.WithProtocolDefaults(sc.Nodes, o.sources.Repo().Protocols())
		srcDir, err := o.sources.Repo().SrcDir(id)
		if err != nil {
			return err
		}
		files, err = o.readNodeFiles(ctx, srcDir, sc.Nodes)
		return err
	}); err != nil {
		return nil, fmt.Errorf("scenario %q: %w", id, err)
	}
	_, problems, err := o.deployProblems(ctx, id, sc, files, o.claims.Conflicts)
	if err != nil {
		return nil, fmt.Errorf("scenario %q: %w", id, err)
	}
	logging.FromContext(ctx, o.logger).Debug("scenario checked", "scenario_id", id, "problems", len(problems))
	return problems, nil
}

// nodeFiles is what the deploy rules need of the files the nodes name: the nodes'
// code, and the problems of their other files (vm images and deployment.FileProblems).
type nodeFiles struct {
	code     nodesignals.Code
	problems []ScenarioProblem
}

// readNodeFiles reads the nodeFiles of nodes, some of them under srcDir, a
// scenario's src/ or a deploy snapshot's.
func (o *Orchestrator) readNodeFiles(ctx context.Context, srcDir string, nodes []schema.Node) (nodeFiles, error) {
	code, err := nodesignals.ReadCode(ctx, srcDir, nodes, o.cfg.Management.NodeCodeMaxBytes, o.OpenPLCProgram)
	if err != nil {
		return nodeFiles{}, err
	}
	problems, err := o.vmImageProblems(ctx, srcDir, nodes)
	return nodeFiles{code: code, problems: append(problems, deployment.FileProblems(srcDir, nodes)...)}, err
}

// deployProblems returns what sc takes on this host and every problem of its
// deploy as scenario id, the errors before the warnings: its nodes' code's, whose signals it writes into sc
// (nodesignals.Resolve), the descriptor's (scenario.DeployProblems), those of files,
// then what this host refuses (deployment.HostProblems, the hardware inventory, the
// ports open on it) or another running scenario holds. claim says which claims other
// scenarios exclude: medium.Claims' Conflicts for a check, and its Take for a deploy,
// which holds them all from that moment on when none is.
func (o *Orchestrator) deployProblems(ctx context.Context, id string, sc *schema.Scenario, files nodeFiles, claim func(scenario string, claims []medium.Claim) []medium.Conflict) (hostPlan, []ScenarioProblem, error) {
	codeProblems, err := nodesignals.Resolve(ctx, sc, files.code)
	if err != nil {
		return hostPlan{}, nil, err
	}
	plan, hardwareProblems := o.planHost(sc)
	// Asked first: once this deploy holds its ports, they no longer look free
	portProblems, err := o.portProblems(ctx, plan.ports)
	if err != nil {
		return hostPlan{}, nil, err
	}
	problems := slices.Concat(
		codeProblems,
		scenario.DeployProblems(sc, o.sources.Repo().Protocols()),
		files.problems,
		deployment.HostProblems(sc, o.deploymentConfig()),
		hardwareProblems,
		plan.conflictProblems(claim(id, plan.claims)),
		portProblems,
	)
	slices.SortStableFunc(problems, func(a, b ScenarioProblem) int { return cmp.Compare(a.Severity(), b.Severity()) })
	return plan, problems, nil
}

// notDeployable returns the refusal of a deploy with problems, each error among them
// joined under ErrNotDeployable, or nil when they are only warnings.
func notDeployable(problems []ScenarioProblem) error {
	var errs []error
	for _, p := range problems {
		if p.Severity() == ProblemSeverityError {
			errs = append(errs, p)
		}
	}
	if len(errs) == 0 {
		return nil
	}
	return fmt.Errorf("%w: %w", ErrNotDeployable, errors.Join(errs...))
}
