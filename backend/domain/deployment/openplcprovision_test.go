package deployment

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"heracles/backend/schema"
)

// openPLCStub implements the verified REST sequence (create-user, login,
// upload-file, compilation-status, start-plc) against an httptest.Server, so
// provisionOpenPLCAt's orchestration is tested without a real container.
// compileStatus is what compilation-status reports once upload-file has been
// called; compileLogs accompanies a FAILED status.
type openPLCStub struct {
	mu sync.Mutex

	compileStatus string
	compileLogs   []string
	uploaded      bool

	calls []string
}

func (s *openPLCStub) record(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, name)
}

func (s *openPLCStub) handler(t *testing.T) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, r *http.Request) {
		const wantToken = "Bearer test-jwt"
		switch r.URL.Path {
		case "/api/get-users-info":
			s.record("get-users-info")
			// What the real runtime answers, unauthenticated, on a fresh
			// device (webserver/restapi.py's get_users_info): a 404, not a 200.
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"msg":"No users found"}`))
		case "/api/create-user":
			s.record("create-user")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"id":1,"msg":"User created"}`))
		case "/api/login":
			s.record("login")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"access_token":"test-jwt"}`))
		case "/api/upload-file":
			s.record("upload-file")
			if r.Header.Get("Authorization") != wantToken {
				t.Errorf("upload-file: Authorization = %q, want %q", r.Header.Get("Authorization"), wantToken)
			}
			if err := r.ParseMultipartForm(1 << 20); err != nil {
				t.Errorf("upload-file: parse multipart: %v", err)
			}
			if _, _, err := r.FormFile("file"); err != nil {
				t.Errorf("upload-file: missing file field: %v", err)
			}
			s.mu.Lock()
			s.uploaded = true
			s.mu.Unlock()
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"UploadFileFail":"","CompilationStatus":"COMPILING"}`))
		case "/api/compilation-status":
			s.record("compilation-status")
			if r.Header.Get("Authorization") != wantToken {
				t.Errorf("compilation-status: Authorization = %q, want %q", r.Header.Get("Authorization"), wantToken)
			}
			s.mu.Lock()
			status, logs := s.compileStatus, s.compileLogs
			s.mu.Unlock()
			body, err := json.Marshal(map[string]any{"status": status, "logs": logs})
			if err != nil {
				t.Fatalf("marshal compilation-status stub response: %v", err)
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(body)
		case "/api/start-plc":
			s.record("start-plc")
			if r.Header.Get("Authorization") != wantToken {
				t.Errorf("start-plc: Authorization = %q, want %q", r.Header.Get("Authorization"), wantToken)
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"START:OK"}`))
		default:
			t.Fatalf("unexpected request to %s", r.URL.Path)
		}
	}
}

// loadAndStartOpenPLC loads the program of the openplc node at baseURL and
// starts it, the whole provisioning of one node.
func loadAndStartOpenPLC(ctx context.Context, baseURL string, programZip []byte, waitTimeout, pollInterval time.Duration) error {
	loaded, err := uploadOpenPLCAt(ctx, baseURL, programZip, waitTimeout, pollInterval)
	if err != nil {
		return err
	}
	if err := loaded.wait(ctx, waitTimeout, pollInterval); err != nil {
		return err
	}
	return loaded.start(ctx)
}

// TestProvisionOpenPLCSuccess checks the full call sequence against a stub
// that reports SUCCESS: create-user, login, upload-file, compilation-status
// (until SUCCESS), start-plc -- each authenticated call carries the JWT
// login returned, proving it flows from login through every later call.
func TestProvisionOpenPLCSuccess(t *testing.T) {
	stub := &openPLCStub{compileStatus: "SUCCESS"}
	srv := httptest.NewTLSServer(stub.handler(t))
	defer srv.Close()

	err := loadAndStartOpenPLC(context.Background(), srv.URL, []byte("zip-bytes"), 2*time.Second, 10*time.Millisecond)
	if err != nil {
		t.Fatalf("loadAndStartOpenPLC: %v", err)
	}

	stub.mu.Lock()
	calls, uploaded := stub.calls, stub.uploaded
	stub.mu.Unlock()

	if !uploaded {
		t.Fatal("upload-file was never called with the program bytes")
	}
	wantFirst := []string{"get-users-info", "create-user", "login", "upload-file"}
	if len(calls) < len(wantFirst) {
		t.Fatalf("calls = %v, want at least %v", calls, wantFirst)
	}
	for i, want := range wantFirst {
		if calls[i] != want {
			t.Fatalf("calls[%d] = %q, want %q (sequence: %v)", i, calls[i], want, calls)
		}
	}
	if calls[len(calls)-1] != "start-plc" {
		t.Fatalf("last call = %q, want start-plc (sequence: %v)", calls[len(calls)-1], calls)
	}
}

// TestProvisionOpenPLCCompileFailed checks a FAILED compilation surfaces the
// stub's own logs in the returned error, and never calls start-plc.
func TestProvisionOpenPLCCompileFailed(t *testing.T) {
	stub := &openPLCStub{
		compileStatus: "FAILED",
		compileLogs:   []string{"[ERROR] missing generated.hpp\n", "[ERROR] build failed\n"},
	}
	srv := httptest.NewTLSServer(stub.handler(t))
	defer srv.Close()

	err := loadAndStartOpenPLC(context.Background(), srv.URL, []byte("zip-bytes"), 2*time.Second, 10*time.Millisecond)
	if err == nil {
		t.Fatal("loadAndStartOpenPLC: expected an error for a FAILED compilation")
	}
	if !strings.Contains(err.Error(), "missing generated.hpp") {
		t.Fatalf("error = %v, want it to contain the runtime's compiler logs", err)
	}

	stub.mu.Lock()
	calls := stub.calls
	stub.mu.Unlock()
	for _, c := range calls {
		if c == "start-plc" {
			t.Fatalf("start-plc was called despite a FAILED compilation (sequence: %v)", calls)
		}
	}
}

// TestProvisionOpenPLCNotReadyTimesOut checks a server that never answers the
// readiness probe fails within waitTimeout rather than hanging.
func TestProvisionOpenPLCNotReadyTimesOut(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		// Never respond within the client's own request timeout by closing the
		// connection immediately -- simulating an unreachable/booting API.
		panic(http.ErrAbortHandler)
	}))
	defer srv.Close()

	start := time.Now()
	err := loadAndStartOpenPLC(context.Background(), srv.URL, []byte("zip-bytes"), 300*time.Millisecond, 50*time.Millisecond)
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("loadAndStartOpenPLC: expected a timeout error")
	}
	if elapsed > 5*time.Second {
		t.Fatalf("loadAndStartOpenPLC took %s, want it bounded by waitTimeout", elapsed)
	}
}

// TestOpenPLCWaitReady pins which readiness answers mean "the API is up": a
// fresh device's 404 and an existing device's 200 end the wait, a 5xx keeps
// polling until the API recovers, and one that never recovers times out
// naming the last status rather than reporting ready.
func TestOpenPLCWaitReady(t *testing.T) {
	tests := []struct {
		name     string
		statuses []int // answered in order; the last one repeats
		wantErr  string
		wantHits int
	}{
		{name: "fresh device answers 404", statuses: []int{http.StatusNotFound}, wantHits: 1},
		{name: "device with accounts answers 200", statuses: []int{http.StatusOK}, wantHits: 1},
		{name: "user store not ready, then fresh", statuses: []int{http.StatusInternalServerError, http.StatusInternalServerError, http.StatusNotFound}, wantHits: 3},
		{name: "never recovers", statuses: []int{http.StatusServiceUnavailable}, wantErr: "status 503"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			hits := 0
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/get-users-info" {
					t.Errorf("readiness probe hit %q, want /api/get-users-info", r.URL.Path)
				}
				mu.Lock()
				status := tc.statuses[min(hits, len(tc.statuses)-1)]
				hits++
				mu.Unlock()
				w.WriteHeader(status)
			}))
			defer srv.Close()

			err := newOpenPLCClient(srv.URL).waitReady(context.Background(), 500*time.Millisecond, 10*time.Millisecond)
			mu.Lock()
			gotHits := hits
			mu.Unlock()
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("waitReady error = %v, want one naming %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("waitReady: %v", err)
			}
			if gotHits != tc.wantHits {
				t.Fatalf("readiness probes = %d, want %d", gotHits, tc.wantHits)
			}
		})
	}
}

// TestReadOpenPLCProgram checks a program.zip is read back verbatim and that
// path traversal is rejected, reusing readScript's existing safety check.
func TestReadOpenPLCProgram(t *testing.T) {
	srcDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(srcDir, "program.zip"), []byte("not-really-a-zip"), 0o600); err != nil {
		t.Fatalf("write fixture: %v", err)
	}

	data, err := readOpenPLCProgram(srcDir, "program.zip")
	if err != nil {
		t.Fatalf("readOpenPLCProgram: %v", err)
	}
	if string(data) != "not-really-a-zip" {
		t.Fatalf("data = %q, want the file contents verbatim", data)
	}

	if _, err := readOpenPLCProgram(srcDir, "../escape.zip"); err == nil {
		t.Fatal("expected an error for a path escaping the scenario source directory")
	}
}

// TestProvisionOpenPLCUnknownNode checks provisioning refuses a node this
// manager never deployed, rather than inspecting an empty container id.
func TestProvisionOpenPLCUnknownNode(t *testing.T) {
	node := schema.Node{Name: "plc1", Runtime: schema.RuntimeOpenPLC}
	_, err := testManager(&fakeDeployer{}).uploadOpenPLC(context.Background(), node, nil, time.Second, time.Millisecond)
	if err == nil {
		t.Fatal("expected an error provisioning a node that was never deployed")
	}
}

// TestProvisionOpenPLCInspectError checks an Inspect failure is surfaced named
// by node, rather than being retried against a zero-value state.
func TestProvisionOpenPLCInspectError(t *testing.T) {
	f := &fakeDeployer{}
	m := testManager(f)
	node := schema.Node{Name: "plc1", Runtime: schema.RuntimeOpenPLC}
	if err := m.Deploy(context.Background(), []schema.Node{node}, nil, nil, Layout{}, quiet); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	f.inspectErr = true
	_, err := m.uploadOpenPLC(context.Background(), node, nil, time.Second, time.Millisecond)
	if err == nil {
		t.Fatal("expected an error when the container cannot be inspected")
	}
	if !strings.Contains(err.Error(), "plc1") {
		t.Errorf("error = %v, want it to name the node", err)
	}
}

// TestProvisionOpenPLCNoAddress checks a running container that has not been
// given an address yet is refused explicitly: the REST API is reached by IP,
// so an empty one would otherwise produce an obscure dial error.
func TestProvisionOpenPLCNoAddress(t *testing.T) {
	f := &fakeDeployer{}
	m := testManager(f)
	node := schema.Node{Name: "plc1", Runtime: schema.RuntimeOpenPLC}
	if err := m.Deploy(context.Background(), []schema.Node{node}, nil, nil, Layout{}, quiet); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	f.inspectNoIP = true
	_, err := m.uploadOpenPLC(context.Background(), node, nil, time.Second, time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "no IP address") {
		t.Fatalf("error = %v, want it to report the missing address", err)
	}
}

// A responsive web server can still be waiting for its native runtime socket.
func TestOpenPLCWaitForCompileRetriesRequestTimeout(t *testing.T) {
	var mu sync.Mutex
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits++
		first := hits == 1
		mu.Unlock()
		if first {
			<-r.Context().Done()
			return
		}
		_, _ = w.Write([]byte(`{"Status":"SUCCESS"}`))
	}))
	defer srv.Close()
	client := newOpenPLCClient(srv.URL)
	client.http.Timeout = 20 * time.Millisecond
	if err := client.waitForCompile(context.Background(), "token", time.Second, time.Millisecond); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if hits != 2 {
		t.Fatalf("requests=%d, want 2", hits)
	}
}

func TestOpenPLCWaitForCompileBoundsBlockedRequest(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	defer srv.Close()
	client := newOpenPLCClient(srv.URL)
	client.http.Timeout = time.Second
	started := time.Now()
	err := client.waitForCompile(context.Background(), "token", 30*time.Millisecond, time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "within 30ms") {
		t.Fatalf("error=%v", err)
	}
	if time.Since(started) > 500*time.Millisecond {
		t.Fatal("request escaped overall compilation timeout")
	}
}

// TestOpenPLCRESTFailures checks every step of the REST sequence fails the
// provisioning with its own error when the runtime refuses it or answers
// something unusable.
func TestOpenPLCRESTFailures(t *testing.T) {
	cases := []struct {
		name, path string
		status     int
		body       string
		wantErr    string
	}{
		{"create-user refused", "/api/create-user", http.StatusInternalServerError, "", "create openplc user: runtime returned status 500"},
		{"login refused", "/api/login", http.StatusUnauthorized, "", "login to openplc runtime: runtime returned status 401"},
		{"login body not JSON", "/api/login", http.StatusOK, "<html>", "login to openplc runtime: decode the answer"},
		{"login without token", "/api/login", http.StatusOK, `{}`, "openplc login returned no access token"},
		{"upload refused", "/api/upload-file", http.StatusRequestEntityTooLarge, "", "upload openplc program: runtime returned status 413"},
		{"upload body not JSON", "/api/upload-file", http.StatusOK, "<html>", "upload openplc program: decode the answer"},
		{"upload rejected", "/api/upload-file", http.StatusOK, `{"UploadFileFail":"bad zip"}`, "upload openplc program: bad zip"},
		{"status refused", "/api/compilation-status", http.StatusForbidden, "", "get openplc compilation status: runtime returned status 403"},
		{"status body not JSON", "/api/compilation-status", http.StatusOK, "<html>", "get openplc compilation status: decode the answer"},
		{"start refused", "/api/start-plc", http.StatusConflict, "", "start openplc program: runtime returned status 409"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stub := &openPLCStub{compileStatus: "SUCCESS"}
			next := stub.handler(t)
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != tc.path {
					next(w, r)
					return
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			err := loadAndStartOpenPLC(context.Background(), srv.URL, []byte("zip"), 2*time.Second, 10*time.Millisecond)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("err = %v, want one containing %q", err, tc.wantErr)
			}
		})
	}
}

// TestOpenPLCRESTUnreachable checks an authenticated call to a runtime that
// went away fails instead of hanging.
func TestOpenPLCRESTUnreachable(t *testing.T) {
	c := newOpenPLCClient("https://127.0.0.1:1")
	ctx := context.Background()
	if err := c.createUser(ctx, "u", "p"); err == nil {
		t.Error("createUser succeeded against a closed port")
	}
	if _, err := c.login(ctx, "u", "p"); err == nil {
		t.Error("login succeeded against a closed port")
	}
	if err := c.uploadProgram(ctx, "t", []byte("zip")); err == nil {
		t.Error("uploadProgram succeeded against a closed port")
	}
	if err := c.startPLC(ctx, "t"); err == nil {
		t.Error("startPLC succeeded against a closed port")
	}
}

// TestProvisionOpenPLCLeavesOutANodeThatExited checks a node whose container has
// exited does not stop the provisioning of the others.
func TestProvisionOpenPLCLeavesOutANodeThatExited(t *testing.T) {
	src := openPLCArchive(t, "p.zip", map[string]string{"configuration.cpp": "x"})
	m := testManager(&fakeDeployer{exited: map[string]bool{"id-plc1": true}})
	m.containers = []container{{node: "plc1", id: "id-plc1"}}
	nodes := []schema.Node{{Name: "plc1", Runtime: schema.RuntimeOpenPLC, OpenPLC: &schema.OpenPLCSource{Program: "files/p.zip"}}}
	if err := m.ProvisionOpenPLCNodes(t.Context(), nodes, src, time.Second, time.Millisecond, quiet); err != nil {
		t.Fatalf("ProvisionOpenPLCNodes = %v, want the node left out", err)
	}
}

// TestPoll checks poll returns once its check is done, with the check's failure,
// at its timeout, or with its caller's cancellation.
func TestPoll(t *testing.T) {
	boom := errors.New("boom")
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	calls := 0
	cases := map[string]struct {
		ctx   context.Context
		check func(context.Context) (bool, error)
		want  error
	}{
		"done after a while": {t.Context(), func(context.Context) (bool, error) { calls++; return calls == 3, nil }, nil},
		"the check fails":    {t.Context(), func(context.Context) (bool, error) { return false, boom }, boom},
		"never done":         {t.Context(), func(context.Context) (bool, error) { return false, nil }, errTimedOut},
		"cut short": {t.Context(), func(ctx context.Context) (bool, error) {
			<-ctx.Done()
			return false, ctx.Err()
		}, errTimedOut},
		"cancelled": {cancelled, func(context.Context) (bool, error) { return false, nil }, context.Canceled},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if err := poll(tc.ctx, 30*time.Millisecond, time.Millisecond, tc.check); !errors.Is(err, tc.want) {
				t.Fatalf("poll = %v, want %v", err, tc.want)
			}
		})
	}
	if calls != 3 {
		t.Errorf("the check ran %d times, want 3", calls)
	}
}

// TestProvisionOpenPLCGoesOnWithoutANodeThatExitsMeanwhile checks a node that exits
// while its runtime builds the program, or when it is told to start, is left out, and
// the other node still starts.
func TestProvisionOpenPLCGoesOnWithoutANodeThatExitsMeanwhile(t *testing.T) {
	src := openPLCArchive(t, "p.zip", map[string]string{"configuration.cpp": "x"})
	for _, at := range []string{"/api/compilation-status", "/api/start-plc"} {
		t.Run(at, func(t *testing.T) {
			f := &fakeDeployer{exited: map[string]bool{}, ips: map[string]string{"id-a": "127.0.0.2", "id-b": "127.0.0.3"}}
			stubs := map[string]*openPLCStub{}
			for id, ip := range f.ips {
				stub := &openPLCStub{compileStatus: "SUCCESS"}
				stubs[id] = stub
				answer := stub.handler(t)
				serveOpenPLC(t, ip, func(w http.ResponseWriter, r *http.Request) {
					if id == "id-a" && r.URL.Path == at {
						f.mu.Lock()
						f.exited["id-a"] = true
						f.mu.Unlock()
						panic(http.ErrAbortHandler)
					}
					answer(w, r)
				})
			}
			m := testManager(f)
			m.containers = []container{{node: "a", id: "id-a"}, {node: "b", id: "id-b"}}
			var nodes []schema.Node
			for _, name := range []string{"a", "b"} {
				nodes = append(nodes, schema.Node{Name: name, Runtime: schema.RuntimeOpenPLC, OpenPLC: &schema.OpenPLCSource{Program: "files/p.zip"}})
			}
			var said []string
			if err := m.ProvisionOpenPLCNodes(t.Context(), nodes, src, 2*time.Second, time.Millisecond, func(msg string) { said = append(said, msg) }); err != nil {
				t.Fatalf("ProvisionOpenPLCNodes = %v, want node a left out", err)
			}
			if !slices.Contains(said, `openplc node "b" running`) || slices.Contains(said, `openplc node "a" running`) || !slices.Contains(stubs["id-b"].calls, "start-plc") {
				t.Errorf("reported %q, node b was asked %v; want b alone running", said, stubs["id-b"].calls)
			}
		})
	}
}

// serveOpenPLC serves handler as the REST API of a runtime at ip.
func serveOpenPLC(t *testing.T, ip string, handler http.HandlerFunc) {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", net.JoinHostPort(ip, openplcAPIPort))
	if err != nil {
		t.Skipf("no loopback address %s on port %s: %v", ip, openplcAPIPort, err)
	}
	srv := httptest.NewUnstartedServer(handler)
	_ = srv.Listener.Close()
	srv.Listener = ln
	srv.StartTLS()
	t.Cleanup(srv.Close)
}
