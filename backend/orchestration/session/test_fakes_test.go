package session

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"heracles/backend/adapters/docker"
	"heracles/backend/adapters/dot11"
	"heracles/backend/adapters/netlink"
	"heracles/backend/adapters/nftables"
	"heracles/backend/adapters/socketcan"
	"heracles/backend/domain/deployment"
	"heracles/backend/domain/medium"
	"heracles/backend/domain/medium/hardware"
	"heracles/backend/domain/medium/wifi"
	"heracles/backend/schema"
)

type recordingDeployer struct {
	mu        sync.Mutex
	deployed  []docker.ContainerSpec
	removed   []string
	restarted []string
	stopped   []string
	// frozen holds the containers paused now; onPause and onUnpause, when set, run
	// first and fail the call with what they return. lifecycle records pause,
	// unpause, stop, restart, copy and remove in order.
	frozen         map[string]bool
	onPause        func(ctx context.Context, id string) error
	onUnpause      func(ctx context.Context, id string) error
	lifecycle      []string
	built          []string
	removeErr      error
	stopErr        error
	restartErr     error
	buildErr       error
	deployErr      error
	logsErr        error
	statsErr       error
	inspectErr     error
	stats          docker.ContainerMetrics
	execCalls      int
	execReadyAfter int
	execFatal      bool
	// unserved makes the probe of a guest's socket find nothing behind it.
	unserved bool
	// copied is the tar stream CopyFrom returns; nil fails the copy.
	copied        []byte
	openShellErr  error
	execErr       error
	shellSessions []*fakeShellSession
	shellArgv     [][]string
	// shellUsers are the users the exec sessions were opened as, and
	// shellTTY whether each had a TTY (OpenShell) or not (OpenBridge).
	shellUsers []string
	shellTTY   []bool
	// guest, when set, answers the exec sessions opened, but for the first
	// refusals of them, or every one when it is negative, which fail with
	// errRefusal.
	guest      func(io.ReadWriter)
	refusals   int
	netnsEpoch map[string]int
	// exited is closed, and replaced, each time the container it is keyed by
	// stops; exitCode holds that stop's status for the Wait calls it wakes,
	// and down marks a container stopped since, which a Wait answers at once
	// as Docker's not-running condition does.
	exited   map[string]chan struct{}
	exitCode map[string]int
	down     map[string]bool
}

// errRefusal is socat's complaint when the QMP socket does not exist yet, before
// QEMU has created it.
var errRefusal = errors.New(`socat[42] E connect(5, AF=1 "/run/qemu-runner/qmp.sock", 27): No such file or directory`)

// fakeShellSession is an exec session that never answers unless a guest is
// attached to its other end; Close ends it.
type fakeShellSession struct {
	mu     sync.Mutex
	closed bool
	// guest is set when a guest reads the session's writes.
	guest bool
	// out carries what the guest writes, in carries what the session writes.
	outR *io.PipeReader
	outW *io.PipeWriter
	inR  *io.PipeReader
	inW  *io.PipeWriter
}

// newFakeShellSession returns an open session with no guest.
func newFakeShellSession() *fakeShellSession {
	outR, outW := io.Pipe()
	inR, inW := io.Pipe()
	return &fakeShellSession{outR: outR, outW: outW, inR: inR, inW: inW}
}

// Read reads what the guest wrote.
func (s *fakeShellSession) Read(p []byte) (int, error) { return s.outR.Read(p) }

// Write hands p to the guest, or discards it when there is none.
func (s *fakeShellSession) Write(p []byte) (int, error) {
	if !s.guest {
		return len(p), nil
	}
	return s.inW.Write(p)
}

// guestEnd is the guest's side of the session; closing it ends what the
// session reads, as an exec whose command exited.
func (s *fakeShellSession) guestEnd() io.ReadWriter {
	return struct {
		io.Reader
		io.Writer
		io.Closer
	}{s.inR, s.outW, s.outW}
}

// guestFails ends what the session reads with err, as a bridge that could not
// connect.
func (s *fakeShellSession) guestFails(err error) { _ = s.outW.CloseWithError(err) }

// Resize does nothing.
func (s *fakeShellSession) Resize(context.Context, uint, uint) error { return nil }

// Close ends both directions.
func (s *fakeShellSession) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	_ = s.inR.Close()
	return s.outW.Close()
}

// isClosed reports whether Close was called.
func (s *fakeShellSession) isClosed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

func (d *recordingDeployer) Build(_ context.Context, spec docker.BuildSpec) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.built = append(d.built, spec.Tag)
	return d.buildErr
}

func (d *recordingDeployer) EnsureImage(context.Context, string, bool) error { return nil }

func (d *recordingDeployer) ImageID(context.Context, string) (string, error) { return "", nil }

func (d *recordingDeployer) Deploy(_ context.Context, spec docker.ContainerSpec) (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.deployErr != nil {
		return "", d.deployErr
	}
	d.deployed = append(d.deployed, spec)
	// A container created under a name a removed one had is a new, running one
	delete(d.down, "id-"+spec.Name)
	return "id-" + spec.Name, nil
}

func (d *recordingDeployer) EnsureNetwork(context.Context, string, map[string]string) (string, string, error) {
	return "net-id", "172.30.0.0/16", nil
}

func (d *recordingDeployer) RemoveNetwork(context.Context, string) error { return nil }

func (d *recordingDeployer) Stop(_ context.Context, id string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.stopped = append(d.stopped, id)
	d.lifecycle = append(d.lifecycle, "stop "+id)
	if d.stopErr == nil {
		d.exitLocked(id, 0)
	}
	return d.stopErr
}

// Wait blocks until container id stops -- through Stop, Restart or exit --
// and returns that stop's status, or ctx's error once ctx is done.
func (d *recordingDeployer) Wait(ctx context.Context, id string) (int, error) {
	d.mu.Lock()
	if d.down[id] {
		defer d.mu.Unlock()
		return d.exitCode[id], nil
	}
	ch := d.exitedLocked(id)
	d.mu.Unlock()
	select {
	case <-ch:
		d.mu.Lock()
		defer d.mu.Unlock()
		return d.exitCode[id], nil
	case <-ctx.Done():
		return 0, context.Cause(ctx)
	}
}

// exit makes container id stop on its own with code, as a crashed process does.
func (d *recordingDeployer) exit(id string, code int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.exitLocked(id, code)
}

// exitLocked wakes every Wait on container id with code. The caller holds mu.
func (d *recordingDeployer) exitLocked(id string, code int) {
	if d.exitCode == nil {
		d.exitCode = make(map[string]int)
		d.down = make(map[string]bool)
	}
	d.exitCode[id] = code
	d.down[id] = true
	delete(d.frozen, id)
	close(d.exitedLocked(id))
	d.exited[id] = make(chan struct{})
}

// exitedLocked returns the channel closed at container id's next stop. The
// caller holds mu.
func (d *recordingDeployer) exitedLocked(id string) chan struct{} {
	if d.exited == nil {
		d.exited = make(map[string]chan struct{})
	}
	ch, ok := d.exited[id]
	if !ok {
		ch = make(chan struct{})
		d.exited[id] = ch
	}
	return ch
}

func (d *recordingDeployer) Restart(_ context.Context, id string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.restarted = append(d.restarted, id)
	d.lifecycle = append(d.lifecycle, "restart "+id)
	if d.restartErr != nil {
		return d.restartErr
	}
	d.exitLocked(id, 0)
	d.down[id] = false
	if d.netnsEpoch == nil {
		d.netnsEpoch = make(map[string]int)
	}
	d.netnsEpoch[id]++
	return nil
}

// Pause freezes container id, which keeps running, so no Wait wakes; one that is
// not running or frozen already is refused.
func (d *recordingDeployer) Pause(ctx context.Context, id string) error {
	if d.onPause != nil {
		if err := d.onPause(ctx, id); err != nil {
			return err
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.lifecycle = append(d.lifecycle, "pause "+id)
	if d.down[id] || d.frozen[id] {
		return fmt.Errorf("container %s is not running", id)
	}
	if d.frozen == nil {
		d.frozen = map[string]bool{}
	}
	d.frozen[id] = true
	return nil
}

// Unpause thaws container id, refusing one that is not frozen.
func (d *recordingDeployer) Unpause(ctx context.Context, id string) error {
	if d.onUnpause != nil {
		if err := d.onUnpause(ctx, id); err != nil {
			return err
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.lifecycle = append(d.lifecycle, "unpause "+id)
	if !d.frozen[id] {
		return fmt.Errorf("container %s is not paused", id)
	}
	delete(d.frozen, id)
	return nil
}

// frozenNodes returns the names of the nodes frozen now, sorted.
func (d *recordingDeployer) frozenNodes() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	var nodes []string
	for id := range d.frozen {
		nodes = append(nodes, strings.TrimPrefix(id, containerOf("")))
	}
	slices.Sort(nodes)
	return nodes
}

// Remove force-removes container id, waking its Waits.
func (d *recordingDeployer) Remove(_ context.Context, id string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.removed = append(d.removed, id)
	d.lifecycle = append(d.lifecycle, "remove "+id)
	if d.removeErr == nil {
		// A forced remove kills a running container first
		d.exitLocked(id, 137)
	}
	return d.removeErr
}

func (d *recordingDeployer) RemoveByLabels(context.Context, map[string]string) (int, error) {
	return 0, nil
}

// CopyFrom returns copied, or fails when it is nil.
func (d *recordingDeployer) CopyFrom(_ context.Context, id, _ string) (io.ReadCloser, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.lifecycle = append(d.lifecycle, "copy "+id)
	if d.copied == nil {
		return nil, errors.New("copy not supported by this fake")
	}
	return io.NopCloser(bytes.NewReader(d.copied)), nil
}

// Logs returns the container id's name as its log, or logsErr.
func (d *recordingDeployer) Logs(_ context.Context, id string, _ bool, _ int) (io.ReadCloser, error) {
	if d.logsErr != nil {
		return nil, d.logsErr
	}
	return io.NopCloser(strings.NewReader("log of " + id)), nil
}

// Stats returns stats, or statsErr.
func (d *recordingDeployer) Stats(context.Context, string) (docker.ContainerMetrics, error) {
	return d.stats, d.statsErr
}

func (d *recordingDeployer) Exec(_ context.Context, _ string, argv []string) (int, string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.execCalls++
	if d.execErr != nil {
		return 0, "", d.execErr
	}
	if argv[0] == "socat" && d.unserved {
		return 1, "", nil
	}
	if d.execFatal {
		return 2, "broken guest image", nil
	}
	if d.execReadyAfter > 0 && d.execCalls < d.execReadyAfter {
		return 1, "guest not ready", nil
	}
	return 0, "guest ready", nil
}

// Inspect reports a running container, an exited one once id is down, or
// inspectErr.
func (d *recordingDeployer) Inspect(_ context.Context, id string) (docker.ContainerState, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.inspectErr != nil {
		return docker.ContainerState{}, d.inspectErr
	}
	if d.down[id] {
		return docker.ContainerState{State: docker.StatusExited, ExitCode: d.exitCode[id]}, nil
	}
	// Real Docker gives a restarted container a fresh network namespace
	// without changing its container id, so the fake ties the path to a
	// per-id epoch (bumped by Restart) rather than to id alone -- otherwise
	// no fake test could ever tell an old namespace from the new one.
	netns := fmt.Sprintf("/proc/1/ns/net-%s-e%d", id, d.netnsEpoch[id])
	state := docker.StatusRunning
	if d.frozen[id] {
		state = docker.StatusPaused
	}
	return docker.ContainerState{State: state, Uptime: time.Minute, IP: "172.30.0.2", Image: "image of " + id, Netns: netns}, nil
}

func (d *recordingDeployer) OpenShell(_ context.Context, _ string, argv []string) (docker.ShellSession, error) {
	s, err := d.openSession("", argv, true)
	if err != nil {
		return nil, err
	}
	return s, nil
}

// OpenBridge opens a session without a TTY, answered like OpenShell's.
func (d *recordingDeployer) OpenBridge(_ context.Context, _, user string, argv []string) (io.ReadWriteCloser, error) {
	s, err := d.openSession(user, argv, false)
	if err != nil {
		return nil, err
	}
	return s, nil
}

// openSession records an exec session and attaches the guest, if any.
func (d *recordingDeployer) openSession(user string, argv []string, tty bool) (*fakeShellSession, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.openShellErr != nil {
		return nil, d.openShellErr
	}
	s := newFakeShellSession()
	d.shellSessions = append(d.shellSessions, s)
	d.shellArgv = append(d.shellArgv, argv)
	d.shellUsers = append(d.shellUsers, user)
	d.shellTTY = append(d.shellTTY, tty)
	if d.refusals != 0 {
		d.refusals--
		s.guestFails(errRefusal)
		return s, nil
	}
	if d.guest != nil {
		s.guest = true
		go d.guest(s.guestEnd())
	}
	return s, nil
}

func (d *recordingDeployer) HostInventory(context.Context) (docker.HostInventory, error) {
	return docker.HostInventory{}, nil
}

func (d *recordingDeployer) RemoveResource(context.Context, docker.ResourceKind, string) error {
	return nil
}

func (d *recordingDeployer) Prune(context.Context, docker.ResourceKind) (docker.PruneResult, error) {
	return docker.PruneResult{}, nil
}

func (d *recordingDeployer) snapshot() (deployed []docker.ContainerSpec, removed []string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]docker.ContainerSpec(nil), d.deployed...), append([]string(nil), d.removed...)
}

type recordingLinker struct {
	mu        sync.Mutex
	created   []netlink.LinkSpec
	removed   []netlink.LinkSpec
	createErr error
	// conditioned records SetConditioning calls; conditionErr fails them.
	conditioned  []conditionCall
	conditionErr error
	// onCreate, when set, runs at each Create.
	onCreate func()
	// plugged holds what stands at each interface: "cable" or "no cable". A
	// name already taken in its namespace is refused, as the kernel does.
	plugged map[netlink.IfaceRef]string
}

// conditionCall is one recorded SetConditioning call.
type conditionCall struct {
	nsPath, iface string
	c             schema.Conditioning
}

func (l *recordingLinker) Create(_ context.Context, spec netlink.LinkSpec, tapped func()) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.onCreate != nil {
		l.onCreate()
	}
	if l.createErr != nil {
		return l.createErr
	}
	if err := errors.Join(l.plug(spec.A.IfaceRef, "cable"), l.plug(spec.B.IfaceRef, "cable")); err != nil {
		return err
	}
	if tapped != nil {
		tapped()
	}
	l.created = append(l.created, spec)
	return nil
}

// plug takes ref for what, failing when it is taken. The caller holds mu.
func (l *recordingLinker) plug(ref netlink.IfaceRef, what string) error {
	if l.plugged[ref] != "" {
		return fmt.Errorf("%s already exists in %s", ref.Iface, ref.Netns)
	}
	if l.plugged == nil {
		l.plugged = map[netlink.IfaceRef]string{}
	}
	l.plugged[ref] = what
	return nil
}

// CreateUnplugged takes e's interface with no cable in it.
func (l *recordingLinker) CreateUnplugged(_ context.Context, e netlink.Endpoint) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.plug(e.IfaceRef, "no cable")
}

// RemoveInNetns frees ref.
func (l *recordingLinker) RemoveInNetns(_ context.Context, ref netlink.IfaceRef) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.plugged, ref)
	return nil
}

// interfaces returns what stands at each interface now, as "node:iface" to
// "cable" or "no cable", for the nodes mgr runs, in their namespaces of now.
func (l *recordingLinker) interfaces(t *testing.T, mgr *deployment.Manager, nodes []schema.Node) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, n := range nodes {
		netns, err := mgr.RunningNamespaces(t.Context(), []string{n.Name})
		if err != nil {
			t.Fatalf("RunningNamespaces: %v", err)
		}
		l.mu.Lock()
		for ref, what := range l.plugged {
			if ref.Netns == netns[n.Name] {
				out[n.Name+":"+ref.Iface] = what
			}
		}
		l.mu.Unlock()
	}
	return out
}

func (l *recordingLinker) Remove(_ context.Context, spec netlink.LinkSpec) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.removed = append(l.removed, spec)
	delete(l.plugged, spec.A.IfaceRef)
	delete(l.plugged, spec.B.IfaceRef)
	return nil
}

// SetConditioning records each conditioning change, failing with
// conditionErr when set.
func (l *recordingLinker) SetConditioning(_ context.Context, ref netlink.IfaceRef, c schema.Conditioning) error {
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

type fakeRadio struct {
	mu         sync.Mutex
	loaded     int
	unloaded   bool
	moved      []string
	startedAPs []string
	startedSta []string
	stopped    []string
	// onFind, when set, runs each time radios are looked for.
	onFind func()
}

func (f *fakeRadio) Load(_ context.Context, n int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.loaded = n
	return nil
}

func (f *fakeRadio) Unload(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.unloaded = true
	return nil
}

// FindRadios returns the two radios of the host.
func (f *fakeRadio) FindRadios(context.Context, []string) (map[string]dot11.Radio, error) {
	if f.onFind != nil {
		f.onFind()
	}
	return map[string]dot11.Radio{
		"02:00:00:00:00:00": {Phy: "phy0", MAC: "02:00:00:00:00:00"},
		"02:00:00:00:01:00": {Phy: "phy1", MAC: "02:00:00:00:01:00"},
	}, nil
}

func (f *fakeRadio) PlaceRadio(_ context.Context, radio dot11.Radio, _, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.moved = append(f.moved, radio.Phy)
	return nil
}

func (f *fakeRadio) AssignAddress(context.Context, netlink.AddressSpec) error { return nil }

// stop returns a daemon stop that records node.
func (f *fakeRadio) stop(node string) dot11.Stop {
	return func(context.Context) error {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.stopped = append(f.stopped, node)
		return nil
	}
}

func (f *fakeRadio) StartAP(_ context.Context, node, _, _ string, _ dot11.HostapdConfig) (dot11.Stop, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.startedAPs = append(f.startedAPs, node)
	return f.stop(node), nil
}

func (f *fakeRadio) StartStation(_ context.Context, node, _, _ string, _ dot11.StationConfig) (dot11.Stop, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.startedSta = append(f.startedSta, node)
	return f.stop(node), nil
}

func (f *fakeRadio) SetMonitor(context.Context, string, string, float64) error { return nil }
func (f *fakeRadio) SetMeshPoint(context.Context, string, string) error        { return nil }
func (f *fakeRadio) JoinMesh(context.Context, string, string, string, dot11.MeshConfig) (dot11.Stop, error) {
	return nil, nil
}

func (f *fakeRadio) snapshot() (loaded int, unloaded bool, moved, ap, sta, stopped []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.loaded, f.unloaded,
		append([]string(nil), f.moved...), append([]string(nil), f.startedAPs...),
		append([]string(nil), f.startedSta...), append([]string(nil), f.stopped...)
}

// fakeAttacher records its Attach call and reports its progress line, if
// any, before failing with err.
type fakeAttacher struct {
	err error
	// detachErr fails DetachNode, as a fault of the node detached.
	detachErr error
	progress  string
	called    bool
	netnses   map[string]string
}

func (f *fakeAttacher) Attach(_ context.Context, netnsByNode map[string]string, report func(string)) []medium.Fault {
	f.called = true
	f.netnses = netnsByNode
	if f.progress != "" {
		report(f.progress)
	}
	if f.err != nil {
		return []medium.Fault{{Err: f.err}}
	}
	return nil
}

// DetachNode fails with detachErr, if set.
func (f *fakeAttacher) DetachNode(_ context.Context, node string, _ map[string]string) []medium.Fault {
	if f.detachErr != nil {
		return []medium.Fault{{Nodes: []string{node}, Err: f.detachErr}}
	}
	return nil
}

// Teardown does nothing.
func (f *fakeAttacher) Teardown(context.Context) error { return nil }

// afterDeployer deploys like its embedded deployer once wait is closed.
type afterDeployer struct {
	*recordingDeployer
	wait chan struct{}
}

// Deploy waits for wait, then deploys.
func (d afterDeployer) Deploy(ctx context.Context, spec docker.ContainerSpec) (string, error) {
	<-d.wait
	return d.recordingDeployer.Deploy(ctx, spec)
}

// noWifi is a wifi medium with no radios.
func noWifi() *wifi.Manager {
	return wifi.NewManager(nil, nil, wifi.Plan{})
}

// fakeCanConn is a no-op socketcan.Conn: ReadFrame blocks until Close, just
// enough to let a Relay's forwarding goroutines start and stop cleanly.
type fakeCanConn struct{ done chan struct{} }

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

// recordingCanMedium records every vcan interface create/remove call a
// canbus.Manager under test issues, keyed the same way ethernet's
// recordingLinker records links -- so a session test can assert which
// node's namespace got rewired without depending on canbus's own internal
// test fakes (unexported, in a different package).
type recordingCanMedium struct {
	mu      sync.Mutex
	created []string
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

func (m *recordingCanMedium) OpenSocket(_ context.Context, _, _ string) (socketcan.Conn, error) {
	return newFakeCanConn(), nil
}

func (m *recordingCanMedium) snapshot() (created, removed []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.created...), append([]string(nil), m.removed...)
}

// newDeploymentManagerForTest returns a deployment manager that has
// deployed nodes and links onto dep as cfg says, their specs under specDir.
func newDeploymentManagerForTest(t *testing.T, cfg deployment.ManagerConfig, dep deployment.Deployer, nodes []schema.Node, links []schema.Link, specDir string) *deployment.Manager {
	t.Helper()
	cfg.Logging = deployment.LoggingConfig{Level: "info", Format: "text", IOSnapshotIntervalMs: 1000}
	mgr := deployment.NewManager(dep, "demo", cfg)
	if err := mgr.Deploy(context.Background(), nodes, links, nil, deployment.Layout{SpecDir: specDir, VMDir: "vm"}, func(string) {}); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	return mgr
}

// noHardware is a hardware medium with nothing to lend.
func noHardware() *hardware.Manager {
	return hardware.NewManager(nil, nil, nil, hardware.Plan{}, "")
}

// oneSignalScenario is a scenario with one signal and no nodes.
func oneSignalScenario() *schema.Scenario {
	return &schema.Scenario{
		Topology: schema.Topology{
			Signals: []schema.Signal{
				{ID: "s"},
			},
		},
	}
}

// waitPhase waits up to two seconds for s to reach phase want.
func waitPhase(t *testing.T, s *Session) {
	const want = "running"
	t.Helper()
	deadline := time.After(2 * time.Second)
	for {
		if s.Phase().String() == want {
			return
		}
		select {
		case <-deadline:
			t.Fatalf("phase never reached %q (now %q)", want, s.Phase())
		case <-time.After(time.Millisecond):
		}
	}
}

// vmNodeAndLink is a vm node named name and its link to a node "plc".
func vmNodeAndLink(name string) ([]schema.Node, []schema.Link) {
	nodes := []schema.Node{{
		Name:    name,
		Runtime: schema.RuntimeVM,
		VM: &schema.VMSource{
			Disk:      "box.qcow2",
			CPU:       1,
			MemoryMiB: 512,
			Firmware:  schema.FirmwareBIOS,
			NIC:       "e1000",
		},
		Interfaces: []schema.Interface{{Name: "eth1", Address: "10.10.0.5/24"}},
	}}
	links := []schema.Link{{
		A: schema.Endpoint{Node: name, Iface: "eth1"},
		B: schema.Endpoint{Node: "plc", Iface: "eth1"},
	}}
	return nodes, links
}

// testDeployment is the deployment configuration every test session uses.
func testDeployment() deployment.ManagerConfig {
	return deployment.ManagerConfig{
		Home: "testhome",
		Framework: map[deployment.FrameworkImageKey]deployment.FrameworkImage{
			deployment.FrameworkRunner:   {Ref: "heracles/node-runner:test", ContextDir: "runners/node-runner"},
			deployment.FrameworkQemu:     {Ref: "heracles/qemu-runner:test", ContextDir: "runners/qemu-runner"},
			deployment.FrameworkOpenPLC:  {Ref: "ghcr.io/autonomy-logic/openplc-runtime:test"},
			deployment.FrameworkHardware: {Ref: "alpine:test", Cmd: []string{"sleep", "infinity"}},
		},
		FailureLogLines:  20,
		DefaultPidsLimit: 512,

		Egress:                openBoundary{},
		NetworkAttachTimeout:  time.Second,
		NetworkAttachInterval: time.Millisecond,
		CleanupTimeout:        time.Minute,
	}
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
