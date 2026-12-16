//go:build integration

package deployment

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"heracles/backend/adapters/docker"
	"heracles/backend/adapters/socketcan"
	"heracles/backend/domain/medium/canbus"
	"heracles/backend/domain/scenario"
	"heracles/backend/schema"
)

// canFieldLineRe extracts a structured PLANT/PLC log line's time and a named
// field's value (see runners/node-runner/src/runner/logging_setup.py's _TextFormatter,
// whose output is `time=... level=... msg="io" ... <field>=...`).
func canFieldLineRe(field string) *regexp.Regexp {
	return regexp.MustCompile(`\btime=(\S+).*\b` + regexp.QuoteMeta(field) + `=(\S+)`)
}

// ioCountSample is one snapshot of a logged field: when it was logged and its
// value.
type ioCountSample struct {
	at    time.Time
	count float64
}

// canFieldSamples parses every "<field>=" snapshot line out of a node's raw
// log output, in the order Docker returns them (chronological).
func canFieldSamples(t *testing.T, logs, field string) []ioCountSample {
	t.Helper()
	re := canFieldLineRe(field)
	var samples []ioCountSample
	for _, line := range strings.Split(logs, "\n") {
		m := re.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		at, err := time.Parse(time.RFC3339Nano, m[1])
		if err != nil {
			continue
		}
		count, err := strconv.ParseFloat(m[2], 64)
		if err != nil {
			continue
		}
		samples = append(samples, ioCountSample{at: at, count: count})
	}
	return samples
}

// gatewayScript is the CANopen master's controller: it does nothing itself.
// The node-runner requires a controller (or plant) block for any node it
// runs, and the master's SDO polls land in the node's IO regardless, which
// is what the IO snapshot log the tests read reports.
const gatewayScript = `"""Passive CANopen master: the protocol stack fills its IO."""


def scan(io, dt):
    pass
`

// TestCANBusCanopenDeliversOverRealVcan is a Tier-4 test: a controller
// ("sensor") bumps a counter into its own "level" output and publishes it
// over a CANopen slave binding; an HMI node ("gateway") on the same two-
// member CAN bus polls it as a CANopen master. Both run as real containers,
// wired by the real chain a scenario author never touches directly:
//
//  1. the scenario authors "bus: canbus-01" (sensor) and "bus: canbus-01,
//     target: sensor" (gateway) -- never a vcan interface name or a numeric
//     CANopen node id (see domain/scenario/validate.go's
//     validateCanopenBusRefs);
//  2. deployment.compileSpec (runnerspec.go's resolveCanopenConfig) resolves
//     that into the concrete vcan0 / node id 1 the runner actually opens;
//  3. domain/medium/canbus.Manager, driven here exactly as
//     orchestration/session.go drives it in production, creates a real vcan
//     interface inside each container's network namespace and relays raw
//     CAN frames between them;
//  4. the runner's canopen_stack.py (Python's `canopen` library) speaks real
//     CANopen SDO over that interface.
//
// If any link in that chain were wrong -- a bad bus index, a node id that
// does not match the slave's, a relay that never forwards -- the gateway
// would never see the sensor's value advance. It needs root and the vcan
// kernel module (same requirement as adapters/socketcan's own
// client_integration_test.go), and skips when Docker is unavailable.
func TestCANBusCanopenDeliversOverRealVcan(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("CAN bus integration test needs root to create vcan interfaces")
	}

	cli, err := docker.New(2 * time.Second)
	if err != nil {
		t.Skipf("docker unavailable: %v", err)
	}
	defer func() { _ = cli.Close() }()
	ctx := context.Background()
	if err := cli.Ping(ctx); err != nil {
		t.Skipf("docker daemon unreachable: %v", err)
	}

	suffix := strconv.FormatInt(time.Now().UnixNano(), 10)
	sensorName, gatewayName := "heraclessensor"+suffix, "heraclesgateway"+suffix

	srcDir := t.TempDir()
	filesDir := filepath.Join(srcDir, "files")
	if err := os.MkdirAll(filesDir, 0o750); err != nil {
		t.Fatalf("create fixture files dir: %v", err)
	}
	const sensorScript = `"""Bumps a counter every scan; published over CANopen SDO."""

_count = 0.0


def scan(io, dt):
    global _count
    _count += 1.0
    io.data.write("level", _count)
`
	if err := os.WriteFile(filepath.Join(filesDir, "sensor.py"), []byte(sensorScript), 0o640); err != nil {
		t.Fatalf("write sensor.py fixture: %v", err)
	}
	if err := os.WriteFile(filepath.Join(filesDir, "gateway.py"), []byte(gatewayScript), 0o640); err != nil {
		t.Fatalf("write gateway.py fixture: %v", err)
	}

	const canBusName = "canbus-01"
	sensorNode := schema.Node{
		Name:       sensorName,
		Runtime:    schema.RuntimeController,
		Controller: &schema.Controller{Script: "files/sensor.py", Step: 50 * time.Millisecond},
		Protocols: []schema.ProtocolBinding{{
			Protocol: scenario.CanopenProtocol,
			Role:     scenario.CanopenRoleSlave,
			Config:   map[string]string{"bus": canBusName, "interval": "0.2"},
			Signals:  map[string]string{"level": "sdo:0x2000"},
		}},
	}
	gatewayNode := schema.Node{
		Name:       gatewayName,
		Runtime:    schema.RuntimeController,
		Controller: &schema.Controller{Script: "files/gateway.py", Step: 50 * time.Millisecond},
		Protocols: []schema.ProtocolBinding{{
			Protocol: scenario.CanopenProtocol,
			Role:     scenario.CanopenRoleMaster,
			Config:   map[string]string{"bus": canBusName, "target": sensorName, "interval": "0.2"},
			Signals:  map[string]string{"level": "sdo:0x2000"},
		}},
	}
	buses := []schema.Bus{{Name: canBusName, Kind: schema.BusKindCAN, Members: []string{sensorName, gatewayName}}}

	config := itestConfig(itestImage, runnerDir(t), "", "", "")
	config.Logging.IOSnapshotIntervalMs = 200
	mgr := NewManager(cli, testScenarioID, config)
	layout := Layout{Mounts: startedSignalBus(t, []schema.Node{sensorNode, gatewayNode}), SrcDir: srcDir, SpecDir: t.TempDir()}
	if err := mgr.Deploy(ctx, []schema.Node{sensorNode, gatewayNode}, nil, buses, layout, nil); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	defer func() {
		if err := mgr.Teardown(ctx); err != nil {
			t.Errorf("Teardown nodes: %v", err)
		}
	}()

	netnsByNode, err := mgr.Namespaces(ctx, []string{sensorName, gatewayName})
	if err != nil {
		t.Fatalf("Namespaces: %v", err)
	}
	canMgr := canbus.NewManager(&socketcan.Client{}, buses, 500_000, 64, 100*time.Millisecond, nil)
	if err := canMgr.Attach(t.Context(), netnsByNode, nil); err != nil {
		t.Fatalf("attach CAN bus: %v", err)
	}
	defer func() {
		if err := canMgr.Teardown(t.Context()); err != nil {
			t.Errorf("Teardown CAN bus: %v", err)
		}
	}()

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() { _ = canMgr.Run(runCtx) }()

	gatewayID, ok := mgr.ContainerID(gatewayName)
	if !ok {
		t.Fatal("gateway container id not found after deploy")
	}

	// Let both stacks connect and exchange several 200ms-interval SDO
	// round trips (slave publish, master poll), then read what the
	// gateway's own IO snapshot log actually observed.
	time.Sleep(2 * time.Second)
	const window = 10 * time.Second
	time.Sleep(window)

	r, err := cli.Logs(ctx, gatewayID, false, 200)
	if err != nil {
		t.Fatalf("Logs: %v", err)
	}
	data, err := io.ReadAll(r)
	_ = r.Close()
	if err != nil {
		t.Fatalf("read logs: %v", err)
	}
	samples := canFieldSamples(t, string(data), "level")
	if len(samples) == 0 {
		t.Fatalf("gateway never observed \"level\" over CANopen -- vcan wiring, node id, or SDO resolution is broken\nlogs:\n%s", data)
	}

	var advanced bool
	for i := 1; i < len(samples); i++ {
		if samples[i].count > samples[i-1].count {
			advanced = true
			break
		}
	}
	if !advanced {
		t.Fatalf("gateway's \"level\" never advanced over %s -- the sensor's counter is moving but its published value is not reaching the gateway: %+v", window, samples)
	}
}
