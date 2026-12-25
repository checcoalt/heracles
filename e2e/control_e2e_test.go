//go:build e2e

package e2e

import (
	"context"
	"testing"

	"connectrpc.com/connect"

	heraclesv1 "heracles/proto/gen/heracles/v1"

	"heracles/e2e/harness"
)

// boxNode is the one node of the createAndDeploy fixture.
const boxNode = "box"

// createAndDeploy deploys scenario id with one plain node, boxNode, and
// registers its teardown: the fixture of the lifecycle tests.
func createAndDeploy(t *testing.T, srv *harness.Server, id string) {
	t.Helper()
	deployTopology(t, srv, id, &heraclesv1.Topology{Nodes: []*heraclesv1.Node{alpineNode(boxNode)}})
}

// status returns running scenario id's snapshot.
func status(t *testing.T, srv *harness.Server, id string) *heraclesv1.StatusResponse {
	t.Helper()
	resp, err := srv.Control.Status(context.Background(), connect.NewRequest(&heraclesv1.StatusRequest{ScenarioId: id}))
	if err != nil {
		t.Fatalf("Status(%s): %v", id, err)
	}
	return resp.Msg
}

// nodeState returns node's state in a Status snapshot, or "" when absent.
func nodeState(s *heraclesv1.StatusResponse, node string) string {
	for _, n := range s.GetNodes() {
		if n.GetName() == node {
			return n.GetState()
		}
	}
	return ""
}

// TestControlDeployStatusDestroy checks Deploy brings a node up, Status and
// List report it, and after Destroy Status answers an empty snapshot rather
// than an error: a client polling Status cannot know whether it is deployed.
func TestControlDeployStatusDestroy(t *testing.T) {
	srv := harness.Start(t)
	const id, node = "e2e-control-lifecycle", boxNode
	createAndDeploy(t, srv, id)

	s := status(t, srv, id)
	if s.GetPhase() != "running" || len(s.GetNodes()) != 1 || nodeState(s, node) != "running" {
		t.Errorf("Status after Deploy = %+v, want phase running with one running node %q", s, node)
	}
	list, err := srv.Control.List(context.Background(), connect.NewRequest(&heraclesv1.ListRequest{}))
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if summary := findSummary(list.Msg.GetSummaries(), id); summary == nil || len(summary.GetNodeTypes()) != 1 || summary.GetNodeTypes()[0].GetCount() != 1 {
		t.Errorf("List summary of %q = %+v, want one node", id, summary)
	}

	destroy(t, srv, id)
	if s := status(t, srv, id); s.GetPhase() != "" || len(s.GetNodes()) != 0 {
		t.Errorf("Status after Destroy = %+v, want an empty phase and no nodes", s)
	}
}

// TestControlPauseResume checks Pause and Resume move the scenario's phase
// to paused and back to running.
func TestControlPauseResume(t *testing.T) {
	srv := harness.Start(t)
	ctx := context.Background()
	const id = "e2e-control-pause"
	createAndDeploy(t, srv, id)

	if _, err := srv.Control.Pause(ctx, connect.NewRequest(&heraclesv1.PauseRequest{ScenarioId: id})); err != nil {
		t.Fatalf("Pause: %v", err)
	}
	if phase := status(t, srv, id).GetPhase(); phase != "paused" {
		t.Errorf("phase after Pause = %q, want paused", phase)
	}
	if _, err := srv.Control.Resume(ctx, connect.NewRequest(&heraclesv1.ResumeRequest{ScenarioId: id})); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	if phase := status(t, srv, id).GetPhase(); phase != "running" {
		t.Errorf("phase after Resume = %q, want running", phase)
	}
}

// TestControlRestartNode checks RestartNode leaves the node and the
// scenario running.
func TestControlRestartNode(t *testing.T) {
	srv := harness.Start(t)
	const id, node = "e2e-control-restart", boxNode
	createAndDeploy(t, srv, id)

	if _, err := srv.Control.RestartNode(context.Background(), connect.NewRequest(&heraclesv1.RestartNodeRequest{ScenarioId: id, Node: node})); err != nil {
		t.Fatalf("RestartNode: %v", err)
	}
	if s := status(t, srv, id); s.GetPhase() != "running" || nodeState(s, node) != "running" {
		t.Errorf("Status after RestartNode = %+v, want the scenario and node running", s)
	}
}

// TestControlMetricsReportsRunningNode checks Metrics samples a running
// node's container: a non-negative CPU share and, under a limit, memory
// within it.
func TestControlMetricsReportsRunningNode(t *testing.T) {
	srv := harness.Start(t)
	const id, node = "e2e-control-metrics", boxNode
	createAndDeploy(t, srv, id)

	resp, err := srv.Control.Metrics(context.Background(), connect.NewRequest(&heraclesv1.MetricsRequest{ScenarioId: id, Node: node}))
	if err != nil {
		t.Fatalf("Metrics: %v", err)
	}
	m := resp.Msg
	if m.GetCpuPercent() < 0 || m.GetMemBytes() == 0 || (m.GetMemLimitBytes() > 0 && m.GetMemBytes() > m.GetMemLimitBytes()) {
		t.Errorf("Metrics = %+v, want cpu >= 0 and a non-zero memory use within the limit", m)
	}
}

// TestControlHealthReportsOK checks Health reports every check ok on a host
// that passed the startup preflight.
func TestControlHealthReportsOK(t *testing.T) {
	srv := harness.Start(t)
	resp, err := srv.Control.Health(context.Background(), connect.NewRequest(&heraclesv1.HealthRequest{}))
	if err != nil {
		t.Fatalf("Health: %v", err)
	}
	if len(resp.Msg.GetChecks()) == 0 {
		t.Fatal("Health reported no checks")
	}
	for _, c := range resp.Msg.GetChecks() {
		if !c.GetOk() {
			t.Errorf("Health check %q not ok: %s", c.GetId(), c.GetDetail())
		}
	}
}

// TestControlNotRunningScenarioIsNotFound checks the operations that need a
// running scenario answer NotFound for one never deployed.
func TestControlNotRunningScenarioIsNotFound(t *testing.T) {
	srv := harness.Start(t)
	ctx := context.Background()
	const id = "e2e-never-deployed"
	requireCode(t, "Destroy", streamErr(srv.Control.Destroy(ctx, connect.NewRequest(&heraclesv1.DestroyRequest{ScenarioId: id}))), connect.CodeNotFound)
	_, err := srv.Control.RemoveNode(ctx, connect.NewRequest(&heraclesv1.RemoveNodeRequest{ScenarioId: id, Node: "box"}))
	requireCode(t, "RemoveNode", err, connect.CodeNotFound)
	_, err = srv.Control.ListSnapshots(ctx, connect.NewRequest(&heraclesv1.ListSnapshotsRequest{ScenarioId: id, Node: "box"}))
	requireCode(t, "ListSnapshots", err, connect.CodeNotFound)
}
