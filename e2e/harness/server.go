// Package harness starts a real heracles backend process for the e2e suite
// and connects a client to every service it serves. It never imports
// heracles/backend: it builds the binary, starts it on a test-local home and
// reaches it only through the wire API, as the frontend does.
package harness

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"connectrpc.com/connect"

	heraclesv1 "heracles/proto/gen/heracles/v1"
	"heracles/proto/gen/heracles/v1/heraclesv1connect"
)

// readyTimeout bounds how long Start waits for a successful Health call.
const readyTimeout = 30 * time.Second

// stopTimeout bounds a server's graceful stop after SIGTERM: the template's
// api.shutdown_timeout (10s) plus orchestration.teardown_timeout (60s), with
// margin. Past it the process is killed.
const stopTimeout = 90 * time.Second

// Server is a running heracles backend process: a Connect client per
// service, and the URLs of the shell and display WebSocket endpoints.
type Server struct {
	// BaseURL is the backend's HTTP origin, such as "http://127.0.0.1:41823".
	BaseURL string

	Control        heraclesv1connect.ControlServiceClient
	Management     heraclesv1connect.ManagementServiceClient
	Diagnostics    heraclesv1connect.DiagnosticsServiceClient
	HostUsage      heraclesv1connect.HostUsageServiceClient
	Tutorial       heraclesv1connect.TutorialServiceClient
	VersionControl heraclesv1connect.VersionControlServiceClient
	GitHub         heraclesv1connect.GitHubServiceClient
	Editing        heraclesv1connect.EditingServiceClient

	home   string
	output *syncBuffer
}

// ShellURL returns the URL of the shell WebSocket of scenarioID's node.
func (s *Server) ShellURL(scenarioID, node string) string {
	return s.wsURL("/ws/scenarios/" + scenarioID + "/nodes/" + node + "/shell")
}

// DisplayURL returns the URL of the display WebSocket of scenarioID's node.
func (s *Server) DisplayURL(scenarioID, node string) string {
	return s.wsURL("/ws/scenarios/" + scenarioID + "/nodes/" + node + "/display")
}

// Output returns everything the backend process wrote to stdout and stderr
// so far.
func (s *Server) Output() string {
	return s.output.String()
}

// wsURL returns the ws:// URL of path on the server.
func (s *Server) wsURL(path string) string {
	return "ws" + strings.TrimPrefix(s.BaseURL, "http") + path
}

// Option adjusts how Start launches the backend.
type Option func(*options)

// options collects the Start adjustments.
type options struct {
	github     bool
	browser    bool
	editing    *editingTimings
	home       bool
	editConfig func(text string) string
	// tutorials is the tutorial catalog's directory, relative to the
	// checkout's root; empty keeps the shipped one.
	tutorials string
}

// editingTimings are the shortened editing-session timings of one server,
// as TOML durations.
type editingTimings struct {
	unreachableAfter string
	heartbeat        string
}

// FromHome starts the backend as an operator does: no -config flag, and
// HERACLES_HOME naming the test's home, whose config.toml the binary finds
// and migrates. edit, when not nil, rewrites the generated config.toml's
// text first, to stand for a home written by an earlier version.
func FromHome(edit func(text string) string) Option {
	return func(o *options) {
		o.home = true
		o.editConfig = edit
	}
}

// WithEditingTimings sets editing.unreachable_after and ui.editing_heartbeat
// to the given TOML durations, so a test sees a silent editing session
// become unreachable within its budget. The backend reads both at startup.
func WithEditingTimings(unreachableAfter, heartbeat string) Option {
	return func(o *options) {
		o.editing = &editingTimings{unreachableAfter: unreachableAfter, heartbeat: heartbeat}
	}
}

// WithTutorials points paths.tutorials_dir at dir, a directory of the
// checkout given relative to its root, so a test creates scenarios from
// templates of its own rather than from the catalog the checkout ships.
func WithTutorials(dir string) Option {
	return func(o *options) { o.tutorials = dir }
}

// WithGitHub enables the GitHub integration with the server's own origin as
// the one allowed origin. No GitHub traffic happens unless a test starts an
// authorization.
func WithGitHub() Option {
	return func(o *options) { o.github = true }
}

// AsBrowser makes the Server's Connect clients send Origin: BaseURL, as the
// frontend served by this backend does; by default they send none, as a
// local non-browser client does.
func AsBrowser() Option {
	return func(o *options) { o.browser = true }
}

// originTransport sets one Origin header on every request it carries.
type originTransport struct {
	origin string
}

// RoundTrip sends a copy of req carrying the Origin header.
func (t originTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.Header.Set("Origin", t.origin)
	return http.DefaultTransport.RoundTrip(req)
}

// Start builds the binary (once per test binary), launches a backend on a
// new temporary home, waits until it answers Health, and connects its
// clients. A cleanup stops it with SIGTERM, so it tears down whatever is
// still deployed, fails t unless it exits 0, and logs the backend's output
// when t failed. The host must pass the
// backend's startup preflight: Docker reachable, CAP_NET_ADMIN, writable
// storage.
func Start(t testing.TB, opts ...Option) *Server {
	t.Helper()
	var o options
	for _, opt := range opts {
		opt(&o)
	}
	root := RepoRoot(t)
	bin := Build(t, root)
	home := newHome(t)
	configPath, address, err := writeConfig(root, home, o)
	if err != nil {
		t.Fatalf("harness: write config: %v", err)
	}

	srv := &Server{BaseURL: "http://" + address, home: home, output: &syncBuffer{}}
	exited := srv.launch(t, bin, root, configPath, o.home)
	if err := srv.waitReady(exited); err != nil {
		t.Fatalf("harness: backend did not become ready: %v", err)
	}
	srv.connect(o.browser)
	return srv
}

// newHome creates the server's home: a short directory directly under the
// OS temp dir, because a signal socket under it must fit sun_path (108
// bytes), which t.TempDir's nested names can exceed. A cleanup removes it.
func newHome(t testing.TB) string {
	t.Helper()
	home, err := os.MkdirTemp("", "heracles-e2e-")
	if err != nil {
		t.Fatalf("harness: create home dir: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	return home
}

// launch starts bin, with -config configPath or, fromHome, with
// HERACLES_HOME, and registers its stop. The returned channel closes when
// the process exits.
func (s *Server) launch(t testing.TB, bin, root, configPath string, fromHome bool) <-chan struct{} {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	args := []string{"-config", configPath}
	if fromHome {
		args = nil
	}
	// #nosec G204 -- bin is the binary this harness built.
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = root
	if fromHome {
		cmd.Env = append(os.Environ(), "HERACLES_HOME="+s.home)
	}
	cmd.Stdout = s.output
	cmd.Stderr = s.output
	// A cancelled server stops gracefully, as on Ctrl-C, and is killed late
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = stopTimeout
	if err := cmd.Start(); err != nil {
		cancel()
		t.Fatalf("harness: start heracles: %v", err)
	}

	// Wait runs once, here; cmd.ProcessState is safe to read once exited closes
	exited := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(exited)
	}()
	t.Cleanup(func() {
		cancel()
		<-exited
		if !cmd.ProcessState.Success() {
			t.Errorf("harness: backend did not stop cleanly: %v", cmd.ProcessState)
		}
		if t.Failed() {
			t.Logf("--- backend output ---\n%s", s.Output())
		}
	})
	return exited
}

// waitReady polls Health until one call succeeds; it fails at once when the
// process exits, such as on a failed preflight, and after readyTimeout.
func (s *Server) waitReady(exited <-chan struct{}) error {
	client := heraclesv1connect.NewControlServiceClient(http.DefaultClient, s.BaseURL)
	deadline := time.NewTimer(readyTimeout)
	defer deadline.Stop()
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-exited:
			return errors.New("process exited before becoming ready")
		case <-deadline.C:
			return fmt.Errorf("no successful Health call within %v", readyTimeout)
		case <-ticker.C:
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			_, err := client.Health(ctx, connect.NewRequest(&heraclesv1.HealthRequest{}))
			cancel()
			if err == nil {
				return nil
			}
		}
	}
}

// connect builds a Connect client per service; asBrowser makes them send
// the server's own Origin.
func (s *Server) connect(asBrowser bool) {
	httpClient := http.DefaultClient
	if asBrowser {
		httpClient = &http.Client{Transport: originTransport{origin: s.BaseURL}}
	}
	s.Control = heraclesv1connect.NewControlServiceClient(httpClient, s.BaseURL)
	s.Management = heraclesv1connect.NewManagementServiceClient(httpClient, s.BaseURL)
	s.Diagnostics = heraclesv1connect.NewDiagnosticsServiceClient(httpClient, s.BaseURL)
	s.HostUsage = heraclesv1connect.NewHostUsageServiceClient(httpClient, s.BaseURL)
	s.Tutorial = heraclesv1connect.NewTutorialServiceClient(httpClient, s.BaseURL)
	s.VersionControl = heraclesv1connect.NewVersionControlServiceClient(httpClient, s.BaseURL)
	s.GitHub = heraclesv1connect.NewGitHubServiceClient(httpClient, s.BaseURL)
	s.Editing = heraclesv1connect.NewEditingServiceClient(httpClient, s.BaseURL)
}

// syncBuffer is a bytes.Buffer safe for the process's concurrent writes to
// stdout and stderr and a test's reads.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

// Write appends p.
func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

// String returns everything written so far.
func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// RepoRoot returns the checkout's root, the directory holding backend/,
// proto/ and e2e/, from this source file's compiled-in path: it holds
// wherever the test binary runs from, sudo included.
func RepoRoot(t testing.TB) string {
	t.Helper()
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("harness: locate repo root: no caller information")
	}
	// thisFile is <root>/e2e/harness/server.go
	return filepath.Clean(filepath.Join(filepath.Dir(thisFile), "..", ".."))
}
