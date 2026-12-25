//go:build e2e

// This file covers the Events subscription and the single-node operations:
// StopNode, RestartNode, ResetNode and the vm-only snapshot RPCs on a node that is not
// a vm.
package e2e

import (
	"context"
	"strings"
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

// cabledPair deploys box and peer, joined by a cable, box with an editable copy of
// files/app.conf, and returns the ping from peer to box.
func cabledPair(t *testing.T, srv *harness.Server, id string) (ping string) {
	t.Helper()
	const iface, addr = "eth1", "10.79.0.1"
	box := alpineNode(boxNode, &heraclesv1.Interface{Name: iface, Address: addr + "/24"})
	box.Binds = []string{"files/app.conf:/etc/app.conf:copy"}
	createScenario(t, srv, id)
	putFile(t, srv, id, "files/app.conf", "authored\n")
	putTopology(t, srv, id, &heraclesv1.Topology{
		Nodes: []*heraclesv1.Node{box, alpineNode("peer", &heraclesv1.Interface{Name: iface, Address: "10.79.0.2/24"})},
		Links: []*heraclesv1.Link{{A: &heraclesv1.Endpoint{Node: boxNode, Iface: iface}, B: &heraclesv1.Endpoint{Node: "peer", Iface: iface}}},
	})
	deploy(t, srv, id)
	return "ping -c 3 -W 1 " + addr
}

// TestControlStopAndStartNode checks a stopped node is off its cable, whose other end
// stays in the neighbour with no carrier, while the scenario runs on; that a start
// brings it back on the cable with what it wrote; and that the run lists both.
func TestControlStopAndStartNode(t *testing.T) {
	srv := harness.Start(t)
	ctx := context.Background()
	const id = "e2e-stop-start"
	ping := cabledPair(t, srv, id)
	if out := runShellCommand(t, srv, id, "peer", ping); !strings.Contains(out, pingOK) {
		t.Fatalf("ping before the stop: want no loss, got:\n%s", out)
	}
	runShellCommand(t, srv, id, boxNode, "echo mine > /root/written")

	if _, err := srv.Control.StopNode(ctx, connect.NewRequest(&heraclesv1.StopNodeRequest{ScenarioId: id, Node: boxNode})); err != nil {
		t.Fatalf("StopNode: %v", err)
	}
	if s := status(t, srv, id); s.GetPhase() != heraclesv1.Phase_PHASE_RUNNING || nodeState(s, boxNode) != "exited" || nodeState(s, "peer") != "running" {
		t.Errorf("Status after StopNode = %+v, want %s alone exited", s, boxNode)
	}
	if out := runShellCommand(t, srv, id, "peer", "echo carrier=$(cat /sys/class/net/eth1/carrier)"); !strings.Contains(out, "carrier=0") {
		t.Errorf("peer's end of the cable after the stop: want no carrier, got:\n%s", out)
	}

	if _, err := srv.Control.RestartNode(ctx, connect.NewRequest(&heraclesv1.RestartNodeRequest{ScenarioId: id, Node: boxNode})); err != nil {
		t.Fatalf("RestartNode: %v", err)
	}
	if out := runShellCommand(t, srv, id, "peer", ping); !strings.Contains(out, pingOK) {
		t.Errorf("ping after the start: want no loss, got:\n%s", out)
	}
	if out := runShellCommand(t, srv, id, boxNode, "echo kept=$(cat /root/written)"); !strings.Contains(out, "kept=mine") {
		t.Errorf("the file box wrote after the start: %s", out)
	}
	destroy(t, srv, id)
	actions, exits := onlyRun(t, srv, id).GetNodeActions(), onlyRun(t, srv, id).GetNodeExits()
	if len(actions) != 2 || actions[0].GetAction() != "stop" || actions[1].GetAction() != "start" || actions[1].GetStart().AsTime().Before(actions[0].GetEnd().AsTime()) || len(exits) != 0 {
		t.Errorf("node actions = %+v, exits = %+v; want the stop, then the start, and no exit", actions, exits)
	}
}

// TestControlResetNode checks a reset gives the node a new container, with its copied
// file made again and without what it wrote, back on its cable, while its neighbour's
// container goes on; and that the run lists it and keeps the old container's file apart
// from the new one's.
func TestControlResetNode(t *testing.T) {
	srv := harness.Start(t)
	ctx := context.Background()
	const id = "e2e-reset"
	ping := cabledPair(t, srv, id)
	runID := currentRunID(t, srv, id)
	container := func(node string) string {
		for _, c := range dockerResources(t, srv).GetContainers() {
			if c.GetScenarioId() == id && c.GetNode() == node {
				return c.GetId()
			}
		}
		return ""
	}
	box, peer := container(boxNode), container("peer")
	runShellCommand(t, srv, id, boxNode, "echo mine > /root/written; echo changed >> /etc/app.conf")

	if _, err := srv.Control.ResetNode(ctx, connect.NewRequest(&heraclesv1.ResetNodeRequest{ScenarioId: id, Node: boxNode})); err != nil {
		t.Fatalf("ResetNode: %v", err)
	}
	if s := status(t, srv, id); s.GetPhase() != heraclesv1.Phase_PHASE_RUNNING || nodeState(s, boxNode) != "running" || nodeState(s, "peer") != "running" {
		t.Errorf("Status after ResetNode = %+v, want every node running", s)
	}
	if after := container(boxNode); after == box || after == "" || container("peer") != peer {
		t.Errorf("containers after the reset: box %s -> %s, peer %s -> %s; want box's alone replaced", box, after, peer, container("peer"))
	}
	if out := runShellCommand(t, srv, id, boxNode, "ls /root/written; echo lines=$(wc -l < /etc/app.conf)"); !strings.Contains(out, "No such file") || !strings.Contains(out, "lines=1") {
		t.Errorf("box after the reset: want its files as at the deploy, got:\n%s", out)
	}
	if out := runShellCommand(t, srv, id, "peer", ping); !strings.Contains(out, pingOK) {
		t.Errorf("ping after the reset: want no loss, got:\n%s", out)
	}

	destroy(t, srv, id)
	if a := onlyRun(t, srv, id).GetNodeActions(); len(a) != 1 || a[0].GetNode() != boxNode || a[0].GetAction() != "reset" || a[0].GetError() != "" {
		t.Errorf("node actions = %+v, want the reset", a)
	}
	for path, want := range map[string]string{
		"resets/" + boxNode + "/1/etc/app.conf": "authored\nchanged\n",
		"files/" + boxNode + "/etc/app.conf":    "authored\n",
	} {
		if got := string(download(t, srv, id, runID, path)); got != want {
			t.Errorf("%s = %q, want %q", path, got, want)
		}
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
