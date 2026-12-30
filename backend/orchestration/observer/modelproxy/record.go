package modelproxy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"heracles/backend/logging"
	"heracles/backend/orchestration/observer"
)

// Record-store layout and permissions.
const (
	// modelDir is the proxy's directory inside an observer run, holding one
	// directory per actor node.
	modelDir = "model"
	// indexName is the append-only JSON-lines index of a node's exchanges.
	indexName = "exchanges.jsonl"
	// requestSuffix and responseSuffix name an exchange's raw body files.
	requestSuffix  = ".request"
	responseSuffix = ".response"
	// idTimeLayout is the timestamp prefix of an exchange id, so ids sort in
	// arrival order.
	idTimeLayout = "20060102T150405.000000000Z"
	// dirPerm and filePerm keep the record store private to the operator.
	dirPerm  = 0o750
	filePerm = 0o600
)

// record is one line of the index: an exchange's metadata, pointing at its
// raw body files by id.
type record struct {
	ID       string `json:"id"`
	Scenario string `json:"scenario"`
	Node     string `json:"node"`
	// Provider names the provider of the caller's chain the call went to.
	Provider string    `json:"provider"`
	Method   string    `json:"method"`
	URI      string    `json:"uri"`
	Started  time.Time `json:"started"`
	Finished time.Time `json:"finished"`
	// Status is the upstream's HTTP status; 0 when no response was recorded.
	Status              int    `json:"status"`
	ResponseContentType string `json:"response_content_type,omitempty"`
	RequestBytes        int64  `json:"request_bytes"`
	ResponseBytes       int64  `json:"response_bytes"`
	// Error is the first failure that cut the exchange short, if any. An actor
	// that leaves an answer of a success status is none.
	Error string `json:"error,omitempty"`
}

// recorder creates exchanges in the open run of the caller's scenario and
// appends their records to each node's index.
type recorder struct {
	// runOf returns the run a scenario is recorded in, nil when it has none.
	runOf func(scenario string) *observer.Run
	now   func() time.Time
	seq   atomic.Uint64
	// indexMu serializes index appends, so lines never interleave.
	indexMu sync.Mutex
}

// exchange is one request/response pair being recorded. Its response tee runs
// on the transport's goroutines, so every field below mu is guarded by it.
type exchange struct {
	rec *recorder
	run *observer.Run
	dir string

	mu       sync.Mutex
	meta     record
	respFile *os.File
	// broken is set once a write to the record failed.
	broken bool
	// cut is set once reading the response body failed.
	cut bool
}

// open starts recording one exchange of c with provider: it finds the open
// run of c's scenario and writes body, the request to send, into c's directory
// there. It fails, leaving no file, when the scenario has no open run or the body cannot
// be recorded, which the run then tells.
func (r *recorder) open(ctx context.Context, c Caller, provider, method, uri string, body []byte) (*exchange, error) {
	run := r.runOf(c.Scenario)
	if run == nil {
		return nil, fmt.Errorf("modelproxy: scenario %q has no open observer run", c.Scenario)
	}
	dir := filepath.Join(run.Dir, modelDir, c.Node)
	started := r.now().UTC()
	id := fmt.Sprintf("%s-%06d", started.Format(idTimeLayout), r.seq.Add(1))
	if err := writeRequest(dir, id, body); err != nil {
		// Without the id and the path the note is the same for every refused call
		note := fmt.Sprintf("model calls of %s were refused: their requests could not be recorded: %v", c.Node, cause(err))
		return nil, errors.Join(err, run.Note(ctx, note))
	}
	ex := &exchange{rec: r, run: run, dir: dir, meta: record{
		ID: id, Scenario: c.Scenario, Node: c.Node, Provider: provider, Method: method, URI: uri, Started: started, RequestBytes: int64(len(body)),
	}}
	logging.Trace(ctx, nil, "model call record opened", "run", run.ID, "id", ex.meta.ID, "provider", provider, "uri", uri)
	return ex, nil
}

// writeRequest writes body as the request of exchange id in dir, leaving no file when it
// cannot.
func writeRequest(dir, id string, body []byte) error {
	if err := os.MkdirAll(dir, dirPerm); err != nil {
		return fmt.Errorf("modelproxy: create record dir: %w", err)
	}
	file, err := createBodyFile(dir, id+requestSuffix)
	if err != nil {
		return err
	}
	_, err = file.Write(body)
	if err := errors.Join(err, file.Close()); err != nil {
		_ = os.Remove(file.Name())
		return fmt.Errorf("modelproxy: record request: %w", err)
	}
	return nil
}

// cause returns the system's error behind err, such as a full disk, or err itself.
func cause(err error) error {
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return errno
	}
	return err
}

// teeResponse records the upstream status and content type, creates the
// response file, and wraps body so every byte relayed to the actor is first
// written there. A response file it cannot create breaks the record.
func (e *exchange) teeResponse(ctx context.Context, status int, contentType string, body io.ReadCloser) (io.ReadCloser, error) {
	f, err := createBodyFile(e.dir, e.meta.ID+responseSuffix)
	if err != nil {
		e.mu.Lock()
		e.breakLocked(err)
		e.mu.Unlock()
		return nil, err
	}
	e.mu.Lock()
	e.respFile = f
	e.meta.Status = status
	e.meta.ResponseContentType = contentType
	e.mu.Unlock()
	logging.Trace(ctx, nil, "model call response recording", "id", e.meta.ID, "status", status)
	return &teeBody{src: body, ex: e, file: f}, nil
}

// fail keeps err as the exchange's error unless an earlier one is recorded.
func (e *exchange) fail(err error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.failLocked(err)
}

// cutShort is fail for an error reading the response body.
func (e *exchange) cutShort(err error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.cut = true
	e.failLocked(err)
}

// failLocked is fail for a caller already holding mu.
func (e *exchange) failLocked(err error) {
	if e.meta.Error == "" {
		e.meta.Error = err.Error()
	}
}

// breakLocked marks the record broken by err; the caller holds mu.
func (e *exchange) breakLocked(err error) {
	e.broken = true
	e.failLocked(err)
}

// recordBroken reports whether a write to the record failed.
func (e *exchange) recordBroken() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.broken
}

// endRelay settles how the relay ended and returns how that counts toward
// failover: a success, whose record keeps no error, once the response was relayed,
// whole or until its actor left; the provider's failure when it cut the body. It is
// neutral for an error status, which counted when it arrived, for a call without a
// response and for a broken record.
func (e *exchange) endRelay(actorLeft bool) outcome {
	e.mu.Lock()
	defer e.mu.Unlock()
	switch {
	case e.meta.Status == 0, outcomeOf(e.meta.Status) != succeeded, e.broken:
		return neutral
	case e.cut && !actorLeft:
		return failed
	default:
		// Only the actor's departure is left to have cut it
		e.meta.Error = ""
		return succeeded
	}
}

// close closes the response file and appends the exchange's record to the node's
// index; the run tells an exchange the index lacks. A body read arriving after close fails on the closed file instead of
// relaying unrecorded bytes.
func (e *exchange) close(ctx context.Context) error {
	e.mu.Lock()
	e.meta.Finished = e.rec.now().UTC()
	var errs []error
	if e.respFile != nil {
		errs = append(errs, e.respFile.Close())
	}
	meta := e.meta
	e.mu.Unlock()
	if err := e.rec.appendIndex(e.dir, meta); err != nil {
		note := fmt.Sprintf("model call %s of %s is missing from its %s: %v", meta.ID, meta.Node, indexName, err)
		errs = append(errs, err, e.run.Note(ctx, note))
	}
	logging.Trace(ctx, nil, "model call recorded", "id", meta.ID, "status", meta.Status, "request_bytes", meta.RequestBytes, "response_bytes", meta.ResponseBytes)
	return errors.Join(errs...)
}

// appendIndex appends meta as one JSON line to the index in dir. A line it cannot write
// whole is taken away, so the next one starts on its own.
func (r *recorder) appendIndex(dir string, meta record) error {
	line, err := json.Marshal(meta)
	if err != nil {
		return fmt.Errorf("modelproxy: encode record: %w", err)
	}
	r.indexMu.Lock()
	defer r.indexMu.Unlock()
	// #nosec G304 G703 -- dir is built from the run directory and registry-validated caller names.
	f, err := os.OpenFile(filepath.Join(dir, indexName), os.O_WRONLY|os.O_CREATE|os.O_APPEND, filePerm)
	if err != nil {
		return fmt.Errorf("modelproxy: open index: %w", err)
	}
	defer func() { _ = f.Close() }()
	end, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return fmt.Errorf("modelproxy: open index: %w", err)
	}
	if _, err := f.Write(append(line, '\n')); err != nil {
		return errors.Join(fmt.Errorf("modelproxy: write index: %w", err), f.Truncate(end))
	}
	return nil
}

// createBodyFile creates the body file name in dir, refusing to overwrite an
// existing one.
func createBodyFile(dir, name string) (*os.File, error) {
	// #nosec G304 -- dir is built from the run directory and registry-validated caller names.
	f, err := os.OpenFile(filepath.Join(dir, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL|os.O_APPEND, filePerm)
	if err != nil {
		return nil, fmt.Errorf("modelproxy: create body file: %w", err)
	}
	return f, nil
}

// teeBody copies every byte read from src into the response file of its
// exchange, and keeps src's first non-EOF error as the exchange's error.
type teeBody struct {
	src  io.ReadCloser
	ex   *exchange
	file *os.File
}

// Read reads from src and records what it read. Bytes it cannot record are
// dropped and the read fails, so nothing is relayed unrecorded.
func (t *teeBody) Read(p []byte) (int, error) {
	n, err := t.src.Read(p)
	if n > 0 {
		if rerr := t.record(p[:n]); rerr != nil {
			return 0, rerr
		}
	}
	// Keep a genuine transport failure, not the normal end of the body
	if err != nil && !errors.Is(err, io.EOF) {
		t.ex.cutShort(err)
	}
	return n, err
}

// record writes data to the body file and counts it. A failure breaks the exchange's
// record, whose body ends with the data before.
func (t *teeBody) record(data []byte) error {
	t.ex.mu.Lock()
	defer t.ex.mu.Unlock()
	if _, err := t.file.Write(data); err != nil {
		err = fmt.Errorf("modelproxy: record body: %w", err)
		// Best-effort: response_bytes says how much of the file was relayed
		_ = t.file.Truncate(t.ex.meta.ResponseBytes)
		t.ex.breakLocked(err)
		return err
	}
	t.ex.meta.ResponseBytes += int64(len(data))
	return nil
}

// Close closes src.
func (t *teeBody) Close() error {
	return t.src.Close()
}
