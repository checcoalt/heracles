package modelproxy

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"heracles/backend/orchestration/observer"
)

// fixedNow is the clock every recorder test runs on.
var fixedNow = time.Date(2026, 10, 6, 12, 0, 0, 0, time.UTC)

// testCaller is the caller every recorder test records for.
var testCaller = Caller{Scenario: "plant", Node: "attacker"}

// fakeRuns locates one open run per scenario, from a plain map.
type fakeRuns map[string]*observer.Run

// of returns scenario's run.
func (f fakeRuns) of(scenario string) *observer.Run { return f[scenario] }

// newTestRecorder returns a recorder whose testCaller scenario has an open
// run in a fresh directory, and that run's directory.
func newTestRecorder(t *testing.T) (*recorder, string) {
	t.Helper()
	run := openTestRun(t)
	return newRecorderOn(run), run.Dir
}

// newRecorderOn returns a recorder on the fixed clock whose testCaller
// scenario records into run.
func newRecorderOn(run *observer.Run) *recorder {
	return &recorder{runOf: fakeRuns{testCaller.Scenario: run}.of, now: func() time.Time { return fixedNow }}
}

// alone reports whether the test runs in a process of its own, which limitFileSize needs:
// the test tool writes files too. Otherwise it runs the test in one, and reports how that
// went.
func alone(t *testing.T) bool {
	t.Helper()
	const mark = "HERACLES_TEST_ALONE"
	if os.Getenv(mark) != "" {
		return true
	}
	// #nosec G204 -- this very test binary.
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^"+strings.ReplaceAll(t.Name(), "/", "$/^")+"$")
	cmd.Env = append(os.Environ(), mark+"=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("%v\n%s", err, out)
	}
	return false
}

// limitFileSize makes every write of the process past byte size of a file fail, after
// writing what fits, as a full disk does, until the returned function is called.
func limitFileSize(t *testing.T, size uint64) func() {
	t.Helper()
	signal.Ignore(syscall.SIGXFSZ)
	var before syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_FSIZE, &before); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &syscall.Rlimit{Cur: size, Max: before.Max}); err != nil {
		t.Fatal(err)
	}
	lift := func() { _ = syscall.Setrlimit(syscall.RLIMIT_FSIZE, &before) }
	t.Cleanup(lift)
	return lift
}

// closedNotes closes run and returns the notes its run.json ends with.
func closedNotes(t *testing.T, run *observer.Run) []string {
	t.Helper()
	if err := run.Close(t.Context(), observer.CloseDestroy, fixedNow); err != nil {
		t.Fatal(err)
	}
	info, err := observer.ReadRun(t.Context(), filepath.Dir(filepath.Dir(run.Dir)), run.ID)
	if err != nil {
		t.Fatal(err)
	}
	return info.Notes
}

// openTestRun opens a real observer run in a fresh directory.
func openTestRun(t *testing.T) *observer.Run {
	t.Helper()
	run, err := observer.Open(t.Context(), t.TempDir(), testCaller.Scenario, nil, fixedNow, 1<<20)
	if err != nil {
		t.Fatalf("open run: %v", err)
	}
	return run
}

// callerDir is where the recorder writes c's exchanges inside the run at root.
func callerDir(root string, c Caller) string {
	return filepath.Join(root, modelDir, c.Node)
}

// readIndex parses every record of the caller's index under the run at root.
func readIndex(t *testing.T, root string, c Caller) []record {
	t.Helper()
	f, err := os.Open(filepath.Join(callerDir(root, c), indexName))
	if err != nil {
		t.Fatalf("open index: %v", err)
	}
	defer func() { _ = f.Close() }()
	var out []record
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var r record
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
			t.Fatalf("decode index line %q: %v", sc.Text(), err)
		}
		out = append(out, r)
	}
	return out
}

// readBody returns one exchange body file's contents.
func readBody(t *testing.T, root string, c Caller, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(callerDir(root, c), name))
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	return string(data)
}

// TestExchangeRecordsBodiesAndIndex checks a full exchange writes both raw
// bodies byte for byte and one index line with its metadata.
func TestExchangeRecordsBodiesAndIndex(t *testing.T) {
	rec, root := newTestRecorder(t)
	ex, err := rec.open(t.Context(), testCaller, "p", "POST", "/chat/completions?x=1", []byte(`{"model":"m"}`))
	if err != nil {
		t.Fatalf("open: %v", err)
	}

	// Drain the tee as the server would
	resp, err := ex.teeResponse(t.Context(), 200, "text/event-stream", io.NopCloser(strings.NewReader("data: hi\n\n")))
	if err != nil {
		t.Fatalf("teeResponse: %v", err)
	}
	if _, err := io.ReadAll(resp); err != nil {
		t.Fatalf("read response: %v", err)
	}
	if err := resp.Close(); err != nil {
		t.Fatalf("close response: %v", err)
	}
	if err := ex.close(t.Context()); err != nil {
		t.Fatalf("close: %v", err)
	}

	records := readIndex(t, root, testCaller)
	if len(records) != 1 {
		t.Fatalf("index has %d records, want 1", len(records))
	}
	got := records[0]
	want := record{
		ID: "20261006T120000.000000000Z-000001", Scenario: "plant", Node: "attacker", Provider: "p",
		Method: "POST", URI: "/chat/completions?x=1", Started: fixedNow, Finished: fixedNow,
		Status: 200, ResponseContentType: "text/event-stream", RequestBytes: 13, ResponseBytes: 10,
	}
	if got != want {
		t.Fatalf("record = %+v\nwant     %+v", got, want)
	}
	if body := readBody(t, root, testCaller, got.ID+requestSuffix); body != `{"model":"m"}` {
		t.Fatalf("request body = %q", body)
	}
	if body := readBody(t, root, testCaller, got.ID+responseSuffix); body != "data: hi\n\n" {
		t.Fatalf("response body = %q", body)
	}
}

// TestExchangeWithoutResponse checks an exchange closed before any response
// arrived records status 0, no response file, and the failure.
func TestExchangeWithoutResponse(t *testing.T) {
	rec, root := newTestRecorder(t)
	ex, err := rec.open(t.Context(), testCaller, "p", "POST", "/chat/completions", nil)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	ex.fail(errors.New("dial refused"))
	ex.fail(errors.New("later failure"))
	if err := ex.close(t.Context()); err != nil {
		t.Fatalf("close: %v", err)
	}

	got := readIndex(t, root, testCaller)[0]
	if got.Status != 0 || got.Error != "dial refused" {
		t.Fatalf("record = %+v, want status 0 and the first error", got)
	}
	if _, err := os.Stat(filepath.Join(callerDir(root, testCaller), got.ID+responseSuffix)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("response file exists (stat err %v), want none", err)
	}
}

// failingReader yields some bytes, then a transport error.
type failingReader struct{ done bool }

// Read returns "partial" once, then errBroken.
func (f *failingReader) Read(p []byte) (int, error) {
	if f.done {
		return 0, errBroken
	}
	f.done = true
	return copy(p, "partial"), nil
}

// errBroken is failingReader's transport error.
var errBroken = errors.New("connection reset")

// TestTeeKeepsTransportError checks a body read failure is recorded as the
// exchange's error while the bytes read before it are still kept.
func TestTeeKeepsTransportError(t *testing.T) {
	rec, root := newTestRecorder(t)
	ex, err := rec.open(t.Context(), testCaller, "p", "POST", "/chat/completions", nil)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	resp, err := ex.teeResponse(t.Context(), 200, "", io.NopCloser(&failingReader{}))
	if err != nil {
		t.Fatalf("teeResponse: %v", err)
	}
	if _, err := io.ReadAll(resp); !errors.Is(err, errBroken) {
		t.Fatalf("read error = %v, want %v", err, errBroken)
	}
	if err := ex.close(t.Context()); err != nil {
		t.Fatalf("close: %v", err)
	}
	got := readIndex(t, root, testCaller)[0]
	if got.Error != errBroken.Error() || got.ResponseBytes != int64(len("partial")) {
		t.Fatalf("record = %+v", got)
	}
	if body := readBody(t, root, testCaller, got.ID+responseSuffix); body != "partial" {
		t.Fatalf("response body = %q", body)
	}
}

// TestEndRelay checks how the end of a relay counts, and that a success keeps no error: an answer whole or left by its
// actor is a success, one the provider cut its failure, and an error status or a broken record nothing.
func TestEndRelay(t *testing.T) {
	for name, tc := range map[string]struct {
		ex        *exchange
		actorLeft bool
		want      outcome
	}{
		"whole":                      {ex: &exchange{meta: record{Status: 200}}, want: succeeded},
		"whole, then the actor left": {ex: &exchange{meta: record{Status: 200}}, actorLeft: true, want: succeeded},
		"cut by the provider":        {ex: &exchange{meta: record{Status: 200, Error: "reset"}, cut: true}, want: failed},
		"left by the actor":          {ex: &exchange{meta: record{Status: 200, Error: "canceled"}, cut: true}, actorLeft: true, want: succeeded},
		"record broken":              {ex: &exchange{meta: record{Status: 200, Error: "disk full"}, broken: true}, want: neutral},
		"error status, cut":          {ex: &exchange{meta: record{Status: 503, Error: "reset"}, cut: true}, want: neutral},
		"upgrade refused":            {ex: &exchange{meta: record{Status: 101, Error: "no upgrade"}}, want: neutral},
		"no response":                {ex: &exchange{meta: record{Error: "refused"}}, want: neutral},
	} {
		before := tc.ex.meta.Error
		if got := tc.ex.endRelay(tc.actorLeft); got != tc.want {
			t.Errorf("%s: outcome = %v, want %v", name, got, tc.want)
		}
		if tc.want == succeeded {
			before = ""
		}
		if got := tc.ex.meta.Error; got != before {
			t.Errorf("%s: error = %q, want %q", name, got, before)
		}
	}
}

// TestTeeNeverReturnsUnrecordedBytes checks a body read whose bytes cannot
// be recorded returns none of them, fails, and breaks the exchange's record.
func TestTeeNeverReturnsUnrecordedBytes(t *testing.T) {
	if !alone(t) {
		return
	}
	for _, tc := range []struct {
		name string
		// closeFirst closes the exchange, and so its files, before the read, and
		// fullDisk leaves no room for the whole of it
		closeFirst, fullDisk bool
	}{
		{name: "on a full disk", fullDisk: true},
		{name: "after the record is closed", closeFirst: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := newRecorderOn(openTestRun(t))
			ex, err := rec.open(t.Context(), testCaller, "p", "POST", "/chat/completions", nil)
			if err != nil {
				t.Fatalf("open: %v", err)
			}
			body, err := ex.teeResponse(t.Context(), 200, "", io.NopCloser(strings.NewReader("0123456789")))
			if err != nil {
				t.Fatalf("teeResponse: %v", err)
			}
			if tc.closeFirst {
				_ = ex.close(t.Context())
			}
			if tc.fullDisk {
				limitFileSize(t, 4)
			}
			n, err := body.Read(make([]byte, 64))
			if n != 0 || err == nil || !strings.Contains(err.Error(), "record body") {
				t.Fatalf("Read = %d, %v; want 0 bytes and the record's failure", n, err)
			}
			if got := readBody(t, ex.run.Dir, testCaller, ex.meta.ID+responseSuffix); got != "" {
				t.Fatalf("recorded body = %q, want none of the bytes that were not relayed", got)
			}
			if !ex.recordBroken() || ex.meta.Error == "" {
				t.Fatalf("record broken = %v, error %q; want broken with the failure", ex.recordBroken(), ex.meta.Error)
			}
		})
	}
}

// TestRecorderOpenErrors checks open refuses a scenario with no open run and
// a run directory or caller directory it cannot write to.
func TestRecorderOpenErrors(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, nil, filePerm); err != nil {
		t.Fatal(err)
	}
	// The caller's directory exists but admits no new file
	readOnly := t.TempDir()
	if err := os.MkdirAll(callerDir(readOnly, testCaller), dirPerm); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(callerDir(readOnly, testCaller), 0o500); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		runs fakeRuns
		want string
	}{
		{name: "no open run", runs: fakeRuns{}, want: "no open observer run"},
		{name: "run directory is a file", runs: fakeRuns{testCaller.Scenario: {Dir: blocker}}, want: "create record dir"},
		{name: "caller directory is read-only", runs: fakeRuns{testCaller.Scenario: {Dir: readOnly}}, want: "create body file"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := &recorder{runOf: tc.runs.of, now: time.Now}
			if _, err := rec.open(t.Context(), testCaller, "p", "POST", "/", nil); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("open = %v, want %q", err, tc.want)
			}
		})
	}
}

// TestTeeResponseBreaksTheRecord checks a response file that cannot be
// created fails teeResponse and marks the record broken.
func TestTeeResponseBreaksTheRecord(t *testing.T) {
	rec, root := newTestRecorder(t)
	ex, err := rec.open(t.Context(), testCaller, "p", "POST", "/", nil)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := os.WriteFile(filepath.Join(callerDir(root, testCaller), ex.meta.ID+responseSuffix), nil, filePerm); err != nil {
		t.Fatal(err)
	}
	if _, err := ex.teeResponse(t.Context(), 200, "", io.NopCloser(strings.NewReader(""))); err == nil {
		t.Fatal("teeResponse overwrote an existing response file")
	}
	if !ex.recordBroken() {
		t.Fatal("a failed response file left the record whole")
	}
	_ = ex.close(t.Context())
}

// TestCloseReportsAnIndexItCannotWrite checks close fails when the index
// line cannot be encoded or written, and the run tells the exchange it lacks.
func TestCloseReportsAnIndexItCannotWrite(t *testing.T) {
	for _, tc := range []struct {
		name string
		now  time.Time
		// blockIndex puts a directory where the index file belongs
		blockIndex bool
		want       string
	}{
		{name: "unencodable record", now: time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC), want: "encode record"},
		{name: "index is a directory", now: fixedNow, blockIndex: true, want: "open index"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run := openTestRun(t)
			rec := newRecorderOn(run)
			rec.now = func() time.Time { return tc.now }
			ex, err := rec.open(t.Context(), testCaller, "p", "POST", "/", nil)
			if err != nil {
				t.Fatalf("open: %v", err)
			}
			if tc.blockIndex {
				if err := os.Mkdir(filepath.Join(ex.dir, indexName), dirPerm); err != nil {
					t.Fatal(err)
				}
			}
			if err := ex.close(t.Context()); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("close = %v, want %q", err, tc.want)
			}
			if notes := closedNotes(t, run); len(notes) != 1 || !strings.Contains(notes[0], ex.meta.ID+" of attacker is missing from its exchanges.jsonl") {
				t.Fatalf("notes = %q, want the missing exchange", notes)
			}
		})
	}
}

// TestConcurrentExchangesKeepIndexLinesWhole checks parallel exchanges each
// get a distinct id and a whole index line.
func TestConcurrentExchangesKeepIndexLinesWhole(t *testing.T) {
	rec, root := newTestRecorder(t)
	const n = 32
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() {
			ex, err := rec.open(t.Context(), testCaller, "p", "POST", "/chat/completions", nil)
			if err != nil {
				t.Errorf("open: %v", err)
				return
			}
			if err := ex.close(t.Context()); err != nil {
				t.Errorf("close: %v", err)
			}
		})
	}
	wg.Wait()

	records := readIndex(t, root, testCaller)
	if len(records) != n {
		t.Fatalf("index has %d records, want %d", len(records), n)
	}
	ids := map[string]bool{}
	for _, r := range records {
		ids[r.ID] = true
	}
	if len(ids) != n {
		t.Fatalf("got %d distinct ids, want %d", len(ids), n)
	}
}

// TestAFullDiskKeepsTheIndexWhole checks an index line that does not fit is taken away and
// told in the run, so the next exchange's line stands on its own.
func TestAFullDiskKeepsTheIndexWhole(t *testing.T) {
	if !alone(t) {
		return
	}
	run := openTestRun(t)
	rec := newRecorderOn(run)
	var ids []string
	for i := range 3 {
		ex, err := rec.open(t.Context(), testCaller, "p", "POST", "/", nil)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, ex.meta.ID)
		lift := func() {}
		if i == 1 {
			index, err := os.Stat(filepath.Join(ex.dir, indexName))
			if err != nil {
				t.Fatal(err)
			}
			lift = limitFileSize(t, uint64(index.Size())+10) // #nosec G115 -- a file's size
		}
		err = ex.close(t.Context())
		lift()
		if (err != nil) != (i == 1) {
			t.Fatalf("close of exchange %d = %v", i, err)
		}
	}
	records := readIndex(t, run.Dir, testCaller)
	if len(records) != 2 || records[0].ID != ids[0] || records[1].ID != ids[2] {
		t.Fatalf("index = %+v, want the first and the last exchange", records)
	}
	if notes := closedNotes(t, run); len(notes) != 1 || !strings.Contains(notes[0], ids[1]) {
		t.Fatalf("notes = %q, want the exchange the index lacks", notes)
	}
}

// TestARefusedCallIsToldOnce checks requests the disk has no room for are refused,
// leaving no file, and told in the run once however many there are.
func TestARefusedCallIsToldOnce(t *testing.T) {
	if !alone(t) {
		return
	}
	run := openTestRun(t)
	rec := newRecorderOn(run)
	lift := limitFileSize(t, 4)
	for range 3 {
		if _, err := rec.open(t.Context(), testCaller, "p", "POST", "/", []byte("too large")); err == nil {
			t.Fatal("a request was recorded on a full disk")
		}
	}
	lift()
	if entries, err := os.ReadDir(callerDir(run.Dir, testCaller)); err != nil || len(entries) != 0 {
		t.Fatalf("files of the refused calls = %v, %v; want none", entries, err)
	}
	if notes := closedNotes(t, run); len(notes) != 1 || notes[0] != "model calls of attacker were refused: their requests could not be recorded: file too large" {
		t.Fatalf("notes = %q", notes)
	}
}
