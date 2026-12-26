//go:build e2e

// This file covers stimulate and observe: packets crossing a wired link
// between two nodes, and a plant publishing onto the field bus.
package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/coder/websocket"
	"google.golang.org/protobuf/types/known/durationpb"

	heraclesv1 "heracles/proto/gen/heracles/v1"

	"heracles/e2e/harness"
)

// shellCommandTimeout bounds one runShellCommand, the slowest command of
// the suite (a curl with --max-time 10, a 3 s capture) included.
const shellCommandTimeout = 60 * time.Second

// runShellCommand runs cmd in a shell session on scenarioID's node, in a terminal
// of 33 rows and 101 columns, and returns its output once the session ends; it
// fails t on an error or when the command outlives shellCommandTimeout.
func runShellCommand(t *testing.T, srv *harness.Server, scenarioID, node, cmd string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), shellCommandTimeout)
	defer cancel()
	conn := dialNodeSocket(t, srv.ShellURL(scenarioID, node))
	defer func() { _ = conn.CloseNow() }()
	if err := conn.Write(ctx, websocket.MessageText, []byte(`{"rows":33,"cols":101}`)); err != nil {
		t.Fatalf("set the terminal's size: %v", err)
	}
	typeInShell(t, conn, cmd+"; exit\n")

	// One deadline for the whole command: a quiet command is not an ended one
	var output strings.Builder
	for {
		typ, data, err := conn.Read(ctx)
		if ctx.Err() != nil {
			t.Fatalf("shell command %q did not end within %v; output so far: %q", cmd, shellCommandTimeout, output.String())
		}
		if err != nil {
			return output.String()
		}
		if typ == websocket.MessageText {
			t.Fatalf("shell command %q: %s", cmd, data)
		}
		output.Write(data)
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

// TestControlReadSignalsTracksPlantState checks ReadSignals reflects a real, running
// physics process: a plant node's declared sensor value actually decreases over
// successive reads while the number of its writes grows.
func TestControlReadSignalsTracksPlantState(t *testing.T) {
	srv := harness.Start(t)
	const id = "e2e-signal"
	createScenario(t, srv, id)
	putTankScript(t, srv, id, tankPlantScript)
	putTopology(t, srv, id, tankTopology())
	deploy(t, srv, id)

	first := firstLevel(t, srv, id)
	if first.GetWriter() != "tank" {
		t.Errorf("writer of level = %q, want tank", first.GetWriter())
	}
	if first.GetValue() > 10.0 || first.GetValue() <= 0 {
		t.Errorf("first level = %v, want the script's tank, draining from 10.0", first.GetValue())
	}
	var last *heraclesv1.SignalValue
	if !waitFor(10*time.Second, 100*time.Millisecond, func() bool {
		last = signalValue(t, srv, id, "level")
		return last.GetSeq() > first.GetSeq() && last.GetValue() < first.GetValue()
	}) {
		t.Fatalf("the level never fell below its first sample: first %+v, last %+v", first, last)
	}
}

// twinPlantScript is a plant script whose two sensors are always equal within a step.
const twinPlantScript = `SENSORS = ("level", "twin")
ACTUATORS = ()


def initial():
    return {"level": 0.0}

def derivatives(state, inputs):
    return {"level": 1.0}

def outputs(state, inputs):
    return {"level": state["level"], "twin": state["level"]}
`

// TestControlSignalsOfOneInstant checks two signals a plant writes together are equal in
// every answer of ReadSignals and in every line the run records.
func TestControlSignalsOfOneInstant(t *testing.T) {
	srv := harness.Start(t)
	const id = "e2e-instant"
	createScenario(t, srv, id)
	putTankScript(t, srv, id, twinPlantScript)
	topology := tankTopology()
	topology.Nodes[0].Plant.Step = durationpb.New(time.Millisecond)
	putTopology(t, srv, id, topology)
	deploy(t, srv, id)
	runID := currentRunID(t, srv, id)
	firstLevel(t, srv, id)

	for i := range 2000 {
		resp, err := srv.Control.ReadSignals(context.Background(), connect.NewRequest(&heraclesv1.ReadSignalsRequest{ScenarioId: id}))
		if err != nil {
			t.Fatalf("ReadSignals: %v", err)
		}
		level, twin := resp.Msg.GetSignals()["level"], resp.Msg.GetSignals()["twin"]
		if level.GetValue() != twin.GetValue() || level.GetSeq() != twin.GetSeq() {
			t.Fatalf("read %d: level %+v and twin %+v are of different steps", i, level, twin)
		}
	}
	destroy(t, srv, id)

	lines := strings.Split(strings.TrimSpace(string(download(t, srv, id, runID, "signals-000001.jsonl"))), "\n")
	for _, line := range lines {
		var tick struct {
			Values map[string]struct {
				Value float64
				Seq   uint64
			}
		}
		if err := json.Unmarshal([]byte(line), &tick); err != nil {
			t.Fatalf("decode %q: %v", line, err)
		}
		if tick.Values["level"] != tick.Values["twin"] {
			t.Fatalf("a recorded line holds two steps: %s", line)
		}
	}
	t.Logf("%d recorded lines, each of one step", len(lines))
}

// drainedTankScript is a plant whose level falls unless its inflow is open, and
// levelControlScript the controller that opens it, with the name it reads the level by left to fill.
const (
	drainedTankScript = `SENSORS = ("level",)
ACTUATORS = ("inflow",)


def initial():
    return {"level": 1.0}

def derivatives(state, inputs):
    return {"level": inputs["inflow"] - 0.1}

def outputs(state, inputs):
    return {"level": state["level"]}
`
	levelControlScript = `INPUTS = ("%[1]s",)
OUTPUTS = ("inflow",)


def scan(io, dt):
    io.bus.write("inflow", 1.0 if io.bus.read("%[1]s") < 2.0 else 0.0)
`
)

// TestControlScriptsNameTheSignals checks a plant and its controller deploy with the
// signals their scripts name and nothing else said: the check names the controller
// whose script mistypes one, and once corrected each node writes its signal, the
// controller moves the plant, and the run records both.
func TestControlScriptsNameTheSignals(t *testing.T) {
	srv := harness.Start(t)
	const id = "e2e-script-signals"
	createScenario(t, srv, id)
	putTankScript(t, srv, id, drainedTankScript)
	putFile(t, srv, id, "files/plc.py", fmt.Sprintf(levelControlScript, "levl"))
	topology := tankTopology()
	topology.Nodes = append(topology.Nodes, &heraclesv1.Node{
		Name:       "plc",
		Runtime:    "controller",
		Controller: &heraclesv1.Controller{Script: "files/plc.py", Step: durationpb.New(100 * time.Millisecond)},
	})
	putTopology(t, srv, id, topology)
	problems := checkScenario(t, srv, id)
	if len(problems) != 1 || problems[0].GetCode() != "signal_unwritten" || problems[0].GetTarget().GetName() != "plc" ||
		problems[0].GetTarget().GetField() != "levl" || problems[0].GetSeverity() != heraclesv1.ProblemSeverity_PROBLEM_SEVERITY_WARNING {
		t.Fatalf("problems = %+v, want a warning about levl of plc, which no node writes", problems)
	}

	putFile(t, srv, id, "files/plc.py", fmt.Sprintf(levelControlScript, "level"))
	deploy(t, srv, id)
	runID := currentRunID(t, srv, id)
	waitSignal(t, srv, id, "level", 20*time.Second, func(v float64) bool { return v > 1.5 })
	for signal, writer := range map[string]string{"level": "tank", "inflow": "plc"} {
		if got := signalValue(t, srv, id, signal); got.GetWriter() != writer || got.GetSeq() == 0 {
			t.Errorf("%s = %+v, want it written by %s", signal, got, writer)
		}
	}
	destroy(t, srv, id)
	recorded := string(download(t, srv, id, runID, "signals-000001.jsonl"))
	if !strings.Contains(recorded, `"level":`) || !strings.Contains(recorded, `"inflow":`) {
		t.Errorf("the run records %q, want level and inflow", recorded[:min(len(recorded), 300)])
	}
}

// tankTopology is one node of the plant library type, tank, running
// files/tank.py every 100 ms.
func tankTopology() *heraclesv1.Topology {
	return &heraclesv1.Topology{
		Nodes: []*heraclesv1.Node{{
			Name:    "tank",
			Runtime: "plant",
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
		ScenarioId: id, ExpectedRevision: currentRevision(t, srv, id), Path: "files/tank.py", Content: []byte(content),
	})); err != nil {
		t.Fatalf("PutScenarioFile(files/tank.py): %v", err)
	}
}

// firstLevel waits up to 10s for the level signal's first sample in
// scenario id: a deploy ends when the containers start, before the plant's
// first step.
func firstLevel(t *testing.T, srv *harness.Server, id string) *heraclesv1.SignalValue {
	t.Helper()
	var resp *heraclesv1.SignalValue
	if !waitFor(10*time.Second, 100*time.Millisecond, func() bool {
		resp = signalValue(t, srv, id, "level")
		return resp.GetSeq() > 0
	}) {
		t.Fatalf("level never sampled: last %+v", resp)
	}
	return resp
}
