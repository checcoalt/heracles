package session

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"heracles/backend/domain/deployment/qmp"
	"heracles/backend/schema"
)

// qmpGuest is a QMP server answering on an exec session: the greeting, an
// empty success to qmp_capabilities, blocks to query-block, and humanReply
// to every monitor command, whose command lines it keeps.
type qmpGuest struct {
	humanReply string
	blocks     []any
	mu         sync.Mutex
	lines      []string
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
		_ = enc.Encode(map[string]any{"return": g.humanReply})
	}
}

// commandLines returns the monitor command lines received so far.
func (g *qmpGuest) commandLines() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.lines)
}

// guestSession is deployedSession with plc1 a vm.
func guestSession(t *testing.T, dep *recordingDeployer) *Session {
	t.Helper()
	s, _ := deployedSession(t, dep, &recordingLinker{})
	s.cfg.Scenario.Nodes[0].Runtime = schema.RuntimeVM
	return s
}

// TestSnapshotAndRestore checks a checkpoint is saved and loaded through
// QMP's savevm and loadvm, that QEMU's complaint fails the call, and that a
// node with no guest is ErrNotAVMNode.
func TestSnapshotAndRestore(t *testing.T) {
	cases := []struct {
		name     string
		reply    string
		notVM    bool
		call     func(*Session) error
		wantLine string
		wantErr  error
	}{
		{"snapshot", "", false, func(s *Session) error { return s.Snapshot(t.Context(), "plc1", "cp1") }, "savevm cp1", nil},
		{"restore", "", false, func(s *Session) error { return s.RestoreSnapshot(t.Context(), "plc1", "cp1") }, "loadvm cp1", nil},
		{"QEMU refuses", "Error: no block device", false, func(s *Session) error { return s.Snapshot(t.Context(), "plc1", "cp1") }, "savevm cp1", errors.New("")},
		{"not a vm", "", true, func(s *Session) error { return s.Snapshot(t.Context(), "plc1", "cp1") }, "", ErrNotAVMNode},
		{"unknown node", "", false, func(s *Session) error { return s.Snapshot(t.Context(), "ghost", "cp1") }, "", ErrNodeNotFound},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			guest := &qmpGuest{humanReply: tc.reply}
			dep := &recordingDeployer{guest: guest.serve}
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
			if tc.wantLine != "" && !slices.Equal(guest.commandLines(), []string{tc.wantLine}) {
				t.Fatalf("monitor commands = %v, want [%s]", guest.commandLines(), tc.wantLine)
			}
			dep.mu.Lock()
			defer dep.mu.Unlock()
			if tc.wantLine != "" && (!slices.Equal(dep.shellUsers, []string{"qemu"}) || !slices.Equal(dep.shellTTY, []bool{false})) {
				t.Fatalf("QMP bridge users = %q, TTY %v, want [qemu] (the socket's owner), no TTY", dep.shellUsers, dep.shellTTY)
			}
			for _, sess := range dep.shellSessions {
				if !sess.isClosed() {
					t.Fatal("an exec stream was left open")
				}
			}
		})
	}
}

// TestListSnapshots checks a vm node's snapshots come back newest first
// through QMP's query-block, with the stream closed afterwards, and that a
// node with no guest is ErrNotAVMNode.
func TestListSnapshots(t *testing.T) {
	snapshot := func(name string, sec int64) map[string]any {
		return map[string]any{"name": name, "date-sec": sec, "date-nsec": 0, "vm-state-size": 4096}
	}
	guest := &qmpGuest{blocks: []any{map[string]any{"inserted": map[string]any{"image": map[string]any{
		"snapshots": []any{snapshot("old", 100), snapshot("new", 200)},
	}}}}}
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
	for _, sess := range dep.shellSessions {
		if !sess.isClosed() {
			t.Error("an exec stream was left open")
		}
	}
	dep.mu.Unlock()

	s, _ = deployedSession(t, &recordingDeployer{}, &recordingLinker{})
	if _, err := s.ListSnapshots(t.Context(), "plc1"); !errors.Is(err, ErrNotAVMNode) {
		t.Fatalf("ListSnapshots on a non-vm node = %v, want ErrNotAVMNode", err)
	}
}

// TestSnapshotGivesUpWhenItsContextEnds checks a QMP exchange with a guest
// that never answers ends with the caller's context and closes the exec
// stream, instead of blocking forever.
func TestSnapshotGivesUpWhenItsContextEnds(t *testing.T) {
	ops := map[string]func(*Session, context.Context) error{
		"snapshot": func(s *Session, ctx context.Context) error { return s.Snapshot(ctx, "plc1", "cp1") },
		"restore":  func(s *Session, ctx context.Context) error { return s.RestoreSnapshot(ctx, "plc1", "cp1") },
		"list":     func(s *Session, ctx context.Context) error { _, err := s.ListSnapshots(ctx, "plc1"); return err },
	}
	for name, op := range ops {
		t.Run(name, func(t *testing.T) {
			dep := &recordingDeployer{}
			s := guestSession(t, dep)
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
			defer cancel()

			done := make(chan error, 1)
			go func() { done <- op(s, ctx) }()
			select {
			case err := <-done:
				if !errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("%s = %v, want the context's deadline", name, err)
				}
			case <-time.After(2 * time.Second):
				t.Fatalf("%s blocked past its context on a guest that never answers", name)
			}
			dep.mu.Lock()
			defer dep.mu.Unlock()
			if len(dep.shellSessions) != 1 || !dep.shellSessions[0].isClosed() {
				t.Fatalf("exec streams = %d, want one, closed", len(dep.shellSessions))
			}
		})
	}
}

// socatRefusal is the line socat prints when the QMP socket does not exist
// yet, before QEMU has created it.
const socatRefusal = `2026/12/15 10:00:00 socat[42] E connect(5, AF=1 "/run/qemu-runner/qmp.sock", 27): No such file or directory` + "\n"

// socatDenied is the line socat prints when the bridge may not reach the
// QMP socket: a permanent failure, not a vm still starting.
const socatDenied = `2026/12/16 00:13:46 socat[213] E connect(, AF=1 "/run/qemu-runner/qmp.sock", 27): Permission denied` + "\n"

// TestQMPFailsAtOnceOnAPermanentBridgeError checks a bridge refusal other
// than a missing or unlistened socket fails on the first attempt, quoting
// socat, instead of waiting for a monitor that is already up.
func TestQMPFailsAtOnceOnAPermanentBridgeError(t *testing.T) {
	cases := map[string]func(io.ReadWriter){
		"permission denied": func(rw io.ReadWriter) { _, _ = io.WriteString(rw, socatDenied) },
		"empty stream":      func(io.ReadWriter) {},
	}
	for name, guest := range cases {
		t.Run(name, func(t *testing.T) {
			dep := &recordingDeployer{guest: func(rw io.ReadWriter) {
				guest(rw)
				if c, ok := rw.(io.Closer); ok {
					_ = c.Close()
				}
			}}
			s := guestSession(t, dep)
			s.vmMonitorTimeout = time.Minute

			err := s.Snapshot(t.Context(), "plc1", "cp1")
			if !errors.Is(err, qmp.ErrNoGreeting) || errors.Is(err, ErrVMNotReady) {
				t.Fatalf("Snapshot = %v, want qmp.ErrNoGreeting, not ErrVMNotReady", err)
			}
			if name == "permission denied" && !strings.Contains(err.Error(), "Permission denied") {
				t.Fatalf("Snapshot = %v, want socat's message quoted", err)
			}
			dep.mu.Lock()
			defer dep.mu.Unlock()
			if len(dep.shellSessions) != 1 || !dep.shellSessions[0].isClosed() {
				t.Fatalf("exec streams = %d, want one, closed", len(dep.shellSessions))
			}
		})
	}
}

// bootingGuest answers the first refusals exec sessions as socat does while
// QEMU is still starting, and every later one with guest.
func bootingGuest(refusals int, guest *qmpGuest) func(io.ReadWriter) {
	var attempts atomic.Int32
	return func(rw io.ReadWriter) {
		if int(attempts.Add(1)) <= refusals {
			_, _ = io.WriteString(rw, socatRefusal)
			return
		}
		guest.serve(rw)
	}
}

// TestQMPWaitsForTheVMMonitor checks every QMP operation retries the bridge
// while socat reports no QMP socket, succeeds once QEMU answers, and gives
// up with ErrVMNotReady, quoting socat, when it never does; every stream is
// closed either way.
func TestQMPWaitsForTheVMMonitor(t *testing.T) {
	ops := map[string]func(*Session) error{
		"snapshot": func(s *Session) error { return s.Snapshot(t.Context(), "plc1", "cp1") },
		"restore":  func(s *Session) error { return s.RestoreSnapshot(t.Context(), "plc1", "cp1") },
		"list":     func(s *Session) error { _, err := s.ListSnapshots(t.Context(), "plc1"); return err },
	}
	cases := []struct {
		name       string
		refusals   int
		wantErr    error
		wantStream func(int) bool
	}{
		{"monitor up on the third attempt", 2, nil, func(n int) bool { return n == 3 }},
		{"monitor never up", 1 << 30, ErrVMNotReady, func(n int) bool { return n >= 2 }},
	}
	for _, tc := range cases {
		for name, op := range ops {
			t.Run(tc.name+"/"+name, func(t *testing.T) {
				dep := &recordingDeployer{guest: bootingGuest(tc.refusals, &qmpGuest{})}
				s := guestSession(t, dep)
				s.vmMonitorTimeout = 300 * time.Millisecond

				err := op(s)
				switch {
				case tc.wantErr == nil && err != nil:
					t.Fatalf("%s = %v, want success", name, err)
				case tc.wantErr != nil && (!errors.Is(err, tc.wantErr) || !errors.Is(err, qmp.ErrNoGreeting)):
					t.Fatalf("%s = %v, want %v over qmp.ErrNoGreeting", name, err, tc.wantErr)
				case tc.wantErr != nil && !strings.Contains(err.Error(), "No such file or directory"):
					t.Fatalf("%s = %v, want socat's message quoted", name, err)
				}
				dep.mu.Lock()
				defer dep.mu.Unlock()
				if !tc.wantStream(len(dep.shellSessions)) {
					t.Fatalf("exec streams opened = %d", len(dep.shellSessions))
				}
				for _, sess := range dep.shellSessions {
					if !sess.isClosed() {
						t.Fatal("an exec stream was left open")
					}
				}
			})
		}
	}
}

// TestQMPRetryEndsWithItsContext checks a caller's context that ends while
// the vm's monitor is still down ends the wait at once with the context's
// error, not ErrVMNotReady.
func TestQMPRetryEndsWithItsContext(t *testing.T) {
	dep := &recordingDeployer{guest: bootingGuest(1<<30, &qmpGuest{})}
	s := guestSession(t, dep)
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()

	start := time.Now()
	err := s.Snapshot(ctx, "plc1", "cp1")
	if !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrVMNotReady) {
		t.Fatalf("Snapshot = %v, want the context's deadline", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("Snapshot took %v past a 150ms context", elapsed)
	}
}

// TestQMPHeldMonitorFailsAfterTheGreetingWait checks a bridge that connects
// but never gets a greeting, as behind another monitor client, fails after
// the greeting wait with ErrVMMonitorBusy and closes its stream.
func TestQMPHeldMonitorFailsAfterTheGreetingWait(t *testing.T) {
	dep := &recordingDeployer{}
	s := guestSession(t, dep)
	s.qmpGreetingTimeout = 50 * time.Millisecond

	err := s.Snapshot(t.Context(), "plc1", "cp1")
	if !errors.Is(err, ErrVMMonitorBusy) {
		t.Fatalf("Snapshot = %v, want ErrVMMonitorBusy", err)
	}
	dep.mu.Lock()
	defer dep.mu.Unlock()
	if len(dep.shellSessions) != 1 || !dep.shellSessions[0].isClosed() {
		t.Fatalf("exec streams = %d, want one, closed", len(dep.shellSessions))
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
	s.qmpCallLimit = 100 * time.Millisecond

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

// TestQMPCallsTakeTurnsPerNode checks a second QMP call on a node waits for
// the first to finish before it opens a bridge, since QEMU serves one
// monitor client at a time, and gives up with its own context while
// waiting.
func TestQMPCallsTakeTurnsPerNode(t *testing.T) {
	release := make(chan struct{})
	dep := &recordingDeployer{guest: stuckGuest(release)}
	s := guestSession(t, dep)
	streams := func() int {
		dep.mu.Lock()
		defer dep.mu.Unlock()
		return len(dep.shellSessions)
	}

	first := make(chan error, 1)
	go func() { first <- s.Snapshot(t.Context(), "plc1", "cp1") }()
	deadline := time.Now().Add(2 * time.Second)
	for streams() == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}

	// A waiter whose context ends leaves without a bridge
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, err := s.ListSnapshots(ctx, "plc1"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("waiting ListSnapshots = %v, want its context's deadline", err)
	}

	second := make(chan error, 1)
	go func() { second <- s.RestoreSnapshot(t.Context(), "plc1", "cp1") }()
	time.Sleep(50 * time.Millisecond)
	if n := streams(); n != 1 {
		t.Fatalf("exec streams while the first call runs = %d, want 1", n)
	}
	close(release)
	for _, done := range []chan error{first, second} {
		if err := <-done; err != nil {
			t.Fatalf("call = %v, want success once released", err)
		}
	}
	if n := streams(); n != 2 {
		t.Fatalf("exec streams = %d, want 2, one per call in turn", n)
	}
}

// TestShellAndDisplay checks the command each interactive session runs: the
// console bridge or a shell for Shell, the VNC bridge for Display, and the
// errors when there is none.
func TestShellAndDisplay(t *testing.T) {
	cases := []struct {
		name     string
		vm       bool
		dep      *recordingDeployer
		call     func(*Session) (ShellSession, error)
		wantArgv []string
		wantErr  error
	}{
		{"shell into a container", false, &recordingDeployer{},
			func(s *Session) (ShellSession, error) { return s.Shell(t.Context(), "plc1") }, []string{"/bin/bash"}, nil},
		{"shell onto a guest console", true, &recordingDeployer{console: true},
			func(s *Session) (ShellSession, error) { return s.Shell(t.Context(), "plc1") },
			[]string{"socat", "-", "UNIX-CONNECT:/run/qemu-runner/console.sock"}, nil},
		{"shell beside a guest still booting", true, &recordingDeployer{},
			func(s *Session) (ShellSession, error) { return s.Shell(t.Context(), "plc1") }, []string{"/bin/bash"}, nil},
		{"no shell in the container", false, &recordingDeployer{noShell: true},
			func(s *Session) (ShellSession, error) { return s.Shell(t.Context(), "plc1") }, nil, errors.New("")},
		{"display of a guest", true, &recordingDeployer{},
			func(s *Session) (ShellSession, error) { return s.Display(t.Context(), "plc1") },
			[]string{"socat", "-", "TCP-CONNECT:127.0.0.1:5900"}, nil},
		{"display of a container", false, &recordingDeployer{},
			func(s *Session) (ShellSession, error) { return s.Display(t.Context(), "plc1") }, nil, ErrNotAVMNode},
		{"shell of an unknown node", true, &recordingDeployer{},
			func(s *Session) (ShellSession, error) { return s.Shell(t.Context(), "ghost") }, nil, ErrNodeNotFound},
		{"display of an unknown node", true, &recordingDeployer{},
			func(s *Session) (ShellSession, error) { return s.Display(t.Context(), "ghost") }, nil, ErrNodeNotFound},
		{"exec session refused", false, &recordingDeployer{openShellErr: errors.New("exec boom")},
			func(s *Session) (ShellSession, error) { return s.Shell(t.Context(), "plc1") }, nil, errors.New("")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := deployedSession(t, tc.dep, &recordingLinker{})
			if tc.vm {
				s = guestSession(t, tc.dep)
			}
			sess, err := tc.call(s)
			if tc.wantErr != nil {
				if err == nil || (tc.wantErr.Error() != "" && !errors.Is(err, tc.wantErr)) {
					t.Fatalf("call = %v, want error %v", err, tc.wantErr)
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

// TestLogs checks a node's log comes from its container, and that daemon
// failures and unknown nodes are errors.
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
