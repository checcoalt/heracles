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

	"github.com/coder/websocket"
)

// TestNodeSocketsRequireIDs checks a blank scenario or node closes the
// socket with a policy violation before any session is opened.
func TestNodeSocketsRequireIDs(t *testing.T) {
	ctrl := &fakeControl{}
	mux := http.NewServeMux()
	mux.Handle(NewShellHandler(ctrl, config.Shell{ReadBufferBytes: 64, MaxTerminalDimension: 10}, slog.New(slog.DiscardHandler)))
	mux.Handle(NewDisplayHandler(ctrl, config.Display{ReadBufferBytes: 64}, slog.New(slog.DiscardHandler)))
	srv := httptest.NewServer(mux)
	defer srv.Close()
	for _, endpoint := range []string{"shell", "display"} {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		conn, resp, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/ws/scenarios/%20/nodes/plc1/"+endpoint, nil)
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		if err != nil {
			t.Fatalf("Dial %s: %v", endpoint, err)
		}
		_, _, err = conn.Read(ctx)
		if websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
			t.Fatalf("%s close = %v, want a policy violation", endpoint, err)
		}
		cancel()
	}
}

// TestShellHandlerRejectsOversizedResize checks a resize beyond the
// configured dimension, or of zero, never reaches the session.
func TestShellHandlerRejectsOversizedResize(t *testing.T) {
	sess := newFakeShellSession()
	ctrl := &fakeControl{shellFn: func(context.Context, string, string) (session.ShellSession, error) {
		return sess, nil
	}}
	url := newShellTestServer(t, ctrl)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn := dialShell(ctx, t, url)
	writeShellFrame(ctx, t, conn, shellMessage{Type: "resize", Rows: 1001, Cols: 80})
	writeShellFrame(ctx, t, conn, shellMessage{Type: "resize", Rows: 0, Cols: 80})
	writeShellFrame(ctx, t, conn, shellMessage{Type: "input", Data: "not base64!"})
	if err := conn.Write(ctx, websocket.MessageText, []byte("{not json")); err != nil {
		t.Fatal(err)
	}
	writeShellFrame(ctx, t, conn, shellMessage{Type: "resize", Rows: 1000, Cols: 80})
	deadline := time.After(2 * time.Second)
	for {
		sess.mu.Lock()
		n := len(sess.resizes)
		sess.mu.Unlock()
		if n > 0 {
			break
		}
		select {
		case <-deadline:
			t.Fatal("session never received the valid resize")
		case <-time.After(time.Millisecond):
		}
	}
	sess.mu.Lock()
	defer sess.mu.Unlock()
	if len(sess.resizes) != 1 || sess.resizes[0].rows != 1000 || len(sess.written) != 0 {
		t.Fatalf("resizes = %+v, written = %q; want only the 1000x80 resize", sess.resizes, sess.written)
	}
}

// TestLogSocketFailureLevels checks a session the backend failed to open
// is an ERROR and a refused one (a stopped scenario) a WARN, one line each.
func TestLogSocketFailureLevels(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"backend fault", errors.New("docker exec failed"), "level=ERROR"},
		{"stopped scenario", session.ErrNotRunning, "level=WARN"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var buf strings.Builder
			logSocketFailure(slog.New(slog.NewTextHandler(&buf, nil)), "shell", tc.err)
			if text := buf.String(); strings.Count(text, "\n") != 1 || !strings.Contains(text, tc.want) || !strings.Contains(text, "endpoint=shell") {
				t.Fatalf("log = %q, want one %s line", text, tc.want)
			}
		})
	}
}
