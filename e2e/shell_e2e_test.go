//go:build e2e

package e2e

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"heracles/e2e/harness"
)

// shellFrame is the shell WebSocket's JSON frame, as the wire carries it;
// the endpoint is outside the generated contract, so the suite keeps its own
// copy.
type shellFrame struct {
	Type   string `json:"type"`
	Data   string `json:"data,omitempty"`
	Rows   uint   `json:"rows,omitempty"`
	Cols   uint   `json:"cols,omitempty"`
	Detail string `json:"detail,omitempty"`
}

// shellFrameTimeout bounds the wait for one frame.
const shellFrameTimeout = 10 * time.Second

// readShellFrame reads and decodes one frame within shellFrameTimeout,
// failing t on an error.
func readShellFrame(t *testing.T, conn *websocket.Conn) shellFrame {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), shellFrameTimeout)
	defer cancel()
	_, data, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("read shell frame: %v", err)
	}
	var f shellFrame
	if err := json.Unmarshal(data, &f); err != nil {
		t.Fatalf("unmarshal shell frame %q: %v", data, err)
	}
	return f
}

// writeShellFrame encodes and writes one frame within shellFrameTimeout,
// failing t on an error.
func writeShellFrame(t *testing.T, conn *websocket.Conn, f shellFrame) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), shellFrameTimeout)
	defer cancel()
	data, err := json.Marshal(f)
	if err != nil {
		t.Fatalf("marshal shell frame: %v", err)
	}
	if err := conn.Write(ctx, websocket.MessageText, data); err != nil {
		t.Fatalf("write shell frame: %v", err)
	}
}

// TestShellRunsACommandInADeployedNode checks an input frame runs in the
// node's container and its output comes back in output frames, until the
// session ends with the shell.
func TestShellRunsACommandInADeployedNode(t *testing.T) {
	srv := harness.Start(t)
	const id, node = "e2e-shell", boxNode
	createAndDeploy(t, srv, id)

	if out := runShellCommand(t, srv, id, node, "echo e2e-shell-$((40+2))"); !strings.Contains(out, "e2e-shell-42") {
		t.Errorf("shell output = %q, want the command's result e2e-shell-42", out)
	}
}

// TestShellUnknownNodeReturnsErrorFrame checks an unknown node of a running
// scenario gets an error frame with a detail, not a close or a hang.
func TestShellUnknownNodeReturnsErrorFrame(t *testing.T) {
	srv := harness.Start(t)
	const id = "e2e-shell-error"
	createAndDeploy(t, srv, id)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, _, err := dialWS(ctx, srv.ShellURL(id, "no-such-node"), nil)
	if err != nil {
		t.Fatalf("dial shell websocket: %v", err)
	}
	defer func() { _ = conn.CloseNow() }()

	f := readShellFrame(t, conn)
	if f.Type != "error" {
		t.Errorf("shell frame for an unknown node: type = %q, want %q", f.Type, "error")
	}
	if f.Detail == "" {
		t.Error("shell error frame has no detail")
	}
}
