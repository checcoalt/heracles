package docker

import (
	"context"
	"fmt"
	"io"
	"time"
	"unicode/utf8"

	"heracles/backend/logging"

	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/client"
)

// execExitPoll is how often Exec re-inspects an exec whose output ended
// before the daemon recorded its exit; the gap is a daemon race, not a tunable.
const execExitPoll = 10 * time.Millisecond

// maxExecOutputBytes bounds the output Exec returns. Its callers read a
// probe's verdict from the end of the output (a ping summary, a JSON line),
// so the tail is kept.
const maxExecOutputBytes = 64 * 1024

// truncatedOutputNote is the first line of an output Exec cut, with the
// number of earlier bytes it dropped.
const truncatedOutputNote = "[exec output truncated: %d earlier bytes dropped]\n"

// ShellSession is an open interactive TTY exec session: reads yield the
// terminal output, writes go to stdin, Resize sets the PTY size. The caller
// closes it.
type ShellSession interface {
	io.Reader
	io.Writer
	// Resize sets the remote PTY to rows x cols.
	Resize(ctx context.Context, rows, cols uint) error
	io.Closer
}

// execShellSession is a ShellSession over the daemon's hijacked TTY exec
// connection, a single unframed stream.
type execShellSession struct {
	api    client.APIClient
	execID string
	hijack client.HijackedResponse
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

// Close closes the hijacked connection.
func (s *execShellSession) Close() error {
	s.hijack.Close()
	return nil
}

// Exec runs argv to completion inside a running container and returns its exit
// code and combined output, at most its last maxExecOutputBytes behind a
// truncatedOutputNote line. ctx bounds the whole run: once it is done the
// connection is closed and ctx's error returned.
func (c *Client) Exec(ctx context.Context, id string, argv []string) (int, string, error) {
	created, err := c.api.ExecCreate(ctx, id, client.ExecCreateOptions{
		Cmd:          argv,
		AttachStdout: true,
		AttachStderr: true,
	})
	if err != nil {
		return 0, "", fmt.Errorf("create exec in %s: %w", id, err)
	}
	attached, err := c.api.ExecAttach(ctx, created.ID, client.ExecAttachOptions{})
	if err != nil {
		return 0, "", fmt.Errorf("attach exec in %s: %w", id, err)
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
	code, err := c.waitExecExit(ctx, created.ID)
	if err != nil {
		return 0, "", fmt.Errorf("inspect exec in %s: %w", id, err)
	}
	logging.Trace(ctx, nil, "exec completed", "container_id", id, "exit_code", code)
	return code, out.String(), nil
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
		case <-time.After(execExitPoll):
		}
	}
}

// OpenShell starts argv as a TTY exec session with stdin attached and returns
// as soon as it is attached.
func (c *Client) OpenShell(ctx context.Context, id string, argv []string) (ShellSession, error) {
	created, err := c.api.ExecCreate(ctx, id, client.ExecCreateOptions{
		Cmd:          argv,
		TTY:          true,
		AttachStdin:  true,
		AttachStdout: true,
		AttachStderr: true,
	})
	if err != nil {
		return nil, fmt.Errorf("create shell exec in %s: %w", id, err)
	}
	attached, err := c.api.ExecAttach(ctx, created.ID, client.ExecAttachOptions{TTY: true})
	if err != nil {
		return nil, fmt.Errorf("attach shell exec in %s: %w", id, err)
	}
	logging.Trace(ctx, nil, "opened interactive shell", "container_id", id)
	return &execShellSession{api: c.api, execID: created.ID, hijack: attached.HijackedResponse}, nil
}

// OpenBridge starts argv, a byte bridge such as socat, as an exec session
// without a TTY, as user (a name or uid[:gid] known in the container) or
// the image's default user when empty, and returns as soon as it is
// attached. Without a TTY, ending the session's stdin is an EOF the bridge
// sees, so it exits when the session closes; a TTY exec outlives its
// connection.
func (c *Client) OpenBridge(ctx context.Context, id, user string, argv []string) (ShellSession, error) {
	created, err := c.api.ExecCreate(ctx, id, client.ExecCreateOptions{
		User:         user,
		Cmd:          argv,
		AttachStdin:  true,
		AttachStdout: true,
		AttachStderr: true,
	})
	if err != nil {
		return nil, fmt.Errorf("create bridge exec in %s: %w", id, err)
	}
	attached, err := c.api.ExecAttach(ctx, created.ID, client.ExecAttachOptions{})
	if err != nil {
		return nil, fmt.Errorf("attach bridge exec in %s: %w", id, err)
	}
	logging.Trace(ctx, nil, "opened bridge", "container_id", id, "user", user)

	// Without a TTY the output is framed; one pipe carries stdout and stderr
	pr, pw := io.Pipe()
	go func() {
		_, err := stdcopy.StdCopy(pw, pw, attached.Reader)
		pw.CloseWithError(err)
	}()
	return &bridgeSession{out: pr, hijack: attached.HijackedResponse}, nil
}

// bridgeSession is a ShellSession over the daemon's hijacked exec
// connection without a TTY: reads yield stdout and stderr, unframed.
type bridgeSession struct {
	out    *io.PipeReader
	hijack client.HijackedResponse
}

// Read reads the bridge's output.
func (s *bridgeSession) Read(p []byte) (int, error) { return s.out.Read(p) }

// Write sends input to the bridge's stdin.
func (s *bridgeSession) Write(p []byte) (int, error) { return s.hijack.Conn.Write(p) }

// Resize does nothing: a bridge has no terminal.
func (s *bridgeSession) Resize(context.Context, uint, uint) error { return nil }

// Close ends the bridge's stdin, which the daemon passes on as EOF, then
// closes the connection and the output.
func (s *bridgeSession) Close() error {
	_ = s.hijack.CloseWrite()
	s.hijack.Close()
	return s.out.Close()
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
