package docker

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"heracles/backend/logging"

	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/client"
)

// execPoll is how often an exec is inspected again while the daemon has not yet
// recorded its process, or its exit; the gap is a daemon race, not a tunable.
const execPoll = 10 * time.Millisecond

// maxExecOutputBytes bounds the output Exec returns. Its callers read a
// probe's verdict from the end of the output (a ping summary, a JSON line),
// so the tail is kept.
const maxExecOutputBytes = 64 * 1024

// truncatedOutputNote is the first line of an output Exec cut, with the
// number of earlier bytes it dropped.
const truncatedOutputNote = "[exec output truncated: %d earlier bytes dropped]\n"

// ShellSession is an open interactive TTY exec session: reads yield the
// terminal output, writes go to stdin, Resize sets the PTY size. The caller
// closes it, which ends the shell as a closed terminal does.
type ShellSession interface {
	io.Reader
	io.Writer
	// Resize sets the remote PTY to rows x cols.
	Resize(ctx context.Context, rows, cols uint) error
	io.Closer
}

// execShellSession is a ShellSession over the daemon's hijacked TTY exec
// connection, a single unframed stream. A TTY exec outlives its connection, so
// hangup, the bridge of hangupCommand, ends it.
type execShellSession struct {
	api    client.APIClient
	execID string
	hijack client.HijackedResponse
	hangup io.Closer
}

// Read reads terminal output.
func (s *execShellSession) Read(p []byte) (int, error) { return s.hijack.Reader.Read(p) }

// Write sends input to the shell's stdin.
func (s *execShellSession) Write(p []byte) (int, error) { return s.hijack.Conn.Write(p) }

// Resize sets the remote PTY to rows x cols.
func (s *execShellSession) Resize(ctx context.Context, rows, cols uint) error {
	if _, err := s.api.ExecResize(ctx, s.execID, client.ExecResizeOptions{Height: rows, Width: cols}); err != nil {
		return fmt.Errorf("resize exec %s: %w", s.execID, err)
	}
	return nil
}

// Close closes the hijacked connection and hangs up the shell.
func (s *execShellSession) Close() error {
	s.hijack.Close()
	return s.hangup.Close()
}

// hangupCommand is the command that waits for the end of its stdin, then sends
// the hangup of a closed terminal to the shell whose process id is pid in the
// container. The kernel passes it on to the shell's foreground program.
func hangupCommand(pid string) []string {
	return []string{"/bin/sh", "-c", `read -r _; kill -HUP "$1" 2>/dev/null; true`, "hangup", pid}
}

// Exec runs argv to completion inside a running container and returns its exit
// code and combined output, at most its last maxExecOutputBytes behind a
// truncatedOutputNote line. ctx bounds the whole run: once it is done the
// connection is closed and ctx's error returned.
func (c *Client) Exec(ctx context.Context, id string, argv []string) (int, string, error) {
	execID, attached, err := c.startExec(ctx, id, "exec", client.ExecCreateOptions{Cmd: argv})
	if err != nil {
		return 0, "", err
	}
	defer attached.Close()

	// The hijacked connection ignores ctx after the upgrade
	stop := context.AfterFunc(ctx, attached.Close)
	var out tailWriter
	_, copyErr := stdcopy.StdCopy(&out, &out, attached.Reader)
	stop()
	if err := ctx.Err(); err != nil {
		return 0, "", fmt.Errorf("exec in %s: %w", id, err)
	}
	if copyErr != nil {
		return 0, "", fmt.Errorf("read exec output in %s: %w", id, copyErr)
	}
	code, err := c.waitExecExit(ctx, execID)
	if err != nil {
		return 0, "", fmt.Errorf("inspect exec in %s: %w", id, err)
	}
	logging.Trace(ctx, nil, "exec completed", "container_id", id, "exit_code", code)
	return code, out.String(), nil
}

// startExec creates and attaches opts' exec in container id, its output
// attached; what names it in errors.
func (c *Client) startExec(ctx context.Context, id, what string, opts client.ExecCreateOptions) (string, client.HijackedResponse, error) {
	opts.AttachStdout, opts.AttachStderr = true, true
	created, err := c.api.ExecCreate(ctx, id, opts)
	if err != nil {
		return "", client.HijackedResponse{}, fmt.Errorf("create %s in %s: %w", what, id, err)
	}
	attached, err := c.api.ExecAttach(ctx, created.ID, client.ExecAttachOptions{TTY: opts.TTY})
	if err != nil {
		return "", client.HijackedResponse{}, fmt.Errorf("attach %s in %s: %w", what, id, err)
	}
	return created.ID, attached.HijackedResponse, nil
}

// waitExecExit inspects an exec until the daemon reports it no longer
// running, then returns its exit code.
func (c *Client) waitExecExit(ctx context.Context, execID string) (int, error) {
	for {
		inspected, err := c.api.ExecInspect(ctx, execID, client.ExecInspectOptions{})
		if err != nil {
			return 0, err
		}
		if !inspected.Running {
			return inspected.ExitCode, nil
		}
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-time.After(execPoll):
		}
	}
}

// OpenShell starts argv as a TTY exec session with stdin attached and returns
// once it runs, with the exec that ends it when the session closes: that one also
// sees the backend die, and a container frozen meanwhile. It needs /bin/sh in the
// container, and the host's /proc.
func (c *Client) OpenShell(ctx context.Context, id string, argv []string) (ShellSession, error) {
	execID, attached, err := c.startExec(ctx, id, "shell exec", client.ExecCreateOptions{Cmd: argv, TTY: true, AttachStdin: true})
	if err != nil {
		return nil, err
	}
	hangup, err := c.openHangup(ctx, id, execID, attached)
	if err != nil {
		attached.Close()
		return nil, fmt.Errorf("open shell in %s: %w", id, err)
	}
	logging.Trace(ctx, nil, "opened interactive shell", "container_id", id)
	return &execShellSession{api: c.api, execID: execID, hijack: attached, hangup: hangup}, nil
}

// openHangup waits until the shell exec execID runs, then opens the bridge of
// hangupCommand for it. A shell that did not start is an error with its output.
func (c *Client) openHangup(ctx context.Context, id, execID string, shell client.HijackedResponse) (io.Closer, error) {
	for {
		inspected, err := c.api.ExecInspect(ctx, execID, client.ExecInspectOptions{})
		switch {
		case err != nil:
			return nil, fmt.Errorf("inspect exec: %w", err)
		case inspected.PID != 0:
			pid, err := containerPID(inspected.PID)
			if err != nil {
				return nil, err
			}
			return c.OpenBridge(ctx, id, "", hangupCommand(pid))
		case inspected.ExitCode != 0:
			var output tailWriter
			_, _ = io.Copy(&output, shell.Reader)
			return nil, fmt.Errorf("exit code %d: %s", inspected.ExitCode, strings.TrimSpace(output.String()))
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(execPoll):
		}
	}
}

// containerPID returns the id that the process with host id pid has in its container.
func containerPID(pid int) (string, error) {
	status, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/status")
	if err != nil {
		return "", err
	}
	return pidInContainer(string(status))
}

// pidInContainer returns the id that the process whose /proc status is status has in
// its own pid namespace: the last on the NSpid line, which starts from the host's.
func pidInContainer(status string) (string, error) {
	for line := range strings.Lines(status) {
		ids, ok := strings.CutPrefix(line, "NSpid:")
		if fields := strings.Fields(ids); ok && len(fields) > 0 {
			return fields[len(fields)-1], nil
		}
	}
	return "", errors.New("no NSpid in the status of the process")
}

// OpenBridge starts argv, a byte bridge such as socat, as an exec session
// without a TTY, as user (a name or uid[:gid] known in the container) or
// the image's default user when empty, and returns as soon as it is
// attached. Reads yield its stdout and end with what it wrote to stderr as their
// error, when it wrote any. Ending the session's stdin is an EOF the bridge
// sees, so it exits when the session closes.
func (c *Client) OpenBridge(ctx context.Context, id, user string, argv []string) (io.ReadWriteCloser, error) {
	_, attached, err := c.startExec(ctx, id, "bridge exec", client.ExecCreateOptions{User: user, Cmd: argv, AttachStdin: true})
	if err != nil {
		return nil, err
	}
	logging.Trace(ctx, nil, "opened bridge", "container_id", id, "user", user)

	pr, pw := io.Pipe()
	go func() {
		var complaint tailWriter
		_, err := stdcopy.StdCopy(pw, &complaint, attached.Reader)
		if text := strings.TrimSpace(complaint.String()); err == nil && text != "" {
			err = errors.New(text)
		}
		pw.CloseWithError(err)
	}()
	return &bridgeSession{PipeReader: pr, hijack: attached}, nil
}

// bridgeSession is a bridge's session over the daemon's hijacked exec
// connection without a TTY; the embedded pipe is its stdout, unframed.
type bridgeSession struct {
	*io.PipeReader
	hijack client.HijackedResponse
}

// Write sends input to the bridge's stdin.
func (s *bridgeSession) Write(p []byte) (int, error) { return s.hijack.Conn.Write(p) }

// Close ends the bridge's stdin, which the daemon passes on as EOF, then
// closes the connection and the output.
func (s *bridgeSession) Close() error {
	_ = s.hijack.CloseWrite()
	s.hijack.Close()
	return s.PipeReader.Close()
}

// tailWriter keeps the last maxExecOutputBytes written to it and counts the
// bytes it dropped before them.
type tailWriter struct {
	buf     []byte
	dropped int
}

// Write appends p; past twice the bound it drops all but the last
// maxExecOutputBytes, so the copy is amortized over many writes.
func (w *tailWriter) Write(p []byte) (int, error) {
	w.buf = append(w.buf, p...)
	if len(w.buf) > 2*maxExecOutputBytes {
		w.compact()
	}
	return len(p), nil
}

// compact drops all but the last maxExecOutputBytes.
func (w *tailWriter) compact() {
	if over := len(w.buf) - maxExecOutputBytes; over > 0 {
		w.dropped += over
		w.buf = append(w.buf[:0], w.buf[over:]...)
	}
}

// String returns the kept bytes, starting on a whole rune and behind a
// truncatedOutputNote line when any were dropped.
func (w *tailWriter) String() string {
	w.compact()
	if w.dropped == 0 {
		return string(w.buf)
	}
	// Skip the continuation bytes of a rune cut in half.
	kept := w.buf
	for len(kept) > 0 && !utf8.RuneStart(kept[0]) {
		kept = kept[1:]
	}
	return fmt.Sprintf(truncatedOutputNote, w.dropped+len(w.buf)-len(kept)) + string(kept)
}
