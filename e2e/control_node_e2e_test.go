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
// nil: another Heracles on the host may run the same scenario id.
func findBox(srv *harness.Server, containers []*heraclesv1.DockerContainerInfo, scenarioID string) *heraclesv1.DockerContainerInfo {
	for _, c := range containers {
		if c.GetHomeId() == srv.HomeID() && c.GetScenarioId() == scenarioID && c.GetNode() == boxNode {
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
	c := findBox(srv, containers, scenarioID)
	if c == nil {
		t.Fatalf("ListDockerResources: no container of this home for scenario %q node %q among %d", scenarioID, boxNode, len(containers))
	}
	return c
}

// TestControlEventsStreamsLiveScenarioEvents checks a separate Events
// subscription receives the events Pause publishes, and that it lasts until
// its context is cancelled rather than ending on its own.
func TestControlEventsStreamsLiveScenarioEvents(t *testing.T) {
	srv := harness.Start(t)
	const id = "e2e-events"
	createAndDeploy(t, srv, id)
	eventsCtx, cancelEvents := context.WithCancel(context.Background())
	defer cancelEvents()

	// The client returns from Events only at the server's first message, so
	// the stream is opened while Pause produces one
	received := make(chan *heraclesv1.Event, 16)
	streamDone := make(chan error, 1)
	openErr := make(chan error, 1)
	go func() {
		stream, err := srv.Control.Events(eventsCtx, connect.NewRequest(&heraclesv1.EventsRequest{ScenarioId: id}))
		openErr <- err
		if err != nil {
			return
		}
		for stream.Receive() {
			received <- stream.Msg()
		}
		streamDone <- stream.Err()
	}()
	if _, err := srv.Control.Pause(context.Background(), connect.NewRequest(&heraclesv1.PauseRequest{ScenarioId: id})); err != nil {
		t.Fatalf("Pause: %v", err)
	}
	select {
	case err := <-openErr:
		if err != nil {
			t.Fatalf("Events: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Events never opened after Pause produced an event")
	}

	// "pausing" may precede the subscription; "paused" comes after it
	deadline := time.After(10 * time.Second)
	for paused := false; !paused; {
		select {
		case ev := <-received:
			paused = ev.GetMessage() == "paused"
		case err := <-streamDone:
			t.Fatalf("Events ended (%v) before Pause's paused event", err)
		case <-deadline:
			t.Fatal("no paused event on the Events stream within 10s")
		}
	}

	cancelEvents()
	select {
	case err := <-streamDone:
		_ = err // the stream ends with the cancellation it was given
	case <-time.After(5 * time.Second):
		t.Fatal("Events did not end after its context was cancelled")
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
	if s.GetPhase() != "running" {
		t.Errorf("phase after StopNode = %q, want running", s.GetPhase())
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
	if s := status(t, srv, id); s.GetPhase() != "running" || nodeState(s, node) != "running" {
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
