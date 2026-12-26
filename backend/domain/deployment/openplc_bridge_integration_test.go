//go:build integration

package deployment

import (
	"archive/zip"
	"bufio"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"heracles/backend/adapters/docker"
	"heracles/backend/domain/medium"
	"heracles/backend/domain/medium/signalloop"
	"heracles/backend/schema"
)

// bridgeModbusPort is the Modbus TCP port the bridge's server binds in the
// tank node.
const bridgeModbusPort = "5020"

// TestOpenPLCBridgeRealImage is a Tier-4 test of the Heracles bridge: it runs
// the signal-loop medium on the host, deploys an openplc node with an io map,
// field-bus I/O and a Modbus TCP server binding, provisions it with the
// OpenPLC Editor project of testdata/openplc/tank_control -- compiled by the
// Editor the image carries, as a deploy does -- then plays the plant on the
// bus. It checks both branches of the program's hysteresis come back through
// the bridge -- the PLC's outputs on the field bus, one of them a DINT mapped
// with its type suffix, its variables over Modbus -- so the stacks and the bus
// client run over the PLC's image table end to end. It skips when Docker is unavailable.
func TestOpenPLCBridgeRealImage(t *testing.T) {
	srcDir := t.TempDir()
	zipProject(t, filepath.Join("testdata", "openplc", "tank_control"), filepath.Join(srcDir, "files", "tank_control.zip"))
	cli, err := docker.New(2 * time.Second)
	if err != nil {
		t.Skipf("docker unavailable: %v", err)
	}
	defer func() { _ = cli.Close() }()
	ctx := context.Background()
	if _, _, err := cli.ServerInfo(ctx); err != nil {
		t.Skipf("docker daemon unreachable: %v", err)
	}

	// The bus directory is world-traversable, as the session makes it: the
	// runtime runs as root without DAC_OVERRIDE.
	busDir := t.TempDir()
	if err := os.Chmod(busDir, 0o755); err != nil { // #nosec G302 -- the session's own bus directory mode.
		t.Fatal(err)
	}
	socketPath := filepath.Join(busDir, "signalloop.sock")
	busCtx, busCancel := context.WithCancel(ctx)
	defer busCancel()
	sigMgr := signalloop.Build(&schema.Scenario{Topology: schema.Topology{Nodes: []schema.Node{
		{Name: "tank", Plant: &schema.Plant{Sensors: []string{"level"}}},
		{Name: "plc", OpenPLC: &schema.OpenPLCSource{Outputs: []string{"inflow", "level_tenths"}}},
	}}}, socketPath, 64)
	go func() { _ = sigMgr.Run(busCtx) }()
	waitUntil(t, "bus front listening", func() bool {
		_, err := os.Stat(socketPath)
		return err == nil
	})
	// The bridge holds the PLC's first scan until the start instant
	if _, _, err := sigMgr.StartNodes(context.Background(), nil, 0, 0); err != nil {
		t.Fatalf("StartNodes: %v", err)
	}

	name := fmt.Sprintf("openplcbridge%d", time.Now().UnixNano())
	node := schema.Node{
		Name:    name,
		Runtime: schema.RuntimeOpenPLC,
		OpenPLC: &schema.OpenPLCSource{
			Program: "files/tank_control.zip",
			IO:      map[string]string{"level": "%ID0", "inflow": "%QD0", "pump_on": "%QX0.0", "level_tenths": "%QD1:DINT"},
			Inputs:  []string{"level"},
			Outputs: []string{"inflow", "level_tenths"},
			Step:    100 * time.Millisecond,
		},
		Protocols: []schema.ProtocolBinding{{
			Protocol: "modbus_tcp",
			Role:     "server",
			Config:   map[string]string{"port": bridgeModbusPort},
			Signals:  map[string]string{"level": "ir:0:float32", "inflow": "ir:2:float32", "pump_on": "di:0"},
		}},
	}
	mounts := sigMgr.GuestMounts(node)
	cfg := itestConfig(itestImage, runnerDir(t), "", "", openplcItestImage)
	cfg.OpenPLCCompiler = NewOpenPLCCompiler(cli, itestHome, cfg.Framework[FrameworkOpenPLC], 120*time.Second, 64<<20, 0, 20)
	mgr := NewManager(cli, testScenarioID, cfg)
	layout := Layout{Mounts: map[string][]medium.Mount{name: mounts}, SpecDir: t.TempDir()}
	if err := mgr.Deploy(ctx, []schema.Node{node}, nil, nil, layout, quiet); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	defer func() {
		if err := mgr.Teardown(ctx); err != nil {
			t.Errorf("Teardown: %v", err)
		}
	}()
	if err := mgr.ProvisionOpenPLCNodes(ctx, []schema.Node{node}, srcDir, 120*time.Second, time.Second, quiet); err != nil {
		t.Fatalf("ProvisionOpenPLCNodes: %v", err)
	}
	id, _ := mgr.ContainerID(name)
	st, err := cli.Inspect(ctx, id)
	if err != nil || st.IP == "" {
		t.Fatalf("inspect the openplc node: %+v, %v", st, err)
	}
	modbusAddr := net.JoinHostPort(st.IP, bridgeModbusPort)

	plant := dialBus(t, socketPath)
	defer func() { _ = plant.Close() }()
	for _, c := range []struct {
		level  float64
		pumpOn bool
		inflow float64
	}{
		{level: 8, pumpOn: false, inflow: 0}, // above the band: the pump stops
		{level: 2, pumpOn: true, inflow: 2},  // below it: the pump runs
	} {
		plant.set(t, "level", c.level)
		waitUntil(t, fmt.Sprintf("inflow %v on the field bus at level %v", c.inflow, c.level), func() bool {
			return sigMgr.Read()["inflow"].Value == c.inflow
		})
		waitUntil(t, fmt.Sprintf("level_tenths %v (a DINT) on the field bus", c.level*10), func() bool {
			return sigMgr.Read()["level_tenths"].Value == c.level*10
		})
		waitUntil(t, fmt.Sprintf("level %v and pump %v over Modbus", c.level, c.pumpOn), func() bool {
			level, pump, err := readTank(ctx, modbusAddr)
			return err == nil && level == c.level && pump == c.pumpOn
		})
	}
}

// zipProject zips the project folder dir into the archive at dest, under one
// top folder as the Editor's own export lays it out.
func zipProject(t *testing.T, dir, dest string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(dest), 0o750); err != nil {
		t.Fatal(err)
	}
	out, err := os.Create(dest) // #nosec G304 -- a path under the test's own temporary directory.
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = out.Close() }()
	w := zip.NewWriter(out)
	if err := w.AddFS(os.DirFS(filepath.Dir(dir))); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
}

// busClient plays the plant: it publishes onto the signal-loop front.
type busClient struct {
	conn net.Conn
	r    *bufio.Reader
}

// dialBus connects to the signal-loop front at path.
func dialBus(t *testing.T, path string) *busClient {
	t.Helper()
	var d net.Dialer
	conn, err := d.DialContext(context.Background(), "unix", path)
	if err != nil {
		t.Fatalf("dial the bus: %v", err)
	}
	return &busClient{conn: conn, r: bufio.NewReader(conn)}
}

// set publishes id=v, failing the test unless the front accepts it.
func (b *busClient) set(t *testing.T, id string, v float64) {
	t.Helper()
	if _, err := fmt.Fprintf(b.conn, "SET_ALL %s=%v\n", id, v); err != nil {
		t.Fatalf("publish %s: %v", id, err)
	}
	line, err := b.r.ReadString('\n')
	if err != nil || strings.TrimSpace(line) != "OK" {
		t.Fatalf("publish %s: %q, %v", id, line, err)
	}
}

// Close releases the connection.
func (b *busClient) Close() error { return b.conn.Close() }

// readTank reads the level (input registers 0-1, a big-endian float) and the
// pump state (discrete input 0) the bridge's Modbus server publishes.
func readTank(ctx context.Context, addr string) (float64, bool, error) {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return 0, false, err
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
	regs, err := modbusRead(conn, 1, 0x04, 0, 2)
	if err != nil {
		return 0, false, err
	}
	bits, err := modbusRead(conn, 2, 0x02, 0, 1)
	if err != nil {
		return 0, false, err
	}
	level := float64(math.Float32frombits(binary.BigEndian.Uint32(regs)))
	return level, bits[0]&1 == 1, nil
}

// modbusRead issues one Modbus TCP read (function fc, count items from
// start, unit 1) and returns the reply's data bytes.
func modbusRead(conn net.Conn, tid uint16, fc byte, start, count uint16) ([]byte, error) {
	req := make([]byte, 12)
	binary.BigEndian.PutUint16(req[0:], tid)
	binary.BigEndian.PutUint16(req[4:], 6)
	req[6], req[7] = 1, fc
	binary.BigEndian.PutUint16(req[8:], start)
	binary.BigEndian.PutUint16(req[10:], count)
	if _, err := conn.Write(req); err != nil {
		return nil, err
	}
	head := make([]byte, 9)
	if _, err := io.ReadFull(conn, head); err != nil {
		return nil, err
	}
	if head[7] != fc {
		return nil, fmt.Errorf("modbus exception 0x%02x", head[8])
	}
	data := make([]byte, head[8])
	_, err := io.ReadFull(conn, data)
	return data, err
}
