package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"heracles/backend/adapters/host"
	"heracles/backend/api"
	"heracles/backend/config"
	domaingithub "heracles/backend/domain/github"
	"heracles/backend/logging"
	"heracles/backend/orchestration"
	"heracles/backend/orchestration/githubauth"
	"heracles/backend/orchestration/githubauth/githubauthtest"
	heraclesv1 "heracles/proto/gen/heracles/v1"
	"heracles/proto/gen/heracles/v1/heraclesv1connect"

	"connectrpc.com/connect"
)

// TestServerHandlerGuardsRealRoutesWithThePolicy builds the server's handler
// the way run does and checks the policy guards the real routes -- a Connect
// RPC, the GitHub service, the shell WebSocket, the site -- with GitHub on and
// off, while same-origin and local clients reach them.
func TestServerHandlerGuardsRealRoutesWithThePolicy(t *testing.T) {
	const host = "127.0.0.1:8080"
	ready := githubConfig()
	gh := newGitHubIntegration(ready, slog.New(slog.DiscardHandler))
	t.Cleanup(func() { _ = gh.auth.Shutdown(context.Background()) })
	handlers := map[string]http.Handler{
		"github on":  testServerHandler(t, ready, gh.auth),
		"github off": testServerHandler(t, serveConfig(), disabledGitHub(t)),
	}
	cases := []struct {
		name, method, path, host, origin string
		want                             int
	}{
		{"hostile origin on control", http.MethodPost, "/heracles.v1.ControlService/List", host, "https://evil.example", http.StatusForbidden},
		{"hostile origin on github", http.MethodPost, "/heracles.v1.GitHubService/GetSession", host, "https://evil.example", http.StatusForbidden},
		{"rebinding host", http.MethodPost, "/heracles.v1.ControlService/List", "evil.example:8080", "", http.StatusForbidden},
		{"rebinding host on the site", http.MethodGet, "/", "evil.example:8080", "", http.StatusForbidden},
		{"hostile preflight", http.MethodOptions, "/heracles.v1.ControlService/List", host, "https://evil.example", http.StatusForbidden},
		{"hostile origin on the shell", http.MethodGet, "/ws/scenarios/demo/nodes/plc1/shell", host, "https://evil.example", http.StatusForbidden},
		{"hostile origin on a download", http.MethodGet, "/download/scenarios/ghost/archive", host, "https://evil.example", http.StatusForbidden},
		{"same origin on a download that is not there", http.MethodGet, "/download/scenarios/ghost/archive", host, "http://" + host, http.StatusNotFound},
		{"same origin on control", http.MethodPost, "/heracles.v1.ControlService/List", host, "http://" + host, http.StatusOK},
		{"local client on control", http.MethodPost, "/heracles.v1.ControlService/List", host, "", http.StatusOK},
	}
	for github, handler := range handlers {
		for _, c := range cases {
			t.Run(github+"/"+c.name, func(t *testing.T) {
				ctx := context.WithValue(t.Context(), http.LocalAddrContextKey, &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 8080})
				req := httptest.NewRequestWithContext(ctx, c.method, c.path, strings.NewReader("{}"))
				req.Host = c.host
				req.Header.Set("Content-Type", "application/json")
				if c.origin != "" {
					req.Header.Set("Origin", c.origin)
				}
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, req)
				if rec.Code != c.want {
					t.Fatalf("status %d, want %d (%s)", rec.Code, c.want, rec.Body.String())
				}
			})
		}
	}
}

// TestServeEndsGitHubBeforeDraining checks a StartAuthorization still
// waiting for GitHub's device code does not hold the shutdown: serve ends
// the GitHub sessions first, which releases the waiting unary call with its
// answer, and the drain completes well within the budget.
func TestServeEndsGitHubBeforeDraining(t *testing.T) {
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()

	cfg := githubConfig()
	cfg.API.Address = addr
	cfg.API.ReadHeaderTimeout = time.Second
	cfg.API.ShutdownTimeout = 5 * time.Second
	logger := slog.New(slog.DiscardHandler)
	settings := githubauth.SettingsFrom(cfg)
	if settings.State != githubauth.IntegrationReady {
		t.Fatalf("integration = %v %v, want ready", settings.State, settings.Problems)
	}
	// GitHub never answers the device code request until cancelled.
	provider := githubauthtest.NewProvider()
	provider.OnDeviceCode(func(ctx context.Context) (domaingithub.DeviceAuthorization, error) {
		<-ctx.Done()
		return domaingithub.DeviceAuthorization{}, ctx.Err()
	})
	githubAuth := githubauth.New(settings, provider, githubauth.SystemClock{}, logger)
	handler := testServerHandler(t, cfg, githubAuth)

	ctx, stop := context.WithCancel(logging.IntoContext(context.Background(), logger))
	defer stop()
	bound, err := listen(ctx, cfg, handler, nil)
	if err != nil {
		t.Fatal(err)
	}
	served := make(chan error, 1)
	go func() {
		served <- serve(ctx, cfg, bound, (&services{github: gitHubIntegration{auth: githubAuth}, stopGrace: time.Second}).Close)
	}()

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := heraclesv1connect.NewGitHubServiceClient(&http.Client{Jar: jar}, "http://"+addr)
	var session *connect.Response[heraclesv1.GetSessionResponse]
	for deadline := time.Now().Add(cfg.API.ShutdownTimeout); ; {
		if session, err = client.GetSession(context.Background(), connect.NewRequest(&heraclesv1.GetSessionRequest{})); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("server never answered GetSession: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}

	started := make(chan error, 1)
	go func() {
		req := connect.NewRequest(&heraclesv1.StartAuthorizationRequest{})
		req.Header().Set(api.CSRFHeader, session.Msg.GetCsrfToken())
		_, err := client.StartAuthorization(context.Background(), req)
		started <- err
	}()
	waitCtx, cancelWait := context.WithTimeout(context.Background(), cfg.API.ShutdownTimeout)
	defer cancelWait()
	if _, ok := provider.WaitCall(waitCtx, githubauthtest.MethodDeviceCode); !ok {
		t.Fatal("the device code was never requested")
	}

	stop()
	select {
	case err := <-served:
		if err != nil {
			t.Fatalf("serve() = %v, want a clean shutdown", err)
		}
	case <-time.After(cfg.API.ShutdownTimeout / 2):
		t.Fatal("a pending authorization held the shutdown")
	}
	if err := <-started; err != nil {
		t.Fatalf("the in-flight StartAuthorization = %v, want its answer delivered before the drain ended", err)
	}
}

// TestAPIServerKeepsHTTP2StreamsPastReadHeaderTimeout holds an unencrypted
// HTTP/2 stream -- the gRPC transport of the Python SDK -- open well past the
// configured ReadHeaderTimeout. Before Go 1.26 net/http left that header
// deadline armed on a prior-knowledge HTTP/2 connection, so every stream on it
// died that long after the connection opened, cutting a Deploy mid-build.
func TestAPIServerKeepsHTTP2StreamsPastReadHeaderTimeout(t *testing.T) {
	const headerTimeout = 200 * time.Millisecond
	cfg := &config.AppConfig{API: config.API{ReadHeaderTimeout: headerTimeout}}
	srv := newAPIServer(cfg, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		flusher := w.(http.Flusher)
		for range 10 {
			_, _ = io.WriteString(w, "tick\n")
			flusher.Flush()
			time.Sleep(headerTimeout / 2)
		}
	}))
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })

	var protocols http.Protocols
	protocols.SetUnencryptedHTTP2(true)
	client := &http.Client{Transport: &http.Transport{Protocols: &protocols}}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://"+ln.Addr().String(), http.NoBody)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("stream request: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.ProtoMajor != 2 {
		t.Fatalf("protocol = %s, want HTTP/2", resp.Proto)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("stream cut after %d bytes: %v", len(body), err)
	}
	if got := strings.Count(string(body), "tick"); got != 10 {
		t.Fatalf("received %d ticks, want 10", got)
	}
}

// scopedMux serves, behind streams, one Connect server stream that blocks
// until its context ends, one unary call that answers only when release
// closes, and one WebSocket-like handler that blocks on its request.
func scopedMux(streams *streamScope, unaryEntered, release chan struct{}) http.Handler {
	opts := connect.WithInterceptors(streams)
	mux := http.NewServeMux()
	mux.Handle("/test.Scope/Stream", connect.NewServerStreamHandler("/test.Scope/Stream",
		func(ctx context.Context, _ *connect.Request[heraclesv1.EventsRequest], stream *connect.ServerStream[heraclesv1.Event]) error {
			if err := stream.Send(&heraclesv1.Event{Message: "open"}); err != nil {
				return err
			}
			<-ctx.Done()
			return ctx.Err()
		}, opts))
	mux.Handle("/test.Scope/Unary", connect.NewUnaryHandler("/test.Scope/Unary",
		func(context.Context, *connect.Request[heraclesv1.EventsRequest]) (*connect.Response[heraclesv1.Event], error) {
			close(unaryEntered)
			<-release
			return connect.NewResponse(&heraclesv1.Event{Message: "committed"}), nil
		}, opts))
	mux.Handle("/ws", streams.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})))
	return mux
}

// startScoped binds a scopedMux on an ephemeral port and serves it until
// the returned stop; served receives serve's result.
func startScoped(t *testing.T, streams *streamScope, unaryEntered, release chan struct{}) (base string, stop context.CancelFunc, served chan error) {
	t.Helper()
	cfg := serveConfig()
	cfg.API.ShutdownTimeout = 5 * time.Second
	ctx, stop := context.WithCancel(logging.IntoContext(t.Context(), slog.New(slog.DiscardHandler)))
	t.Cleanup(stop)
	bound, err := listen(ctx, cfg, scopedMux(streams, unaryEntered, release), nil)
	if err != nil {
		t.Fatal(err)
	}
	served = make(chan error, 1)
	go func() { served <- serve(ctx, cfg, bound, streams.End) }()
	return bound.url(), stop, served
}

// waitServed returns serve's result, failing when it takes longer than
// within.
func waitServed(t *testing.T, served chan error, within time.Duration) error {
	t.Helper()
	select {
	case err := <-served:
		return err
	case <-time.After(within):
		t.Fatal("serve did not return in time")
		return nil
	}
}

// TestShutdownEndsStreamsAtOnce checks a signal with only streams open (a
// Connect server stream and a node WebSocket) ends them at once: serve
// returns cleanly, well before api.shutdown_timeout.
func TestShutdownEndsStreamsAtOnce(t *testing.T) {
	streams := newStreamScope()
	base, stop, served := startScoped(t, streams, make(chan struct{}), make(chan struct{}))
	client := connect.NewClient[heraclesv1.EventsRequest, heraclesv1.Event](http.DefaultClient, base+"/test.Scope/Stream")
	stream, err := client.CallServerStream(context.Background(), connect.NewRequest(&heraclesv1.EventsRequest{}))
	if err != nil || !stream.Receive() {
		t.Fatalf("open stream: %v, %v", err, stream.Err())
	}
	defer func() { _ = stream.Close() }()
	go holdStream(base+"/ws", t.Context().Done())
	time.Sleep(50 * time.Millisecond)

	stop()
	if err := waitServed(t, served, time.Second); err != nil {
		t.Fatalf("serve = %v, want a clean shutdown", err)
	}
	if stream.Receive() {
		t.Fatal("the stream outlived the shutdown")
	}
}

// TestShutdownDrainsUnaryRequests checks a unary call in flight when the
// signal arrives (a commit, an import) keeps its context and gets its
// answer before the servers close.
func TestShutdownDrainsUnaryRequests(t *testing.T) {
	streams := newStreamScope()
	entered, release := make(chan struct{}), make(chan struct{})
	base, stop, served := startScoped(t, streams, entered, release)
	client := connect.NewClient[heraclesv1.EventsRequest, heraclesv1.Event](http.DefaultClient, base+"/test.Scope/Unary")
	answered := make(chan error, 1)
	go func() {
		res, err := client.CallUnary(context.Background(), connect.NewRequest(&heraclesv1.EventsRequest{}))
		if err == nil && res.Msg.GetMessage() != "committed" {
			err = errors.New("unexpected answer " + res.Msg.GetMessage())
		}
		answered <- err
	}()
	<-entered

	stop()
	time.Sleep(100 * time.Millisecond)
	close(release)
	if err := <-answered; err != nil {
		t.Fatalf("the in-flight unary call = %v, want its answer", err)
	}
	if err := waitServed(t, served, 2*time.Second); err != nil {
		t.Fatalf("serve = %v, want a clean shutdown", err)
	}
}

// TestServerDownloadsAreNotCachedAndEndWithTheStreams checks a download of the server's
// handler tells every cache to keep nothing of it, and that the end of the stream scope
// breaks one off while its client does not read.
func TestServerDownloadsAreNotCachedAndEndWithTheStreams(t *testing.T) {
	cfg := servicesConfig(t)
	cfg.Management.DownloadChunkBytes = 65536
	run := filepath.Join(cfg.Paths.ScenariosDir, "demo", "observed", "r1")
	if err := os.MkdirAll(run, 0o700); err != nil {
		t.Fatal(err)
	}
	// Far more than a connection holds unread, and no room on the disk
	capture := filepath.Join(run, "capture.pcap")
	if err := os.WriteFile(capture, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(capture, 256<<20); err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.DiscardHandler)
	svc, err := buildServices(t.Context(), cfg, &config.File{}, orchestration.Adapters{}, nil, host.New(), logger)
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	streams := newStreamScope()
	srv := httptest.NewServer(newServerHandler(cfg, svc, streams, logger))
	defer srv.Close()

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL+"/download/scenarios/demo/runs/r1/file?path=capture.pcap", http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("download = %d, Cache-Control %q; want one no cache stores", resp.StatusCode, resp.Header.Get("Cache-Control"))
	}
	streams.End()
	if n, err := io.Copy(io.Discard, resp.Body); err == nil {
		t.Fatalf("the download went on to its end, %d bytes, after the streams ended", n)
	}
}

// holdStream opens a GET to url once the server answers and keeps the
// response open until done closes.
func holdStream(url string, done <-chan struct{}) {
	resp := getOnceListening(url)
	if resp == nil {
		return
	}
	defer func() { _ = resp.Body.Close() }()
	<-done
}

// getOnceListening retries a GET to url until the server answers, and
// returns its open response; nil when the request cannot be built.
func getOnceListening(url string) *http.Response {
	for {
		req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, url, http.NoBody)
		if err != nil {
			return nil
		}
		if resp, err := http.DefaultClient.Do(req); err == nil {
			return resp
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// serveConfig is a configuration serve can run on an ephemeral port.
func serveConfig() *config.AppConfig {
	cfg := &config.AppConfig{}
	cfg.API.Address = "127.0.0.1:0"
	cfg.API.ReadHeaderTimeout = time.Second
	cfg.API.ShutdownTimeout = time.Second
	cfg.API.NodeSocketTimeout = time.Second
	cfg.Paths.ProtocolTypesDir = filepath.Join("..", "..", "..", "protocols")
	return cfg
}

// TestServeStartsAndShutsDown checks serve binds the API (and the model
// proxy when there is one), logs the bound addresses and the served site on
// ctx's logger, and returns nil once ctx ends.
func TestServeStartsAndShutsDown(t *testing.T) {
	cases := []struct {
		name       string
		modelProxy http.Handler
		want       []string
	}{
		{name: "api only", want: []string{"control plane listening", "control plane stopped"}},
		{name: "with the model proxy and the site", modelProxy: http.NotFoundHandler(), want: []string{"control plane listening", "serving frontend site", "model proxy listening", "control plane stopped"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cfg := serveConfig()
			cfg.Observer.ModelProxy.Listen = "127.0.0.1:0"
			cfg.Observer.ModelProxy.ReadHeaderTimeout = time.Second
			if c.modelProxy != nil {
				cfg.Paths.FrontendDistDir = t.TempDir()
			}
			var logs bytes.Buffer
			ctx, cancel := context.WithCancel(logging.IntoContext(t.Context(), slog.New(slog.NewTextHandler(&logs, nil))))
			cancel()
			bound, err := listen(t.Context(), cfg, testServerHandler(t, cfg, disabledGitHub(t)), c.modelProxy)
			if err != nil {
				t.Fatal(err)
			}
			defer bound.Close()
			if err := serve(ctx, cfg, bound, func() {}); err != nil {
				t.Fatalf("serve() = %v, want nil after graceful shutdown", err)
			}
			for _, want := range c.want {
				if !strings.Contains(logs.String(), want) {
					t.Fatalf("logs %q lack %q", logs.String(), want)
				}
			}
			if c.modelProxy == nil && strings.Contains(logs.String(), "model proxy") {
				t.Fatalf("logs %q name a model proxy that does not run", logs.String())
			}
		})
	}
}

// TestServeReportsAListenError checks an address listen cannot bind, for
// the API or the model proxy, fails with an error naming it and leaves
// nothing bound.
func TestServeReportsAListenError(t *testing.T) {
	taken, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = taken.Close() }()
	cases := []struct {
		name, api, proxy string
	}{
		{"api address in use", taken.Addr().String(), ""},
		{"invalid model proxy address", "127.0.0.1:0", "256.0.0.1:1"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cfg := serveConfig()
			cfg.API.Address = c.api
			var proxy http.Handler
			if c.proxy != "" {
				cfg.Observer.ModelProxy.Listen = c.proxy
				proxy = http.NotFoundHandler()
			}
			bound, err := listen(t.Context(), cfg, http.NotFoundHandler(), proxy)
			want := c.api
			if c.proxy != "" {
				want = c.proxy
			}
			if err == nil || bound != nil || !strings.Contains(err.Error(), "listen on "+want) {
				t.Fatalf("listen() = %v, %v; want the listen error on %s", bound, err, want)
			}
		})
	}
}

// TestStopLeavesTheModelProxyToTheScenarios checks a model call in flight does
// not hold the stop of the API, that the proxy goes on answering after it, for
// the actors still running, and that Close ends the call.
func TestStopLeavesTheModelProxyToTheScenarios(t *testing.T) {
	cfg := serveConfig()
	cfg.API.ShutdownTimeout = 5 * time.Second
	cfg.Observer.ModelProxy.Listen = "127.0.0.1:0"
	calling, ended := make(chan struct{}), make(chan struct{})
	proxy := http.NewServeMux()
	proxy.HandleFunc("/quick", func(http.ResponseWriter, *http.Request) {})
	proxy.HandleFunc("/slow", func(_ http.ResponseWriter, r *http.Request) {
		close(calling)
		<-r.Context().Done()
		close(ended)
	})
	ctx, stop := context.WithCancel(logging.IntoContext(t.Context(), slog.New(slog.DiscardHandler)))
	defer stop()
	bound, err := listen(ctx, cfg, http.NotFoundHandler(), proxy)
	if err != nil {
		t.Fatal(err)
	}
	served := make(chan error, 1)
	go func() { served <- serve(ctx, cfg, bound, func() {}) }()
	base := "http://" + bound.listeners[1].Addr().String()
	get := func(path string) error {
		req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, base+path, http.NoBody)
		if err != nil {
			return err
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return err
		}
		return resp.Body.Close()
	}
	go func() { _ = get("/slow") }()
	<-calling

	stop()
	if err := waitServed(t, served, 2*time.Second); err != nil {
		t.Fatalf("serve = %v, want a clean stop beside a model call", err)
	}
	if err := get("/quick"); err != nil {
		t.Fatalf("model call after the API stopped = %v, want it answered", err)
	}
	bound.Close()
	select {
	case <-ended:
	case <-time.After(2 * time.Second):
		t.Fatal("the model call outlived Close")
	}
}

// TestListeningURL checks the address given to a browser: the bound one, and the
// loopback one of a server bound to every interface.
func TestListeningURL(t *testing.T) {
	for address, want := range map[string]string{"127.0.0.1:0": "http://127.0.0.1:", "0.0.0.0:0": "http://127.0.0.1:", ":0": "http://127.0.0.1:"} {
		cfg := serveConfig()
		cfg.API.Address = address
		bound, err := listen(t.Context(), cfg, http.NotFoundHandler(), nil)
		if err != nil {
			t.Fatal(err)
		}
		if got := bound.url(); !strings.HasPrefix(got, want) || strings.HasSuffix(got, ":0") {
			t.Errorf("url of %s = %s, want %s<bound port>", address, got, want)
		}
		bound.Close()
	}
}

// TestAPIServerSpeaksGRPCOverH2C checks the control-plane server answers a
// gRPC client over HTTP/2 without TLS, as the Python SDK connects, while
// still serving HTTP/1.1.
func TestAPIServerSpeaksGRPCOverH2C(t *testing.T) {
	cfg := serveConfig()
	srv := newAPIServer(cfg, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, r.Proto)
	}))
	if !srv.Protocols.HTTP1() || !srv.Protocols.UnencryptedHTTP2() {
		t.Fatalf("protocols = %v, want HTTP/1.1 and unencrypted HTTP/2", srv.Protocols)
	}
	var lc net.ListenConfig
	ln, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })

	// A prior-knowledge HTTP/2 client, the way gRPC connects without TLS
	var protos http.Protocols
	protos.SetUnencryptedHTTP2(true)
	client := &http.Client{Transport: &http.Transport{Protocols: &protos}}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://"+ln.Addr().String(), nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("h2c request: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	if string(body) != "HTTP/2.0" {
		t.Fatalf("served over %q, want HTTP/2.0", body)
	}
}

// TestAPIServerServesGRPCClients checks a client speaking the gRPC protocol
// over HTTP/2 without TLS -- the Python SDK's transport -- reaches the
// ControlService handlers through the control-plane server.
func TestAPIServerServesGRPCClients(t *testing.T) {
	cfg := serveConfig()
	cfg.Paths.ScenariosDir = t.TempDir()
	coord, err := orchestration.NewSourceCoordinator(t.Context(), cfg, gitOpener{}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.DiscardHandler)
	orch := orchestration.New(cfg, &config.File{}, orchestration.Adapters{}, coord, logger)
	mux := http.NewServeMux()
	mux.Handle(heraclesv1connect.NewControlServiceHandler(api.NewControlHandler(orch, 4096, logger)))
	srv := newAPIServer(cfg, mux)
	var lc net.ListenConfig
	ln, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })

	var protos http.Protocols
	protos.SetUnencryptedHTTP2(true)
	httpClient := &http.Client{Transport: &http.Transport{Protocols: &protos}}
	client := heraclesv1connect.NewControlServiceClient(httpClient, "http://"+ln.Addr().String(), connect.WithGRPC())
	resp, err := client.ListObservedRuns(context.Background(), connect.NewRequest(&heraclesv1.ListObservedRunsRequest{}))
	if err != nil {
		t.Fatalf("gRPC ListObservedRuns: %v", err)
	}
	if len(resp.Msg.GetRuns()) != 0 {
		t.Fatalf("runs = %v, want none", resp.Msg.GetRuns())
	}
}
