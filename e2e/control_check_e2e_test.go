//go:build e2e

package e2e

import (
	"context"
	"testing"

	"connectrpc.com/connect"

	heraclesv1 "heracles/proto/gen/heracles/v1"

	"heracles/e2e/harness"
)

// checkScenario returns CheckScenario's problems for scenario id.
func checkScenario(t *testing.T, srv *harness.Server, id string) []*heraclesv1.ScenarioProblem {
	t.Helper()
	resp, err := srv.Control.CheckScenario(context.Background(), connect.NewRequest(&heraclesv1.CheckScenarioRequest{ScenarioId: id}))
	if err != nil {
		t.Fatalf("CheckScenario(%s): %v", id, err)
	}
	return resp.Msg.GetProblems()
}

// TestControlCheckScenarioReportsWhatBlocksADeploy checks CheckScenario
// finds nothing in a deployable scenario, reports a one-member bus by rule
// code and target, changes nothing, and that Deploy then refuses the same
// scenario with FailedPrecondition; an unknown scenario is NotFound.
func TestControlCheckScenarioReportsWhatBlocksADeploy(t *testing.T) {
	srv := harness.Start(t)
	ctx := context.Background()
	const id = "e2e-check"
	createScenario(t, srv, id)
	nodes := []*heraclesv1.Node{alpineNode("a"), alpineNode("b")}

	putTopology(t, srv, id, &heraclesv1.Topology{Nodes: nodes})
	if problems := checkScenario(t, srv, id); len(problems) != 0 {
		t.Fatalf("problems of two plain nodes = %+v, want none", problems)
	}

	// A CAN bus with one member is saved, but cannot deploy
	nodes[0].Interfaces = []*heraclesv1.Interface{{Name: "can0", Can: true}}
	putTopology(t, srv, id, &heraclesv1.Topology{Nodes: nodes, Buses: []*heraclesv1.Bus{
		{Name: "canbus-01", Members: []*heraclesv1.Endpoint{{Node: "a", Iface: "can0"}}},
	}})
	revision := currentRevision(t, srv, id)
	problems := checkScenario(t, srv, id)
	if len(problems) != 1 {
		t.Fatalf("problems = %+v, want the one-member bus only", problems)
	}
	p := problems[0]
	if p.GetCode() != "bus_too_few_members" || p.GetTarget().GetKind() != heraclesv1.ProblemTargetKind_PROBLEM_TARGET_KIND_BUS ||
		p.GetTarget().GetName() != "canbus-01" || p.GetMessage() == "" || p.GetRemedy() == "" {
		t.Errorf("problem = %+v, want bus_too_few_members on bus canbus-01 with a message and a remedy", p)
	}
	if got := currentRevision(t, srv, id); got != revision {
		t.Errorf("revision after CheckScenario = %q, want it unchanged at %q", got, revision)
	}
	err := streamErr(srv.Control.Deploy(ctx, connect.NewRequest(&heraclesv1.DeployRequest{ScenarioId: id, ExpectedRevision: revision, Record: true})))
	requireCode(t, "Deploy of a scenario CheckScenario faults", err, connect.CodeFailedPrecondition)
	if phase := status(t, srv, id).GetPhase(); phase != heraclesv1.Phase_PHASE_FAILED {
		t.Errorf("phase after the refused Deploy = %v, want its failure remembered", phase)
	}

	_, err = srv.Control.CheckScenario(ctx, connect.NewRequest(&heraclesv1.CheckScenarioRequest{ScenarioId: "e2e-never-created"}))
	requireCode(t, "CheckScenario of an unknown scenario", err, connect.CodeNotFound)
}
