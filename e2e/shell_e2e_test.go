//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/coder/websocket"

	heraclesv1 "heracles/proto/gen/heracles/v1"

	"heracles/e2e/harness"
)

// socketTimeout bounds the wait for one message of a node WebSocket.
const socketTimeout = 10 * time.Second

// dialNodeSocket opens a node WebSocket, closed at the end of the test.
func dialNodeSocket(t *testing.T, url string) *websocket.Conn {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), socketTimeout)
	defer cancel()
	conn, _, err := dialWS(ctx, url, nil)
	if err != nil {
		t.Fatalf("dial %s: %v", url, err)
	}
	t.Cleanup(func() { _ = conn.CloseNow() })
	return conn
}

// requireSocketRefusal fails t unless conn carries an error as a text message and
// then closes as a policy violation.
func requireSocketRefusal(t *testing.T, what string, conn *websocket.Conn) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), socketTimeout)
	defer cancel()
	typ, data, err := conn.Read(ctx)
	if err != nil || typ != websocket.MessageText || len(data) == 0 {
		t.Errorf("%s: first message = %v %q, %v; want the error as text", what, typ, data, err)
	}
	if _, _, err := conn.Read(ctx); websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
		t.Errorf("%s: end = %v, want a policy violation", what, err)
	}
}

// typeInShell sends text as if typed in conn's shell.
func typeInShell(t *testing.T, conn *websocket.Conn, text string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), socketTimeout)
	defer cancel()
	if err := conn.Write(ctx, websocket.MessageBinary, []byte(text)); err != nil {
		t.Fatalf("type %q: %v", text, err)
	}
}

// TestShellRunsACommandInADeployedNode checks what is typed runs in the node's
// container, in a terminal of the size asked for, and its output comes back until
// the session ends with the shell.
func TestShellRunsACommandInADeployedNode(t *testing.T) {
	srv := harness.Start(t)
	const id, node = "e2e-shell", boxNode
	createAndDeploy(t, srv, id)

	if out := runShellCommand(t, srv, id, node, "stty size; echo e2e-shell-$((40+2))"); !strings.Contains(out, "e2e-shell-42") || !strings.Contains(out, "33 101") {
		t.Errorf("shell output = %q, want the terminal's size 33 101 and the command's result e2e-shell-42", out)
	}
}

// TestShellEndsWithItsClient checks closing a shell's socket ends the shell and the
// program in its foreground, also when the scenario is paused at that moment, and
// leaves one started with nohup.
func TestShellEndsWithItsClient(t *testing.T) {
	srv := harness.Start(t)
	const id, node = "e2e-shell-hangup", boxNode
	createAndDeploy(t, srv, id)
	ctx := context.Background()
	processes := func() string { return runShellCommand(t, srv, id, node, "ps -o args") }
	awaitProcesses := func(what string, met func(ps string) bool) {
		t.Helper()
		ps := processes()
		for deadline := time.Now().Add(socketTimeout); !met(ps); ps = processes() {
			if time.Now().After(deadline) {
				t.Fatalf("%s: processes = %q", what, ps)
			}
		}
	}

	for i, paused := range []bool{false, true} {
		kept, ended := fmt.Sprintf("sleep 41%d", i), fmt.Sprintf("sleep 42%d", i)
		conn := dialNodeSocket(t, srv.ShellURL(id, node))
		typeInShell(t, conn, "nohup "+kept+" >/dev/null 2>&1 & "+ended+"\n")
		awaitProcesses("both started", func(ps string) bool { return strings.Contains(ps, kept) && strings.Contains(ps, ended) })
		if paused {
			if _, err := srv.Control.Pause(ctx, connect.NewRequest(&heraclesv1.PauseRequest{ScenarioId: id})); err != nil {
				t.Fatalf("Pause: %v", err)
			}
		}
		if err := conn.CloseNow(); err != nil {
			t.Fatalf("close the shell's socket: %v", err)
		}
		if paused {
			if _, err := srv.Control.Resume(ctx, connect.NewRequest(&heraclesv1.ResumeRequest{ScenarioId: id})); err != nil {
				t.Fatalf("Resume: %v", err)
			}
		}
		awaitProcesses("the foreground program ended", func(ps string) bool { return !strings.Contains(ps, ended) })
		if ps := processes(); !strings.Contains(ps, kept) || strings.Contains(ps, "kill -HUP") {
			t.Errorf("processes = %q, want the one under nohup and nothing of the closed shell", ps)
		}
	}
}

// awaitShellOutput reads conn's shell until its output holds want.
func awaitShellOutput(t *testing.T, conn *websocket.Conn, want string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), socketTimeout)
	defer cancel()
	var output strings.Builder
	for !strings.Contains(output.String(), want) {
		_, data, err := conn.Read(ctx)
		if err != nil {
			t.Fatalf("shell output = %q, then %v; want %q", output.String(), err, want)
		}
		output.Write(data)
	}
}

// TestShellsOfOneNodeAreIndependent checks two shells open on one node at the same time
// each keep their own state and output, and one goes on when the other is closed.
func TestShellsOfOneNodeAreIndependent(t *testing.T) {
	srv := harness.Start(t)
	const id, node = "e2e-shell-two", boxNode
	createAndDeploy(t, srv, id)

	first, second := dialNodeSocket(t, srv.ShellURL(id, node)), dialNodeSocket(t, srv.ShellURL(id, node))
	typeInShell(t, first, "who=first\n")
	typeInShell(t, second, "who=second\n")
	typeInShell(t, first, "echo i-am-$who\n")
	awaitShellOutput(t, first, "i-am-first")
	if err := first.CloseNow(); err != nil {
		t.Fatalf("close the first shell's socket: %v", err)
	}
	typeInShell(t, second, "echo i-am-$who\n")
	awaitShellOutput(t, second, "i-am-second")
}

// TestShellRefusals checks an unknown node and a stopped one answer with an error, not
// a hang.
func TestShellRefusals(t *testing.T) {
	srv := harness.Start(t)
	const id = "e2e-shell-error"
	createAndDeploy(t, srv, id)

	requireSocketRefusal(t, "unknown node", dialNodeSocket(t, srv.ShellURL(id, "no-such-node")))
	if _, err := srv.Control.StopNode(context.Background(), connect.NewRequest(&heraclesv1.StopNodeRequest{ScenarioId: id, Node: boxNode})); err != nil {
		t.Fatalf("StopNode: %v", err)
	}
	requireSocketRefusal(t, "stopped node", dialNodeSocket(t, srv.ShellURL(id, boxNode)))
}
