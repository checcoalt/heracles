package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"heracles/backend/orchestration/session"

	"heracles/backend/config"
	"heracles/backend/orchestration"

	"github.com/coder/websocket"
)

// newDisplayTestServer stands up the display WebSocket handler over an
// in-memory HTTP server and returns the ws:// URL for scenario "demo" node
// "hmi".
func newDisplayTestServer(t *testing.T, ctrl orchestration.Control) string {
	t.Helper()
	mux := http.NewServeMux()
	mux.Handle(NewDisplayHandler(ctrl, config.API{}, config.Display{ReadBufferBytes: 4096}, slog.New(slog.DiscardHandler)))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws/scenarios/demo/nodes/hmi/display"
}

func dialDisplay(ctx context.Context, t *testing.T, url string) *websocket.Conn {
	t.Helper()
	conn, resp, err := websocket.Dial(ctx, url, nil)
	if resp != nil && resp.Body != nil {
		defer func() { _ = resp.Body.Close() }()
	}
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	t.Cleanup(func() { _ = conn.CloseNow() })
	return conn
}

// TestDisplayHandlerBridgesRawBytes checks bytes the client sends (RFB
// pointer/keyboard messages) reach the session verbatim, and bytes the
// session produces (RFB framebuffer updates) reach the client as binary
// WebSocket messages -- no JSON/base64 envelope, unlike Shell.
func TestDisplayHandlerBridgesRawBytes(t *testing.T) {
	sess := newFakeShellSession()
	ctrl := &fakeControl{displayFn: func(context.Context, string, string) (session.ShellSession, error) {
		return sess, nil
	}}
	url := newDisplayTestServer(t, ctrl)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn := dialDisplay(ctx, t, url)

	if err := conn.Write(ctx, websocket.MessageBinary, []byte("rfb-client-bytes")); err != nil {
		t.Fatalf("Write: %v", err)
	}
	deadline := time.After(2 * time.Second)
	for len(sess.writtenInput()) == 0 {
		select {
		case <-deadline:
			t.Fatal("session never received the client's bytes")
		case <-time.After(time.Millisecond):
		}
	}
	if string(sess.writtenInput()) != "rfb-client-bytes" {
		t.Fatalf("session received %q, want %q", sess.writtenInput(), "rfb-client-bytes")
	}

	sess.push([]byte("rfb-framebuffer-update"))
	typ, data, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if typ != websocket.MessageBinary {
		t.Fatalf("message type = %v, want binary", typ)
	}
	if string(data) != "rfb-framebuffer-update" {
		t.Fatalf("data = %q, want %q", data, "rfb-framebuffer-update")
	}
}

// TestDisplayHandlerControlError checks a Control.Display failure (not a vm
// node, scenario not running, ...) closes the connection with a policy
// violation naming the failure, rather than a bare drop.
// TestDisplayHandlerControlError checks a display that cannot open closes
// the socket as a policy violation naming the failure, cut to fit the
// close frame when it is long.
func TestDisplayHandlerControlError(t *testing.T) {
	long := "node has no guest framebuffer: " + strings.Repeat("x", 200)
	for name, failure := range map[string]string{"short": "node has no guest framebuffer", "long": long} {
		t.Run(name, func(t *testing.T) {
			ctrl := &fakeControl{displayFn: func(context.Context, string, string) (session.ShellSession, error) {
				return nil, errors.New(failure)
			}}
			url := newDisplayTestServer(t, ctrl)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			conn := dialDisplay(ctx, t, url)

			_, _, err := conn.Read(ctx)
			if websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
				t.Fatalf("close status = %v, want StatusPolicyViolation (err: %v)", websocket.CloseStatus(err), err)
			}
			if !strings.Contains(err.Error(), "node has no guest framebuffer") {
				t.Fatalf("close reason = %v, want it to name the failure", err)
			}
		})
	}
}

// TestDisplayHandlerSessionEOF checks the session ending (QEMU exits, or the
// socat bridge drops) closes the client connection cleanly.
func TestDisplayHandlerSessionEOF(t *testing.T) {
	sess := newFakeShellSession()
	_ = sess.pw.Close() // the guest produced no more framebuffer updates and exited.
	ctrl := &fakeControl{displayFn: func(context.Context, string, string) (session.ShellSession, error) {
		return sess, nil
	}}
	url := newDisplayTestServer(t, ctrl)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn := dialDisplay(ctx, t, url)

	if _, _, err := conn.Read(ctx); err == nil {
		t.Fatal("Read() = nil error, want the connection to close")
	}
}
