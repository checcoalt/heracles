package modelproxy

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"heracles/backend/orchestration/observer"
)

// testBufferEvents is the per-watcher buffer of every test hub.
const testBufferEvents = 64

// testChunkBytes is the body slice size every test watcher asks for.
const testChunkBytes = 1 << 10

// waitTimeout bounds every wait on a watcher in these tests.
const waitTimeout = 5 * time.Second

// watchRun is the open run of a test recorder.
func watchRun(rec *recorder) *observer.Run {
	run, _ := rec.runs.Get(testCaller.Scenario)
	return run
}

// liveWatch is a Watch running in the background, collecting its events.
type liveWatch struct {
	events chan Event
	result chan error
}

// startWatch runs Watch on run for testCaller's node with chunk, and waits
// until it is subscribed. block, when not nil, is waited on before every
// emit, so the watcher can be held back.
func startWatch(ctx context.Context, t *testing.T, hub *Hub, run *observer.Run, chunk int, block <-chan struct{}) liveWatch {
	t.Helper()
	w := liveWatch{events: make(chan Event, 1024), result: make(chan error, 1)}
	before := subscribers(hub, run)
	go func() {
		w.result <- hub.Watch(ctx, run, testCaller.Node, chunk, func(ev Event) error {
			if block != nil {
				<-block
			}
			w.events <- ev
			return nil
		})
	}()
	deadline := time.Now().Add(waitTimeout)
	for subscribers(hub, run) == before {
		if time.Now().After(deadline) {
			t.Fatal("watcher never subscribed")
		}
		time.Sleep(time.Millisecond)
	}
	return w
}

// subscribers counts the hub's watchers of testCaller's node in run.
func subscribers(hub *Hub, run *observer.Run) int {
	hub.mu.Lock()
	defer hub.mu.Unlock()
	return len(hub.subs[watchKey{run: run, node: testCaller.Node}])
}

// collect reads events from w until one finishes n exchanges.
func (w liveWatch) collect(t *testing.T, n int) []Event {
	t.Helper()
	var out []Event
	timeout := time.After(waitTimeout)
	for n > 0 {
		select {
		case ev := <-w.events:
			out = append(out, ev)
			if ev.Kind == ExchangeFinished {
				n--
			}
		case err := <-w.result:
			t.Fatalf("watch ended early: %v", err)
		case <-timeout:
			t.Fatalf("timed out with %d exchanges left; got %+v", n, out)
		}
	}
	return out
}

// end waits for Watch to return.
func (w liveWatch) end(t *testing.T) error {
	t.Helper()
	select {
	case err := <-w.result:
		return err
	case <-time.After(waitTimeout):
		t.Fatal("watch did not end")
		return nil
	}
}

// assertQuiet checks w emitted nothing for a short while.
func (w liveWatch) assertQuiet(t *testing.T) {
	t.Helper()
	select {
	case ev := <-w.events:
		t.Fatalf("unexpected event %+v", ev)
	case <-time.After(20 * time.Millisecond):
	}
}

// exchangeView is one exchange as a watcher rebuilt it from its events.
type exchangeView struct {
	id       string
	steps    []EventKind
	request  string
	response string
	final    Event
}

// views rebuilds each exchange of events, in order of their start, and
// fails on a step for an exchange not started or already finished.
func views(t *testing.T, events []Event) []exchangeView {
	t.Helper()
	var order []string
	byID := map[string]*exchangeView{}
	for _, ev := range events {
		v := byID[ev.ID]
		if ev.Kind == ExchangeStarted {
			if v != nil {
				t.Fatalf("exchange %s started twice", ev.ID)
			}
			v = &exchangeView{id: ev.ID}
			byID[ev.ID] = v
			order = append(order, ev.ID)
		}
		if v == nil || (len(v.steps) > 0 && v.steps[len(v.steps)-1] == ExchangeFinished) {
			t.Fatalf("event %+v outside its exchange", ev)
		}
		v.steps = append(v.steps, ev.Kind)
		switch ev.Kind {
		case RequestBytes:
			v.request += string(ev.Data)
		case ResponseBytes:
			v.response += string(ev.Data)
		case ExchangeFinished:
			v.final = ev
		}
	}
	out := make([]exchangeView, 0, len(order))
	for _, id := range order {
		out = append(out, *byID[id])
	}
	return out
}

// beginExchange opens an exchange on rec and records its whole request.
func beginExchange(t *testing.T, rec *recorder, request string) *exchange {
	t.Helper()
	ex, err := rec.open(t.Context(), testCaller, "p", "POST", "/chat/completions")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if _, err := io.ReadAll(ex.teeRequest(io.NopCloser(strings.NewReader(request)))); err != nil {
		t.Fatalf("read request: %v", err)
	}
	return ex
}

// endExchange records response as ex's answer and closes ex.
func endExchange(t *testing.T, ex *exchange, response string) {
	t.Helper()
	body, err := ex.teeResponse(t.Context(), 200, "text/event-stream", io.NopCloser(strings.NewReader(response)))
	if err != nil {
		t.Fatalf("teeResponse: %v", err)
	}
	if _, err := io.ReadAll(body); err != nil {
		t.Fatalf("read response: %v", err)
	}
	if err := ex.close(t.Context()); err != nil {
		t.Fatalf("close: %v", err)
	}
}

// recordExchange records one whole exchange on rec.
func recordExchange(t *testing.T, rec *recorder, request, response string) {
	t.Helper()
	endExchange(t, beginExchange(t, rec, request), response)
}

// assertExchange checks v is one whole exchange carrying request and
// response.
func assertExchange(t *testing.T, v exchangeView, request, response string) {
	t.Helper()
	if v.request != request || v.response != response {
		t.Fatalf("exchange %s carried %q / %q, want %q / %q", v.id, v.request, v.response, request, response)
	}
	if v.steps[0] != ExchangeStarted || v.steps[len(v.steps)-1] != ExchangeFinished {
		t.Fatalf("exchange %s steps = %v", v.id, v.steps)
	}
	if v.final.Status != 200 || v.final.ContentType != "text/event-stream" {
		t.Fatalf("exchange %s final = %+v", v.id, v.final)
	}
}

// TestWatchRejectsBadArguments checks a watcher needs a positive chunk size
// and a node name that stays inside the run's model directory.
func TestWatchRejectsBadArguments(t *testing.T) {
	rec, _ := newTestRecorder(t)
	for _, tc := range []struct {
		name  string
		node  string
		chunk int
		want  string
	}{
		{name: "empty chunk", node: testCaller.Node, chunk: 0, want: "at least one byte"},
		{name: "node escaping the run", node: "../escape", chunk: testChunkBytes, want: "single path element"},
		{name: "empty node", node: "", chunk: testChunkBytes, want: "single path element"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := rec.hub.Watch(t.Context(), watchRun(rec), tc.node, tc.chunk, func(Event) error { return nil })
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Watch = %v, want %q", err, tc.want)
			}
		})
	}
}

// TestWatchReplaysThenFollows checks recorded exchanges are replayed from
// the files in order of start, bodies split at the chunk size, then a new
// exchange streams live, and the watch ends cleanly with the run.
func TestWatchReplaysThenFollows(t *testing.T) {
	rec, _ := newTestRecorder(t)
	run := watchRun(rec)
	recordExchange(t, rec, `{"n":1}`, "data: one\n\n")
	recordExchange(t, rec, `{"n":2}`, "data: two\n\n")

	w := startWatch(context.Background(), t, rec.hub, run, 4, nil)
	recordExchange(t, rec, `{"n":3}`, "data: three\n\n")
	events := w.collect(t, 3)
	got := views(t, events)
	if len(got) != 3 {
		t.Fatalf("got %d exchanges, want 3", len(got))
	}
	for i, body := range []string{"one", "two", "three"} {
		assertExchange(t, got[i], `{"n":`+string(rune('1'+i))+`}`, "data: "+body+"\n\n")
	}
	for _, ev := range events {
		if len(ev.Data) > 4 {
			t.Fatalf("event %+v exceeds the 4-byte chunk", ev)
		}
	}
	if got[0].id >= got[1].id || got[1].id >= got[2].id {
		t.Fatalf("exchanges out of start order: %s, %s, %s", got[0].id, got[1].id, got[2].id)
	}

	if err := run.Close(t.Context(), observer.CloseDestroy, fixedNow); err != nil {
		t.Fatal(err)
	}
	if err := w.end(t); err != nil {
		t.Fatalf("watch ended with %v, want nil on run close", err)
	}
	if subscribers(rec.hub, run) != 0 {
		t.Fatal("an ended watcher is still subscribed")
	}
}

// TestWatchDeliversAnInFlightExchangeWhole checks an exchange already in
// flight at subscribe time is delivered once, whole, from its files when it
// finishes, and nothing of it streams before.
func TestWatchDeliversAnInFlightExchangeWhole(t *testing.T) {
	rec, _ := newTestRecorder(t)
	ex := beginExchange(t, rec, `{"pending":true}`)
	body, err := ex.teeResponse(t.Context(), 200, "text/event-stream", io.NopCloser(strings.NewReader("data: a\n\ndata: b\n\n")))
	if err != nil {
		t.Fatal(err)
	}
	r := bufio.NewReaderSize(body, 16)
	if _, err := r.ReadString('\n'); err != nil {
		t.Fatal(err)
	}

	w := startWatch(context.Background(), t, rec.hub, watchRun(rec), testChunkBytes, nil)
	w.assertQuiet(t)
	if _, err := io.ReadAll(r); err != nil {
		t.Fatal(err)
	}
	if err := ex.close(t.Context()); err != nil {
		t.Fatal(err)
	}
	got := views(t, w.collect(t, 1))
	assertExchange(t, got[0], `{"pending":true}`, "data: a\n\ndata: b\n\n")
	w.assertQuiet(t)
}

// TestWatchHandOffDuringReplay checks the replay hand-off: an exchange
// finishing while the replay is sending an earlier one, and one starting
// meanwhile, each arrive exactly once, in order of start.
func TestWatchHandOffDuringReplay(t *testing.T) {
	rec, _ := newTestRecorder(t)
	run := watchRun(rec)
	recordExchange(t, rec, "first", "1")
	pending := beginExchange(t, rec, "second")

	block := make(chan struct{})
	w := startWatch(context.Background(), t, rec.hub, run, testChunkBytes, block)
	// The watcher is stuck emitting the first exchange
	endExchange(t, pending, "2")
	recordExchange(t, rec, "third", "3")
	close(block)

	got := views(t, w.collect(t, 3))
	if len(got) != 3 {
		t.Fatalf("got %d exchanges, want 3", len(got))
	}
	for i, want := range [][2]string{{"first", "1"}, {"second", "2"}, {"third", "3"}} {
		assertExchange(t, got[i], want[0], want[1])
	}
	w.assertQuiet(t)
}

// TestWatchSkipsAPendingLineInTheIndex checks an exchange whose index line
// is written but whose end is not yet announced at subscribe time is sent
// once, on its end, not also from the index.
func TestWatchSkipsAPendingLineInTheIndex(t *testing.T) {
	rec, _ := newTestRecorder(t)
	ex := beginExchange(t, rec, "req")
	if _, err := ex.teeResponse(t.Context(), 200, "text/event-stream", io.NopCloser(strings.NewReader(""))); err != nil {
		t.Fatal(err)
	}
	// Close's first half: the line lands before the hub hears of the end
	ex.meta.Finished = fixedNow
	if err := rec.appendIndex(ex.run, ex.dir, record{ID: ex.meta.ID, Status: 200, ResponseContentType: "text/event-stream"}); err != nil {
		t.Fatal(err)
	}

	w := startWatch(context.Background(), t, rec.hub, watchRun(rec), testChunkBytes, nil)
	w.assertQuiet(t)
	rec.hub.finish(ex.key, ex.meta)
	got := views(t, w.collect(t, 1))
	assertExchange(t, got[0], "req", "")
	w.assertQuiet(t)
}

// TestWatchSeesOnlyItsNode checks a watcher never sees another node's
// exchanges.
func TestWatchSeesOnlyItsNode(t *testing.T) {
	rec, _ := newTestRecorder(t)
	w := startWatch(context.Background(), t, rec.hub, watchRun(rec), testChunkBytes, nil)
	other := Caller{Scenario: testCaller.Scenario, Node: "defender"}
	ex, err := rec.open(t.Context(), other, "p", "GET", "/models")
	if err != nil {
		t.Fatal(err)
	}
	if err := ex.close(t.Context()); err != nil {
		t.Fatal(err)
	}
	w.assertQuiet(t)
}

// TestWatchDropsASlowWatcher checks a watcher that stops reading never
// holds the recording back, and ends with ErrWatcherOverflow.
func TestWatchDropsASlowWatcher(t *testing.T) {
	rec, _ := newTestRecorder(t)
	hub := NewHub(1)
	rec.hub = hub
	block := make(chan struct{})
	w := startWatch(context.Background(), t, hub, watchRun(rec), testChunkBytes, block)

	// Recording completes while the watcher is stuck
	recordExchange(t, rec, "req", "resp")
	recordExchange(t, rec, "req", "resp")
	close(block)
	if err := w.end(t); !errors.Is(err, ErrWatcherOverflow) {
		t.Fatalf("watch ended with %v, want ErrWatcherOverflow", err)
	}
	if subscribers(hub, watchRun(rec)) != 0 {
		t.Fatal("a dropped watcher is still subscribed")
	}
}

// TestWatchOverflowsWhileAwaitingAPendingExchange checks the live events
// held back during the replay count against the same bound.
func TestWatchOverflowsWhileAwaitingAPendingExchange(t *testing.T) {
	rec, _ := newTestRecorder(t)
	hub := NewHub(2)
	rec.hub = hub
	pending := beginExchange(t, rec, "held")
	w := startWatch(context.Background(), t, hub, watchRun(rec), testChunkBytes, nil)
	for range 3 {
		recordExchange(t, rec, "live", "x")
	}
	if err := w.end(t); !errors.Is(err, ErrWatcherOverflow) {
		t.Fatalf("watch ended with %v, want ErrWatcherOverflow", err)
	}
	endExchange(t, pending, "late")
}

// TestWatchEndsWhenTheRunClosesMidReplay checks a watcher waiting on a
// pending exchange ends cleanly when the run closes.
func TestWatchEndsWhenTheRunClosesMidReplay(t *testing.T) {
	rec, _ := newTestRecorder(t)
	run := watchRun(rec)
	pending := beginExchange(t, rec, "held")
	w := startWatch(context.Background(), t, rec.hub, run, testChunkBytes, nil)
	if err := run.Close(t.Context(), observer.CloseDestroy, fixedNow); err != nil {
		t.Fatal(err)
	}
	if err := w.end(t); err != nil {
		t.Fatalf("watch ended with %v, want nil", err)
	}
	endExchange(t, pending, "late")
}

// TestWatchEndsWithTheContext checks a cancelled watcher returns the
// context's error.
func TestWatchEndsWithTheContext(t *testing.T) {
	rec, _ := newTestRecorder(t)
	ctx, cancel := context.WithCancel(context.Background())
	w := startWatch(ctx, t, rec.hub, watchRun(rec), testChunkBytes, nil)
	cancel()
	if err := w.end(t); !errors.Is(err, context.Canceled) {
		t.Fatalf("watch ended with %v, want context.Canceled", err)
	}
}

// TestWatchReportsEmitErrors checks a failed emit ends the watch with its
// error, during the replay and live alike.
func TestWatchReportsEmitErrors(t *testing.T) {
	rec, _ := newTestRecorder(t)
	recordExchange(t, rec, "req", "resp")
	boom := errors.New("client gone")
	// One replayed exchange is five steps; each one's failure ends the watch
	for failAt := 1; failAt <= 5; failAt++ {
		calls := 0
		err := rec.hub.Watch(context.Background(), watchRun(rec), testCaller.Node, testChunkBytes, func(Event) error {
			calls++
			if calls == failAt {
				return boom
			}
			return nil
		})
		if !errors.Is(err, boom) {
			t.Fatalf("fail at %d: Watch = %v, want the emit error", failAt, err)
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() {
		result <- rec.hub.Watch(ctx, watchRun(rec), testCaller.Node, 2, func(ev Event) error {
			if ev.Kind == RequestBytes && string(ev.Data) == "li" {
				return boom
			}
			return nil
		})
	}()
	deadline := time.Now().Add(waitTimeout)
	for subscribers(rec.hub, watchRun(rec)) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("watcher never subscribed")
		}
		time.Sleep(time.Millisecond)
	}
	recordExchange(t, rec, "live", "x")
	select {
	case err := <-result:
		if !errors.Is(err, boom) {
			t.Fatalf("live Watch = %v, want the emit error", err)
		}
	case <-time.After(waitTimeout):
		t.Fatal("live watch did not end")
	}
}

// TestWatchMissingBodyFile checks a replay whose body file vanished fails
// instead of sending a partial exchange as whole.
func TestWatchMissingBodyFile(t *testing.T) {
	rec, root := newTestRecorder(t)
	recordExchange(t, rec, "req", "resp")
	id := readIndex(t, root, testCaller)[0].ID
	if err := os.Remove(filepath.Join(callerDir(root, testCaller), id+responseSuffix)); err != nil {
		t.Fatal(err)
	}
	err := rec.hub.Watch(context.Background(), watchRun(rec), testCaller.Node, testChunkBytes, func(Event) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "open body file") {
		t.Fatalf("Watch = %v, want a body file error", err)
	}
}

// TestReadIndexPrefix checks the index reader: a missing or empty prefix
// holds nothing, a trailing partial line is skipped, a corrupt line fails.
func TestReadIndexPrefix(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, indexName)
	if recs, err := readIndexPrefix(path, 0); err != nil || recs != nil {
		t.Fatalf("empty prefix = %v, %v", recs, err)
	}
	if _, err := readIndexPrefix(path, 10); err == nil {
		t.Fatal("a missing index with a size succeeded")
	}
	content := `{"id":"a"}` + "\n" + `{"id":"b"`
	if err := os.WriteFile(path, []byte(content), filePerm); err != nil {
		t.Fatal(err)
	}
	recs, err := readIndexPrefix(path, int64(len(content)))
	if err != nil || len(recs) != 1 || recs[0].ID != "a" {
		t.Fatalf("partial line: %v, %v", recs, err)
	}
	if err := os.WriteFile(path, []byte("not json\n"), filePerm); err != nil {
		t.Fatal(err)
	}
	if _, err := readIndexPrefix(path, 9); err == nil {
		t.Fatal("a corrupt line succeeded")
	}
}

// TestWatchStatError checks a watcher refuses an index it cannot stat.
func TestWatchStatError(t *testing.T) {
	rec, root := newTestRecorder(t)
	// The node's directory is a regular file, so its index cannot be stat'ed
	if err := os.MkdirAll(filepath.Join(root, modelDir), dirPerm); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(callerDir(root, testCaller), nil, filePerm); err != nil {
		t.Fatal(err)
	}
	err := rec.hub.Watch(context.Background(), watchRun(rec), testCaller.Node, testChunkBytes, func(Event) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "stat index") {
		t.Fatalf("Watch = %v, want a stat error", err)
	}
}

// TestProxyStreamsSSEToWatchers checks a streamed completion reaches a
// watcher chunk by chunk as the proxy relays it -- the first event while the
// upstream still holds the rest -- with the same bytes the actor gets.
func TestProxyStreamsSSEToWatchers(t *testing.T) {
	release := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: first\n\n")
		w.(http.Flusher).Flush()
		<-release
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer upstream.Close()
	f := newProxyFixture(t, upstream.URL)
	w := startWatch(context.Background(), t, f.hub, f.run, testChunkBytes, nil)

	resp := f.post(t, "/chat/completions", f.token, `{"stream":true}`)
	// The first event reaches the watcher before the upstream goes on
	var early []Event
	timeout := time.After(waitTimeout)
	for len(early) == 0 || early[len(early)-1].Kind != ResponseBytes {
		select {
		case ev := <-w.events:
			early = append(early, ev)
		case <-timeout:
			t.Fatalf("no live response chunk before release; got %+v", early)
		}
	}
	if got := string(early[len(early)-1].Data); got != "data: first\n\n" {
		t.Fatalf("first live chunk = %q", got)
	}
	close(release)
	relayed, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()

	got := views(t, append(early, w.collect(t, 1)...))
	if len(got) != 1 || got[0].response != string(relayed) || got[0].request != `{"stream":true}` {
		t.Fatalf("watched %+v, actor got %q", got, relayed)
	}
	if got[0].final.Status != http.StatusOK || got[0].final.Provider != "primary" {
		t.Fatalf("final = %+v", got[0].final)
	}
}

// TestWatchDropsAWatcherPastItsByteBound checks a watcher holding more than
// maxWatcherBufferBytes of body bytes is dropped with ErrWatcherOverflow,
// even with room left in its event buffer.
func TestWatchDropsAWatcherPastItsByteBound(t *testing.T) {
	rec, _ := newTestRecorder(t)
	run := watchRun(rec)
	block := make(chan struct{})
	slice := make([]byte, 1<<20)
	// One emit per slice, so the collected events stay within their channel
	w := startWatch(context.Background(), t, rec.hub, run, len(slice), block)
	key := watchKey{run: run, node: testCaller.Node}
	events := maxWatcherBufferBytes/len(slice) + 2
	if events >= testBufferEvents {
		t.Fatalf("the test needs %d events, more than the %d-event buffer", events, testBufferEvents)
	}
	for range events {
		rec.hub.publish(key, Event{Kind: ResponseBytes, ID: "live", Data: slice})
	}
	close(block)
	if err := w.end(t); !errors.Is(err, ErrWatcherOverflow) {
		t.Fatalf("watch ended with %v, want ErrWatcherOverflow", err)
	}
}
