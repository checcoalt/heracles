package deployment

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"heracles/backend/adapters/docker"
	"heracles/backend/domain/medium"
	"heracles/backend/domain/openplc"
	"heracles/backend/domain/scenario"
	"heracles/backend/schema"
	"heracles/backend/schema/render"

	cerrdefs "github.com/containerd/errdefs"
)

// fakeDeployer records what it was asked to do instead of touching Docker, so
// the manager can be tested without a daemon. failAt makes the Nth Deploy call
// fail; stopErr makes every Stop fail; honorCtx makes Stop and Remove refuse a
// cancelled context before recording anything, like a real daemon call would.
type fakeDeployer struct {
	imageID string
	// mu guards what a deploy and a teardown record, which work on several
	// nodes at once.
	mu         sync.Mutex
	deployed   []docker.ContainerSpec
	built      []string
	buildSpecs []docker.BuildSpec
	// pulled records each EnsureImage call as "ref always=<bool>";
	// pullErr makes EnsureImage fail.
	pulled    []string
	pullErr   bool
	stopped   []string
	restarted []string
	// paused and unpaused record Pause and Unpause; pauseErr and unpauseErr
	// make them fail. lifecycle records unpause, stop and remove in order.
	paused     []string
	unpaused   []string
	pauseErr   bool
	unpauseErr bool
	lifecycle  []string
	removed    []string
	calls      int
	failAt     int
	// onDeploy, when set, runs inside Deploy before it returns.
	onDeploy  func()
	buildErr  bool
	stopErr   bool
	netnsErr  bool
	removeErr bool
	// restartErr makes Restart fail.
	restartErr bool
	// ensureNetworkErr/removeNetworkErr make EnsureNetwork/RemoveNetwork
	// fail, for the Deploy/Teardown network-lifecycle error paths.
	ensureNetworkErr bool
	removeNetworkErr bool
	removedNetworks  []string
	// networkLabels are the labels the last EnsureNetwork was given.
	networkLabels map[string]string
	// logsErr makes Logs fail, and logsOut replaces its default body when set,
	// so the quoting of a dead container's output can be driven from a test.
	logsErr bool
	logsOut string
	// inspectErr makes Inspect fail and inspectNoIP makes it report a running
	// container that has no address yet, the two states an openplc node's
	// provisioning has to refuse before it can reach the runtime's REST API.
	inspectErr  bool
	inspectNoIP bool
	// inspectNoIPCalls, when positive, makes Inspect report no address for
	// exactly that many leading calls before reporting a real one from then
	// on -- scripts the "Docker hasn't caught up yet" race waitForAddress
	// retries through, as opposed to inspectNoIP's permanent no-address.
	inspectNoIPCalls int
	inspectCalls     int
	// inspectExit, when set, makes Inspect report a container that has
	// already exited with that code and so has no address.
	inspectExit *int
	honorCtx    bool
	swept       []map[string]string
	execed      []string
	execCode    int
	execOut     string
	execErr     bool
	// execFn, when set, computes Exec's result per-argv instead of the fixed
	// execCode/execOut/execErr fields - used to script a probe sequence (e.g.
	// FindShell trying several candidate shells).
	execFn func(argv []string) (int, string, error)
	// waitCode, when set, makes Wait answer at once with that exit status, as
	// for a one-shot container; copyOut and copyErr answer CopyFrom.
	waitCode *int
	copyOut  []byte
	copyErr  bool
	copied   []string
	// exited and gone hold the ids of containers that stopped and of ones the
	// daemon no longer knows; exitOnNetns stops that id at its Netns call.
	exited, gone map[string]bool
	exitOnNetns  string
	// imageErr makes ImageID fail.
	imageErr error
}

func (f *fakeDeployer) Build(_ context.Context, spec docker.BuildSpec) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.buildErr {
		return errors.New("build failed")
	}
	f.built = append(f.built, spec.Tag)
	f.buildSpecs = append(f.buildSpecs, spec)
	if spec.Output != nil {
		spec.Output("output of " + spec.Tag)
	}
	return nil
}

func (f *fakeDeployer) EnsureImage(_ context.Context, ref string, always bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.pullErr {
		return errors.New("pull failed")
	}
	f.pulled = append(f.pulled, fmt.Sprintf("%s always=%t", ref, always))
	return nil
}

// ImageID returns imageID, or imageErr when set.
func (f *fakeDeployer) ImageID(context.Context, string) (string, error) {
	return f.imageID, f.imageErr
}

func (f *fakeDeployer) Deploy(_ context.Context, spec docker.ContainerSpec) (string, error) {
	f.mu.Lock()
	f.calls++
	fail := f.failAt == f.calls
	if !fail {
		f.deployed = append(f.deployed, spec)
	}
	f.mu.Unlock()
	if fail {
		return "", errors.New("deploy failed")
	}
	if f.onDeploy != nil {
		f.onDeploy()
	}
	return "id-" + spec.Name, nil
}

// specOf returns the spec node was deployed with: nodes start in any order.
func (f *fakeDeployer) specOf(t *testing.T, node string) docker.ContainerSpec {
	t.Helper()
	i := slices.IndexFunc(f.deployed, func(s docker.ContainerSpec) bool { return s.Hostname == node })
	if i < 0 {
		t.Fatalf("node %q was not deployed", node)
	}
	return f.deployed[i]
}

// deployedIDs returns, sorted, the ids of the containers deployed.
func (f *fakeDeployer) deployedIDs() []string {
	ids := make([]string, len(f.deployed))
	for i, spec := range f.deployed {
		ids[i] = "id-" + spec.Name
	}
	slices.Sort(ids)
	return ids
}

func (f *fakeDeployer) Netns(_ context.Context, id string) (string, error) {
	if id == f.exitOnNetns {
		f.exited = map[string]bool{id: true}
	}
	if f.netnsErr || f.exited[id] {
		return "", errors.New("netns failed")
	}
	return "/proc/ns/" + id, nil
}

func (f *fakeDeployer) Stop(ctx context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.honorCtx && ctx.Err() != nil {
		return ctx.Err()
	}
	f.stopped = append(f.stopped, id)
	f.lifecycle = append(f.lifecycle, "stop "+id)
	if f.stopErr {
		return errors.New("stop failed")
	}
	return nil
}

// Wait blocks until ctx is done: no container of this fake ever exits.
func (f *fakeDeployer) Wait(ctx context.Context, _ string) (int, error) {
	if f.waitCode != nil {
		return *f.waitCode, nil
	}
	<-ctx.Done()
	return 0, ctx.Err()
}

func (f *fakeDeployer) Restart(_ context.Context, id string) error {
	if f.restartErr {
		return errors.New("restart failed")
	}
	f.restarted = append(f.restarted, id)
	return nil
}

// Pause records id, or fails with pauseErr.
func (f *fakeDeployer) Pause(_ context.Context, id string) error {
	if f.pauseErr {
		return errors.New("pause failed")
	}
	f.paused = append(f.paused, id)
	return nil
}

// Unpause records id, or fails with unpauseErr.
func (f *fakeDeployer) Unpause(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lifecycle = append(f.lifecycle, "unpause "+id)
	if f.unpauseErr {
		return errors.New("unpause failed")
	}
	f.unpaused = append(f.unpaused, id)
	return nil
}

func (f *fakeDeployer) Remove(ctx context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.honorCtx && ctx.Err() != nil {
		return ctx.Err()
	}
	f.removed = append(f.removed, id)
	f.lifecycle = append(f.lifecycle, "remove "+id)
	if f.removeErr {
		return errors.New("remove failed")
	}
	return nil
}

func (f *fakeDeployer) EnsureNetwork(_ context.Context, _ string, labels map[string]string) (string, string, error) {
	f.networkLabels = labels
	if f.ensureNetworkErr {
		return "", "", errors.New("ensure network failed")
	}
	return "net-id", "172.30.0.0/16", nil
}

func (f *fakeDeployer) RemoveNetwork(_ context.Context, id string) error {
	f.removedNetworks = append(f.removedNetworks, id)
	if f.removeNetworkErr {
		return errors.New("remove network failed")
	}
	return nil
}

// CopyFrom answers copyOut as the path's tar stream, or fails with copyErr
// or when no copyOut is set.
func (f *fakeDeployer) CopyFrom(_ context.Context, id, path string) (io.ReadCloser, error) {
	f.copied = append(f.copied, id+":"+path)
	if f.copyErr || f.copyOut == nil {
		return nil, errors.New("copy failed")
	}
	return io.NopCloser(bytes.NewReader(f.copyOut)), nil
}

func (f *fakeDeployer) Logs(_ context.Context, id string, _ bool, _ int) (io.ReadCloser, error) {
	if f.logsErr {
		return nil, errors.New("logs failed")
	}
	if f.logsOut != "" {
		return io.NopCloser(strings.NewReader(f.logsOut)), nil
	}
	return io.NopCloser(strings.NewReader("log " + id)), nil
}

func (f *fakeDeployer) Inspect(_ context.Context, id string) (docker.ContainerState, error) {
	if f.gone[id] {
		return docker.ContainerState{}, fmt.Errorf("inspect container %s: %w", id, cerrdefs.ErrNotFound)
	}
	if f.exited[id] {
		return docker.ContainerState{State: docker.StatusExited}, nil
	}
	if f.inspectErr {
		return docker.ContainerState{}, errors.New("inspect failed")
	}
	if f.inspectExit != nil {
		return docker.ContainerState{State: docker.StatusExited, ExitCode: *f.inspectExit}, nil
	}
	if f.inspectNoIP {
		return docker.ContainerState{State: docker.StatusRunning}, nil
	}
	if f.inspectNoIPCalls > 0 {
		f.inspectCalls++
		if f.inspectCalls <= f.inspectNoIPCalls {
			return docker.ContainerState{State: docker.StatusRunning}, nil
		}
	}
	return docker.ContainerState{State: docker.StatusRunning, IP: "10.0.0.1"}, nil
}

func (f *fakeDeployer) Stats(_ context.Context, _ string) (docker.ContainerMetrics, error) {
	return docker.ContainerMetrics{CPUPercent: 1.5, MemBytes: 100}, nil
}

func (f *fakeDeployer) RemoveByLabels(_ context.Context, labels map[string]string) (int, error) {
	f.swept = append(f.swept, labels)
	return 0, nil
}

func (f *fakeDeployer) Exec(_ context.Context, id string, argv []string) (int, string, error) {
	f.execed = append(f.execed, id)
	if f.execFn != nil {
		return f.execFn(argv)
	}
	if f.execErr {
		return 0, "", errors.New("exec failed")
	}
	return f.execCode, f.execOut, nil
}

func (f *fakeDeployer) OpenShell(context.Context, string, []string) (docker.ShellSession, error) {
	return nil, errors.New("fakeDeployer.OpenShell not implemented")
}

func (f *fakeDeployer) OpenBridge(context.Context, string, string, []string) (docker.ShellSession, error) {
	return nil, errors.New("fakeDeployer.OpenBridge not implemented")
}

func (f *fakeDeployer) HostInventory(context.Context) (docker.HostInventory, error) {
	return docker.HostInventory{}, nil
}

func (f *fakeDeployer) RemoveResource(context.Context, docker.ResourceKind, string) error {
	return nil
}

func (f *fakeDeployer) Prune(context.Context, docker.ResourceKind) (docker.PruneResult, error) {
	return docker.PruneResult{}, nil
}

const testScenarioID = "demo"

// testHomeID is the home id of every test manager.
const testHomeID = "testhome"

const testRunnerImage = "heracles/node-runner:test"

const testRunnerContext = "runners/node-runner"

const testQemuImage = "heracles/qemu-runner:test"

const testQemuContext = "runners/qemu-runner"

const testFRRImage = "heracles/frr:test"

const testFRRContext = "runners/frr"

const testOpenPLCImage = "heracles/openplc-runner:test"

const testOpenPLCContext = "runners"

const testOpenPLCDockerfile = "openplc-runner/Dockerfile"

// testOpenPLCStep is the host's default openplc bridge step.
const testOpenPLCStep = 250 * time.Millisecond

const testHardwareImage = "alpine:test"

var testHardwareIdleCmd = []string{"sleep", "infinity"}

// testHardwareDevices is the host device inventory a hardware-in-the-loop
// plant's logical device name is resolved against.
var testHardwareDevices = map[string]string{"mcu-a": "/dev/ttyACM0"}

// testHilHandshakeMs is the startup window compiled into a hardware-in-the-loop
// plant's spec, from the host's [hardware] section.
const testHilHandshakeMs int64 = 5000

// testBusExchangeTimeout is the field-bus exchange bound compiled into every
// node's spec, from the host's [signal] section.
const testBusExchangeTimeout = 5 * time.Second

var sampleNodes = []schema.Node{
	{Name: "plc1", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "img1"}, Cmd: []string{"run"}, Env: []string{"A=1"}},
	{Name: "sim1", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "img2"}},
}

// busMount is the fixed bus-mount fixture deployment tests supply as literal
// Layout.Mounts data, in place of a real medium's GuestMounts call --
// deployment's own tests stay ignorant of which medium declared a mount, the
// same way they already supplied a bare host path via the old Layout.BusDir.
func busMount() medium.Mount { return medium.Mount{HostPath: "/srv/var/bus", ContainerPath: "/bus"} }

// mountsFor builds a Layout.Mounts map giving each named node the fixed bus
// mount, for tests that assert on its presence.
func mountsFor(nodes ...string) map[string][]medium.Mount {
	m := make(map[string][]medium.Mount, len(nodes))
	for _, n := range nodes {
		m[n] = []medium.Mount{busMount()}
	}
	return m
}

// TestSpecForRunsACommandUnderInit checks a node given a command runs it under
// Docker's init, and an image left to its own command stays PID 1.
func TestSpecForRunsACommandUnderInit(t *testing.T) {
	m := testManager(&fakeDeployer{})
	node := sampleNodes[0]
	for _, cmd := range [][]string{nil, {"sleep", "infinity"}} {
		node.Cmd = cmd
		spec, err := m.specFor(t.Context(), node, nil, nil, nil, Layout{Mounts: mountsFor("plc1")})
		if err != nil {
			t.Fatal(err)
		}
		if spec.Init != (cmd != nil) {
			t.Errorf("command %v: Init = %v; an image's own command keeps PID 1", cmd, spec.Init)
		}
	}
}

// TestSpecForRunnerIsPID1 checks a node granted NET_RAW starts the runner
// itself: an init in between, not root, would lose the capability, and
// no-new-privileges refuses the interpreter's own grant after that.
func TestSpecForRunnerIsPID1(t *testing.T) {
	m := testManager(&fakeDeployer{})
	node := schema.Node{
		Name:       "rtu",
		Runtime:    schema.RuntimeController,
		Controller: &schema.Controller{Script: "files/rtu.py", Step: 100 * time.Millisecond},
		Security:   &schema.ContainerSecurity{CapAdd: []schema.Capability{schema.CapabilityNetRaw}},
	}
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "files"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "files", "rtu.py"), []byte("def scan(io, dt):\n    pass\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	spec, err := m.specFor(t.Context(), node, nil, nil, nil, Layout{SpecDir: t.TempDir(), SrcDir: dir})
	if err != nil {
		t.Fatalf("specFor: %v", err)
	}
	if spec.Init || !slices.Equal(spec.Entrypoint, []string{gooseInterpreter, "-m", "runner"}) {
		t.Fatalf("Init = %v, entrypoint = %v; want the capable interpreter as PID 1", spec.Init, spec.Entrypoint)
	}
}

// TestSpecForImageNode checks an image node maps onto a spec running the author's
// image with the bus bind mount added and no spec mount.
func TestSpecForImageNode(t *testing.T) {
	m := testManager(&fakeDeployer{})
	spec, err := m.specFor(t.Context(), sampleNodes[0], nil, nil, nil, Layout{Mounts: mountsFor("plc1")})
	if err != nil {
		t.Fatalf("specFor: %v", err)
	}
	if spec.Name != "heracles-testhome-demo-plc1" || spec.Image != "img1" {
		t.Fatalf("spec name/image wrong: %+v", spec)
	}
	if spec.Hostname != "plc1" {
		t.Fatalf("hostname = %q, want the bare node name", spec.Hostname)
	}
	if spec.Labels[docker.ScenarioLabel] != testScenarioID || spec.Labels[docker.NodeLabel] != "plc1" {
		t.Fatalf("labels = %v, want ownership labels", spec.Labels)
	}
	if len(spec.Binds) != 1 || spec.Binds[0] != "/srv/var/bus:/bus" {
		t.Fatalf("bind = %v, want only the bus mount", spec.Binds)
	}
}

// TestSpecForNodeGetsExtraDeclaredMounts checks a node whose Layout.Mounts
// entry declares more than the shared bus mount (a domain/medium.GuestMounter
// contributing its own control socket, e.g.) gets every one of them
// bind-mounted, in order.
func TestSpecForNodeGetsExtraDeclaredMounts(t *testing.T) {
	node := schema.Node{
		Name:    "ctl1",
		Runtime: schema.RuntimeImage,
		Image:   &schema.ImageSource{Ref: "img1"},
	}
	m := testManager(&fakeDeployer{})
	spec, err := m.specFor(t.Context(), node, nil, nil, nil, Layout{Mounts: map[string][]medium.Mount{"ctl1": {busMount(), {HostPath: "/srv/var/ctl/ctl1.sock", ContainerPath: "/ctl.sock"}}}})
	if err != nil {
		t.Fatalf("specFor: %v", err)
	}
	wantBinds := []string{"/srv/var/bus:/bus", "/srv/var/ctl/ctl1.sock:/ctl.sock"}
	if len(spec.Binds) != len(wantBinds) || spec.Binds[0] != wantBinds[0] || spec.Binds[1] != wantBinds[1] {
		t.Fatalf("binds = %v, want %v", spec.Binds, wantBinds)
	}
}

// TestSpecForHostAccess checks a node's Binds and PublishedPorts reach the
// ContainerSpec on top of the runtime's own fixed mounts.
func TestSpecForHostAccess(t *testing.T) {
	node := schema.Node{
		Name:           "custom1",
		Runtime:        schema.RuntimeImage,
		Image:          &schema.ImageSource{Ref: "img1"},
		Binds:          []string{"/opt/plugin:/opt/plugin:ro"},
		PublishedPorts: []schema.PublishedPort{{HostPort: 8888, ContainerPort: 8888, Proto: schema.PortTCP}},
	}
	cfg := testManagerConfig()
	cfg.BindMountAllowlist = []string{"/opt/plugin"}
	m := NewManager(&fakeDeployer{}, testScenarioID, cfg)
	spec, err := m.specFor(t.Context(), node, nil, nil, nil, Layout{Mounts: mountsFor("custom1")})
	if err != nil {
		t.Fatalf("specFor: %v", err)
	}
	wantBinds := []string{"/srv/var/bus:/bus", "/opt/plugin:/opt/plugin:ro"}
	if len(spec.Binds) != len(wantBinds) || spec.Binds[0] != wantBinds[0] || spec.Binds[1] != wantBinds[1] {
		t.Fatalf("binds = %v, want %v", spec.Binds, wantBinds)
	}
	if len(spec.PublishedPorts) != 1 || spec.PublishedPorts[0] != "8888:8888" {
		t.Fatalf("publishedPorts = %v, want [8888:8888]", spec.PublishedPorts)
	}
}

// TestSpecForImageNodeConfig checks an image node's scenario-relative bind
// is materialized under SpecDir and bind-mounted read-only at the container
// path the node authored -- not a guessed "/etc/<basename>", which would
// miss an image like telegraf that expects its config nested under
// "/etc/telegraf/".
func TestSpecForImageNodeConfig(t *testing.T) {
	srcDir := t.TempDir()
	specDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(srcDir, "files"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	const conf = "[agent]\n  interval = \"1s\"\n"
	if err := os.WriteFile(filepath.Join(srcDir, "files", "telegraf.conf"), []byte(conf), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	node := schema.Node{
		Name:    "telegraf1",
		Runtime: schema.RuntimeImage,
		Image:   &schema.ImageSource{Ref: "telegraf:latest"},
		Binds:   []string{"files/telegraf.conf:/etc/telegraf/telegraf.conf"},
	}
	m := testManager(&fakeDeployer{})
	spec, err := m.specFor(t.Context(), node, nil, nil, nil, Layout{Mounts: mountsFor("telegraf1"), SrcDir: srcDir, SpecDir: specDir})
	if err != nil {
		t.Fatalf("specFor: %v", err)
	}
	if len(spec.Binds) != 2 || !strings.HasSuffix(spec.Binds[1], ":/etc/telegraf/telegraf.conf:ro") {
		t.Fatalf("binds = %v, want the config mounted read-only at /etc/telegraf/telegraf.conf", spec.Binds)
	}
	hostPath := strings.TrimSuffix(spec.Binds[1], ":/etc/telegraf/telegraf.conf:ro")
	data, err := os.ReadFile(hostPath)
	if err != nil {
		t.Fatalf("read materialized config: %v", err)
	}
	if string(data) != conf {
		t.Fatalf("materialized config = %q, want %q", data, conf)
	}
}

// TestSpecForNetworkNode checks a network node runs its own image with the
// node's cmd/env passed through, NET_ADMIN/NET_RAW granted, and no bus mount
// and no spec mount (it is as opaque as a vm node).
func TestSpecForNetworkNode(t *testing.T) {
	node := schema.Node{
		Name:    "sw1",
		Runtime: schema.RuntimeNetwork,
		Image:   &schema.ImageSource{Ref: "bridge-img"},
		Cmd:     []string{"/bin/sh", "-c", "bridge-setup"},
		Env:     []string{"NAT_IFACE=eth1"},
	}
	m := testManager(&fakeDeployer{})
	// Hand it a layout that *does* carry a mount, so "want none" is a real
	// assertion about the branch rather than a restatement of the input.
	layout := Layout{Mounts: map[string][]medium.Mount{"plc-real": {{HostPath: "/tmp/bus", ContainerPath: "/bus"}}}}
	spec, err := m.specFor(t.Context(), node, nil, nil, nil, layout)
	if err != nil {
		t.Fatalf("specFor: %v", err)
	}
	if spec.Image != "bridge-img" {
		t.Fatalf("image = %q, want the node's own image", spec.Image)
	}
	if len(spec.Cmd) != 3 || spec.Cmd[2] != "bridge-setup" {
		t.Fatalf("cmd = %v, want the node's cmd passed through", spec.Cmd)
	}
	if len(spec.Env) != 1 || spec.Env[0] != "NAT_IFACE=eth1" {
		t.Fatalf("env = %v, want the node's env passed through", spec.Env)
	}
	if len(spec.Binds) != 0 {
		t.Fatalf("binds = %v, want none: a network node does not touch the field bus", spec.Binds)
	}
	if len(spec.CapAdd) != 2 || spec.CapAdd[0] != "NET_ADMIN" || spec.CapAdd[1] != "NET_RAW" {
		t.Fatalf("capAdd = %v, want [NET_ADMIN NET_RAW]", spec.CapAdd)
	}
	// Forwarding has to be granted at creation: /proc/sys is read-only inside the
	// container, so a node whose script tries to switch it on dies at startup --
	// and dies before its interfaces are wired, which surfaces as an opaque
	// wiring failure rather than as the permission error it is.
	if spec.Sysctls["net.ipv4.ip_forward"] != "1" {
		t.Fatalf("sysctls = %v, want net.ipv4.ip_forward=1", spec.Sysctls)
	}
	if spec.Sysctls["net.ipv6.conf.all.disable_ipv6"] != "1" || spec.Sysctls["net.ipv6.conf.default.disable_ipv6"] != "1" {
		t.Fatalf("sysctls = %v, want IPv6 off", spec.Sysctls)
	}
	// A VRRP virtual address resolves to the virtual MAC only with these,
	// whatever the host's own defaults are (a namespace inherits them): a
	// strict rp_filter drops the ARP requests for it.
	for key, want := range map[string]string{
		"net.ipv4.conf.all.arp_ignore":     "1",
		"net.ipv4.conf.all.arp_filter":     "0",
		"net.ipv4.conf.default.arp_filter": "0",
		"net.ipv4.conf.all.rp_filter":      "2",
		"net.ipv4.conf.default.rp_filter":  "2",
	} {
		if spec.Sysctls[key] != want {
			t.Fatalf("sysctls = %v, want %s=%s", spec.Sysctls, key, want)
		}
	}
}

// TestSpecForNonNetworkNodeForwardsNothing checks an image node is pinned to
// forward nothing, and that every runtime but network is an endpoint: a
// compromised node must not route between the links it holds.
func TestSpecForNonNetworkNodeForwardsNothing(t *testing.T) {
	m := testManager(&fakeDeployer{})
	spec, err := m.specFor(t.Context(), sampleNodes[0], nil, nil, nil, Layout{})
	if err != nil {
		t.Fatalf("specFor: %v", err)
	}
	if !reflect.DeepEqual(spec.Sysctls, endpointSysctls) {
		t.Fatalf("sysctls = %v, want forwarding off", spec.Sysctls)
	}
	for runtime, p := range runtimeProfiles {
		if runtime != schema.RuntimeNetwork && !reflect.DeepEqual(p.sysctls, endpointSysctls) {
			t.Errorf("runtime %q sysctls = %v, want the endpoint pin", runtime, p.sysctls)
		}
	}
}

// TestSpecForNetworkNodeScript checks a network node with Script set has its
// script content read from srcDir, written to a per-node host file, and
// bind-mounted at networkScriptMount - with Cmd rewritten to run it via
// /bin/sh, ignoring any node.Cmd (mutually exclusive by validation already,
// but specFor itself must also prefer Script).
func TestSpecForNetworkNodeScript(t *testing.T) {
	srcDir := t.TempDir()
	specDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(srcDir, "files"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "files", "sw1.sh"), []byte("#!/bin/sh\necho hi\n"), 0o644); err != nil {
		t.Fatalf("write script: %v", err)
	}
	node := schema.Node{
		Name:    "sw1",
		Runtime: schema.RuntimeNetwork,
		Image:   &schema.ImageSource{Ref: "bridge-img"},
		Script:  "files/sw1.sh",
	}
	m := testManager(&fakeDeployer{})
	spec, err := m.specFor(t.Context(), node, nil, nil, nil, Layout{SrcDir: srcDir, SpecDir: specDir})
	if err != nil {
		t.Fatalf("specFor: %v", err)
	}
	if len(spec.Cmd) != 2 || spec.Cmd[0] != "/bin/sh" || spec.Cmd[1] != networkScriptMount {
		t.Fatalf("cmd = %v, want [/bin/sh %s]", spec.Cmd, networkScriptMount)
	}
	if len(spec.Binds) != 1 || !strings.HasSuffix(spec.Binds[0], ":"+networkScriptMount) {
		t.Fatalf("binds = %v, want the script mounted at %s", spec.Binds, networkScriptMount)
	}
	hostPath := strings.TrimSuffix(spec.Binds[0], ":"+networkScriptMount)
	data, err := os.ReadFile(hostPath)
	if err != nil {
		t.Fatalf("read materialized script: %v", err)
	}
	if string(data) != "#!/bin/sh\necho hi\n" {
		t.Fatalf("materialized script = %q", data)
	}
}

// TestSpecForNetworkNodeNetworkDevice checks a network node with NetworkDevice
// set has its generated script (not a file read from srcDir) written to a
// per-node host file and bind-mounted at networkScriptMount, exactly like
// Script's path but sourced from render.NetworkScript instead.
func TestSpecForNetworkNodeNetworkDevice(t *testing.T) {
	specDir := t.TempDir()
	node := schema.Node{
		Name:          "fw1",
		Runtime:       schema.RuntimeNetwork,
		Image:         &schema.ImageSource{Ref: "bridge-img"},
		NetworkDevice: &schema.NetworkDeviceConfig{NAT: "eth0"},
	}
	m := testManager(&fakeDeployer{})
	spec, err := m.specFor(t.Context(), node, nil, nil, nil, Layout{SpecDir: specDir})
	if err != nil {
		t.Fatalf("specFor: %v", err)
	}
	if len(spec.Cmd) != 2 || spec.Cmd[0] != "/bin/sh" || spec.Cmd[1] != networkScriptMount {
		t.Fatalf("cmd = %v, want [/bin/sh %s]", spec.Cmd, networkScriptMount)
	}
	if len(spec.Binds) != 1 || !strings.HasSuffix(spec.Binds[0], ":"+networkScriptMount) {
		t.Fatalf("binds = %v, want the generated script mounted at %s", spec.Binds, networkScriptMount)
	}
	hostPath := strings.TrimSuffix(spec.Binds[0], ":"+networkScriptMount)
	data, err := os.ReadFile(hostPath)
	if err != nil {
		t.Fatalf("read materialized script: %v", err)
	}
	if string(data) != render.NetworkScript(node.NetworkDevice) {
		t.Fatalf("materialized script = %q, want render.NetworkScript's output", data)
	}
}

// TestSpecForNetworkNodeScriptEscapes checks a Script path that escapes the
// scenario's source directory is rejected rather than read.
func TestSpecForNetworkNodeScriptEscapes(t *testing.T) {
	srcDir := t.TempDir()
	node := schema.Node{
		Name:    "sw1",
		Runtime: schema.RuntimeNetwork,
		Image:   &schema.ImageSource{Ref: "bridge-img"},
		Script:  "../../etc/passwd",
	}
	m := testManager(&fakeDeployer{})
	if _, err := m.specFor(t.Context(), node, nil, nil, nil, Layout{SrcDir: srcDir, SpecDir: t.TempDir()}); err == nil {
		t.Fatal("expected an error for a script path escaping the scenario source directory")
	}
}

// TestSpecForRunnerNode checks a non-image node runs the runner image with its
// compiled spec written under SpecDir, mounted at specMount, and passed as the
// command argument.
func TestSpecForRunnerNode(t *testing.T) {
	srcDir := t.TempDir()
	specDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(srcDir, "ctrl.py"), []byte("def scan(io, dt):\n    pass\n"), 0o600); err != nil {
		t.Fatalf("write script: %v", err)
	}
	node := schema.Node{
		Name:       "plc",
		Runtime:    schema.RuntimeController,
		Controller: &schema.Controller{Script: "ctrl.py", Step: 50 * time.Millisecond},
	}

	m := testManager(&fakeDeployer{})
	spec, err := m.specFor(t.Context(), node, nil, nil, nil, Layout{Mounts: mountsFor("plc"), SrcDir: srcDir, SpecDir: specDir})
	if err != nil {
		t.Fatalf("specFor: %v", err)
	}
	if spec.Image != testRunnerImage {
		t.Fatalf("image = %q, want the runner image", spec.Image)
	}
	if len(spec.Cmd) != 1 || spec.Cmd[0] != specMount {
		t.Fatalf("cmd = %v, want [%s]", spec.Cmd, specMount)
	}
	wantMount := filepath.Join(specDir, "plc.json") + ":" + specMount + ":ro"
	if len(spec.Binds) != 2 || spec.Binds[1] != wantMount {
		t.Fatalf("binds = %v, want the bus and spec mounts", spec.Binds)
	}
	if _, err := os.Stat(filepath.Join(specDir, "plc.json")); err != nil {
		t.Fatalf("spec file not written: %v", err)
	}
}

// TestDeployBuildsRunnerImageOnce checks a deploy with a runner node builds the
// runner image exactly once (not once per node), before starting the containers.
func TestDeployBuildsRunnerImageOnce(t *testing.T) {
	srcDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(srcDir, "ctrl.py"), []byte("def scan(io, dt):\n    pass\n"), 0o600); err != nil {
		t.Fatalf("write script: %v", err)
	}
	nodes := []schema.Node{
		{Name: "img1", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "img"}},
		{Name: "plc", Runtime: schema.RuntimeController, Controller: &schema.Controller{Script: "ctrl.py", Step: time.Millisecond}},
		{Name: "plant", Runtime: schema.RuntimePlant},
	}
	f := &fakeDeployer{}
	m := testManager(f)
	if err := m.Deploy(context.Background(), nodes, nil, nil, Layout{SrcDir: srcDir, SpecDir: t.TempDir()}, nil); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	if len(f.built) != 1 || f.built[0] != testRunnerImage {
		t.Fatalf("built = %v, want exactly one build of %q", f.built, testRunnerImage)
	}
}

// TestDeployReportsEachStep checks Deploy reports the network, the image
// steps with their build output under the image's tag, then each node.
func TestDeployReportsEachStep(t *testing.T) {
	nodes := []schema.Node{
		{Name: "plant", Runtime: schema.RuntimePlant},
		{Name: "img", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "alpine"}},
	}
	var reported []string
	m := testManager(&fakeDeployer{})
	if err := m.Deploy(context.Background(), nodes, nil, nil, Layout{SpecDir: t.TempDir()}, func(msg string) { reported = append(reported, msg) }); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	want := []string{
		"network heracles-" + testHomeID + "-" + testScenarioID + "-net ready (172.30.0.0/16)",
		"building " + testRunnerImage,
		testRunnerImage + ": output of " + testRunnerImage,
		"built " + testRunnerImage,
		"pulling alpine",
		"node img started",
		"node plant started",
	}
	// The nodes start in any order
	slices.Sort(reported[len(reported)-2:])
	if !slices.Equal(reported, want) {
		t.Fatalf("reported = %q, want %q", reported, want)
	}
}

// TestDeployImageOnlyBuildsNothing checks a scenario of only author images builds
// no runner image.
func TestDeployImageOnlyBuildsNothing(t *testing.T) {
	f := &fakeDeployer{}
	m := testManager(f)
	if err := m.Deploy(context.Background(), sampleNodes, nil, nil, Layout{}, nil); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	if len(f.built) != 0 {
		t.Fatalf("built = %v, want no build for an image-only scenario", f.built)
	}
}

// TestDeployBuildFailureStops checks a runner-image build failure fails the deploy
// before any container starts.
func TestDeployBuildFailureStops(t *testing.T) {
	f := &fakeDeployer{buildErr: true}
	m := testManager(f)
	node := schema.Node{Name: "plant", Runtime: schema.RuntimePlant}
	if err := m.Deploy(context.Background(), []schema.Node{node}, nil, nil, Layout{}, nil); err == nil {
		t.Fatal("Deploy() = nil, want a build error")
	}
	if len(f.deployed) != 0 {
		t.Fatalf("deployed %d nodes despite a build failure, want 0", len(f.deployed))
	}
	if len(f.removedNetworks) != 1 {
		t.Fatalf("removed networks = %v, want the scenario network removed after the failed build", f.removedNetworks)
	}
}

// TestSpecForRunnerNodeMissingScript checks a controller whose script cannot be
// read fails specFor rather than deploying a broken node.
func TestSpecForRunnerNodeMissingScript(t *testing.T) {
	node := schema.Node{
		Name:       "plc",
		Runtime:    schema.RuntimeController,
		Controller: &schema.Controller{Script: "absent.py", Step: time.Millisecond},
	}
	m := testManager(&fakeDeployer{})
	if _, err := m.specFor(t.Context(), node, nil, nil, nil, Layout{SrcDir: t.TempDir(), SpecDir: t.TempDir()}); err == nil {
		t.Fatal("expected an error for a missing controller script")
	}
}

// TestSpecForVMNode checks a vm node runs the qemu-runner image with its compiled
// spec and disk mounted, its disk taken from the library, and no bus mount.
func TestSpecForVMNode(t *testing.T) {
	specDir := t.TempDir()
	node, nodes, links := vmTopology("workstation", wire{"eth1", "10.10.0.5/24", "plc", "10.10.0.1/24"})

	m := testManager(&fakeDeployer{})
	spec, err := m.specFor(t.Context(), node, nodes, links, nil, Layout{SpecDir: specDir, VMDir: "/srv/vm"})
	if err != nil {
		t.Fatalf("specFor: %v", err)
	}
	if spec.Image != testQemuImage {
		t.Fatalf("image = %q, want the qemu-runner image", spec.Image)
	}
	if len(spec.Cmd) != 1 || spec.Cmd[0] != specMount {
		t.Fatalf("cmd = %v, want [%s]", spec.Cmd, specMount)
	}
	wantSpec := filepath.Join(specDir, "workstation.json") + ":" + specMount + ":ro"
	wantDisk := "/srv/vm/win10.qcow2:/vm/win10.qcow2:ro"
	if len(spec.Binds) != 2 || spec.Binds[0] != wantSpec || spec.Binds[1] != wantDisk {
		t.Fatalf("binds = %v, want the spec and read-only disk mounts, no bus and no pcap", spec.Binds)
	}
	if !slices.Equal(spec.Devices, []string{"/dev/net/tun:/dev/net/tun", "/dev/kvm:/dev/kvm"}) {
		t.Fatalf("devices = %v, want /dev/net/tun and /dev/kvm mapped at the same path", spec.Devices)
	}
	// CHOWN, and nothing broader: the launcher hands the OVMF vars, /dev/kvm and
	// its runtime directory to the qemu user, and never needs FOWNER or DAC_OVERRIDE.
	wantCaps := []string{"NET_ADMIN", "NET_RAW", "NET_BIND_SERVICE", "SETUID", "SETGID", "CHOWN"}
	if !slices.Equal(spec.CapAdd, wantCaps) {
		t.Fatalf("capAdd = %v, want %v", spec.CapAdd, wantCaps)
	}
	if _, err := os.Stat(filepath.Join(specDir, "workstation.json")); err != nil {
		t.Fatalf("vm spec file not written: %v", err)
	}
}

// TestSpecForVMNodeHostAccess checks a vm node's PublishedPorts reach the
// ContainerSpec alongside the fixed spec/disk mounts -- vmSpecFor applies
// host-access fields the same way specFor's other branches do.
func TestSpecForVMNodeHostAccess(t *testing.T) {
	node, nodes, links := vmTopology("workstation", wire{"eth1", "10.10.0.5/24", "plc", "10.10.0.1/24"})
	node.PublishedPorts = []schema.PublishedPort{{HostPort: 3389, ContainerPort: 3389, Proto: schema.PortTCP}}
	nodes[0] = node

	m := testManager(&fakeDeployer{})
	spec, err := m.specFor(t.Context(), node, nodes, links, nil, Layout{SpecDir: t.TempDir(), VMDir: "/srv/vm"})
	if err != nil {
		t.Fatalf("specFor: %v", err)
	}
	if len(spec.PublishedPorts) != 1 || spec.PublishedPorts[0] != "3389:3389" {
		t.Fatalf("publishedPorts = %v, want [3389:3389]", spec.PublishedPorts)
	}
}

// TestSpecForVMNodeFilesDisk checks a files/-prefixed disk is bind-mounted from
// the scenario's own source directory (not the shared library), and still under a
// stable /vm/<file> path inside the container.
func TestSpecForVMNodeFilesDisk(t *testing.T) {
	node, nodes, links := vmTopology("workstation", wire{"eth1", "10.10.0.5/24", "plc", "10.10.0.1/24"})
	node.VM.Disk = "files/local.qcow2"
	nodes[0] = node

	m := testManager(&fakeDeployer{})
	spec, err := m.specFor(t.Context(), node, nodes, links, nil, Layout{SpecDir: t.TempDir(), SrcDir: "/srv/scn/src", VMDir: "/srv/vm"})
	if err != nil {
		t.Fatalf("specFor: %v", err)
	}
	wantDisk := "/srv/scn/src/files/local.qcow2:/vm/local.qcow2:ro"
	if len(spec.Binds) != 2 || spec.Binds[1] != wantDisk {
		t.Fatalf("disk bind = %v, want it from the scenario files/ dir at %q", spec.Binds, wantDisk)
	}
}

// TestCheckReady maps the readiness probe's exit code onto ready/not-ready/error:
// exit 0 is ready, exit 1 is not ready yet, and any other exit is a permanent
// error the caller must not keep polling.
func TestCheckReady(t *testing.T) {
	cases := []struct {
		name      string
		code      int
		execErr   bool
		wantReady bool
		wantErr   bool
	}{
		{"ready", readyExit, false, true, false},
		{"not ready yet", notReadyExit, false, false, false},
		{"permanent failure", 2, false, false, true},
		{"exec error", 0, true, false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeDeployer{execCode: tc.code, execErr: tc.execErr, execOut: "boom"}
			m := testManager(f)
			vm, _, links := vmTopology("workstation", wire{"eth1", "10.10.0.5/24", "plc", "10.10.0.1/24"})
			nodes := []schema.Node{vm}
			if err := m.Deploy(context.Background(), nodes, links, nil, Layout{SpecDir: t.TempDir(), VMDir: "/srv/vm"}, nil); err != nil {
				t.Fatalf("Deploy: %v", err)
			}
			ready, err := m.checkReady(context.Background(), "workstation")
			if (err != nil) != tc.wantErr {
				t.Fatalf("checkReady err = %v, wantErr %v", err, tc.wantErr)
			}
			if ready != tc.wantReady {
				t.Fatalf("checkReady ready = %v, want %v", ready, tc.wantReady)
			}
			if len(f.execed) != 1 {
				t.Fatalf("exec called %d times, want 1", len(f.execed))
			}
		})
	}
}

// TestCheckReadyUnknownNode checks probing a node the manager never deployed is an
// error, not a silent not-ready.
func TestCheckReadyUnknownNode(t *testing.T) {
	m := testManager(&fakeDeployer{})
	if _, err := m.checkReady(context.Background(), "ghost"); err == nil {
		t.Fatal("expected an error probing an unknown node")
	}
}

// TestWaitReadySuccess checks WaitReady returns as soon as checkReady first
// reports ready, without waiting out the interval.
func TestWaitReadySuccess(t *testing.T) {
	f := &fakeDeployer{execCode: readyExit}
	m := testManager(f)
	vm, _, links := vmTopology("workstation", wire{"eth1", "10.10.0.5/24", "plc", "10.10.0.1/24"})
	nodes := []schema.Node{vm}
	if err := m.Deploy(context.Background(), nodes, links, nil, Layout{SpecDir: t.TempDir(), VMDir: "/srv/vm"}, nil); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	if err := m.WaitReady(context.Background(), "workstation", time.Second, 10*time.Millisecond); err != nil {
		t.Fatalf("WaitReady: %v", err)
	}
}

// TestWaitReadyTimesOut checks a guest that never reports ready fails once
// its deadline passes, with a message naming the node and the timeout.
func TestWaitReadyTimesOut(t *testing.T) {
	f := &fakeDeployer{execCode: notReadyExit}
	m := testManager(f)
	vm, _, links := vmTopology("workstation", wire{"eth1", "10.10.0.5/24", "plc", "10.10.0.1/24"})
	nodes := []schema.Node{vm}
	if err := m.Deploy(context.Background(), nodes, links, nil, Layout{SpecDir: t.TempDir(), VMDir: "/srv/vm"}, nil); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	err := m.WaitReady(context.Background(), "workstation", 30*time.Millisecond, 5*time.Millisecond)
	if err == nil {
		t.Fatal("expected a timeout error")
	}
	if !strings.Contains(err.Error(), "workstation") || !strings.Contains(err.Error(), "not ready within") {
		t.Fatalf("err = %v, want it to name the node and the timeout", err)
	}
}

// TestWaitReadyPermanentFailure checks a permanent probe error (e.g. a broken
// spec) fails immediately, without waiting out the deadline.
func TestWaitReadyPermanentFailure(t *testing.T) {
	f := &fakeDeployer{execCode: 2, execOut: "boom"}
	m := testManager(f)
	vm, _, links := vmTopology("workstation", wire{"eth1", "10.10.0.5/24", "plc", "10.10.0.1/24"})
	nodes := []schema.Node{vm}
	if err := m.Deploy(context.Background(), nodes, links, nil, Layout{SpecDir: t.TempDir(), VMDir: "/srv/vm"}, nil); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	start := time.Now()
	err := m.WaitReady(context.Background(), "workstation", time.Hour, 5*time.Millisecond)
	if err == nil {
		t.Fatal("expected a permanent probe failure to fail WaitReady")
	}
	if time.Since(start) > time.Second {
		t.Fatalf("WaitReady took %s, want it to fail immediately rather than wait out the hour-long timeout", time.Since(start))
	}
}

// TestWaitReadyDistinguishesCancellationFromTimeout checks a caller-cancelled
// parent context is reported as a cancellation, not misattributed to
// WaitReady's own deadline elapsing -- the two are easy to conflate since
// context.WithTimeout's child context is marked Done() by either cause.
func TestWaitReadyDistinguishesCancellationFromTimeout(t *testing.T) {
	f := &fakeDeployer{execCode: notReadyExit}
	m := testManager(f)
	vm, _, links := vmTopology("workstation", wire{"eth1", "10.10.0.5/24", "plc", "10.10.0.1/24"})
	nodes := []schema.Node{vm}
	if err := m.Deploy(context.Background(), nodes, links, nil, Layout{SpecDir: t.TempDir(), VMDir: "/srv/vm"}, nil); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := m.WaitReady(ctx, "workstation", time.Hour, 5*time.Millisecond)
	if err == nil {
		t.Fatal("expected an error for a cancelled parent context")
	}
	if strings.Contains(err.Error(), "not ready within") {
		t.Fatalf("err = %v, misattributed a caller cancellation to WaitReady's own timeout", err)
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want it to wrap context.Canceled", err)
	}
}

// TestWaitVMsReadySkipsNonVMNodes checks a mixed node set only probes and
// reports on the vm node, in the pattern ("waiting for guest ...", "guest ...
// ready") session.go relies on to surface per-guest progress.
func TestWaitVMsReadySkipsNonVMNodes(t *testing.T) {
	f := &fakeDeployer{execCode: readyExit}
	m := testManager(f)
	vm, _, links := vmTopology("workstation", wire{"eth1", "10.10.0.5/24", "plc1", "10.10.0.1/24"})
	nodes := []schema.Node{
		{Name: "plc1", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "img1"}, Interfaces: []schema.Interface{{Name: "eth1", Address: "10.10.0.1/24"}}},
		vm,
	}
	if err := m.Deploy(context.Background(), nodes, links, nil, Layout{SpecDir: t.TempDir(), VMDir: "/srv/vm"}, nil); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	var reports []string
	if err := m.WaitVMsReady(context.Background(), nodes, time.Second, 10*time.Millisecond, func(msg string) { reports = append(reports, msg) }); err != nil {
		t.Fatalf("WaitVMsReady: %v", err)
	}
	if len(f.execed) != 1 {
		t.Fatalf("exec called %d times, want exactly 1 (only the vm node probed)", len(f.execed))
	}
	want := []string{`waiting for guest "workstation"`, `guest "workstation" ready`}
	if len(reports) != len(want) || reports[0] != want[0] || reports[1] != want[1] {
		t.Fatalf("reports = %v, want %v", reports, want)
	}
}

// TestWaitVMsReadyStopsAtFirstFailure checks a second vm node is never probed
// once an earlier one fails, in declaration order.
func TestWaitVMsReadyStopsAtFirstFailure(t *testing.T) {
	f := &fakeDeployer{execFn: func(_ []string) (int, string, error) {
		return 2, "boom", nil // every probe permanently fails
	}}
	m := testManager(f)
	a, _, links := vmTopology("a", wire{"eth1", "10.10.0.5/24", "b", "10.10.0.1/24"})
	b := vmNode("b")
	b.Interfaces = []schema.Interface{{Name: "eth1", Address: "10.10.0.1/24"}}
	nodes := []schema.Node{a, b}
	if err := m.Deploy(context.Background(), nodes, links, nil, Layout{SpecDir: t.TempDir(), VMDir: "/srv/vm"}, nil); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	if err := m.WaitVMsReady(context.Background(), nodes, time.Second, 10*time.Millisecond, nil); err == nil {
		t.Fatal("expected the first node's permanent failure to fail WaitVMsReady")
	}
	if len(f.execed) != 1 {
		t.Fatalf("exec called %d times, want exactly 1 (stopped after the first node's failure)", len(f.execed))
	}
}

// deployedPair is a manager that has deployed plc1 and sim1 onto f.
func deployedPair(t *testing.T, f *fakeDeployer) *Manager {
	t.Helper()
	m := testManager(f)
	if err := m.Deploy(context.Background(), sampleNodes, nil, nil, Layout{SpecDir: t.TempDir(), Mounts: mountsFor("plc1", "sim1")}, nil); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	return m
}

// TestPauseAllFreezesAndResumeAllThaws checks a pause freezes every running
// container without stopping or restarting any, so their namespaces and
// links survive, and a resume thaws exactly the ones it froze.
func TestPauseAllFreezesAndResumeAllThaws(t *testing.T) {
	f := &fakeDeployer{}
	m := deployedPair(t, f)
	if err := m.PauseAll(context.Background(), nil); err != nil {
		t.Fatalf("PauseAll: %v", err)
	}
	if len(f.paused) != 2 || len(f.stopped) != 0 {
		t.Fatalf("paused %v, stopped %v; want both frozen, none stopped", f.paused, f.stopped)
	}
	if err := m.ResumeAll(context.Background(), nil); err != nil {
		t.Fatalf("ResumeAll: %v", err)
	}
	if !slices.Equal(f.unpaused, f.paused) || len(f.restarted) != 0 {
		t.Fatalf("unpaused %v, restarted %v; want the frozen ones thawed, none restarted", f.unpaused, f.restarted)
	}
	if err := m.ResumeAll(context.Background(), nil); err != nil || len(f.unpaused) != 2 {
		t.Fatalf("second ResumeAll = %v, unpaused %v; want nothing left to thaw", err, f.unpaused)
	}
}

// TestPauseAllSkipsAnExitedContainer checks a node whose container already
// exited is left as it is by the pause and the resume.
func TestPauseAllSkipsAnExitedContainer(t *testing.T) {
	code := 1
	f := &fakeDeployer{inspectExit: &code}
	m := deployedPair(t, f)
	if err := m.PauseAll(context.Background(), nil); err != nil {
		t.Fatalf("PauseAll: %v", err)
	}
	if err := m.ResumeAll(context.Background(), nil); err != nil {
		t.Fatalf("ResumeAll: %v", err)
	}
	if len(f.paused) != 0 || len(f.unpaused) != 0 {
		t.Fatalf("paused %v, unpaused %v; want exited containers left alone", f.paused, f.unpaused)
	}
}

// TestPauseAllReportsAndReturnsFirstError checks a failure is reported per
// container and the first returned, without giving up on the rest.
func TestPauseAllReportsAndReturnsFirstError(t *testing.T) {
	cases := []struct {
		name string
		f    *fakeDeployer
	}{
		{"pause refused", &fakeDeployer{pauseErr: true}},
		{"state unreadable", &fakeDeployer{inspectErr: true}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := deployedPair(t, tc.f)
			var reports []string
			if err := m.PauseAll(context.Background(), func(msg string) { reports = append(reports, msg) }); err == nil {
				t.Fatal("PauseAll = nil, want the first failure")
			}
			if len(reports) != 2 {
				t.Fatalf("reports = %v, want one per container", reports)
			}
		})
	}
}

// TestResumeAllKeepsWhatItCouldNotThaw checks a failed unpause is reported
// and the container stays frozen for the next resume or the teardown.
func TestResumeAllKeepsWhatItCouldNotThaw(t *testing.T) {
	f := &fakeDeployer{}
	m := deployedPair(t, f)
	if err := m.PauseAll(context.Background(), nil); err != nil {
		t.Fatalf("PauseAll: %v", err)
	}
	f.unpauseErr = true
	var reports []string
	if err := m.ResumeAll(context.Background(), func(msg string) { reports = append(reports, msg) }); err == nil || len(reports) != 2 {
		t.Fatalf("ResumeAll = %v, reports %v; want both failures", err, reports)
	}
	f.unpauseErr = false
	if err := m.ResumeAll(context.Background(), nil); err != nil || len(f.unpaused) != 2 {
		t.Fatalf("retried ResumeAll = %v, unpaused %v; want both thawed", err, f.unpaused)
	}
}

// TestTeardownThawsAPausedScenarioFirst checks a teardown of a paused
// scenario unpauses each container before it stops and removes it, and
// that an unpause failure matters only when the container survives.
func TestTeardownThawsAPausedScenarioFirst(t *testing.T) {
	cases := []struct {
		name                  string
		unpauseErr, removeErr bool
		wantErr               string
	}{
		{"thawed, stopped, removed", false, false, ""},
		{"unthawable but removed", true, false, ""},
		{"unthawable and surviving", true, true, "unpause failed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeDeployer{}
			m := deployedPair(t, f)
			if err := m.PauseAll(context.Background(), nil); err != nil {
				t.Fatalf("PauseAll: %v", err)
			}
			f.unpauseErr, f.removeErr = tc.unpauseErr, tc.removeErr
			err := m.Teardown(context.Background())
			if tc.wantErr == "" && err != nil {
				t.Fatalf("Teardown = %v, want success", err)
			}
			if tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
				t.Fatalf("Teardown = %v, want %q", err, tc.wantErr)
			}
			// The two teardowns run at once: check the order within each
			for _, id := range f.removed {
				own := slices.DeleteFunc(slices.Clone(f.lifecycle), func(call string) bool { return !strings.HasSuffix(call, " "+id) })
				if !slices.Equal(own, []string{"unpause " + id, "stop " + id, "remove " + id}) {
					t.Fatalf("lifecycle of %s = %v, want unpause, stop, remove", id, own)
				}
			}
		})
	}
}

// TestTeardownOfARunningScenarioUnpausesNothing checks only a paused
// scenario's teardown thaws.
func TestTeardownOfARunningScenarioUnpausesNothing(t *testing.T) {
	f := &fakeDeployer{}
	m := deployedPair(t, f)
	if err := m.Teardown(context.Background()); err != nil {
		t.Fatalf("Teardown: %v", err)
	}
	if len(f.unpaused) != 0 || slices.ContainsFunc(f.lifecycle, func(s string) bool { return strings.HasPrefix(s, "unpause") }) {
		t.Fatalf("lifecycle = %v, want no unpause", f.lifecycle)
	}
}

// TestProvisionOpenPLCNodesSkipsNonOpenPLCAndUnprogrammed checks a mixed node
// set never attempts to provision a non-openplc node or an openplc node with
// no authored program (configured later through the OpenPLC Editor).
func TestProvisionOpenPLCNodesSkipsNonOpenPLCAndUnprogrammed(t *testing.T) {
	m := testManager(&fakeDeployer{})
	nodes := []schema.Node{
		{Name: "plc1", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "img1"}},
		{Name: "plc2", Runtime: schema.RuntimeOpenPLC, OpenPLC: nil},
		// A signal map with no program: the PLC is programmed later
		{Name: "plc3", Runtime: schema.RuntimeOpenPLC, OpenPLC: &schema.OpenPLCSource{IO: map[string]string{"level": "%ID0"}}},
	}
	var reports []string
	err := m.ProvisionOpenPLCNodes(context.Background(), nodes, t.TempDir(), time.Second, 10*time.Millisecond, func(msg string) { reports = append(reports, msg) })
	if err != nil {
		t.Fatalf("ProvisionOpenPLCNodes: %v", err)
	}
	if len(reports) != 0 {
		t.Fatalf("reports = %v, want none (nothing to provision)", reports)
	}
}

// TestProvisionOpenPLCNodesPropagatesReadError checks a program file that
// cannot be read fails the whole step, without reaching the runtime's API.
func TestProvisionOpenPLCNodesPropagatesReadError(t *testing.T) {
	m := testManager(&fakeDeployer{})
	nodes := []schema.Node{
		{Name: "plc1", Runtime: schema.RuntimeOpenPLC, OpenPLC: &schema.OpenPLCSource{Program: "missing.zip"}},
	}
	if err := m.ProvisionOpenPLCNodes(context.Background(), nodes, t.TempDir(), time.Second, 10*time.Millisecond, nil); err == nil {
		t.Fatal("expected a missing program file to fail ProvisionOpenPLCNodes")
	}
}

// TestProvisionOpenPLCNodesStopsAtFirstFailure checks a second openplc node
// is never attempted once an earlier one fails to read its program.
func TestProvisionOpenPLCNodesStopsAtFirstFailure(t *testing.T) {
	m := testManager(&fakeDeployer{})
	nodes := []schema.Node{
		{Name: "plc1", Runtime: schema.RuntimeOpenPLC, OpenPLC: &schema.OpenPLCSource{Program: "missing.zip"}},
		{Name: "plc2", Runtime: schema.RuntimeOpenPLC, OpenPLC: &schema.OpenPLCSource{Program: "missing.zip"}},
	}
	var reports []string
	err := m.ProvisionOpenPLCNodes(context.Background(), nodes, t.TempDir(), time.Second, 10*time.Millisecond, func(msg string) { reports = append(reports, msg) })
	if err == nil {
		t.Fatal("expected the first node's read failure to fail ProvisionOpenPLCNodes")
	}
	if len(reports) != 1 {
		t.Fatalf("reports = %v, want exactly one (stopped after the first node's failure)", reports)
	}
}

// openPLCArchive writes a zip of files as files/<name> under a fresh source
// directory and returns that directory.
func openPLCArchive(t *testing.T, name string, files map[string]string) string {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for arc, content := range files {
		f, err := w.Create(arc)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	src := t.TempDir()
	if err := os.MkdirAll(filepath.Join(src, "files"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "files", name), buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return src
}

// TestOpenPLCProgramCompilesOnlyAProject checks a program the Editor compiled
// is uploaded as it is, an Editor project is compiled first, and an archive
// that is neither -- or a project that does not compile -- fails naming the node.
func TestOpenPLCProgramCompilesOnlyAProject(t *testing.T) {
	zero, one := 0, 1
	node := func(program string) schema.Node {
		return schema.Node{Name: "plc1", Runtime: schema.RuntimeOpenPLC, OpenPLC: &schema.OpenPLCSource{Program: program}}
	}

	f := &fakeDeployer{}
	src := openPLCArchive(t, "compiled.zip", map[string]string{"configuration.cpp": "x"})
	got, err := testManager(f).openPLCProgram(context.Background(), node("files/compiled.zip"), src)
	if err != nil || len(got) == 0 || len(f.deployed) != 0 {
		t.Fatalf("compiled program = %d bytes, %v, %d containers; want it as it is, nothing compiled", len(got), err, len(f.deployed))
	}

	f = &fakeDeployer{waitCode: &zero, copyOut: tarOf(t, "heracles-program.zip", []byte("program"))}
	src = openPLCArchive(t, "project.zip", map[string]string{"tank/project.json": "{}"})
	got, err = testManager(f).openPLCProgram(context.Background(), node("files/project.zip"), src)
	if err != nil || string(got) != "program" {
		t.Fatalf("project = %q, %v; want the compiled program", got, err)
	}

	src = openPLCArchive(t, "old.zip", map[string]string{"Config0.c": "x"})
	if _, err := testManager(&fakeDeployer{}).openPLCProgram(context.Background(), node("files/old.zip"), src); !errors.Is(err, openplc.ErrNotProgram) || !strings.Contains(err.Error(), "plc1") {
		t.Fatalf("MatIEC program = %v, want ErrNotOpenPLCProgram naming the node", err)
	}

	f = &fakeDeployer{waitCode: &one, logsOut: "error: bad"}
	src = openPLCArchive(t, "project.zip", map[string]string{"project.json": "{}"})
	if _, err := testManager(f).openPLCProgram(context.Background(), node("files/project.zip"), src); !errors.Is(err, openplc.ErrCompile) {
		t.Fatalf("failing project = %v, want openplc.ErrCompile", err)
	}
}

// TestMaterializedBindsNeverShareAFile checks binds whose nodes and paths
// differ only in where a "/" or a "_" falls each keep their own content.
func TestMaterializedBindsNeverShareAFile(t *testing.T) {
	src, spec := t.TempDir(), t.TempDir()
	m := testManager(&fakeDeployer{})
	seen := map[string]string{}
	for _, b := range [][2]string{{"n", "a/b"}, {"n", "a_b"}, {"n_a", "b"}, {"n", "a%2Fb"}} {
		file := filepath.Join(src, b[1])
		if err := os.MkdirAll(filepath.Dir(file), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(b[1]), 0o600); err != nil {
			t.Fatal(err)
		}
		host, err := m.materializeBind(t.Context(), src, spec, b[0], b[1])
		if err != nil || filepath.Dir(host) != spec || seen[host] != "" {
			t.Fatalf("%v copied to %s, %v; already used by %q", b, host, err, seen[host])
		}
		seen[host] = b[0] + ":" + b[1]
	}
}

// TestSpecForEmulatedVMNeedsNoKVM checks an emulated guest's container maps no
// KVM device, so it starts on a host without one.
func TestSpecForEmulatedVMNeedsNoKVM(t *testing.T) {
	node, nodes, links := vmTopology("workstation", wire{"eth1", "10.0.0.5/24", "sw1", ""})
	node.VM.Accel = schema.VMAccelEmulated
	spec, err := testManager(&fakeDeployer{}).specFor(t.Context(), node, nodes, links, nil, Layout{SpecDir: t.TempDir(), VMDir: "/srv/vm"})
	if err != nil || !slices.Equal(spec.Devices, []string{"/dev/net/tun:/dev/net/tun"}) {
		t.Fatalf("devices = %v, %v; want /dev/net/tun alone", spec.Devices, err)
	}
}

// TestSpecForVMNodeNoAddress checks a vm with no addressed interface fails
// specFor rather than deploying a launcher with nothing to serve.
func TestSpecForVMNodeNoAddress(t *testing.T) {
	m := testManager(&fakeDeployer{})
	if _, err := m.specFor(t.Context(), vmNode("workstation"), nil, nil, nil, Layout{SpecDir: t.TempDir(), VMDir: "/srv/vm"}); err == nil {
		t.Fatal("expected an error for a vm with no addressed interface")
	}
}

// TestDeployBuildsQemuImage checks a deploy with a vm node builds the qemu-runner
// image (and not the node-runner image).
func TestDeployBuildsQemuImage(t *testing.T) {
	f := &fakeDeployer{}
	m := testManager(f)
	vm, _, links := vmTopology("workstation", wire{"eth1", "10.10.0.5/24", "plc", "10.10.0.1/24"})
	nodes := []schema.Node{vm}
	if err := m.Deploy(context.Background(), nodes, links, nil, Layout{SpecDir: t.TempDir(), VMDir: "/srv/vm"}, nil); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	if len(f.built) != 1 || f.built[0] != testQemuImage {
		t.Fatalf("built = %v, want exactly one build of %q", f.built, testQemuImage)
	}
}

// TestSpecForOpenPLCNode checks an openplc node with no io map runs the
// openplc-runner image with no cmd override, no devices, the fixed
// SYS_NICE/SYS_RESOURCE capabilities the runtime's real-time scheduling
// needs, and no spec: its bridge plugin has nothing to run and stays idle.
func TestSpecForOpenPLCNode(t *testing.T) {
	node := schema.Node{Name: "plc1", Runtime: schema.RuntimeOpenPLC, OpenPLC: &schema.OpenPLCSource{Program: "files/p.zip"}}
	m := testManager(&fakeDeployer{})
	spec, err := m.specFor(t.Context(), node, nil, nil, nil, Layout{SpecDir: t.TempDir()})
	if err != nil {
		t.Fatalf("specFor: %v", err)
	}
	if spec.Image != testOpenPLCImage {
		t.Fatalf("image = %q, want the openplc-runner image", spec.Image)
	}
	if len(spec.Cmd) != 0 {
		t.Fatalf("cmd = %v, want none", spec.Cmd)
	}
	if len(spec.Binds) != 0 {
		t.Fatalf("binds = %v, want no spec mount", spec.Binds)
	}
	if len(spec.Devices) != 0 {
		t.Fatalf("devices = %v, want none", spec.Devices)
	}
	if len(spec.CapAdd) != 2 || spec.CapAdd[0] != "SYS_NICE" || spec.CapAdd[1] != "SYS_RESOURCE" {
		t.Fatalf("capAdd = %v, want [SYS_NICE SYS_RESOURCE]", spec.CapAdd)
	}
}

// TestSpecForOpenPLCBridgeNode checks an openplc node with an io map gets its
// compiled spec mounted where the bridge plugin reads it, alongside the bus
// mount its medium declared, still with the image's own command: the spec
// carries the io map, the field-bus I/O, the step and the protocols.
func TestSpecForOpenPLCBridgeNode(t *testing.T) {
	specDir := t.TempDir()
	node := schema.Node{
		Name:    "plc1",
		Runtime: schema.RuntimeOpenPLC,
		OpenPLC: &schema.OpenPLCSource{
			IO:      map[string]string{"level": "%ID0", "inflow": "%QD0"},
			Inputs:  []string{"level"},
			Outputs: []string{"inflow"},
			Step:    100 * time.Millisecond,
		},
		Protocols: []schema.ProtocolBinding{{Protocol: "modbus_tcp", Role: "server", Config: map[string]string{"port": "502"}, Signals: map[string]string{"level": "ir:0"}}},
	}
	m := testManager(&fakeDeployer{})
	spec, err := m.specFor(t.Context(), node, nil, nil, nil, Layout{Mounts: mountsFor("plc1"), SpecDir: specDir})
	if err != nil {
		t.Fatalf("specFor: %v", err)
	}
	if len(spec.Cmd) != 0 {
		t.Fatalf("cmd = %v, want the image's own", spec.Cmd)
	}
	wantMount := filepath.Join(specDir, "plc1.json") + ":" + specMount + ":ro"
	if len(spec.Binds) != 2 || spec.Binds[1] != wantMount {
		t.Fatalf("binds = %v, want the bus and spec mounts", spec.Binds)
	}
	data, err := os.ReadFile(filepath.Join(specDir, "plc1.json"))
	if err != nil {
		t.Fatalf("spec file not written: %v", err)
	}
	var got struct {
		Runtime string `json:"runtime"`
		OpenPLC struct {
			IO      map[string]string `json:"io"`
			Inputs  []string          `json:"inputs"`
			Outputs []string          `json:"outputs"`
			StepMs  int64             `json:"step_ms"`
		} `json:"openplc"`
		Protocols []struct {
			Protocol string `json:"protocol"`
		} `json:"protocols"`
	}
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("decode spec: %v", err)
	}
	if got.Runtime != "openplc" || got.OpenPLC.IO["level"] != "%ID0" || len(got.OpenPLC.Inputs) != 1 ||
		len(got.OpenPLC.Outputs) != 1 || got.OpenPLC.StepMs != 100 || len(got.Protocols) != 1 {
		t.Fatalf("spec = %s", data)
	}
}

// TestSpecForOpenPLCGooseNode checks an openplc node's GOOSE bindings: the
// goose_icd model is mounted beside the spec, NET_RAW comes only from the
// node's security block on top of the runtime's own capabilities, and the
// image's entrypoint is kept, since the runtime runs as root.
func TestSpecForOpenPLCGooseNode(t *testing.T) {
	srcDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(srcDir, "model.cfg"), []byte("model"), 0o600); err != nil {
		t.Fatalf("write model config: %v", err)
	}
	specDir := t.TempDir()
	node := schema.Node{
		Name:     "plc1",
		Runtime:  schema.RuntimeOpenPLC,
		Security: &schema.ContainerSecurity{CapAdd: []schema.Capability{schema.CapabilityNetRaw}},
		OpenPLC: &schema.OpenPLCSource{
			IO:   map[string]string{"trip": "%QX0.0"},
			Step: 100 * time.Millisecond,
		},
		Protocols: []schema.ProtocolBinding{
			{Protocol: scenario.GooseProtocol, Role: "publisher", Config: map[string]string{"iface": "eth1"}, Signals: map[string]string{"trip": "goose:0:bool"}},
			{Protocol: scenario.GooseIcdProtocol, Role: "publisher", Config: map[string]string{"iface": "eth1", "model_config": "model.cfg"}, Signals: map[string]string{"trip": "goose_icd:simpleIOGenericIO/GGIO1.SPCSO1.stVal"}},
		},
	}
	m := testManager(&fakeDeployer{})
	spec, err := m.specFor(t.Context(), node, nil, nil, nil, Layout{SpecDir: specDir, SrcDir: srcDir})
	if err != nil {
		t.Fatalf("specFor: %v", err)
	}
	wantBinds := []string{
		filepath.Join(specDir, "plc1.json") + ":" + specMount + ":ro",
		filepath.Join(srcDir, "model.cfg") + ":" + gooseIcdModelMount(1) + ":ro",
	}
	if !slices.Equal(spec.Binds, wantBinds) {
		t.Fatalf("binds = %v, want %v", spec.Binds, wantBinds)
	}
	if want := []string{"SYS_NICE", "SYS_RESOURCE", "NET_RAW"}; !slices.Equal(spec.CapAdd, want) {
		t.Fatalf("capAdd = %v, want %v", spec.CapAdd, want)
	}
	if len(spec.Entrypoint) != 0 || len(spec.Cmd) != 0 {
		t.Fatalf("entrypoint = %v, cmd = %v, want the image's own", spec.Entrypoint, spec.Cmd)
	}
	data, err := os.ReadFile(filepath.Join(specDir, "plc1.json"))
	if err != nil {
		t.Fatalf("spec file not written: %v", err)
	}
	if !strings.Contains(string(data), `"protocol":"goose"`) ||
		!strings.Contains(string(data), `"model_config":"`+gooseIcdModelMount(1)+`"`) {
		t.Fatalf("spec = %s, want the goose binding and the mounted model path", data)
	}
}

// TestSpecForOpenPLCBridgeNodeDefaultStep checks an openplc node that sets no
// step syncs its bridge at the host's openplc step.
func TestSpecForOpenPLCBridgeNodeDefaultStep(t *testing.T) {
	specDir := t.TempDir()
	node := schema.Node{
		Name:    "plc1",
		Runtime: schema.RuntimeOpenPLC,
		OpenPLC: &schema.OpenPLCSource{IO: map[string]string{"level": "%ID0"}, Inputs: []string{"level"}},
	}
	if _, err := testManager(&fakeDeployer{}).specFor(t.Context(), node, nil, nil, nil, Layout{SpecDir: specDir}); err != nil {
		t.Fatalf("specFor: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(specDir, "plc1.json"))
	if err != nil {
		t.Fatalf("spec file not written: %v", err)
	}
	var got struct {
		OpenPLC struct {
			StepMs int64 `json:"step_ms"`
		} `json:"openplc"`
	}
	if err := json.Unmarshal(data, &got); err != nil || got.OpenPLC.StepMs != testOpenPLCStep.Milliseconds() {
		t.Fatalf("spec = %s (%v), want the host step of %v", data, err, testOpenPLCStep)
	}
	if node.OpenPLC.Step != 0 {
		t.Fatalf("specFor changed the node's own step to %v", node.OpenPLC.Step)
	}
}

// TestSpecForOpenPLCNodeHostAccess checks an openplc node's authored
// PublishedPorts still reach the ContainerSpec on top of the fixed image.
func TestSpecForOpenPLCNodeHostAccess(t *testing.T) {
	node := schema.Node{Name: "plc1", Runtime: schema.RuntimeOpenPLC, PublishedPorts: []schema.PublishedPort{{HostPort: 8443, ContainerPort: 8443, Proto: schema.PortTCP}}}
	m := testManager(&fakeDeployer{})
	// Hand it a layout that *does* carry a mount, so "want none" is a real
	// assertion about the branch rather than a restatement of the input.
	layout := Layout{Mounts: map[string][]medium.Mount{"plc-real": {{HostPath: "/tmp/bus", ContainerPath: "/bus"}}}}
	spec, err := m.specFor(t.Context(), node, nil, nil, nil, layout)
	if err != nil {
		t.Fatalf("specFor: %v", err)
	}
	if len(spec.PublishedPorts) != 1 || spec.PublishedPorts[0] != "8443:8443" {
		t.Fatalf("publishedPorts = %v, want the authored ports", spec.PublishedPorts)
	}
}

// TestDeploySuccess checks every node is deployed with the bus mount and the ids
// are remembered for teardown.
func TestDeploySuccess(t *testing.T) {
	f := &fakeDeployer{}
	m := testManager(f)
	if err := m.Deploy(context.Background(), sampleNodes, nil, nil, Layout{Mounts: mountsFor("plc1", "sim1")}, nil); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	if len(f.deployed) != 2 {
		t.Fatalf("deployed %d nodes, want 2", len(f.deployed))
	}
	for _, spec := range f.deployed {
		if len(spec.Binds) != 1 || spec.Binds[0] != "/srv/var/bus:/bus" {
			t.Fatalf("node %q missing bus mount: %v", spec.Name, spec.Binds)
		}
	}
	if len(m.containerIDs()) != 2 {
		t.Fatalf("tracked %d ids, want 2", len(m.containerIDs()))
	}
}

// TestNamespaces checks each deployed node maps to its container's namespace
// path, keyed by node name.
func TestNamespaces(t *testing.T) {
	f := &fakeDeployer{}
	m := testManager(f)
	if err := m.Deploy(context.Background(), sampleNodes, nil, nil, Layout{}, nil); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	ns, err := m.Namespaces(context.Background(), []string{"plc1", "sim1"})
	if err != nil {
		t.Fatalf("Namespaces() = %v", err)
	}
	if ns["plc1"] != "/proc/ns/id-heracles-testhome-demo-plc1" || ns["sim1"] != "/proc/ns/id-heracles-testhome-demo-sim1" {
		t.Fatalf("namespaces wrong: %v", ns)
	}

	// Only the requested subset is resolved: a bus-only node is never touched.
	sub, err := m.Namespaces(context.Background(), []string{"sim1"})
	if err != nil {
		t.Fatalf("Namespaces(subset) = %v", err)
	}
	if len(sub) != 1 || sub["sim1"] == "" {
		t.Fatalf("subset namespaces = %v, want only sim1", sub)
	}

	// A node this manager did not start is an error, not a silent omission.
	if _, err := m.Namespaces(context.Background(), []string{"ghost"}); err == nil {
		t.Fatal("Namespaces(ghost) = nil, want an error")
	}
}

// TestContainerID checks a deployed node resolves to its container id, and an
// unknown node reports not found.
func TestContainerID(t *testing.T) {
	f := &fakeDeployer{}
	m := testManager(f)
	if err := m.Deploy(context.Background(), sampleNodes, nil, nil, Layout{}, nil); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	id, ok := m.ContainerID("sim1")
	if !ok || id != "id-heracles-testhome-demo-sim1" {
		t.Fatalf("ContainerID(sim1) = %q, %v; want id-heracles-testhome-demo-sim1, true", id, ok)
	}
	if _, ok := m.ContainerID("ghost"); ok {
		t.Fatal("ContainerID(ghost) reported found; want not found")
	}
}

// TestContainerIDs checks every deployed node's container id is returned, in
// deploy order.
func TestContainerIDs(t *testing.T) {
	f := &fakeDeployer{}
	m := testManager(f)
	if err := m.Deploy(context.Background(), sampleNodes, nil, nil, Layout{}, nil); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	got := m.containerIDs()
	want := []string{"id-heracles-testhome-demo-plc1", "id-heracles-testhome-demo-sim1"}
	if len(got) != len(want) {
		t.Fatalf("containerIDs() = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("containerIDs()[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

// TestDeployRollback checks a mid-sequence failure tears down what was already
// started, so a failed Deploy leaves nothing running.
func TestDeployRollback(t *testing.T) {
	f := &fakeDeployer{failAt: 2}
	m := testManager(f)
	err := m.Deploy(context.Background(), sampleNodes, nil, nil, Layout{}, nil)
	if err == nil {
		t.Fatal("Deploy() = nil, want an error")
	}
	if len(f.removed) != 1 || !slices.Equal(f.removed, f.deployedIDs()) {
		t.Fatalf("rollback removed %v, want the one started, %v", f.removed, f.deployedIDs())
	}
	if len(m.containerIDs()) != 0 {
		t.Fatalf("ids = %v, want empty after rollback", m.containerIDs())
	}
}

// TestDeploySweepsStaleContainers checks Deploy first removes this scenario's
// labelled leftovers of this home from the daemon, so containers a crashed
// previous run left behind never block a redeploy with a name collision,
// while another home's scenario of the same id is never matched.
func TestDeploySweepsStaleContainers(t *testing.T) {
	f := &fakeDeployer{}
	m := testManager(f)
	if err := m.Deploy(context.Background(), sampleNodes, nil, nil, Layout{}, nil); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	want := map[string]string{docker.ScenarioLabel: testScenarioID, docker.HomeLabel: testHomeID}
	if len(f.swept) != 1 || !maps.Equal(f.swept[0], want) {
		t.Fatalf("swept = %v, want [%v]", f.swept, want)
	}
}

// TestDeployRefusesNoHome checks a manager without a home id deploys
// nothing: its sweep would match every home's containers of the scenario.
func TestDeployRefusesNoHome(t *testing.T) {
	f := &fakeDeployer{}
	cfg := testManagerConfig()
	cfg.Home = ""
	err := NewManager(f, testScenarioID, cfg).Deploy(context.Background(), sampleNodes, nil, nil, Layout{}, nil)
	if !errors.Is(err, errNoHome) {
		t.Fatalf("Deploy() = %v, want errNoHome", err)
	}
	if len(f.swept) != 0 || len(f.deployed) != 0 {
		t.Fatalf("swept %v, deployed %v; want nothing touched", f.swept, f.deployed)
	}
}

// TestNamesAndLabelsCarryTheHome checks a node container and the network
// are named "heracles-<home>-<scenario>-..." and labelled with the home, so
// two homes' scenarios of the same id never collide on the daemon.
func TestNamesAndLabelsCarryTheHome(t *testing.T) {
	f := &fakeDeployer{}
	m := testManager(f)
	if err := m.Deploy(context.Background(), sampleNodes, nil, nil, Layout{}, nil); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	spec := f.specOf(t, sampleNodes[0].Name)
	if spec.Name != "heracles-testhome-demo-"+sampleNodes[0].Name {
		t.Errorf("container name = %q, want the home id after the prefix", spec.Name)
	}
	if want := map[string]string{docker.HomeLabel: testHomeID, docker.ScenarioLabel: testScenarioID, docker.NodeLabel: sampleNodes[0].Name}; !maps.Equal(spec.Labels, want) {
		t.Errorf("container labels = %v, want %v", spec.Labels, want)
	}
	if want := map[string]string{docker.HomeLabel: testHomeID, docker.ScenarioLabel: testScenarioID}; !maps.Equal(f.networkLabels, want) {
		t.Errorf("network labels = %v, want %v", f.networkLabels, want)
	}
	cfg := testManagerConfig()
	cfg.Home = "otherhome"
	other := NewManager(&fakeDeployer{}, testScenarioID, cfg)
	if other.containerName("plc1") == m.containerName("plc1") || other.networkName() == m.networkName() {
		t.Errorf("two homes share names: %q and %q", other.containerName("plc1"), m.networkName())
	}
}

// TestHomeID checks the id is 8 hex digits derived from the absolute,
// cleaned path: stable for one directory however it is spelled, different
// for another.
func TestHomeID(t *testing.T) {
	dir := t.TempDir()
	id := HomeID(dir)
	if len(id) != homeIDLen || strings.Trim(id, "0123456789abcdef") != "" {
		t.Fatalf("HomeID = %q, want %d lowercase hex digits", id, homeIDLen)
	}
	if again := HomeID(dir + "/sub/.."); again != id {
		t.Errorf("HomeID of the same directory spelled differently = %q, want %q", again, id)
	}
	if other := HomeID(filepath.Join(dir, "other")); other == id {
		t.Errorf("HomeID of another directory = %q, the same as %q", other, id)
	}
	t.Chdir(dir)
	if rel := HomeID("."); rel != id {
		t.Errorf("HomeID of a relative path = %q, want the absolute directory's %q", rel, id)
	}
	// A known vector pins the derivation, which labels on live containers rely on
	if got := HomeID("/home/user/.heracles/scenarios"); got != "0d3837a6" {
		t.Errorf("HomeID(/home/user/.heracles/scenarios) = %q, want 0d3837a6", got)
	}
}

// TestDeployRollbackSurvivesCancelledContext checks the rollback of a failed
// Deploy still reaches the deployer when the context is cancelled (a Destroy
// arriving during startup): the started containers must be stopped and
// removed on a surviving context, not orphaned by cancelled daemon calls.
func TestDeployRollbackSurvivesCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f := &fakeDeployer{failAt: 2, honorCtx: true, onDeploy: cancel}
	m := testManager(f)
	if err := m.Deploy(ctx, sampleNodes, nil, nil, Layout{}, nil); err == nil {
		t.Fatal("Deploy() = nil, want an error")
	}
	if want := f.deployedIDs(); len(want) != 1 || !slices.Equal(f.stopped, want) || !slices.Equal(f.removed, want) {
		t.Fatalf("rollback stopped %v and removed %v, want the one started, %v", f.stopped, f.removed, want)
	}
}

// TestTeardownStopsEveryNodeAtOnce checks no node waits for another one's
// stop grace: each stop returns only once all of them were asked.
func TestTeardownStopsEveryNodeAtOnce(t *testing.T) {
	f := &fakeDeployer{}
	m := testManager(f)
	if err := m.Deploy(context.Background(), sampleNodes, nil, nil, Layout{}, nil); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	var asked sync.WaitGroup
	asked.Add(len(sampleNodes))
	m.dep = meetingStopDeployer{fakeDeployer: f, asked: &asked}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := m.Teardown(ctx); err != nil {
		t.Fatalf("Teardown() = %v", err)
	}
	if len(f.removed) != len(sampleNodes) {
		t.Fatalf("removed %v, want every node", f.removed)
	}
}

// meetingStopDeployer is a fakeDeployer whose Stop waits for every other.
type meetingStopDeployer struct {
	*fakeDeployer
	asked *sync.WaitGroup
}

// Stop returns once every node's stop was asked, or with ctx's error.
func (d meetingStopDeployer) Stop(ctx context.Context, _ string) error {
	d.asked.Done()
	all := make(chan struct{})
	go func() { d.asked.Wait(); close(all) }()
	select {
	case <-all:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// TestTeardownReturnsFirstError checks a failing stop is reported but does not
// stop teardown from attempting every container.
func TestTeardownReturnsFirstError(t *testing.T) {
	f := &fakeDeployer{stopErr: true}
	m := testManager(f)
	if err := m.Deploy(context.Background(), sampleNodes, nil, nil, Layout{}, nil); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	if err := m.Teardown(context.Background()); err == nil {
		t.Fatal("Teardown() = nil, want the stop error")
	}
	if len(f.removed) != 2 {
		t.Fatalf("removed %d, want 2 (teardown must attempt all)", len(f.removed))
	}
}

// TestNamespacesReportsNodeName checks Namespaces maps each node name to its
// namespace path, and that a failure names the offending node.
func TestNamespacesReportsNodeName(t *testing.T) {
	f := &fakeDeployer{}
	m := testManager(f)
	if err := m.Deploy(context.Background(), sampleNodes, nil, nil, Layout{}, nil); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	ns, err := m.Namespaces(context.Background(), []string{"plc1", "sim1"})
	if err != nil {
		t.Fatalf("Namespaces() = %v", err)
	}
	if ns["plc1"] != "/proc/ns/id-heracles-testhome-demo-plc1" || ns["sim1"] != "/proc/ns/id-heracles-testhome-demo-sim1" {
		t.Fatalf("namespaces = %v, want each node's netns path", ns)
	}

	fe := &fakeDeployer{netnsErr: true}
	me := testManager(fe)
	if err := me.Deploy(context.Background(), sampleNodes, nil, nil, Layout{}, nil); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	_, err = me.Namespaces(context.Background(), []string{"plc1", "sim1"})
	if err == nil || !strings.Contains(err.Error(), "plc1") {
		t.Fatalf("Namespaces() error = %v, want one naming node plc1", err)
	}
}

// TestNamespacesErrorQuotesContainerOutput checks a node whose container is gone
// reports why: the netns lookup only knows the container is not running, and the
// reason it died is in its own output, so the error carries the tail of it.
func TestNamespacesErrorQuotesContainerOutput(t *testing.T) {
	f := &fakeDeployer{netnsErr: true, logsOut: "  E! invalid config field \"type\"\n"}
	m := testManager(f)
	if err := m.Deploy(context.Background(), sampleNodes, nil, nil, Layout{}, nil); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}

	_, err := m.Namespaces(context.Background(), []string{"plc1"})
	if err == nil {
		t.Fatal("Namespaces() = nil, want an error")
	}
	msg := err.Error()
	if !strings.Contains(msg, "netns failed") {
		t.Fatalf("error = %q, want it to keep the underlying netns failure", msg)
	}
	if !strings.Contains(msg, `E! invalid config field "type"`) {
		t.Fatalf("error = %q, want it to quote the container's output", msg)
	}
	if strings.HasSuffix(msg, "\n") {
		t.Fatalf("error = %q, want the quoted output trimmed", msg)
	}
}

// TestNamespacesErrorSurvivesUnreadableLogs checks the quoting is garnish only:
// when the logs cannot be read the original failure is still reported intact,
// rather than being replaced by a complaint about the logs.
func TestNamespacesErrorSurvivesUnreadableLogs(t *testing.T) {
	for name, f := range map[string]*fakeDeployer{
		"logs fail":  {netnsErr: true, logsErr: true},
		"logs empty": {netnsErr: true, logsOut: "   \n  "},
	} {
		t.Run(name, func(t *testing.T) {
			m := testManager(f)
			if err := m.Deploy(context.Background(), sampleNodes, nil, nil, Layout{}, nil); err != nil {
				t.Fatalf("Deploy() = %v", err)
			}

			_, err := m.Namespaces(context.Background(), []string{"plc1"})
			if err == nil {
				t.Fatal("Namespaces() = nil, want an error")
			}
			msg := err.Error()
			if !strings.Contains(msg, "netns failed") || !strings.Contains(msg, "plc1") {
				t.Fatalf("error = %q, want the original netns failure naming plc1", msg)
			}
			if strings.Contains(msg, "last container output") {
				t.Fatalf("error = %q, want no output section when there is nothing to quote", msg)
			}
		})
	}
}

// TestTeardownReturnsRemoveError checks a failing remove is reported, after
// teardown still attempts every container.
func TestTeardownReturnsRemoveError(t *testing.T) {
	f := &fakeDeployer{removeErr: true}
	m := testManager(f)
	if err := m.Deploy(context.Background(), sampleNodes, nil, nil, Layout{}, nil); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	if err := m.Teardown(context.Background()); err == nil {
		t.Fatal("Teardown() = nil, want the remove error")
	}
	if len(f.removed) != 2 {
		t.Fatalf("removed %d, want 2 (teardown must attempt all)", len(f.removed))
	}
}

// TestRedeployNode checks a redeployed node's old container is removed, a
// fresh one is started from a freshly built spec, and the manager's id for
// that node updates while its neighbour is left untouched.
func TestRedeployNode(t *testing.T) {
	f := &fakeDeployer{}
	m := testManager(f)
	if err := m.Deploy(context.Background(), sampleNodes, nil, nil, Layout{}, nil); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}

	newID, err := m.RedeployNode(context.Background(), sampleNodes[1], nil, nil, nil, Layout{})
	if err != nil {
		t.Fatalf("RedeployNode() = %v", err)
	}
	if newID != "id-heracles-testhome-demo-sim1" {
		t.Fatalf("RedeployNode() id = %q, want id-heracles-testhome-demo-sim1", newID)
	}
	if len(f.removed) != 1 || f.removed[0] != "id-heracles-testhome-demo-sim1" {
		t.Fatalf("removed = %v, want [id-heracles-testhome-demo-sim1]", f.removed)
	}
	if len(f.deployed) != 3 {
		t.Fatalf("deployed %d containers, want 3 (2 initial + 1 rebuild)", len(f.deployed))
	}
	id, ok := m.ContainerID("sim1")
	if !ok || id != "id-heracles-testhome-demo-sim1" {
		t.Fatalf("ContainerID(sim1) after rebuild = %q, %v; want id-heracles-testhome-demo-sim1, true", id, ok)
	}
	if id, ok := m.ContainerID("plc1"); !ok || id != "id-heracles-testhome-demo-plc1" {
		t.Fatalf("ContainerID(plc1) = %q, %v; want the untouched original id", id, ok)
	}
}

// TestRedeployNodeUnknownNode checks rebuilding a node this manager never
// deployed is an error, not a silent deploy.
func TestRedeployNodeUnknownNode(t *testing.T) {
	m := testManager(&fakeDeployer{})
	ghost := schema.Node{Name: "ghost", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "img"}}
	if _, err := m.RedeployNode(context.Background(), ghost, nil, nil, nil, Layout{}); err == nil {
		t.Fatal("RedeployNode(ghost) = nil, want an error")
	}
}

// TestRedeployNodeSpecFailureLeavesOldContainer checks a spec build failure
// (a missing controller script) fails before the old container is touched,
// so a working node is never disturbed by a bad rebuild request.
func TestRedeployNodeSpecFailureLeavesOldContainer(t *testing.T) {
	srcDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(srcDir, "ctrl.py"), []byte("def scan(io, dt):\n    pass\n"), 0o600); err != nil {
		t.Fatalf("write script: %v", err)
	}
	node := schema.Node{Name: "plc", Runtime: schema.RuntimeController, Controller: &schema.Controller{Script: "ctrl.py", Step: time.Millisecond}}
	f := &fakeDeployer{}
	m := testManager(f)
	if err := m.Deploy(context.Background(), []schema.Node{node}, nil, nil, Layout{SrcDir: srcDir, SpecDir: t.TempDir()}, nil); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}

	broken := node
	broken.Controller = &schema.Controller{Script: "absent.py", Step: time.Millisecond}
	if _, err := m.RedeployNode(context.Background(), broken, nil, nil, nil, Layout{SrcDir: srcDir, SpecDir: t.TempDir()}); err == nil {
		t.Fatal("RedeployNode() = nil, want an error for the unreadable script")
	}
	if len(f.removed) != 0 {
		t.Fatalf("removed = %v, want none: a spec failure must not touch the old container", f.removed)
	}
	id, ok := m.ContainerID("plc")
	if !ok || id != "id-heracles-testhome-demo-plc" {
		t.Fatalf("ContainerID(plc) after failed rebuild = %q, %v; want the original id untouched", id, ok)
	}
}

// TestRedeployNodeRemoveFailure checks a failure removing the old container
// leaves the manager's id unchanged (no partial state) and is reported.
func TestRedeployNodeRemoveFailure(t *testing.T) {
	f := &fakeDeployer{}
	m := testManager(f)
	if err := m.Deploy(context.Background(), sampleNodes, nil, nil, Layout{}, nil); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	f.removeErr = true
	if _, err := m.RedeployNode(context.Background(), sampleNodes[1], nil, nil, nil, Layout{}); err == nil {
		t.Fatal("RedeployNode() = nil, want the remove error")
	}
	id, ok := m.ContainerID("sim1")
	if !ok || id != "id-heracles-testhome-demo-sim1" {
		t.Fatalf("ContainerID(sim1) after failed remove = %q, %v; want the original id untouched", id, ok)
	}
}

// TestRedeployNodeDeployFailure checks a failure starting the new container
// leaves the node absent (ContainerID reports not found) rather than
// resurrecting the removed one, so the caller can tell a rebuild must be
// retried.
func TestRedeployNodeDeployFailure(t *testing.T) {
	f := &fakeDeployer{}
	m := testManager(f)
	if err := m.Deploy(context.Background(), sampleNodes, nil, nil, Layout{}, nil); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	f.failAt = f.calls + 1
	if _, err := m.RedeployNode(context.Background(), sampleNodes[1], nil, nil, nil, Layout{}); err == nil {
		t.Fatal("RedeployNode() = nil, want the deploy error")
	}
	if _, ok := m.ContainerID("sim1"); ok {
		t.Fatal("ContainerID(sim1) after failed rebuild reported found; want absent")
	}
	if _, ok := m.ContainerID("plc1"); !ok {
		t.Fatal("ContainerID(plc1) reported absent; want the untouched neighbour unaffected")
	}
	ids := m.containerIDs()
	if len(ids) != 1 || ids[0] != "id-heracles-testhome-demo-plc1" {
		t.Fatalf("containerIDs() = %v, want only the untouched neighbour", ids)
	}
}

// TestHardwareSpecForIsAnUnprivilegedEnvelope checks a hardware node's
// container is exactly that: the framework image, kept alive, with no
// capability. Everything the attachment does happens from the host entering
// this namespace, so a node exposed to real hardware must not also be a
// privileged container. Unlike capabilities, a medium-declared mount is
// applied the same way it is for every other runtime (mountBinds runs
// unconditionally in specFor); in practice it is always empty for a hardware
// node, since signalloop.Manager.GuestMounts already excludes it -- this
// package does not repeat that exclusion.
func TestHardwareSpecForIsAnUnprivilegedEnvelope(t *testing.T) {
	m := testManager(&fakeDeployer{})
	node := schema.Node{
		Name:     "plc-real",
		Runtime:  schema.RuntimeHardware,
		Hardware: &schema.HardwareSpec{Kind: schema.HardwareKindEthernet, Port: "uplink-a", Mode: schema.HardwareModeMacvlan},
	}

	layout := Layout{Mounts: map[string][]medium.Mount{"plc-real": {{HostPath: "/tmp/bus", ContainerPath: "/bus"}}}}
	spec, err := m.specFor(t.Context(), node, nil, nil, nil, layout)
	if err != nil {
		t.Fatalf("specFor: %v", err)
	}
	if spec.Image != testHardwareImage {
		t.Fatalf("Image = %q, want the framework envelope image %q", spec.Image, testHardwareImage)
	}
	if len(spec.CapAdd) != 0 {
		t.Fatalf("CapAdd = %v, want none: the container does no privileged work", spec.CapAdd)
	}
	if len(spec.Binds) != 1 || spec.Binds[0] != "/tmp/bus:/bus" {
		t.Fatalf("Binds = %v, want the layout's mount applied like every other runtime", spec.Binds)
	}
	if len(spec.Cmd) == 0 {
		t.Fatal("Cmd is empty; the envelope would exit and take its namespace with it")
	}
}

// TestSpecForHILPlantGrantsTheDevice checks a plant whose source is a real
// board gets exactly that board's serial line, resolved through the host's
// inventory and mapped at the fixed guest path, so the compiled spec never
// carries a host-specific path.
func TestSpecForHILPlantGrantsTheDevice(t *testing.T) {
	specDir := t.TempDir()
	node := schema.Node{
		Name:    "tank",
		Runtime: schema.RuntimePlant,
		Plant: &schema.Plant{
			Device:    "mcu-a",
			Sensors:   []string{"level"},
			Actuators: []string{"pump"},
			Step:      50 * time.Millisecond,
		},
	}

	dep := hilProbeDeployer()
	m := testManager(dep)
	spec, err := m.specFor(t.Context(), node, nil, nil, nil, Layout{SpecDir: specDir})
	if err != nil {
		t.Fatalf("specFor: %v", err)
	}
	want := testHardwareDevices["mcu-a"] + ":" + hilDeviceMount
	if len(spec.Devices) != 1 || spec.Devices[0] != want {
		t.Fatalf("Devices = %v, want [%s]", spec.Devices, want)
	}
	// The runner opens the line as the image's unprivileged user: the
	// container joins the gid the daemon-side probe reported for it.
	if len(spec.GroupAdd) != 1 || spec.GroupAdd[0] != testHilDeviceGID {
		t.Fatalf("GroupAdd = %v, want [%s]", spec.GroupAdd, testHilDeviceGID)
	}
	if len(dep.deployed) != 1 || dep.deployed[0].Image != spec.Image {
		t.Fatalf("probes = %+v, want one probe of the node's own image %q", dep.deployed, spec.Image)
	}
	if len(dep.removed) != 1 {
		t.Fatalf("removed = %v, want the probe removed once read", dep.removed)
	}
	if err := spec.Validate(); err != nil {
		t.Fatalf("the granted device is not a valid container spec: %v", err)
	}

	// The compiled spec names the logical device, not the host path: it is what
	// the operator wrote, and it keeps the guest independent of this machine.
	data, err := os.ReadFile(filepath.Join(specDir, "tank.json"))
	if err != nil {
		t.Fatalf("read compiled spec: %v", err)
	}
	if !strings.Contains(string(data), `"device":"mcu-a"`) {
		t.Fatalf("compiled spec = %s, want the logical device name", data)
	}
	if strings.Contains(string(data), testHardwareDevices["mcu-a"]) {
		t.Fatalf("compiled spec = %s, want no host device path", data)
	}
}

// TestSpecForHILPlantRejectsUnmappedDevice checks a plant naming a device this
// host has not offered fails the deploy instead of starting a node that would
// run its loop against hardware that is not there.
func TestSpecForHILPlantRejectsUnmappedDevice(t *testing.T) {
	node := schema.Node{
		Name:    "tank",
		Runtime: schema.RuntimePlant,
		Plant: &schema.Plant{
			Device:  "mcu-z",
			Sensors: []string{"level"},
			Step:    50 * time.Millisecond,
		},
	}

	m := testManager(&fakeDeployer{})
	_, err := m.specFor(t.Context(), node, nil, nil, nil, Layout{SpecDir: t.TempDir()})
	if err == nil {
		t.Fatal("specFor accepted a device absent from the host inventory")
	}
	if !strings.Contains(err.Error(), "mcu-z") {
		t.Fatalf("error = %v, want it to name the unmapped device", err)
	}
}

// TestSpecForHILPlantRejectsDoubleClaim checks two nodes in the same
// scenario cannot both be granted the same real serial device -- the
// allowlist controls which devices a scenario may reach at all, but a
// second node claiming an already-claimed device must still be rejected.
func TestSpecForHILPlantRejectsDoubleClaim(t *testing.T) {
	first := schema.Node{
		Name: "tank", Runtime: schema.RuntimePlant,
		Plant: &schema.Plant{Device: "mcu-a", Sensors: []string{"level"}, Step: 50 * time.Millisecond},
	}
	second := schema.Node{
		Name: "tank2", Runtime: schema.RuntimePlant,
		Plant: &schema.Plant{Device: "mcu-a", Sensors: []string{"level"}, Step: 50 * time.Millisecond},
	}

	m := testManager(hilProbeDeployer())
	if _, err := m.specFor(t.Context(), first, nil, nil, nil, Layout{SpecDir: t.TempDir()}); err != nil {
		t.Fatalf("specFor(first): %v", err)
	}
	_, err := m.specFor(t.Context(), second, nil, nil, nil, Layout{SpecDir: t.TempDir()})
	if err == nil {
		t.Fatal("specFor(second) accepted a device already claimed by another node in this scenario")
	}
	if !strings.Contains(err.Error(), "mcu-a") || !strings.Contains(err.Error(), "tank") {
		t.Fatalf("error = %v, want it to name the device and the node already holding it", err)
	}

	// Redeploying the same node that already holds the device must not be
	// rejected as a self-conflict.
	if _, err := m.specFor(t.Context(), first, nil, nil, nil, Layout{SpecDir: t.TempDir()}); err != nil {
		t.Fatalf("specFor(first) again (redeploy) = %v, want no self-conflict", err)
	}
}

// TestSpecForScriptPlantGrantsNoDevice checks the ordinary plant path is
// unchanged: a scripted plant gets no device, so the grant is tied to the
// hardware-in-the-loop source rather than to the plant runtime.
func TestSpecForScriptPlantGrantsNoDevice(t *testing.T) {
	srcDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(srcDir, "tank.py"), []byte("def initial():\n    return {}\n"), 0o600); err != nil {
		t.Fatalf("write plant script: %v", err)
	}
	node := schema.Node{
		Name:    "tank",
		Runtime: schema.RuntimePlant,
		Plant: &schema.Plant{
			Script:  "tank.py",
			Sensors: []string{"level"},
			Step:    10 * time.Millisecond,
		},
	}

	m := testManager(&fakeDeployer{})
	spec, err := m.specFor(t.Context(), node, nil, nil, nil, Layout{SpecDir: t.TempDir(), SrcDir: srcDir})
	if err != nil {
		t.Fatalf("specFor: %v", err)
	}
	if len(spec.Devices) != 0 {
		t.Fatalf("Devices = %v, want none for a scripted plant", spec.Devices)
	}
	if len(spec.GroupAdd) != 0 {
		t.Fatalf("GroupAdd = %v, want none for a scripted plant", spec.GroupAdd)
	}
}

// TestSpecForFMUPlantMountsTheModel checks a plant driven by an FMU gets its
// model file bind-mounted read-only at the fixed guest path, resolved from
// the scenario's source directory, so the guest never needs a host path.
func TestSpecForFMUPlantMountsTheModel(t *testing.T) {
	srcDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(srcDir, "tank.fmu"), []byte("fake fmu bytes"), 0o600); err != nil {
		t.Fatalf("write fmu: %v", err)
	}
	node := schema.Node{
		Name:    "tank",
		Runtime: schema.RuntimePlant,
		Plant: &schema.Plant{
			FMU:     "tank.fmu",
			Sensors: []string{"level"},
			Step:    10 * time.Millisecond,
		},
	}

	m := testManager(&fakeDeployer{})
	specDir := t.TempDir()
	spec, err := m.specFor(t.Context(), node, nil, nil, nil, Layout{SpecDir: specDir, SrcDir: srcDir})
	if err != nil {
		t.Fatalf("specFor: %v", err)
	}
	want := filepath.Join(srcDir, "tank.fmu") + ":" + fmuMount + ":ro"
	found := false
	for _, bind := range spec.Binds {
		if bind == want {
			found = true
		}
	}
	if !found {
		t.Fatalf("Binds = %v, want [%s]", spec.Binds, want)
	}

	// The compiled spec names the fixed guest path, not the scenario-relative
	// one: the guest reads the mounted file, not JSON text.
	data, err := os.ReadFile(filepath.Join(specDir, "tank.json"))
	if err != nil {
		t.Fatalf("read compiled spec: %v", err)
	}
	if !strings.Contains(string(data), `"fmu":"`+fmuMount+`"`) {
		t.Fatalf("compiled spec = %s, want the fixed guest fmu path", data)
	}
}

// TestSpecForFMUPlantRejectsEscapingPath checks an FMU path that escapes the
// scenario's source directory fails the deploy instead of bind-mounting a
// file from outside it.
func TestSpecForFMUPlantRejectsEscapingPath(t *testing.T) {
	node := schema.Node{
		Name:    "tank",
		Runtime: schema.RuntimePlant,
		Plant: &schema.Plant{
			FMU:     "../escape.fmu",
			Sensors: []string{"level"},
			Step:    10 * time.Millisecond,
		},
	}

	m := testManager(&fakeDeployer{})
	_, err := m.specFor(t.Context(), node, nil, nil, nil, Layout{SpecDir: t.TempDir(), SrcDir: t.TempDir()})
	if err == nil {
		t.Fatal("specFor accepted an fmu path escaping the scenario source directory")
	}
	if !strings.Contains(err.Error(), "escapes the scenario source directory") {
		t.Fatalf("error = %v, want it to name the escape", err)
	}
}

// TestSpecForGooseIcdPublisherMountsTheModel checks a goose_icd publisher's
// authored model_config becomes a real read-only bind mount at the fixed
// path compileSpec's own rewrite points the guest at -- the same FMU-style
// asset treatment as TestSpecForFMUPlantMountsTheModel.
func TestSpecForGooseIcdPublisherMountsTheModel(t *testing.T) {
	srcDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(srcDir, "model.cfg"), []byte("fake model bytes"), 0o600); err != nil {
		t.Fatalf("write model config: %v", err)
	}
	node := schema.Node{
		Name:       "ied1",
		Runtime:    schema.RuntimeController,
		Controller: &schema.Controller{Script: "ied1.py", Step: 10 * time.Millisecond},
		Protocols: []schema.ProtocolBinding{{
			Protocol: scenario.GooseIcdProtocol,
			Role:     "publisher",
			Config:   map[string]string{"iface": "eth1", "model_config": "model.cfg"},
			Signals:  map[string]string{"trip": "goose_icd:IED1LD0/XCBR1.Pos.stVal"},
		}},
	}
	if err := os.WriteFile(filepath.Join(srcDir, "ied1.py"), []byte("def scan(io, dt):\n    pass\n"), 0o600); err != nil {
		t.Fatalf("write controller script: %v", err)
	}

	m := testManager(&fakeDeployer{})
	specDir := t.TempDir()
	spec, err := m.specFor(t.Context(), node, nil, nil, nil, Layout{SpecDir: specDir, SrcDir: srcDir})
	if err != nil {
		t.Fatalf("specFor: %v", err)
	}
	want := filepath.Join(srcDir, "model.cfg") + ":" + gooseIcdModelMount(0) + ":ro"
	found := false
	for _, bind := range spec.Binds {
		if bind == want {
			found = true
		}
	}
	if !found {
		t.Fatalf("Binds = %v, want [%s]", spec.Binds, want)
	}

	// The compiled spec names the fixed guest path, not the scenario-relative
	// one: the guest reads the bind-mounted file, not a JSON string.
	data, err := os.ReadFile(filepath.Join(specDir, "ied1.json"))
	if err != nil {
		t.Fatalf("read compiled spec: %v", err)
	}
	if !strings.Contains(string(data), `"model_config":"`+gooseIcdModelMount(0)+`"`) {
		t.Fatalf("compiled spec = %s, want the fixed guest model_config path", data)
	}
}

// TestSpecForGooseIcdPublisherRejectsEscapingPath checks a model_config path
// that escapes the scenario's source directory fails the deploy instead of
// bind-mounting a file from outside it.
func TestSpecForGooseIcdPublisherRejectsEscapingPath(t *testing.T) {
	node := schema.Node{
		Name:       "ied1",
		Runtime:    schema.RuntimeController,
		Controller: &schema.Controller{Script: "ied1.py", Step: 10 * time.Millisecond},
		Protocols: []schema.ProtocolBinding{{
			Protocol: scenario.GooseIcdProtocol,
			Role:     "publisher",
			Config:   map[string]string{"iface": "eth1", "model_config": "../escape.cfg"},
			Signals:  map[string]string{"trip": "goose_icd:IED1LD0/XCBR1.Pos.stVal"},
		}},
	}
	srcDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(srcDir, "ied1.py"), []byte("def scan(io, dt):\n    pass\n"), 0o600); err != nil {
		t.Fatalf("write controller script: %v", err)
	}

	m := testManager(&fakeDeployer{})
	_, err := m.specFor(t.Context(), node, nil, nil, nil, Layout{SpecDir: t.TempDir(), SrcDir: srcDir})
	if err == nil {
		t.Fatal("specFor accepted a model_config path escaping the scenario source directory")
	}
	if !strings.Contains(err.Error(), "escapes the scenario source directory") {
		t.Fatalf("error = %v, want it to name the escape", err)
	}
}

// TestTeardownWithoutNetworkSkipsRemoveNetwork removes no network when Deploy
// never created one.
func TestTeardownWithoutNetworkSkipsRemoveNetwork(t *testing.T) {
	f := &fakeDeployer{}
	if err := testManager(f).Teardown(context.Background()); err != nil {
		t.Fatalf("Teardown: %v", err)
	}
	if len(f.removedNetworks) != 0 {
		t.Fatalf("removed networks = %v, want none", f.removedNetworks)
	}
}

// TestDeviceClaimsKeepADeviceToOneScenario refuses a second scenario's claim
// until the first releases it.
func TestDeviceClaimsKeepADeviceToOneScenario(t *testing.T) {
	c := &DeviceClaims{}
	one, two := deviceHolder{"one", "plant"}, deviceHolder{"two", "plant"}
	if err := c.claim(one, "mcu-a"); err != nil {
		t.Fatalf("first claim: %v", err)
	}
	if err := c.claim(one, "mcu-a"); err != nil {
		t.Fatalf("a scenario reclaiming its own device: %v", err)
	}
	if err := c.claim(two, "mcu-a"); err == nil {
		t.Fatal("a second scenario claimed a held device")
	}
	if err := c.claim(deviceHolder{"one", "other"}, "mcu-a"); err == nil {
		t.Fatal("another node of the scenario claimed a held device")
	}
	c.release("one")
	if err := c.claim(two, "mcu-a"); err != nil {
		t.Fatalf("claim after release: %v", err)
	}
}

// TestRedeployNodeAfterAConcurrentTeardown removes the new container instead
// of writing into a slot a concurrent Teardown already cleared.
func TestRedeployNodeAfterAConcurrentTeardown(t *testing.T) {
	f := &fakeDeployer{}
	m := testManager(f)
	node := schema.Node{Name: "web", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "nginx"}}
	if err := m.Deploy(context.Background(), []schema.Node{node}, nil, nil, Layout{}, nil); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	f.onDeploy = func() { _ = m.Teardown(context.Background()) }
	if _, err := m.RedeployNode(context.Background(), node, []schema.Node{node}, nil, nil, Layout{}); err == nil {
		t.Fatal("RedeployNode succeeded after the scenario was torn down")
	}
	if got := f.removed[len(f.removed)-1]; got != "id-heracles-testhome-demo-web" {
		t.Fatalf("last removed = %q, want the redeployed container", got)
	}
}

// TestDaemonUnreachable checks the adapter's classification of a daemon
// that cannot be reached is the one a Deployer's callers get.
func TestDaemonUnreachable(t *testing.T) {
	t.Setenv("DOCKER_HOST", "unix://"+filepath.Join(t.TempDir(), "absent.sock"))
	client, err := docker.New(time.Second)
	if err != nil {
		t.Fatalf("docker.New: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	if _, _, err := client.ServerInfo(context.Background()); !DaemonUnreachable(err) {
		t.Fatalf("DaemonUnreachable(%v) = false, want true without a daemon", err)
	}
	if DaemonUnreachable(nil) || DaemonUnreachable(errors.New("no such image")) {
		t.Fatal("DaemonUnreachable holds for no error or for a daemon's answer")
	}
}

// TestDaemonRefused checks the adapter's classification of a refusal is the
// one a Deployer's callers get.
func TestDaemonRefused(t *testing.T) {
	if !DaemonRefused(fmt.Errorf("remove image x: %w", cerrdefs.ErrConflict)) || DaemonRefused(errors.New("boom")) {
		t.Fatal("DaemonRefused does not follow docker.Refused")
	}
}
