//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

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
	if s.GetPhase() != heraclesv1.Phase_PHASE_RUNNING || len(s.GetNodes()) != 1 || nodeState(s, node) != "running" {
		t.Errorf("Status after Deploy = %+v, want phase running with one running node %q", s, node)
	}
	if image := s.GetNodes()[0].GetImage(); image == "" {
		t.Errorf("node %q names no image", node)
	}
	list, err := srv.Control.List(context.Background(), connect.NewRequest(&heraclesv1.ListRequest{}))
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if summary := findSummary(list.Msg.GetSummaries(), id); summary.GetPhase() != s.GetPhase() || len(summary.GetNodeTypes()) != 1 || summary.GetNodeTypes()[0].GetCount() != 1 {
		t.Errorf("List summary of %q = %+v, want one node and the phase Status gives", id, summary)
	}

	destroy(t, srv, id)
	if s := status(t, srv, id); s.GetPhase() != heraclesv1.Phase_PHASE_STOPPED || len(s.GetNodes()) != 0 {
		t.Errorf("Status after Destroy = %+v, want it stopped, with no nodes", s)
	}
}

// TestAStopDuringTheStartupIsAStop checks a Destroy while an image is being
// built ends the deploy as stopped: the Docker client reports the call it cut
// short with an error of its own, which is no failure of the scenario.
func TestAStopDuringTheStartupIsAStop(t *testing.T) {
	srv := harness.Start(t)
	ctx := context.Background()
	const id = "e2e-control-cut-short"
	createScenario(t, srv, id)
	putTopology(t, srv, id, &heraclesv1.Topology{Nodes: []*heraclesv1.Node{{
		Name:    "slow",
		Runtime: "image",
		Image: &heraclesv1.ImageSource{Source: &heraclesv1.ImageSource_Build{Build: &heraclesv1.ImageBuild{
			// Never the same step, which the daemon would take from its cache
			Dockerfile: fmt.Sprintf("FROM alpine:3.20\nRUN sleep 60 # %d\n", time.Now().UnixNano()),
		}}},
	}}})
	events, err := srv.Control.Deploy(ctx, connect.NewRequest(&heraclesv1.DeployRequest{ScenarioId: id, ExpectedRevision: currentRevision(t, srv, id)}))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = events.Close() }()
	for building := false; !building; {
		if !events.Receive() {
			t.Fatalf("the deploy ended before its build began: %v", events.Err())
		}
		building = strings.Contains(events.Msg().GetMessage(), "RUN sleep")
	}

	destroy(t, srv, id)
	if s := status(t, srv, id); s.GetPhase() != heraclesv1.Phase_PHASE_STOPPED || s.GetFailure() != "" {
		t.Errorf("Status after a Destroy during the startup = %+v, want it stopped with no failure", s)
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
	if phase := status(t, srv, id).GetPhase(); phase != heraclesv1.Phase_PHASE_PAUSED {
		t.Errorf("phase after Pause = %v, want paused", phase)
	}
	if _, err := srv.Control.Resume(ctx, connect.NewRequest(&heraclesv1.ResumeRequest{ScenarioId: id})); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	if phase := status(t, srv, id).GetPhase(); phase != heraclesv1.Phase_PHASE_RUNNING {
		t.Errorf("phase after Resume = %v, want running", phase)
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
	if s := status(t, srv, id); s.GetPhase() != heraclesv1.Phase_PHASE_RUNNING || nodeState(s, node) != "running" {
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
	if m.GetCpuPercent() < 0 || m.GetOnlineCpus() == 0 || m.GetMemBytes() == 0 || (m.GetMemLimitBytes() > 0 && m.GetMemBytes() > m.GetMemLimitBytes()) {
		t.Errorf("Metrics = %+v, want cpu >= 0, the host's cores and a non-zero memory use within the limit", m)
	}
}

// TestControlUptimeOnlyWhileRunning checks Status gives a running node's uptime, and
// none once it is stopped.
func TestControlUptimeOnlyWhileRunning(t *testing.T) {
	srv := harness.Start(t)
	const id, node = "e2e-control-uptime", boxNode
	createAndDeploy(t, srv, id)

	time.Sleep(time.Second)
	if up := status(t, srv, id).GetNodes()[0].GetUptimeSeconds(); up < 1 {
		t.Errorf("uptime of a running node = %d s, want at least 1", up)
	}
	if _, err := srv.Control.StopNode(context.Background(), connect.NewRequest(&heraclesv1.StopNodeRequest{ScenarioId: id, Node: node})); err != nil {
		t.Fatalf("StopNode: %v", err)
	}
	if up := status(t, srv, id).GetNodes()[0].GetUptimeSeconds(); up != 0 {
		t.Errorf("uptime of a stopped node = %d s, want 0", up)
	}
}

// TestControlLogsCarryTheLogAsItIs checks a node's log arrives byte for byte, a line
// longer than any chunk and characters outside ASCII included, whole and followed. The
// long line is ASCII: Docker stores one in pieces of 16 KiB and spoils a character
// they cut.
func TestControlLogsCarryTheLogAsItIs(t *testing.T) {
	srv := harness.Start(t)
	const id, node = "e2e-control-logs", "writer"
	writer := alpineNode(node)
	writer.Cmd = []string{"sh", "-c", `awk 'BEGIN { for (i = 0; i < 300000; i++) printf "x" }'; printf '\ncitt\303\240 \342\202\254\nlast\n'; sleep infinity`}
	deployTopology(t, srv, id, &heraclesv1.Topology{Nodes: []*heraclesv1.Node{writer}})
	want := strings.Repeat("x", 300000) + "\ncitt\u00e0 \u20ac\nlast\n"

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	stream, err := srv.Control.Logs(ctx, connect.NewRequest(&heraclesv1.LogsRequest{ScenarioId: id, Node: node, Follow: true}))
	if err != nil {
		t.Fatalf("Logs: %v", err)
	}
	var followed strings.Builder
	for followed.Len() < len(want) && stream.Receive() {
		followed.Write(stream.Msg().GetChunk())
	}
	if followed.String() != want {
		t.Errorf("followed log = %d bytes, %v; want the %d written", followed.Len(), stream.Err(), len(want))
	}
	_ = stream.Close()
	if log := nodeLog(t, srv, id, node); log != want {
		t.Errorf("log = %d bytes, want the %d written", len(log), len(want))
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
