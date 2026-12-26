package signalloop

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"

	"heracles/backend/logging"
)

// maxSocketPath is the longest Unix socket path Linux binds: sun_path holds
// 108 bytes, the last one the terminating NUL.
const maxSocketPath = 107

// socketPerm is the mode of the socket file: guests dial as an unprivileged
// user, and dialing a Unix socket needs write permission.
const socketPerm os.FileMode = 0o666

// front is the Unix-socket server through which the nodes read and write the
// signals and wait for the start instant. Each request line gets one response
// line: GET, SET_ALL and WAIT_START, answered VALS, OK, START or ERR.
type front struct {
	path     string
	maxConns int

	// The set of signals never changes; valuesMu guards what values holds for
	// each, so a SET_ALL image and a GET read are whole.
	valuesMu sync.RWMutex
	values   map[string]*Signal

	// started is closed once start is set; start never changes afterwards.
	startOnce sync.Once
	started   chan struct{}
	start     Start

	// waiting holds the nodes the start need not wait for: those that asked for it
	// before it was set, and those that exited; arrived is signalled on each.
	waitMu  sync.Mutex
	waiting map[string]struct{}
	arrived chan struct{}

	// stopped is closed when the front shuts down, failing a pending WAIT_START.
	stopOnce sync.Once
	stopped  chan struct{}

	// capOnce warns once when the connection cap refuses a connection.
	capOnce sync.Once
	// longOnce warns once of a request line too long: a node could send any number.
	longOnce sync.Once

	mu     sync.Mutex
	conns  map[net.Conn]struct{}
	closed bool
}

// Signal is one signal as it is now.
type Signal struct {
	// Value is the latest value written, zero before the first.
	Value float64
	// Seq is the number of writes that produced it.
	Seq uint64
	// Writer is the node that writes it.
	Writer string
}

// newFront returns a front serving values, by signal id, on the Unix
// socket at path, with at most maxConns connections at once.
func newFront(values map[string]*Signal, path string, maxConns int) *front {
	return &front{
		values:   values,
		path:     path,
		maxConns: maxConns,
		started:  make(chan struct{}),
		waiting:  make(map[string]struct{}),
		arrived:  make(chan struct{}, 1),
		stopped:  make(chan struct{}),
		conns:    make(map[net.Conn]struct{}),
	}
}

// CheckSocketPath returns an error naming path, its length and the remedy
// when path is longer than maxSocketPath, instead of bind's bare EINVAL.
func CheckSocketPath(path string) error {
	if len(path) > maxSocketPath {
		return fmt.Errorf("socket path %q is %d bytes, over the %d-byte limit of a Unix socket: shorten the scenario's id or the scenarios directory", path, len(path), maxSocketPath)
	}
	return nil
}

// serve listens on the socket and serves connections until ctx ends (nil) or
// accepting fails (an error), and returns once every handler has stopped.
func (f *front) serve(ctx context.Context) error {
	ln, err := f.listen(ctx)
	if err != nil {
		return err
	}
	logging.Trace(ctx, nil, "signal front listening", "path", f.path, "max_conns", f.maxConns)
	err = f.acceptLoop(ctx, ln)
	logging.Trace(ctx, nil, "signal front stopped", "path", f.path, "error", err)
	return err
}

// listen removes a file left there by an unclean
// stop, binds the socket and opens it to the guests.
func (f *front) listen(ctx context.Context) (net.Listener, error) {
	// The scenario owns the path, so a file already there is stale
	if err := os.Remove(f.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("clear stale socket %q: %w", f.path, err)
	}
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "unix", f.path)
	if err != nil {
		return nil, fmt.Errorf("listen on %q: %w", f.path, err)
	}
	if err := os.Chmod(f.path, socketPerm); err != nil {
		_ = ln.Close()
		return nil, fmt.Errorf("open socket %q to guests: %w", f.path, err)
	}
	return ln, nil
}

// acceptLoop serves each connection ln accepts in its own handler until ctx
// ends (nil) or Accept fails for another reason (an error). Either way it
// shuts the front down and waits for the handlers before returning.
func (f *front) acceptLoop(ctx context.Context, ln net.Listener) error {
	stopWatch := context.AfterFunc(ctx, func() { f.shutdown(ln) })
	defer stopWatch()

	var wg sync.WaitGroup
	for {
		conn, err := ln.Accept()
		if err != nil {
			// Close the served connections too, or Wait blocks on their peers
			f.shutdown(ln)
			wg.Wait()
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("accept: %w", err)
		}
		if !f.track(ctx, conn) {
			_ = conn.Close()
			continue
		}
		wg.Go(func() {
			defer f.untrack(conn)
			f.handle(ctx, conn)
		})
	}
}

// shutdown stops the front once: it fails every pending WAIT_START, closes
// the listener and every served connection, and makes track refuse new ones.
func (f *front) shutdown(ln net.Listener) {
	f.stopOnce.Do(func() {
		close(f.stopped)
		_ = ln.Close()
		f.mu.Lock()
		defer f.mu.Unlock()
		f.closed = true
		for c := range f.conns {
			_ = c.Close()
		}
	})
}

// track records conn and reports true, or reports false when the front is
// shutting down or already serves maxConns connections. The first refusal
// over the cap is logged at WARN.
func (f *front) track(ctx context.Context, conn net.Conn) bool {
	f.mu.Lock()
	full := !f.closed && len(f.conns) >= f.maxConns
	admitted := !f.closed && !full
	if admitted {
		f.conns[conn] = struct{}{}
	}
	f.mu.Unlock()

	if full {
		f.capOnce.Do(func() {
			logging.FromContext(ctx, nil).Warn("signal front refused a connection over its limit",
				"path", f.path, "max_conns", f.maxConns)
		})
	}
	return admitted
}

// untrack forgets conn.
func (f *front) untrack(conn net.Conn) {
	f.mu.Lock()
	delete(f.conns, conn)
	f.mu.Unlock()
}

// handle serves one connection: one response line per request line, until
// the peer closes, a write fails, or the front closes the connection.
func (f *front) handle(ctx context.Context, conn net.Conn) {
	defer func() { _ = conn.Close() }()

	scanner := bufio.NewScanner(conn)
	for scanner.Scan() {
		resp := f.dispatch(scanner.Text())
		if _, err := conn.Write([]byte(resp + "\n")); err != nil {
			return
		}
	}
	// Say why the connection ends instead of dropping the request silently
	if errors.Is(scanner.Err(), bufio.ErrTooLong) {
		f.longOnce.Do(func() {
			logging.FromContext(ctx, nil).Warn("signal front request line too long", "path", f.path)
		})
		_, _ = conn.Write([]byte("ERR request line too long\n"))
	}
}

// dispatch routes one request line to its command and returns the response
// line, without the newline. Command words match exactly.
func (f *front) dispatch(line string) string {
	cmd, payload, _ := strings.Cut(strings.TrimSpace(line), " ")
	switch {
	case cmd == "GET":
		return f.get(payload)
	case cmd == "SET_ALL":
		return f.setAll(strings.TrimSpace(payload))
	case cmd == "WAIT_START" && payload != "" && !strings.ContainsAny(payload, " \t"):
		return f.waitStart(payload)
	default:
		return "ERR unknown command"
	}
}

// read returns every signal by id, all as they are at one instant.
func (f *front) read() map[string]Signal {
	f.valuesMu.RLock()
	defer f.valuesMu.RUnlock()
	out := make(map[string]Signal, len(f.values))
	for id, s := range f.values {
		out[id] = *s
	}
	return out
}

// get returns `VALS id=v ...` with the latest value of each signal named in
// ids, or an ERR naming the first unknown one.
func (f *front) get(ids string) string {
	f.valuesMu.RLock()
	defer f.valuesMu.RUnlock()
	var b strings.Builder
	b.WriteString("VALS")
	for id := range strings.FieldsSeq(ids) {
		s := f.values[id]
		if s == nil {
			return "ERR unknown signal: " + id
		}
		b.WriteByte(' ')
		b.WriteString(id)
		b.WriteByte('=')
		b.WriteString(strconv.FormatFloat(s.Value, 'g', -1, 64))
	}
	return b.String()
}

// setAll publishes the image in payload (`id=v ...`) and returns OK, or an
// ERR naming the first unknown signal, malformed token or non-finite value,
// in which case nothing is written. The image is applied whole.
func (f *front) setAll(payload string) string {
	type update struct {
		signal *Signal
		value  float64
	}
	tokens := strings.Fields(payload)
	updates := make([]update, 0, len(tokens))

	// Validate every token before writing any
	for _, tok := range tokens {
		id, valStr, ok := strings.Cut(tok, "=")
		if !ok {
			return "ERR malformed token: " + tok
		}
		s := f.values[id]
		if s == nil {
			return "ERR unknown signal: " + id
		}
		value, err := strconv.ParseFloat(valStr, 64)
		if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
			return "ERR bad value: " + tok
		}
		updates = append(updates, update{signal: s, value: value})
	}

	f.valuesMu.Lock()
	defer f.valuesMu.Unlock()
	for _, u := range updates {
		u.signal.Value = u.value
		u.signal.Seq++
	}
	return "OK"
}

// waitStart registers node as ready while the start is unset, then returns
// `START <ns>` once the start instant is set, or an ERR once the front stops
// first.
func (f *front) waitStart(node string) string {
	select {
	case <-f.started:
	default:
		f.register(node)
	}
	select {
	case <-f.started:
		return "START " + strconv.FormatInt(int64(f.start.Monotonic), 10)
	case <-f.stopped:
		return "ERR front stopped"
	}
}

// register records that the start need not wait for node and wakes awaitNodes.
func (f *front) register(node string) {
	f.waitMu.Lock()
	f.waiting[node] = struct{}{}
	f.waitMu.Unlock()
	// One pending signal is enough: awaitNodes rechecks every node
	select {
	case f.arrived <- struct{}{}:
	default:
	}
}
