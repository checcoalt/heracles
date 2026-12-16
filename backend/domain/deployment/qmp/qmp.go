// Package qmp is a minimal client for QEMU's QMP control protocol. It saves
// and loads a vm node's full guest state by name over a stream already
// bridged onto the node's QMP socket.
package qmp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"heracles/backend/logging"
)

// ErrNoGreeting reports a stream whose first line is not QEMU's greeting:
// the bridge's own complaint (socat could not connect), or nothing at all.
// Negotiate returns it as a *GreetingError.
var ErrNoGreeting = errors.New("qmp: no QMP greeting")

// GreetingError is the ErrNoGreeting failure of Negotiate, with the line
// that came instead, for a caller that tells socat's complaints apart.
type GreetingError struct {
	// Line is the stream's first line, trimmed, at most maxGreetingBytes
	// long; empty when the stream ended before any output.
	Line string
	// problem says what is wrong with Line, for Error.
	problem string
}

// Error names ErrNoGreeting, the problem and, when there is one, the line,
// quoted and cut to maxQuotedBytes.
func (e *GreetingError) Error() string {
	if e.Line == "" {
		return ErrNoGreeting.Error() + ": " + e.problem
	}
	return ErrNoGreeting.Error() + ": " + e.problem + " " + quote(e.Line)
}

// Is reports target as ErrNoGreeting, so errors.Is sees the sentinel.
func (e *GreetingError) Is(target error) bool { return target == ErrNoGreeting }

const (
	// maxGreetingBytes bounds the first line read for the greeting, which
	// QEMU keeps to a few hundred bytes.
	maxGreetingBytes = 64 << 10
	// maxQuotedBytes bounds how much of an unexpected first line an error
	// quotes.
	maxQuotedBytes = 200
)

// Client drives one QMP session over a byte stream. It is not safe for
// concurrent use: QMP answers commands in order on a single stream.
type Client struct {
	enc *json.Encoder
	// in is shared by the greeting's line read and dec, so bytes read past
	// the greeting line still reach the decoder.
	in  *bufio.Reader
	dec *json.Decoder
}

// New wraps rw, an open stream onto a QMP socket, as a Client. Call
// Negotiate before any other method.
func New(rw io.ReadWriter) *Client {
	in := bufio.NewReader(rw)
	return &Client{enc: json.NewEncoder(rw), in: in, dec: json.NewDecoder(in)}
}

// Negotiate reads QEMU's greeting and enters command mode with
// qmp_capabilities. It fails with ErrNoGreeting, quoting what came instead,
// when the first line is not a QMP greeting, and otherwise when QEMU
// rejects the handshake.
func (c *Client) Negotiate(ctx context.Context) error {
	if err := c.readGreeting(); err != nil {
		return err
	}
	return c.execute(ctx, "qmp_capabilities", nil, nil)
}

// Snapshot saves the guest's running state (RAM and devices) under name
// with HMP savevm. It fails on an invalid name, a QMP error, or any HMP
// output, which is how savevm reports a failure.
func (c *Client) Snapshot(ctx context.Context, name string) error {
	return c.snapshotCommand(ctx, "savevm", name)
}

// Restore replaces the guest's running state with the snapshot saved under
// name, with HMP loadvm. It fails like Snapshot.
func (c *Client) Restore(ctx context.Context, name string) error {
	return c.snapshotCommand(ctx, "loadvm", name)
}

// SnapshotInfo is one snapshot of the guest: its name, when it was written
// (by the host's clock), and the size of the saved guest state, 0 when
// QEMU reports none.
type SnapshotInfo struct {
	Name      string
	Taken     time.Time
	SizeBytes int64
}

// blockInfo is the part of one query-block entry Snapshots reads: the
// internal snapshots of the image on top of its device, absent for a device
// with no medium.
type blockInfo struct {
	Inserted *struct {
		Image struct {
			Snapshots []struct {
				Name        string `json:"name"`
				DateSec     int64  `json:"date-sec"`
				DateNsec    int64  `json:"date-nsec"`
				VMStateSize int64  `json:"vm-state-size"`
			} `json:"snapshots"`
		} `json:"image"`
	} `json:"inserted"`
}

// Snapshots lists the guest's snapshots, newest first (then by name), from
// query-block. savevm writes one snapshot on every writable disk and the
// guest state on one of them, so a name met on several disks is listed once,
// with its largest guest-state size and latest date.
func (c *Client) Snapshots(ctx context.Context) ([]SnapshotInfo, error) {
	var blocks []blockInfo
	if err := c.execute(ctx, "query-block", nil, &blocks); err != nil {
		return nil, err
	}
	byName := make(map[string]SnapshotInfo)
	for _, b := range blocks {
		if b.Inserted == nil {
			continue
		}
		for _, sn := range b.Inserted.Image.Snapshots {
			info := byName[sn.Name]
			info.Name = sn.Name
			if taken := time.Unix(sn.DateSec, sn.DateNsec).UTC(); taken.After(info.Taken) {
				info.Taken = taken
			}
			info.SizeBytes = max(info.SizeBytes, sn.VMStateSize)
			byName[sn.Name] = info
		}
	}
	out := make([]SnapshotInfo, 0, len(byName))
	for _, info := range byName {
		out = append(out, info)
	}
	slices.SortFunc(out, func(a, b SnapshotInfo) int {
		if c := b.Taken.Compare(a.Taken); c != 0 {
			return c
		}
		return strings.Compare(a.Name, b.Name)
	})
	return out, nil
}

// snapshotCommand runs the HMP snapshot command verb on name and turns
// non-empty output into an error.
func (c *Client) snapshotCommand(ctx context.Context, verb, name string) error {
	if err := checkSnapshotName(name); err != nil {
		return err
	}
	out, err := c.humanCommand(ctx, verb+" "+name)
	if err != nil {
		return err
	}
	if msg := strings.TrimSpace(out); msg != "" {
		return fmt.Errorf("qmp %s %s: %s", verb, name, msg)
	}
	return nil
}

// checkSnapshotName rejects a name HMP would not read as one literal
// argument: empty (savevm would pick a name of its own), holding a space or
// control character, or starting with a quote.
func checkSnapshotName(name string) error {
	if name == "" {
		return errors.New("qmp: snapshot name is empty")
	}
	if strings.HasPrefix(name, `"`) || strings.ContainsFunc(name, isSpaceOrControl) {
		return fmt.Errorf("qmp: snapshot name %q must be one word not starting with a quote", name)
	}
	return nil
}

// isSpaceOrControl reports whether r would split or corrupt an HMP argument.
func isSpaceOrControl(r rune) bool {
	return unicode.IsSpace(r) || unicode.IsControl(r)
}

// humanCommand runs line through human-monitor-command and returns the HMP
// text output.
func (c *Client) humanCommand(ctx context.Context, line string) (string, error) {
	var out string
	err := c.execute(ctx, "human-monitor-command", map[string]any{"command-line": line}, &out)
	return out, err
}

// readGreeting consumes the {"QMP": ...} line QEMU sends on connect. Any
// other first line, an over-long one or none is ErrNoGreeting quoting it.
func (c *Client) readGreeting() error {
	line, err := readLine(c.in, maxGreetingBytes)
	trimmed := string(bytes.TrimSpace(line))
	switch {
	case errors.Is(err, bufio.ErrBufferFull):
		return &GreetingError{Line: trimmed, problem: fmt.Sprintf("no line end within %d bytes:", maxGreetingBytes)}
	case trimmed == "" && err != nil:
		return &GreetingError{problem: fmt.Sprintf("the stream ended before any output (%v)", err)}
	}
	var greeting struct {
		QMP json.RawMessage `json:"QMP"`
	}
	if json.Unmarshal(line, &greeting) != nil || greeting.QMP == nil {
		return &GreetingError{Line: trimmed, problem: "the stream opened with"}
	}
	return nil
}

// readLine reads from r up to and including the next newline, or to the
// stream's end, with the read error. A line longer than limit is cut short
// with bufio.ErrBufferFull.
func readLine(r *bufio.Reader, limit int) ([]byte, error) {
	var line []byte
	for {
		chunk, err := r.ReadSlice('\n')
		line = append(line, chunk...)
		if len(line) > limit {
			return line, bufio.ErrBufferFull
		}
		if !errors.Is(err, bufio.ErrBufferFull) {
			return line, err
		}
	}
}

// quote returns line, cut to maxQuotedBytes, as a Go string literal, so
// control bytes and the cut stay visible.
func quote(line string) string {
	if len(line) > maxQuotedBytes {
		return strconv.Quote(line[:maxQuotedBytes] + "...")
	}
	return strconv.Quote(line)
}

// message is one QMP server message: an asynchronous event when Event is
// set, otherwise a command response carrying Return or Error.
type message struct {
	Event  string          `json:"event"`
	Return json.RawMessage `json:"return"`
	Error  *struct {
		Class string `json:"class"`
		Desc  string `json:"desc"`
	} `json:"error"`
}

// execute sends one QMP command and decodes its return value into out when
// out is non-nil. A QMP error object becomes a Go error.
func (c *Client) execute(ctx context.Context, command string, arguments map[string]any, out any) error {
	logging.Trace(ctx, nil, "qmp command sent", "command", command, "arguments", arguments)
	req := map[string]any{"execute": command}
	if arguments != nil {
		req["arguments"] = arguments
	}
	if err := c.enc.Encode(req); err != nil {
		return fmt.Errorf("qmp: send %s: %w", command, err)
	}
	resp, err := c.readResponse(ctx, command)
	if err != nil {
		return err
	}
	logging.Trace(ctx, nil, "qmp reply received", "command", command, "failed", resp.Error != nil)
	if resp.Error != nil {
		return fmt.Errorf("qmp %s: %s: %s", command, resp.Error.Class, resp.Error.Desc)
	}
	if out != nil && len(resp.Return) > 0 {
		if err := json.Unmarshal(resp.Return, out); err != nil {
			return fmt.Errorf("qmp: decode reply to %s: %w", command, err)
		}
	}
	return nil
}

// readResponse reads messages until the response to command, skipping the
// asynchronous events QEMU interleaves (savevm and loadvm emit STOP first).
func (c *Client) readResponse(ctx context.Context, command string) (message, error) {
	for {
		var msg message
		if err := c.dec.Decode(&msg); err != nil {
			return message{}, fmt.Errorf("qmp: read reply to %s: %w", command, err)
		}
		if msg.Event == "" {
			return msg, nil
		}
		logging.Trace(ctx, nil, "qmp event skipped", "command", command, "event", msg.Event)
	}
}
