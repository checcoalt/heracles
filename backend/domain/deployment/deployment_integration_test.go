//go:build integration

package deployment

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"heracles/backend/adapters/docker"
	"heracles/backend/adapters/netlink"
	"heracles/backend/domain/medium"
	"heracles/backend/domain/medium/ethernet"
	"heracles/backend/domain/medium/signalloop"
	"heracles/backend/schema"
)

const itestImage = "heracles/node-runner:itest"

// itestHome is the home id of every integration test manager, so a test's
// sweep never reaches a running instance's containers.
const itestHome = "itestdeploy"

// itestConfig builds the ManagerConfig an integration test needs: the
// framework images under test (empty when a test does not exercise that
// runtime), with the standard logging/failure-log-lines fixtures every
// integration test shares.
func itestConfig(runnerImage, runnerContext, qemuImage, qemuContext, openplcImage string) ManagerConfig {
	return ManagerConfig{
		Home: itestHome,
		Framework: map[FrameworkImageKey]FrameworkImage{
			FrameworkRunner:  {Ref: runnerImage, ContextDir: runnerContext},
			FrameworkQemu:    {Ref: qemuImage, ContextDir: qemuContext},
			FrameworkOpenPLC: {Ref: openplcImage, ContextDir: runnersDir(), Dockerfile: "openplc-runner/Dockerfile"},
			FrameworkFRR:     {Ref: itestFRRImage, ContextDir: frrDir()},
		},
		Logging:            LoggingConfig{Level: "info", Format: "text", IOSnapshotIntervalMs: 1000},
		BusExchangeTimeout: testBusExchangeTimeout,
		FailureLogLines:    20,

		// No host rules: these tests run without the privileges they take
		Egress:                &fakeEgressRules{},
		NetworkAttachTimeout:  15 * time.Second,
		NetworkAttachInterval: 200 * time.Millisecond,
		CleanupTimeout:        time.Minute,
	}
}

// logsOf is the tail of container id's log, or why it cannot be read.
func logsOf(ctx context.Context, m *Manager, id string) string {
	logs, err := readLogs(ctx, m.dep, id, m.cfg.FailureLogLines)
	if err != nil {
		return err.Error()
	}
	return logs
}

// runnersDir returns runners/, the openplc-runner image's build context,
// derived from this test file's own path like runnerDir.
func runnersDir() string {
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		return ""
	}
	return filepath.Join(filepath.Dir(thisFile), "..", "..", "..", "runners")
}

// itestFRRImage is the tag the integration tests build the FRR framework image
// under; its layers are shared with any other build of runners/frr.
const itestFRRImage = "heracles/frr:itest"

// frrDir returns the FRR image's build context, derived from this test file's
// own path like runnerDir; empty when the path cannot be resolved, which fails
// the build of any test that needs the image.
func frrDir() string {
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		return ""
	}
	return filepath.Join(filepath.Dir(thisFile), "..", "..", "..", "runners", "frr")
}

// runnerDir returns the runner project directory, derived from this test file's
// own path so it is independent of the working directory.
func runnerDir(t *testing.T) string {
	t.Helper()
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot locate the test source file")
	}
	return filepath.Join(filepath.Dir(thisFile), "..", "..", "..", "runners", "node-runner")
}

// waitUntil polls cond until it is true or a deadline passes, failing the test on
// timeout. T4 startup (container running, server listening) is asynchronous.
func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// runnerStartedLine is the line the node-runner logs once it has loaded its
// spec and assembled the node (runner/__main__.py's "node running" record),
// as its text formatter renders it under the "text" logging format these
// tests configure: the message, then the extra fields in the order the
// runner passes them.
func runnerStartedLine(name string, runtime schema.Runtime) string {
	return fmt.Sprintf(`msg="node running" node=%s runtime=%s`, name, runtime)
}

// TestDeployControllerOverRunnerImage is a Tier-4 test: it builds the node-runner
// image, deploys a controller node through the real docker client (its spec
// compiled and mounted by the manager), and checks the container starts, accepts
// our spec, and serves Modbus, then tears it down with guaranteed teardown. It
// proves the whole F chain and the Go->Python spec contract through a real
// container. It skips when Docker is unavailable.
func TestDeployControllerOverRunnerImage(t *testing.T) {
	cli, err := docker.New(2 * time.Second)
	if err != nil {
		t.Skipf("docker unavailable: %v", err)
	}
	defer func() { _ = cli.Close() }()

	ctx := context.Background()
	if _, _, err := cli.ServerInfo(ctx); err != nil {
		t.Skipf("docker daemon unreachable: %v", err)
	}

	name := fmt.Sprintf("f5plc%d", time.Now().UnixNano())
	srcDir := t.TempDir()
	const script = "def scan(io, dt):\n    io.data.write('out', 42.0)\n"
	if err := os.WriteFile(filepath.Join(srcDir, "ctrl.py"), []byte(script), 0o600); err != nil {
		t.Fatalf("write script: %v", err)
	}
	node := schema.Node{
		Name:       name,
		Runtime:    schema.RuntimeController,
		Controller: &schema.Controller{Script: "ctrl.py", Step: 100 * time.Millisecond},
		Protocols: []schema.ProtocolBinding{{
			Protocol: "modbus_tcp",
			Role:     "server",
			Config:   map[string]string{"host": "0.0.0.0", "port": "5020"},
			Signals:  map[string]string{"out": "hr:0"},
		}},
	}

	mgr := NewManager(cli, testScenarioID, itestConfig(itestImage, runnerDir(t), "", "", ""))
	layout := Layout{Mounts: startedSignalBus(t, []schema.Node{node}), SrcDir: srcDir, SpecDir: t.TempDir()}
	if err := mgr.Deploy(ctx, []schema.Node{node}, nil, nil, layout, quiet); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	defer func() {
		if err := mgr.Teardown(ctx); err != nil {
			t.Errorf("Teardown: %v", err)
		}
	}()

	id, ok := mgr.ContainerID(name)
	if !ok {
		t.Fatal("container id not found after deploy")
	}

	var ip string
	waitUntil(t, "container running", func() bool {
		st, err := cli.Inspect(ctx, id)
		if err != nil {
			return false
		}
		ip = st.IP
		return st.State == docker.StatusRunning
	})

	// The runner logged that it loaded our spec and started the node: proof the
	// Go->Python spec contract holds end to end (a bad spec would exit non-zero).
	want := runnerStartedLine(name, schema.RuntimeController)
	waitUntil(t, "runner startup log", func() bool {
		r, err := cli.Logs(ctx, id, false, 100)
		if err != nil {
			return false
		}
		defer func() { _ = r.Close() }()
		data, _ := io.ReadAll(r)
		return strings.Contains(string(data), want)
	})

	if ip == "" {
		t.Fatal("container has no IP address")
	}
	// The Modbus server the spec declared is listening on the container's address.
	waitUntil(t, "modbus port open", func() bool {
		conn, err := (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "tcp", net.JoinHostPort(ip, "5020"))
		if err != nil {
			return false
		}
		_ = conn.Close()
		return true
	})
}

// closedLoopFixture writes a self-contained plant+controller scenario (a
// gravity-drained tank closing the loop over a PID controller targeting 1.5m)
// into a temp source directory and returns it alongside the parsed
// scenario.Scenario, owned entirely by the calling test and cleaned up with
// its t.TempDir(). Node names carry suffix so a rerun never collides on a
// container name.
func closedLoopFixture(t *testing.T, suffix string) (srcDir string, sc *schema.Scenario) {
	t.Helper()
	srcDir = t.TempDir()
	filesDir := filepath.Join(srcDir, "files")
	if err := os.MkdirAll(filesDir, 0o750); err != nil {
		t.Fatalf("create fixture files dir: %v", err)
	}

	const plantScript = `"""Physics of a gravity-drained water tank."""

SENSORS = ("level",)
ACTUATORS = ("inflow",)

_DRAIN = 0.2


def initial():
    return {"level": 0.0}


def derivatives(state, inputs):
    inflow = max(0.0, min(1.0, inputs["inflow"]))
    level = max(0.0, state["level"])
    outflow = _DRAIN * level**0.5
    return {"level": inflow - outflow}


def outputs(state, inputs):
    return {"level": state["level"]}
`
	const controllerScript = `"""PID closed-loop controller for the water tank level."""

INPUTS = ("level",)
OUTPUTS = ("inflow",)

_SETPOINT = 1.5

pid = Pid(kp=2.0, ki=0.5, kd=0.1, out_min=0.0, out_max=1.0)


def scan(io, dt):
    level = io.bus.read("level")
    inflow = pid.update(setpoint=_SETPOINT, measured=level, dt=dt)
    io.bus.write("inflow", inflow)
`
	if err := os.WriteFile(filepath.Join(filesDir, "plant.py"), []byte(plantScript), 0o640); err != nil {
		t.Fatalf("write plant.py fixture: %v", err)
	}
	if err := os.WriteFile(filepath.Join(filesDir, "controller.py"), []byte(controllerScript), 0o640); err != nil {
		t.Fatalf("write controller.py fixture: %v", err)
	}

	sc = &schema.Scenario{
		Topology: schema.Topology{
			Signals: []schema.Signal{
				{ID: "level"},
				{ID: "inflow"},
			},
			Nodes: []schema.Node{
				{
					Name:    "plant" + suffix,
					Runtime: schema.RuntimePlant,
					Plant: &schema.Plant{
						Script:    "files/plant.py",
						Sensors:   []string{"level"},
						Actuators: []string{"inflow"},
						Step:      100 * time.Millisecond,
					},
				},
				{
					Name:    "controller" + suffix,
					Runtime: schema.RuntimeController,
					Controller: &schema.Controller{
						Script:  "files/controller.py",
						Inputs:  []string{"level"},
						Outputs: []string{"inflow"},
						Step:    200 * time.Millisecond,
					},
				},
			},
		},
	}
	return srcDir, sc
}

// levelInBand reports whether any "level=" value in the runner's log output falls
// within [lo, hi], the convergence band around the controller's setpoint.
func levelInBand(logs string, lo, hi float64) bool {
	for _, field := range strings.Fields(logs) {
		raw, ok := strings.CutPrefix(field, "level=")
		if !ok {
			continue
		}
		if v, err := strconv.ParseFloat(raw, 64); err == nil && v >= lo && v <= hi {
			return true
		}
	}
	return false
}

// TestDeployDemoClosedLoopConverges is a Tier-4 test: it runs the demo's field-bus
// front in-process and deploys the demo's plant and controller through the real
// docker client, then checks the closed loop converges, the tank level reaches a
// band around the 1.5 m setpoint, observed in the plant's logs. This exercises the
// whole guest stack end to end: Python physics, Python PID control, and the
// per-node bus the two nodes meet on. The HMI and the impaired cable need host
// networking (root) and are left to the manual `heracles demo` run; this test
// proves the loop itself, rootless.
//
// The fixture is built and torn down by the test itself, in a temp directory,
// rather than loaded from a scenario edited independently of this suite: a
// test that reads one directly breaks whenever an unrelated edit changes a
// node name or a setpoint (as it once did, see the git history of this
// function before this comment). It skips when Docker is unavailable.
func TestDeployDemoClosedLoopConverges(t *testing.T) {
	cli, err := docker.New(2 * time.Second)
	if err != nil {
		t.Skipf("docker unavailable: %v", err)
	}
	defer func() { _ = cli.Close() }()

	ctx := context.Background()
	if _, _, err := cli.ServerInfo(ctx); err != nil {
		t.Skipf("docker daemon unreachable: %v", err)
	}

	// Suffix names so reruns never collide on a container name.
	suffix := strconv.FormatInt(time.Now().UnixNano(), 10)
	srcDir, sc := closedLoopFixture(t, suffix)
	nodes := sc.Nodes

	// Run Medium A (the analog bus) on the host, on the socket the nodes dial
	// through their /bus mount. The plant and controller close the loop over it.
	socketPath := filepath.Join(t.TempDir(), "signalloop.sock")
	busCtx, busCancel := context.WithCancel(ctx)
	defer busCancel()
	sigMgr := signalloop.Build(sc, socketPath, 64)
	go func() { _ = sigMgr.Run(busCtx) }()
	waitUntil(t, "bus front listening", func() bool {
		_, err := os.Stat(socketPath)
		return err == nil
	})
	// The scenario is ready as soon as the nodes are: start them at once
	if _, _, err := sigMgr.StartNodes(context.Background(), nil, 0, 0); err != nil {
		t.Fatalf("StartNodes: %v", err)
	}

	// Mirror what session.go does in production: ask the real medium which
	// mounts each node needs, rather than hard-coding the bus mount here.
	mounts := make(map[string][]medium.Mount, len(nodes))
	for _, n := range nodes {
		mounts[n.Name] = sigMgr.GuestMounts(n)
	}

	mgr := NewManager(cli, testScenarioID, itestConfig(itestImage, runnerDir(t), "", "", ""))
	layout := Layout{Mounts: mounts, SrcDir: srcDir, SpecDir: t.TempDir()}
	if err := mgr.Deploy(ctx, nodes, nil, nil, layout, quiet); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	defer func() {
		if err := mgr.Teardown(ctx); err != nil {
			t.Errorf("Teardown: %v", err)
		}
	}()

	plantID, ok := mgr.ContainerID("plant" + suffix)
	if !ok {
		t.Fatal("plant container id not found after deploy")
	}

	// The loop converges in real time (the plant integrates at its 100 ms step),
	// so allow well over the ~15 s the level needs to enter the band.
	deadline := time.Now().Add(90 * time.Second)
	for {
		r, err := cli.Logs(ctx, plantID, false, 200)
		if err == nil {
			data, _ := io.ReadAll(r)
			_ = r.Close()
			if levelInBand(string(data), 1.3, 1.7) {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("tank level did not converge to the setpoint band in time")
		}
		time.Sleep(time.Second)
	}
}

// TestDeployBuildsRunnerImageWhenMissing is a Tier-4 test for the build-if-missing
// policy: it deploys a node whose runner image does not exist on the daemon, with
// the build context set, and checks the deployer builds the image (so the
// container runs) rather than failing on a missing image. The image uses a unique
// tag so it is guaranteed absent, and is removed on cleanup. It skips when Docker
// is unavailable.
func TestDeployBuildsRunnerImageWhenMissing(t *testing.T) {
	cli, err := docker.New(2 * time.Second)
	if err != nil {
		t.Skipf("docker unavailable: %v", err)
	}
	defer func() { _ = cli.Close() }()

	ctx := context.Background()
	if _, _, err := cli.ServerInfo(ctx); err != nil {
		t.Skipf("docker daemon unreachable: %v", err)
	}

	image := fmt.Sprintf("heracles/node-runner:autobuild%d", time.Now().UnixNano())
	defer func() {
		// #nosec G204 -- test-only cleanup of a fixed, test-generated image tag.
		_ = exec.CommandContext(ctx, "docker", "rmi", "-f", image).Run()
	}()

	name := fmt.Sprintf("autobuild%d", time.Now().UnixNano())
	node := schema.Node{Name: name, Runtime: schema.RuntimePlant}

	mgr := NewManager(cli, testScenarioID, itestConfig(image, runnerDir(t), "", "", ""))
	layout := Layout{Mounts: startedSignalBus(t, []schema.Node{node}), SrcDir: t.TempDir(), SpecDir: t.TempDir()}
	if err := mgr.Deploy(ctx, []schema.Node{node}, nil, nil, layout, quiet); err != nil {
		t.Fatalf("Deploy (should build the missing image): %v", err)
	}
	defer func() {
		if err := mgr.Teardown(ctx); err != nil {
			t.Errorf("Teardown: %v", err)
		}
	}()

	id, ok := mgr.ContainerID(name)
	if !ok {
		t.Fatal("container id not found after deploy")
	}
	waitUntil(t, "container running on the freshly built image", func() bool {
		st, err := cli.Inspect(ctx, id)
		return err == nil && st.State == docker.StatusRunning
	})
}

// TestDeployPackageVariantBuildsAndRuns is a Tier-4 test for an image package
// source: it deploys a controller whose image layers a pip package (numpy) on the
// runner image, with a script that imports numpy at startup. The derived image is
// built (tagged by a content hash) and the container reaches "running" and logs the
// runner startup line, which only happens if the script compiled, so numpy was
// installed and importable. The derived image is removed on cleanup. It skips when
// Docker is unavailable.
func TestDeployPackageVariantBuildsAndRuns(t *testing.T) {
	cli, err := docker.New(2 * time.Second)
	if err != nil {
		t.Skipf("docker unavailable: %v", err)
	}
	defer func() { _ = cli.Close() }()

	ctx := context.Background()
	if _, _, err := cli.ServerInfo(ctx); err != nil {
		t.Skipf("docker daemon unreachable: %v", err)
	}

	name := fmt.Sprintf("pkgvar%d", time.Now().UnixNano())
	srcDir := t.TempDir()
	const script = "import numpy\n\n\ndef scan(io, dt):\n    io.data.write('out', float(numpy.pi))\n"
	if err := os.WriteFile(filepath.Join(srcDir, "ctrl.py"), []byte(script), 0o600); err != nil {
		t.Fatalf("write script: %v", err)
	}
	node := schema.Node{
		Name:       name,
		Runtime:    schema.RuntimeController,
		Image:      &schema.ImageSource{Packages: &schema.ImagePackages{Pip: []string{"numpy"}}},
		Controller: &schema.Controller{Script: "ctrl.py", Step: 100 * time.Millisecond},
	}

	mgr := NewManager(cli, testScenarioID, itestConfig(itestImage, runnerDir(t), "", "", ""))
	// The derived image is tagged by a content hash; remove it on cleanup.
	derivedRef, _, err := mgr.imagePlan(node)
	if err != nil {
		t.Fatalf("imagePlan: %v", err)
	}
	defer func() {
		// #nosec G204 -- test-only cleanup of a resolved, hash-tagged image.
		_ = exec.CommandContext(ctx, "docker", "rmi", "-f", derivedRef).Run()
	}()

	layout := Layout{Mounts: startedSignalBus(t, []schema.Node{node}), SrcDir: srcDir, SpecDir: t.TempDir()}
	if err := mgr.Deploy(ctx, []schema.Node{node}, nil, nil, layout, quiet); err != nil {
		t.Fatalf("Deploy (should build the package variant): %v", err)
	}
	defer func() {
		if err := mgr.Teardown(ctx); err != nil {
			t.Errorf("Teardown: %v", err)
		}
	}()

	id, ok := mgr.ContainerID(name)
	if !ok {
		t.Fatal("container id not found after deploy")
	}
	waitUntil(t, "container running on the package-variant image", func() bool {
		st, err := cli.Inspect(ctx, id)
		return err == nil && st.State == docker.StatusRunning
	})
	// The startup log only appears if the node assembled, which imports numpy.
	want := runnerStartedLine(name, schema.RuntimeController)
	waitUntil(t, "runner startup log (numpy imported)", func() bool {
		r, err := cli.Logs(ctx, id, false, 100)
		if err != nil {
			return false
		}
		defer func() { _ = r.Close() }()
		data, _ := io.ReadAll(r)
		return strings.Contains(string(data), want)
	})
}

const qemuItestImage = "heracles/qemu-runner:itest"

// qemuRunnerDir returns the qemu-runner project directory, derived from this test
// file's own path so it is independent of the working directory.
func qemuRunnerDir(t *testing.T) string {
	t.Helper()
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot locate the test source file")
	}
	return filepath.Join(filepath.Dir(thisFile), "..", "..", "..", "runners", "qemu-runner")
}

// TestBootVMReachable is a Tier-4 test and the product-code stand-in for the
// VM spike: it deploys a real vm node (a tiny Linux qcow2) and a peer
// container through the manager, wires them with the real netlink client, and
// checks the guest boots, DHCPs to its declared address, and is reachable
// from the peer. It needs root (netlink), /dev/kvm, Docker, and a small Linux
// disk named by HERACLES_VM_ITEST_DISK; it skips when any is missing. Teardown
// of the links and containers is guaranteed via defer.
func TestBootVMReachable(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("vm integration test needs root to wire the veth")
	}
	if _, err := os.Stat("/dev/kvm"); err != nil {
		t.Skipf("/dev/kvm unavailable: %v", err)
	}
	disk := os.Getenv("HERACLES_VM_ITEST_DISK")
	if disk == "" {
		t.Skip("set HERACLES_VM_ITEST_DISK to a small Linux qcow2 (e.g. cirros) to run this test")
	}
	if _, err := os.Stat(disk); err != nil {
		t.Skipf("disk %q not found: %v", disk, err)
	}

	cli, err := docker.New(2 * time.Second)
	if err != nil {
		t.Skipf("docker unavailable: %v", err)
	}
	defer func() { _ = cli.Close() }()
	ctx := context.Background()
	if _, _, err := cli.ServerInfo(ctx); err != nil {
		t.Skipf("docker daemon unreachable: %v", err)
	}

	suffix := strconv.FormatInt(time.Now().UnixNano(), 10)
	vmName, peerName := "heraclesvm"+suffix, "heraclespeer"+suffix
	const guestIP = "10.99.0.5"
	vmNode := schema.Node{
		Name:    vmName,
		Runtime: schema.RuntimeVM,
		VM: &schema.VMSource{
			Disk:      filepath.Base(disk),
			CPU:       1,
			MemoryMiB: 256,
			Firmware:  schema.FirmwareBIOS,
			NIC:       "e1000",
		},
	}
	peerNode := schema.Node{
		Name:    peerName,
		Runtime: schema.RuntimeImage,
		Image:   &schema.ImageSource{Ref: "alpine:3.20"},
		Cmd:     []string{"sleep", "600"},
	}
	var w wiring
	w.link(end{node: vmName, iface: "eth1", address: guestIP + "/24"}, end{node: peerName, iface: "eth1", address: "10.99.0.1/24"})
	nodes, links := w.addressed([]schema.Node{vmNode, peerNode}), w.links

	mgr := NewManager(cli, testScenarioID, itestConfig(itestImage, runnerDir(t), qemuItestImage, qemuRunnerDir(t), ""))
	layout := Layout{SpecDir: t.TempDir(), VMDir: filepath.Dir(disk)}
	if err := mgr.Deploy(ctx, nodes, links, nil, layout, quiet); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	defer func() {
		if err := mgr.Teardown(ctx); err != nil {
			t.Errorf("Teardown nodes: %v", err)
		}
	}()

	netnsByNode, err := mgr.RunningNamespaces(ctx, []string{vmName, peerName})
	if err != nil {
		t.Fatalf("Namespaces: %v", err)
	}
	ethernetMgr := ethernet.NewManager(netlink.New(1000), links, nodes, GuestBridges(nodes), nil)
	if faults := ethernetMgr.Attach(t.Context(), netnsByNode, quiet); len(faults) != 0 {
		t.Fatalf("wire links: %v", faults)
	}
	defer func() {
		if err := ethernetMgr.Teardown(t.Context()); err != nil {
			t.Errorf("Teardown links: %v", err)
		}
	}()

	peerID, ok := mgr.ContainerID(peerName)
	if !ok {
		t.Fatal("peer container id not found after deploy")
	}

	// The guest boots and DHCPs to its declared address; the peer reaches it. A VM
	// boot is slower than a container, so this polls on a generous deadline.
	var pingOut string
	deadline := time.Now().Add(120 * time.Second)
	for time.Now().Before(deadline) {
		// #nosec G204 -- fixed args, a test-only exec into the peer container.
		out, execErr := exec.CommandContext(ctx, "docker", "exec", peerID, "ping", "-c", "3", "-W", "2", guestIP).CombinedOutput()
		if execErr == nil {
			pingOut = string(out)
			break
		}
		time.Sleep(3 * time.Second)
	}
	if pingOut == "" {
		vmID, _ := mgr.ContainerID(vmName)
		var logs []byte
		if r, logErr := cli.Logs(ctx, vmID, false, 50); logErr == nil {
			logs, _ = io.ReadAll(r)
			_ = r.Close()
		}
		t.Fatalf("guest %s not reachable from the peer within the deadline; vm logs:\n%s", guestIP, logs)
	}
}

// TestBridgeConnectsTwoPeersThroughSwitch is a Tier-4 test for RuntimeNetwork:
// it deploys a switch node shaped like nodes/network/switch.yaml -- a
// debian+iproute2 packages image with an empty network_device block, so the
// bridging script is the one the product generates and stages
// (render.NetworkScript, stageNetworkScript) -- between two
// alpine peers, wires 2 point-to-point links to it (giving it 2 ports), and
// checks the peers can ping each other through the kernel bridge. It proves the
// whole feature end to end: NET_ADMIN/NET_RAW granted, the packages image
// built, the generated script enslaving ports that only appear after the
// container has started (links are wired after the node runs), and the bridge
// itself forwarding real traffic. It needs root (netlink) and Docker;
// it skips when either is missing. Teardown of the links and containers is
// guaranteed via defer.
func TestBridgeConnectsTwoPeersThroughSwitch(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("bridge integration test needs root to wire the veth")
	}
	cli, err := docker.New(2 * time.Second)
	if err != nil {
		t.Skipf("docker unavailable: %v", err)
	}
	defer func() { _ = cli.Close() }()
	ctx := context.Background()
	if _, _, err := cli.ServerInfo(ctx); err != nil {
		t.Skipf("docker daemon unreachable: %v", err)
	}

	suffix := strconv.FormatInt(time.Now().UnixNano(), 10)
	swName, peerAName, peerBName := "heraclessw"+suffix, "heraclespeera"+suffix, "heraclespeerb"+suffix

	swNode := schema.Node{
		Name:          swName,
		Runtime:       schema.RuntimeNetwork,
		Image:         &schema.ImageSource{Packages: &schema.ImagePackages{Base: "debian:12-slim", Apt: []string{"iproute2"}}},
		NetworkDevice: &schema.NetworkDeviceConfig{},
	}
	peerA := schema.Node{
		Name: peerAName, Runtime: schema.RuntimeImage,
		Image: &schema.ImageSource{Ref: "alpine:3.20"}, Cmd: []string{"sleep", "600"},
	}
	peerB := schema.Node{
		Name: peerBName, Runtime: schema.RuntimeImage,
		Image: &schema.ImageSource{Ref: "alpine:3.20"}, Cmd: []string{"sleep", "600"},
	}
	// Both switch ports (sw0, sw1) get addresses only because a link requires one
	// on each endpoint or neither (scenario.go's "address on one endpoint only"
	// rule); once bridged into br0 they become plain L2 ports and the addresses
	// are vestigial, the peers reach each other over the bridge, not via the
	// switch's own IP stack.
	const peerAIP, peerBIP = "10.98.0.2", "10.98.0.3"
	var w wiring
	w.link(end{node: peerAName, iface: "eth1", address: peerAIP + "/24"}, end{node: swName, iface: "sw0", address: "10.98.0.1/24"})
	w.link(end{node: peerBName, iface: "eth1", address: peerBIP + "/24"}, end{node: swName, iface: "sw1", address: "10.98.0.4/24"})
	links := w.links

	mgr := NewManager(cli, testScenarioID, itestConfig(itestImage, runnerDir(t), "", "", ""))
	// The switch's derived image carries the per-run node name; it is removed
	// afterwards only if this run built it, without force (claimDerivedImage),
	// after Teardown has removed the containers using it.
	derivedRef, _, err := mgr.imagePlan(swNode)
	if err != nil {
		t.Fatalf("imagePlan: %v", err)
	}
	releaseImage, err := claimDerivedImage(ctx, cli, derivedRef)
	if err != nil {
		t.Fatalf("claimDerivedImage: %v", err)
	}
	defer func() {
		if err := releaseImage(); err != nil {
			t.Errorf("derived image cleanup: %v", err)
		}
	}()

	layout := Layout{SpecDir: t.TempDir()}
	nodes := w.addressed([]schema.Node{swNode, peerA, peerB})
	if err := mgr.Deploy(ctx, nodes, links, nil, layout, quiet); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	defer func() {
		if err := mgr.Teardown(ctx); err != nil {
			t.Errorf("Teardown nodes: %v", err)
		}
	}()

	netnsByNode, err := mgr.RunningNamespaces(ctx, []string{swName, peerAName, peerBName})
	if err != nil {
		t.Fatalf("Namespaces: %v", err)
	}
	ethernetMgr := ethernet.NewManager(netlink.New(1000), links, nodes, nil, nil)
	if faults := ethernetMgr.Attach(t.Context(), netnsByNode, quiet); len(faults) != 0 {
		t.Fatalf("wire links: %v", faults)
	}
	defer func() {
		if err := ethernetMgr.Teardown(t.Context()); err != nil {
			t.Errorf("Teardown links: %v", err)
		}
	}()

	peerAID, ok := mgr.ContainerID(peerAName)
	if !ok {
		t.Fatal("peer A container id not found after deploy")
	}

	var pingOut string
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		// #nosec G204 -- fixed args, a test-only exec into the peer container.
		out, execErr := exec.CommandContext(ctx, "docker", "exec", peerAID, "ping", "-c", "3", "-W", "2", peerBIP).CombinedOutput()
		if execErr == nil {
			pingOut = string(out)
			break
		}
		time.Sleep(2 * time.Second)
	}
	if pingOut == "" {
		swID, _ := mgr.ContainerID(swName)
		var logs []byte
		if r, logErr := cli.Logs(ctx, swID, false, 50); logErr == nil {
			logs, _ = io.ReadAll(r)
			_ = r.Close()
		}
		t.Fatalf("peer B %s not reachable from peer A through the switch within the deadline; switch logs:\n%s", peerBIP, logs)
	}
}

// TestRedeployAfterCrashSweepsLeftovers is a Tier-4 test for the ownership
// sweep: it deploys a scenario, abandons its manager without teardown (as a
// crashed process would), then deploys the same scenario with a fresh manager.
// The second deploy must succeed because it sweeps the labelled leftovers,
// where it previously failed on the container-name collision. It skips when
// Docker is unavailable.
func TestRedeployAfterCrashSweepsLeftovers(t *testing.T) {
	cli, err := docker.New(2 * time.Second)
	if err != nil {
		t.Skipf("docker unavailable: %v", err)
	}
	defer func() { _ = cli.Close() }()

	ctx := context.Background()
	if _, _, err := cli.ServerInfo(ctx); err != nil {
		t.Skipf("docker daemon unreachable: %v", err)
	}

	scenarioID := fmt.Sprintf("sweep%d", time.Now().UnixNano())
	node := schema.Node{
		Name:    "n1",
		Runtime: schema.RuntimeImage,
		Image:   &schema.ImageSource{Ref: "alpine:3.20"},
		Cmd:     []string{"sleep", "300"},
	}
	layout := Layout{}

	// Whatever happens, leave no labelled container behind.
	defer func() {
		if _, err := cli.RemoveByLabels(context.Background(), map[string]string{docker.HomeLabel: itestHome, docker.ScenarioLabel: scenarioID}); err != nil {
			t.Errorf("final sweep: %v", err)
		}
	}()

	crashed := NewManager(cli, scenarioID, itestConfig(itestImage, runnerDir(t), "", "", ""))
	if err := crashed.Deploy(ctx, []schema.Node{node}, nil, nil, layout, quiet); err != nil {
		t.Fatalf("first Deploy: %v", err)
	}
	// The process "crashes" here: the manager and its in-memory ids are lost,
	// the container stays on the daemon holding its name.

	fresh := NewManager(cli, scenarioID, itestConfig(itestImage, runnerDir(t), "", "", ""))
	if err := fresh.Deploy(ctx, []schema.Node{node}, nil, nil, layout, quiet); err != nil {
		t.Fatalf("redeploy after crash: %v", err)
	}
	if err := fresh.Teardown(ctx); err != nil {
		t.Errorf("Teardown: %v", err)
	}
}

// TestTwoHomesShareADaemonIntegration is a Tier-4 test for per-home
// ownership: two homes deploy a scenario of the same id on one daemon. The
// second deploy must neither collide on names nor sweep the first home's
// container, which keeps running until its own teardown. It skips when
// Docker is unavailable.
func TestTwoHomesShareADaemonIntegration(t *testing.T) {
	cli, err := docker.New(2 * time.Second)
	if err != nil {
		t.Skipf("docker unavailable: %v", err)
	}
	defer func() { _ = cli.Close() }()
	ctx := context.Background()
	if _, _, err := cli.ServerInfo(ctx); err != nil {
		t.Skipf("docker daemon unreachable: %v", err)
	}

	scenarioID := fmt.Sprintf("homes%d", time.Now().UnixNano())
	node := schema.Node{Name: "n1", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "alpine:3.20"}, Cmd: []string{"sleep", "300"}}
	homes := []string{itestHome, itestHome + "b"}
	defer func() {
		for _, home := range homes {
			if _, err := cli.RemoveByLabels(context.Background(), map[string]string{docker.HomeLabel: home, docker.ScenarioLabel: scenarioID}); err != nil {
				t.Errorf("final sweep of %s: %v", home, err)
			}
		}
	}()

	managers := make([]*Manager, len(homes))
	for i, home := range homes {
		cfg := itestConfig(itestImage, runnerDir(t), "", "", "")
		cfg.Home = home
		managers[i] = NewManager(cli, scenarioID, cfg)
		if err := managers[i].Deploy(ctx, []schema.Node{node}, nil, nil, Layout{}, quiet); err != nil {
			t.Fatalf("Deploy from home %s: %v", home, err)
		}
	}
	first, ok := managers[0].ContainerID(node.Name)
	if !ok {
		t.Fatal("the first home's node has no container")
	}
	if state, err := cli.Inspect(ctx, first); err != nil || state.State != docker.StatusRunning {
		t.Fatalf("first home's container after the second deploy = %+v, %v; want it still running", state, err)
	}
	for _, m := range managers {
		if err := m.Teardown(ctx); err != nil {
			t.Errorf("Teardown: %v", err)
		}
	}
}

// openplcItestImage is the tag the integration tests build the openplc-runner
// image under: the pinned upstream OpenPLC Runtime v4 with the Heracles
// bridge, built from runners/ (see config.toml's deployment.images.openplc).
const openplcItestImage = "heracles/openplc-runner:itest"

// TestDeployOpenPLCNodeRealImage is a Tier-4 test: it deploys an openplc node
// through the real docker client, building the openplc-runner image, and
// checks the container starts and its REST API (port 8443, the OpenPLC
// Editor's control channel) is reachable on the container's own address --
// then tears it down with guaranteed teardown. It loads no program and maps
// no io, so it proves the deploy chain (the image build, the fixed
// SYS_NICE/SYS_RESOURCE capabilities, no spec) and reachability, with the
// bridge idle. Building the image needs network access to pull its pinned
// base from GHCR; it skips when Docker is unavailable.
func TestDeployOpenPLCNodeRealImage(t *testing.T) {
	cli, err := docker.New(2 * time.Second)
	if err != nil {
		t.Skipf("docker unavailable: %v", err)
	}
	defer func() { _ = cli.Close() }()

	ctx := context.Background()
	if _, _, err := cli.ServerInfo(ctx); err != nil {
		t.Skipf("docker daemon unreachable: %v", err)
	}

	name := fmt.Sprintf("openplc%d", time.Now().UnixNano())
	node := schema.Node{Name: name, Runtime: schema.RuntimeOpenPLC}

	mgr := NewManager(cli, testScenarioID, itestConfig(itestImage, runnerDir(t), "", "", openplcItestImage))
	layout := Layout{}
	if err := mgr.Deploy(ctx, []schema.Node{node}, nil, nil, layout, quiet); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	defer func() {
		if err := mgr.Teardown(ctx); err != nil {
			t.Errorf("Teardown: %v", err)
		}
	}()

	id, ok := mgr.ContainerID(name)
	if !ok {
		t.Fatal("container id not found after deploy")
	}

	var ip string
	waitUntil(t, "container running", func() bool {
		st, err := cli.Inspect(ctx, id)
		if err != nil {
			return false
		}
		ip = st.IP
		return st.State == docker.StatusRunning
	})
	if ip == "" {
		t.Fatal("container has no IP address")
	}

	// The runtime's REST API (HTTPS, self-signed cert) is listening on the
	// container's address -- proof the openplc-runner image boots under the
	// spec this deployer builds for it (fixed capabilities, no compiled spec)
	// without needing a program loaded.
	waitUntil(t, "openplc REST API port open", func() bool {
		conn, err := (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "tcp", net.JoinHostPort(ip, "8443"))
		if err != nil {
			return false
		}
		_ = conn.Close()
		return true
	})
}

// invalidOpenPLCProgramZip builds a minimal zip that is a well-formed archive
// but not a valid OpenPLC program -- verified against the real runtime this
// session to produce a real FAILED compilation ("Missing required source
// files: core/generated/generated.hpp, ..."), without needing the OpenPLC
// Editor's own iec2c/xml2st toolchain to produce a working fixture.
func invalidOpenPLCProgramZip(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	f, err := w.Create("readme.txt")
	if err != nil {
		t.Fatalf("build invalid program zip: %v", err)
	}
	if _, err := f.Write([]byte("not a real openplc program\n")); err != nil {
		t.Fatalf("build invalid program zip: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("build invalid program zip: %v", err)
	}
	return buf.Bytes()
}

// TestProvisionOpenPLCRealImageSurfacesCompileFailure is a Tier-4 test: it
// deploys a real openplc node, then provisions it with a deliberately invalid
// program.zip, and checks the real runtime's FAILED compilation is surfaced
// through Manager.ProvisionOpenPLC with the real compiler logs -- proving the
// whole provisioning chain (readiness wait, auth, upload, poll, error
// surfacing) against the actual runtime, without needing a real Editor-built
// program. It skips when Docker is unavailable.
func TestProvisionOpenPLCRealImageSurfacesCompileFailure(t *testing.T) {
	cli, err := docker.New(2 * time.Second)
	if err != nil {
		t.Skipf("docker unavailable: %v", err)
	}
	defer func() { _ = cli.Close() }()

	ctx := context.Background()
	if _, _, err := cli.ServerInfo(ctx); err != nil {
		t.Skipf("docker daemon unreachable: %v", err)
	}

	name := fmt.Sprintf("openplcprov%d", time.Now().UnixNano())
	node := schema.Node{Name: name, Runtime: schema.RuntimeOpenPLC}

	mgr := NewManager(cli, testScenarioID, itestConfig(itestImage, runnerDir(t), "", "", openplcItestImage))
	layout := Layout{}
	if err := mgr.Deploy(ctx, []schema.Node{node}, nil, nil, layout, quiet); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	defer func() {
		if err := mgr.Teardown(ctx); err != nil {
			t.Errorf("Teardown: %v", err)
		}
	}()

	uploaded, err := mgr.uploadOpenPLC(ctx, node, invalidOpenPLCProgramZip(t), 30*time.Second, 500*time.Millisecond)
	if err == nil {
		err = uploaded.wait(ctx, 30*time.Second, 500*time.Millisecond)
	}
	if err == nil {
		t.Fatal("expected an error for an invalid program")
	}
	if !strings.Contains(err.Error(), "generated.hpp") && !strings.Contains(err.Error(), "compilation failed") {
		t.Fatalf("error = %v, want the real runtime's compiler logs", err)
	}
}

// TestProvisionOpenPLCRealImageWithRealProgram is a Tier-4 test: gated behind
// HERACLES_OPENPLC_ITEST_PROGRAM (mirroring HERACLES_VM_ITEST_DISK for the vm T4),
// it provisions a real openplc node with a real program.zip the OpenPLC
// Editor v4 produced, and checks it compiles and starts -- Heracles has no IEC
// 61131 compiler of its own to synthesize a valid fixture, so this only runs
// when a developer supplies one. It skips when the env var is unset or Docker
// is unavailable.
func TestProvisionOpenPLCRealImageWithRealProgram(t *testing.T) {
	programPath := os.Getenv("HERACLES_OPENPLC_ITEST_PROGRAM")
	if programPath == "" {
		t.Skip("set HERACLES_OPENPLC_ITEST_PROGRAM to a real OpenPLC Editor v4 program.zip to run this test")
	}
	programZip, err := os.ReadFile(programPath) // #nosec G304 -- operator-supplied test fixture path.
	if err != nil {
		t.Skipf("program %q not readable: %v", programPath, err)
	}

	cli, err := docker.New(2 * time.Second)
	if err != nil {
		t.Skipf("docker unavailable: %v", err)
	}
	defer func() { _ = cli.Close() }()

	ctx := context.Background()
	if _, _, err := cli.ServerInfo(ctx); err != nil {
		t.Skipf("docker daemon unreachable: %v", err)
	}

	name := fmt.Sprintf("openplcreal%d", time.Now().UnixNano())
	node := schema.Node{Name: name, Runtime: schema.RuntimeOpenPLC}

	mgr := NewManager(cli, testScenarioID, itestConfig(itestImage, runnerDir(t), "", "", openplcItestImage))
	layout := Layout{}
	if err := mgr.Deploy(ctx, []schema.Node{node}, nil, nil, layout, quiet); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	defer func() {
		if err := mgr.Teardown(ctx); err != nil {
			t.Errorf("Teardown: %v", err)
		}
	}()

	loaded, err := mgr.uploadOpenPLC(ctx, node, programZip, 60*time.Second, time.Second)
	if err != nil {
		t.Fatalf("uploadOpenPLC: %v", err)
	}
	if err := loaded.wait(ctx, 60*time.Second, time.Second); err != nil {
		t.Fatalf("wait: %v", err)
	}
	if err := loaded.start(ctx); err != nil {
		t.Fatalf("start: %v", err)
	}
}

// TestBootOpenPLCReachableThroughLink is a Tier-4 test: it deploys an openplc
// node and an ordinary Heracles peer joined by a real scenario link, wires the
// link with the real netlink adapter, and checks the peer reaches the
// openplc node's REST API port over that link -- proving an openplc node is
// addressed exactly like any other node (no vm-style DHCP-in-guest exclusion)
// and that its container needs no special network wiring. It needs root (to
// wire the veth) and network access to pull the image; it skips when either
// is unavailable.
func TestBootOpenPLCReachableThroughLink(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("openplc link integration test needs root to wire the veth")
	}

	cli, err := docker.New(2 * time.Second)
	if err != nil {
		t.Skipf("docker unavailable: %v", err)
	}
	defer func() { _ = cli.Close() }()
	ctx := context.Background()
	if _, _, err := cli.ServerInfo(ctx); err != nil {
		t.Skipf("docker daemon unreachable: %v", err)
	}

	suffix := strconv.FormatInt(time.Now().UnixNano(), 10)
	plcName, peerName := "heraclesplc"+suffix, "heraclespeer"+suffix
	const plcIP = "10.98.0.1"
	plcNode := schema.Node{Name: plcName, Runtime: schema.RuntimeOpenPLC}
	peerNode := schema.Node{
		Name:    peerName,
		Runtime: schema.RuntimeImage,
		Image:   &schema.ImageSource{Ref: "alpine:3.20"},
		Cmd:     []string{"sleep", "600"},
	}
	var w wiring
	w.link(end{node: plcName, iface: "eth1", address: plcIP + "/24"}, end{node: peerName, iface: "eth1", address: "10.98.0.2/24"})
	nodes, links := w.addressed([]schema.Node{plcNode, peerNode}), w.links

	mgr := NewManager(cli, testScenarioID, itestConfig(itestImage, runnerDir(t), "", "", openplcItestImage))
	layout := Layout{}
	if err := mgr.Deploy(ctx, nodes, links, nil, layout, quiet); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	defer func() {
		if err := mgr.Teardown(ctx); err != nil {
			t.Errorf("Teardown nodes: %v", err)
		}
	}()

	netnsByNode, err := mgr.RunningNamespaces(ctx, []string{plcName, peerName})
	if err != nil {
		t.Fatalf("Namespaces: %v", err)
	}
	ethernetMgr := ethernet.NewManager(netlink.New(1000), links, nodes, nil, nil)
	if faults := ethernetMgr.Attach(t.Context(), netnsByNode, quiet); len(faults) != 0 {
		t.Fatalf("wire links: %v", faults)
	}
	defer func() {
		if err := ethernetMgr.Teardown(t.Context()); err != nil {
			t.Errorf("Teardown links: %v", err)
		}
	}()

	peerID, ok := mgr.ContainerID(peerName)
	if !ok {
		t.Fatal("peer container id not found after deploy")
	}

	// The peer reaches the openplc node's REST API port over the wired link's
	// address, not the container's docker-network IP -- proving the link (and
	// not incidental docker-bridge connectivity) is what carries the traffic.
	deadline := time.Now().Add(60 * time.Second)
	var lastErr error
	for time.Now().Before(deadline) {
		// #nosec G204 -- fixed args, a test-only exec into the peer container.
		out, execErr := exec.CommandContext(ctx, "docker", "exec", peerID, "nc", "-z", "-w", "2", plcIP, "8443").CombinedOutput()
		if execErr == nil {
			lastErr = nil
			break
		}
		lastErr = fmt.Errorf("%w: %s", execErr, out)
		time.Sleep(2 * time.Second)
	}
	if lastErr != nil {
		t.Fatalf("openplc REST API not reachable over the link within the deadline: %v", lastErr)
	}
}

// TestRouterConnectsTwoSeparateSubnetsWithoutVlan is a Tier-4 test for the
// router preset's simplest topology: two plain point-to-point links, one per
// subnet, no VLAN at all. It deploys a router node with two addressed interfaces and a
// peer behind each, and checks a peer reaches the other only by routing
// through the router -- confirmed by `ip route get`'s own resolution
// (must go "via" the router's address), not by the reply's TTL: a reply's
// TTL turned out not to be a reliable cross-host signal for hop count on
// this project's WSL2/Docker Desktop host (see the assertion's own comment
// for the empirical finding that ruled it out).
//
// The router also firewalls its FORWARD chain (Firewall:true, one
// ForwardAllow rule): its packet counter incrementing after a real routed
// ping closes the bridge-netfilter caveat
// (net.bridge.bridge-nf-call-iptables) the same plan doc flagged as
// "not yet verified" -- this node never bridges a link into a shared L2
// segment (Router:true keeps every port individually addressed), so iptables
// sees this traffic without that sysctl, which only affects bridged
// traffic.
func TestRouterConnectsTwoSeparateSubnetsWithoutVlan(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("router integration test needs root to wire the veth")
	}
	cli, err := docker.New(2 * time.Second)
	if err != nil {
		t.Skipf("docker unavailable: %v", err)
	}
	defer func() { _ = cli.Close() }()
	ctx := context.Background()
	if _, _, err := cli.ServerInfo(ctx); err != nil {
		t.Skipf("docker daemon unreachable: %v", err)
	}

	suffix := strconv.FormatInt(time.Now().UnixNano(), 10)
	routerName, peerAName, peerBName := "heraclesrt"+suffix, "heraclesrpa"+suffix, "heraclesrpb"+suffix

	routerNode := schema.Node{
		Name:    routerName,
		Runtime: schema.RuntimeNetwork,
		Image:   &schema.ImageSource{Packages: &schema.ImagePackages{Base: "debian:12-slim", Apt: []string{"iproute2", "iptables"}}},
		NetworkDevice: &schema.NetworkDeviceConfig{
			Router:       true,
			Firewall:     true,
			ForwardAllow: []schema.ForwardAllowRule{{InIface: "eth1", OutIface: "eth2"}},
		},
	}
	peerA := schema.Node{
		Name: peerAName, Runtime: schema.RuntimeImage,
		Image: &schema.ImageSource{Ref: "alpine:3.20"}, Cmd: []string{"sleep", "600"},
	}
	peerB := schema.Node{
		Name: peerBName, Runtime: schema.RuntimeImage,
		Image: &schema.ImageSource{Ref: "alpine:3.20"}, Cmd: []string{"sleep", "600"},
	}

	const peerAIP, peerBIP = "10.97.0.2", "10.97.1.2"
	var w wiring
	w.link(end{peerAName, "eth1", peerAIP + "/24", "10.97.0.1"}, end{routerName, "eth1", "10.97.0.1/24", ""})
	w.link(end{routerName, "eth2", "10.97.1.1/24", ""}, end{peerBName, "eth1", peerBIP + "/24", "10.97.1.1"})
	links := w.links

	mgr := NewManager(cli, testScenarioID, itestConfig(itestImage, runnerDir(t), "", "", ""))
	// The router's derived image is tagged by a content hash; remove it on cleanup.
	derivedRef, _, err := mgr.imagePlan(routerNode)
	if err != nil {
		t.Fatalf("imagePlan: %v", err)
	}
	defer func() {
		// #nosec G204 -- test-only cleanup of a resolved, hash-tagged image.
		_ = exec.CommandContext(ctx, "docker", "rmi", "-f", derivedRef).Run()
	}()

	layout := Layout{SpecDir: t.TempDir()}
	nodes := w.addressed([]schema.Node{routerNode, peerA, peerB})
	if err := mgr.Deploy(ctx, nodes, links, nil, layout, quiet); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	defer func() {
		if err := mgr.Teardown(ctx); err != nil {
			t.Errorf("Teardown nodes: %v", err)
		}
	}()

	netnsByNode, err := mgr.RunningNamespaces(ctx, []string{routerName, peerAName, peerBName})
	if err != nil {
		t.Fatalf("Namespaces: %v", err)
	}
	ethernetMgr := ethernet.NewManager(netlink.New(1000), links, nodes, nil, nil)
	if faults := ethernetMgr.Attach(t.Context(), netnsByNode, quiet); len(faults) != 0 {
		t.Fatalf("wire links: %v", faults)
	}
	defer func() {
		if err := ethernetMgr.Teardown(t.Context()); err != nil {
			t.Errorf("Teardown links: %v", err)
		}
	}()

	peerAID, ok := mgr.ContainerID(peerAName)
	if !ok {
		t.Fatal("peer A container id not found after deploy")
	}
	routerID, ok := mgr.ContainerID(routerName)
	if !ok {
		t.Fatal("router container id not found after deploy")
	}

	// Retried until a clean (0% loss) result, not just until the exec exits
	// 0 -- busybox ping still exits 0 on partial loss as long as one reply
	// came back, and the very first attempt right after a link converges
	// routinely loses its first packet or two to ARP resolution.
	var pingOut string
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		// #nosec G204 -- fixed args, a test-only exec into the peer container.
		out, execErr := exec.CommandContext(ctx, "docker", "exec", peerAID, "ping", "-c", "3", "-W", "2", peerBIP).CombinedOutput()
		if execErr == nil && strings.Contains(string(out), "0% packet loss") {
			pingOut = string(out)
			break
		}
		time.Sleep(2 * time.Second)
	}
	if pingOut == "" {
		var logs []byte
		if r, logErr := cli.Logs(ctx, routerID, false, 50); logErr == nil {
			logs, _ = io.ReadAll(r)
			_ = r.Close()
		}
		t.Fatalf("peer B %s not reachable from peer A through the router within the deadline; router logs:\n%s", peerBIP, logs)
	}
	// A reply's TTL is not a reliable cross-host signal for "one real routed
	// hop" -- confirmed empirically on this project's WSL2/Docker Desktop
	// host, where every node in this exact topology reports the same
	// ip_default_ttl (64) yet a genuinely single-hop reply's TTL comes back
	// decremented by far more than one (an environment-specific artifact,
	// not a routing problem: 0% packet loss and the route below both prove
	// the path is correct). `ip route get`'s own resolution is the direct,
	// portable proof instead: it must resolve peerB through the router's
	// address on this link, not directly.
	// #nosec G204 -- fixed args, a test-only exec into the peer container.
	routeOut, err := exec.CommandContext(ctx, "docker", "exec", peerAID, "ip", "route", "get", peerBIP).CombinedOutput()
	if err != nil {
		t.Fatalf("ip route get %s: %v\n%s", peerBIP, err, routeOut)
	}
	if !strings.Contains(string(routeOut), "via 10.97.0.1") {
		t.Errorf("peer A did not resolve peer B through the router (want \"via 10.97.0.1\"):\n%s", routeOut)
	}

	// #nosec G204 -- fixed args, a test-only exec into the router container.
	out, err := exec.CommandContext(ctx, "docker", "exec", routerID, "iptables", "-L", "FORWARD", "-v", "-n", "-x").CombinedOutput()
	if err != nil {
		t.Fatalf("iptables -L FORWARD: %v\n%s", err, out)
	}
	var counterLine string
	for _, l := range strings.Split(string(out), "\n") {
		if strings.Contains(l, "eth1") && strings.Contains(l, "eth2") {
			counterLine = l
			break
		}
	}
	if counterLine == "" {
		t.Fatalf("ForwardAllow rule missing from the FORWARD chain:\n%s", out)
	}
	fields := strings.Fields(counterLine)
	if len(fields) == 0 || fields[0] == "0" {
		t.Errorf("ForwardAllow rule's packet counter did not increment -- iptables never saw the routed ping: %q", counterLine)
	}
}

// TestStaticRouteAcrossTwoRouters is a Tier-4 test for a static route to an
// indirectly-connected subnet -- Fase 3's other never-isolated sub-case
// (only ever exercised as part of the full networking-test scenario's
// router-1/firewall-1 pair, itself combined with VLAN trunking and NAT).
// Here it is isolated as its own minimal topology: two router nodes joined
// by a transit link, each with an explicit Routes entry pointing at the
// other's far subnet via that transit link's address, no VLAN involved at
// all. Confirms real multi-hop L3 routing via `ip route get`'s own
// resolution on both peer A and router A (see
// TestRouterConnectsTwoSeparateSubnetsWithoutVlan's own comment for why a
// reply's TTL is not used here instead). Both routers build on the framework
// FRR image: the route must be installed by FRR's staticd (kernel proto
// static), with the router holding only the network runtime's NET_ADMIN and
// NET_RAW -- the capability set FRR was rebuilt to run under.
func TestStaticRouteAcrossTwoRouters(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("router integration test needs root to wire the veth")
	}
	cli, err := docker.New(2 * time.Second)
	if err != nil {
		t.Skipf("docker unavailable: %v", err)
	}
	defer func() { _ = cli.Close() }()
	ctx := context.Background()
	if _, _, err := cli.ServerInfo(ctx); err != nil {
		t.Skipf("docker daemon unreachable: %v", err)
	}

	suffix := strconv.FormatInt(time.Now().UnixNano(), 10)
	routerAName := "heraclesr2a" + suffix
	routerBName := "heraclesr2b" + suffix
	peerAName := "heraclesr2pa" + suffix
	peerCName := "heraclesr2pc" + suffix

	img := &schema.ImageSource{Packages: &schema.ImagePackages{Apt: []string{"iproute2"}}}
	routerA := schema.Node{
		Name: routerAName, Runtime: schema.RuntimeNetwork, Image: img,
		NetworkDevice: &schema.NetworkDeviceConfig{
			Router: true,
			Routes: []schema.RouteRule{{Destination: "10.97.12.0/24", Via: "10.97.19.2"}},
		},
	}
	routerB := schema.Node{
		Name: routerBName, Runtime: schema.RuntimeNetwork, Image: img,
		NetworkDevice: &schema.NetworkDeviceConfig{
			Router: true,
			Routes: []schema.RouteRule{{Destination: "10.97.10.0/24", Via: "10.97.19.1"}},
		},
	}
	peerA := schema.Node{
		Name: peerAName, Runtime: schema.RuntimeImage,
		Image: &schema.ImageSource{Ref: "alpine:3.20"}, Cmd: []string{"sleep", "600"},
	}
	peerC := schema.Node{
		Name: peerCName, Runtime: schema.RuntimeImage,
		Image: &schema.ImageSource{Ref: "alpine:3.20"}, Cmd: []string{"sleep", "600"},
	}

	const peerAIP, peerCIP = "10.97.10.2", "10.97.12.2"
	var w wiring
	w.link(end{peerAName, "eth1", peerAIP + "/24", "10.97.10.1"}, end{routerAName, "eth1", "10.97.10.1/24", ""})
	w.link(end{routerAName, "eth2", "10.97.19.1/30", ""}, end{routerBName, "eth1", "10.97.19.2/30", ""})
	w.link(end{routerBName, "eth2", "10.97.12.1/24", ""}, end{peerCName, "eth1", peerCIP + "/24", "10.97.12.1"})
	links := w.links

	mgr := NewManager(cli, testScenarioID, itestConfig(itestImage, runnerDir(t), "", "", ""))
	// Each router's derived image is tagged by its own node name plus a
	// content hash (imagePlan's repo is per-node, not shared even for
	// identical Packages specs) -- both need their own cleanup.
	for _, n := range []schema.Node{routerA, routerB} {
		derivedRef, _, err := mgr.imagePlan(n)
		if err != nil {
			t.Fatalf("imagePlan(%s): %v", n.Name, err)
		}
		defer func() {
			// #nosec G204 -- test-only cleanup of a resolved, hash-tagged image.
			_ = exec.CommandContext(ctx, "docker", "rmi", "-f", derivedRef).Run()
		}()
	}

	layout := Layout{SpecDir: t.TempDir()}
	nodes := w.addressed([]schema.Node{routerA, routerB, peerA, peerC})
	if err := mgr.Deploy(ctx, nodes, links, nil, layout, quiet); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	defer func() {
		if err := mgr.Teardown(ctx); err != nil {
			t.Errorf("Teardown nodes: %v", err)
		}
	}()

	netnsByNode, err := mgr.RunningNamespaces(ctx, []string{routerAName, routerBName, peerAName, peerCName})
	if err != nil {
		t.Fatalf("Namespaces: %v", err)
	}
	ethernetMgr := ethernet.NewManager(netlink.New(1000), links, nodes, nil, nil)
	if faults := ethernetMgr.Attach(t.Context(), netnsByNode, quiet); len(faults) != 0 {
		t.Fatalf("wire links: %v", faults)
	}
	defer func() {
		if err := ethernetMgr.Teardown(t.Context()); err != nil {
			t.Errorf("Teardown links: %v", err)
		}
	}()

	peerAID, ok := mgr.ContainerID(peerAName)
	if !ok {
		t.Fatal("peer A container id not found after deploy")
	}
	routerAID, ok := mgr.ContainerID(routerAName)
	if !ok {
		t.Fatal("router A container id not found after deploy")
	}

	var pingOut string
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		// #nosec G204 -- fixed args, a test-only exec into the peer container.
		out, execErr := exec.CommandContext(ctx, "docker", "exec", peerAID, "ping", "-c", "3", "-W", "2", peerCIP).CombinedOutput()
		if execErr == nil && strings.Contains(string(out), "0% packet loss") {
			pingOut = string(out)
			break
		}
		time.Sleep(2 * time.Second)
	}
	if pingOut == "" {
		routerBID, _ := mgr.ContainerID(routerBName)
		var logsA, logsB []byte
		if r, logErr := cli.Logs(ctx, routerAID, false, 50); logErr == nil {
			logsA, _ = io.ReadAll(r)
			_ = r.Close()
		}
		if r, logErr := cli.Logs(ctx, routerBID, false, 50); logErr == nil {
			logsB, _ = io.ReadAll(r)
			_ = r.Close()
		}
		t.Fatalf("peer C %s not reachable from peer A through the two routers within the deadline; routerA logs:\n%s\nrouterB logs:\n%s",
			peerCIP, logsA, logsB)
	}
	// See TestRouterConnectsTwoSeparateSubnetsWithoutVlan's own comment: a
	// reply's TTL is not a reliable cross-host signal for hop count on this
	// project's WSL2/Docker Desktop host. `ip route get`'s own resolution on
	// each router is the direct, portable proof of a genuine two-hop path
	// instead: peer A must resolve peer C through router A (the first hop),
	// and router A itself must resolve peer C through router B (the second
	// hop, the static Route this test authored) -- proving both hops are
	// real, not just the end-to-end connectivity.
	// #nosec G204 -- fixed args, a test-only exec into the peer container.
	peerRouteOut, err := exec.CommandContext(ctx, "docker", "exec", peerAID, "ip", "route", "get", peerCIP).CombinedOutput()
	if err != nil {
		t.Fatalf("ip route get %s (peer A): %v\n%s", peerCIP, err, peerRouteOut)
	}
	if !strings.Contains(string(peerRouteOut), "via 10.97.10.1") {
		t.Errorf("peer A did not resolve peer C through router A (want \"via 10.97.10.1\"):\n%s", peerRouteOut)
	}
	// #nosec G204 -- fixed args, a test-only exec into the router container.
	routerRouteOut, err := exec.CommandContext(ctx, "docker", "exec", routerAID, "ip", "route", "get", peerCIP).CombinedOutput()
	if err != nil {
		t.Fatalf("ip route get %s (router A): %v\n%s", peerCIP, err, routerRouteOut)
	}
	if !strings.Contains(string(routerRouteOut), "via 10.97.19.2") {
		t.Errorf("router A did not resolve peer C through router B's static route (want \"via 10.97.19.2\"):\n%s", routerRouteOut)
	}
	// #nosec G204 -- fixed args, a test-only exec into the router container.
	installed, err := exec.CommandContext(ctx, "docker", "exec", routerAID, "ip", "route", "show", "10.97.12.0/24").CombinedOutput()
	if err != nil || !strings.Contains(string(installed), "proto static") {
		t.Errorf("router A's route was not installed by FRR's staticd (want \"proto static\"): %v\n%s", err, installed)
	}
	// 0x3000 is exactly CAP_NET_ADMIN|CAP_NET_RAW: FRR runs inside the
	// network runtime's own capability set, nothing added for it.
	// #nosec G204 -- fixed args, a test-only exec into the router container.
	caps, err := exec.CommandContext(ctx, "docker", "exec", routerAID, "sh", "-c", "grep CapEff /proc/1/status").CombinedOutput()
	if err != nil || !strings.Contains(string(caps), "0000000000003000") {
		t.Errorf("router A runs with capabilities beyond NET_ADMIN/NET_RAW: %v\n%s", err, caps)
	}
}
