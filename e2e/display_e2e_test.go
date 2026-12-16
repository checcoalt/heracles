//go:build e2e

package e2e

import (
	"context"
	"testing"
	"time"

	"github.com/coder/websocket"

	"heracles/e2e/harness"
)

// TestDisplayNonVMNodeIsRejected checks the display WebSocket closes with
// StatusPolicyViolation for a node that is not a vm, rather than hanging.
func TestDisplayNonVMNodeIsRejected(t *testing.T) {
	srv := harness.Start(t)
	const id = "e2e-display-non-vm"
	const nodeName = boxNode
	createAndDeploy(t, srv, id)

	dialCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, _, err := dialWS(dialCtx, srv.DisplayURL(id, nodeName), nil)
	if err != nil {
		t.Fatalf("dial display websocket: %v", err)
	}
	defer func() { _ = conn.CloseNow() }()

	readCtx, readCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer readCancel()
	_, _, readErr := conn.Read(readCtx)
	if readErr == nil {
		t.Fatal("display read for a non-vm node succeeded, want the connection closed")
	}
	if code := websocket.CloseStatus(readErr); code != websocket.StatusPolicyViolation {
		t.Errorf("display close status = %v, want %v (err: %v)", code, websocket.StatusPolicyViolation, readErr)
	}
}

// TestDisplayUnknownNodeIsRejected checks an unknown node of a running
// scenario is closed the same way.
func TestDisplayUnknownNodeIsRejected(t *testing.T) {
	srv := harness.Start(t)
	const id = "e2e-display-unknown"
	createAndDeploy(t, srv, id)

	dialCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, _, err := dialWS(dialCtx, srv.DisplayURL(id, "no-such-node"), nil)
	if err != nil {
		t.Fatalf("dial display websocket: %v", err)
	}
	defer func() { _ = conn.CloseNow() }()

	readCtx, readCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer readCancel()
	_, _, readErr := conn.Read(readCtx)
	if readErr == nil {
		t.Fatal("display read for an unknown node succeeded, want the connection closed")
	}
	if code := websocket.CloseStatus(readErr); code != websocket.StatusPolicyViolation {
		t.Errorf("display close status = %v, want %v (err: %v)", code, websocket.StatusPolicyViolation, readErr)
	}
}
