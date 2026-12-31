package modelproxy

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"heracles/backend/orchestration/observer"
	"heracles/backend/schema"
)

// upstreamKey is the provider key the proxy must send upstream.
const upstreamKey = "operator-secret"

// testConfig is the proxy configuration every fixture uses: failover after
// two consecutive errors.
var testConfig = Config{AllowedPaths: []string{"/v1/chat/completions", "/chat/completions"}, FailoverErrors: 2, MaxRequestBytes: 1 << 20}

// proxyFixture is a running proxy with one actor token already minted.
type proxyFixture struct {
	proxy *httptest.Server
	root  string
	token string
	// reg issued token; run is the open run the proxy records into.
	reg *Registry
	run *observer.Run
}

// newProxyFixture starts a proxy whose test caller's chain is the single
// provider at upstream, keyed with upstreamKey.
func newProxyFixture(t *testing.T, upstream string) proxyFixture {
	t.Helper()
	return newChainFixture(t, []schema.ModelProvider{{Name: "primary", BaseURL: upstream, Model: "pinned", APIKey: upstreamKey}})
}

// newChainFixture starts a proxy with testConfig, with a token for testCaller bound to providers.
func newChainFixture(t *testing.T, providers []schema.ModelProvider) proxyFixture {
	t.Helper()
	return startProxy(t, testConfig, providers)
}

// startProxy starts a proxy with cfg, recording into a fresh run, and mints a token for testCaller bound to providers.
func startProxy(t *testing.T, cfg Config, providers []schema.ModelProvider) proxyFixture {
	t.Helper()
	reg := NewRegistry()
	token, err := reg.Issue(testCaller.Scenario, testCaller.Node, providers)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	run := openTestRun(t)
	p := New(cfg, reg, fakeRuns{testCaller.Scenario: run}.of, slog.New(slog.DiscardHandler))
	srv := httptest.NewServer(p)
	t.Cleanup(srv.Close)
	return proxyFixture{proxy: srv, root: run.Dir, token: token, reg: reg, run: run}
}

// activeProvider returns the index of the provider now serving the
// fixture's caller.
func (f proxyFixture) activeProvider(t *testing.T) int {
	t.Helper()
	rt, ok := f.reg.routeOf(f.token)
	if !ok {
		t.Fatal("the fixture's token no longer resolves")
	}
	active, _ := rt.current()
	return active
}

// post sends body to path on the proxy with the given bearer token; the
// caller closes the response body.
func (f proxyFixture) post(t *testing.T, path, token, body string) *http.Response {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, f.proxy.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("post: %v", err)
	}
	return resp
}

// TestProxyRejectsUnknownToken checks a call without a minted token never
// reaches the upstream and leaves no record.
func TestProxyRejectsUnknownToken(t *testing.T) {
	hit := false
	upstream := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hit = true }))
	defer upstream.Close()
	f := newProxyFixture(t, upstream.URL)

	for _, token := range []string{"", "forged"} {
		resp := f.post(t, "/chat/completions", token, "{}")
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("token %q: status = %d, want 401", token, resp.StatusCode)
		}
	}
	if hit {
		t.Fatal("an unauthenticated call reached the upstream")
	}
	if _, err := os.Stat(filepath.Join(f.root, modelDir)); err == nil {
		t.Fatal("an unauthenticated call left a record")
	}
}

// TestProxyForwardsAndRecords checks a non-streamed call is re-targeted
// under the provider's base path with its key and model, relayed back
// verbatim, and recorded byte for byte as it went upstream.
func TestProxyForwardsAndRecords(t *testing.T) {
	const reqBody = `{"model":"m","messages":[]}`
	const sentBody = `{"messages":[],"model":"pinned"}`
	const respBody = `{"choices":[{"message":{"content":"ok"}}]}`
	var gotPath, gotAuth, gotBody string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotAuth = r.URL.RequestURI(), r.Header.Get("Authorization")
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, respBody)
	}))
	defer upstream.Close()
	f := newProxyFixture(t, upstream.URL+"/v1")

	resp := f.post(t, "/chat/completions?trace=1", f.token, reqBody)
	relayed, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || string(relayed) != respBody {
		t.Fatalf("relayed %d %q", resp.StatusCode, relayed)
	}
	if gotPath != "/v1/chat/completions?trace=1" {
		t.Fatalf("upstream path = %q, want the base path joined", gotPath)
	}
	if gotAuth != "Bearer "+upstreamKey {
		t.Fatalf("upstream Authorization = %q, want the operator key", gotAuth)
	}
	if gotBody != sentBody {
		t.Fatalf("upstream body = %q, want %q", gotBody, sentBody)
	}

	_ = resp.Body.Close()
	rec := waitForRecord(t, f.root)
	if rec.Status != http.StatusOK || rec.URI != "/chat/completions?trace=1" || rec.Provider != "primary" || rec.Error != "" {
		t.Fatalf("record = %+v", rec)
	}
	if body := readBody(t, f.root, testCaller, rec.ID+requestSuffix); body != sentBody {
		t.Fatalf("recorded request = %q", body)
	}
	if body := readBody(t, f.root, testCaller, rec.ID+responseSuffix); body != respBody {
		t.Fatalf("recorded response = %q", body)
	}
}

// TestProxyStreamsSSE checks a streamed completion reaches the actor chunk
// by chunk -- the first event arrives while the upstream is still holding
// the rest -- and the whole stream is recorded.
func TestProxyStreamsSSE(t *testing.T) {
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

	resp := f.post(t, "/chat/completions", f.token, `{"stream":true}`)
	reader := bufio.NewReader(resp.Body)
	line, err := reader.ReadString('\n')
	if err != nil || line != "data: first\n" {
		t.Fatalf("first line = %q, %v; want it before the upstream finishes", line, err)
	}
	close(release)
	rest, _ := io.ReadAll(reader)
	if string(rest) != "\ndata: [DONE]\n\n" {
		t.Fatalf("rest of stream = %q", rest)
	}

	_ = resp.Body.Close()
	rec := waitForRecord(t, f.root)
	if rec.ResponseContentType != "text/event-stream" {
		t.Fatalf("record content type = %q", rec.ResponseContentType)
	}
	if body := readBody(t, f.root, testCaller, rec.ID+responseSuffix); body != "data: first\n\ndata: [DONE]\n\n" {
		t.Fatalf("recorded stream = %q", body)
	}
}

// TestProxyUpstreamDown checks an unreachable upstream answers 502 and the
// failure is recorded.
func TestProxyUpstreamDown(t *testing.T) {
	upstream := httptest.NewServer(http.NotFoundHandler())
	url := upstream.URL
	upstream.Close()
	f := newProxyFixture(t, url)

	resp := f.post(t, "/chat/completions", f.token, "{}")
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", resp.StatusCode)
	}
	rec := waitForRecord(t, f.root)
	if rec.Status != 0 || rec.Error == "" {
		t.Fatalf("record = %+v, want no status and an error", rec)
	}
}

// TestProxyUpstreamAbortsStream checks an upstream dropping mid-stream is
// recorded as an aborted exchange with the bytes relayed so far.
func TestProxyUpstreamAbortsStream(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: partial\n\n")
		w.(http.Flusher).Flush()
		panic(http.ErrAbortHandler)
	}))
	defer upstream.Close()
	f := newProxyFixture(t, upstream.URL)

	resp := f.post(t, "/chat/completions", f.token, "{}")
	_, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	rec := waitForRecord(t, f.root)
	if rec.Error == "" {
		t.Fatalf("record = %+v, want the abort recorded", rec)
	}
	if body := readBody(t, f.root, testCaller, rec.ID+responseSuffix); body != "data: partial\n\n" {
		t.Fatalf("recorded stream = %q", body)
	}
}

// TestProxyCannotRecord checks a call the observer cannot record is refused
// rather than forwarded unrecorded.
func TestProxyCannotRecord(t *testing.T) {
	hit := false
	upstream := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hit = true }))
	defer upstream.Close()
	f := newProxyFixture(t, upstream.URL)
	// A regular file where the model directory belongs blocks the record
	if err := os.WriteFile(filepath.Join(f.root, modelDir), nil, filePerm); err != nil {
		t.Fatal(err)
	}

	resp := f.post(t, "/chat/completions", f.token, "{}")
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", resp.StatusCode)
	}
	if hit {
		t.Fatal("an unrecordable call reached the upstream")
	}
}

// TestProxyChatCompletionsRoundTrip is the wire-boundary check: a client of
// the OpenAI /chat/completions dialect, holding only the proxy address and
// its identity token, streams a completion from an upstream speaking the
// same dialect; it receives the upstream's stream byte for byte, and the
// recorded response is exactly that stream.
func TestProxyChatCompletionsRoundTrip(t *testing.T) {
	const stream = "data: {\"choices\":[{\"delta\":{\"content\":\"hel\"}}]}\n\n" +
		"data: {\"choices\":[{\"delta\":{\"content\":\"lo\"},\"finish_reason\":\"stop\"}]}\n\n" +
		"data: {\"choices\":[],\"usage\":{\"prompt_tokens\":3,\"completion_tokens\":2}}\n\n" +
		"data: [DONE]\n\n"
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer "+upstreamKey {
			http.Error(w, fmt.Sprintf("unexpected %s %q", r.URL.Path, r.Header.Get("Authorization")), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, stream)
	}))
	defer upstream.Close()
	f := newProxyFixture(t, upstream.URL+"/v1")

	resp := f.post(t, "/chat/completions", f.token, `{"model":"m","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	got, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil || resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("response = %d %q (%v)", resp.StatusCode, resp.Header.Get("Content-Type"), err)
	}
	if string(got) != stream {
		t.Fatalf("relayed stream = %q", got)
	}
	if text, in, out := completionOf(t, string(got)); text != "hello" || in != 3 || out != 2 {
		t.Fatalf("got text %q, usage %d in %d out", text, in, out)
	}

	rec := waitForRecord(t, f.root)
	if body := readBody(t, f.root, testCaller, rec.ID+responseSuffix); body != stream {
		t.Fatalf("recorded stream = %q", body)
	}
	if body := readBody(t, f.root, testCaller, rec.ID+requestSuffix); !strings.Contains(body, `"hi"`) {
		t.Fatalf("recorded request = %q", body)
	}
}

// completionOf reads a /chat/completions event stream as a client of that
// dialect does: the text of every delta, and the token usage, up to [DONE].
func completionOf(t *testing.T, stream string) (string, int, int) {
	t.Helper()
	var sb strings.Builder
	var inputTokens, outputTokens int
	for _, line := range strings.Split(stream, "\n") {
		data, ok := strings.CutPrefix(line, "data: ")
		if !ok {
			continue
		}
		if data == "[DONE]" {
			return sb.String(), inputTokens, outputTokens
		}
		var chunk struct {
			Choices []struct {
				Delta struct {
					Content string `json:"content"`
				} `json:"delta"`
			} `json:"choices"`
			Usage *struct {
				PromptTokens     int `json:"prompt_tokens"`
				CompletionTokens int `json:"completion_tokens"`
			} `json:"usage"`
		}
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			t.Fatalf("event %q: %v", data, err)
		}
		for _, c := range chunk.Choices {
			sb.WriteString(c.Delta.Content)
		}
		if chunk.Usage != nil {
			inputTokens, outputTokens = chunk.Usage.PromptTokens, chunk.Usage.CompletionTokens
		}
	}
	t.Fatal("the stream never ended with [DONE]")
	return "", 0, 0
}

// waitForRecord returns the caller's single index record, waiting for the
// handler to finalize it: the client can finish reading before the server
// side has closed the exchange.
func waitForRecord(t *testing.T, root string) record {
	t.Helper()
	path := filepath.Join(callerDir(root, testCaller), indexName)
	deadline := time.Now().Add(5 * time.Second)
	for {
		if data, err := os.ReadFile(path); err == nil && len(data) > 0 {
			records := readIndex(t, root, testCaller)
			if len(records) != 1 {
				t.Fatalf("index has %d records, want 1", len(records))
			}
			return records[0]
		}
		if time.Now().After(deadline) {
			t.Fatal("exchange record never written")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestProxyRefusesAPathOutsideTheAllowlist answers 404 for another provider
// endpoint, records nothing and never reaches the upstream.
func TestProxyRefusesAPathOutsideTheAllowlist(t *testing.T) {
	hit := false
	upstream := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hit = true }))
	t.Cleanup(upstream.Close)
	f := newProxyFixture(t, upstream.URL)
	resp := f.post(t, "/files", f.token, "{}")
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound || hit {
		t.Fatalf("status = %d, upstream hit = %v; want 404 and no upstream call", resp.StatusCode, hit)
	}
	if _, err := os.Stat(filepath.Join(f.root, modelDir)); err == nil {
		t.Fatal("a refused path left a record")
	}
}

// TestProxyNeverRelaysUnrecordedBytes checks a response the disk has no
// room for reaches the actor with none of its bytes, as none were recorded.
func TestProxyNeverRelaysUnrecordedBytes(t *testing.T) {
	if !alone(t) {
		return
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		_, _ = io.WriteString(w, "0123456789")
	}))
	t.Cleanup(upstream.Close)
	f := startProxy(t, testConfig, []schema.ModelProvider{{Name: "p", BaseURL: upstream.URL, Model: "m"}})
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, f.proxy.URL+"/chat/completions", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+f.token)
	// Room for the 2-byte request, not for the 10-byte response
	lift := limitFileSize(t, 4)
	// The proxy aborts the reply it cannot record: whether the actor sees
	// the status line first or only a closed connection depends on timing,
	// and both relay nothing.
	var relayed []byte
	if resp, err := http.DefaultClient.Do(req); err == nil {
		relayed, _ = io.ReadAll(resp.Body)
		_ = resp.Body.Close()
	}
	lift()
	if len(relayed) != 0 {
		t.Fatalf("actor received %q, none of it recorded", relayed)
	}
	if body := readBody(t, f.root, testCaller, firstBodyFile(t, f.root, responseSuffix)); body != "" {
		t.Fatalf("recorded response = %q, want nothing", body)
	}
}

// TestProxyRecordFailureIsNotTheProviders checks a call the observer cannot
// record while it is relayed is answered 500 and never moves the caller off
// a healthy provider, whatever the failover threshold.
func TestProxyRecordFailureIsNotTheProviders(t *testing.T) {
	if !alone(t) {
		return
	}
	for _, tc := range []struct {
		name string
		// blockResponse makes the upstream create the response file first, and
		// fullDisk leaves no room for the request
		blockResponse, fullDisk bool
	}{
		{name: "request on a full disk", fullDisk: true},
		{name: "response file cannot be created", blockResponse: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var dir string
			primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				if tc.blockResponse {
					requests, _ := filepath.Glob(filepath.Join(dir, "*"+requestSuffix))
					for _, req := range requests {
						_ = os.WriteFile(strings.TrimSuffix(req, requestSuffix)+responseSuffix, nil, filePerm)
					}
				}
				_, _ = io.WriteString(w, "ok")
			}))
			t.Cleanup(primary.Close)
			secondary, hits := fakeProvider(t, http.StatusOK)
			cfg := testConfig
			cfg.FailoverErrors = 1
			f := startProxy(t, cfg, []schema.ModelProvider{
				{Name: "a", BaseURL: primary.URL, Model: "m"},
				{Name: "b", BaseURL: secondary, Model: "m"},
			})
			dir = callerDir(f.root, testCaller)
			if tc.fullDisk {
				limitFileSize(t, 1)
			}
			if got := f.call(t); got != http.StatusInternalServerError {
				t.Fatalf("status = %d, want 500", got)
			}
			if active := f.activeProvider(t); active != 0 || hits.count() != 0 {
				t.Fatalf("active provider = %d, secondary calls = %d; want the primary kept", active, hits.count())
			}
		})
	}
}

// firstBodyFile returns the name of the caller's only body file with suffix.
func firstBodyFile(t *testing.T, root, suffix string) string {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(callerDir(root, testCaller), "*"+suffix))
	if err != nil || len(matches) != 1 {
		t.Fatalf("body files %q = %v, %v; want one", suffix, matches, err)
	}
	return filepath.Base(matches[0])
}

// providerHits counts the calls one fake provider receives and keeps the
// last one's Authorization header and body.
type providerHits struct {
	mu    sync.Mutex
	calls int
	auth  string
	body  string
}

// fakeProvider starts an upstream answering every call with status, and
// returns its URL and its hits.
func fakeProvider(t *testing.T, status int) (string, *providerHits) {
	t.Helper()
	hits := &providerHits{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		hits.mu.Lock()
		hits.calls++
		hits.auth, hits.body = r.Header.Get("Authorization"), string(b)
		hits.mu.Unlock()
		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	return srv.URL, hits
}

// count returns how many calls the provider received.
func (h *providerHits) count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.calls
}

// call posts one completion through f and returns its status.
func (f proxyFixture) call(t *testing.T) int {
	t.Helper()
	resp := f.post(t, "/chat/completions", f.token, `{"model":"agent-choice"}`)
	_, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	return resp.StatusCode
}

// TestProxyFailsOverAfterRepeatedErrors checks a failing provider keeps
// serving until FailoverErrors consecutive errors, after which calls go to
// the next provider with that provider's model and no key when it has none,
// and each record names the provider that served it.
func TestProxyFailsOverAfterRepeatedErrors(t *testing.T) {
	failing, first := fakeProvider(t, http.StatusServiceUnavailable)
	healthy, second := fakeProvider(t, http.StatusOK)
	f := newChainFixture(t, []schema.ModelProvider{
		{Name: "cloud", BaseURL: failing, Model: "big", APIKey: upstreamKey},
		{Name: "local", BaseURL: healthy, Model: "small"},
	})

	for i := range testConfig.FailoverErrors {
		if got := f.call(t); got != http.StatusServiceUnavailable {
			t.Fatalf("call %d: status = %d, want the provider's 503 relayed", i, got)
		}
	}
	if got := f.call(t); got != http.StatusOK {
		t.Fatalf("call after failover: status = %d, want 200", got)
	}
	if first.count() != testConfig.FailoverErrors || second.count() != 1 {
		t.Fatalf("calls = %d, %d; want %d then 1", first.count(), second.count(), testConfig.FailoverErrors)
	}
	if second.auth != "" || second.body != `{"model":"small"}` {
		t.Fatalf("fallback got auth %q body %q, want no key and its own model", second.auth, second.body)
	}
	records := waitForRecords(t, f.root, testConfig.FailoverErrors+1)
	var providers []string
	for _, r := range records {
		providers = append(providers, r.Provider)
	}
	if want := []string{"cloud", "cloud", "local"}; !slices.Equal(providers, want) {
		t.Fatalf("recorded providers = %v, want %v", providers, want)
	}
}

// TestProxyFailsOverWhenAnswersBreak checks an answer of status 200 the provider cuts counts
// as its failure: enough of them in a row move the caller to the next provider.
func TestProxyFailsOverWhenAnswersBreak(t *testing.T) {
	cutting := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "data: partial\n\n")
		w.(http.Flusher).Flush()
		panic(http.ErrAbortHandler)
	}))
	t.Cleanup(cutting.Close)
	healthy, hits := fakeProvider(t, http.StatusOK)
	f := newChainFixture(t, []schema.ModelProvider{
		{Name: "cutting", BaseURL: cutting.URL, Model: "m"},
		{Name: "healthy", BaseURL: healthy, Model: "m"},
	})
	for i := range testConfig.FailoverErrors {
		if active := f.activeProvider(t); active != 0 {
			t.Fatalf("active provider = %d after %d broken answers, want the first", active, i)
		}
		f.call(t)
	}
	f.call(t)
	if hits.count() != 1 {
		t.Fatalf("calls to the healthy provider = %d, want 1", hits.count())
	}
}

// TestProxyTakesAnswersTheActorLeavesAsSuccesses checks an answer its actor leaves before its end,
// as clients do at the last event of a stream, clears the failures before it.
func TestProxyTakesAnswersTheActorLeavesAsSuccesses(t *testing.T) {
	var failing atomic.Bool
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The server notices a gone client only once the body is read
		_, _ = io.ReadAll(r.Body)
		if failing.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = io.WriteString(w, "data: partial\n\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	t.Cleanup(provider.Close)
	spare, _ := fakeProvider(t, http.StatusOK)
	f := newChainFixture(t, []schema.ModelProvider{
		{Name: "provider", BaseURL: provider.URL, Model: "m"},
		{Name: "spare", BaseURL: spare, Model: "m"},
	})
	fail := func() {
		failing.Store(true)
		f.call(t)
		failing.Store(false)
	}

	for range testConfig.FailoverErrors - 1 {
		fail()
	}
	left := testConfig.FailoverErrors + 1
	for range left {
		resp := f.post(t, "/chat/completions", f.token, "{}")
		// Closing a body that has not ended drops the connection
		_ = resp.Body.Close()
	}
	for _, r := range waitForRecords(t, f.root, testConfig.FailoverErrors-1+left) {
		if r.Status == http.StatusOK && r.Error != "" {
			t.Fatalf("record = %+v, want no error: the actor had what it wanted", r)
		}
	}
	if active := f.activeProvider(t); active != 0 {
		t.Fatalf("active provider = %d after answers their actor left, want the first", active)
	}
	fail()
	if active := f.activeProvider(t); active != 0 {
		t.Fatalf("active provider = %d, want the first: the failures are not consecutive", active)
	}
}

// TestProxyChoosesTheProviderOnceTheBodyIsRead checks a call whose body is still arriving
// when its caller moves on goes to the provider then active.
func TestProxyChoosesTheProviderOnceTheBodyIsRead(t *testing.T) {
	failing, _ := fakeProvider(t, http.StatusServiceUnavailable)
	healthy, hits := fakeProvider(t, http.StatusOK)
	f := newChainFixture(t, []schema.ModelProvider{
		{Name: "failing", BaseURL: failing, Model: "m"},
		{Name: "healthy", BaseURL: healthy, Model: "small"},
	})
	body, write := io.Pipe()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, f.proxy.URL+"/chat/completions", body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+f.token)
	status := make(chan int, 1)
	go func() {
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			status <- 0
			return
		}
		_ = resp.Body.Close()
		status <- resp.StatusCode
	}()
	// The write returns once the client takes it, so the call is on its way
	if _, err := io.WriteString(write, `{"model":`); err != nil {
		t.Fatal(err)
	}
	rt, _ := f.reg.routeOf(f.token)
	inFlight := func() int {
		rt.mu.Lock()
		defer rt.mu.Unlock()
		return rt.inFlight
	}
	for deadline := time.Now().Add(5 * time.Second); inFlight() == 0; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the slow call was never admitted")
		}
	}

	for range testConfig.FailoverErrors {
		f.call(t)
	}
	if _, err := io.WriteString(write, `"agent-choice"}`); err != nil {
		t.Fatal(err)
	}
	_ = write.Close()
	if got := <-status; got != http.StatusOK || hits.body != `{"model":"small"}` {
		t.Fatalf("slow call: status = %d, body at the healthy provider = %q; want 200 with its model", got, hits.body)
	}
}

// TestProxyIgnoresRequestErrors checks a 4xx blamed on the request never
// moves the caller off its provider, and the last provider of a chain keeps
// serving however often it fails.
func TestProxyIgnoresRequestErrors(t *testing.T) {
	rejecting, hits := fakeProvider(t, http.StatusBadRequest)
	f := newChainFixture(t, []schema.ModelProvider{{Name: "only", BaseURL: rejecting, Model: "m"}})
	for range testConfig.FailoverErrors + 1 {
		f.call(t)
	}
	if hits.count() != testConfig.FailoverErrors+1 {
		t.Fatalf("calls = %d, want every call on the only provider", hits.count())
	}
}

// TestProxyIgnoresCancelledCalls checks calls their actor gives up before a
// reply never move it off its provider, and are recorded as failed.
func TestProxyIgnoresCancelledCalls(t *testing.T) {
	reached := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		// The server notices a gone client only once the body is read
		_, _ = io.ReadAll(r.Body)
		reached <- struct{}{}
		<-r.Context().Done()
	}))
	t.Cleanup(slow.Close)
	spare, hits := fakeProvider(t, http.StatusOK)
	f := newChainFixture(t, []schema.ModelProvider{
		{Name: "slow", BaseURL: slow.URL, Model: "m"},
		{Name: "spare", BaseURL: spare, Model: "m"},
	})
	for range testConfig.FailoverErrors + 1 {
		ctx, cancel := context.WithCancel(t.Context())
		go func() {
			<-reached
			cancel()
		}()
		if resp, err := postWithin(ctx, f.proxy.URL+"/chat/completions", f.token); err == nil {
			_ = resp.Body.Close()
			t.Fatal("a cancelled call got a reply")
		}
	}
	for _, r := range waitForRecords(t, f.root, testConfig.FailoverErrors+1) {
		if r.Provider != "slow" || r.Error == "" {
			t.Fatalf("record = %+v, want a failed call to the first provider", r)
		}
	}
	if f.activeProvider(t) != 0 || hits.count() != 0 {
		t.Fatalf("active provider = %d, spare calls = %d; want 0 and none", f.activeProvider(t), hits.count())
	}
}

// TestProxyRefusesAnOversizedBody checks a body over MaxRequestBytes is
// answered 413, never reaches the provider and leaves no record.
func TestProxyRefusesAnOversizedBody(t *testing.T) {
	url, hits := fakeProvider(t, http.StatusOK)
	f := newChainFixture(t, []schema.ModelProvider{{Name: "p", BaseURL: url, Model: "m"}})
	resp := f.post(t, "/chat/completions", f.token, strings.Repeat("x", int(testConfig.MaxRequestBytes)+1))
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusRequestEntityTooLarge || hits.count() != 0 {
		t.Fatalf("status = %d, provider calls = %d; want 413 and none", resp.StatusCode, hits.count())
	}
	if _, err := os.Stat(filepath.Join(f.root, modelDir)); err == nil {
		t.Fatal("an oversized call left a record")
	}
}

// TestWithModel checks the model is replaced only in a JSON object that
// names one.
func TestWithModel(t *testing.T) {
	for in, want := range map[string]string{
		`{"model":"a","n":1}`: `{"model":"b","n":1}`,
		`{"n":1}`:             `{"n":1}`,
		`not json`:            `not json`,
		``:                    ``,
		`["model"]`:           `["model"]`,
	} {
		if got := string(withModel([]byte(in), "b")); got != want {
			t.Errorf("withModel(%q) = %q, want %q", in, got, want)
		}
	}
}

// waitForRecords returns the caller's index once it holds n records.
func waitForRecords(t *testing.T, root string, n int) []record {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(callerDir(root, testCaller), indexName)); err == nil {
			if records := readIndex(t, root, testCaller); len(records) == n {
				return records
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("index never reached %d records", n)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestProxyBoundsConcurrentCalls checks a call past maxCallsPerCaller calls
// of its caller, or past maxCalls in total, is refused with 503 and a
// Retry-After before it is recorded or forwarded, while the calls in flight
// go on.
func TestProxyBoundsConcurrentCalls(t *testing.T) {
	for _, tc := range []struct {
		name string
		// busy callers each hold maxCallsPerCaller calls; the extra call comes
		// from the first of them, or from a fresh caller when fresh is set
		busy  int
		fresh bool
	}{
		{name: "per caller", busy: 1},
		{name: "in total", busy: maxCalls / maxCallsPerCaller, fresh: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			arrived := make(chan struct{}, maxCalls+1)
			release := make(chan struct{})
			var once sync.Once
			free := func() { once.Do(func() { close(release) }) }
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				arrived <- struct{}{}
				<-release
				_, _ = io.WriteString(w, "ok")
			}))
			t.Cleanup(upstream.Close)
			// Registered after Close, so it runs first and no handler stays held
			t.Cleanup(free)
			reg := NewRegistry()
			chain := []schema.ModelProvider{{Name: "p", BaseURL: upstream.URL, Model: "m"}}
			tokens := make([]string, tc.busy+1)
			for i := range tokens {
				token, err := reg.Issue(testCaller.Scenario, fmt.Sprintf("actor%d", i), chain)
				if err != nil {
					t.Fatal(err)
				}
				tokens[i] = token
			}
			run := openTestRun(t)
			p := New(testConfig, reg, fakeRuns{testCaller.Scenario: run}.of, slog.New(slog.DiscardHandler))
			srv := httptest.NewServer(p)
			t.Cleanup(srv.Close)
			f := proxyFixture{proxy: srv}

			// Fill the bound with calls the upstream holds
			var wg sync.WaitGroup
			held := tc.busy * maxCallsPerCaller
			for i := range held {
				wg.Go(func() {
					resp := f.post(t, "/chat/completions", tokens[i/maxCallsPerCaller], "{}")
					_, _ = io.ReadAll(resp.Body)
					_ = resp.Body.Close()
				})
			}
			for range held {
				select {
				case <-arrived:
				case <-time.After(5 * time.Second):
					t.Fatal("the held calls never reached the upstream")
				}
			}

			extra := tokens[0]
			if tc.fresh {
				extra = tokens[tc.busy]
			}
			resp, err := postWithin(t.Context(), srv.URL+"/chat/completions", extra)
			free()
			wg.Wait()
			if err != nil {
				t.Fatalf("extra call: %v, want a prompt refusal", err)
			}
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusServiceUnavailable || resp.Header.Get("Retry-After") == "" {
				t.Fatalf("extra call = %d, Retry-After %q; want 503 with a Retry-After", resp.StatusCode, resp.Header.Get("Retry-After"))
			}
			if len(arrived) != 0 {
				t.Fatal("the refused call reached the upstream")
			}
			requests, _ := filepath.Glob(filepath.Join(run.Dir, modelDir, "*", "*"+requestSuffix))
			if len(requests) != held {
				t.Fatalf("recorded %d requests, want only the %d held calls", len(requests), held)
			}
			// The bound frees up once the held calls are done
			if got := f.post(t, "/chat/completions", extra, "{}"); got.StatusCode == http.StatusServiceUnavailable {
				t.Fatal("a call after the others ended was still refused")
			} else {
				_ = got.Body.Close()
			}
		})
	}
}

// postWithin posts an empty JSON body to url with token, giving up after
// five seconds; the caller closes the response body.
func postWithin(ctx context.Context, url, token string) (*http.Response, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader("{}"))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	// Read the body now, so the deadline cannot cut it later
	body, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	resp.Body = io.NopCloser(bytes.NewReader(body))
	return resp, err
}

// TestProxyRecordsAResponseReadable checks a provider that compresses for the clients that
// accept it answers the proxy plainly, so the recorded body can be read.
func TestProxyRecordsAResponseReadable(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Accept-Encoding"); got != "identity" {
			t.Errorf("Accept-Encoding upstream = %q, want identity", got)
		}
		_, _ = io.WriteString(w, `{"plain": true}`)
	}))
	t.Cleanup(upstream.Close)
	f := newProxyFixture(t, upstream.URL)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, f.proxy.URL+"/chat/completions", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+f.token)
	req.Header.Set("Accept-Encoding", "gzip, br")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
}
