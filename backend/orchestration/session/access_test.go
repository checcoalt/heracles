package session

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"heracles/backend/adapters/docker"
	"heracles/backend/domain/deployment"
	"heracles/backend/schema"

	cerrdefs "github.com/containerd/errdefs"
)

// qmpGuest is a QMP server answering on an exec session: the greeting, an
// empty success to qmp_capabilities, blocks to query-block, and humanReply
// to every monitor command, whose command lines it keeps.
type qmpGuest struct {
	humanReply string
	blocks     []any
	// hold, when set, keeps the answers to the monitor commands until it closes.
	hold  <-chan struct{}
	mu    sync.Mutex
	lines []string
}

// serve answers rw until it closes.
func (g *qmpGuest) serve(rw io.ReadWriter) {
	enc, dec := json.NewEncoder(rw), json.NewDecoder(rw)
	_ = enc.Encode(map[string]any{"QMP": map[string]any{}})
	for {
		var req struct {
			Execute   string `json:"execute"`
			Arguments struct {
				CommandLine string `json:"command-line"`
			} `json:"arguments"`
		}
		if err := dec.Decode(&req); err != nil {
			return
		}
		if req.Execute == "query-block" {
			_ = enc.Encode(map[string]any{"return": g.blocks})
			continue
		}
		if req.Execute != "human-monitor-command" {
			_ = enc.Encode(map[string]any{"return": map[string]any{}})
			continue
		}
		g.mu.Lock()
		g.lines = append(g.lines, req.Arguments.CommandLine)
		g.mu.Unlock()
		if g.hold != nil {
			<-g.hold
		}
		_ = enc.Encode(map[string]any{"return": g.humanReply})
	}
}

// commandLines returns the monitor command lines received so far.
func (g *qmpGuest) commandLines() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.lines)
}

// heldSnapshots is the query-block answer of a guest holding a snapshot of each
// name, one second apart.
func heldSnapshots(names ...string) []any {
	var held []any
	for i, name := range names {
		held = append(held, map[string]any{"name": name, "date-sec": 100 * (i + 1), "date-nsec": 0, "vm-state-size": 4096})
	}
	return []any{map[string]any{"inserted": map[string]any{"image": map[string]any{"snapshots": held}}}}
}

// guestSession is deployedSession with plc1 a vm that has a graphical display.
func guestSession(t *testing.T, dep *recordingDeployer) *Session {
	t.Helper()
	s, _ := deployedSession(t, dep, &recordingLinker{})
	s.cfg.Scenario.Nodes[0].Runtime = schema.RuntimeVM
	s.cfg.Scenario.Nodes[0].VM = &schema.VMSource{Display: schema.VMDisplayGraphical}
	return s
}

// TestSnapshotAndRestore checks a checkpoint is saved and loaded through QMP's
// savevm and loadvm, that a name QEMU would misread is refused before any bridge
// opens, that QEMU's complaint fails the call, and what each call answers on a
// node that has no guest or does not run.
func TestSnapshotAndRestore(t *testing.T) {
	snapshot := func(s *Session) error { return s.Snapshot(t.Context(), "plc1", "cp1") }
	restore := func(s *Session) error { return s.RestoreSnapshot(t.Context(), "plc1", "cp1") }
	cases := []struct {
		name     string
		dep      recordingDeployer
		reply    string
		notVM    bool
		call     func(*Session) error
		wantLine string
		wantErr  error
	}{
		{name: "snapshot", call: snapshot, wantLine: "savevm cp1"},
		{name: "restore", call: restore, wantLine: "loadvm cp1"},
		{name: "QEMU refuses", reply: "Error: no block device", call: snapshot, wantLine: "savevm cp1", wantErr: errors.New("")},
		{name: "unknown snapshot", call: func(s *Session) error { return s.RestoreSnapshot(t.Context(), "plc1", "cp2") }, wantErr: ErrSnapshotNotFound},
		{name: "invalid name", call: func(s *Session) error { return s.Snapshot(t.Context(), "plc1", "two words") }, wantErr: ErrInvalidSnapshotName},
		{name: "not a vm", notVM: true, call: snapshot, wantErr: ErrNotAVMNode},
		{name: "unknown node", call: func(s *Session) error { return s.Snapshot(t.Context(), "ghost", "cp1") }, wantErr: ErrNodeNotFound},
		{name: "stopped or paused vm", dep: recordingDeployer{openShellErr: cerrdefs.ErrConflict}, call: snapshot, wantErr: ErrNodeNotRunning},
	}
	for i := range cases {
		tc := &cases[i]
		t.Run(tc.name, func(t *testing.T) {
			guest := &qmpGuest{humanReply: tc.reply, blocks: heldSnapshots("cp1")}
			dep := &tc.dep
			dep.guest = guest.serve
			s := guestSession(t, dep)
			if tc.notVM {
				s, _ = deployedSession(t, dep, &recordingLinker{})
			}

			err := tc.call(s)
			switch {
			case tc.wantErr == nil && err != nil:
				t.Fatalf("call = %v, want success", err)
			case tc.wantErr != nil && err == nil:
				t.Fatal("call = nil, want an error")
			case tc.wantErr != nil && tc.wantErr.Error() != "" && !errors.Is(err, tc.wantErr):
				t.Fatalf("call = %v, want %v", err, tc.wantErr)
			}
			if lines := strings.Join(guest.commandLines(), ";"); lines != tc.wantLine {
				t.Fatalf("monitor commands = %q, want %q", lines, tc.wantLine)
			}
			dep.mu.Lock()
			defer dep.mu.Unlock()
			if tc.wantLine != "" && (!slices.Equal(dep.shellUsers, []string{"qemu"}) || !slices.Equal(dep.shellTTY, []bool{false})) {
				t.Fatalf("QMP bridge users = %q, TTY %v, want [qemu] (the socket's owner), no TTY", dep.shellUsers, dep.shellTTY)
			}
			checkStreamsClosed(t, dep)
		})
	}
}

// checkStreamsClosed fails the test when an exec session of dep, whose lock the
// caller holds, is still open.
func checkStreamsClosed(t *testing.T, dep *recordingDeployer) {
	t.Helper()
	for _, sess := range dep.shellSessions {
		if !sess.isClosed() {
			t.Fatal("an exec stream was left open")
		}
	}
}

// TestFailedRestoreStopsTheNode checks a loadvm QEMU fails, which leaves the
// guest stopped inside a container that still runs, stops the node and says so.
func TestFailedRestoreStopsTheNode(t *testing.T) {
	guest := &qmpGuest{humanReply: "Error: bad device state", blocks: heldSnapshots("cp1")}
	dep := &recordingDeployer{guest: guest.serve}
	s := guestSession(t, dep)

	err := s.RestoreSnapshot(t.Context(), "plc1", "cp1")
	if err == nil || !strings.Contains(err.Error(), "bad device state") || !strings.Contains(err.Error(), "node is stopped") {
		t.Fatalf("RestoreSnapshot = %v, want QEMU's reason and the node stopped", err)
	}
	if st := statusOf(t, s); st.Nodes[0].State != string(docker.StatusExited) {
		t.Fatalf("node = %+v, want it stopped", st.Nodes[0])
	}

	dep.stopErr = errors.New("stop boom")
	s = guestSession(t, dep)
	if err := s.RestoreSnapshot(t.Context(), "plc1", "cp1"); !errors.Is(err, dep.stopErr) || strings.Contains(err.Error(), "node is stopped") {
		t.Fatalf("RestoreSnapshot = %v, want the failed stop, not a stopped node", err)
	}
}

// TestRestoreWithoutAnAnswerStopsTheNode checks a loadvm that outlives the call's
// limit also stops the node, whose guest may be stopped half way.
func TestRestoreWithoutAnAnswerStopsTheNode(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	guest := &qmpGuest{blocks: heldSnapshots("cp1"), hold: release}
	dep := &recordingDeployer{guest: guest.serve}
	s := guestSession(t, dep)
	s.cfg.VMSnapshotTimeout = 100 * time.Millisecond

	err := s.RestoreSnapshot(t.Context(), "plc1", "cp1")
	if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "node is stopped") {
		t.Fatalf("RestoreSnapshot = %v, want the call's limit and the node stopped", err)
	}
	if st := statusOf(t, s); st.Nodes[0].State != string(docker.StatusExited) {
		t.Fatalf("node = %+v, want it stopped", st.Nodes[0])
	}
}

// TestFailedRestoreBesideHardwareStopsTheNode checks the node is stopped also when a
// cable joins it to host hardware, which refuses its restart, and that the error then
// asks for a new deploy.
func TestFailedRestoreBesideHardwareStopsTheNode(t *testing.T) {
	guest := &qmpGuest{humanReply: "Error: bad device state", blocks: heldSnapshots("cp1")}
	dep := &recordingDeployer{guest: guest.serve}
	s := guestSession(t, dep)
	s.cfg.Scenario.Nodes[1].Hardware = &schema.HardwareSpec{Kind: schema.HardwareKindEthernet, Port: "uplink-a"}

	err := s.RestoreSnapshot(t.Context(), "plc1", "cp1")
	if err == nil || !strings.Contains(err.Error(), "node is stopped; deploy the scenario again") {
		t.Fatalf("RestoreSnapshot = %v, want the node stopped until a new deploy", err)
	}
	if st := statusOf(t, s); st.Nodes[0].State != string(docker.StatusExited) {
		t.Fatalf("node = %+v, want it stopped", st.Nodes[0])
	}
}

// TestListingEndsWithItsClient checks a listing, which changes nothing, does not go
// on without its client.
func TestListingEndsWithItsClient(t *testing.T) {
	s := guestSession(t, &recordingDeployer{})
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := s.ListSnapshots(ctx, "plc1"); !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrVMNotReady) {
		t.Fatalf("ListSnapshots = %v, want its client's deadline", err)
	}
	if took := time.Since(start); took > 500*time.Millisecond {
		t.Fatalf("ListSnapshots took %v past its client", took)
	}
}

// TestListSnapshots checks a vm node's snapshots come back newest first
// through QMP's query-block, with the stream closed afterwards, and that a
// node with no guest is ErrNotAVMNode.
func TestListSnapshots(t *testing.T) {
	guest := &qmpGuest{blocks: heldSnapshots("old", "new")}
	dep := &recordingDeployer{guest: guest.serve}
	s := guestSession(t, dep)

	got, err := s.ListSnapshots(t.Context(), "plc1")
	want := []SnapshotInfo{
		{Name: "new", Taken: time.Unix(200, 0).UTC(), SizeBytes: 4096},
		{Name: "old", Taken: time.Unix(100, 0).UTC(), SizeBytes: 4096},
	}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("ListSnapshots = %+v, %v, want %+v", got, err, want)
	}
	dep.mu.Lock()
	checkStreamsClosed(t, dep)
	dep.mu.Unlock()

	s, _ = deployedSession(t, &recordingDeployer{}, &recordingLinker{})
	if _, err := s.ListSnapshots(t.Context(), "plc1"); !errors.Is(err, ErrNotAVMNode) {
		t.Fatalf("ListSnapshots on a non-vm node = %v, want ErrNotAVMNode", err)
	}
}

// monitorOps are the calls that go through a vm's monitor.
var monitorOps = map[string]func(context.Context, *Session) error{
	"snapshot": func(ctx context.Context, s *Session) error { return s.Snapshot(ctx, "plc1", "cp1") },
	"restore":  func(ctx context.Context, s *Session) error { return s.RestoreSnapshot(ctx, "plc1", "cp1") },
	"list":     func(ctx context.Context, s *Session) error { _, err := s.ListSnapshots(ctx, "plc1"); return err },
}

// TestQMPWaitsForTheVMMonitor checks every QMP operation asks again until QEMU
// greets it, and answers ErrVMNotReady, quoting the last failure, once the wait
// ends on a monitor that is not up or that connects and stays silent, as behind
// another client; every stream is closed either way.
func TestQMPWaitsForTheVMMonitor(t *testing.T) {
	guest := &qmpGuest{blocks: heldSnapshots("cp1")}
	cases := []struct {
		name     string
		refusals int
		guest    func(io.ReadWriter)
		wantErr  error
		wantText string
	}{
		{"monitor up on the third attempt", 2, guest.serve, nil, ""},
		{"monitor never up", -1, nil, ErrVMNotReady, "No such file or directory"},
		{"monitor silent", 0, nil, ErrVMNotReady, "no QMP greeting"},
	}
	for _, tc := range cases {
		for name, op := range monitorOps {
			t.Run(tc.name+"/"+name, func(t *testing.T) {
				dep := &recordingDeployer{guest: tc.guest, refusals: tc.refusals}
				s := guestSession(t, dep)
				if tc.wantErr != nil {
					s.cfg.VMMonitorTimeout = 50 * time.Millisecond
				}
				err := op(t.Context(), s)
				if !errors.Is(err, tc.wantErr) || (tc.wantErr != nil && !strings.Contains(err.Error(), tc.wantText)) {
					t.Fatalf("%s = %v, want %v quoting %q", name, err, tc.wantErr, tc.wantText)
				}
				dep.mu.Lock()
				defer dep.mu.Unlock()
				if want := max(tc.refusals, 0) + 1; len(dep.shellSessions) < want {
					t.Fatalf("exec streams opened = %d, want at least %d", len(dep.shellSessions), want)
				}
				checkStreamsClosed(t, dep)
			})
		}
	}
}

// TestSnapshotGoesOnWithoutItsClient checks a savevm whose client left runs to its
// end, since QEMU cannot interrupt it, holding the scenario's other changes
// meanwhile, and that a client gone before its turn changes nothing.
func TestSnapshotGoesOnWithoutItsClient(t *testing.T) {
	release := make(chan struct{})
	dep := &recordingDeployer{guest: stuckGuest(release)}
	s := guestSession(t, dep)
	ctx, leave := context.WithCancel(t.Context())
	snapshot, stop := make(chan error, 1), make(chan error, 1)
	go func() { snapshot <- s.Snapshot(ctx, "plc1", "cp1") }()
	for bridged := false; !bridged; time.Sleep(time.Millisecond) {
		dep.mu.Lock()
		bridged = len(dep.shellSessions) == 1
		dep.mu.Unlock()
	}
	leave()
	go func() { stop <- s.StopNode(t.Context(), "plc1") }()

	time.Sleep(50 * time.Millisecond)
	select {
	case err := <-snapshot:
		t.Fatalf("the snapshot ended with its client: %v", err)
	case err := <-stop:
		t.Fatalf("the node was stopped during its snapshot: %v", err)
	default:
	}
	close(release)
	if err := <-snapshot; err != nil {
		t.Fatalf("Snapshot = %v, want it completed", err)
	}
	if err := <-stop; err != nil {
		t.Fatalf("StopNode = %v", err)
	}
	if err := s.Snapshot(ctx, "plc1", "cp2"); !errors.Is(err, context.Canceled) {
		t.Fatalf("Snapshot of a client that left = %v, want context.Canceled", err)
	}
}

// stuckGuest greets and accepts qmp_capabilities, then answers no command
// until release is closed.
func stuckGuest(release <-chan struct{}) func(io.ReadWriter) {
	return func(rw io.ReadWriter) {
		enc, dec := json.NewEncoder(rw), json.NewDecoder(rw)
		_ = enc.Encode(map[string]any{"QMP": map[string]any{}})
		for {
			var req struct {
				Execute string `json:"execute"`
			}
			if dec.Decode(&req) != nil {
				return
			}
			if req.Execute != "qmp_capabilities" {
				<-release
			}
			_ = enc.Encode(map[string]any{"return": ""})
		}
	}
}

// TestQMPCallIsBounded checks a QMP command QEMU never answers ends at the
// session's upper bound on one call, naming it, and closes the stream.
func TestQMPCallIsBounded(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	dep := &recordingDeployer{guest: stuckGuest(release)}
	s := guestSession(t, dep)
	s.cfg.VMSnapshotTimeout = 100 * time.Millisecond

	err := s.Snapshot(t.Context(), "plc1", "cp1")
	if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "did not answer within") {
		t.Fatalf("Snapshot = %v, want the call bound's deadline", err)
	}
	dep.mu.Lock()
	defer dep.mu.Unlock()
	if len(dep.shellSessions) != 1 || !dep.shellSessions[0].isClosed() {
		t.Fatalf("exec streams = %d, want one, closed", len(dep.shellSessions))
	}
}

// TestShellAndDisplay checks the command each interactive session runs: the
// console bridge or a shell for Shell, the VNC bridge for Display, and the
// refusals: a guest that serves nothing yet is ErrVMNotReady, never a shell beside
// it, and a node whose container is stopped, frozen or gone ErrNodeNotRunning.
func TestShellAndDisplay(t *testing.T) {
	shell := func(node string) func(*Session) (io.Closer, error) {
		return func(s *Session) (io.Closer, error) { return s.Shell(t.Context(), node) }
	}
	display := func(node string) func(*Session) (io.Closer, error) {
		return func(s *Session) (io.Closer, error) { return s.Display(t.Context(), node) }
	}
	anyError := errors.New("")
	cases := []struct {
		name     string
		vm       bool
		serial   bool
		dep      *recordingDeployer
		call     func(*Session) (io.Closer, error)
		wantArgv []string
		wantErr  error
	}{
		{name: "shell into a container", dep: &recordingDeployer{}, call: shell("plc1"), wantArgv: deployment.ShellCommand},
		{name: "shell onto a guest console", vm: true, dep: &recordingDeployer{}, call: shell("plc1"),
			wantArgv: []string{"socat", "-", "UNIX-CONNECT:/run/qemu-runner/console.sock"}},
		{name: "shell of a guest still booting", vm: true, dep: &recordingDeployer{unserved: true}, call: shell("plc1"), wantErr: ErrVMNotReady},
		{name: "shell of an unknown node", vm: true, dep: &recordingDeployer{}, call: shell("ghost"), wantErr: ErrNodeNotFound},
		{name: "shell refused", dep: &recordingDeployer{openShellErr: errors.New("exec boom")}, call: shell("plc1"), wantErr: anyError},
		{name: "shell of a stopped node", dep: &recordingDeployer{openShellErr: cerrdefs.ErrConflict}, call: shell("plc1"), wantErr: ErrNodeNotRunning},
		{name: "shell of a vanished container", dep: &recordingDeployer{openShellErr: cerrdefs.ErrNotFound}, call: shell("plc1"), wantErr: ErrNodeNotRunning},
		{name: "display of a guest", vm: true, dep: &recordingDeployer{}, call: display("plc1"),
			wantArgv: []string{"socat", "-", "TCP-CONNECT:127.0.0.1:5900"}},
		{name: "display of a guest still booting", vm: true, dep: &recordingDeployer{unserved: true}, call: display("plc1"), wantErr: ErrVMNotReady},
		{name: "display of a serial guest", vm: true, serial: true, dep: &recordingDeployer{}, call: display("plc1"), wantErr: ErrNoDisplay},
		{name: "display of a container", dep: &recordingDeployer{}, call: display("plc1"), wantErr: ErrNotAVMNode},
		{name: "display of an unknown node", vm: true, dep: &recordingDeployer{}, call: display("ghost"), wantErr: ErrNodeNotFound},
		{name: "display of a paused vm", vm: true, dep: &recordingDeployer{execErr: cerrdefs.ErrConflict}, call: display("plc1"), wantErr: ErrNodeNotRunning},
		{name: "display bridge refused", vm: true, dep: &recordingDeployer{openShellErr: errors.New("exec boom")}, call: display("plc1"), wantErr: anyError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := deployedSession(t, tc.dep, &recordingLinker{})
			if tc.vm {
				s = guestSession(t, tc.dep)
			}
			if tc.serial {
				s.cfg.Scenario.Nodes[0].VM.Display = ""
			}
			sess, err := tc.call(s)
			if tc.wantErr != nil {
				if err == nil || (tc.wantErr != anyError && !errors.Is(err, tc.wantErr)) { //nolint:errorlint // anyError is this table's own mark
					t.Fatalf("call = %v, want error %v", err, tc.wantErr)
				}
				if len(tc.dep.shellArgv) != 0 {
					t.Fatalf("sessions opened = %v, want none", tc.dep.shellArgv)
				}
				return
			}
			if err != nil {
				t.Fatalf("call = %v", err)
			}
			defer func() { _ = sess.Close() }()
			if got := tc.dep.shellArgv[len(tc.dep.shellArgv)-1]; !slices.Equal(got, tc.wantArgv) {
				t.Fatalf("argv = %v, want %v", got, tc.wantArgv)
			}
			// Only a real shell gets a TTY: a bridge must see EOF when closed
			if tty, wantTTY := tc.dep.shellTTY[len(tc.dep.shellTTY)-1], tc.wantArgv[0] != "socat"; tty != wantTTY {
				t.Fatalf("TTY = %v, want %v", tty, wantTTY)
			}
		})
	}
}

// TestConsoleTakesAnySize checks a terminal onto a guest's serial line may be
// resized, though the line has no size.
func TestConsoleTakesAnySize(t *testing.T) {
	s := guestSession(t, &recordingDeployer{})
	sess, err := s.Shell(t.Context(), "plc1")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sess.Close() }()
	if err := sess.Resize(t.Context(), 40, 120); err != nil {
		t.Fatalf("Resize = %v, want nothing done", err)
	}
}

// TestLogs checks a node's log comes from its container, and that daemon
// failures, a vanished container and unknown nodes are errors.
func TestLogs(t *testing.T) {
	dep := &recordingDeployer{}
	s := guestSession(t, dep)

	rc, err := s.Logs(t.Context(), "plc1", false, 10)
	if err != nil {
		t.Fatalf("Logs: %v", err)
	}
	if body, _ := io.ReadAll(rc); string(body) != "log of id-heracles-testhome-demo-plc1" {
		t.Fatalf("log = %q, want plc1's container log", body)
	}

	if _, err := s.Logs(t.Context(), "ghost", false, 0); !errors.Is(err, ErrNodeNotFound) {
		t.Fatalf("Logs(ghost) = %v, want ErrNodeNotFound", err)
	}
	dep.logsErr = errors.New("logs boom")
	if _, err := s.Logs(t.Context(), "plc1", false, 0); !errors.Is(err, dep.logsErr) || !strings.Contains(err.Error(), `node "plc1"`) {
		t.Fatalf("Logs = %v, want the daemon's error naming the node", err)
	}
	dep.logsErr = cerrdefs.ErrNotFound
	if _, err := s.Logs(t.Context(), "plc1", false, 0); !errors.Is(err, ErrNodeNotRunning) {
		t.Fatalf("Logs of a vanished container = %v, want ErrNodeNotRunning", err)
	}
	s.cfg.Scenario = &schema.Scenario{Topology: schema.Topology{Nodes: append(s.cfg.Scenario.Nodes, schema.Node{Name: "late"})}}
	if _, err := s.Logs(t.Context(), "late", false, 0); !errors.Is(err, ErrNodeNotRunning) {
		t.Fatalf("Logs of a node without a container = %v, want ErrNodeNotRunning", err)
	}
}

// TestAccessBeforeTheDeploy checks a session with no containers yet answers
// every node access with ErrNotRunning.
func TestAccessBeforeTheDeploy(t *testing.T) {
	s := newTestSession(oneSignalScenario(), t.TempDir(), &recordingDeployer{}, &recordingLinker{})
	if _, err := s.Logs(t.Context(), "n", false, 0); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("Logs = %v, want ErrNotRunning", err)
	}
	if err := s.Snapshot(t.Context(), "n", "cp"); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("Snapshot = %v, want ErrNotRunning", err)
	}
}
