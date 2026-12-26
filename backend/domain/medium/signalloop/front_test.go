package signalloop

import (
	"bufio"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"heracles/backend/logging"
)

// testMaxConns is the connection cap of every test front that sets none.
const testMaxConns = 8

// frontClient issues request lines to a front over its socket.
type frontClient struct {
	conn net.Conn
	r    *bufio.Reader
}

// do writes req as one line and returns the response line without its newline.
func (c *frontClient) do(t *testing.T, req string) string {
	t.Helper()
	if _, err := c.conn.Write([]byte(req + "\n")); err != nil {
		t.Fatalf("write %q: %v", req, err)
	}
	line, err := c.r.ReadString('\n')
	if err != nil {
		t.Fatalf("read response to %q: %v", req, err)
	}
	return strings.TrimRight(line, "\n")
}

// zeros returns the signals ids, never written.
func zeros(ids ...string) map[string]*Signal {
	values := make(map[string]*Signal, len(ids))
	for _, id := range ids {
		values[id] = &Signal{}
	}
	return values
}

// tempFront returns a front over ids on a socket in a temporary directory.
func tempFront(t *testing.T, ids []string, maxConns int) *front {
	t.Helper()
	return newFront(zeros(ids...), filepath.Join(t.TempDir(), "front.sock"), maxConns)
}

// logBuffer collects log lines from concurrent writers.
type logBuffer struct {
	mu sync.Mutex
	b  strings.Builder
}

// Write appends p.
func (l *logBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

// String returns everything written so far.
func (l *logBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// serveFront serves f in the background with logs written to logs (nil
// discards them) and returns the function that stops it; teardown stops it
// too and waits for serve to return.
func serveFront(t *testing.T, f *front, logs io.Writer) context.CancelFunc {
	t.Helper()
	if logs == nil {
		logs = io.Discard
	}
	logger := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelWarn}))
	ctx, cancel := context.WithCancel(logging.IntoContext(context.Background(), logger))
	serveErr := make(chan error, 1)
	go func() { serveErr <- f.serve(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-serveErr:
			if err != nil {
				t.Logf("serve: %v", err)
			}
		case <-time.After(2 * time.Second):
			t.Error("serve did not return after cancel")
		}
	})
	return cancel
}

// dialFront connects to the front listening at path, retrying until it is up,
// and closes the connection at teardown.
func dialFront(t *testing.T, path string) *frontClient {
	t.Helper()
	deadline := time.After(2 * time.Second)
	for {
		var d net.Dialer
		conn, err := d.DialContext(t.Context(), "unix", path)
		if err == nil {
			t.Cleanup(func() { _ = conn.Close() })
			return &frontClient{conn: conn, r: bufio.NewReader(conn)}
		}
		select {
		case <-deadline:
			t.Fatalf("front never came up: %v", err)
		case <-time.After(time.Millisecond):
		}
	}
}

// startFront serves a front over ids and returns a client connected to it.
func startFront(t *testing.T, ids ...string) *frontClient {
	t.Helper()
	f := tempFront(t, ids, testMaxConns)
	serveFront(t, f, nil)
	return dialFront(t, f.path)
}

// TestCheckSocketPath accepts a path up to the limit and refuses a longer one
// with an error naming its length.
func TestCheckSocketPath(t *testing.T) {
	tests := []struct {
		name    string
		length  int
		wantErr bool
	}{
		{name: "empty path is accepted", length: 0},
		{name: "path at the limit is accepted", length: maxSocketPath},
		{name: "path one byte over the limit is refused", length: maxSocketPath + 1, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := CheckSocketPath(strings.Repeat("a", tt.length))
			if !tt.wantErr {
				if err != nil {
					t.Fatalf("CheckSocketPath() = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), strconv.Itoa(tt.length)+" bytes") {
				t.Fatalf("CheckSocketPath() = %v, want an error naming %d bytes", err, tt.length)
			}
		})
	}
}

// TestFrontDispatch checks each request line's response and the values it
// leaves, starting from a=1.1 and b=2.2 written once each.
func TestFrontDispatch(t *testing.T) {
	tests := []struct {
		name         string
		req          string
		want         string
		wantA, wantB float64
		wantSeqA     uint64
	}{
		{name: "GET returns the named signals in the order asked", req: "GET b a", want: "VALS b=2.2 a=1.1", wantA: 1.1, wantB: 2.2, wantSeqA: 1},
		{name: "GET returns no other signal", req: "GET b", want: "VALS b=2.2", wantA: 1.1, wantB: 2.2, wantSeqA: 1},
		{name: "GET with an unknown signal returns none", req: "GET a ghost", want: "ERR unknown signal: ghost", wantA: 1.1, wantB: 2.2, wantSeqA: 1},
		{name: "SET_ALL writes every listed signal", req: "SET_ALL a=1.5 b=2.5", want: "OK", wantA: 1.5, wantB: 2.5, wantSeqA: 2},
		{name: "SET_ALL writes only the listed signals", req: "  SET_ALL   a=3  ", want: "OK", wantA: 3, wantB: 2.2, wantSeqA: 2},
		{name: "SET_ALL with no token writes nothing", req: "SET_ALL", want: "OK", wantA: 1.1, wantB: 2.2, wantSeqA: 1},
		{name: "unknown signal rejects the whole image", req: "SET_ALL a=5 ghost=1", want: "ERR unknown signal: ghost", wantA: 1.1, wantB: 2.2, wantSeqA: 1},
		{name: "token without = is malformed", req: "SET_ALL a", want: "ERR malformed token: a", wantA: 1.1, wantB: 2.2, wantSeqA: 1},
		{name: "non-numeric value is refused", req: "SET_ALL a=notanumber", want: "ERR bad value: a=notanumber", wantA: 1.1, wantB: 2.2, wantSeqA: 1},
		{name: "NaN is refused", req: "SET_ALL a=NaN", want: "ERR bad value: a=NaN", wantA: 1.1, wantB: 2.2, wantSeqA: 1},
		{name: "Inf is refused", req: "SET_ALL a=Inf", want: "ERR bad value: a=Inf", wantA: 1.1, wantB: 2.2, wantSeqA: 1},
		{name: "-Inf is refused", req: "SET_ALL a=-Inf", want: "ERR bad value: a=-Inf", wantA: 1.1, wantB: 2.2, wantSeqA: 1},
		{name: "+Inf is refused", req: "SET_ALL a=+Inf", want: "ERR bad value: a=+Inf", wantA: 1.1, wantB: 2.2, wantSeqA: 1},
		{name: "unknown command is refused", req: "FOO bar", want: "ERR unknown command", wantA: 1.1, wantB: 2.2, wantSeqA: 1},
		{name: "SET_ALL glued to its payload is unknown", req: "SET_ALLa=1", want: "ERR unknown command", wantA: 1.1, wantB: 2.2, wantSeqA: 1},
		{name: "WAIT_START without a node is unknown", req: "WAIT_START", want: "ERR unknown command", wantA: 1.1, wantB: 2.2, wantSeqA: 1},
		{name: "WAIT_START with two nodes is unknown", req: "WAIT_START tank plc", want: "ERR unknown command", wantA: 1.1, wantB: 2.2, wantSeqA: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := tempFront(t, []string{"b", "a"}, testMaxConns)
			f.setAll("a=1.1 b=2.2")

			if got := f.dispatch(tt.req); got != tt.want {
				t.Fatalf("dispatch(%q) = %q, want %q", tt.req, got, tt.want)
			}
			a, b := f.read()["a"], f.read()["b"]
			if a.Value != tt.wantA || b.Value != tt.wantB || a.Seq != tt.wantSeqA {
				t.Fatalf("after %q: a=%v (seq %d), b=%v; want a=%v (seq %d), b=%v",
					tt.req, a.Value, a.Seq, b.Value, tt.wantA, tt.wantSeqA, tt.wantB)
			}
		})
	}
}

// TestFrontServesOverTheSocket checks a request crosses the real socket both
// ways, one response line per request line on the same connection.
func TestFrontServesOverTheSocket(t *testing.T) {
	client := startFront(t, "s")

	if got := client.do(t, "SET_ALL s=10"); got != "OK" {
		t.Fatalf("SET_ALL = %q, want OK", got)
	}
	if got := client.do(t, "GET s"); got != "VALS s=10" {
		t.Fatalf("GET = %q, want VALS s=10", got)
	}
}

// TestFrontServeReplacesAStaleFileAndOpensTheSocket checks serve binds over a
// file an unclean stop left at the path, and leaves the socket world-writable
// so unprivileged guests can dial it.
func TestFrontServeReplacesAStaleFileAndOpensTheSocket(t *testing.T) {
	f := tempFront(t, nil, testMaxConns)
	if err := os.WriteFile(f.path, nil, 0o600); err != nil {
		t.Fatalf("seed stale file: %v", err)
	}
	serveFront(t, f, nil)

	dialFront(t, f.path)
	info, err := os.Stat(f.path)
	if err != nil {
		t.Fatalf("stat socket: %v", err)
	}
	if info.Mode().Type() != os.ModeSocket || info.Mode().Perm() != socketPerm {
		t.Fatalf("socket mode = %v, want a socket with %o", info.Mode(), socketPerm)
	}
}

// TestFrontServeFailsBeforeServing checks serve returns at once, with an
// error naming the step, when the socket cannot be bound.
func TestFrontServeFailsBeforeServing(t *testing.T) {
	dir := t.TempDir()
	occupied := filepath.Join(dir, "occupied.sock")
	if err := os.Mkdir(occupied, 0o700); err != nil {
		t.Fatalf("seed occupied path: %v", err)
	}
	if err := os.WriteFile(filepath.Join(occupied, "occupant"), nil, 0o600); err != nil {
		t.Fatalf("seed occupant: %v", err)
	}
	tests := []struct {
		name string
		path string
		want string
	}{
		{name: "path held by a non-empty directory", path: occupied, want: "clear stale socket"},
		{name: "parent directory missing", path: filepath.Join(dir, "absent", "front.sock"), want: "listen on"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFront(nil, tt.path, testMaxConns)
			if err := f.serve(t.Context()); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("serve = %v, want an error containing %q", err, tt.want)
			}
		})
	}
}

// TestFrontAcceptFailureEndsServe checks a listener failing outside a
// cancellation ends the accept loop with an error and closes the connections
// it served, instead of waiting on their peers.
func TestFrontAcceptFailureEndsServe(t *testing.T) {
	f := tempFront(t, nil, testMaxConns)
	var lc net.ListenConfig
	ln, err := lc.Listen(t.Context(), "unix", f.path)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	loopErr := make(chan error, 1)
	go func() { loopErr <- f.acceptLoop(t.Context(), ln) }()
	client := dialFront(t, f.path)
	if got := client.do(t, "GET"); got != "VALS" {
		t.Fatalf("GET = %q, want VALS", got)
	}

	if err := ln.Close(); err != nil {
		t.Fatalf("close listener: %v", err)
	}
	select {
	case err := <-loopErr:
		if err == nil || !strings.Contains(err.Error(), "accept:") {
			t.Fatalf("acceptLoop = %v, want an accept error", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("acceptLoop still waits on a served connection after accept failed")
	}
	if _, err := client.r.ReadString('\n'); !isClosed(err) {
		t.Fatalf("served connection read = %v, want it closed", err)
	}
}

// endlessRequests yields one GET line per Read, forever, and counts the
// reads.
type endlessRequests struct{ reads int }

// Read returns the next request line.
func (r *endlessRequests) Read(b []byte) (int, error) {
	r.reads++
	return copy(b, "GET\n"), nil
}

// writeFailConn is a connection whose writes fail; only Read, Write and Close
// may be called on it.
type writeFailConn struct {
	net.Conn
	r io.Reader
}

// Read reads from the scripted input.
func (c *writeFailConn) Read(b []byte) (int, error) { return c.r.Read(b) }

// Write always fails.
func (c *writeFailConn) Write([]byte) (int, error) { return 0, errors.New("write failed") }

// Close does nothing.
func (c *writeFailConn) Close() error { return nil }

// TestFrontHandleStopsOnWriteError checks handle gives up a connection whose
// response cannot be written instead of reading its next request.
func TestFrontHandleStopsOnWriteError(t *testing.T) {
	input := &endlessRequests{}
	f := newFront(nil, "", testMaxConns)

	done := make(chan struct{})
	go func() {
		f.handle(t.Context(), &writeFailConn{r: input})
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("handle did not return after a write error")
	}
	if input.reads != 1 {
		t.Fatalf("handle read %d times, want 1: it went on after a write error", input.reads)
	}
}

// TestFrontReportsAnOverlongLine checks a request line over the scanner's
// limit is answered with an error instead of dropped silently, and that only the
// first is warned.
func TestFrontReportsAnOverlongLine(t *testing.T) {
	f := tempFront(t, nil, testMaxConns)
	logs := &logBuffer{}
	serveFront(t, f, logs)
	for range 3 {
		c := dialFront(t, f.path)
		if got := c.do(t, "SET_ALL "+strings.Repeat("a", 70*1024)); got != "ERR request line too long" {
			t.Fatalf("overlong line = %q, want ERR request line too long", got)
		}
	}
	if n := strings.Count(logs.String(), "level=WARN msg=\"signal front request line too long\""); n != 1 {
		t.Fatalf("overlong lines warned %d times, want once; logs = %q", n, logs.String())
	}
}

// TestFrontCapsConnections checks every connection beyond maxConns is closed
// at once while the one inside the cap is still served, and that only the
// first refusal is warned.
func TestFrontCapsConnections(t *testing.T) {
	f := tempFront(t, nil, 1)
	logs := &logBuffer{}
	serveFront(t, f, logs)

	first := dialFront(t, f.path)
	if got := first.do(t, "GET"); got != "VALS" {
		t.Fatalf("first connection: %q", got)
	}
	for i := range 2 {
		extra := dialFront(t, f.path)
		_ = extra.conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		if _, err := extra.r.ReadString('\n'); !isClosed(err) {
			t.Fatalf("connection %d beyond the cap read = %v, want it closed", i+1, err)
		}
	}
	if got := first.do(t, "GET"); got != "VALS" {
		t.Fatalf("first connection after the refusals: %q", got)
	}
	if n := strings.Count(logs.String(), "refused a connection over its limit"); n != 1 {
		t.Fatalf("refusals warned %d times, want once; logs = %q", n, logs.String())
	}
}

// isClosed reports whether err is how a reader sees its peer close the
// connection: EOF, or a reset when unread data was discarded.
func isClosed(err error) bool {
	return errors.Is(err, io.EOF) || errors.Is(err, syscall.ECONNRESET)
}

// TestReadIsOfOneInstant checks read never returns signals of two images: those always
// written together are always equal, value and writes.
func TestReadIsOfOneInstant(t *testing.T) {
	const signals = 40
	ids, image := make([]string, signals), make([]string, signals)
	for i := range ids {
		ids[i] = "s" + strconv.Itoa(i)
	}
	f := newFront(zeros(ids...), "", testMaxConns)
	stop := make(chan struct{})
	go func() {
		for v := 0; ; v++ {
			select {
			case <-stop:
				return
			default:
			}
			for i, id := range ids {
				image[i] = id + "=" + strconv.Itoa(v)
			}
			f.setAll(strings.Join(image, " "))
		}
	}()
	defer close(stop)
	for range 5000 {
		got := f.read()
		for id, s := range got {
			if s != got["s0"] {
				t.Fatalf("read saw two images: s0=%+v %s=%+v", got["s0"], id, s)
			}
		}
	}
}

// TestFrontSetAllIsAtomicForGet checks GET never shows a half-applied
// image: two signals always written together are always read equal.
func TestFrontSetAllIsAtomicForGet(t *testing.T) {
	f := newFront(zeros("a", "b"), "", testMaxConns)
	stop := make(chan struct{})
	go func() {
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			v := strconv.Itoa(i)
			f.setAll("a=" + v + " b=" + v)
		}
	}()
	defer close(stop)
	for range 2000 {
		vals := strings.Fields(strings.TrimPrefix(f.get("a b"), "VALS"))
		_, a, _ := strings.Cut(vals[0], "=")
		_, b, _ := strings.Cut(vals[1], "=")
		if a != b {
			t.Fatalf("GET saw a half-applied image: a=%s b=%s", a, b)
		}
	}
}

// TestFrontWaitStartAnswersOnceSet checks WAIT_START is held until the start
// instant is set, then answered with its CLOCK_MONOTONIC nanoseconds.
func TestFrontWaitStartAnswersOnceSet(t *testing.T) {
	f := tempFront(t, nil, testMaxConns)
	serveFront(t, f, nil)
	client := dialFront(t, f.path)
	if _, err := client.conn.Write([]byte("WAIT_START tank\n")); err != nil {
		t.Fatalf("write WAIT_START: %v", err)
	}
	_ = client.conn.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
	if line, err := client.r.ReadString('\n'); err == nil {
		t.Fatalf("WAIT_START answered %q before the start was set", line)
	}
	_ = client.conn.SetReadDeadline(time.Time{})

	f.setStart(Start{Monotonic: 1234567890 * time.Nanosecond, Wall: time.Unix(10, 0)})
	line, err := client.r.ReadString('\n')
	if err != nil || line != "START 1234567890\n" {
		t.Fatalf("WAIT_START answer = %q, %v; want %q", line, err, "START 1234567890\n")
	}
}

// TestFrontWaitStartAfterSet checks a node asking after the start was set gets
// the same instant at once and is not recorded, and a second set changes
// nothing.
func TestFrontWaitStartAfterSet(t *testing.T) {
	f := newFront(nil, "", testMaxConns)
	first := Start{Monotonic: 42, Wall: time.Unix(10, 0)}
	if got := f.setStart(first); got != first {
		t.Fatalf("setStart = %+v, want %+v", got, first)
	}
	if got := f.setStart(Start{Monotonic: 99}); got != first {
		t.Fatalf("second setStart = %+v, want the first %+v", got, first)
	}
	for _, node := range []string{"tank", "ghost-1", "ghost-2"} {
		if got := f.dispatch("WAIT_START " + node); got != "START 42" {
			t.Fatalf("WAIT_START %s = %q, want START 42", node, got)
		}
	}
	if len(f.waiting) != 0 {
		t.Fatalf("waiting = %v after the start was set, want empty", f.waiting)
	}
}

// TestFrontWaitStartEndsWhenTheFrontStops checks a pending WAIT_START does not
// outlive the front: it is answered with an error or its connection closes.
func TestFrontWaitStartEndsWhenTheFrontStops(t *testing.T) {
	f := tempFront(t, nil, testMaxConns)
	stop := serveFront(t, f, nil)
	client := dialFront(t, f.path)
	if _, err := client.conn.Write([]byte("WAIT_START tank\n")); err != nil {
		t.Fatalf("write WAIT_START: %v", err)
	}
	stop()

	_ = client.conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	line, err := client.r.ReadString('\n')
	switch {
	case err == nil && line != "ERR front stopped\n":
		t.Fatalf("WAIT_START answer after stop = %q, want ERR front stopped", line)
	case err != nil && !isClosed(err):
		t.Fatalf("WAIT_START after stop: %v, want an answer or the connection closed", err)
	}
}
