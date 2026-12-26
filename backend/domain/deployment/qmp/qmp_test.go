package qmp

import (
	"bufio"
	"bytes"
	"errors"
	"log/slog"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"heracles/backend/logging"
)

const (
	greeting        = `{"QMP":{"version":{},"capabilities":[]}}`
	stopEvent       = `{"event":"STOP","timestamp":{"seconds":1,"microseconds":0}}`
	resumeEvent     = `{"event":"RESUME","timestamp":{"seconds":2,"microseconds":0}}`
	capabilitiesReq = `{"execute":"qmp_capabilities"}`
)

// hmpRequest is the wire form of a human-monitor-command request for line.
func hmpRequest(line string) string {
	return `{"arguments":{"command-line":"` + line + `"},"execute":"human-monitor-command"}`
}

// fakeServer runs a scripted QMP server on the far end of a pipe. It writes
// hello (when non-empty), then for each entry of replies reads one request
// line and writes that entry's lines. It returns the client and a function
// that closes the pipe and returns the request lines the server received.
func fakeServer(t *testing.T, hello string, replies ...[]string) (*Client, func() []string) {
	t.Helper()
	client, server := net.Pipe()
	received := make(chan string, len(replies))
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer close(received)
		defer func() { _ = server.Close() }()
		if hello != "" {
			if _, err := server.Write([]byte(hello + "\n")); err != nil {
				return
			}
		}
		r := bufio.NewReader(server)
		for _, lines := range replies {
			req, err := r.ReadString('\n')
			if err != nil {
				return
			}
			received <- strings.TrimSpace(req)
			for _, line := range lines {
				if _, err := server.Write([]byte(line + "\n")); err != nil {
					return
				}
			}
		}
	}()
	requests := func() []string {
		_ = client.Close()
		_ = server.Close()
		<-done
		var got []string
		for req := range received {
			got = append(got, req)
		}
		return got
	}
	t.Cleanup(func() { requests() })
	return New(client), requests
}

// within runs fn and fails the test when it does not return in two seconds.
func within(t *testing.T, fn func() error) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- fn() }()
	select {
	case err := <-done:
		return err
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for the qmp exchange")
		return nil
	}
}

// checkErr fails the test unless err is nil when want is empty, or contains
// every substring of want otherwise.
func checkErr(t *testing.T, err error, want []string) {
	t.Helper()
	if len(want) == 0 {
		if err != nil {
			t.Fatalf("err = %v, want nil", err)
		}
		return
	}
	if err == nil {
		t.Fatalf("err = nil, want one containing %q", want)
	}
	for _, s := range want {
		if !strings.Contains(err.Error(), s) {
			t.Fatalf("err = %v, want it to contain %q", err, s)
		}
	}
}

func TestNegotiate(t *testing.T) {
	cases := []struct {
		name         string
		hello        string
		replies      [][]string
		wantErr      []string
		wantRequests []string
	}{
		{
			name:         "greeting then accepted capabilities enters command mode",
			hello:        greeting,
			replies:      [][]string{{`{"return":{}}`}},
			wantRequests: []string{capabilitiesReq},
		},
		{
			name:    "first message without a QMP key is refused before any command",
			hello:   `{"not-qmp":true}`,
			wantErr: []string{"no QMP greeting", `"{\"not-qmp\":true}"`},
		},
		{
			name:    "malformed greeting is refused, quoting the line",
			hello:   `{"QMP":`,
			wantErr: []string{"no QMP greeting", `"{\"QMP\":"`},
		},
		{
			name:         "rejected capabilities names the QMP error class and description",
			hello:        greeting,
			replies:      [][]string{{`{"error":{"class":"CommandNotFound","desc":"no such command"}}`}},
			wantErr:      []string{"qmp_capabilities", "CommandNotFound", "no such command"},
			wantRequests: []string{capabilitiesReq},
		},
		{
			name:         "connection closed before the capabilities reply is a read error",
			hello:        greeting,
			replies:      [][]string{nil},
			wantErr:      []string{"read reply to qmp_capabilities"},
			wantRequests: []string{capabilitiesReq},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client, requests := fakeServer(t, tc.hello, tc.replies...)
			err := within(t, func() error { return client.Negotiate(t.Context()) })
			checkErr(t, err, tc.wantErr)
			if got := requests(); !slices.Equal(got, tc.wantRequests) {
				t.Fatalf("requests = %q, want %q", got, tc.wantRequests)
			}
		})
	}
}

// TestNegotiateReportsWhatCameInsteadOfAGreeting checks a stream that does
// not open with a QMP greeting fails with ErrNoGreeting saying what came, bounded.
func TestNegotiateReportsWhatCameInsteadOfAGreeting(t *testing.T) {
	socatLine := `2026/12/15 10:00:00 socat[42] E connect(5, AF=1 "/run/qemu-runner/qmp.sock", 27): No such file or directory`
	cases := []struct {
		name    string
		hello   string
		wantErr []string
	}{
		{"socat's error line", socatLine, []string{"no QMP greeting", "socat[42] E connect", "No such file or directory"}},
		{"empty stream", "", []string{"no QMP greeting", "EOF"}},
		{"line longer than the bound", strings.Repeat("x", maxGreetingBytes+1024), []string{"no QMP greeting", "buffer full"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client, requests := fakeServer(t, tc.hello)
			err := within(t, func() error { return client.Negotiate(t.Context()) })
			if !errors.Is(err, ErrNoGreeting) {
				t.Fatalf("err = %v, want ErrNoGreeting", err)
			}
			checkErr(t, err, tc.wantErr)
			if len(err.Error()) > 2*maxQuotedBytes {
				t.Fatalf("err is %d bytes long, want the quote bounded near %d", len(err.Error()), maxQuotedBytes)
			}
			if got := requests(); len(got) != 0 {
				t.Fatalf("requests = %q, want none before a greeting", got)
			}
		})
	}
}

// TestNegotiateKeepsTrafficBufferedPastTheGreeting checks the replies that
// arrive in the same read as the greeting line still reach the decoder, and
// later command traffic decodes as usual.
func TestNegotiateKeepsTrafficBufferedPastTheGreeting(t *testing.T) {
	client, requests := fakeServer(t, greeting+"\r\n"+`{"return":{}}`, nil, []string{stopEvent, `{"return":[]}`})
	err := within(t, func() error {
		if err := client.Negotiate(t.Context()); err != nil {
			return err
		}
		_, err := client.Snapshots(t.Context())
		return err
	})
	checkErr(t, err, nil)
	if got, want := requests(), []string{capabilitiesReq, `{"execute":"query-block"}`}; !slices.Equal(got, want) {
		t.Fatalf("requests = %q, want %q", got, want)
	}
}

func TestSnapshot(t *testing.T) {
	cases := []struct {
		name    string
		reply   []string
		wantErr []string
	}{
		{"empty output succeeds", []string{`{"return":""}`}, nil},
		{"success after STOP and RESUME events", []string{stopEvent, resumeEvent, `{"return":""}`}, nil},
		{"HMP output is an error carrying the message", []string{`{"return":"Error: No block device supports snapshots\r\n"}`}, []string{"savevm episode", "No block device supports snapshots"}},
		{"QMP error object names class and description", []string{`{"error":{"class":"GenericError","desc":"boom"}}`}, []string{"human-monitor-command", "GenericError", "boom"}},
		{"non-string return is a decode error", []string{`{"return":{"unexpected":true}}`}, []string{"decode reply to human-monitor-command"}},
		{"response without return or error succeeds", []string{`{}`}, nil},
		{"connection closed after the request is a read error", nil, []string{"read reply to human-monitor-command"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client, requests := fakeServer(t, "", tc.reply)
			checkErr(t, within(t, func() error { return client.Snapshot(t.Context(), "episode") }), tc.wantErr)
			if got := requests(); !slices.Equal(got, []string{hmpRequest("savevm episode")}) {
				t.Fatalf("requests = %q, want one savevm", got)
			}
		})
	}
}

// TestRestore checks a snapshot is looked up before loadvm, which stops the guest,
// is sent: a name the guest does not hold is ErrSnapshotNotFound and leaves the
// guest alone, and a loadvm QEMU fails is ErrRestoreFailed.
func TestRestore(t *testing.T) {
	const listed = `{"return":[{"inserted":{"image":{"snapshots":[{"name":"episode","date-sec":5,"vm-state-size":7},{"name":"disk-only","date-sec":5,"vm-state-size":0}]}}}]}`
	query, load := `{"execute":"query-block"}`, hmpRequest("loadvm episode")
	cases := []struct {
		name         string
		snapshot     string
		replies      [][]string
		wantErr      error
		wantText     []string
		wantRequests []string
	}{
		{"loads", "episode", [][]string{{listed}, {stopEvent, resumeEvent, `{"return":""}`}}, nil, nil, []string{query, load}},
		{"unknown name", "typo", [][]string{{listed}, {`{"return":""}`}}, ErrSnapshotNotFound, []string{`"typo"`}, []string{query}},
		{"no guest state", "disk-only", [][]string{{listed}, {`{"return":""}`}}, ErrSnapshotNotFound, nil, []string{query}},
		{"QEMU fails", "episode", [][]string{{listed}, {stopEvent, `{"return":"Error: bad device state"}`}}, ErrRestoreFailed, []string{"episode", "bad device state"}, []string{query, load}},
		{"QMP error", "episode", [][]string{{listed}, {`{"error":{"class":"GenericError","desc":"boom"}}`}}, ErrRestoreFailed, []string{"boom"}, []string{query, load}},
		{"no answer", "episode", [][]string{{listed}, nil}, ErrRestoreFailed, []string{"read reply"}, []string{query, load}},
		{"list fails", "episode", [][]string{{`{"error":{"class":"GenericError","desc":"boom"}}`}, {`{"return":""}`}}, errAny, []string{"query-block", "boom"}, []string{query}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client, requests := fakeServer(t, "", tc.replies...)
			err := within(t, func() error { return client.Restore(t.Context(), tc.snapshot) })
			if (err == nil) != (tc.wantErr == nil) || (tc.wantErr != errAny && !errors.Is(err, tc.wantErr)) { //nolint:errorlint // errAny is this table's own mark
				t.Fatalf("Restore = %v, want %v", err, tc.wantErr)
			}
			for _, want := range tc.wantText {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("Restore = %v, want %q named", err, want)
				}
			}
			if got := requests(); !slices.Equal(got, tc.wantRequests) {
				t.Fatalf("requests = %q, want %q", got, tc.wantRequests)
			}
		})
	}
}

// errAny marks a test case that accepts any error.
var errAny = errors.New("any error")

// TestCheckName checks the names QEMU's monitor would not read as one literal
// word, and those it would take for an id, are refused as ErrInvalidName.
func TestCheckName(t *testing.T) {
	refused := map[string]string{
		"empty":         "",
		"inner space":   "two words",
		"trailing tab":  "episode\t",
		"newline":       "episode\ninfo status",
		"control byte":  "epi\x01sode",
		"leading quote": `"episode"`,
		"unicode space": "epi\u00a0sode",
		"digits":        "12",
	}
	for label, name := range refused {
		if err := CheckName(name); !errors.Is(err, ErrInvalidName) {
			t.Errorf("%s: CheckName(%q) = %v, want ErrInvalidName", label, name, err)
		}
	}
	for _, name := range []string{"episode", `ep"1`, "1a", "e-1.2"} {
		if err := CheckName(name); err != nil {
			t.Errorf("CheckName(%q) = %v, want it accepted", name, err)
		}
	}
}

func TestSnapshotAcceptsAQuoteInsideTheName(t *testing.T) {
	client, requests := fakeServer(t, "", []string{`{"return":""}`})
	checkErr(t, within(t, func() error { return client.Snapshot(t.Context(), `ep"1`) }), nil)
	want := `{"arguments":{"command-line":"savevm ep\"1"},"execute":"human-monitor-command"}`
	if got := requests(); !slices.Equal(got, []string{want}) {
		t.Fatalf("requests = %q, want [%q]", got, want)
	}
}

func TestSendFailsOnAClosedStream(t *testing.T) {
	client, server := net.Pipe()
	_ = server.Close()
	t.Cleanup(func() { _ = client.Close() })
	err := within(t, func() error { return New(client).Snapshot(t.Context(), "episode") })
	checkErr(t, err, []string{"send human-monitor-command"})
}

// TestCommandsTraceThroughTheContextLogger checks each command, its reply and
// a skipped event are traced on the logger the context carries.
func TestCommandsTraceThroughTheContextLogger(t *testing.T) {
	var out bytes.Buffer
	ctx := logging.IntoContext(t.Context(), slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: logging.LevelTrace})))
	client, _ := fakeServer(t, "", []string{stopEvent, `{"return":""}`})
	if err := within(t, func() error { return client.Snapshot(ctx, "episode") }); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"qmp command sent", "qmp event skipped", "event=STOP", "qmp reply received", "failed=false"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("trace = %q, want %q", out.String(), want)
		}
	}
}

// queryBlockReply is a query-block reply as QEMU sends it for a vm node: a
// virtio disk on the temporary snapshot=on overlay holding two snapshots
// (its backing disk holds one of its own, which is not the guest's), a USB
// stick on its own overlay holding the same two without guest state, and an
// empty CD drive.
const queryBlockReply = `{"return":[` +
	`{"io-status":"ok","device":"","locked":false,"removable":false,"qdev":"/machine/peripheral-anon/device[0]/virtio-backend","type":"unknown",` +
	`"inserted":{"ro":false,"drv":"qcow2","file":"/var/tmp/vl.Xq3b1Z","node-name":"#block380",` +
	`"image":{"virtual-size":10737418240,"filename":"/var/tmp/vl.Xq3b1Z","format":"qcow2","actual-size":1052672,"backing-filename":"/vm/vyos.qcow2",` +
	`"snapshots":[` +
	`{"icount":0,"vm-clock-nsec":120000000,"name":"before","date-sec":1765700000,"date-nsec":500000000,"vm-clock-sec":12,"id":"1","vm-state-size":284716544},` +
	`{"icount":0,"vm-clock-nsec":0,"name":"after","date-sec":1765700300,"date-nsec":0,"vm-clock-sec":300,"id":"2","vm-state-size":301989888}],` +
	`"backing-image":{"virtual-size":10737418240,"filename":"/vm/vyos.qcow2","format":"qcow2",` +
	`"snapshots":[{"name":"factory","date-sec":1700000000,"date-nsec":0,"id":"1","vm-state-size":0,"vm-clock-sec":0,"vm-clock-nsec":0}]}}}},` +
	`{"io-status":"ok","device":"usbstick","locked":false,"removable":false,"type":"unknown",` +
	`"inserted":{"ro":false,"drv":"qcow2","file":"/var/tmp/vl.P9kd2A","image":{"filename":"/var/tmp/vl.P9kd2A","format":"qcow2",` +
	`"snapshots":[` +
	`{"name":"before","date-sec":1765700000,"date-nsec":500000000,"id":"1","vm-state-size":0,"vm-clock-sec":12,"vm-clock-nsec":120000000},` +
	`{"name":"after","date-sec":1765700300,"date-nsec":0,"id":"2","vm-state-size":0,"vm-clock-sec":300,"vm-clock-nsec":0}]}}},` +
	`{"device":"ide1-cd0","locked":false,"removable":true,"tray_open":false,"type":"unknown"}]}`

// TestSnapshots checks query-block is sent and its top images' snapshots
// come back once per name, newest first, from the disk holding the guest
// state; a backing image's snapshots and a drive without medium
// are left out, and a QMP error fails the call.
func TestSnapshots(t *testing.T) {
	client, requests := fakeServer(t, "", []string{stopEvent, queryBlockReply})
	got, err := client.Snapshots(t.Context())
	if err != nil {
		t.Fatalf("Snapshots: %v", err)
	}
	want := []SnapshotInfo{
		{Name: "after", Taken: time.Unix(1765700300, 0).UTC(), SizeBytes: 301989888},
		{Name: "before", Taken: time.Unix(1765700000, 500000000).UTC(), SizeBytes: 284716544},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("Snapshots = %+v, want %+v", got, want)
	}
	if reqs := requests(); !slices.Equal(reqs, []string{`{"execute":"query-block"}`}) {
		t.Fatalf("requests = %q, want one query-block", reqs)
	}

	t.Run("none", func(t *testing.T) {
		client, _ := fakeServer(t, "", []string{`{"return":[{"device":"","inserted":{"image":{"filename":"/var/tmp/vl.a"}}}]}`})
		got, err := client.Snapshots(t.Context())
		if err != nil || len(got) != 0 {
			t.Fatalf("Snapshots = %+v, %v, want none", got, err)
		}
	})
	t.Run("same date sorts by name", func(t *testing.T) {
		client, _ := fakeServer(t, "", []string{`{"return":[{"inserted":{"image":{"snapshots":[{"name":"b","date-sec":5,"vm-state-size":1},{"name":"a","date-sec":5,"vm-state-size":1}]}}}]}`})
		got, err := client.Snapshots(t.Context())
		if err != nil || len(got) != 2 || got[0].Name != "a" {
			t.Fatalf("Snapshots = %+v, %v, want a then b", got, err)
		}
	})
	t.Run("qmp error", func(t *testing.T) {
		client, _ := fakeServer(t, "", []string{`{"error":{"class":"GenericError","desc":"boom"}}`})
		_, err := client.Snapshots(t.Context())
		checkErr(t, err, []string{"qmp query-block", "boom"})
	})
	t.Run("undecodable reply", func(t *testing.T) {
		client, _ := fakeServer(t, "", []string{`{"return":{"not":"a list"}}`})
		_, err := client.Snapshots(t.Context())
		checkErr(t, err, []string{"decode reply to query-block"})
	})
}
