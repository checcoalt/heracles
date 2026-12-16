package modelproxy

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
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

// Get returns scenario's run.
func (f fakeRuns) Get(scenario string) (*observer.Run, bool) {
	r, ok := f[scenario]
	return r, ok
}

// newTestRecorder returns a recorder whose testCaller scenario has an open
// run in a fresh directory, and that run's directory.
func newTestRecorder(t *testing.T) (*recorder, string) {
	t.Helper()
	run := openTestRun(t, 1<<30)
	return newRecorderOn(run), run.Dir
}

// newRecorderOn returns a recorder on the fixed clock whose testCaller
// scenario records into run.
func newRecorderOn(run *observer.Run) *recorder {
	return &recorder{runs: fakeRuns{testCaller.Scenario: run}, hub: NewHub(testBufferEvents), now: func() time.Time { return fixedNow }}
}

// openTestRun opens a real observer run in a fresh directory with a budget
// of maxBytes.
func openTestRun(t *testing.T, maxBytes int64) *observer.Run {
	t.Helper()
	run, err := observer.Open(t.Context(), t.TempDir(), testCaller.Scenario, "rev", nil, fixedNow, observer.Limits{ChunkBytes: 1 << 20, MaxRunBytes: maxBytes})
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
	ex, err := rec.open(t.Context(), testCaller, "p", "POST", "/chat/completions?x=1")
	if err != nil {
		t.Fatalf("open: %v", err)
	}

	// Drain both tees as the transport would
	if _, err := io.ReadAll(ex.teeRequest(io.NopCloser(strings.NewReader(`{"model":"m"}`)))); err != nil {
		t.Fatalf("read request: %v", err)
	}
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
	ex, err := rec.open(t.Context(), testCaller, "p", "POST", "/chat/completions")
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
	ex, err := rec.open(t.Context(), testCaller, "p", "POST", "/chat/completions")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if _, err := io.ReadAll(ex.teeRequest(io.NopCloser(&failingReader{}))); !errors.Is(err, errBroken) {
		t.Fatalf("read error = %v, want %v", err, errBroken)
	}
	if err := ex.close(t.Context()); err != nil {
		t.Fatalf("close: %v", err)
	}
	got := readIndex(t, root, testCaller)[0]
	if got.Error != errBroken.Error() || got.RequestBytes != int64(len("partial")) {
		t.Fatalf("record = %+v", got)
	}
	if body := readBody(t, root, testCaller, got.ID+requestSuffix); body != "partial" {
		t.Fatalf("request body = %q", body)
	}
}

// TestTeeNeverReturnsUnrecordedBytes checks a body read whose bytes cannot
// be recorded returns none of them, fails, and breaks the exchange's record.
func TestTeeNeverReturnsUnrecordedBytes(t *testing.T) {
	for _, tc := range []struct {
		name   string
		budget int64
		// closeFirst closes the exchange, and so its files, before the read
		closeFirst bool
		want       string
	}{
		{name: "past the run budget", budget: 4, want: observer.ErrTruncated.Error()},
		{name: "after the record is closed", budget: 1 << 30, closeFirst: true, want: "record body"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := newRecorderOn(openTestRun(t, tc.budget))
			ex, err := rec.open(t.Context(), testCaller, "p", "POST", "/chat/completions")
			if err != nil {
				t.Fatalf("open: %v", err)
			}
			body := ex.teeRequest(io.NopCloser(strings.NewReader("0123456789")))
			if tc.closeFirst {
				_ = ex.close(t.Context())
			}
			n, err := body.Read(make([]byte, 64))
			if n != 0 || err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Read = %d, %v; want 0 bytes and %q", n, err, tc.want)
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
			rec := &recorder{runs: tc.runs, hub: NewHub(testBufferEvents), now: time.Now}
			if _, err := rec.open(t.Context(), testCaller, "p", "POST", "/"); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("open = %v, want %q", err, tc.want)
			}
		})
	}
}

// TestTeeResponseBreaksTheRecord checks a response file that cannot be
// created fails teeResponse and marks the record broken.
func TestTeeResponseBreaksTheRecord(t *testing.T) {
	rec, root := newTestRecorder(t)
	ex, err := rec.open(t.Context(), testCaller, "p", "POST", "/")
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
// line cannot be encoded, reserved or written, and still announces the end
// to the watchers.
func TestCloseReportsAnIndexItCannotWrite(t *testing.T) {
	for _, tc := range []struct {
		name   string
		budget int64
		now    time.Time
		// blockIndex puts a directory where the index file belongs
		blockIndex bool
		want       string
	}{
		{name: "unencodable record", budget: 1 << 30, now: time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC), want: "encode record"},
		{name: "budget spent", budget: 1, now: fixedNow, want: observer.ErrTruncated.Error()},
		{name: "index is a directory", budget: 1 << 30, now: fixedNow, blockIndex: true, want: "open index"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run := openTestRun(t, tc.budget)
			rec := newRecorderOn(run)
			rec.now = func() time.Time { return tc.now }
			ex, err := rec.open(t.Context(), testCaller, "p", "POST", "/")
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
			rec.hub.mu.Lock()
			inFlight := len(rec.hub.flights)
			rec.hub.mu.Unlock()
			if inFlight != 0 {
				t.Fatal("a failed close left the exchange in flight")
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
			ex, err := rec.open(t.Context(), testCaller, "p", "POST", "/chat/completions")
			if err != nil {
				t.Errorf("open: %v", err)
				return
			}
			_, _ = io.ReadAll(ex.teeRequest(io.NopCloser(strings.NewReader("{}"))))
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
