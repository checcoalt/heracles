package modelproxy

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"heracles/backend/logging"
	"heracles/backend/orchestration/observer"
)

// ErrWatcherOverflow ends a watcher that fell more than its buffer behind
// the live exchanges; it resubscribes for a fresh replay.
var ErrWatcherOverflow = errors.New("modelproxy: watcher fell behind the live model calls")

// maxWatcherBufferBytes bounds the body bytes one watcher may hold unread;
// past it the watcher is dropped like one whose event buffer is full.
const maxWatcherBufferBytes = 16 << 20

// EventKind is the step of an exchange an Event reports.
type EventKind int

// The steps of one exchange, in the order a watcher receives them.
const (
	// ExchangeStarted opens an exchange: its id, provider, method, URI and
	// start time.
	ExchangeStarted EventKind = iota + 1
	// RequestBytes carries the next slice of the request body.
	RequestBytes
	// ResponseStarted carries the response's status and content type.
	ResponseStarted
	// ResponseBytes carries the next slice of the response body.
	ResponseBytes
	// ExchangeFinished closes an exchange: its finish time, status and
	// error, with every other field of its record.
	ExchangeFinished
)

// Event is one step of one exchange as a watcher sees it: the record's
// metadata and the raw body bytes, never parsed.
type Event struct {
	Kind EventKind
	// ID names the exchange, as in the index.
	ID          string
	Provider    string
	Method      string
	URI         string
	Started     time.Time
	Status      int
	ContentType string
	Finished    time.Time
	Error       string
	// Data is a body slice of a RequestBytes or ResponseBytes event.
	Data []byte
}

// eventOf is kind's event of the exchange rec describes.
func eventOf(kind EventKind, rec record) Event {
	return Event{
		Kind:        kind,
		ID:          rec.ID,
		Provider:    rec.Provider,
		Method:      rec.Method,
		URI:         rec.URI,
		Started:     rec.Started,
		Status:      rec.Status,
		ContentType: rec.ResponseContentType,
		Finished:    rec.Finished,
		Error:       rec.Error,
	}
}

// watchKey names the exchanges of one actor node within one run.
type watchKey struct {
	run  *observer.Run
	node string
}

// subscriber is one watcher's bounded live feed. The hub closes events when
// it drops the subscriber for falling behind.
type subscriber struct {
	events chan Event
	// unread counts the body bytes sent on events and not yet received.
	unread atomic.Int64
	// dropped is set, under the hub's lock, before events is closed.
	dropped bool
}

// Hub fans the exchanges the proxy records out to live watchers, as an
// ephemeral copy of the bytes written to the record store. A watcher that
// falls behind is dropped, never waited for, so it cannot slow the relay.
type Hub struct {
	bufferEvents int

	mu sync.Mutex
	// flights holds the start record of every exchange still in flight.
	flights map[watchKey]map[string]record
	subs    map[watchKey]map[*subscriber]struct{}
}

// NewHub returns a Hub buffering up to bufferEvents live events per
// watcher; bufferEvents is positive, as config validation guarantees.
func NewHub(bufferEvents int) *Hub {
	return &Hub{bufferEvents: bufferEvents, flights: map[watchKey]map[string]record{}, subs: map[watchKey]map[*subscriber]struct{}{}}
}

// begin runs start, which stamps and opens one exchange of key, under the
// hub's lock, then tracks the exchange as in flight and publishes its
// start; so the order watchers see starts in is the order ids were stamped.
func (h *Hub) begin(key watchKey, start func() (record, error)) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	rec, err := start()
	if err != nil {
		return err
	}
	if h.flights[key] == nil {
		h.flights[key] = map[string]record{}
	}
	h.flights[key][rec.ID] = rec
	h.publishLocked(key, eventOf(ExchangeStarted, rec))
	return nil
}

// publish sends ev to key's watchers.
func (h *Hub) publish(key watchKey, ev Event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.publishLocked(key, ev)
}

// finish stops tracking the exchange rec closes and publishes its end. The
// caller has appended rec to the index first, so a watcher subscribing
// after finish finds it there.
func (h *Hub) finish(key watchKey, rec record) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.flights[key], rec.ID)
	if len(h.flights[key]) == 0 {
		delete(h.flights, key)
	}
	h.publishLocked(key, eventOf(ExchangeFinished, rec))
}

// publishLocked hands ev to every watcher of key without blocking, dropping
// a watcher whose buffer is full in events or in bytes. Data is copied once,
// since the caller's buffer is reused by the transport.
func (h *Hub) publishLocked(key watchKey, ev Event) {
	subs := h.subs[key]
	if len(subs) == 0 {
		return
	}
	if ev.Data != nil {
		ev.Data = bytes.Clone(ev.Data)
	}
	size := int64(len(ev.Data))
	for s := range subs {
		if s.unread.Add(size) <= maxWatcherBufferBytes {
			select {
			case s.events <- ev:
				continue
			default:
			}
		}
		s.dropped = true
		close(s.events)
		delete(subs, s)
	}
	if len(subs) == 0 {
		delete(h.subs, key)
	}
}

// subscribe registers a watcher of key and returns, from the same instant,
// the exchanges in flight and the size of the index at path: every exchange
// is then in that index prefix, in flight, or delivered live.
func (h *Hub) subscribe(key watchKey, index string) (*subscriber, map[string]record, int64, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	var size int64
	switch info, err := os.Stat(index); {
	case err == nil:
		size = info.Size()
	case !errors.Is(err, os.ErrNotExist):
		return nil, nil, 0, fmt.Errorf("modelproxy: stat index: %w", err)
	}
	s := &subscriber{events: make(chan Event, h.bufferEvents)}
	if h.subs[key] == nil {
		h.subs[key] = map[*subscriber]struct{}{}
	}
	h.subs[key][s] = struct{}{}
	return s, maps.Clone(h.flights[key]), size, nil
}

// unsubscribe forgets s; a no-op for a watcher already dropped.
func (h *Hub) unsubscribe(key watchKey, s *subscriber) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if s.dropped {
		return
	}
	delete(h.subs[key], s)
	if len(h.subs[key]) == 0 {
		delete(h.subs, key)
	}
}

// Watch sends emit every exchange node made in run: first those already
// recorded, read from the record store, then the live ones as the proxy
// relays them, body bytes in slices of at most chunkBytes. Each exchange is
// delivered once and whole, in order of start; one in flight at subscribe
// time is delivered from its files once it finishes. Watch returns nil once
// run closes, ctx's error once ctx ends, ErrWatcherOverflow when the watcher
// falls more than the hub's buffer behind, or emit's error. It refuses a
// chunk below one byte and a node that is not a single path element.
func (h *Hub) Watch(ctx context.Context, run *observer.Run, node string, chunkBytes int, emit func(Event) error) error {
	if chunkBytes < 1 {
		return errors.New("modelproxy: watch chunk must be at least one byte")
	}
	if !isPathElement(node) {
		return fmt.Errorf("modelproxy: node name %q is not a single path element", node)
	}
	key := watchKey{run: run, node: node}
	dir := filepath.Join(run.Dir, modelDir, node)
	sub, pending, size, err := h.subscribe(key, filepath.Join(dir, indexName))
	if err != nil {
		return err
	}
	defer h.unsubscribe(key, sub)
	w := &watcher{hub: h, ctx: ctx, run: run, dir: dir, sub: sub, pending: pending, ended: map[string]record{}, chunkBytes: chunkBytes, emit: emit}
	done, err := w.replay(size)
	if err != nil || done {
		return err
	}
	logging.Trace(ctx, nil, "model calls replayed", "run", run.ID, "node", node, "index_bytes", size, "in_flight", len(pending))
	return w.follow()
}

// watcher is the state of one Watch call.
type watcher struct {
	hub        *Hub
	ctx        context.Context
	run        *observer.Run
	dir        string
	sub        *subscriber
	chunkBytes int
	emit       func(Event) error
	// pending are the exchanges in flight at subscribe time, delivered from
	// their files once they finish; ended holds the final record of those
	// that did.
	pending map[string]record
	ended   map[string]record
	// stash holds the live events received while waiting on a pending
	// exchange, sent once the replay is over; stashBytes counts their bodies.
	stash      []Event
	stashBytes int
}

// replay sends every exchange started before subscribe, recorded and
// pending alike, in order of start, reading the index's first size bytes.
// It reports true when the run closed before the replay could end.
func (w *watcher) replay(size int64) (bool, error) {
	recs, err := readIndexPrefix(filepath.Join(w.dir, indexName), size)
	if err != nil {
		return false, err
	}
	// A pending exchange may already sit in the index: its finish decides
	recs = slices.DeleteFunc(recs, func(r record) bool {
		_, ok := w.pending[r.ID]
		return ok
	})
	for _, r := range w.pending {
		recs = append(recs, r)
	}
	slices.SortFunc(recs, func(a, b record) int {
		return cmp.Or(a.Started.Compare(b.Started), strings.Compare(a.ID, b.ID))
	})
	for _, r := range recs {
		// A pending exchange is sent once its final record is known
		if _, ok := w.pending[r.ID]; ok {
			final, done, err := w.awaitEnd(r.ID)
			if err != nil || done {
				return done, err
			}
			r = final
		}
		if err := w.sendRecorded(r); err != nil {
			return false, err
		}
	}
	for _, ev := range w.stash {
		if err := w.send(ev); err != nil {
			return false, err
		}
	}
	w.stash = nil
	return false, nil
}

// awaitEnd waits for pending exchange id to finish, stashing the live
// events that arrive meanwhile, and returns its final record. It reports
// true when the run closed first.
func (w *watcher) awaitEnd(id string) (record, bool, error) {
	for {
		if rec, ok := w.ended[id]; ok {
			return rec, false, nil
		}
		ev, done, err := w.next()
		if err != nil || done {
			return record{}, done, err
		}
		if w.take(ev) {
			// The stash counts against the same bounds as the live buffer
			w.stashBytes += len(ev.Data)
			if len(w.stash) >= w.hub.bufferEvents || w.stashBytes > maxWatcherBufferBytes {
				return record{}, false, ErrWatcherOverflow
			}
			w.stash = append(w.stash, ev)
		}
	}
}

// follow sends the live events until the run closes, ctx ends or the
// watcher is dropped.
func (w *watcher) follow() error {
	for {
		ev, done, err := w.next()
		if err != nil || done {
			return err
		}
		if !w.take(ev) {
			continue
		}
		if err := w.send(ev); err != nil {
			return err
		}
	}
}

// next returns the next live event. Once the run closes it drains what is
// already buffered, then reports true.
func (w *watcher) next() (Event, bool, error) {
	select {
	case <-w.ctx.Done():
		return Event{}, false, w.ctx.Err()
	case ev, ok := <-w.sub.events:
		return w.received(ev, ok)
	case <-w.run.Done():
		select {
		case ev, ok := <-w.sub.events:
			return w.received(ev, ok)
		default:
			return Event{}, true, nil
		}
	}
}

// received maps a receive from the live feed, counting its body as read: a
// closed feed means the hub dropped the watcher.
func (w *watcher) received(ev Event, ok bool) (Event, bool, error) {
	if !ok {
		return Event{}, false, ErrWatcherOverflow
	}
	w.sub.unread.Add(-int64(len(ev.Data)))
	return ev, false, nil
}

// take reports whether ev belongs to an exchange that streams live. The
// events of a pending exchange are dropped, its end kept for the replay.
func (w *watcher) take(ev Event) bool {
	if _, ok := w.pending[ev.ID]; !ok {
		return true
	}
	if ev.Kind == ExchangeFinished {
		w.ended[ev.ID] = recordOf(ev)
	}
	return false
}

// send emits ev, its body slice split at chunkBytes.
func (w *watcher) send(ev Event) error {
	if ev.Data == nil {
		return w.emit(ev)
	}
	for chunk := range slices.Chunk(ev.Data, w.chunkBytes) {
		part := ev
		part.Data = chunk
		if err := w.emit(part); err != nil {
			return err
		}
	}
	return nil
}

// sendRecorded emits one finished exchange whole from its record and body
// files.
func (w *watcher) sendRecorded(rec record) error {
	if err := w.emit(eventOf(ExchangeStarted, rec)); err != nil {
		return err
	}
	if err := w.sendFile(rec.ID+requestSuffix, Event{Kind: RequestBytes, ID: rec.ID}); err != nil {
		return err
	}
	// A response file exists exactly when a response arrived
	if rec.Status != 0 {
		if err := w.emit(Event{Kind: ResponseStarted, ID: rec.ID, Status: rec.Status, ContentType: rec.ResponseContentType}); err != nil {
			return err
		}
		if err := w.sendFile(rec.ID+responseSuffix, Event{Kind: ResponseBytes, ID: rec.ID}); err != nil {
			return err
		}
	}
	return w.emit(eventOf(ExchangeFinished, rec))
}

// sendFile emits the body file name as tmpl events of at most chunkBytes.
func (w *watcher) sendFile(name string, tmpl Event) error {
	// #nosec G304 -- dir is built from the run's directory and registry-validated caller names; name from a stamped id.
	f, err := os.Open(filepath.Join(w.dir, name))
	if err != nil {
		return fmt.Errorf("modelproxy: open body file: %w", err)
	}
	defer func() { _ = f.Close() }()
	buf := make([]byte, w.chunkBytes)
	for {
		n, err := io.ReadFull(f, buf)
		if n > 0 {
			ev := tmpl
			ev.Data = bytes.Clone(buf[:n])
			if eerr := w.emit(ev); eerr != nil {
				return eerr
			}
		}
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("modelproxy: read body file: %w", err)
		}
	}
}

// recordOf rebuilds an exchange's record from its finish event.
func recordOf(ev Event) record {
	return record{
		ID:                  ev.ID,
		Provider:            ev.Provider,
		Method:              ev.Method,
		URI:                 ev.URI,
		Started:             ev.Started,
		Finished:            ev.Finished,
		Status:              ev.Status,
		ResponseContentType: ev.ContentType,
		Error:               ev.Error,
	}
}

// readIndexPrefix parses the complete lines among the first size bytes of the
// index at path; a missing index holds none.
func readIndexPrefix(path string, size int64) ([]record, error) {
	if size == 0 {
		return nil, nil
	}
	// #nosec G304 -- path is built from the run's directory and registry-validated caller names.
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("modelproxy: open index: %w", err)
	}
	defer func() { _ = f.Close() }()
	r := bufio.NewReader(io.LimitReader(f, size))
	var recs []record
	for {
		line, err := r.ReadBytes('\n')
		// A line still being appended has no newline yet; its exchange is pending
		if errors.Is(err, io.EOF) {
			return recs, nil
		}
		if err != nil {
			return nil, fmt.Errorf("modelproxy: read index: %w", err)
		}
		var rec record
		if err := json.Unmarshal(line, &rec); err != nil {
			return nil, fmt.Errorf("modelproxy: decode index line: %w", err)
		}
		recs = append(recs, rec)
	}
}
