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
	// Error is the first failure that cut the exchange short, if any.
	Error string `json:"error,omitempty"`
}

// RunLocator finds the observer run a scenario is writing into;
// observer.Runs satisfies it.
type RunLocator interface {
	Get(scenario string) (*observer.Run, bool)
}

// recorder creates exchanges in the open run of the caller's scenario and
// appends their records to each node's index.
type recorder struct {
	runs RunLocator
	// hub fans every recorded byte out to the live watchers.
	hub *Hub
	now func() time.Time
	seq atomic.Uint64
	// indexMu serializes index appends, so lines never interleave.
	indexMu sync.Mutex
}

// exchange is one request/response pair being recorded. Its body tees run on
// the transport's goroutines, so every field below mu is guarded by it.
type exchange struct {
	rec *recorder
	run *observer.Run
	dir string
	key watchKey

	mu       sync.Mutex
	meta     record
	reqFile  *os.File
	respFile *os.File
	// broken is set once a write to the record failed.
	broken bool
}

// open starts recording one exchange of c with provider: it finds the open
// run of c's scenario, creates c's directory and the request body file there,
// stamps the exchange's id and announces it to the live watchers. It fails
// when the scenario has no open run or the files cannot be created.
func (r *recorder) open(ctx context.Context, c Caller, provider, method, uri string) (*exchange, error) {
	run, ok := r.runs.Get(c.Scenario)
	if !ok {
		return nil, fmt.Errorf("modelproxy: scenario %q has no open observer run", c.Scenario)
	}
	dir := filepath.Join(run.Dir, modelDir, c.Node)
	if err := os.MkdirAll(dir, dirPerm); err != nil {
		return nil, fmt.Errorf("modelproxy: create record dir: %w", err)
	}
	key := watchKey{run: run, node: c.Node}
	var ex *exchange
	// Stamp under the hub's lock, so watchers see starts in id order
	err := r.hub.begin(key, func() (record, error) {
		started := r.now().UTC()
		id := fmt.Sprintf("%s-%06d", started.Format(idTimeLayout), r.seq.Add(1))
		reqFile, err := createBodyFile(dir, id+requestSuffix)
		if err != nil {
			return record{}, err
		}
		ex = &exchange{rec: r, run: run, dir: dir, key: key, reqFile: reqFile, meta: record{
			ID: id, Scenario: c.Scenario, Node: c.Node, Provider: provider, Method: method, URI: uri, Started: started,
		}}
		return ex.meta, nil
	})
	if err != nil {
		return nil, err
	}
	logging.Trace(ctx, nil, "model call record opened", "run", run.ID, "id", ex.meta.ID, "provider", provider, "uri", uri)
	return ex, nil
}

// teeRequest wraps the request body so every byte forwarded upstream is
// first written to the request file.
func (e *exchange) teeRequest(body io.ReadCloser) io.ReadCloser {
	return &teeBody{src: body, ex: e, file: e.reqFile, count: &e.meta.RequestBytes, kind: RequestBytes}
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
	e.rec.hub.publish(e.key, Event{Kind: ResponseStarted, ID: e.meta.ID, Status: status, ContentType: contentType})
	logging.Trace(ctx, nil, "model call response recording", "id", e.meta.ID, "status", status)
	return &teeBody{src: body, ex: e, file: f, count: &e.meta.ResponseBytes, kind: ResponseBytes}, nil
}

// fail keeps err as the exchange's error unless an earlier one is recorded.
func (e *exchange) fail(err error) {
	e.mu.Lock()
	defer e.mu.Unlock()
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

// close closes the body files, appends the exchange's record to the node's
// index and announces its end to the live watchers. A body read arriving
// after close fails on the closed file instead of relaying unrecorded bytes.
func (e *exchange) close(ctx context.Context) error {
	e.mu.Lock()
	e.meta.Finished = e.rec.now().UTC()
	errs := []error{e.reqFile.Close()}
	if e.respFile != nil {
		errs = append(errs, e.respFile.Close())
	}
	meta := e.meta
	e.mu.Unlock()
	// Watchers learn of the end whatever happens to the index line
	defer e.rec.hub.finish(e.key, meta)
	errs = append(errs, e.rec.appendIndex(e.run, e.dir, meta))
	logging.Trace(ctx, nil, "model call recorded", "id", meta.ID, "status", meta.Status, "request_bytes", meta.RequestBytes, "response_bytes", meta.ResponseBytes)
	return errors.Join(errs...)
}

// appendIndex appends meta as one JSON line to the index in dir, within
// run's byte budget.
func (r *recorder) appendIndex(run *observer.Run, dir string, meta record) error {
	line, err := json.Marshal(meta)
	if err != nil {
		return fmt.Errorf("modelproxy: encode record: %w", err)
	}
	if !run.Reserve(int64(len(line)) + 1) {
		return observer.ErrTruncated
	}
	r.indexMu.Lock()
	defer r.indexMu.Unlock()
	// #nosec G304 -- dir is built from the run directory and registry-validated caller names.
	f, err := os.OpenFile(filepath.Join(dir, indexName), os.O_WRONLY|os.O_CREATE|os.O_APPEND, filePerm)
	if err != nil {
		return fmt.Errorf("modelproxy: open index: %w", err)
	}
	_, werr := f.Write(append(line, '\n'))
	return errors.Join(werr, f.Close())
}

// createBodyFile creates the body file name in dir, refusing to overwrite an
// existing one.
func createBodyFile(dir, name string) (*os.File, error) {
	// #nosec G304 -- dir is built from the run directory and registry-validated caller names.
	f, err := os.OpenFile(filepath.Join(dir, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, filePerm)
	if err != nil {
		return nil, fmt.Errorf("modelproxy: create body file: %w", err)
	}
	return f, nil
}

// teeBody copies every byte read from src into one body file of its
// exchange, and keeps src's first non-EOF error as the exchange's error.
type teeBody struct {
	src   io.ReadCloser
	ex    *exchange
	file  *os.File
	count *int64
	// kind is the watcher event the recorded bytes are published as.
	kind EventKind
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
		t.ex.fail(err)
	}
	return n, err
}

// record writes data to the body file within the run's budget, counts it
// and publishes it to the watchers. A failure breaks the exchange's record.
func (t *teeBody) record(data []byte) error {
	t.ex.mu.Lock()
	defer t.ex.mu.Unlock()
	if !t.ex.run.Reserve(int64(len(data))) {
		t.ex.breakLocked(observer.ErrTruncated)
		return observer.ErrTruncated
	}
	if _, err := t.file.Write(data); err != nil {
		err = fmt.Errorf("modelproxy: record body: %w", err)
		t.ex.breakLocked(err)
		return err
	}
	*t.count += int64(len(data))
	t.ex.rec.hub.publish(t.ex.key, Event{Kind: t.kind, ID: t.ex.meta.ID, Data: data})
	return nil
}

// Close closes src.
func (t *teeBody) Close() error {
	return t.src.Close()
}
