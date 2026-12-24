package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"heracles/backend/orchestration/session"

	"heracles/backend/config"
	"heracles/backend/orchestration"

	"github.com/coder/websocket"
)

// fakeShellSession is an in-memory orchestration.ShellSession: Write records
// what the handler forwarded from the client, push feeds bytes the handler's
// Read will forward to the client (as if the container produced output), and
// Resize/Close are recorded for assertions.
type fakeShellSession struct {
	mu      sync.Mutex
	written []byte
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
	s.written = append(s.written, p...)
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

// push makes bytes available to the handler's Read, as if the container had
// written them to its terminal. Runs in a goroutine: io.Pipe's Write blocks
// until a Read consumes it.
func (s *fakeShellSession) push(b []byte) {
	go func() { _, _ = s.pw.Write(b) }()
}

func (s *fakeShellSession) writtenInput() []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]byte(nil), s.written...)
}

// newShellTestServer stands up the shell WebSocket handler over an in-memory
// HTTP server and returns the ws:// URL for scenario "demo" node "plc1".
func newShellTestServer(t *testing.T, ctrl orchestration.Control) string {
	t.Helper()
	mux := http.NewServeMux()
	mux.Handle(NewShellHandler(ctrl, config.API{}, config.Shell{ReadBufferBytes: 4096, MaxTerminalDimension: 1000}, slog.New(slog.DiscardHandler)))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws/scenarios/demo/nodes/plc1/shell"
}

func dialShell(ctx context.Context, t *testing.T, url string) *websocket.Conn {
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

func readShellMessage(ctx context.Context, t *testing.T, conn *websocket.Conn) shellMessage {
	t.Helper()
	_, data, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	var msg shellMessage
	if err := json.Unmarshal(data, &msg); err != nil {
		t.Fatalf("Unmarshal(%q): %v", data, err)
	}
	return msg
}

func writeShellFrame(ctx context.Context, t *testing.T, conn *websocket.Conn, msg shellMessage) {
	t.Helper()
	data, err := json.Marshal(msg)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if err := conn.Write(ctx, websocket.MessageText, data); err != nil {
		t.Fatalf("Write: %v", err)
	}
}

// TestShellHandlerBridgesIO checks input/resize frames from the client reach
// the session, and output the session produces reaches the client as output
// frames.
func TestShellHandlerBridgesIO(t *testing.T) {
	sess := newFakeShellSession()
	ctrl := &fakeControl{shellFn: func(context.Context, string, string) (session.ShellSession, error) {
		return sess, nil
	}}
	url := newShellTestServer(t, ctrl)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn := dialShell(ctx, t, url)

	writeShellFrame(ctx, t, conn, shellMessage{Type: "input", Data: base64.StdEncoding.EncodeToString([]byte("ls\n"))})
	writeShellFrame(ctx, t, conn, shellMessage{Type: "resize", Rows: 40, Cols: 120})

	deadline := time.After(2 * time.Second)
	for len(sess.writtenInput()) == 0 {
		select {
		case <-deadline:
			t.Fatal("session never received the input frame")
		case <-time.After(time.Millisecond):
		}
	}
	if string(sess.writtenInput()) != "ls\n" {
		t.Fatalf("session received %q, want %q", sess.writtenInput(), "ls\n")
	}

	deadline = time.After(2 * time.Second)
	for {
		sess.mu.Lock()
		n := len(sess.resizes)
		sess.mu.Unlock()
		if n > 0 {
			break
		}
		select {
		case <-deadline:
			t.Fatal("session never received the resize")
		case <-time.After(time.Millisecond):
		}
	}
	if sess.resizes[0].rows != 40 || sess.resizes[0].cols != 120 {
		t.Fatalf("resize = %+v, want 40x120", sess.resizes[0])
	}

	sess.push([]byte("output line\n"))
	msg := readShellMessage(ctx, t, conn)
	if msg.Type != "output" {
		t.Fatalf("message type = %q, want output", msg.Type)
	}
	decoded, err := base64.StdEncoding.DecodeString(msg.Data)
	if err != nil {
		t.Fatalf("decode output: %v", err)
	}
	if string(decoded) != "output line\n" {
		t.Fatalf("output = %q, want %q", decoded, "output line\n")
	}
}

// TestShellHandlerControlError checks a Control.Shell failure (unknown
// scenario, no usable shell, ...) is surfaced as an error frame, not a
// silently dropped connection.
func TestShellHandlerControlError(t *testing.T) {
	ctrl := &fakeControl{shellFn: func(context.Context, string, string) (session.ShellSession, error) {
		return nil, errors.New("scenario is not running")
	}}
	url := newShellTestServer(t, ctrl)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn := dialShell(ctx, t, url)

	msg := readShellMessage(ctx, t, conn)
	if msg.Type != "error" || msg.Detail != "scenario is not running" {
		t.Fatalf("message = %+v, want an error frame naming the failure", msg)
	}
}

// TestShellHandlerSessionEOF checks the session ending (the shell process
// exits) is surfaced as a closed frame.
func TestShellHandlerSessionEOF(t *testing.T) {
	sess := newFakeShellSession()
	_ = sess.pw.Close() // the "container" produced no more output and exited.
	ctrl := &fakeControl{shellFn: func(context.Context, string, string) (session.ShellSession, error) {
		return sess, nil
	}}
	url := newShellTestServer(t, ctrl)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn := dialShell(ctx, t, url)

	msg := readShellMessage(ctx, t, conn)
	if msg.Type != "closed" {
		t.Fatalf("message type = %q, want closed", msg.Type)
	}
}
