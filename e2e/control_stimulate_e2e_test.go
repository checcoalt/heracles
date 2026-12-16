//go:build e2e

// This file covers stimulate and observe: packets crossing a wired link
// between two nodes, and a plant publishing onto the field bus.
package e2e

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/durationpb"

	heraclesv1 "heracles/proto/gen/heracles/v1"

	"heracles/e2e/harness"
)

// shellCommandTimeout bounds one runShellCommand, the slowest command of
// the suite (a curl with --max-time 10, a 3 s capture) included.
const shellCommandTimeout = 60 * time.Second

// runShellCommand runs cmd in a shell session on scenarioID's node and
// returns its decoded output once the session ends; it fails t on an error
// frame or when the command outlives shellCommandTimeout.
func runShellCommand(t *testing.T, srv *harness.Server, scenarioID, node, cmd string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), shellCommandTimeout)
	defer cancel()
	conn, _, err := dialWS(ctx, srv.ShellURL(scenarioID, node), nil)
	if err != nil {
		t.Fatalf("dial shell websocket: %v", err)
	}
	defer func() { _ = conn.CloseNow() }()
	writeShellFrame(t, conn, shellFrame{Type: "input", Data: base64.StdEncoding.EncodeToString([]byte(cmd + "; exit\n"))})

	// One deadline for the whole command: a quiet command is not an ended one
	var output strings.Builder
	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			if ctx.Err() != nil {
				t.Fatalf("shell command %q did not end within %v; output so far: %q", cmd, shellCommandTimeout, output.String())
			}
			return output.String()
		}
		var f shellFrame
		if err := json.Unmarshal(data, &f); err != nil {
			t.Fatalf("unmarshal shell frame %q: %v", data, err)
		}
		switch f.Type {
		case "output":
			decoded, err := base64.StdEncoding.DecodeString(f.Data)
			if err != nil {
				t.Fatalf("decode output frame: %v", err)
			}
			output.Write(decoded)
		case "closed":
			return output.String()
		case "error":
			t.Fatalf("shell error frame: %s", f.Detail)
		}
	}
}

// TestControlLinkDiagnosticsReflectsRealTraffic checks LinkDiagnostics
// reports real kernel packet counters for a wired link between two
// deployed nodes: pinging across it from one node's shell moves its
// tx_packets and the peer's rx_packets, not just structurally-present zero
// counters.
func TestControlLinkDiagnosticsReflectsRealTraffic(t *testing.T) {
	srv := harness.Start(t)
	ctx := context.Background()
	const id = "e2e-link"
	const nodeA, nodeB = "a", "b"
	const ifaceA, ifaceB = "eth1", "eth1"
	const addrA, addrB = "10.77.0.1/24", "10.77.0.2/24"

	deployTopology(t, srv, id, &heraclesv1.Topology{
		Nodes: []*heraclesv1.Node{
			alpineNode(nodeA, &heraclesv1.Interface{Name: ifaceA, Address: addrA}),
			alpineNode(nodeB, &heraclesv1.Interface{Name: ifaceB, Address: addrB}),
		},
		Links: []*heraclesv1.Link{{
			A: &heraclesv1.Endpoint{Node: nodeA, Iface: ifaceA},
			B: &heraclesv1.Endpoint{Node: nodeB, Iface: ifaceB},
		}},
	})

	before, err := srv.Control.LinkDiagnostics(ctx, connect.NewRequest(&heraclesv1.LinkDiagnosticsRequest{ScenarioId: id, Node: nodeA, Iface: ifaceA}))
	if err != nil {
		t.Fatalf("LinkDiagnostics (before): %v", err)
	}

	peerIP := strings.SplitN(addrB, "/", 2)[0]
	if out := runShellCommand(t, srv, id, nodeA, "ping -c 3 -W 2 "+peerIP); !strings.Contains(out, pingOK) {
		t.Errorf("ping from %s to %s: want no loss, got:\n%s", nodeA, peerIP, out)
	}

	afterA, err := srv.Control.LinkDiagnostics(ctx, connect.NewRequest(&heraclesv1.LinkDiagnosticsRequest{ScenarioId: id, Node: nodeA, Iface: ifaceA}))
	if err != nil {
		t.Fatalf("LinkDiagnostics (node a, after): %v", err)
	}
	if afterA.Msg.GetTxPackets() <= before.Msg.GetTxPackets() {
		t.Errorf("LinkDiagnostics: node %s tx_packets = %d, want more than the pre-ping count %d", nodeA, afterA.Msg.GetTxPackets(), before.Msg.GetTxPackets())
	}

	afterB, err := srv.Control.LinkDiagnostics(ctx, connect.NewRequest(&heraclesv1.LinkDiagnosticsRequest{ScenarioId: id, Node: nodeB, Iface: ifaceB}))
	if err != nil {
		t.Fatalf("LinkDiagnostics (node b, after): %v", err)
	}
	if afterB.Msg.GetRxPackets() < 3 {
		t.Errorf("LinkDiagnostics: node %s rx_packets = %d, want at least the 3 echo requests from %s", nodeB, afterB.Msg.GetRxPackets(), nodeA)
	}
}

// tankPlantScript is a plant script whose one sensor, level, drains at
// 1.0/s from 10.0; it declares its signals in SENSORS and ACTUATORS.
const tankPlantScript = `SENSORS = ("level",)
ACTUATORS = ()


def initial():
    return {"level": 10.0}

def derivatives(state, inputs):
    return {"level": -1.0}

def outputs(state, inputs):
    return {"level": state["level"]}
`

// TestControlSignalDiagnosticsTracksPlantState checks SignalDiagnostics
// reflects a real, running physics process: a plant node's declared sensor
// value actually decreases over successive samples and its sequence number
// advances, rather than SignalDiagnostics only ever echoing the signal's
// static declaration.
func TestControlSignalDiagnosticsTracksPlantState(t *testing.T) {
	srv := harness.Start(t)
	const id = "e2e-signal"
	createScenario(t, srv, id)
	putTankScript(t, srv, id, tankPlantScript)
	putTopology(t, srv, id, tankTopology())
	deploy(t, srv, id)

	first := firstLevel(t, srv, id)
	if first.GetValue() > 10.0 || first.GetValue() <= 0 {
		t.Errorf("first level = %v, want the script's tank, draining from 10.0", first.GetValue())
	}
	var last *heraclesv1.SignalDiagnosticsResponse
	if !waitFor(10*time.Second, 100*time.Millisecond, func() bool {
		last = signalValue(t, srv, id, "level")
		return last.GetSeq() > first.GetSeq() && last.GetValue() < first.GetValue()
	}) {
		t.Fatalf("the level never fell below its first sample: first %+v, last %+v", first, last)
	}
}

// tankTopology is one node of the plant library type, tank, running
// files/tank.py every 100 ms, with the level signal declared.
func tankTopology() *heraclesv1.Topology {
	return &heraclesv1.Topology{
		Signals: []*heraclesv1.Signal{{Id: "level"}},
		Nodes: []*heraclesv1.Node{{
			Name:    "tank",
			Type:    "plant",
			Runtime: heraclesv1.Runtime_RUNTIME_PLANT,
			Plant: &heraclesv1.Plant{
				Source: &heraclesv1.Plant_Script{Script: "files/tank.py"},
				Step:   durationpb.New(100 * time.Millisecond),
			},
		}},
	}
}

// putTankScript writes files/tank.py of scenario id at its current
// revision.
func putTankScript(t *testing.T, srv *harness.Server, id, content string) {
	t.Helper()
	if _, err := srv.Management.PutScenarioFile(context.Background(), connect.NewRequest(&heraclesv1.PutScenarioFileRequest{
		ScenarioId: id, ExpectedRevision: currentRevision(t, srv, id), Path: "files/tank.py", Content: content,
	})); err != nil {
		t.Fatalf("PutScenarioFile(files/tank.py): %v", err)
	}
}

// firstLevel waits up to 10s for the level signal's first sample in
// scenario id: a deploy ends when the containers start, before the plant's
// first step.
func firstLevel(t *testing.T, srv *harness.Server, id string) *heraclesv1.SignalDiagnosticsResponse {
	t.Helper()
	var resp *heraclesv1.SignalDiagnosticsResponse
	if !waitFor(10*time.Second, 100*time.Millisecond, func() bool {
		resp = signalValue(t, srv, id, "level")
		return resp.GetSeq() > 0
	}) {
		t.Fatalf("level never sampled: last %+v", resp)
	}
	return resp
}
