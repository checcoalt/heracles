// Package qmp is a minimal client for QEMU's QMP control protocol. It saves
// and loads a vm node's full guest state by name over a stream already
// bridged onto the node's QMP socket.
package qmp

import (
	"bufio"
	"bytes"
	"cmp"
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

var (
	// ErrNoGreeting reports a stream whose first line is not QEMU's greeting,
	// or that ended without one: the bridge could not connect, or QEMU serves
	// another client.
	ErrNoGreeting = errors.New("qmp: no QMP greeting")
	// ErrInvalidName reports a snapshot name CheckName refuses.
	ErrInvalidName = errors.New("invalid snapshot name")
	// ErrSnapshotNotFound reports the restore of a snapshot the guest does not
	// hold; the guest runs on.
	ErrSnapshotNotFound = errors.New("snapshot not found")
	// ErrRestoreFailed reports a loadvm that failed or gave no answer, which may
	// leave the guest stopped, its state half loaded.
	ErrRestoreFailed = errors.New("the snapshot was not restored")
)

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
	in := bufio.NewReaderSize(rw, maxGreetingBytes)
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

// Snapshot saves the guest's running state (RAM and devices) under name,
// which CheckName accepts, with HMP savevm. It fails on a QMP error or any HMP
// output, which is how savevm reports a failure.
func (c *Client) Snapshot(ctx context.Context, name string) error {
	complaint, err := c.humanCommand(ctx, "savevm "+name)
	if err == nil && complaint != "" {
		err = fmt.Errorf("savevm %s: %s", name, complaint)
	}
	return err
}

// Restore replaces the guest's running state with the snapshot saved under
// name, with HMP loadvm. loadvm stops the guest before it looks for the
// snapshot, so one Snapshots does not list is ErrSnapshotNotFound before QEMU
// is asked. From loadvm on, any failure is ErrRestoreFailed: HMP output, which is how
// loadvm reports one, a QMP error or a lost answer.
func (c *Client) Restore(ctx context.Context, name string) error {
	held, err := c.Snapshots(ctx)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(held, func(s SnapshotInfo) bool { return s.Name == name }) {
		return fmt.Errorf("%w: %q", ErrSnapshotNotFound, name)
	}
	complaint, err := c.humanCommand(ctx, "loadvm "+name)
	switch {
	case err != nil:
		return fmt.Errorf("%w: %w", ErrRestoreFailed, err)
	case complaint != "":
		return fmt.Errorf("%w: loadvm %s: %s", ErrRestoreFailed, name, complaint)
	}
	return nil
}

// SnapshotInfo is one snapshot of the guest: its name, when it was written
// (by the host's clock), and the size of the saved guest state.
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
// query-block. savevm writes one snapshot on every writable disk and the guest
// state, without which loadvm refuses it, on one of them: that one is listed.
func (c *Client) Snapshots(ctx context.Context) ([]SnapshotInfo, error) {
	var blocks []blockInfo
	if err := c.execute(ctx, "query-block", nil, &blocks); err != nil {
		return nil, err
	}
	var out []SnapshotInfo
	for _, b := range blocks {
		if b.Inserted == nil {
			continue
		}
		for _, sn := range b.Inserted.Image.Snapshots {
			if sn.VMStateSize > 0 {
				out = append(out, SnapshotInfo{Name: sn.Name, Taken: time.Unix(sn.DateSec, sn.DateNsec).UTC(), SizeBytes: sn.VMStateSize})
			}
		}
	}
	slices.SortFunc(out, func(a, b SnapshotInfo) int {
		return cmp.Or(b.Taken.Compare(a.Taken), strings.Compare(a.Name, b.Name))
	})
	return out, nil
}

// CheckName refuses, as ErrInvalidName, a snapshot name HMP would not read as
// one literal argument: empty (savevm would pick a name of its own), holding a
// space or control character, or starting with a quote. It also refuses one made
// only of digits, since loadvm would take the disks of the snapshot with that id.
func CheckName(name string) error {
	if name == "" || strings.HasPrefix(name, `"`) ||
		strings.ContainsFunc(name, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return fmt.Errorf("%w %q: it must be one word not starting with a quote", ErrInvalidName, name)
	}
	if strings.Trim(name, "0123456789") == "" {
		return fmt.Errorf("%w %q: it is all digits, which QEMU takes for a snapshot's id; use a name with a letter", ErrInvalidName, name)
	}
	return nil
}

// humanCommand runs line through human-monitor-command and returns the HMP
// text output, trimmed.
func (c *Client) humanCommand(ctx context.Context, line string) (string, error) {
	var out string
	err := c.execute(ctx, "human-monitor-command", map[string]any{"command-line": line}, &out)
	return strings.TrimSpace(out), err
}

// readGreeting consumes the {"QMP": ...} line QEMU sends on connect. Any
// other first line is ErrNoGreeting quoting it, and an over-long one or none is
// ErrNoGreeting with the read's error, which holds the bridge's own complaint.
func (c *Client) readGreeting() error {
	line, err := c.in.ReadSlice('\n')
	if err != nil {
		return fmt.Errorf("%w: %w", ErrNoGreeting, err)
	}
	var greeting struct {
		QMP json.RawMessage `json:"QMP"`
	}
	if json.Unmarshal(line, &greeting) != nil || greeting.QMP == nil {
		return fmt.Errorf("%w: the stream opened with %s", ErrNoGreeting, quote(string(bytes.TrimSpace(line))))
	}
	return nil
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
