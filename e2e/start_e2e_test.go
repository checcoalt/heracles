//go:build e2e

// This file covers the synchronized start of the simulated nodes: every
// plant, controller and openplc node takes its first step at the start
// instant the run records, a node restarted mid-run rejoins its grid, and
// the nodes' protocol stacks start at that instant.
package e2e

import (
	"context"
	"encoding/binary"
	"net"
	"regexp"
	"strconv"
	"testing"
	"time"

	"connectrpc.com/connect"

	heraclesv1 "heracles/proto/gen/heracles/v1"

	"heracles/e2e/harness"
)

// startTolerance bounds how late a node may wake for a grid instant: the
// runner sleeps to it on CLOCK_MONOTONIC, so only scheduling delays it.
const startTolerance = 20 * time.Millisecond

// firstStep is one node's "first step" log line, every field in
// CLOCK_MONOTONIC nanoseconds.
type firstStep struct {
	start, grid, at int64
}

// firstStepLine matches the runner's text-format "first step" line.
var firstStepLine = regexp.MustCompile(`msg="first step" node=(\S+) start_ns=(\d+) grid_ns=(\d+) at_ns=(\d+)`)

// firstSteps returns every "first step" line node has logged, oldest first.
func firstSteps(t *testing.T, srv *harness.Server, id, node string) []firstStep {
	t.Helper()
	stream, err := srv.Control.Logs(context.Background(), connect.NewRequest(&heraclesv1.LogsRequest{ScenarioId: id, Node: node}))
	if err != nil {
		t.Fatalf("Logs(%s): %v", node, err)
	}
	var steps []firstStep
	for stream.Receive() {
		m := firstStepLine.FindStringSubmatch(stream.Msg().GetText())
		if m == nil || m[1] != node {
			continue
		}
		var f [3]int64
		for i := range f {
			if f[i], err = strconv.ParseInt(m[i+2], 10, 64); err != nil {
				t.Fatalf("first step line %q: %v", m[0], err)
			}
		}
		steps = append(steps, firstStep{start: f[0], grid: f[1], at: f[2]})
	}
	return steps
}

// waitFirstSteps waits until node has logged at least n first steps.
func waitFirstSteps(t *testing.T, srv *harness.Server, id, node string, n int) []firstStep {
	t.Helper()
	var steps []firstStep
	if !waitFor(60*time.Second, time.Second, func() bool {
		steps = firstSteps(t, srv, id, node)
		return len(steps) >= n
	}) {
		t.Fatalf("node %s logged %d first steps, want %d", node, len(steps), n)
	}
	return steps
}

// recordedStart returns the start instant scenario id's run records, in
// CLOCK_MONOTONIC nanoseconds and on the wall clock.
func recordedStart(t *testing.T, srv *harness.Server, id string) (int64, time.Time) {
	t.Helper()
	list, err := srv.Control.ListObservedRuns(context.Background(), connect.NewRequest(&heraclesv1.ListObservedRunsRequest{ScenarioId: id}))
	if err != nil || len(list.Msg.GetRuns()) != 1 {
		t.Fatalf("ListObservedRuns = %+v, %v; want the one run", list, err)
	}
	start := list.Msg.GetRuns()[0].GetStart()
	if start == nil || start.GetMonotonicNs() <= 0 || start.GetAt() == nil {
		t.Fatalf("run start = %+v, want the instant on both clocks", start)
	}
	return start.GetMonotonicNs(), start.GetAt().AsTime()
}

// checkOnStart checks a node ready in time took its first step at the
// recorded start itself, within startTolerance.
func checkOnStart(t *testing.T, node string, step firstStep, start int64) {
	t.Helper()
	if step.start != start || step.grid != start {
		t.Fatalf("%s first step = %+v, want it due at the recorded start %d", node, step, start)
	}
	if late := step.at - step.grid; late < 0 || late > startTolerance.Nanoseconds() {
		t.Fatalf("%s woke %v after its grid instant, want within [0, %v]", node, time.Duration(late), startTolerance)
	}
}

// TestSimulatedNodesStartTogether deploys two plants stepping every 100 ms
// and a controller stepping every 200 ms, checks all three take their first
// step at the instant the run records, then restarts one plant and checks
// it rejoins the same grid rather than starting a new phase.
func TestSimulatedNodesStartTogether(t *testing.T) {
	srv := harness.Start(t, harness.WithTutorials(fixtureTutorials))
	const id = "e2e-synchronized-start"
	tryTemplate(t, srv, id, "coupled-processes")
	start, _ := recordedStart(t, srv, id)
	for _, node := range []string{"tank-a", "tank-b", "plc"} {
		checkOnStart(t, node, waitFirstSteps(t, srv, id, node, 1)[0], start)
	}

	if _, err := srv.Control.RestartNode(context.Background(), connect.NewRequest(&heraclesv1.RestartNodeRequest{ScenarioId: id, Node: "tank-b"})); err != nil {
		t.Fatalf("RestartNode: %v", err)
	}
	// A restarted container keeps its log: the new line follows the first
	rejoined := waitFirstSteps(t, srv, id, "tank-b", 2)
	last := rejoined[len(rejoined)-1]
	const period = int64(100 * time.Millisecond)
	if last.start != start || last.grid <= start || (last.grid-start)%period != 0 {
		t.Fatalf("restarted tank-b first step = %+v, want a later instant of the grid %d + k*%d", last, start, period)
	}
	if late := last.at - last.grid; late < 0 || late > startTolerance.Nanoseconds() {
		t.Fatalf("restarted tank-b woke %v after its grid instant", time.Duration(late))
	}
}

// TestOpenPLCBridgeStartsWithThePlant deploys a plant and an openplc node
// and checks the bridge -- whose start_loop holds the PLC's first scan --
// takes its first step at the run's start instant together with the plant,
// and that the loop still closes.
func TestOpenPLCBridgeStartsWithThePlant(t *testing.T) {
	srv := harness.Start(t, harness.WithTutorials(fixtureTutorials))
	const id = "e2e-synchronized-start-openplc"
	tryTemplate(t, srv, id, "openplc-plc")
	start, _ := recordedStart(t, srv, id)
	for _, node := range []string{"tank", "plc"} {
		checkOnStart(t, node, waitFirstSteps(t, srv, id, node, 1)[0], start)
	}
	waitSignal(t, srv, id, "level", 180*time.Second, near(0.5, 0.01))
}

// modbusTCPPort is the port the on-the-network template's PLC serves on.
const modbusTCPPort = 502

// firstExchangeBound bounds how long after the start instant a Modbus client
// reads its server for the first time: both stacks start at that instant and
// a refused connect is retried within a fraction of it.
const firstExchangeBound = time.Second

// clockSkew absorbs the gap between the wall-clock reading of the start
// instant and the capture's own timestamps.
const clockSkew = 20 * time.Millisecond

// tcpSegment reports an Ethernet frame's IPv4 TCP source and destination
// addresses and ports and its payload length; ok is false for anything else.
func tcpSegment(frame []byte) (src, dst net.IP, srcPort, dstPort uint16, payload int, ok bool) {
	const ethHeader = 14
	if len(frame) < ethHeader+20 || binary.BigEndian.Uint16(frame[12:14]) != 0x0800 {
		return nil, nil, 0, 0, 0, false
	}
	ip := frame[ethHeader:]
	ihl := int(ip[0]&0x0f) * 4
	if ip[9] != 6 || len(ip) < ihl+20 {
		return nil, nil, 0, 0, 0, false
	}
	tcp := ip[ihl:]
	total := int(binary.BigEndian.Uint16(ip[2:4]))
	dataOffset := int(tcp[12]>>4) * 4
	return net.IP(ip[12:16]), net.IP(ip[16:20]), binary.BigEndian.Uint16(tcp[0:2]), binary.BigEndian.Uint16(tcp[2:4]), total - ihl - dataOffset, true
}

// TestModbusStacksStartAtTheStart deploys the on-the-network template -- a
// PLC serving Modbus TCP and an HMI polling it every second across a switch
// -- and checks, on the HMI's link capture, that the HMI sends nothing to
// the PLC's Modbus port before the start instant and reads it for the first
// time within firstExchangeBound of it.
func TestModbusStacksStartAtTheStart(t *testing.T) {
	srv := harness.Start(t, harness.WithTutorials(fixtureTutorials))
	const id = "e2e-synchronized-start-modbus"
	tryTemplate(t, srv, id, "on-the-network")
	_, start := recordedStart(t, srv, id)
	runID := currentRunID(t, srv, id)
	// Capture a fixed window: up to the start and five HMI polls past it
	time.Sleep(time.Until(start) + 5*time.Second)
	destroy(t, srv, id)

	plc, hmi := net.ParseIP("10.0.1.10").To4(), net.ParseIP("10.0.1.20").To4()
	var firstSent, firstRead time.Time
	for _, f := range pcapFrames(t, download(t, srv, id, runID, "pcap/hmi/eth1-000001.pcap")) {
		src, dst, srcPort, dstPort, payload, ok := tcpSegment(f.data)
		if !ok {
			continue
		}
		if firstSent.IsZero() && src.Equal(hmi) && dst.Equal(plc) && dstPort == modbusTCPPort {
			firstSent = f.at
		}
		if firstRead.IsZero() && src.Equal(plc) && srcPort == modbusTCPPort && payload > 0 {
			firstRead = f.at
		}
	}
	if firstSent.IsZero() || firstRead.IsZero() {
		t.Fatalf("the HMI's capture holds no Modbus exchange with the PLC: first sent %v, first read %v", firstSent, firstRead)
	}
	t.Logf("start %v: the HMI first dialled the PLC %v after it and read it %v after it", start, firstSent.Sub(start), firstRead.Sub(start))
	if firstSent.Before(start.Add(-clockSkew)) {
		t.Errorf("the HMI dialled the PLC %v before the start instant: its stack started early", start.Sub(firstSent))
	}
	if late := firstRead.Sub(start); late > firstExchangeBound {
		t.Errorf("the HMI first read the PLC %v after the start instant, want within %v", late, firstExchangeBound)
	}
}
