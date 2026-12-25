package orchestration

import (
	"context"
	"fmt"

	"heracles/backend/domain/deployment"
	"heracles/backend/domain/nodesignals"
	"heracles/backend/domain/scenario"
	"heracles/backend/domain/scenario/storage"
	"heracles/backend/logging"
	"heracles/backend/orchestration/session"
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
	ProblemTargetImage       = scenario.TargetImage
)

// CheckScenario returns every problem that keeps scenario id from
// deploying: its nodes' code's (nodesignals.Resolve, which also fills in the
// signals the descriptor's rules check), the descriptor's
// (scenario.DeployProblems), its vm nodes' image files' (a disk, kernel or
// USB image that is missing, unreadable or of the wrong format), each
// published host port another running scenario or another program holds
// (hostPortProblems), then each framework image its nodes need that is
// built from a context and absent here. It reads the current sources and changes nothing. A Docker daemon
// that cannot be reached, by the image lookup or by an OpenPLC project's
// compile, fails it with session.ErrDockerUnreachable.
func (o *Orchestrator) CheckScenario(ctx context.Context, id string) ([]ScenarioProblem, error) {
	var (
		sc            *schema.Scenario
		protocols     []schema.ProtocolType
		problems      []ScenarioProblem
		imageProblems []ScenarioProblem
		resolveErr    error
	)
	if _, err := o.sources.Read(ctx, id, func() error {
		var err error
		if sc, err = o.sources.Repo().Load(ctx, id); err != nil {
			return err
		}
		if protocols, err = o.sources.Repo().Protocols(ctx); err != nil {
			return err
		}
		srcDir, err := o.sources.Repo().SrcDir(id)
		if err != nil {
			return err
		}
		// Kept apart: a file the code needs is not a missing scenario
		if problems, resolveErr = nodesignals.Resolve(ctx, sc, o.signalSources(srcDir)); resolveErr != nil {
			return nil
		}
		// Read under the same lock: a files/ image is one of the sources
		imageProblems, resolveErr = o.vmImageProblems(ctx, srcDir, sc.Nodes)
		return nil
	}); err != nil {
		return nil, fmt.Errorf("scenario %q: %w", id, err)
	}
	if resolveErr != nil {
		return nil, fmt.Errorf("scenario %q: %w", id, resolveErr)
	}
	problems = append(problems, scenario.DeployProblems(sc, protocols)...)
	problems = append(problems, imageProblems...)
	portProblems, err := o.hostPortProblems(ctx, id, sc.Nodes)
	if err != nil {
		return nil, fmt.Errorf("scenario %q: %w", id, err)
	}
	problems = append(problems, portProblems...)
	missing, err := o.missingImages(ctx, sc.Nodes)
	if err != nil {
		return nil, fmt.Errorf("scenario %q: %w", id, session.DockerError(err))
	}
	for _, ref := range missing {
		problems = append(problems, scenario.MissingImageProblem(ref))
	}
	logging.FromContext(ctx, o.logger).Debug("scenario checked", "scenario_id", id, "problems", len(problems))
	return problems, nil
}

// missingImages returns, in key order, the references of the framework
// images nodes need that Heracles builds from a context and this host
// lacks. A pulled image is left out: a deploy pulls it itself.
func (o *Orchestrator) missingImages(ctx context.Context, nodes []schema.Node) ([]string, error) {
	keys, err := deployment.FrameworkImagesFor(nodes)
	if err != nil {
		return nil, err
	}
	built := builtImages(o.cfg)
	var missing []string
	for _, key := range keys {
		img, ok := built[key]
		if !ok || img.ContextDir == "" {
			continue
		}
		exists, err := o.deployer.ImageExists(ctx, img.Ref)
		if err != nil {
			return nil, fmt.Errorf("check image %q: %w", img.Ref, err)
		}
		if !exists {
			missing = append(missing, img.Ref)
		}
	}
	return missing, nil
}

// signalSources reads the nodes' code under srcDir, a scenario's src/ or a
// deploy snapshot's, compiling an OpenPLC Editor project as a deploy does.
func (o *Orchestrator) signalSources(srcDir string) nodesignals.DirSources {
	return nodesignals.DirSources{Dir: srcDir, MaxBytes: o.cfg.Management.MaxFileBytes, Compile: o.CompileOpenPLCProject}
}
