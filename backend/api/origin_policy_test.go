package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"heracles/backend/config"
	"heracles/backend/orchestration/session"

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

// TestOriginPolicyKnowsItsOwnAddress checks a server without any allowed origin
// accepts its own address, by its IP literal and as localhost, on whatever port
// and interface the request arrives, and refuses each kind of foreign request.
func TestOriginPolicyKnowsItsOwnAddress(t *testing.T) {
	h := NewOriginPolicy(nil, nil, slog.New(slog.DiscardHandler)).Wrap(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	cases := []struct {
		name, arrived, host, origin, site string
		want                              int
	}{
		{"own address", "127.0.0.1:8081", "127.0.0.1:8081", "http://127.0.0.1:8081", "", http.StatusNoContent},
		{"own address as localhost", "127.0.0.1:8081", "LocalHost:8081", "http://localhost:8081", "", http.StatusNoContent},
		{"client that is no browser", "127.0.0.1:8081", "127.0.0.1:8081", "", "", http.StatusNoContent},
		{"IPv6 loopback", "[::1]:8080", "[::1]:8080", "http://[::1]:8080", "", http.StatusNoContent},
		{"address of the network", "192.168.1.10:8080", "192.168.1.10:8080", "http://192.168.1.10:8080", "", http.StatusNoContent},
		{"default port left out", "127.0.0.1:80", "localhost", "http://127.0.0.1", "", http.StatusNoContent},
		{"default port written", "127.0.0.1:80", "127.0.0.1:80", "", "", http.StatusNoContent},
		{"name resolved to this address", "127.0.0.1:8081", "evil.example:8081", "http://evil.example:8081", "", http.StatusForbidden},
		{"name resolved to it, without an origin", "192.168.1.10:8080", "evil.example:8080", "", "", http.StatusForbidden},
		{"localhost on the network", "192.168.1.10:8080", "localhost:8080", "", "", http.StatusForbidden},
		{"another address of this host", "127.0.0.1:8081", "192.168.1.10:8081", "", "", http.StatusForbidden},
		{"another port", "127.0.0.1:8081", "127.0.0.1:8080", "", "", http.StatusForbidden},
		{"foreign page", "127.0.0.1:8081", "127.0.0.1:8081", "https://evil.example", "", http.StatusForbidden},
		{"page of another port", "127.0.0.1:8081", "127.0.0.1:8081", "http://127.0.0.1:3000", "", http.StatusForbidden},
		{"own address over https", "127.0.0.1:8081", "127.0.0.1:8081", "https://127.0.0.1:8081", "", http.StatusForbidden},
		{"origin without a scheme", "127.0.0.1:8081", "127.0.0.1:8081", "127.0.0.1:8081", "", http.StatusForbidden},
		{"opaque origin", "127.0.0.1:8081", "127.0.0.1:8081", "null", "", http.StatusForbidden},
		{"foreign request that names no destination", "127.0.0.1:8081", "127.0.0.1:8081", "", "cross-site", http.StatusForbidden},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ctx := context.WithValue(t.Context(), http.LocalAddrContextKey, net.TCPAddrFromAddrPort(netip.MustParseAddrPort(c.arrived)))
			req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/", http.NoBody)
			req.Host = c.host
			for name, value := range map[string]string{"Origin": c.origin, "Sec-Fetch-Site": c.site} {
				if value != "" {
					req.Header.Set(name, value)
				}
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != c.want {
				t.Fatalf("status %d, want %d (%s)", rec.Code, c.want, rec.Body.String())
			}
		})
	}
}

// TestOriginPolicyOpensALinkFromAnotherSite checks a link followed from another
// site opens a page of Heracles, and that nothing else a foreign page can send
// without an Origin does.
func TestOriginPolicyOpensALinkFromAnotherSite(t *testing.T) {
	h := testPolicy().Wrap(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	cases := []struct {
		name, method, path, host, mode, dest, origin string
		want                                         int
	}{
		{"link", http.MethodGet, "/scenarios/demo", "127.0.0.1:8080", "navigate", "document", "", http.StatusNoContent},
		{"link to another name of this host", http.MethodGet, "/", "evil.example:8080", "navigate", "document", "", http.StatusForbidden},
		{"link to a call", http.MethodGet, "/heracles.v1.ControlService/List", "127.0.0.1:8080", "navigate", "document", "", http.StatusForbidden},
		{"link to a download", http.MethodGet, "/download/scenarios/demo/archive?include_secrets=true", "127.0.0.1:8080", "navigate", "document", "", http.StatusForbidden},
		{"link to a socket", http.MethodGet, "/ws/scenarios/demo/nodes/plc/shell", "127.0.0.1:8080", "navigate", "document", "", http.StatusForbidden},
		{"form post", http.MethodPost, "/", "127.0.0.1:8080", "navigate", "document", "", http.StatusForbidden},
		{"form with its origin", http.MethodGet, "/", "127.0.0.1:8080", "navigate", "document", "https://evil.example", http.StatusForbidden},
		{"iframe", http.MethodGet, "/", "127.0.0.1:8080", "navigate", "iframe", "", http.StatusForbidden},
		{"image", http.MethodGet, "/favicon.svg", "127.0.0.1:8080", "no-cors", "image", "", http.StatusForbidden},
	}
	for _, c := range cases {
		for _, site := range []string{"cross-site", "same-site"} {
			t.Run(c.name+"/"+site, func(t *testing.T) {
				req := httptest.NewRequestWithContext(t.Context(), c.method, c.path, http.NoBody)
				req.Host = c.host
				req.Header.Set("Sec-Fetch-Site", site)
				req.Header.Set("Sec-Fetch-Mode", c.mode)
				req.Header.Set("Sec-Fetch-Dest", c.dest)
				if c.origin != "" {
					req.Header.Set("Origin", c.origin)
				}
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, req)
				if rec.Code != c.want {
					t.Fatalf("status %d, want %d (%s)", rec.Code, c.want, rec.Body.String())
				}
			})
		}
	}
}

// TestOriginPolicyNeedsToKnowWhoDownloads checks a download starts only for a request that
// says it is of this site's own page or of nobody's: a browser sends no Sec-Fetch-Site to
// an http address of the network, and a page may withhold its Referer.
func TestOriginPolicyNeedsToKnowWhoDownloads(t *testing.T) {
	const own = "192.168.1.10:8080"
	h := testPolicy().Wrap(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	cases := []struct {
		name, host string
		headers    map[string]string
		want       int
	}{
		{"own page", own, map[string]string{"Sec-Fetch-Site": "same-origin"}, http.StatusNoContent},
		{"typed address", own, map[string]string{"Sec-Fetch-Site": "none"}, http.StatusNoContent},
		{"own page by its referer", own, map[string]string{"Referer": "http://" + own + "/observed-runs"}, http.StatusNoContent},
		{"allowed page by its referer", own, map[string]string{"Referer": "http://localhost:5173/scenarios"}, http.StatusNoContent},
		{"client that gives its origin", own, map[string]string{"Origin": "http://" + own}, http.StatusNoContent},
		{"foreign referer", own, map[string]string{"Referer": "http://evil.example/" + own}, http.StatusForbidden},
		{"referer that is no address", own, map[string]string{"Referer": "://"}, http.StatusForbidden},
		{"no trace of who asks", own, nil, http.StatusForbidden},
		{"foreign page under an own referer", own, map[string]string{"Sec-Fetch-Site": "cross-site", "Referer": "http://" + own + "/"}, http.StatusForbidden},
		{"name resolved to this address", "evil.example:8080", map[string]string{"Sec-Fetch-Site": "same-origin", "Referer": "http://evil.example:8080/"}, http.StatusForbidden},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ctx := context.WithValue(t.Context(), http.LocalAddrContextKey, net.TCPAddrFromAddrPort(netip.MustParseAddrPort(own)))
			req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/download/scenarios/demo/archive?include_secrets=true", http.NoBody)
			req.Host = c.host
			for name, value := range c.headers {
				req.Header.Set(name, value)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != c.want {
				t.Fatalf("status %d, want %d (%s)", rec.Code, c.want, rec.Body.String())
			}
		})
	}
}

// TestOriginPolicyGuardsWebSockets checks the handshake of a node WebSocket goes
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
	mux := http.NewServeMux()
	mux.Handle(NewShellHandler(ctrl, time.Minute, slog.New(slog.DiscardHandler)))
	srv.Config.Handler = NewOriginPolicy([]string{"http://localhost:5174"}, []string{"localhost:5174"}, slog.New(slog.DiscardHandler)).Wrap(mux)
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
		"own page":                 {HTTPHeader: http.Header{"Origin": {"http://" + addr}}},
		"allowed page":             {Host: "localhost:5174", HTTPHeader: http.Header{"Origin": {"http://localhost:5174"}}},
		"local non-browser client": nil,
	} {
		conn, _, err := dial(opts)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		_ = conn.Close(websocket.StatusNormalClosure, "")
	}
}
