package api

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"heracles/backend/orchestration/management"
	"heracles/backend/orchestration/observer"
	"heracles/backend/orchestration/session"
)

// newDownloadServer serves the downloads of ctrl and mgmt over HTTP, in chunks of 8
// bytes, logging on the returned buffer; the buffer is read once the server is closed.
func newDownloadServer(t *testing.T, ctrl *fakeControl, mgmt *fakeManagement) (*httptest.Server, *bytes.Buffer) {
	t.Helper()
	var log bytes.Buffer
	mux := http.NewServeMux()
	mux.Handle(NewDownloadHandler(ctrl, mgmt, 8, slog.New(slog.NewTextHandler(&log, nil))))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, &log
}

// answer is what a request got back; err is why its body did not end well.
type answer struct {
	status int
	header http.Header
	body   string
	err    error
}

// ask sends one request without a body and reads the whole answer.
func ask(ctx context.Context, t *testing.T, method, url string) answer {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, method, url, http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	return answer{status: resp.StatusCode, header: resp.Header, body: string(body), err: err}
}

// downloadControl is a fakeControl whose downloads hold their own arguments.
func downloadControl() *fakeControl {
	body := func(format string, args ...any) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader(fmt.Sprintf(format, args...))), nil
	}
	return &fakeControl{
		downloadRunFn: func(_ context.Context, id, run string) (io.ReadCloser, error) { return body("run %s %s", id, run) },
		downloadFileFn: func(_ context.Context, id, run, path string, offset int64) (io.ReadCloser, error) {
			return body("file %s %s %s %d", id, run, path, offset)
		},
		logsFn: func(_ context.Context, id, node string, follow bool, tail int) (io.ReadCloser, error) {
			return body("log %s %s %v %d", id, node, follow, tail)
		},
	}
}

// TestDownloadsAreNamedAttachments checks each address gives the bytes of what it names,
// longer than a chunk, as an attachment under the right file name.
func TestDownloadsAreNamedAttachments(t *testing.T) {
	mgmt := &fakeManagement{exportBody: "a whole archive", downloadBody: "a scenario file"}
	srv, log := newDownloadServer(t, downloadControl(), mgmt)
	for _, c := range []struct{ address, disposition, body string }{
		{"scenarios/demo/archive", `attachment; filename=demo.tar.gz`, "a whole archive"},
		{"scenarios/demo/file?path=files%2Fplc%2Fplant.py", `attachment; filename=plant.py`, "a scenario file"},
		{"scenarios/demo/nodes/plc-1/log", `attachment; filename=plc-1.log`, "log demo plc-1 false 0"},
		{"scenarios/demo/nodes/plc-1/log?tail=50", `attachment; filename=plc-1.log`, "log demo plc-1 false 50"},
		{"scenarios/demo/runs/r1/archive", `attachment; filename=demo-r1.tar.gz`, "run demo r1"},
		{"scenarios/demo/runs/r1/file?path=pcap%2Fa%2Feth1.pcap", `attachment; filename=eth1.pcap`, "file demo r1 pcap/a/eth1.pcap 0"},
		{"scenarios/demo/runs/r1/file?path=files%2Fa%20%22b%22%20%C3%A0%0A.txt", `attachment; filename*=utf-8''a%20%22b%22%20%C3%A0%0A.txt`, "file demo r1 files/a \"b\" \u00e0\n.txt 0"},
	} {
		got := ask(t.Context(), t, http.MethodGet, srv.URL+"/download/"+c.address)
		if got.err != nil || got.status != http.StatusOK || got.body != c.body {
			t.Errorf("%s = %d %q, %v; want %q", c.address, got.status, got.body, got.err, c.body)
		}
		if name := got.header.Get("Content-Disposition"); name != c.disposition {
			t.Errorf("%s is named %q, want %q", c.address, name, c.disposition)
		}
		if got.header.Get("Content-Type") != "application/octet-stream" || got.header.Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s headers = %v, want bytes no browser reads as a page", c.address, got.header)
		}
	}
	srv.Close()
	if mgmt.gotDownloadPath != "files/plc/plant.py" || log.Len() != 0 {
		t.Errorf("scenario file path = %q, log = %q; want the path as sent and no line", mgmt.gotDownloadPath, log)
	}
}

// TestDownloadExportsSecretsOnlyWhenAsked checks an export carries the secrets only when
// the address says so.
func TestDownloadExportsSecretsOnlyWhenAsked(t *testing.T) {
	mgmt := &fakeManagement{exportBody: "archive"}
	srv, _ := newDownloadServer(t, &fakeControl{}, mgmt)
	for query, want := range map[string]bool{"": false, "?include_secrets=false": false, "?include_secrets=true": true} {
		got := ask(t.Context(), t, http.MethodGet, srv.URL+"/download/scenarios/demo/archive"+query)
		if got.status != http.StatusOK || mgmt.gotID != "demo" || mgmt.gotWithSecrets != want {
			t.Errorf("export%s = %d with secrets %v, want %v", query, got.status, mgmt.gotWithSecrets, want)
		}
	}
}

// TestDownloadRefusals checks a request that names nothing, or is malformed, gets its
// status and one line of text, not a file.
func TestDownloadRefusals(t *testing.T) {
	ctrl := &fakeControl{
		downloadRunFn: func(context.Context, string, string) (io.ReadCloser, error) { return nil, observer.ErrRunNotFound },
		downloadFileFn: func(_ context.Context, _, _, path string, _ int64) (io.ReadCloser, error) {
			if path == "unreadable" {
				return io.NopCloser(iotest.ErrReader(errors.New("disk gone"))), nil
			}
			return nil, observer.ErrFileNotFound
		},
		logsFn: func(_ context.Context, _, node string, _ bool, _ int) (io.ReadCloser, error) {
			return nil, map[string]error{"gone": session.ErrNodeNotFound, "stopped": session.ErrNodeNotRunning, "docker": session.ErrDockerUnreachable}[node]
		},
	}
	mgmt := &fakeManagement{exportErr: fmt.Errorf("read scenario: %w", fs.ErrNotExist), downloadErr: management.ErrScenarioFileUnsafe}
	srv, _ := newDownloadServer(t, ctrl, mgmt)
	for _, c := range []struct {
		method, address string
		want            int
		text            string
	}{
		{http.MethodGet, "", http.StatusNotFound, "not found"},
		{http.MethodGet, "scenarios/demo", http.StatusNotFound, "not found"},
		{http.MethodPost, "scenarios/demo/archive", http.StatusMethodNotAllowed, "Method Not Allowed"},
		{http.MethodGet, "scenarios/ghost/archive", http.StatusNotFound, "read scenario"},
		{http.MethodGet, "scenarios/..%2Fetc/archive", http.StatusBadRequest, "invalid scenario_id"},
		{http.MethodGet, "scenarios/..%2Fetc/file?path=files/a", http.StatusBadRequest, "invalid scenario_id"},
		{http.MethodGet, "scenarios/..%2Fetc/nodes/plc/log", http.StatusBadRequest, "invalid scenario_id"},
		{http.MethodGet, "scenarios/..%2Fetc/runs/r1/archive", http.StatusBadRequest, "invalid scenario_id"},
		{http.MethodGet, "scenarios/..%2Fetc/runs/r1/file?path=run.json", http.StatusBadRequest, "invalid scenario_id"},
		{http.MethodGet, "scenarios/%20/archive", http.StatusBadRequest, "scenario_id is required"},
		{http.MethodGet, "scenarios/demo/archive?include_secrets=maybe", http.StatusBadRequest, "include_secrets"},
		{http.MethodGet, "scenarios/demo/file?path=..%2Fscenario.yaml", http.StatusBadRequest, management.ErrScenarioFileUnsafe.Error()},
		{http.MethodGet, "scenarios/demo/nodes/plc/log?tail=-1", http.StatusBadRequest, "tail"},
		{http.MethodGet, "scenarios/demo/nodes/gone/log", http.StatusNotFound, session.ErrNodeNotFound.Error()},
		{http.MethodGet, "scenarios/demo/nodes/stopped/log", http.StatusConflict, session.ErrNodeNotRunning.Error()},
		{http.MethodGet, "scenarios/demo/nodes/docker/log", http.StatusServiceUnavailable, session.ErrDockerUnreachable.Error()},
		{http.MethodGet, "scenarios/demo/runs/r1/archive", http.StatusNotFound, observer.ErrRunNotFound.Error()},
		{http.MethodGet, "scenarios/demo/runs/%20/archive", http.StatusBadRequest, "run_id is required"},
		{http.MethodGet, "scenarios/demo/runs/r1/file?path=..%2F..%2Fsecrets.json", http.StatusNotFound, observer.ErrFileNotFound.Error()},
		{http.MethodGet, "scenarios/demo/runs/r1/file?path=unreadable", http.StatusInternalServerError, "disk gone"},
	} {
		got := ask(t.Context(), t, c.method, srv.URL+"/download/"+c.address)
		if got.err != nil || got.status != c.want || !strings.Contains(got.body, c.text) || strings.Count(got.body, "\n") != 1 {
			t.Errorf("%s %s = %d %q, %v; want %d with %q", c.method, c.address, got.status, got.body, got.err, c.want, c.text)
		}
		if got.header.Get("Content-Disposition") != "" {
			t.Errorf("%s %s is an attachment, want a plain answer", c.method, c.address)
		}
	}
}

// TestDownloadBreaksWhenItsSourceFails checks a source that fails midway breaks the
// connection, so a truncated file never looks whole, and is logged once.
func TestDownloadBreaksWhenItsSourceFails(t *testing.T) {
	ctrl := &fakeControl{downloadRunFn: func(context.Context, string, string) (io.ReadCloser, error) {
		return io.NopCloser(io.MultiReader(strings.NewReader(strings.Repeat("bytes ", 10000)), iotest.ErrReader(errors.New("disk gone")))), nil
	}}
	srv, log := newDownloadServer(t, ctrl, &fakeManagement{})
	if got := ask(t.Context(), t, http.MethodGet, srv.URL+"/download/scenarios/demo/runs/r1/archive"); got.status != http.StatusOK || got.err == nil {
		t.Errorf("download = %d, %d bytes and a clean end; want a broken connection", got.status, len(got.body))
	}
	srv.Close()
	if got := log.String(); strings.Count(got, "\n") != 1 || !strings.Contains(got, "level=ERROR") || !strings.Contains(got, "disk gone") {
		t.Errorf("log = %q, want the failure once", got)
	}
}

// endlessSource is a source that never ends and tells when it is closed.
type endlessSource struct{ closed chan struct{} }

// Read fills p.
func (s endlessSource) Read(p []byte) (int, error) { return len(p), nil }

// Close tells that the source is released.
func (s endlessSource) Close() error { close(s.closed); return nil }

// TestDownloadStopsWithItsRequest checks the source is released when the client goes
// away, and when the request's context ends while the client does not read; asking only
// for the headers reads nothing of it.
func TestDownloadStopsWithItsRequest(t *testing.T) {
	const address = "/download/scenarios/demo/runs/r1/archive"
	source := endlessSource{closed: make(chan struct{})}
	ctrl := &fakeControl{downloadRunFn: func(context.Context, string, string) (io.ReadCloser, error) { return source, nil }}
	released := func(what string) {
		t.Helper()
		select {
		case <-source.closed:
			source = endlessSource{closed: make(chan struct{})}
		case <-time.After(5 * time.Second):
			t.Fatalf("the source is still read after %s", what)
		}
	}

	// open starts a download, reads none of it, and leaves it once during returns
	open := func(url string, during func()) {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, http.NoBody)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		during()
	}

	srv, _ := newDownloadServer(t, ctrl, &fakeManagement{})
	open(srv.URL+address, func() {})
	released("the client left")

	if got := ask(t.Context(), t, http.MethodHead, srv.URL+address); got.status != http.StatusOK {
		t.Fatalf("HEAD = %d, want 200", got.status)
	}
	released("a HEAD")

	_, handler := NewDownloadHandler(ctrl, &fakeManagement{}, 8, slog.New(slog.DiscardHandler))
	stopping, stop := context.WithCancel(t.Context())
	defer stop()
	stalled := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handler.ServeHTTP(w, r.WithContext(stopping))
	}))
	t.Cleanup(stalled.Close)
	open(stalled.URL+address, func() {
		// Long enough for the unread bytes to fill the connection
		time.Sleep(200 * time.Millisecond)
		stop()
		released("the end of its context")
	})
}
