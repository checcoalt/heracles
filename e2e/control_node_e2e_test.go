//go:build e2e

// This file covers the Events subscription and the single-node operations:
// StopNode, RemoveNode and the vm-only snapshot RPCs on a node that is not
// a vm.
package e2e

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"

	heraclesv1 "heracles/proto/gen/heracles/v1"

	"heracles/e2e/harness"
)

// findBox returns this instance's container of scenarioID's boxNode, or
// nil: one of another Heracles on the host names no scenario.
func findBox(containers []*heraclesv1.DockerContainerInfo, scenarioID string) *heraclesv1.DockerContainerInfo {
	for _, c := range containers {
		if c.GetScenarioId() == scenarioID && c.GetNode() == boxNode {
			return c
		}
	}
	return nil
}

// dockerResources returns ListDockerResources.
func dockerResources(t *testing.T, srv *harness.Server) *heraclesv1.ListDockerResourcesResponse {
	t.Helper()
	resp, err := srv.Control.ListDockerResources(context.Background(), connect.NewRequest(&heraclesv1.ListDockerResourcesRequest{}))
	if err != nil {
		t.Fatalf("ListDockerResources: %v", err)
	}
	return resp.Msg
}

// boxContainer returns this instance's container of scenarioID's boxNode,
// failing t when ListDockerResources lists none.
func boxContainer(t *testing.T, srv *harness.Server, scenarioID string) *heraclesv1.DockerContainerInfo {
	t.Helper()
	containers := dockerResources(t, srv).GetContainers()
	c := findBox(containers, scenarioID)
	if c == nil {
		t.Fatalf("ListDockerResources: no container of this instance for scenario %q node %q among %d", scenarioID, boxNode, len(containers))
	}
	return c
}

// TestControlEventsStreamsLiveScenarioEvents checks an Events stream opened on a
// running scenario starts with its deploy's first event, goes on with what Pause
// publishes, and ends with the teardown.
func TestControlEventsStreamsLiveScenarioEvents(t *testing.T) {
	srv := harness.Start(t)
	const id = "e2e-events"
	createAndDeploy(t, srv, id)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	stream, err := srv.Control.Events(ctx, connect.NewRequest(&heraclesv1.EventsRequest{ScenarioId: id}))
	if err != nil {
		t.Fatalf("Events: %v", err)
	}
	// next reads the stream up to the event that says want
	next := func(want string) {
		t.Helper()
		for stream.Receive() {
			if stream.Msg().GetMessage() == want {
				return
			}
		}
		t.Fatalf("Events ended (%v) before %q", stream.Err(), want)
	}
	next("checking the scenario")
	next("running")
	if _, err := srv.Control.Pause(ctx, connect.NewRequest(&heraclesv1.PauseRequest{ScenarioId: id})); err != nil {
		t.Fatalf("Pause: %v", err)
	}
	next("paused")
	destroy(t, srv, id)
	next("stopped")
	if stream.Receive() || stream.Err() != nil {
		t.Errorf("Events after the teardown: %v, %v; want a clean end", stream.Msg(), stream.Err())
	}
}

// TestControlStopNodeStopsWithoutRemovingScenario checks StopNode stops the
// node while the scenario keeps running.
func TestControlStopNodeStopsWithoutRemovingScenario(t *testing.T) {
	srv := harness.Start(t)
	const id, node = "e2e-stopnode", boxNode
	createAndDeploy(t, srv, id)

	if _, err := srv.Control.StopNode(context.Background(), connect.NewRequest(&heraclesv1.StopNodeRequest{ScenarioId: id, Node: node})); err != nil {
		t.Fatalf("StopNode: %v", err)
	}
	s := status(t, srv, id)
	if s.GetPhase() != heraclesv1.Phase_PHASE_RUNNING {
		t.Errorf("phase after StopNode = %v, want running", s.GetPhase())
	}
	if state := nodeState(s, node); state == "running" || state == "" {
		t.Errorf("node %q state after StopNode = %q, want it listed and not running", node, state)
	}
}

// TestControlRemoveNodeRebuildsContainer checks RemoveNode replaces the
// node's container with a new one, running, in the running scenario.
func TestControlRemoveNodeRebuildsContainer(t *testing.T) {
	srv := harness.Start(t)
	const id, node = "e2e-removenode", boxNode
	createAndDeploy(t, srv, id)
	before := boxContainer(t, srv, id)

	if _, err := srv.Control.RemoveNode(context.Background(), connect.NewRequest(&heraclesv1.RemoveNodeRequest{ScenarioId: id, Node: node})); err != nil {
		t.Fatalf("RemoveNode: %v", err)
	}
	if s := status(t, srv, id); s.GetPhase() != heraclesv1.Phase_PHASE_RUNNING || nodeState(s, node) != "running" {
		t.Errorf("Status after RemoveNode = %+v, want the scenario and node running", s)
	}
	if after := boxContainer(t, srv, id); after.GetId() == before.GetId() {
		t.Errorf("container id after RemoveNode = %s, unchanged; want a new container", after.GetId())
	}
}

// TestControlSnapshotsNeedAVMNode checks the snapshot RPCs refuse a node
// that is not a vm with FailedPrecondition, and an unknown node with
// NotFound.
func TestControlSnapshotsNeedAVMNode(t *testing.T) {
	srv := harness.Start(t)
	ctx := context.Background()
	const id, node = "e2e-snapshot-not-vm", boxNode
	createAndDeploy(t, srv, id)

	_, err := srv.Control.Snapshot(ctx, connect.NewRequest(&heraclesv1.SnapshotRequest{ScenarioId: id, Node: node, Name: "s1"}))
	requireCode(t, "Snapshot of a non-vm node", err, connect.CodeFailedPrecondition)
	_, err = srv.Control.RestoreSnapshot(ctx, connect.NewRequest(&heraclesv1.RestoreSnapshotRequest{ScenarioId: id, Node: node, Name: "s1"}))
	requireCode(t, "RestoreSnapshot of a non-vm node", err, connect.CodeFailedPrecondition)
	_, err = srv.Control.ListSnapshots(ctx, connect.NewRequest(&heraclesv1.ListSnapshotsRequest{ScenarioId: id, Node: node}))
	requireCode(t, "ListSnapshots of a non-vm node", err, connect.CodeFailedPrecondition)
	_, err = srv.Control.ListSnapshots(ctx, connect.NewRequest(&heraclesv1.ListSnapshotsRequest{ScenarioId: id, Node: "no-such-node"}))
	requireCode(t, "ListSnapshots of an unknown node", err, connect.CodeNotFound)
}
