package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"heracles/backend/orchestration/session"

	"github.com/coder/websocket"
)

// fakeShellSession is an in-memory session.ShellSession: it keeps what the
// client sent and the sizes it asked for, and output feeds what it reads.
type fakeShellSession struct {
	*io.PipeReader
	output *io.PipeWriter
	mu     sync.Mutex
	// input is what Write was given, sizes what Resize was, in order.
	input  string
	sizes  []string
	closed bool
	// writeErr fails every Write; stuck makes them wait for Close.
	writeErr error
	stuck    chan struct{}
}

// newFakeShellSession returns an open session with no output yet.
func newFakeShellSession() *fakeShellSession {
	pr, pw := io.Pipe()
	return &fakeShellSession{PipeReader: pr, output: pw}
}

// Write keeps p.
func (s *fakeShellSession) Write(p []byte) (int, error) {
	if s.stuck != nil {
		<-s.stuck
		return 0, io.ErrClosedPipe
	}
	if s.writeErr != nil {
		return 0, s.writeErr
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.input += string(p)
	return len(p), nil
}

// Resize keeps the size.
func (s *fakeShellSession) Resize(_ context.Context, rows, cols uint) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sizes = append(s.sizes, fmt.Sprintf("%dx%d", rows, cols))
	return nil
}

// Close ends the session's output.
func (s *fakeShellSession) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stuck != nil && !s.closed {
		close(s.stuck)
	}
	s.closed = true
	return s.PipeReader.Close()
}

// state describes what the session got so far.
func (s *fakeShellSession) state() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return fmt.Sprintf("input %q, sizes %v, closed %v", s.input, s.sizes, s.closed)
}

// awaitState waits until the session's state is want.
func (s *fakeShellSession) awaitState(t *testing.T, want string) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); s.state() != want; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("session: %s; want %s", s.state(), want)
		}
	}
}

// dialNode opens one of a node's WebSockets over an in-memory server on ctrl,
// logging into logs.
func dialNode(t *testing.T, ctrl *fakeControl, endpoint string, openTimeout time.Duration, logs io.Writer) *websocket.Conn {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	mux := http.NewServeMux()
	mux.Handle(NewShellHandler(ctrl, openTimeout, logger))
	mux.Handle(NewDisplayHandler(ctrl, openTimeout, logger))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	conn, resp, err := websocket.Dial(t.Context(), "ws"+strings.TrimPrefix(srv.URL, "http")+"/ws/scenarios/demo/nodes/plc1/"+endpoint, nil)
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	t.Cleanup(func() { _ = conn.CloseNow() })
	return conn
}

// serving is a control plane whose shell and display are sess.
func serving(sess *fakeShellSession) *fakeControl {
	return &fakeControl{
		shellFn: func(context.Context, string, string) (session.ShellSession, error) { return sess, nil },
		displayFn: func(context.Context, string, string) (io.ReadWriteCloser, error) {
			return struct{ io.ReadWriteCloser }{sess}, nil
		},
	}
}

// received is the next message on conn, as "binary text" or "text text", or how
// the connection closed, as "close code".
func received(t *testing.T, conn *websocket.Conn) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	typ, data, err := conn.Read(ctx)
	if err != nil {
		return fmt.Sprintf("close %d", websocket.CloseStatus(err))
	}
	return strings.TrimPrefix(typ.String(), "Message") + " " + string(data)
}

// TestNodeSocketsRelayBytes checks both sockets carry the session's bytes as binary
// messages both ways, whatever they are, and close normally when it ends.
func TestNodeSocketsRelayBytes(t *testing.T) {
	for _, endpoint := range []string{"shell", "display"} {
		t.Run(endpoint, func(t *testing.T) {
			sess := newFakeShellSession()
			conn := dialNode(t, serving(sess), endpoint, time.Minute, io.Discard)
			if err := conn.Write(t.Context(), websocket.MessageBinary, []byte("ls\x00\xff")); err != nil {
				t.Fatal(err)
			}
			sess.awaitState(t, `input "ls\x00\xff", sizes [], closed false`)
			go func() {
				_, _ = io.WriteString(sess.output, "out\xe0")
				_ = sess.output.Close()
			}()
			if got := received(t, conn); got != "Binary out\xe0" {
				t.Fatalf("message = %q, want the session's bytes", got)
			}
			if got := received(t, conn); got != "close 1000" {
				t.Fatalf("end = %q, want a normal close", got)
			}
			sess.awaitState(t, `input "ls\x00\xff", sizes [], closed true`)
		})
	}
}

// TestNodeSocketsTextMessages checks a text message sets the size of a shell's
// terminal, and any other, a size of zero or beyond what a terminal holds
// included, closes the socket and its session.
func TestNodeSocketsTextMessages(t *testing.T) {
	sess := newFakeShellSession()
	conn := dialNode(t, serving(sess), "shell", time.Minute, io.Discard)
	if err := conn.Write(t.Context(), websocket.MessageText, []byte(`{"rows":40,"cols":120}`)); err != nil {
		t.Fatal(err)
	}
	sess.awaitState(t, `input "", sizes [40x120], closed false`)

	for _, tc := range []struct{ endpoint, message string }{
		{"shell", `{"rows":0,"cols":80}`},
		{"shell", `{"rows":40,"cols":65536}`},
		{"shell", `{not json`},
		{"display", `{"rows":40,"cols":120}`},
	} {
		sess := newFakeShellSession()
		conn := dialNode(t, serving(sess), tc.endpoint, time.Minute, io.Discard)
		if err := conn.Write(t.Context(), websocket.MessageText, []byte(tc.message)); err != nil {
			t.Fatal(err)
		}
		if got := received(t, conn); !strings.HasPrefix(got, "Text ") {
			t.Errorf("%s %s: %q, want the reason", tc.endpoint, tc.message, got)
		}
		if got := received(t, conn); got != "close 1008" {
			t.Errorf("%s %s: %q, want a policy violation", tc.endpoint, tc.message, got)
		}
		sess.awaitState(t, `input "", sizes [], closed true`)
	}
}

// TestNodeSocketsBoundTheInput checks a session whose program does not read its input
// is closed at the limit, with the reason, instead of holding the socket for ever.
func TestNodeSocketsBoundTheInput(t *testing.T) {
	sess := newFakeShellSession()
	sess.stuck = make(chan struct{})
	conn := dialNode(t, serving(sess), "shell", 30*time.Millisecond, io.Discard)
	if err := conn.Write(t.Context(), websocket.MessageBinary, []byte("a big paste")); err != nil {
		t.Fatal(err)
	}
	if got := received(t, conn); !strings.HasPrefix(got, "Text ") || !strings.Contains(got, "does not read its input") {
		t.Fatalf("message = %q, want the reason", got)
	}
	if got := received(t, conn); got != "close 1011" {
		t.Fatalf("end = %q, want an internal error", got)
	}
	sess.awaitState(t, `input "", sizes [], closed true`)
}

// TestNodeSocketsTellTheEndAfterAFailedWrite checks a key typed as the session ends,
// whose write fails, does not pass for a client that left: the last output and the
// close code still arrive.
func TestNodeSocketsTellTheEndAfterAFailedWrite(t *testing.T) {
	sess := newFakeShellSession()
	sess.writeErr = errors.New("broken pipe")
	conn := dialNode(t, serving(sess), "shell", time.Minute, io.Discard)
	if err := conn.Write(t.Context(), websocket.MessageBinary, []byte("x")); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	go func() {
		_, _ = io.WriteString(sess.output, "bye")
		_ = sess.output.Close()
	}()
	if got := received(t, conn); got != "Binary bye" {
		t.Fatalf("message = %q, want the last output", got)
	}
	if got := received(t, conn); got != "close 1000" {
		t.Fatalf("end = %q, want a normal close", got)
	}
}

// TestNodeSocketsEndTheSessionWithTheClient checks a client that leaves, with or
// without a word, closes the session, and is no failure in the log.
func TestNodeSocketsEndTheSessionWithTheClient(t *testing.T) {
	for name, leave := range map[string]func(*websocket.Conn) error{
		"closes": func(c *websocket.Conn) error { return c.Close(websocket.StatusNormalClosure, "") },
		"drops":  (*websocket.Conn).CloseNow,
	} {
		t.Run(name, func(t *testing.T) {
			var logs syncBuffer
			sess := newFakeShellSession()
			conn := dialNode(t, serving(sess), "shell", time.Minute, &logs)
			if err := leave(conn); err != nil {
				t.Fatal(err)
			}
			sess.awaitState(t, `input "", sizes [], closed true`)
			for deadline := time.Now().Add(5 * time.Second); !strings.Contains(logs.String(), "node session closed"); time.Sleep(time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatalf("log = %q, want the session closed", logs.String())
				}
			}
			if strings.Contains(logs.String(), "level=WARN") || strings.Contains(logs.String(), "level=ERROR") {
				t.Fatalf("log = %q, want no failure", logs.String())
			}
		})
	}
}

// TestNodeSocketsEndWithACanceledRequest checks a client that leaves as its socket
// opens, which cancels the request, is no failure in the log either, whether the
// session had opened or not.
func TestNodeSocketsEndWithACanceledRequest(t *testing.T) {
	for name, tc := range map[string]struct {
		openErr error
		want    string
	}{
		"opened":     {nil, "node session closed"},
		"not opened": {fmt.Errorf("start shell: %w", context.Canceled), "node session not opened"},
	} {
		t.Run(name, func(t *testing.T) {
			var logs syncBuffer
			sess := newFakeShellSession()
			ctrl := &fakeControl{shellFn: func(context.Context, string, string) (session.ShellSession, error) { return sess, tc.openErr }}
			_, shell := NewShellHandler(ctrl, time.Minute, slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
			served := make(chan struct{})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				defer close(served)
				ctx, cancel := context.WithCancel(r.Context())
				cancel()
				shell.ServeHTTP(w, r.WithContext(ctx))
			}))
			t.Cleanup(srv.Close)
			conn, resp, err := websocket.Dial(t.Context(), "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
			if resp != nil && resp.Body != nil {
				_ = resp.Body.Close()
			}
			if err != nil {
				t.Fatalf("Dial: %v", err)
			}
			// The end of the session waits for the client's answer
			go func() {
				for err := error(nil); err == nil; {
					_, _, err = conn.Read(context.Background())
				}
			}()
			t.Cleanup(func() { _ = conn.CloseNow() })
			<-served
			if got := logs.String(); !strings.Contains(got, tc.want) || strings.Contains(got, "level=WARN") {
				t.Fatalf("log = %q, want %q and no failure", got, tc.want)
			}
		})
	}
}

// TestNodeSocketsReportFailures checks a session that cannot open sends its whole
// error as a text message, however long, and closes with a code that tells a
// refusal, a wait and a fault of the backend apart, the last alone logged as an
// ERROR, a vm still booting as DEBUG, since its page asks again; and that one which breaks while it is open sends its error too.
func TestNodeSocketsReportFailures(t *testing.T) {
	long := strings.Repeat("x", 300)
	cases := []struct {
		name  string
		err   error
		close string
		level string
	}{
		{"refused", fmt.Errorf("%s: %w", long, session.ErrNodeNotRunning), "close 1008", "level=WARN"},
		{"not ready", fmt.Errorf("%s: %w", long, session.ErrVMNotReady), "close 1013", "level=DEBUG"},
		{"docker unreachable", fmt.Errorf("%s: %w", long, session.ErrDockerUnreachable), "close 1013", "level=WARN"},
		{"backend fault", errors.New(long), "close 1011", "level=ERROR"},
	}
	for _, tc := range cases {
		for _, endpoint := range []string{"shell", "display"} {
			t.Run(tc.name+"/"+endpoint, func(t *testing.T) {
				var logs syncBuffer
				conn := dialNode(t, &fakeControl{
					shellFn:   func(context.Context, string, string) (session.ShellSession, error) { return nil, tc.err },
					displayFn: func(context.Context, string, string) (io.ReadWriteCloser, error) { return nil, tc.err },
				}, endpoint, time.Minute, &logs)
				if got := received(t, conn); got != "Text "+tc.err.Error() {
					t.Fatalf("message = %q, want the error", got)
				}
				if got := received(t, conn); got != tc.close {
					t.Fatalf("end = %q, want %q", got, tc.close)
				}
				if text := logs.String(); strings.Count(text, "\n") != 1 || !strings.Contains(text, tc.level) || !strings.Contains(text, endpoint) {
					t.Fatalf("log = %q, want one %s line naming the %s", text, tc.level, endpoint)
				}
			})
		}
	}

	sess := newFakeShellSession()
	conn := dialNode(t, serving(sess), "display", time.Minute, io.Discard)
	_ = sess.output.CloseWithError(errors.New("Connection reset by peer"))
	if got := received(t, conn); got != "Text Connection reset by peer" {
		t.Fatalf("message = %q, want what broke the session", got)
	}
	if got := received(t, conn); got != "close 1011" {
		t.Fatalf("end = %q, want an internal error", got)
	}
}

// TestNodeSocketsBoundTheOpening checks a session that does not open ends at the
// limit, and that the limit does not end one that did.
func TestNodeSocketsBoundTheOpening(t *testing.T) {
	conn := dialNode(t, &fakeControl{shellFn: func(ctx context.Context, _, _ string) (session.ShellSession, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}}, "shell", 10*time.Millisecond, io.Discard)
	if got := received(t, conn); got != "Text "+context.DeadlineExceeded.Error() {
		t.Fatalf("message = %q, want the deadline", got)
	}
	if got := received(t, conn); got != "close 1013" {
		t.Fatalf("end = %q, want try again later", got)
	}

	sess := newFakeShellSession()
	conn = dialNode(t, serving(sess), "shell", 10*time.Millisecond, io.Discard)
	time.Sleep(50 * time.Millisecond)
	if err := conn.Write(t.Context(), websocket.MessageBinary, []byte("ls")); err != nil {
		t.Fatal(err)
	}
	sess.awaitState(t, `input "ls", sizes [], closed false`)
}
