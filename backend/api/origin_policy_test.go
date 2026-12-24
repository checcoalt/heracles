package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"heracles/backend/orchestration/session"

	"heracles/backend/config"

	"github.com/coder/websocket"
)

// testPolicy allows the backend's own origin and a Vite dev server's.
func testPolicy() *OriginPolicy {
	origins, hosts := config.API{AllowedOrigins: []string{"http://127.0.0.1:8080", "http://localhost:5173"}}.AllowedOriginSet()
	return NewOriginPolicy(origins, hosts, slog.New(slog.DiscardHandler))
}

func TestOriginPolicyDecisions(t *testing.T) {
	h := testPolicy().Wrap(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	cases := []struct {
		name    string
		host    string
		headers http.Header
		want    int
	}{
		{"backend page", "127.0.0.1:8080", http.Header{"Origin": {"http://127.0.0.1:8080"}}, http.StatusNoContent},
		{"vite page through the proxy", "localhost:5173", http.Header{"Origin": {"http://localhost:5173"}}, http.StatusNoContent},
		{"host in capitals", "LOCALHOST:5173", http.Header{"Origin": {"http://localhost:5173"}}, http.StatusNoContent},
		{"navigation", "127.0.0.1:8080", http.Header{"Sec-Fetch-Site": {"none"}}, http.StatusNoContent},
		{"same-origin asset", "127.0.0.1:8080", http.Header{"Sec-Fetch-Site": {"same-origin"}}, http.StatusNoContent},
		{"local non-browser client", "127.0.0.1:8080", nil, http.StatusNoContent},
		{"forwarded headers are ignored", "127.0.0.1:8080", http.Header{"Origin": {"http://127.0.0.1:8080"}, "X-Forwarded-Proto": {"https"}, "X-Forwarded-For": {"203.0.113.9"}, "X-Forwarded-Host": {"evil.example"}}, http.StatusNoContent},
		{"dns rebinding", "evil.example:8080", http.Header{"Origin": {"http://evil.example:8080"}}, http.StatusForbidden},
		{"dns rebinding without origin", "evil.example:8080", nil, http.StatusForbidden},
		{"forwarded host cannot vouch", "evil.example:8080", http.Header{"X-Forwarded-Host": {"127.0.0.1:8080"}, "Origin": {"http://127.0.0.1:8080"}}, http.StatusForbidden},
		{"another port of an allowed host", "127.0.0.1:9090", http.Header{"Origin": {"http://127.0.0.1:9090"}}, http.StatusForbidden},
		{"lan address", "192.168.1.10:8080", http.Header{"Origin": {"http://192.168.1.10:8080"}}, http.StatusForbidden},
		{"hostile origin", "127.0.0.1:8080", http.Header{"Origin": {"https://evil.example"}}, http.StatusForbidden},
		{"null origin", "127.0.0.1:8080", http.Header{"Origin": {"null"}}, http.StatusForbidden},
		{"origin with an allowed prefix", "127.0.0.1:8080", http.Header{"Origin": {"http://127.0.0.1:8080.evil.example"}}, http.StatusForbidden},
		{"origin with an allowed suffix", "localhost:5173", http.Header{"Origin": {"http://evil-localhost:5173"}}, http.StatusForbidden},
		{"other scheme of an allowed origin", "127.0.0.1:8080", http.Header{"Origin": {"https://127.0.0.1:8080"}}, http.StatusForbidden},
		{"two origin headers", "127.0.0.1:8080", http.Header{"Origin": {"http://127.0.0.1:8080", "http://evil.example"}}, http.StatusForbidden},
		{"cross-site request without origin", "127.0.0.1:8080", http.Header{"Sec-Fetch-Site": {"cross-site"}}, http.StatusForbidden},
		{"same-site request without origin", "127.0.0.1:8080", http.Header{"Sec-Fetch-Site": {"same-site"}}, http.StatusForbidden},
	}
	for _, c := range cases {
		req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", http.NoBody)
		req.Host = c.host
		for k, v := range c.headers {
			req.Header[k] = v
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != c.want {
			t.Fatalf("%s: status %d, want %d (%s)", c.name, rec.Code, c.want, rec.Body.String())
		}
	}
}

func TestOriginPolicyRefusalBodies(t *testing.T) {
	h := testPolicy().Wrap(http.NotFoundHandler())
	rpc := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/heracles.v1.ControlService/List", strings.NewReader("{}"))
	rpc.Host = "127.0.0.1:8080"
	rpc.Header.Set("Origin", "https://evil.example")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, rpc)
	var body struct{ Code, Message string }
	if rec.Code != http.StatusForbidden || json.Unmarshal(rec.Body.Bytes(), &body) != nil || body.Code != "permission_denied" || !strings.Contains(body.Message, "origin not allowed") {
		t.Fatalf("Connect refusal = %d %s", rec.Code, rec.Body.String())
	}
	page := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/scenarios", http.NoBody)
	page.Host = "evil.example"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, page)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "unexpected Host") {
		t.Fatalf("page refusal = %d %s", rec.Code, rec.Body.String())
	}
}

// TestOriginPolicyBoundsRefusalLogging checks a flood of refusals, even
// from concurrent requests, logs only the power-of-two counts of each
// reason, with the running count, and that each reason is counted apart.
func TestOriginPolicyBoundsRefusalLogging(t *testing.T) {
	var buf syncBuffer
	origins, hosts := config.API{AllowedOrigins: []string{"http://127.0.0.1:8080"}}.AllowedOriginSet()
	h := NewOriginPolicy(origins, hosts, slog.New(slog.NewTextHandler(&buf, nil))).Wrap(http.NotFoundHandler())
	send := func(host, origin string) {
		req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/heracles.v1.ControlService/List", http.NoBody)
		req.Host = host
		req.Header.Set("Origin", origin)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Errorf("refusal = %d, want 403", rec.Code)
		}
	}
	const workers, perWorker = 10, 10 // 100 refusals: logged at 1, 2, 4, ..., 64.
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range perWorker {
				send("127.0.0.1:8080", "https://evil.example")
			}
		}()
	}
	wg.Wait()
	send("evil.example:8080", "http://evil.example:8080")

	var hostile, rebinding []string
	for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		switch {
		case strings.Contains(line, `reason="origin not allowed"`):
			hostile = append(hostile, line)
		case strings.Contains(line, `reason="unexpected Host"`):
			rebinding = append(rebinding, line)
		default:
			t.Fatalf("unexpected log line %q", line)
		}
	}
	// Concurrent refusals may write their lines in any order: compare the
	// counts as a set.
	counts := map[string]bool{}
	for _, line := range hostile {
		if i := strings.Index(line, "refusals="); i >= 0 {
			counts[strings.Fields(line[i:])[0]] = true
		}
	}
	for _, want := range []string{"refusals=1", "refusals=2", "refusals=4", "refusals=8", "refusals=16", "refusals=32", "refusals=64"} {
		if len(hostile) != 7 || !counts[want] {
			t.Fatalf("100 refusals logged %d lines, want one at each power of two up to 64:\n%s", len(hostile), strings.Join(hostile, "\n"))
		}
	}
	if len(rebinding) != 1 || !strings.Contains(rebinding[0], "refusals=1 ") {
		t.Fatalf("first refusal of another reason = %q, want it logged with its own count", rebinding)
	}
}

func TestNoStore(t *testing.T) {
	path, h := NoStore("/x/", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) }))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/x/y", http.NoBody))
	if path != "/x/" || rec.Code != http.StatusTeapot || rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Pragma") != "no-cache" {
		t.Fatalf("NoStore = %s %d %v", path, rec.Code, rec.Header())
	}
}

// TestOriginPolicyGuardsWebSockets checks the shell WebSocket handshake goes
// through the same policy: a browser page on a foreign origin, or a
// rebinding host, is refused before any shell opens.
func TestOriginPolicyGuardsWebSockets(t *testing.T) {
	var opened atomic.Int32
	ctrl := &fakeControl{shellFn: func(context.Context, string, string) (session.ShellSession, error) {
		opened.Add(1)
		return newFakeShellSession(), nil
	}}
	srv := httptest.NewUnstartedServer(nil)
	addr := srv.Listener.Addr().String()
	origins, hosts := config.API{AllowedOrigins: []string{"http://" + addr}}.AllowedOriginSet()
	mux := http.NewServeMux()
	mux.Handle(NewShellHandler(ctrl, config.API{}, config.Shell{ReadBufferBytes: 4096, MaxTerminalDimension: 1000}, slog.New(slog.DiscardHandler)))
	srv.Config.Handler = NewOriginPolicy(origins, hosts, slog.New(slog.DiscardHandler)).Wrap(mux)
	srv.Start()
	defer srv.Close()
	url := "ws://" + addr + "/ws/scenarios/demo/nodes/plc1/shell"
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	dial := func(opts *websocket.DialOptions) (*websocket.Conn, int, error) {
		conn, resp, err := websocket.Dial(ctx, url, opts)
		status := 0
		if resp != nil {
			status = resp.StatusCode
			if resp.Body != nil {
				_ = resp.Body.Close()
			}
		}
		return conn, status, err
	}
	for name, opts := range map[string]*websocket.DialOptions{
		"hostile origin": {HTTPHeader: http.Header{"Origin": {"https://evil.example"}}},
		"null origin":    {HTTPHeader: http.Header{"Origin": {"null"}}},
		"rebinding host": {Host: "evil.example:" + strings.Split(addr, ":")[1], HTTPHeader: http.Header{"Origin": {"http://evil.example"}}},
	} {
		if _, status, err := dial(opts); err == nil || status != http.StatusForbidden {
			t.Fatalf("%s: handshake = %d, %v; want 403", name, status, err)
		}
	}
	if opened.Load() != 0 {
		t.Fatal("a refused handshake opened a shell")
	}
	for name, opts := range map[string]*websocket.DialOptions{
		"allowed page origin":      {HTTPHeader: http.Header{"Origin": {"http://" + addr}}},
		"local non-browser client": nil,
	} {
		conn, _, err := dial(opts)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		_ = conn.Close(websocket.StatusNormalClosure, "")
	}
}
