package orchestration

import (
	"archive/tar"
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"heracles/backend/orchestration/events"
	"heracles/backend/orchestration/session"

	"heracles/backend/adapters/docker"
	"heracles/backend/adapters/netlink"
	"heracles/backend/adapters/nftables"
	"heracles/backend/adapters/socketcan"
	"heracles/backend/config"
	"heracles/backend/domain/deployment"
	"heracles/backend/domain/scenario/storage"
	"heracles/backend/logging"
	"heracles/backend/orchestration/sources"
	"heracles/backend/schema"
)

// recordingDeployer is a fake Deployer that records calls instead of touching
// Docker, so the orchestrator can be driven without a daemon. It is concurrency-
// safe because Deploy runs on a session goroutine while the test reads.
type recordingDeployer struct {
	mu        sync.Mutex
	deployed  []docker.ContainerSpec
	removed   []string
	restarted []string
	stopped   []string
	// paused and unpaused record Pause and Unpause; pauseErr and
	// unpauseErr make them fail.
	paused     []string
	unpaused   []string
	pauseErr   error
	unpauseErr error
	built      []string
	removeErr  error
	stopErr    error
	restartErr error
	buildErr   error
	// buildGate, when set, holds every Build until it closes; buildBegan
	// receives once per Build held.
	buildGate, buildBegan chan struct{}
	deployErr             error
	// files is what CopyFrom serves, by container path.
	files map[string]string
	// Exec scripting for the vm readiness probe: return "not ready" (exit 1) until
	// the execReadyAfter-th call, then "ready" (exit 0); or a permanent failure
	// (exit 2) when execFatal is set.
	execCalls      int
	execReadyAfter int
	execFatal      bool
	// noShell makes every FindShell candidate probe (a distinct Exec shape,
	// `test -x <path>`) report "not present", independent of the vm-readiness
	// scripting above.
	noShell bool
	// OpenShell scripting: openShellErr fails every call; otherwise each call
	// returns a fresh fakeShellSession, recorded in shellSessions/shellArgv.
	openShellErr  error
	shellSessions []*fakeShellSession
	shellArgv     [][]string
	// inventory/inventoryErr script HostInventory; pruneResult/pruneErr
	// script Prune, which records its arguments in pruned.
	inventory    docker.HostInventory
	inventoryErr error
	pruneResult  docker.PruneResult
	pruneErr     error
	pruned       []docker.ResourceKind
	// removedResources records RemoveResource's arguments as "kind id", and
	// removeResourceErr is its answer.
	removedResources  []string
	removeResourceErr error
	// swept records the labels of each RemoveByLabels, which onSweep, when set,
	// runs first and may fail.
	swept   []map[string]string
	onSweep func(context.Context) error
	// down, when set, fails every call that reaches the daemon with it,
	// as a daemon that went away does; set it with setDown.
	down error
}

// fakeShellSession is an in-memory docker.ShellSession: Write records what
// was sent to the "container", push feeds bytes a test can have Read return
// (as if the container produced output), and Resize/Close are recorded for
// assertions.
type fakeShellSession struct {
	mu      sync.Mutex
	input   []byte
	resizes []struct{ rows, cols uint }
	closed  bool
	pr      *io.PipeReader
	pw      *io.PipeWriter
}

func newFakeShellSession() *fakeShellSession {
	pr, pw := io.Pipe()
	return &fakeShellSession{pr: pr, pw: pw}
}

func (s *fakeShellSession) Read(p []byte) (int, error) { return s.pr.Read(p) }

func (s *fakeShellSession) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.input = append(s.input, p...)
	return len(p), nil
}

func (s *fakeShellSession) Resize(_ context.Context, rows, cols uint) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.resizes = append(s.resizes, struct{ rows, cols uint }{rows, cols})
	return nil
}

func (s *fakeShellSession) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	return s.pw.Close()
}

// push makes bytes available to the session's Read, as if the container had
// written them to its terminal. Runs the write in a goroutine: io.Pipe's
// Write blocks until a Read consumes it, and the caller (a test) calls push
// before its own Read.
func (s *fakeShellSession) push(b []byte) {
	go func() { _, _ = s.pw.Write(b) }()
}

func (s *fakeShellSession) writtenInput() []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]byte(nil), s.input...)
}

// setDown makes every later daemon call fail with err; nil brings the
// daemon back.
func (d *recordingDeployer) setDown(err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.down = err
}

// daemon returns the error every daemon call fails with, nil when it is up.
func (d *recordingDeployer) daemon() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.down
}

func (d *recordingDeployer) Build(_ context.Context, spec docker.BuildSpec) error {
	if err := d.daemon(); err != nil {
		return err
	}
	if d.buildGate != nil {
		d.buildBegan <- struct{}{}
		<-d.buildGate
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.built = append(d.built, spec.Tag)
	return d.buildErr
}

func (d *recordingDeployer) EnsureImage(context.Context, string, bool) error {
	if err := d.daemon(); err != nil {
		return err
	}
	return nil
}

func (d *recordingDeployer) ImageID(context.Context, string) (string, error) {
	return "sha256:img", d.daemon()
}

func (d *recordingDeployer) Deploy(_ context.Context, spec docker.ContainerSpec) (string, error) {
	if err := d.daemon(); err != nil {
		return "", err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.deployErr != nil {
		return "", d.deployErr
	}
	d.deployed = append(d.deployed, spec)
	return "id-" + spec.Name, nil
}

// demoContainer is the container name of node of scenario "demo" deployed
// by o, which carries o's home id.
func demoContainer(o *Orchestrator, node string) string {
	return "heracles-" + o.home + "-demo-" + node
}

func (d *recordingDeployer) EnsureNetwork(context.Context, string, map[string]string) (string, string, error) {
	if err := d.daemon(); err != nil {
		return "", "", err
	}
	return "net-id", "172.30.0.0/16", nil
}

func (d *recordingDeployer) RemoveNetwork(context.Context, string) error {
	if err := d.daemon(); err != nil {
		return err
	}
	return nil
}

func (d *recordingDeployer) Stop(_ context.Context, id string) error {
	if err := d.daemon(); err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.stopped = append(d.stopped, id)
	return d.stopErr
}

// Wait blocks until ctx is done: no container of this fake ever exits.
func (d *recordingDeployer) Wait(ctx context.Context, _ string) (int, error) {
	<-ctx.Done()
	return 0, ctx.Err()
}

func (d *recordingDeployer) Restart(_ context.Context, id string) error {
	if err := d.daemon(); err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.restarted = append(d.restarted, id)
	return d.restartErr
}

func (d *recordingDeployer) Remove(_ context.Context, id string) error {
	if err := d.daemon(); err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.removed = append(d.removed, id)
	return d.removeErr
}

func (d *recordingDeployer) RemoveByLabels(ctx context.Context, labels map[string]string) (int, error) {
	d.mu.Lock()
	d.swept = append(d.swept, labels)
	onSweep := d.onSweep
	d.mu.Unlock()
	if onSweep != nil {
		return 0, onSweep(ctx)
	}
	return 0, d.daemon()
}

func (d *recordingDeployer) Exec(_ context.Context, _ string, argv []string) (int, string, error) {
	if err := d.daemon(); err != nil {
		return 0, "", err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(argv) == 3 && argv[0] == "test" && argv[1] == "-x" {
		// A FindShell candidate probe, independent of the vm-readiness
		// scripting below: the first candidate always "exists" unless
		// noShell is set.
		if d.noShell {
			return 1, "", nil
		}
		return 0, "", nil
	}
	d.execCalls++
	if d.execFatal {
		return 2, "broken spec", nil
	}
	if d.execCalls >= d.execReadyAfter {
		return 0, "", nil
	}
	return 1, "", nil
}

func (d *recordingDeployer) OpenShell(_ context.Context, _ string, argv []string) (docker.ShellSession, error) {
	return d.openSession(argv)
}

// OpenBridge opens a session like OpenShell's.
func (d *recordingDeployer) OpenBridge(_ context.Context, _, _ string, argv []string) (docker.ShellSession, error) {
	return d.openSession(argv)
}

// openSession answers any command with a silent session.
func (d *recordingDeployer) openSession(argv []string) (docker.ShellSession, error) {
	if err := d.daemon(); err != nil {
		return nil, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.openShellErr != nil {
		return nil, d.openShellErr
	}
	d.shellArgv = append(d.shellArgv, argv)
	s := newFakeShellSession()
	d.shellSessions = append(d.shellSessions, s)
	return s, nil
}

// CopyFrom returns a one-file tar of the content d.files holds for path
// (the file named by its base name, as the daemon does), and an error for a
// path it does not hold.
func (d *recordingDeployer) CopyFrom(_ context.Context, _ string, p string) (io.ReadCloser, error) {
	d.mu.Lock()
	content, ok := d.files[p]
	d.mu.Unlock()
	if !ok {
		return nil, fmt.Errorf("no such path %s", p)
	}
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	_ = tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: path.Base(p), Mode: 0o644, Size: int64(len(content))})
	_, _ = tw.Write([]byte(content))
	_ = tw.Close()
	return io.NopCloser(&buf), nil
}

func (d *recordingDeployer) Logs(_ context.Context, id string, _ bool, _ int) (io.ReadCloser, error) {
	if err := d.daemon(); err != nil {
		return nil, err
	}
	return io.NopCloser(strings.NewReader("log " + id)), nil
}

func (d *recordingDeployer) Inspect(_ context.Context, id string) (docker.ContainerState, error) {
	if err := d.daemon(); err != nil {
		return docker.ContainerState{}, err
	}
	return docker.ContainerState{State: docker.StatusRunning, IP: "172.20.0.5", Image: "img", Netns: "/proc/ns/" + id}, nil
}

func (d *recordingDeployer) Stats(_ context.Context, _ string) (docker.ContainerMetrics, error) {
	if err := d.daemon(); err != nil {
		return docker.ContainerMetrics{}, err
	}
	return docker.ContainerMetrics{CPUPercent: 12.5, MemBytes: 4096, MemLimitBytes: 8192, UptimeSeconds: 42}, nil
}

func (d *recordingDeployer) HostInventory(context.Context) (docker.HostInventory, error) {
	if err := d.daemon(); err != nil {
		return docker.HostInventory{}, err
	}
	return d.inventory, d.inventoryErr
}

func (d *recordingDeployer) RemoveResource(_ context.Context, kind docker.ResourceKind, id string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.removedResources = append(d.removedResources, string(kind)+" "+id)
	return d.removeResourceErr
}

func (d *recordingDeployer) Prune(_ context.Context, kind docker.ResourceKind) (docker.PruneResult, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.pruned = append(d.pruned, kind)
	return d.pruneResult, d.pruneErr
}

func (d *recordingDeployer) snapshot() (deployed []docker.ContainerSpec, removed []string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]docker.ContainerSpec(nil), d.deployed...), append([]string(nil), d.removed...)
}

func (d *recordingDeployer) nodeActions() (restarted, stopped []string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string(nil), d.restarted...), append([]string(nil), d.stopped...)
}

// Pause records a frozen container, or fails with pauseErr.
func (d *recordingDeployer) Pause(_ context.Context, id string) error {
	if err := d.daemon(); err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.pauseErr != nil {
		return d.pauseErr
	}
	d.paused = append(d.paused, id)
	return nil
}

// Unpause records a thawed container, or fails with unpauseErr.
func (d *recordingDeployer) Unpause(_ context.Context, id string) error {
	if err := d.daemon(); err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.unpauseErr != nil {
		return d.unpauseErr
	}
	d.unpaused = append(d.unpaused, id)
	return nil
}

// freezes returns the containers paused and unpaused so far.
func (d *recordingDeployer) freezes() (paused, unpaused []string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string(nil), d.paused...), append([]string(nil), d.unpaused...)
}

func (d *recordingDeployer) builtTags() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string(nil), d.built...)
}

// recordingLinker is a fake Linker that records the cables it is asked to wire
// and unwire, so the orchestrator's network wiring can be driven without root.
type recordingLinker struct {
	mu        sync.Mutex
	created   []netlink.LinkSpec
	removed   []netlink.LinkSpec
	createErr error
	// conditioned records SetConditioning calls; conditionErr fails them.
	conditioned  []conditionCall
	conditionErr error
}

// conditionCall is one recorded SetConditioning call.
type conditionCall struct {
	nsPath, iface string
	c             netlink.Conditioning
}

func (l *recordingLinker) Create(_ context.Context, spec netlink.LinkSpec) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.createErr != nil {
		return l.createErr
	}
	l.created = append(l.created, spec)
	return nil
}

func (l *recordingLinker) Remove(_ context.Context, spec netlink.LinkSpec) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.removed = append(l.removed, spec)
	return nil
}

// CreateUnplugged accepts every uncabled interface.
func (l *recordingLinker) CreateUnplugged(context.Context, netlink.Endpoint) error { return nil }

// RemoveInNetns accepts every removal.
func (l *recordingLinker) RemoveInNetns(context.Context, netlink.IfaceRef) error { return nil }

// SetConditioning records each conditioning change, failing with
// conditionErr when set.
func (l *recordingLinker) SetConditioning(_ context.Context, ref netlink.IfaceRef, c netlink.Conditioning) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.conditionErr != nil {
		return l.conditionErr
	}
	l.conditioned = append(l.conditioned, conditionCall{nsPath: ref.Netns, iface: ref.Iface, c: c})
	return nil
}

func (l *recordingLinker) snapshot() (created, removed []netlink.LinkSpec) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]netlink.LinkSpec(nil), l.created...), append([]netlink.LinkSpec(nil), l.removed...)
}

// newOrch is New with a harmless stand-in for each host port a leaves out, and a
// provenance that identifies nothing.
func newOrch(cfg *config.AppConfig, configPath string, a Adapters, coord *sources.Coordinator, logger *slog.Logger) *Orchestrator {
	a.Egress, a.Resolver = openBoundary{}, net.DefaultResolver
	if a.PortProbe == nil {
		a.PortProbe = &fakePortProbe{}
	}
	if a.Capturer == nil {
		a.Capturer = &recordingOpener{}
	}
	o := New(cfg, configPath, a, coord, logger)
	o.UseSourceProvenance(&fakeProvenance{})
	return o
}

// openBoundary is a host boundary that programs nothing.
type openBoundary struct{}

// ApplyScenarioRules accepts every rule.
func (openBoundary) ApplyScenarioRules(context.Context, string, nftables.ScenarioNetwork, []nftables.NodeEgress) error {
	return nil
}

// Teardown has nothing to remove.
func (openBoundary) Teardown(context.Context, string) error { return nil }

// IsolatePort accepts every port.
func (openBoundary) IsolatePort(context.Context, string) error { return nil }

// HostVeth names one veth for every address.
func (openBoundary) HostVeth(context.Context, string, netip.Addr) (string, error) {
	return "veth0", nil
}

// newTestOrch builds an orchestrator over a scenarios root with the fakes.
func newTestOrch(t *testing.T, root string, dep *recordingDeployer, lnk *recordingLinker) *Orchestrator {
	t.Helper()
	cfg := testOrchConfig(root)
	return newOrch(cfg, filepath.Join(root, "config.toml"), Adapters{Deployer: dep, Linker: lnk}, testCoordinator(t, cfg), slog.New(slog.DiscardHandler))
}

// testOrchConfig is the minimal configuration the orchestrator tests run on.
func testOrchConfig(scenariosDir string) *config.AppConfig {
	return &config.AppConfig{
		Paths:         config.Paths{ScenariosDir: scenariosDir},
		Orchestration: config.Orchestration{EvidenceTimeout: time.Second, SourceLockWarnAfter: time.Minute},
		Deployment: config.Deployment{
			RunnerImage: "heracles/node-runner:test", RunnerContext: "runners/node-runner", OpcuaKeyBits: 1024, OpcuaCertificateValidity: time.Hour,
			PublishedPortAddress: netip.MustParseAddr("127.0.0.1"), NetworkAttachTimeout: time.Second, NetworkAttachInterval: time.Millisecond,
			CleanupTimeout: time.Minute, FailureLogLines: 20, ReadinessTimeout: time.Second, ReadinessInterval: time.Millisecond,
		},
		Management: config.Management{MaxFileBytes: 1 << 20, NodeCodeMaxBytes: 1 << 20},
		Observer:   config.Observer{ChunkBytes: 1 << 20, MaxRunBytes: 1 << 30, SignalSampleInterval: 10 * time.Millisecond, MediaQueueRecords: 1024},
		Ethernet:   config.Ethernet{NetemLimit: 1000},
		Signal:     config.Signal{MaxConnections: 64},
	}
}

// revisionFor returns scenario id's current source revision, the one a
// client that just read the scenario presents to Build or Deploy, or a
// placeholder for an id that cannot be observed (so a test of a bad id still
// reaches the orchestrator's own refusal).
func revisionFor(o *Orchestrator, id string) string {
	rev, err := o.sources.Read(context.Background(), id, func() error { return nil })
	if err != nil {
		return "unobservable"
	}
	return rev
}

// protocolLibrary is the repository's own protocols/, absolute since a test may
// change directory.
var protocolLibrary, _ = filepath.Abs(filepath.Join("..", "..", "protocols"))

// testCoordinator builds the source coordinator an orchestrator under test
// shares with a Library built over the same configuration, on the shipped
// protocols.
func testCoordinator(t *testing.T, cfg *config.AppConfig) *sources.Coordinator {
	t.Helper()
	cfg.Paths.ProtocolTypesDir = protocolLibrary
	coord, err := NewSourceCoordinator(t.Context(), cfg, nil, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("NewSourceCoordinator: %v", err)
	}
	return coord
}

// TestNewSourceCoordinatorNeedsTheProtocolLibrary checks a missing protocol
// library, or one with an invalid descriptor, stops the start with its cause.
func TestNewSourceCoordinatorNeedsTheProtocolLibrary(t *testing.T) {
	invalid := t.TempDir()
	if err := os.WriteFile(filepath.Join(invalid, "canopen.yaml"), []byte("extra: 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for dir, want := range map[string]string{filepath.Join(t.TempDir(), "absent"): "no such file", invalid: "field extra not found"} {
		cfg := &config.AppConfig{Paths: config.Paths{ScenariosDir: t.TempDir(), ProtocolTypesDir: dir}}
		_, err := NewSourceCoordinator(t.Context(), cfg, nil, slog.New(slog.DiscardHandler))
		if err == nil || !strings.Contains(err.Error(), "paths.protocol_types_dir") || !strings.Contains(err.Error(), want) {
			t.Errorf("NewSourceCoordinator over %s = %v, want the library named and %q", dir, err, want)
		}
	}
}

// writeScenario lays down scenarios/<id>/src/scenario.yaml under root.
func writeScenario(t *testing.T, root, id, yaml string) {
	t.Helper()
	dir := filepath.Join(root, id, "src")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "scenario.yaml"), []byte(yaml), 0o600); err != nil {
		t.Fatalf("write scenario: %v", err)
	}
}

// ask dials the front at sock (retrying until up) and performs one request.
func ask(t *testing.T, sock, req string) string {
	t.Helper()
	var conn net.Conn
	deadline := time.After(2 * time.Second)
	for {
		var d net.Dialer
		c, err := d.DialContext(t.Context(), "unix", sock)
		if err == nil {
			conn = c
			break
		}
		select {
		case <-deadline:
			t.Fatalf("socket never came up: %v", err)
		case <-time.After(time.Millisecond):
		}
	}
	defer func() { _ = conn.Close() }()

	if _, err := conn.Write([]byte(req + "\n")); err != nil {
		t.Fatalf("write %q: %v", req, err)
	}
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil {
		t.Fatalf("read response to %q: %v", req, err)
	}
	return strings.TrimRight(line, "\n")
}

// TestDeployRunsAndServes drives the whole stack through Deploy: the medium comes
// up and the front answers, then Destroy stops it cleanly.
func TestDeployRunsAndServes(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", `
signals:
  - id: s
nodes:
  - name: plc1
    image: python:3.12-slim
`)
	o := newTestOrch(t, root, &recordingDeployer{}, &recordingLinker{})

	if _, err := o.Deploy(context.Background(), "demo", revisionFor(o, "demo"), true); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}

	sock := filepath.Join(root, "demo", "var", "bus", "signal", "signalloop.sock")
	if resp := ask(t, sock, "SET_ALL s=10.0"); resp != "OK" {
		t.Fatalf("SET_ALL response = %q, want OK", resp)
	}
	deadline := time.After(2 * time.Second)
	for ask(t, sock, "GET s") != "VALS s=10" {
		select {
		case <-deadline:
			t.Fatal("sampled value never reached 10 through the running front")
		case <-time.After(time.Millisecond):
		}
	}

	if err := destroy(context.Background(), o); err != nil {
		t.Fatalf("Destroy() = %v", err)
	}
}

// TestDeployDeploysNodes checks Deploy deploys the scenario's nodes with the bus
// mount, and Destroy tears them down. plc1 is a controller because only a
// runner runtime (plant/controller) receives the signal-bus mount; an image
// node deliberately does not (see signalloop.Manager.GuestMounts).
func TestDeployDeploysNodes(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", `
signals:
  - id: s
nodes:
  - name: plc1
    runtime: controller
    controller: {script: c.py, step: 10ms}
`)
	if err := os.WriteFile(filepath.Join(root, "demo", "src", "c.py"), []byte("INPUTS = ('s',)\nOUTPUTS = ('s',)\n"), 0o600); err != nil {
		t.Fatalf("write controller script: %v", err)
	}
	dep := &recordingDeployer{}
	o := newTestOrch(t, root, dep, &recordingLinker{})

	if _, err := o.Deploy(context.Background(), "demo", revisionFor(o, "demo"), true); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}

	wantBind := filepath.Join(root, "demo", "var", "bus", "signal") + ":/bus"
	deadline := time.After(2 * time.Second)
	for {
		deployed, _ := dep.snapshot()
		if len(deployed) == 1 {
			if deployed[0].Name != demoContainer(o, "plc1") {
				t.Fatalf("deployed node = %q, want %q", deployed[0].Name, demoContainer(o, "plc1"))
			}
			// A controller gets the bus mount first (mountBinds runs before
			// stageRunner appends the spec mount), so the bus bind is Binds[0].
			if len(deployed[0].Binds) == 0 || deployed[0].Binds[0] != wantBind {
				t.Fatalf("node bind = %v, want %s present", deployed[0].Binds, wantBind)
			}
			break
		}
		select {
		case <-deadline:
			t.Fatal("node was never deployed")
		case <-time.After(time.Millisecond):
		}
	}

	if err := destroy(context.Background(), o); err != nil {
		t.Fatalf("Destroy() = %v", err)
	}
	if _, removed := dep.snapshot(); len(removed) != 1 || removed[0] != "id-"+demoContainer(o, "plc1") {
		t.Fatalf("removed = %v, want [plc1's container]", removed)
	}
}

// TestDeployWiresLinks checks Deploy wires the scenario's links after the nodes
// are up (resolving their namespaces into the spec), and Destroy unwires them.
func TestDeployWiresLinks(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", `
signals:
    - id: s
nodes:
    - {name: a, image: img, interfaces: [{name: eth1}]}
    - {name: b, image: img, interfaces: [{name: eth1}]}
links:
    - endpoints:
        - node: a
          iface: eth1
        - node: b
          iface: eth1
`)
	lnk := &recordingLinker{}
	o := newTestOrch(t, root, &recordingDeployer{}, lnk)

	if _, err := o.Deploy(context.Background(), "demo", revisionFor(o, "demo"), true); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}

	deadline := time.After(2 * time.Second)
	for {
		created, _ := lnk.snapshot()
		if len(created) == 1 {
			spec := created[0]
			if spec.A.Iface != "eth1" || spec.B.Iface != "eth1" {
				t.Fatalf("link ifaces wrong: %+v", spec)
			}
			if spec.A.Netns == spec.B.Netns {
				t.Fatalf("link endpoints share a namespace: %+v", spec)
			}
			break
		}
		select {
		case <-deadline:
			t.Fatal("link was never wired")
		case <-time.After(time.Millisecond):
		}
	}

	if err := destroy(context.Background(), o); err != nil {
		t.Fatalf("Destroy() = %v", err)
	}
	if _, removed := lnk.snapshot(); len(removed) != 1 {
		t.Fatalf("removed %d links, want 1", len(removed))
	}
}

// fakeCanConn is a no-op socketcan.Conn: ReadFrame blocks until Close, the
// same shape domain/medium/canbus's own fakeConn uses, so a relay goroutine
// has something to block on without a kernel CAN socket.
type fakeCanConn struct {
	done chan struct{}
}

func newFakeCanConn() *fakeCanConn { return &fakeCanConn{done: make(chan struct{})} }

func (f *fakeCanConn) ReadFrame() ([socketcan.FrameSize]byte, error) {
	<-f.done
	var frame [socketcan.FrameSize]byte
	return frame, errors.New("closed")
}

func (f *fakeCanConn) WriteFrame([socketcan.FrameSize]byte) error { return nil }

func (f *fakeCanConn) Close() error {
	select {
	case <-f.done:
	default:
		close(f.done)
	}
	return nil
}

// recordingCanMedium is a fake canbus.Medium that records every vcan
// interface it is asked to create, open, and remove, so a test can assert a
// session actually drives canbus.Manager end to end without a vcan-capable
// kernel.
type recordingCanMedium struct {
	mu      sync.Mutex
	created []string // netnsPath|iface
	opened  []string
	removed []string
}

func (m *recordingCanMedium) CreateInterface(_ context.Context, netnsPath, iface string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.created = append(m.created, netnsPath+"|"+iface)
	return nil
}

func (m *recordingCanMedium) RemoveInterface(_ context.Context, netnsPath, iface string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.removed = append(m.removed, netnsPath+"|"+iface)
	return nil
}

func (m *recordingCanMedium) OpenSocket(_ context.Context, netnsPath, iface string) (socketcan.Conn, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.opened = append(m.opened, netnsPath+"|"+iface)
	return newFakeCanConn(), nil
}

func (m *recordingCanMedium) snapshot() (created, opened, removed []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.created...), append([]string(nil), m.opened...), append([]string(nil), m.removed...)
}

// TestDeployWiresCANBus checks a scenario's CAN bus is actually attached at
// deploy (a vcan interface created and a socket opened per member, over the
// injected canbus.Medium) and released at destroy.
// None of the bus's three members is linked, so this also covers a node
// reached only through a bus.
func TestDeployWiresCANBus(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", `
signals:
  - id: s
nodes:
  - {name: a, image: img}
  - {name: b, image: img}
  - {name: c, image: img}
buses:
  - {name: canbus-01, kind: can, members: [a, b, c]}
`)
	can := &recordingCanMedium{}
	cfg := testOrchConfig(root)
	o := newOrch(cfg, filepath.Join(root, "config.toml"), Adapters{Deployer: &recordingDeployer{}, Linker: &recordingLinker{}, CANMedium: can}, testCoordinator(t, cfg), slog.New(slog.DiscardHandler))

	if _, err := o.Deploy(context.Background(), "demo", revisionFor(o, "demo"), true); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}

	deadline := time.After(2 * time.Second)
	for {
		created, opened, _ := can.snapshot()
		if len(created) == 3 && len(opened) == 3 {
			for _, iface := range created {
				if !strings.HasSuffix(iface, "|vcan0") {
					t.Fatalf("created = %v, want every member on vcan0 (bus index 0)", created)
				}
			}
			break
		}
		select {
		case <-deadline:
			t.Fatalf("CAN bus was never wired (created=%v, opened=%v)", created, opened)
		case <-time.After(time.Millisecond):
		}
	}

	if err := destroy(context.Background(), o); err != nil {
		t.Fatalf("Destroy() = %v", err)
	}
	if _, _, removed := can.snapshot(); len(removed) != 3 {
		t.Fatalf("removed %d vcan interfaces, want 3", len(removed))
	}
}

// TestDeployBindIsAbsolute checks that with a relative scenarios dir the node's
// bus bind is still an absolute host path, as Docker requires.
func TestDeployBindIsAbsolute(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	scenarios := filepath.Join(root, "scenarios")
	writeScenario(t, scenarios, "demo", `
signals:
  - id: s
nodes:
  - name: plc1
    runtime: controller
    controller: {script: c.py, step: 10ms}
`)
	if err := os.WriteFile(filepath.Join(scenarios, "demo", "src", "c.py"), []byte("INPUTS = ('s',)\nOUTPUTS = ('s',)\n"), 0o600); err != nil {
		t.Fatalf("write controller script: %v", err)
	}
	dep := &recordingDeployer{}
	cfg := testOrchConfig("scenarios")
	o := newOrch(cfg, filepath.Join(root, "config.toml"), Adapters{Deployer: dep, Linker: &recordingLinker{}}, testCoordinator(t, cfg), slog.New(slog.DiscardHandler))

	if _, err := o.Deploy(context.Background(), "demo", revisionFor(o, "demo"), true); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}

	deadline := time.After(2 * time.Second)
	for {
		deployed, _ := dep.snapshot()
		if len(deployed) == 1 {
			host, _, _ := strings.Cut(deployed[0].Binds[0], ":")
			if !filepath.IsAbs(host) {
				t.Fatalf("bind host %q is not absolute", host)
			}
			break
		}
		select {
		case <-deadline:
			t.Fatal("node was never deployed")
		case <-time.After(time.Millisecond):
		}
	}

	if err := destroy(context.Background(), o); err != nil {
		t.Fatalf("Destroy() = %v", err)
	}
}

// TestDeployRejectsBadInput checks Deploy rejects a missing scenario, ids that
// could escape the root, and a malformed descriptor, before running anything.
func TestDeployRejectsBadInput(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "broken", "signals:\n  - {}\n")
	o := newTestOrch(t, root, &recordingDeployer{}, &recordingLinker{})

	if _, err := o.Deploy(context.Background(), "absent", revisionFor(o, "absent"), true); err == nil {
		t.Error("Deploy of a missing scenario should error")
	}
	for _, id := range []string{"", ".", "..", "a/b", "../evil"} {
		if _, err := o.Deploy(context.Background(), id, revisionFor(o, id), true); err == nil {
			t.Errorf("Deploy of id %q should be rejected", id)
		}
	}
	if _, err := o.Deploy(context.Background(), "broken", revisionFor(o, "broken"), true); err == nil {
		t.Error("Deploy of a malformed descriptor should error")
	}
}

// TestDeployAlreadyRunning checks a second Deploy of the same scenario is refused,
// and that after Destroy it can be deployed again.
func TestDeployAlreadyRunning(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", `
signals:
  - id: s
`)
	o := newTestOrch(t, root, &recordingDeployer{}, &recordingLinker{})

	if _, err := o.Deploy(context.Background(), "demo", revisionFor(o, "demo"), true); err != nil {
		t.Fatalf("first Deploy() = %v", err)
	}
	if _, err := o.Deploy(context.Background(), "demo", revisionFor(o, "demo"), true); err == nil {
		t.Error("second Deploy of a running scenario should error")
	}
	if err := destroy(context.Background(), o); err != nil {
		t.Fatalf("Destroy() = %v", err)
	}
	if _, err := o.Deploy(context.Background(), "demo", revisionFor(o, "demo"), true); err != nil {
		t.Fatalf("Deploy after Destroy = %v", err)
	}
	if err := destroy(context.Background(), o); err != nil {
		t.Fatalf("second Destroy() = %v", err)
	}
}

// TestDeployEventStreamClosesOnceRunning checks the channel Deploy returns
// closes once the scenario reaches the running phase, matching Deploy's
// documented contract ("the stream ends once the scenario is fully up or
// has failed" -- control.proto) rather than staying open for the
// scenario's entire runtime the way a raw event-bus subscription
// (ControlService.Events) does. Regression test for a bug where Deploy
// handed back that whole-lifetime subscription directly, so a caller that
// followed the documented contract and read until the stream closed hung
// until the scenario was later destroyed.
func TestDeployEventStreamClosesOnceRunning(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", `
signals:
  - id: s
nodes:
  - {name: plc1, image: img}
`)
	o := newTestOrch(t, root, &recordingDeployer{}, &recordingLinker{})

	progress, err := o.Deploy(context.Background(), "demo", revisionFor(o, "demo"), true)
	stream := progress.Events
	if err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	defer func() { _ = destroy(context.Background(), o) }()

	deadline := time.After(2 * time.Second)
	var sawRunning bool
	for {
		select {
		case e, ok := <-stream:
			if !ok {
				if !sawRunning {
					t.Fatal("Deploy event stream closed without a running-phase event")
				}
				return
			}
			if e.Level == slog.LevelInfo && e.Message == "running" {
				sawRunning = true
			}
		case <-deadline:
			t.Fatal("Deploy event stream never closed")
		}
	}
}

// TestDeployStreamsWhetherItRecords checks the deploy stream, and the
// scenario's deploy.log, say whether the deploy opened an observer run.
func TestDeployStreamsWhetherItRecords(t *testing.T) {
	tests := []struct {
		name   string
		record bool
		want   string
	}{
		{name: "recorded", record: true, want: "observing run "},
		{name: "not", record: false, want: "not recording this run"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeScenario(t, root, "demo", "nodes:\n  - {name: plc1, image: img}\n")
			o := newTestOrch(t, root, &recordingDeployer{}, &recordingLinker{})
			progress, err := o.Deploy(context.Background(), "demo", revisionFor(o, "demo"), tt.record)
			stream := progress.Events
			if err != nil {
				t.Fatalf("Deploy() = %v", err)
			}
			defer func() { _ = destroy(context.Background(), o) }()
			var saw bool
			for e := range stream {
				saw = saw || strings.HasPrefix(e.Message, tt.want)
			}
			if !saw {
				t.Errorf("deploy stream has no event starting with %q", tt.want)
			}
			data, err := os.ReadFile(filepath.Join(root, "demo", deployLogRel))
			if err != nil {
				t.Fatalf("read deploy.log: %v", err)
			}
			if !strings.Contains(string(data), tt.want) {
				t.Errorf("deploy.log = %q, want a line with %q", data, tt.want)
			}
		})
	}
}

// TestStatusReportsRunning checks Status reflects a deployed scenario reaching
// the running phase, with its topology.
func TestStatusReportsRunning(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", `
signals:
  - id: s
nodes:
  - {name: plc1, image: img}
`)
	o := newTestOrch(t, root, &recordingDeployer{}, &recordingLinker{})
	if _, err := o.Deploy(context.Background(), "demo", revisionFor(o, "demo"), true); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	defer func() { _ = destroy(context.Background(), o) }()

	deadline := time.After(2 * time.Second)
	for {
		st, err := o.Status(context.Background(), "demo")
		if err != nil {
			t.Fatalf("Status() = %v", err)
		}
		if st.Phase == session.PhaseRunning {
			if len(st.Nodes) != 1 || st.Nodes[0].Name != "plc1" {
				t.Fatalf("status topology wrong: %+v", st)
			}
			// Observed condition comes from inspecting the node's container.
			if st.Nodes[0].State != "running" || st.Nodes[0].IP != "172.20.0.5" {
				t.Fatalf("observed node state wrong: %+v", st.Nodes[0])
			}
			break
		}
		select {
		case <-deadline:
			t.Fatal("scenario never reached running phase")
		case <-time.After(time.Millisecond):
		}
	}
}

// TestShutdownStopsEveryScenario checks Shutdown tears down all running
// scenarios (removing their containers) and empties the registry, and that it is
// a no-op when nothing is running.
func TestShutdownStopsEveryScenario(t *testing.T) {
	root := t.TempDir()
	for _, id := range []string{"alpha", "bravo"} {
		writeScenario(t, root, id, `
signals:
  - id: s
nodes:
  - {name: n, image: img}
`)
	}
	dep := &recordingDeployer{}
	o := newTestOrch(t, root, dep, &recordingLinker{})

	// No-op when nothing is deployed (Shutdown is final, so on its own orchestrator).
	if err := newTestOrch(t, root, &recordingDeployer{}, &recordingLinker{}).Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown() with nothing running = %v", err)
	}

	for _, id := range []string{"alpha", "bravo"} {
		if _, err := o.Deploy(context.Background(), id, revisionFor(o, id), true); err != nil {
			t.Fatalf("Deploy(%s) = %v", id, err)
		}
	}
	// Wait until both are up so their managers (and containers) exist.
	deadline := time.After(2 * time.Second)
	for {
		a, _ := o.Status(context.Background(), "alpha")
		b, _ := o.Status(context.Background(), "bravo")
		if a.Phase == session.PhaseRunning && b.Phase == session.PhaseRunning {
			break
		}
		select {
		case <-deadline:
			t.Fatal("scenarios never reached running phase")
		case <-time.After(time.Millisecond):
		}
	}

	if err := o.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown() = %v", err)
	}

	// Both scenarios are gone from the registry...
	for _, id := range []string{"alpha", "bravo"} {
		if st, err := o.Status(context.Background(), id); err != nil || st.Phase != session.PhaseStopped {
			t.Errorf("Status(%s) after Shutdown = %+v, %v; want no phase", id, st, err)
		}
	}
	// ...and both containers were removed.
	if _, removed := dep.snapshot(); len(removed) != 2 {
		t.Fatalf("removed = %v, want both containers torn down", removed)
	}
}

// TestIsRunning checks IsRunning reflects the registry's own view: false
// before a scenario deploys, true while it is registered, false again once it
// stops -- the answer the guard of a removal acts on.
func TestIsRunning(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", "nodes: []\n")
	o := newTestOrch(t, root, &recordingDeployer{}, &recordingLinker{})

	if o.IsRunning("demo") {
		t.Fatal("IsRunning = true before Deploy")
	}
	// registry.add runs synchronously inside Deploy, before the session's run
	// goroutine starts, so IsRunning is already accurate the instant Deploy
	// returns.
	if _, err := o.Deploy(context.Background(), "demo", revisionFor(o, "demo"), true); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	if !o.IsRunning("demo") {
		t.Fatal("IsRunning = false while the scenario is registered as running")
	}

	// The Destroy stream ends once the teardown has unregistered the scenario.
	if err := destroy(context.Background(), o); err != nil {
		t.Fatalf("Destroy: %v", err)
	}
	if o.IsRunning("demo") {
		t.Fatal("IsRunning = true after the scenario stopped")
	}
}

// TestGetConfig checks GetConfig reports the configuration the
// Orchestrator was constructed with as the running configuration, and (before
// any edit) as the saved one too.
func TestGetConfig(t *testing.T) {
	root := t.TempDir()
	cfg := &config.AppConfig{Paths: config.Paths{ScenariosDir: root}}
	o := newOrch(cfg, filepath.Join(root, "config.toml"), Adapters{Deployer: &recordingDeployer{}, Linker: &recordingLinker{}}, testCoordinator(t, cfg), slog.New(slog.DiscardHandler))
	got, err := o.GetConfig(context.Background())
	if err != nil {
		t.Fatalf("GetConfig: %v", err)
	}
	if !reflect.DeepEqual(got.Running, cfg) {
		t.Fatalf("GetConfig reported a running config other than the one Orchestrator was built with")
	}
	if got.Saved.Paths.ScenariosDir != root {
		t.Fatalf("GetConfig saved ScenariosDir = %q, want %q", got.Saved.Paths.ScenariosDir, root)
	}
}

// fullTestConfig returns a complete configuration that passes config.Validate,
// rooted at root -- unlike newTestOrch's minimal literal, PutConfig's tests
// need one, since PutConfig validates and persists the *whole* struct on
// every call, not just the field being edited.
func fullTestConfig(root string) *config.AppConfig {
	return &config.AppConfig{
		Paths: config.Paths{
			ScenariosDir:       root,
			NodeTypesDir:       filepath.Join(root, "nodes"),
			CustomNodeTypesDir: filepath.Join(root, "custom-nodes"),
			ProtocolTypesDir:   protocolLibrary,
			VMDir:              filepath.Join(root, "vm"),
			TutorialsDir:       filepath.Join(root, "tutorials"),
		},
		Orchestration: config.Orchestration{TeardownTimeout: time.Second, EvidenceTimeout: time.Second, SourceLockWarnAfter: time.Second},
		API:           config.API{Address: "127.0.0.1:0", ReadHeaderTimeout: time.Second, ShutdownTimeout: time.Second, IdleTimeout: time.Minute},
		Deployment: config.Deployment{
			RunnerImage: "heracles/node-runner:test", RunnerContext: "runners/node-runner",
			QEMUImage: "heracles/qemu-runner:test", QEMUContext: "runners/qemu-runner",
			FRRImage: "heracles/frr:test", FRRContext: "runners/frr",
			OpenPLCImage: "openplc:test", OpenPLCContext: "runners", OpenPLCStep: time.Second, OpenPLCCompileTimeout: time.Second, OpenPLCProjectMaxBytes: 1 << 20, StopTimeout: time.Second, CleanupTimeout: 2 * time.Second, ReadinessTimeout: time.Second,
			ReadinessInterval: time.Second, NetworkAttachTimeout: time.Second, NetworkAttachInterval: time.Second, FailureLogLines: 20, DefaultPidsLimit: 512,
			DNSBlackhole: netip.MustParseAddr("192.0.2.1"), PublishedPortAddress: netip.MustParseAddr("127.0.0.1"),
			OpcuaKeyBits: 2048, OpcuaCertificateValidity: time.Hour,
		},
		Management: config.Management{
			ImportMaxBytes: 1 << 20, DownloadChunkBytes: 4096, MaxFileBytes: 1 << 20, NodeCodeMaxBytes: 1 << 20, VMImageMaxBytes: 1 << 30,
			UploadDir: filepath.Join(root, "uploads"), UploadChunkBytes: 1 << 20, UploadTTL: time.Hour, MaxUploadSessions: 8,
		},
		Wireless: config.Wireless{
			WorkDir: filepath.Join(root, "wireless"), DaemonStopTimeout: time.Second,
			RadioRenameTimeout: time.Second, RadioRenamePollInterval: time.Millisecond,
			DaemonStartGrace: time.Second, DaemonLogTailBytes: 4096,
		},
		Shell:   config.Shell{ReadBufferBytes: 4096, MaxTerminalDimension: 1000},
		Display: config.Display{ReadBufferBytes: 65536},
		Diagnostics: config.Diagnostics{
			HwsimModule: "mac80211_hwsim", MinFreeBytes: 1 << 30, CheckTimeout: time.Second,
		},
		HostUsage: config.HostUsage{SampleWindow: time.Second},
		Observer:  config.Observer{ChunkBytes: 1 << 20, MaxRunBytes: 1 << 30, SignalSampleInterval: time.Second, MediaQueueRecords: 1024},

		Signal:   config.Signal{MaxConnections: 64, ExchangeTimeout: 5 * time.Second, StartMargin: time.Second, StartTimeout: time.Minute},
		CAN:      config.CAN{DefaultBitrate: 500_000, TxQueueFrames: 64, Restart: 100 * time.Millisecond},
		Ethernet: config.Ethernet{NetemLimit: 1000},
		Logging:  config.Logging{Level: "info", Format: "text", IOSnapshotInterval: 500 * time.Millisecond},
		VCS: config.VCS{
			ImportMaxBytes: 1 << 20, ImportMaxObjects: 1000, SubtreeMaxFiles: 100, SubtreeMaxFileBytes: 1 << 20,
			SubtreeMaxBytes: 1 << 24, SubtreeMaxPathBytes: 1024, BranchNameMaxBytes: 200, DiffMaxBytes: 1 << 16, DiffMaxFileBytes: 1 << 16, DiffTimeout: time.Second, OperationTimeout: time.Second,
			PreparationTTL: time.Minute, CommitMessageMaxBytes: 4096, HistoryPageSize: 10,
		},
	}
}

// TestPutConfigPersistsAndUpdatesSavedConfig checks an edit is written to
// config.toml and echoed back by a subsequent GetConfig -- the "what did I just save" half of the contract.
func TestPutConfigPersistsAndUpdatesSavedConfig(t *testing.T) {
	root := t.TempDir()
	configPath := filepath.Join(root, "config.toml")
	cfg := fullTestConfig(root)
	if err := config.Save(configPath, cfg); err != nil {
		t.Fatalf("seed config: %v", err)
	}
	o := newOrch(cfg, configPath, Adapters{Deployer: &recordingDeployer{}, Linker: &recordingLinker{}}, testCoordinator(t, cfg), slog.New(slog.DiscardHandler))

	if err := o.PutConfig(context.Background(), map[string]string{"logging.level": "debug"}, nil, nil); err != nil {
		t.Fatalf("PutConfig: %v", err)
	}

	got, err := o.GetConfig(context.Background())
	if err != nil {
		t.Fatalf("GetConfig: %v", err)
	}
	if got.Saved.Logging.Level != "debug" {
		t.Fatalf("GetConfig after PutConfig: saved Logging.Level = %q, want debug", got.Saved.Logging.Level)
	}
	if got.Running.Logging.Level != "info" {
		t.Fatalf("GetConfig after PutConfig: running Logging.Level = %q, want the boot value info", got.Running.Logging.Level)
	}

	onDisk, err := config.Load(configPath)
	if err != nil {
		t.Fatalf("Load(configPath) after PutConfig: %v", err)
	}
	if onDisk.Logging.Level != "debug" {
		t.Fatalf("config.toml after PutConfig: Logging.Level = %q, want debug", onDisk.Logging.Level)
	}
}

// TestTheCommitAuthorIsUsedAsSaved checks the author, alone among the settings,
// is read as saved, by the commits and as the running value.
func TestTheCommitAuthorIsUsedAsSaved(t *testing.T) {
	root := t.TempDir()
	configPath := filepath.Join(root, "config.toml")
	cfg := fullTestConfig(root)
	o := newOrch(cfg, configPath, Adapters{}, testCoordinator(t, cfg), slog.New(slog.DiscardHandler))
	if name, email := o.CommitAuthor(); name != "" || email != "" {
		t.Fatalf("CommitAuthor = %q, %q before any is saved", name, email)
	}
	updates := map[string]string{"vcs.author_name": " Ada ", "vcs.author_email": "ada@example.org", "vcs.history_page_size": "7"}
	if err := o.PutConfig(t.Context(), updates, nil, nil); err != nil {
		t.Fatalf("PutConfig: %v", err)
	}
	if name, email := o.CommitAuthor(); name != "Ada" || email != "ada@example.org" {
		t.Fatalf("CommitAuthor = %q, %q; want the saved author, trimmed", name, email)
	}
	view, err := o.GetConfig(t.Context())
	if err != nil || view.Running.VCS.AuthorEmail != "ada@example.org" || view.Running.VCS.HistoryPageSize != 10 || cfg.VCS.AuthorEmail != "" {
		t.Fatalf("running = %+v, %v; want the author alone as saved", view.Running.VCS, err)
	}
}

// TestPutConfigListUpdates checks a list edit lands entry by entry (a comma
// inside an entry does not split it) and a path given both as a value and as
// a list is refused.
func TestPutConfigListUpdates(t *testing.T) {
	root := t.TempDir()
	configPath := filepath.Join(root, "config.toml")
	cfg := fullTestConfig(root)
	if err := config.Save(configPath, cfg); err != nil {
		t.Fatalf("seed config: %v", err)
	}
	o := newOrch(cfg, configPath, Adapters{Deployer: &recordingDeployer{}, Linker: &recordingLinker{}}, testCoordinator(t, cfg), slog.New(slog.DiscardHandler))

	if err := o.PutConfig(context.Background(), nil, map[string][]string{"hardware.idle_cmd": {"iw", "a,b"}}, nil); err != nil {
		t.Fatalf("PutConfig: %v", err)
	}
	if got := o.savedCfg.Load().Hardware.IdleCmd; len(got) != 2 || got[1] != "a,b" {
		t.Fatalf("saved IdleCmd = %q, want [iw a,b]", got)
	}
	if err := o.PutConfig(context.Background(),
		map[string]string{"hardware.idle_cmd": "iw"},
		map[string][]string{"hardware.idle_cmd": {"iw"}}, nil); err == nil {
		t.Fatal("PutConfig with a path in both maps = nil error, want one")
	}
}

// TestPutConfigRemovals checks a removal lands after the updates, so one
// call can add a map entry and drop another, and an unknown entry is refused.
func TestPutConfigRemovals(t *testing.T) {
	root := t.TempDir()
	configPath := filepath.Join(root, "config.toml")
	cfg := fullTestConfig(root)
	cfg.Hardware.Devices = map[string]string{"mcu-a": "/dev/ttyACM0"}
	cfg.Hardware.HandshakeTimeout = time.Second
	if err := config.Save(configPath, cfg); err != nil {
		t.Fatalf("seed config: %v", err)
	}
	o := newOrch(cfg, configPath, Adapters{Deployer: &recordingDeployer{}, Linker: &recordingLinker{}}, testCoordinator(t, cfg), slog.New(slog.DiscardHandler))

	if err := o.PutConfig(context.Background(), map[string]string{"hardware.devices.mcu-b": "/dev/ttyACM1"}, nil, []string{"hardware.devices.mcu-a"}); err != nil {
		t.Fatalf("PutConfig: %v", err)
	}
	if got := o.savedCfg.Load().Hardware.Devices; len(got) != 1 || got["mcu-b"] != "/dev/ttyACM1" {
		t.Fatalf("saved Devices = %v, want only mcu-b", got)
	}
	if err := o.PutConfig(context.Background(), nil, nil, []string{"hardware.devices.missing"}); err == nil {
		t.Fatal("PutConfig removing an unknown entry = nil error, want one")
	}
}

// TestPutConfigNeverChangesLiveBehaviour checks nothing is hot-applied: an
// edit leaves the configuration the orchestrator runs with unchanged until a
// restart, here a fresh Orchestrator built from the saved file.
func TestPutConfigNeverChangesLiveBehaviour(t *testing.T) {
	root := t.TempDir()
	configPath := filepath.Join(root, "config.toml")
	cfg := fullTestConfig(root)
	if err := config.Save(configPath, cfg); err != nil {
		t.Fatalf("seed config: %v", err)
	}
	o := newOrch(cfg, configPath, Adapters{Deployer: &recordingDeployer{}, Linker: &recordingLinker{}}, testCoordinator(t, cfg), slog.New(slog.DiscardHandler))

	if err := o.PutConfig(context.Background(), map[string]string{"logging.level": "debug"}, nil, nil); err != nil {
		t.Fatalf("PutConfig: %v", err)
	}
	if got := o.cfg.Logging.Level; got != "info" {
		t.Fatalf("cfg.Logging.Level = %q after PutConfig, want unchanged %q -- nothing should be hot-applied", got, "info")
	}

	// A fresh Orchestrator over the saved file stands in for a restart.
	restarted, err := config.Load(configPath)
	if err != nil {
		t.Fatalf("Load(configPath) after PutConfig: %v", err)
	}
	o2 := newOrch(restarted, configPath, Adapters{Deployer: &recordingDeployer{}, Linker: &recordingLinker{}}, testCoordinator(t, restarted), slog.New(slog.DiscardHandler))
	if got := o2.cfg.Logging.Level; got != "debug" {
		t.Fatalf("cfg.Logging.Level after a restart = %q, want debug", got)
	}
}

// TestPutConfigInvalidUpdateIsRejected checks an update that would fail
// config.Validate is rejected before anything is written to disk or swapped
// live, and that the file on disk is untouched.
func TestPutConfigInvalidUpdateIsRejected(t *testing.T) {
	root := t.TempDir()
	configPath := filepath.Join(root, "config.toml")
	cfg := fullTestConfig(root)
	if err := config.Save(configPath, cfg); err != nil {
		t.Fatalf("seed config: %v", err)
	}
	before, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read seeded config: %v", err)
	}
	o := newOrch(cfg, configPath, Adapters{Deployer: &recordingDeployer{}, Linker: &recordingLinker{}}, testCoordinator(t, cfg), slog.New(slog.DiscardHandler))

	if err := o.PutConfig(context.Background(), map[string]string{"logging.level": "not-a-level"}, nil, nil); err == nil {
		t.Fatal("PutConfig with an invalid value = nil error, want one")
	}

	after, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read config after rejected PutConfig: %v", err)
	}
	if string(before) != string(after) {
		t.Fatal("PutConfig with an invalid update modified config.toml on disk")
	}
	got, err := o.GetConfig(context.Background())
	if err != nil {
		t.Fatalf("GetConfig: %v", err)
	}
	if got.Saved.Logging.Level != cfg.Logging.Level {
		t.Fatalf("GetConfig after a rejected PutConfig: Logging.Level = %q, want unchanged %q", got.Saved.Logging.Level, cfg.Logging.Level)
	}
}

// TestPutConfigSaveFailureWrapsErrConfigSaveFailed checks a genuine
// host-level fault persisting config.toml (here, a config directory that
// no longer exists) is reported through ErrConfigSaveFailed, distinct from
// a caller-mistake rejection (SetPath/Validate) -- so the api layer can
// tell them apart and report the right transport status code.
func TestPutConfigSaveFailureWrapsErrConfigSaveFailed(t *testing.T) {
	root := t.TempDir()
	configPath := filepath.Join(root, "config.toml")
	cfg := fullTestConfig(root)
	if err := config.Save(configPath, cfg); err != nil {
		t.Fatalf("seed config: %v", err)
	}
	o := newOrch(cfg, configPath, Adapters{Deployer: &recordingDeployer{}, Linker: &recordingLinker{}}, testCoordinator(t, cfg), slog.New(slog.DiscardHandler))

	// Remove the directory config.Save needs to create its temp file in, so
	// the edit itself is valid but persisting it fails at the I/O step.
	if err := os.RemoveAll(root); err != nil {
		t.Fatalf("remove config dir: %v", err)
	}

	err := o.PutConfig(context.Background(), map[string]string{"logging.level": "debug"}, nil, nil)
	if err == nil {
		t.Fatal("PutConfig with an unwritable config dir = nil error, want one")
	}
	if !errors.Is(err, ErrConfigSaveFailed) {
		t.Fatalf("PutConfig error = %v, want errors.Is(err, ErrConfigSaveFailed)", err)
	}
}

// TestPutConfigUnknownPathIsRejected checks a dotted path SetPath cannot
// resolve is reported as an error rather than silently ignored.
func TestPutConfigUnknownPathIsRejected(t *testing.T) {
	root := t.TempDir()
	configPath := filepath.Join(root, "config.toml")
	cfg := fullTestConfig(root)
	o := newOrch(cfg, configPath, Adapters{Deployer: &recordingDeployer{}, Linker: &recordingLinker{}}, testCoordinator(t, cfg), slog.New(slog.DiscardHandler))

	if err := o.PutConfig(context.Background(), map[string]string{"logging.nope": "x"}, nil, nil); err == nil {
		t.Fatal("PutConfig with an unknown path = nil error, want one")
	}
}

// TestPutConfigScenariosDirDoesNotReachLibrary checks a paths.scenarios_dir
// edit leaves the Library resolving scenarios under the boot root until a
// restart.
func TestPutConfigScenariosDirDoesNotReachLibrary(t *testing.T) {
	root := t.TempDir()
	configPath := filepath.Join(root, "config.toml")
	cfg := fullTestConfig(root)
	if err := config.Save(configPath, cfg); err != nil {
		t.Fatalf("seed config: %v", err)
	}
	coord := testCoordinator(t, cfg)
	o := newOrch(cfg, configPath, Adapters{Deployer: &recordingDeployer{}, Linker: &recordingLinker{}}, coord, slog.New(slog.DiscardHandler))
	lib := newTestLibrary(t, cfg, o, coord)

	writeScenario(t, root, "demo", "signals: []\nnodes: []\n")
	newRoot := t.TempDir()
	if err := o.PutConfig(context.Background(), map[string]string{"paths.scenarios_dir": newRoot}, nil, nil); err != nil {
		t.Fatalf("PutConfig: %v", err)
	}

	// The scenario written under the boot root must still resolve: Library
	// has not moved to newRoot.
	if _, _, err := lib.GetScenario(context.Background(), "demo"); err != nil {
		t.Fatalf("GetScenario(demo) after PutConfig(paths.scenarios_dir): %v -- Library should still see the boot scenarios_dir", err)
	}
	if got := o.cfg.Paths.ScenariosDir; got != root {
		t.Fatalf("cfg.Paths.ScenariosDir after PutConfig = %q, want unchanged %q", got, root)
	}
}

// TestListDockerResources checks a resource names its scenario and node only
// when this home owns it, since another home may have a scenario of the same
// id, and a failure is surfaced rather than presented as an empty host.
func TestListDockerResources(t *testing.T) {
	dep := &recordingDeployer{}
	o := newTestOrch(t, t.TempDir(), dep, &recordingLinker{})
	dep.inventory = docker.HostInventory{
		Containers: []docker.HostContainerInfo{{ID: "c1", Home: o.home, Scenario: "demo", Node: "plc1"}, {ID: "c2", Home: "other", Scenario: "demo", Node: "plc1"}},
		Networks:   []docker.HostNetworkInfo{{ID: "n1", Home: o.home, Scenario: "demo"}, {ID: "n2", Home: "other", Scenario: "demo"}},
	}
	want := docker.HostInventory{
		Containers: []docker.HostContainerInfo{{ID: "c1", Home: o.home, Scenario: "demo", Node: "plc1"}, {ID: "c2", Home: "other"}},
		Networks:   []docker.HostNetworkInfo{{ID: "n1", Home: o.home, Scenario: "demo"}, {ID: "n2", Home: "other"}},
	}
	if got, err := o.ListDockerResources(context.Background()); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("ListDockerResources = %+v, %v; want %+v", got, err, want)
	}
	dep.inventoryErr = errors.New("daemon unreachable")
	if _, err := o.ListDockerResources(context.Background()); err == nil {
		t.Fatal("expected an error when the inventory fails")
	}
}

// TestPruneDocker checks a prune passes its kind through and maps the
// result, keeping a partial result alongside the daemon's error.
func TestPruneDocker(t *testing.T) {
	root := t.TempDir()
	dep := &recordingDeployer{pruneResult: docker.PruneResult{Deleted: 3, SpaceReclaimedBytes: 4096}}
	o := newTestOrch(t, root, dep, &recordingLinker{})

	got, err := o.PruneDocker(context.Background(), DockerVolumes)
	if err != nil || got != (PruneResult{Deleted: 3, SpaceReclaimedBytes: 4096}) {
		t.Fatalf("PruneDocker = %+v, %v", got, err)
	}
	if _, err := o.PruneDocker(context.Background(), DockerBuildCache); err != nil {
		t.Fatalf("PruneDocker(build cache) = %v", err)
	}
	if !slices.Equal(dep.pruned, []docker.ResourceKind{docker.KindVolumes, docker.KindBuildCache}) {
		t.Fatalf("pruned = %v, want the volumes then the build cache", dep.pruned)
	}

	dep.pruneErr = errors.New("prune boom")
	if got, err := o.PruneDocker(context.Background(), DockerImages); err == nil || got.Deleted != 3 {
		t.Fatalf("PruneDocker on error = %+v, %v; want the partial result and the error", got, err)
	}
}

// TestABuildSaysThatItWaitsForAnImagePrune checks that a build and a deploy
// begun during a prune of the images say so, and go on when it ends.
func TestABuildSaysThatItWaitsForAnImagePrune(t *testing.T) {
	for _, name := range []string{"build", "deploy"} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			writeScenario(t, root, "demo", "nodes:\n  - {name: r1, runtime: network, image: {packages: {apt: [tcpdump]}}, interfaces: [{name: eth1}]}\n")
			o := newTestOrch(t, root, &recordingDeployer{}, &recordingLinker{})
			if !o.images.TryAcquire(allImages) {
				t.Fatal("something holds the images")
			}
			var progress Progress
			var err error
			if name == "build" {
				progress, err = o.Build(context.Background(), "demo")
			} else {
				progress, err = o.Deploy(context.Background(), "demo", revisionFor(o, "demo"), false)
			}
			if err != nil {
				t.Fatalf("%s = %v", name, err)
			}
			said := false
			for timeout := time.After(2 * time.Second); !said; {
				select {
				case e := <-progress.Events:
					said = e.Message == "waiting for the clean-up of the images to end"
				case <-timeout:
					t.Fatal("no word of the wait while the prune goes on")
				}
			}
			o.images.Release(allImages)
			for range progress.Events {
			}
			if name == "deploy" {
				destroyed, err := o.Destroy(context.Background(), "demo")
				if err != nil {
					t.Fatalf("Destroy = %v", err)
				}
				for range destroyed.Events {
				}
			}
		})
	}
}

// TestPruneDockerSparesTheImagesOfADeploy checks an image prune is refused
// while a scenario is built or deployed, since an image it has built has no
// container yet; the other kinds go on, and once it ended images go too.
func TestPruneDockerSparesTheImagesOfADeploy(t *testing.T) {
	start := map[string]func(o *Orchestrator, id string) (Progress, error){
		"build": func(o *Orchestrator, id string) (Progress, error) {
			return o.Build(context.Background(), id)
		},
		"deploy": func(o *Orchestrator, id string) (Progress, error) {
			return o.Deploy(context.Background(), id, revisionFor(o, id), false)
		},
	}
	for name, begin := range start {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			writeScenario(t, root, "demo", "nodes:\n  - {name: r1, runtime: network, image: {packages: {apt: [tcpdump]}}, interfaces: [{name: eth1}]}\n")
			dep := &recordingDeployer{buildGate: make(chan struct{}), buildBegan: make(chan struct{}, 8)}
			o := newTestOrch(t, root, dep, &recordingLinker{})
			progress, err := begin(o, "demo")
			if err != nil {
				t.Fatalf("%s = %v", name, err)
			}
			select {
			case <-dep.buildBegan:
			case <-time.After(5 * time.Second):
				t.Fatal("no image was built")
			}
			if _, err := o.PruneDocker(context.Background(), DockerImages); !errors.Is(err, ErrDeployInProgress) {
				t.Errorf("image prune during a %s = %v, want ErrDeployInProgress", name, err)
			}
			if _, err := o.PruneDocker(context.Background(), DockerVolumes); err != nil {
				t.Errorf("volume prune during a %s = %v", name, err)
			}
			close(dep.buildGate)
			for range progress.Events {
			}
			deadline := time.Now().Add(5 * time.Second)
			for err = ErrDeployInProgress; errors.Is(err, ErrDeployInProgress) && time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
				_, err = o.PruneDocker(context.Background(), DockerImages)
			}
			if err != nil {
				t.Errorf("image prune after the %s = %v", name, err)
			}
			if name == "deploy" {
				destroyed, err := o.Destroy(context.Background(), "demo")
				if err != nil {
					t.Fatalf("Destroy = %v", err)
				}
				for range destroyed.Events {
				}
			}
		})
	}
}

// TestList checks List summarises every scenario under the root, sorted by id.
func TestList(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "bravo", "signals:\n  - id: s\n")
	writeScenario(t, root, "alpha", "name: Alpha\ndescription: The alpha scenario.\nicon: Gauge\nsignals:\n  - id: s\nnodes:\n  - {name: n, image: img}\n")
	o := newTestOrch(t, root, &recordingDeployer{}, &recordingLinker{})

	summaries, err := o.List(context.Background())
	if err != nil {
		t.Fatalf("List() = %v", err)
	}
	if len(summaries) != 2 || summaries[0].ID != "alpha" || summaries[1].ID != "bravo" {
		t.Fatalf("List() = %+v, want alpha then bravo", summaries)
	}
	if types := summaries[0].NodeTypes; len(types) != 1 || types[0].Count != 1 {
		t.Fatalf("alpha summary counts wrong: %+v", summaries[0])
	}
	if summaries[0].Name != "Alpha" || summaries[0].Description != "The alpha scenario." || summaries[0].Icon != "Gauge" {
		t.Fatalf("alpha summary metadata wrong: %+v", summaries[0])
	}
	if summaries[1].Name != "" {
		t.Fatalf("bravo summary should have empty Name when omitted, got %+v", summaries[1])
	}
}

// TestListKeepsAScenarioThatDoesNotLoad checks a scenario that cannot be
// read, a missing type file included, is listed with the reason, hides no
// other one, and still carries the revision its deletion needs, while a
// directory whose name is no id has no row.
func TestListKeepsAScenarioThatDoesNotLoad(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "Bad Name", "nodes: []\n")
	writeScenario(t, root, "no-image", "nodes:\n  - {name: n}\n")
	writeScenario(t, root, "no-type", "nodes:\n  - {name: n, type: ghost}\n")
	writeScenario(t, root, "ok", "nodes:\n  - {name: n, image: img}\n")
	o := newTestOrch(t, root, &recordingDeployer{}, &recordingLinker{})
	list, err := o.List(t.Context())
	if err != nil || len(list) != 3 {
		t.Fatalf("List() = %+v, %v; want the three scenarios", list, err)
	}
	if s := list[0]; s.ID != "no-image" || !strings.Contains(s.LoadError, "requires an image") || s.Revision == "" || s.Phase != session.PhaseStopped {
		t.Errorf("invalid node = %+v, want the reason and a revision", s)
	}
	if s := list[1]; s.ID != "no-type" || s.LoadError == "" || s.Revision == "" {
		t.Errorf("missing type = %+v, want the reason and a revision", s)
	}
	if s := list[2]; s.LoadError != "" || len(s.NodeTypes) != 1 {
		t.Errorf("ok = %+v", s)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := o.List(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("List() cut short = %v, want context.Canceled", err)
	}
}

// traceHook is a log handler that calls fn with the message of every record,
// so a test can act at a known point of an operation.
type traceHook struct {
	slog.Handler
	fn func(msg string)
}

// Enabled accepts every level.
func (traceHook) Enabled(context.Context, slog.Level) bool { return true }

// Handle passes r's message to fn.
func (h traceHook) Handle(_ context.Context, r slog.Record) error {
	h.fn(r.Message)
	return nil
}

// TestListWhileAScenarioChanges checks a scenario deleted after the listing
// began has no row, one whose sources change during the read is read once
// more, and one that keeps changing is listed with the reason.
func TestListWhileAScenarioChanges(t *testing.T) {
	for _, tt := range []struct {
		name string
		// at is the trace message change runs at, for the first times of them.
		at        string
		times     int
		change    func(t *testing.T, dir string, n int)
		rows      int
		loadError string
	}{
		{name: "deleted", at: "sources locked", times: 1, rows: 0, change: removeScenario},
		{name: "deleted during the read", at: "load scenario", times: 1, rows: 0, change: removeScenario},
		{name: "changed once", at: "load scenario", times: 1, rows: 1, change: addSourceFile},
		{name: "always changing", at: "load scenario", times: 2, rows: 1, change: addSourceFile, loadError: "changed while it was being read"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeScenario(t, root, "demo", "name: Demo\n")
			o := newTestOrch(t, root, &recordingDeployer{}, &recordingLinker{})
			seen := 0
			ctx := logging.IntoContext(t.Context(), slog.New(traceHook{slog.DiscardHandler, func(msg string) {
				if msg == tt.at && seen < tt.times {
					seen++
					tt.change(t, filepath.Join(root, "demo"), seen)
				}
			}}))
			list, err := o.List(ctx)
			if err != nil || len(list) != tt.rows || seen != tt.times {
				t.Fatalf("List() = %+v, %v after %d changes; want %d rows after %d", list, err, seen, tt.rows, tt.times)
			}
			if tt.rows == 0 {
				return
			}
			if s := list[0]; !strings.Contains(s.LoadError, tt.loadError) || (tt.loadError == "") != (s.Name == "Demo" && s.LoadError == "" && s.Revision != "") {
				t.Errorf("summary = %+v, want load error %q", s, tt.loadError)
			}
		})
	}
}

// removeScenario deletes the scenario at dir.
func removeScenario(t *testing.T, dir string, _ int) {
	t.Helper()
	if err := os.RemoveAll(dir); err != nil {
		t.Error(err)
	}
}

// addSourceFile adds the n-th new file to the sources of the scenario at dir.
func addSourceFile(t *testing.T, dir string, n int) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "src", fmt.Sprintf("new-%d", n)), nil, 0o600); err != nil {
		t.Error(err)
	}
}

// TestListCarriesPhaseAndUpdatedAt checks each listed scenario carries the
// phase Status reports for its session, "stopped" when it has none, and the
// modification time of its newest source file.
func TestListCarriesPhaseAndUpdatedAt(t *testing.T) {
	root := t.TempDir()
	for _, id := range []string{"idle", "live"} {
		writeScenario(t, root, id, "signals:\n  - id: s\nnodes:\n  - {name: n, image: img}\n")
	}
	// Later than every file the fixture writes now, so it dates the scenario
	edited := time.Date(2099, 3, 4, 5, 6, 7, 0, time.UTC)
	extra := filepath.Join(root, "idle", "src", "files", "run.py")
	if err := os.MkdirAll(filepath.Dir(extra), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(extra, []byte("pass\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(extra, edited, edited); err != nil {
		t.Fatal(err)
	}
	o := newTestOrch(t, root, &recordingDeployer{}, &recordingLinker{})
	ctx := context.Background()
	if _, err := o.Deploy(ctx, "live", revisionFor(o, "live"), true); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	// The session writes under root until its teardown ends, so wait for it
	defer func() {
		if err := o.Shutdown(ctx); err != nil {
			t.Errorf("Shutdown() = %v", err)
		}
	}()

	deadline := time.After(2 * time.Second)
	for {
		summaries, err := o.List(ctx)
		if err != nil || len(summaries) != 2 {
			t.Fatalf("List() = %+v, %v", summaries, err)
		}
		idle, live := summaries[0], summaries[1]
		st, err := o.Status(ctx, "live")
		if err != nil {
			t.Fatalf("Status(live) = %v", err)
		}
		if idle.Phase != session.PhaseStopped || !idle.UpdatedAt.Equal(edited) {
			t.Fatalf("idle summary = phase %q updated %v, want stopped at %v", idle.Phase, idle.UpdatedAt, edited)
		}
		if live.UpdatedAt.IsZero() {
			t.Fatalf("live summary has no UpdatedAt: %+v", live)
		}
		if live.Phase == session.PhaseRunning && st.Phase == session.PhaseRunning {
			return
		}
		if live.Phase != session.PhaseStarting && live.Phase != session.PhaseRunning {
			t.Fatalf("live summary phase = %q, want starting or running", live.Phase)
		}
		select {
		case <-deadline:
			t.Fatal("the listing never reported the running phase")
		case <-time.After(time.Millisecond):
		}
	}
}

// TestListCarriesTheGitHubRemote checks a scenario linked to GitHub is listed
// with its base repository, while an unlinked one, and one whose binding
// cannot be read, are listed without one rather than failing the listing.
func TestListCarriesTheGitHubRemote(t *testing.T) {
	root := t.TempDir()
	for _, id := range []string{"linked", "local", "broken"} {
		writeScenario(t, root, id, "name: "+id+"\n")
	}
	repo := storage.NewRepository(root, "", "", nil)
	link := func(id string, remote storage.Remote) {
		instance, err := repo.EnsureInstance(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(root, id, ".heracles", "git"), 0o755); err != nil {
			t.Fatal(err)
		}
		b := storage.Binding{Instance: instance, Path: "scenarios/" + id, BaseBranch: "main", Remote: remote}
		if _, err := repo.WriteBinding(t.Context(), id, b); err != nil {
			t.Fatal(err)
		}
	}
	link("linked", storage.Remote{Provider: storage.RemoteProvider, Base: storage.RemoteRepository{ID: 7, Owner: "org", Name: "plant"}})
	link("local", storage.Remote{})
	if err := os.MkdirAll(filepath.Join(root, "broken", ".heracles", "git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "broken", ".heracles", "git", "binding.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	o := newTestOrch(t, root, &recordingDeployer{}, &recordingLinker{})

	summaries, err := o.List(context.Background())
	if err != nil {
		t.Fatalf("List() = %v", err)
	}
	got := map[string]storage.RemoteRepository{}
	for _, s := range summaries {
		got[s.ID] = s.GitHubRepository
	}
	want := map[string]storage.RemoteRepository{
		"linked": {ID: 7, Owner: "org", Name: "plant"},
		"local":  {},
		"broken": {},
	}
	if len(got) != len(want) {
		t.Fatalf("List() = %+v", summaries)
	}
	for id, w := range want {
		if got[id] != w {
			t.Errorf("%s remote = %+v, want %+v", id, got[id], w)
		}
	}
}

// TestBuild checks Build builds the scenario's node images and streams one
// progress event per image plus a final "build complete", without deploying
// anything or requiring the scenario to be running first.
func TestBuild(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", `
signals:
  - id: s
nodes:
  - name: plc
    runtime: plant
    plant: {script: p.py, step: 10ms}
    image: {packages: {pip: [numpy]}}
`)
	dep := &recordingDeployer{}
	o := newTestOrch(t, root, dep, &recordingLinker{})

	progress, err := o.Build(context.Background(), "demo")
	events := progress.Events
	if err != nil {
		t.Fatalf("Build() = %v", err)
	}
	var messages []string
	for e := range events {
		messages = append(messages, e.Message)
	}
	if len(messages) < 2 || messages[len(messages)-1] != "build complete" {
		t.Fatalf("events = %v, want at least one build step then \"build complete\"", messages)
	}
	if len(dep.builtTags()) == 0 {
		t.Fatal("Build() built nothing, want the runner image and the packages node's derived image")
	}
	// Build never deploys or registers a running session.
	if st, err := o.Status(context.Background(), "demo"); err != nil || st.Phase != session.PhaseStopped {
		t.Errorf("Status after Build = %+v, %v; want no phase (nothing deployed)", st, err)
	}
}

// TestBuildFailure checks a build failure surfaces as an EventError on the
// stream rather than a silent close.
func TestBuildFailure(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", `
signals:
  - id: s
nodes:
  - name: plc
    runtime: plant
    plant: {script: p.py, step: 10ms}
    image: {packages: {pip: [numpy]}}
`)
	dep := &recordingDeployer{buildErr: errors.New("build boom")}
	o := newTestOrch(t, root, dep, &recordingLinker{})

	progress, err := o.Build(context.Background(), "demo")
	stream := progress.Events
	if err != nil {
		t.Fatalf("Build() = %v", err)
	}
	var sawError bool
	for e := range stream {
		if e.Level == slog.LevelError {
			sawError = true
		}
	}
	if !sawError {
		t.Error("expected an error event on the stream")
	}
}

// TestBuildUnknownScenario checks Build reports the scenario-load error for an
// id that does not exist.
func TestBuildUnknownScenario(t *testing.T) {
	root := t.TempDir()
	o := newTestOrch(t, root, &recordingDeployer{}, &recordingLinker{})
	if _, err := o.Build(context.Background(), "ghost"); err == nil {
		t.Fatal("Build(ghost) = nil, want an error")
	}
}

// TestConditionLinkThroughOrchestrator checks a deploy wires a link's
// authored conditioning with the host's queue limit, ConditionLink reaches
// the running link, and a scenario that is not running is refused.
func TestConditionLinkThroughOrchestrator(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", `
signals:
    - id: s
nodes:
    - {name: rtu, image: img, interfaces: [{name: eth1}]}
    - {name: scada, image: img, interfaces: [{name: eth1}]}
links:
    - endpoints:
        - node: rtu
          iface: eth1
        - node: scada
          iface: eth1
      conditioning:
        a_to_b: {delay: 300ms}
`)
	lnk := &recordingLinker{}
	o := newTestOrch(t, root, &recordingDeployer{}, lnk)
	ctx := context.Background()
	if err := o.ConditionLink(ctx, "demo", "rtu", "eth1", schema.Conditioning{}, schema.Conditioning{}); !errors.Is(err, session.ErrNotRunning) {
		t.Fatalf("ConditionLink before deploy = %v, want session.ErrNotRunning", err)
	}
	if _, err := o.Deploy(ctx, "demo", revisionFor(o, "demo"), true); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	defer func() { _ = destroy(ctx, o) }()

	// The authored direction is wired
	deadline := time.After(2 * time.Second)
	created, _ := lnk.snapshot()
	for len(created) == 0 {
		select {
		case <-deadline:
			t.Fatal("link was never wired")
		case <-time.After(time.Millisecond):
		}
		created, _ = lnk.snapshot()
	}
	if e := created[0].A.Egress; e.Delay != 300*time.Millisecond || !created[0].B.Egress.IsZero() {
		t.Fatalf("wired egress = %+v / %+v, want 300ms, then clean", e, created[0].B.Egress)
	}

	// A change from scada's side reaches both ends
	if err := o.ConditionLink(ctx, "demo", "scada", "eth1", schema.Conditioning{LossPercent: 5}, schema.Conditioning{}); err != nil {
		t.Fatalf("ConditionLink() = %v", err)
	}
	lnk.mu.Lock()
	calls := append([]conditionCall(nil), lnk.conditioned...)
	lnk.mu.Unlock()
	if len(calls) != 2 || !calls[0].c.IsZero() || calls[1].c.LossPercent != 5 {
		t.Fatalf("SetConditioning calls = %+v, want rtu cleared then scada at 5%% loss", calls)
	}
}

// TestLogs checks Logs streams a running node's logs, and reports the right
// sentinel for an unknown node.
func TestLogs(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", `
signals:
  - id: s
nodes:
  - {name: plc1, image: img}
`)
	o := newTestOrch(t, root, &recordingDeployer{}, &recordingLinker{})
	if _, err := o.Deploy(context.Background(), "demo", revisionFor(o, "demo"), true); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	defer func() { _ = destroy(context.Background(), o) }()

	// Wait until the nodes are up (the manager is published), then read the logs.
	deadline := time.After(2 * time.Second)
	for {
		st, _ := o.Status(context.Background(), "demo")
		if st.Phase == session.PhaseRunning {
			break
		}
		select {
		case <-deadline:
			t.Fatal("scenario never reached running phase")
		case <-time.After(time.Millisecond):
		}
	}

	rc, err := o.Logs(context.Background(), "demo", "plc1", false, 0)
	if err != nil {
		t.Fatalf("Logs() = %v", err)
	}
	out, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(out) != "log id-"+demoContainer(o, "plc1") {
		t.Fatalf("Logs body = %q, want %q", out, "log id-"+demoContainer(o, "plc1"))
	}

	if _, err := o.Logs(context.Background(), "demo", "ghost", false, 0); !errors.Is(err, session.ErrNodeNotFound) {
		t.Errorf("Logs of an unknown node = %v, want session.ErrNodeNotFound", err)
	}
}

// TestNodeActions checks RestartNode and StopNode act on the right container,
// reject an unknown node, and report session.ErrNotRunning for a scenario that is not up.
// TestShell checks a running scenario's node opens a real interactive shell
// through the orchestrator: the resolved shell path reaches OpenShell,
// writes/resizes reach the session, and output produced by the session
// reaches the caller's Read. It also checks the not-deployed guard.
func TestShell(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", `
signals:
  - id: s
nodes:
  - {name: plc1, image: img}
`)
	dep := &recordingDeployer{}
	o := newTestOrch(t, root, dep, &recordingLinker{})

	if _, err := o.Shell(context.Background(), "demo", "plc1"); !errors.Is(err, session.ErrNotRunning) {
		t.Errorf("Shell before deploy = %v, want session.ErrNotRunning", err)
	}

	if _, err := o.Deploy(context.Background(), "demo", revisionFor(o, "demo"), true); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	defer func() { _ = destroy(context.Background(), o) }()
	waitOrchPhase(t, o, session.PhaseRunning)

	sess, err := o.Shell(context.Background(), "demo", "plc1")
	if err != nil {
		t.Fatalf("Shell() = %v", err)
	}
	defer func() { _ = sess.Close() }()

	if _, err := sess.Write([]byte("ls\n")); err != nil {
		t.Fatalf("Write() = %v", err)
	}
	if err := sess.Resize(context.Background(), 40, 120); err != nil {
		t.Fatalf("Resize() = %v", err)
	}

	dep.mu.Lock()
	if len(dep.shellArgv) != 1 || dep.shellArgv[0][0] != "/bin/bash" {
		t.Fatalf("shellArgv = %v, want the resolved shell as argv[0]", dep.shellArgv)
	}
	fake := dep.shellSessions[0]
	dep.mu.Unlock()

	if string(fake.writtenInput()) != "ls\n" {
		t.Fatalf("session received %q, want %q", fake.writtenInput(), "ls\n")
	}
	if len(fake.resizes) != 1 || fake.resizes[0].rows != 40 || fake.resizes[0].cols != 120 {
		t.Fatalf("resizes = %v, want one 40x120 resize", fake.resizes)
	}

	fake.push([]byte("output line\n"))
	buf := make([]byte, 64)
	n, err := sess.Read(buf)
	if err != nil {
		t.Fatalf("Read() = %v", err)
	}
	if string(buf[:n]) != "output line\n" {
		t.Fatalf("Read() = %q, want %q", buf[:n], "output line\n")
	}
}

// TestShellNoUsableShell checks a container with none of the candidate
// shells fails Shell with a clear error, not a session opened against a
// nonexistent binary.
func TestShellNoUsableShell(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", `
signals:
  - id: s
nodes:
  - {name: plc1, image: img}
`)
	dep := &recordingDeployer{noShell: true}
	o := newTestOrch(t, root, dep, &recordingLinker{})
	if _, err := o.Deploy(context.Background(), "demo", revisionFor(o, "demo"), true); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	defer func() { _ = destroy(context.Background(), o) }()
	waitOrchPhase(t, o, session.PhaseRunning)

	if _, err := o.Shell(context.Background(), "demo", "plc1"); err == nil {
		t.Fatal("Shell() = nil, want an error (no usable shell)")
	}
}

// TestDisplayNotAVMNode checks an ordinary node fails Display with session.ErrNotAVMNode, since it has no guest
// framebuffer to bridge.
func TestDisplayNotAVMNode(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", `
signals:
  - id: s
nodes:
  - {name: plc1, image: img}
`)
	dep := &recordingDeployer{}
	o := newTestOrch(t, root, dep, &recordingLinker{})
	if _, err := o.Deploy(context.Background(), "demo", revisionFor(o, "demo"), true); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	defer func() { _ = destroy(context.Background(), o) }()
	waitOrchPhase(t, o, session.PhaseRunning)

	if _, err := o.Display(context.Background(), "demo", "plc1"); !errors.Is(err, session.ErrNotAVMNode) {
		t.Fatalf("Display() = %v, want session.ErrNotAVMNode", err)
	}
}

// TestSnapshotNotAVMNode checks an ordinary node fails Snapshot/RestoreSnapshot with session.ErrNotAVMNode.
func TestSnapshotNotAVMNode(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", `
signals:
  - id: s
nodes:
  - {name: plc1, image: img}
`)
	dep := &recordingDeployer{}
	o := newTestOrch(t, root, dep, &recordingLinker{})
	if _, err := o.Deploy(context.Background(), "demo", revisionFor(o, "demo"), true); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	defer func() { _ = destroy(context.Background(), o) }()
	waitOrchPhase(t, o, session.PhaseRunning)

	if err := o.Snapshot(context.Background(), "demo", "plc1", "episode-1"); !errors.Is(err, session.ErrNotAVMNode) {
		t.Fatalf("Snapshot() = %v, want session.ErrNotAVMNode", err)
	}
	if err := o.RestoreSnapshot(context.Background(), "demo", "plc1", "episode-1"); !errors.Is(err, session.ErrNotAVMNode) {
		t.Fatalf("RestoreSnapshot() = %v, want session.ErrNotAVMNode", err)
	}
	if _, err := o.ListSnapshots(context.Background(), "demo", "plc1"); !errors.Is(err, session.ErrNotAVMNode) {
		t.Fatalf("ListSnapshots() = %v, want session.ErrNotAVMNode", err)
	}
}

func TestNodeActions(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", `
signals:
  - id: s
nodes:
  - {name: plc1, image: img}
`)
	dep := &recordingDeployer{}
	o := newTestOrch(t, root, dep, &recordingLinker{})

	// Not running yet: both actions report session.ErrNotRunning.
	if err := o.RestartNode(context.Background(), "demo", "plc1"); !errors.Is(err, session.ErrNotRunning) {
		t.Errorf("RestartNode before deploy = %v, want session.ErrNotRunning", err)
	}
	if err := o.StopNode(context.Background(), "demo", "plc1"); !errors.Is(err, session.ErrNotRunning) {
		t.Errorf("StopNode before deploy = %v, want session.ErrNotRunning", err)
	}

	if _, err := o.Deploy(context.Background(), "demo", revisionFor(o, "demo"), true); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	defer func() { _ = destroy(context.Background(), o) }()

	deadline := time.After(2 * time.Second)
	for {
		st, _ := o.Status(context.Background(), "demo")
		if st.Phase == session.PhaseRunning {
			break
		}
		select {
		case <-deadline:
			t.Fatal("scenario never reached running phase")
		case <-time.After(time.Millisecond):
		}
	}

	if err := o.RestartNode(context.Background(), "demo", "plc1"); err != nil {
		t.Fatalf("RestartNode() = %v", err)
	}
	if err := o.StopNode(context.Background(), "demo", "plc1"); err != nil {
		t.Fatalf("StopNode() = %v", err)
	}
	restarted, stopped := dep.nodeActions()
	if len(restarted) != 1 || restarted[0] != "id-"+demoContainer(o, "plc1") {
		t.Errorf("restarted = %v, want [plc1's container]", restarted)
	}
	if len(stopped) != 1 || stopped[0] != "id-"+demoContainer(o, "plc1") {
		t.Errorf("stopped = %v, want [plc1's container]", stopped)
	}

	// Unknown node is rejected.
	if err := o.RestartNode(context.Background(), "demo", "ghost"); !errors.Is(err, session.ErrNodeNotFound) {
		t.Errorf("RestartNode(ghost) = %v, want session.ErrNodeNotFound", err)
	}

	// Metrics report the node's sampled usage; unknown node rejected; not-running
	// scenario reports session.ErrNotRunning.
	m, err := o.Metrics(context.Background(), "demo", "plc1")
	if err != nil {
		t.Fatalf("Metrics() = %v", err)
	}
	if m.Node != "plc1" || m.CPUPercent != 12.5 || m.MemBytes != 4096 || m.UptimeSeconds != 42 {
		t.Errorf("metrics = %+v", m)
	}
	if _, err := o.Metrics(context.Background(), "demo", "ghost"); !errors.Is(err, session.ErrNodeNotFound) {
		t.Errorf("Metrics(ghost) = %v, want session.ErrNodeNotFound", err)
	}
	if _, err := o.Metrics(context.Background(), "absent", "plc1"); !errors.Is(err, session.ErrNotRunning) {
		t.Errorf("Metrics(absent) = %v, want session.ErrNotRunning", err)
	}
}

// waitPhase polls Status until the scenario reaches phase or the deadline
// passes.
func waitOrchPhase(t *testing.T, o *Orchestrator, phase session.Phase) {
	const id = "demo"
	t.Helper()
	deadline := time.After(2 * time.Second)
	for {
		st, _ := o.Status(context.Background(), id)
		if st.Phase == phase {
			return
		}
		select {
		case <-deadline:
			t.Fatalf("scenario %q never reached phase %q (last seen %q)", id, phase, st.Phase)
		case <-time.After(time.Millisecond):
		}
	}
}

// TestPauseResume checks Pause freezes every node's container while leaving
// the scenario deployed, and Resume thaws them, taking the scenario back to
// running, with no container stopped or restarted; it also checks the
// not-running/not-paused guard errors.
func TestPauseResume(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", `
signals:
  - id: s
nodes:
  - {name: plc1, image: img}
  - {name: sim1, image: img}
`)
	dep := &recordingDeployer{}
	o := newTestOrch(t, root, dep, &recordingLinker{})

	// Neither action applies before the scenario is deployed.
	if err := o.Pause(context.Background(), "demo"); !errors.Is(err, session.ErrNotRunning) {
		t.Errorf("Pause before deploy = %v, want session.ErrNotRunning", err)
	}
	if err := o.Resume(context.Background(), "demo"); !errors.Is(err, session.ErrNotRunning) {
		t.Errorf("Resume before deploy = %v, want session.ErrNotRunning", err)
	}

	if _, err := o.Deploy(context.Background(), "demo", revisionFor(o, "demo"), true); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	defer func() { _ = destroy(context.Background(), o) }()
	waitOrchPhase(t, o, session.PhaseRunning)

	// Resume rejects a scenario that is running, not paused.
	if err := o.Resume(context.Background(), "demo"); !errors.Is(err, session.ErrNotPaused) {
		t.Errorf("Resume while running = %v, want session.ErrNotPaused", err)
	}

	if err := o.Pause(context.Background(), "demo"); err != nil {
		t.Fatalf("Pause() = %v", err)
	}
	waitOrchPhase(t, o, session.PhasePaused)
	if paused, _ := dep.freezes(); len(paused) != 2 {
		t.Fatalf("paused after Pause = %v, want both node containers frozen", paused)
	}

	// Pause rejects a scenario that is already paused.
	if err := o.Pause(context.Background(), "demo"); !errors.Is(err, session.ErrNotRunning) {
		t.Errorf("Pause while paused = %v, want session.ErrNotRunning", err)
	}

	if err := o.Resume(context.Background(), "demo"); err != nil {
		t.Fatalf("Resume() = %v", err)
	}
	waitOrchPhase(t, o, session.PhaseRunning)
	if _, unpaused := dep.freezes(); len(unpaused) != 2 {
		t.Fatalf("unpaused after Resume = %v, want both node containers thawed", unpaused)
	}
	if restarted, stopped := dep.nodeActions(); len(restarted) != 0 || len(stopped) != 0 {
		t.Fatalf("restarted %v, stopped %v; want none", restarted, stopped)
	}
}

// TestPauseResumeFailure checks a container that fails to pause leaves
// the scenario phaseFailed rather than reporting a clean pause/resume, and
// that the error propagates to the caller.
func TestPauseResumeFailure(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", `
signals:
  - id: s
nodes:
  - {name: plc1, image: img}
`)
	dep := &recordingDeployer{}
	o := newTestOrch(t, root, dep, &recordingLinker{})
	if _, err := o.Deploy(context.Background(), "demo", revisionFor(o, "demo"), true); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	defer func() { _ = destroy(context.Background(), o) }()
	waitOrchPhase(t, o, session.PhaseRunning)

	dep.mu.Lock()
	dep.pauseErr = errors.New("daemon unreachable")
	dep.mu.Unlock()
	if err := o.Pause(context.Background(), "demo"); err == nil {
		t.Fatal("Pause() = nil, want an error")
	}
	waitOrchPhase(t, o, session.PhaseFailed)
}

// TestResumeFailure checks a Resume that fails to thaw a node's container
// drives the scenario to "failed", the symmetric branch to
// TestPauseResumeFailure, instead of leaving it stuck in "starting".
func TestResumeFailure(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", `
signals:
  - id: s
nodes:
  - {name: plc1, image: img}
`)
	dep := &recordingDeployer{}
	o := newTestOrch(t, root, dep, &recordingLinker{})
	if _, err := o.Deploy(context.Background(), "demo", revisionFor(o, "demo"), true); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	defer func() { _ = destroy(context.Background(), o) }()
	waitOrchPhase(t, o, session.PhaseRunning)

	if err := o.Pause(context.Background(), "demo"); err != nil {
		t.Fatalf("Pause() = %v", err)
	}
	waitOrchPhase(t, o, session.PhasePaused)

	dep.mu.Lock()
	dep.unpauseErr = errors.New("daemon unreachable")
	dep.mu.Unlock()
	if err := o.Resume(context.Background(), "demo"); err == nil {
		t.Fatal("Resume() = nil, want an error")
	}
	waitOrchPhase(t, o, session.PhaseFailed)
}

// TestRemoveNode checks a running scenario's node can be rebuilt in place
// through the orchestrator, and that it is rejected before the scenario is
// deployed.
func TestRemoveNode(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", `
signals:
    - id: s
nodes:
    - {name: plc1, image: img, interfaces: [{name: eth1, address: 10.0.0.1/24}]}
    - {name: sim1, image: img, interfaces: [{name: eth1, address: 10.0.0.2/24}]}
links:
    - endpoints:
        - node: plc1
          iface: eth1
        - node: sim1
          iface: eth1
`)
	dep := &recordingDeployer{}
	o := newTestOrch(t, root, dep, &recordingLinker{})

	if err := o.RemoveNode(context.Background(), "demo", "sim1"); !errors.Is(err, session.ErrNotRunning) {
		t.Errorf("RemoveNode before deploy = %v, want session.ErrNotRunning", err)
	}

	if _, err := o.Deploy(context.Background(), "demo", revisionFor(o, "demo"), true); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	defer func() { _ = destroy(context.Background(), o) }()
	waitOrchPhase(t, o, session.PhaseRunning)

	if err := o.RemoveNode(context.Background(), "demo", "sim1"); err != nil {
		t.Fatalf("RemoveNode() = %v", err)
	}
	_, removed := dep.snapshot()
	if len(removed) != 1 || removed[0] != "id-"+demoContainer(o, "sim1") {
		t.Fatalf("removed = %v, want [sim1's container]", removed)
	}
}

// TestEventsStreamsAndUnsubscribes checks Events hands out a running scenario's
// stream and that cancelling the caller's context unsubscribes (closing it).
func TestEventsStreamsAndUnsubscribes(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", `
signals:
  - id: s
`)
	o := newTestOrch(t, root, &recordingDeployer{}, &recordingLinker{})
	if _, err := o.Deploy(context.Background(), "demo", revisionFor(o, "demo"), true); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	defer func() { _ = destroy(context.Background(), o) }()

	ctx, cancel := context.WithCancel(context.Background())
	events, err := o.Events(ctx, "demo")
	if err != nil {
		t.Fatalf("Events() = %v", err)
	}

	// Cancelling the caller's context unsubscribes, which closes the channel.
	cancel()
	deadline := time.After(2 * time.Second)
	for {
		select {
		case _, ok := <-events:
			if !ok {
				return // channel closed after unsubscribe, as expected
			}
		case <-deadline:
			t.Fatal("Events channel did not close after context cancel")
		}
	}
}

// destroy stops scenario id and waits until its teardown stream ends.
func destroy(ctx context.Context, o *Orchestrator) error {
	const id = "demo"
	progress, err := o.Destroy(ctx, id)
	stream := progress.Events
	if err != nil {
		return err
	}
	for {
		if _, ok := <-stream; !ok {
			return nil
		}
	}
}

// TestAbandonedEventStreamsEnd checks a Deploy or Destroy stream whose
// caller went away closes instead of blocking on an unread event.
func TestAbandonedEventStreamsEnd(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", "nodes: []\n")
	o := newTestOrch(t, root, &recordingDeployer{}, &recordingLinker{})

	ctx, cancel := context.WithCancel(context.Background())
	progress, err := o.Deploy(ctx, "demo", revisionFor(o, "demo"), true)
	stream := progress.Events
	if err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	cancel()
	drainUntilClosed(t, stream)

	ctx, cancel = context.WithCancel(context.Background())
	progress, err = o.Destroy(ctx, "demo")
	stream = progress.Events
	if err != nil {
		t.Fatalf("Destroy: %v", err)
	}
	cancel()
	drainUntilClosed(t, stream)
	if err := o.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
}

// drainUntilClosed fails unless stream closes promptly, discarding events.
func drainUntilClosed(t *testing.T, stream <-chan events.Event) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case _, ok := <-stream:
			if !ok {
				return
			}
		case <-deadline:
			t.Fatal("the abandoned stream never closed")
		}
	}
}

// TestDeploymentConfigCarriesBuildArgs checks each framework image built from
// a context gets its own [deployment.build_args] table.
func TestDeploymentConfigCarriesBuildArgs(t *testing.T) {
	args := config.BuildArgs{
		FRR:     map[string]string{"FRR_VERSION": "frr"},
		OpenPLC: map[string]string{"UV_IMAGE": "uv"},
		Runner:  map[string]string{"R": "runner"},
		QEMU:    map[string]string{"Q": "qemu"},
	}
	o := &Orchestrator{cfg: &config.AppConfig{Deployment: config.Deployment{BuildArgs: args}}}
	framework := o.deploymentConfig().Framework
	for key, want := range map[deployment.FrameworkImageKey]map[string]string{
		deployment.FrameworkFRR:     args.FRR,
		deployment.FrameworkOpenPLC: args.OpenPLC,
		deployment.FrameworkRunner:  args.Runner,
		deployment.FrameworkQemu:    args.QEMU,
	} {
		if got := framework[key].BuildArgs; !reflect.DeepEqual(got, want) {
			t.Errorf("%s build args = %v, want %v", key, got, want)
		}
	}
}

// buildArgsOrchestrator is an orchestrator over a saved full configuration
// whose FRR image builds from a context with the given Dockerfile.
func buildArgsOrchestrator(t *testing.T, dockerfile string) (*Orchestrator, string) {
	t.Helper()
	root := t.TempDir()
	configPath := filepath.Join(root, "config.toml")
	cfg := fullTestConfig(root)
	cfg.Deployment.FRRContext = filepath.Join(root, "frr")
	if err := os.MkdirAll(cfg.Deployment.FRRContext, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg.Deployment.FRRContext, "Dockerfile"), []byte(dockerfile), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := config.Save(configPath, cfg); err != nil {
		t.Fatalf("seed config: %v", err)
	}
	return newOrch(cfg, configPath, Adapters{Deployer: &recordingDeployer{}, Linker: &recordingLinker{}}, testCoordinator(t, cfg), slog.New(slog.DiscardHandler)), configPath
}

// frrBuildArgs returns the frr entry of the build arguments GetConfig reports.
func frrBuildArgs(t *testing.T, o *Orchestrator) FrameworkBuildArgs {
	t.Helper()
	view, err := o.GetConfig(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, img := range view.BuildArgs {
		if img.Image == "frr" {
			return img
		}
	}
	t.Fatalf("no frr build arguments in %+v", view.BuildArgs)
	return FrameworkBuildArgs{}
}

// TestBuildArgOverrideLifecycle checks GetConfig resolves an image's ARGs
// against its Dockerfile, PutConfig sets an override the Dockerfile declares
// and reports it as such, a removal clears it, and every built image is
// listed, an unreadable Dockerfile with its error.
func TestBuildArgOverrideLifecycle(t *testing.T) {
	o, configPath := buildArgsOrchestrator(t, "ARG FRR_VERSION=frr-1\nFROM scratch\n")
	view, err := o.GetConfig(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []BuildArg{{Name: "FRR_VERSION", Value: "frr-1", Default: "frr-1", HasDefault: true, Declared: true}}
	if got := frrBuildArgs(t, o); got.Err != nil || !reflect.DeepEqual(got.Args, want) {
		t.Fatalf("saved frr build args = %+v, want %+v", got, want)
	}
	images := map[string]bool{}
	for _, img := range view.BuildArgs {
		images[img.Image] = img.Image == "frr" || img.Err != nil
	}
	if len(images) != 4 || !images["frr"] || !images["qemu"] || !images["runner"] || !images["openplc"] {
		t.Fatalf("build args = %+v, want the four built images, the missing Dockerfiles with an error", view.BuildArgs)
	}

	if err := o.PutConfig(context.Background(), map[string]string{"deployment.build_args.frr.FRR_VERSION": "frr-2"}, nil, nil); err != nil {
		t.Fatalf("PutConfig(declared override): %v", err)
	}
	want[0].Value, want[0].Overridden = "frr-2", true
	if got := frrBuildArgs(t, o); !reflect.DeepEqual(got.Args, want) {
		t.Fatalf("frr build args after the override = %+v, want %+v", got.Args, want)
	}
	if onDisk, err := config.Load(configPath); err != nil || onDisk.Deployment.BuildArgs.FRR["FRR_VERSION"] != "frr-2" {
		t.Fatalf("config.toml after the override: %v, %v", onDisk, err)
	}

	if err := o.PutConfig(context.Background(), nil, nil, []string{"deployment.build_args.frr.FRR_VERSION"}); err != nil {
		t.Fatalf("PutConfig(removal): %v", err)
	}
	if got := frrBuildArgs(t, o); got.Args[0].Overridden || got.Args[0].Value != "frr-1" {
		t.Fatalf("frr build args after the removal = %+v, want the default back", got.Args)
	}
}

// TestPutConfigRefusesAnUndeclaredBuildArg checks an override naming no ARG
// of a readable Dockerfile is refused naming it, while one for an image whose
// Dockerfile cannot be read is left to the deploy, and an undeclared override
// saved earlier blocks no other edit.
func TestPutConfigRefusesAnUndeclaredBuildArg(t *testing.T) {
	o, _ := buildArgsOrchestrator(t, "ARG FRR_VERSION=frr-1\n")
	err := o.PutConfig(context.Background(), map[string]string{"deployment.build_args.frr.FRR_VERSON": "frr-2"}, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "deployment.build_args.frr") || !strings.Contains(err.Error(), "FRR_VERSON") {
		t.Fatalf("PutConfig(undeclared) = %v, want a refusal naming the table and the ARG", err)
	}
	if err := o.PutConfig(context.Background(), map[string]string{"deployment.build_args.qemu.ANY": "x"}, nil, nil); err != nil {
		t.Fatalf("PutConfig(unreadable Dockerfile) = %v, want it accepted", err)
	}
	// An undeclared override already saved does not block unrelated edits
	stale := *o.savedCfg.Load()
	stale.Deployment.BuildArgs.FRR = map[string]string{"OLD_ARG": "x"}
	o.savedCfg.Store(&stale)
	if err := o.PutConfig(context.Background(), map[string]string{"logging.level": "debug"}, nil, nil); err != nil {
		t.Fatalf("PutConfig(unrelated edit beside a stale override) = %v, want it accepted", err)
	}
}

// TestListNamesALinkInTheSources checks a scenario whose src/ holds a link is
// listed with the reason and the revision a deletion needs.
func TestListNamesALinkInTheSources(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", "name: Demo\n")
	if err := os.Symlink("scenario.yaml", filepath.Join(root, "demo", "src", "link")); err != nil {
		t.Fatal(err)
	}
	list, err := newTestOrch(t, root, &recordingDeployer{}, &recordingLinker{}).List(t.Context())
	if err != nil || len(list) != 1 || list[0].Revision == "" || !strings.Contains(list[0].LoadError, `"src/link" is a link`) {
		t.Fatalf("List() = %+v, %v; want the link named and a revision", list, err)
	}
}
