//go:build integration

package deployment

import (
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"heracles/backend/adapters/docker"
	"heracles/backend/adapters/netlink"
	"heracles/backend/domain/medium/ethernet"
	"heracles/backend/domain/scenario"
	"heracles/backend/schema"
)

// gooseStopTimeout is how long a stopped node may take to exit before Docker
// kills it; a GOOSE stack that deadlocks on stop runs into it.
const gooseStopTimeout = 10 * time.Second

// gooseEndpoint is the GoCB identity of one GOOSE publisher of these tests.
func gooseEndpoint(dstMAC, appid, ld string) map[string]string {
	return map[string]string{
		"iface":       "eth1",
		"dst_mac":     dstMAC,
		"appid":       appid,
		"gocbref":     ld + "/LLN0$GO$gcb01",
		"dataset_ref": ld + "/LLN0$ds01",
	}
}

// The two GOOSE control blocks the openplc tests exchange: the controller's
// level and the PLC's pump command. Their APPIDs differ from the goose_icd
// fixture model's own control blocks.
var (
	ctlGoCB = gooseEndpoint("01:0c:cd:01:00:22", "8194", "CTLLD0")
	plcGoCB = gooseEndpoint("01:0c:cd:01:00:21", "8193", "PLCLD0")
)

// gooseLevelScript drives the PLC's level over GOOSE: 8 for two seconds, then
// 2, so the tank program's hysteresis turns the pump off and on.
const gooseLevelScript = `"""Drives the PLC's level over GOOSE: 8, then 2, every two seconds."""

import time


def scan(io, dt):
    io.data.write("level", 8.0 if int(time.monotonic() / 2.0) % 2 == 0 else 2.0)
`

// gooseOpenPLCEnv is a deployed openplc node and controller wired by one link.
type gooseOpenPLCEnv struct {
	cli      *docker.Client
	mgr      *Manager
	srcDir   string
	plc, ctl schema.Node
	plcID    string
	ctlID    string
}

// deployGooseOpenPLC deploys an openplc node running the tank program and a
// controller on one scenario link. The controller publishes the level over
// GOOSE and subscribes to the PLC's pump command over GOOSE and, through the
// PLC's goose_icd model, over MMS. Teardown is registered with t.Cleanup, so
// it runs even when the test fails.
func deployGooseOpenPLC(t *testing.T) gooseOpenPLCEnv {
	t.Helper()
	ctx := context.Background()
	if os.Geteuid() != 0 {
		t.Skip("goose openplc integration test needs root to wire the scenario.Link veth pair")
	}
	cli, err := docker.New(gooseStopTimeout)
	if err != nil {
		t.Skipf("docker unavailable: %v", err)
	}
	t.Cleanup(func() { _ = cli.Close() })
	if _, _, err := cli.ServerInfo(ctx); err != nil {
		t.Skipf("docker daemon unreachable: %v", err)
	}

	suffix := strconv.FormatInt(time.Now().UnixNano()%1_000_000, 10)
	srcDir := t.TempDir()
	filesDir := filepath.Join(srcDir, "files")
	if err := os.MkdirAll(filesDir, 0o750); err != nil {
		t.Fatalf("create fixture files dir: %v", err)
	}
	zipProject(t, filepath.Join("testdata", "openplc", "tank_control"), filepath.Join(filesDir, "tank_control.zip"))
	if err := os.WriteFile(filepath.Join(filesDir, "ctl.py"), []byte(gooseLevelScript), 0o640); err != nil {
		t.Fatalf("write ctl.py fixture: %v", err)
	}
	// The runtime runs as root without DAC_OVERRIDE: the model must be world-readable.
	modelCfg, err := os.ReadFile(gooseIcdModelCfgPath(t))
	if err != nil {
		t.Fatalf("read model config fixture: %v", err)
	}
	if err := os.WriteFile(filepath.Join(filesDir, "model.cfg"), modelCfg, specFilePerm); err != nil {
		t.Fatalf("write model.cfg fixture: %v", err)
	}

	capNetRaw := &schema.ContainerSecurity{CapAdd: []schema.Capability{schema.CapabilityNetRaw}}
	plc := schema.Node{
		Name:     "gooseplc" + suffix,
		Runtime:  schema.RuntimeOpenPLC,
		Security: capNetRaw,
		OpenPLC: &schema.OpenPLCSource{
			Program: "files/tank_control.zip",
			IO:      map[string]string{"level": "%ID0", "pump_on": "%QX0.0"},
			Step:    100 * time.Millisecond,
		},
		Protocols: []schema.ProtocolBinding{
			{Protocol: scenario.GooseProtocol, Role: "subscriber", Config: ctlGoCB, Signals: map[string]string{"level": "goose:0:real"}},
			{Protocol: scenario.GooseProtocol, Role: "publisher", Config: plcGoCB, Signals: map[string]string{"pump_on": "goose:0:bool"}},
			{
				Protocol: scenario.GooseIcdProtocol,
				Role:     "publisher",
				Config:   map[string]string{"iface": "eth1", "model_config": "files/model.cfg", "port": "102"},
				Signals:  map[string]string{"pump_on": gooseIcdRef},
			},
		},
	}
	ctl := schema.Node{
		Name:       "goosectl" + suffix,
		Runtime:    schema.RuntimeController,
		Controller: &schema.Controller{Script: "files/ctl.py", Step: 100 * time.Millisecond},
		Security:   capNetRaw,
		Protocols: []schema.ProtocolBinding{
			{Protocol: scenario.GooseProtocol, Role: "publisher", Config: ctlGoCB, Signals: map[string]string{"level": "goose:0:real"}},
			{Protocol: scenario.GooseProtocol, Role: "subscriber", Config: plcGoCB, Signals: map[string]string{"pump_on": "goose:0:bool"}},
			{
				Protocol: scenario.MmsProtocol,
				Role:     scenario.MmsRoleClient,
				Config:   map[string]string{"host": plc.Name, "port": "102"},
				Signals:  map[string]string{"pump_icd": mmsRef},
			},
		},
	}
	links := []schema.Link{{A: schema.Endpoint{Node: plc.Name, Iface: "eth1"}, B: schema.Endpoint{Node: ctl.Name, Iface: "eth1"}}}

	config := itestConfig(itestImage, runnerDir(t), "", "", openplcItestImage)
	config.Logging.IOSnapshotIntervalMs = 100
	config.OpenPLCCompiler = NewOpenPLCCompiler(cli, config.Framework[FrameworkOpenPLC], 120*time.Second, 64<<20, 0, 20)
	mgr := NewManager(cli, testScenarioID, config)
	layout := Layout{Mounts: startedSignalBus(t, []schema.Node{plc, ctl}), SrcDir: srcDir, SpecDir: t.TempDir()}
	// Registered before Deploy: a partial deploy is torn down too.
	t.Cleanup(func() {
		if err := mgr.Teardown(ctx); err != nil {
			t.Errorf("Teardown: %v", err)
		}
	})
	if err := mgr.Deploy(ctx, []schema.Node{plc, ctl}, links, nil, layout, quiet); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	netnsByNode, err := mgr.RunningNamespaces(ctx, []string{plc.Name, ctl.Name})
	if err != nil {
		t.Fatalf("Namespaces: %v", err)
	}
	ethernetMgr := ethernet.NewManager(netlink.New(1000), links, []schema.Node{plc, ctl}, nil, nil)
	if faults := ethernetMgr.Attach(t.Context(), netnsByNode, quiet); len(faults) != 0 {
		t.Fatalf("wire link: %v", faults)
	}
	t.Cleanup(func() {
		if err := ethernetMgr.Teardown(t.Context()); err != nil {
			t.Errorf("ethernet teardown: %v", err)
		}
	})
	plcID, _ := mgr.ContainerID(plc.Name)
	ctlID, _ := mgr.ContainerID(ctl.Name)
	return gooseOpenPLCEnv{cli: cli, mgr: mgr, srcDir: srcDir, plc: plc, ctl: ctl, plcID: plcID, ctlID: ctlID}
}

// logTail returns the last n lines of a container's log, or "" on error.
func logTail(ctx context.Context, cli *docker.Client, id string, n int) string {
	r, err := cli.Logs(ctx, id, false, n)
	if err != nil {
		return ""
	}
	defer func() { _ = r.Close() }()
	data, _ := io.ReadAll(r)
	return string(data)
}

// waitPumpExchange waits until the controller's last four seconds of io
// snapshots show the pump both on and off, over GOOSE and over MMS. The pump
// only follows the level the controller publishes, so this proves the PLC
// receives GOOSE, scans, and publishes both ways now, not before a restart.
func waitPumpExchange(t *testing.T, env gooseOpenPLCEnv) {
	t.Helper()
	ctx := context.Background()
	waitUntil(t, "the pump toggling over goose and mms", func() bool {
		logs := logTail(ctx, env.cli, env.ctlID, 40)
		return strings.Contains(logs, "pump_on=True") && strings.Contains(logs, "pump_on=False") &&
			strings.Contains(logs, "pump_icd=True") && strings.Contains(logs, "pump_icd=False")
	})
}

// TestGooseOpenPLCExchangesWithController is a Tier-4 test of GOOSE on an
// openplc node: provisioned as a deploy does, the PLC's bridge subscribes to
// the controller's level over GOOSE, the tank program drives the pump, and
// the bridge publishes the pump over GOOSE and serves it over MMS from its
// goose_icd model, with NET_RAW from the node's own security block. It needs
// root to wire the link and skips without Docker.
func TestGooseOpenPLCExchangesWithController(t *testing.T) {
	ctx := context.Background()
	env := deployGooseOpenPLC(t)
	if err := env.mgr.ProvisionOpenPLCNodes(ctx, []schema.Node{env.plc}, env.srcDir, 120*time.Second, time.Second, quiet); err != nil {
		t.Fatalf("ProvisionOpenPLCNodes: %v", err)
	}
	waitPumpExchange(t, env)
}

// TestGooseOpenPLCSurvivesStopAndUploadUnderTraffic is a Tier-4 test of the
// bridge's stop under GOOSE traffic: three times, it stops the PLC and uploads
// the program again, as the OpenPLC Editor does, while the controller keeps
// publishing. Each stop must stop the bridge cleanly -- no process abort from
// a frame callback, no stop watchdog, no safe mode -- and the exchange must
// resume, the goose_icd server rebinding its MMS port. It needs root to wire
// the link and skips without Docker.
func TestGooseOpenPLCSurvivesStopAndUploadUnderTraffic(t *testing.T) {
	const cycles = 3
	ctx := context.Background()
	env := deployGooseOpenPLC(t)
	program, err := env.mgr.openPLCProgram(ctx, env.plc, env.srcDir)
	if err != nil {
		t.Fatalf("compile program: %v", err)
	}
	st, err := env.cli.Inspect(ctx, env.plcID)
	if err != nil || st.IP == "" {
		t.Fatalf("inspect the openplc node: %+v, %v", st, err)
	}
	// The test provisions through its own account to keep the token the
	// framework's provisioning discards.
	client := newOpenPLCClient("https://" + net.JoinHostPort(st.IP, openplcAPIPort))
	if err := client.waitReady(ctx, 120*time.Second, time.Second); err != nil {
		t.Fatalf("runtime API: %v", err)
	}
	if err := client.createUser(ctx, "itest", "itest-goose-traffic"); err != nil {
		t.Fatalf("create user: %v", err)
	}
	token, err := client.login(ctx, "itest", "itest-goose-traffic")
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	upload := func() {
		t.Helper()
		if err := client.uploadProgram(ctx, token, program); err != nil {
			t.Fatalf("upload: %v", err)
		}
		if err := client.waitForCompile(ctx, token, 120*time.Second, time.Second); err != nil {
			t.Fatalf("compile: %v", err)
		}
		if err := client.startPLC(ctx, token); err != nil {
			t.Fatalf("start: %v", err)
		}
	}
	upload()
	waitPumpExchange(t, env)

	for i := range cycles {
		if err := client.do(ctx, "stop openplc program", http.MethodGet, "/api/stop-plc", token, "", nil, nil); err != nil {
			t.Fatalf("cycle %d: %v", i, err)
		}
		upload()
		waitPumpExchange(t, env)
	}

	logs := logTail(ctx, env.cli, env.plcID, 0)
	for _, fault := range []string{"terminate called", "stop did not complete", "SAFE MODE", "failed to stop cleanly"} {
		if strings.Contains(logs, fault) {
			t.Errorf("runtime log reports %q", fault)
		}
	}
	if got := strings.Count(logs, "Plugin heracles_bridge stopped successfully"); got < cycles {
		t.Errorf("bridge stopped cleanly %d times, want at least %d", got, cycles)
	}
}

// TestGooseSubscriberStopsUnderTraffic is a Tier-4 test of a controller's
// GOOSE subscriber stopping while frames arrive: the subscriber node must exit
// on its own, with status 0, before Docker's stop timeout kills it. A
// subscriber whose receiver join waits on a frame callback never exits. It
// needs root to wire the link and skips without Docker.
func TestGooseSubscriberStopsUnderTraffic(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("goose integration test needs root to wire the scenario.Link veth pair")
	}
	cli, err := docker.New(gooseStopTimeout)
	if err != nil {
		t.Skipf("docker unavailable: %v", err)
	}
	defer func() { _ = cli.Close() }()
	ctx := context.Background()
	if _, _, err := cli.ServerInfo(ctx); err != nil {
		t.Skipf("docker daemon unreachable: %v", err)
	}

	suffix := strconv.FormatInt(time.Now().UnixNano()%1_000_000, 10)
	pubName, subName := "floodpub"+suffix, "floodsub"+suffix
	srcDir := t.TempDir()
	filesDir := filepath.Join(srcDir, "files")
	if err := os.MkdirAll(filesDir, 0o750); err != nil {
		t.Fatalf("create fixture files dir: %v", err)
	}
	// A new value every scan: the publisher sends a frame on every change.
	const pubScript = "_n = 0\n\n\ndef scan(io, dt):\n    global _n\n    _n += 1\n    io.data.write(\"count\", _n)\n"
	if err := os.WriteFile(filepath.Join(filesDir, "pub.py"), []byte(pubScript), 0o640); err != nil {
		t.Fatalf("write pub.py fixture: %v", err)
	}
	if err := os.WriteFile(filepath.Join(filesDir, "sub.py"), []byte("def scan(io, dt):\n    pass\n"), 0o640); err != nil {
		t.Fatalf("write sub.py fixture: %v", err)
	}
	capNetRaw := &schema.ContainerSecurity{CapAdd: []schema.Capability{schema.CapabilityNetRaw}}
	binding := func(role string) []schema.ProtocolBinding {
		return []schema.ProtocolBinding{{Protocol: scenario.GooseProtocol, Role: role, Config: gooseConfig(), Signals: map[string]string{"count": "goose:0:int"}}}
	}
	nodes := []schema.Node{
		{Name: pubName, Runtime: schema.RuntimeController, Controller: &schema.Controller{Script: "files/pub.py", Step: 5 * time.Millisecond}, Security: capNetRaw, Protocols: binding("publisher")},
		{Name: subName, Runtime: schema.RuntimeController, Controller: &schema.Controller{Script: "files/sub.py", Step: 100 * time.Millisecond}, Security: capNetRaw, Protocols: binding("subscriber")},
	}
	links := []schema.Link{{A: schema.Endpoint{Node: pubName, Iface: "eth1"}, B: schema.Endpoint{Node: subName, Iface: "eth1"}}}

	config := itestConfig(itestImage, runnerDir(t), "", "", "")
	config.Logging.IOSnapshotIntervalMs = 100
	mgr := NewManager(cli, testScenarioID, config)
	if err := mgr.Deploy(ctx, nodes, links, nil, Layout{Mounts: startedSignalBus(t, nodes), SrcDir: srcDir, SpecDir: t.TempDir()}, quiet); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	defer func() {
		if err := mgr.Teardown(ctx); err != nil {
			t.Errorf("Teardown: %v", err)
		}
	}()
	netnsByNode, err := mgr.RunningNamespaces(ctx, []string{pubName, subName})
	if err != nil {
		t.Fatalf("Namespaces: %v", err)
	}
	ethernetMgr := ethernet.NewManager(netlink.New(1000), links, nodes, nil, nil)
	if faults := ethernetMgr.Attach(t.Context(), netnsByNode, quiet); len(faults) != 0 {
		t.Fatalf("wire link: %v", faults)
	}
	defer func() {
		if err := ethernetMgr.Teardown(t.Context()); err != nil {
			t.Errorf("ethernet teardown: %v", err)
		}
	}()
	subID, _ := mgr.ContainerID(subName)

	// Two different counts in the last snapshots: frames are arriving now.
	waitUntil(t, "the subscriber receiving a running count", func() bool {
		seen := map[string]bool{}
		for _, line := range strings.Split(logTail(ctx, cli, subID, 5), "\n") {
			if i := strings.Index(line, "count="); i >= 0 && !strings.HasPrefix(line[i:], "count=0") {
				seen[strings.Fields(line[i:])[0]] = true
			}
		}
		return len(seen) > 1
	})

	started := time.Now()
	if err := cli.Stop(ctx, subID); err != nil {
		t.Fatalf("stop the subscriber: %v", err)
	}
	elapsed := time.Since(started)
	st, err := cli.Inspect(ctx, subID)
	if err != nil {
		t.Fatalf("inspect the subscriber: %v", err)
	}
	if st.ExitCode != 0 || elapsed >= gooseStopTimeout {
		t.Fatalf("subscriber exited with %d after %s, want 0 before the %s stop timeout", st.ExitCode, elapsed, gooseStopTimeout)
	}
}
