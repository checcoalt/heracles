//go:build e2e

// This file covers a CAN bus while its members come and go.
package e2e

import (
	"context"
	"fmt"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/durationpb"

	heraclesv1 "heracles/proto/gen/heracles/v1"

	"heracles/e2e/harness"
)

// canTalkerScript is the controller script of the node %[1]s of a CAN bus: through one
// socket, opened once, it sends a numbered frame with identifier %[2]d at every scan and
// follows the numbers of identifier %[3]d. Its signals are how many of those it heard and
// how many were missing, repeated or out of order.
const canTalkerScript = `import socket
import struct

INPUTS = ()
OUTPUTS = ("%[1]s_heard", "%[1]s_lost")

FRAME = struct.Struct("=IB3x8s")
bus = None
sent = heard = lost = 0
expected = None


def connect():
    s = socket.socket(socket.AF_CAN, socket.SOCK_RAW, socket.CAN_RAW)
    try:
        s.bind(("can0",))
    except OSError:  # the node is not on its bus yet
        s.close()
        return None
    s.setblocking(False)
    return s


def scan(io, dt):
    global bus, sent, heard, lost, expected
    if bus is None:
        bus = connect()
        return
    bus.send(FRAME.pack(%[2]d, 4, struct.pack("=I", sent)))
    sent += 1
    while True:
        try:
            can_id, _, data = FRAME.unpack(bus.recv(FRAME.size))
        except BlockingIOError:
            break
        if can_id != %[3]d:
            continue
        number = struct.unpack("=I", data[:4])[0]
        heard += 1
        lost += expected is not None and number != expected
        expected = number + 1
    io.bus.write("%[1]s_heard", float(heard))
    io.bus.write("%[1]s_lost", float(lost))
`

// TestControlCANBusSurvivesARestartedMember checks two nodes of a CAN bus go on talking on
// the sockets they have, with no frame lost, while a third is stopped and started again,
// and that the third is back on the bus.
func TestControlCANBusSurvivesARestartedMember(t *testing.T) {
	srv := harness.Start(t)
	ctx := context.Background()
	const id = "e2e-can-restart"
	const idA, idB, idC = 0x100, 0x101, 0x102
	createScenario(t, srv, id)
	topology := &heraclesv1.Topology{Buses: []*heraclesv1.Bus{{Name: "canbus-01"}}}
	for _, n := range []struct {
		name       string
		own, heard int
	}{{"a", idA, idB}, {"b", idB, idA}, {"c", idC, idA}} {
		script := "files/" + n.name + ".py"
		putFile(t, srv, id, script, fmt.Sprintf(canTalkerScript, n.name, n.own, n.heard))
		topology.Nodes = append(topology.Nodes, &heraclesv1.Node{
			Name:       n.name,
			Runtime:    "controller",
			Controller: &heraclesv1.Controller{Script: script, Step: durationpb.New(20 * time.Millisecond)},
			Interfaces: []*heraclesv1.Interface{{Name: "can0", Can: true}},
		})
		topology.Buses[0].Members = append(topology.Buses[0].Members, &heraclesv1.Endpoint{Node: n.name, Iface: "can0"})
	}
	putTopology(t, srv, id, topology)
	deploy(t, srv, id)

	// hearing waits until each of nodes has heard 50 frames more
	hearing := func(when string, nodes ...string) {
		t.Helper()
		for _, node := range nodes {
			from := signalValue(t, srv, id, node+"_heard").GetValue()
			t.Logf("%s: %s has heard %v frames", when, node, from)
			waitSignal(t, srv, id, node+"_heard", 30*time.Second, func(v float64) bool { return v >= from+50 })
		}
	}
	hearing("after the deploy", "a", "b", "c")
	if _, err := srv.Control.StopNode(ctx, connect.NewRequest(&heraclesv1.StopNodeRequest{ScenarioId: id, Node: "c"})); err != nil {
		t.Fatalf("StopNode: %v", err)
	}
	hearing("with c stopped", "a", "b")
	stopped := signalValue(t, srv, id, "c_heard").GetSeq()
	if _, err := srv.Control.RestartNode(ctx, connect.NewRequest(&heraclesv1.RestartNodeRequest{ScenarioId: id, Node: "c"})); err != nil {
		t.Fatalf("RestartNode: %v", err)
	}
	hearing("with c back", "a", "b")
	if !waitFor(30*time.Second, 500*time.Millisecond, func() bool {
		c := signalValue(t, srv, id, "c_heard")
		return c.GetSeq() != stopped && c.GetValue() > 0
	}) {
		t.Errorf("c hears nothing after its start: %+v", signalValue(t, srv, id, "c_heard"))
	}
	for _, node := range []string{"a", "b"} {
		if lost := signalValue(t, srv, id, node+"_lost"); lost.GetValue() != 0 {
			t.Errorf("%s missed frames: %+v", node, lost)
		}
	}
	destroy(t, srv, id)
}
