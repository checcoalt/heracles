package harness

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

// TestOptionsSetWhatStartReads checks each Option sets the field Start and
// writeConfig read.
func TestOptionsSetWhatStartReads(t *testing.T) {
	edit := func(text string) string { return text + "x" }
	var o options
	for _, opt := range []Option{WithGitHub(), AsBrowser(), WithEditingTimings("2s", "500ms"), FromHome(edit)} {
		opt(&o)
	}
	if !o.github || !o.browser || !o.home || o.editConfig == nil || o.editConfig("a") != "ax" {
		t.Errorf("options = %+v, want github, browser, home and the edit set", o)
	}
	if o.editing == nil || o.editing.unreachableAfter != "2s" || o.editing.heartbeat != "500ms" {
		t.Errorf("editing = %+v, want 2s and 500ms", o.editing)
	}
}

// TestOriginTransportSetsOriginOnACopy checks every request carries the
// configured Origin and the caller's request is left as it was.
func TestOriginTransportSetsOriginOnACopy(t *testing.T) {
	var got string
	ts := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = r.Header.Get("Origin") }))
	defer ts.Close()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := originTransport{origin: "http://127.0.0.1:9"}.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if got != "http://127.0.0.1:9" || req.Header.Get("Origin") != "" {
		t.Errorf("server saw Origin %q, caller's request has %q; want the origin sent and the request untouched", got, req.Header.Get("Origin"))
	}
}

// TestSyncBufferKeepsConcurrentWrites checks writes from several goroutines
// all land, whole, in the buffer.
func TestSyncBufferKeepsConcurrentWrites(t *testing.T) {
	var b syncBuffer
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() { _, _ = b.Write([]byte("ab")) })
	}
	wg.Wait()
	if got := b.String(); len(got) != 16 {
		t.Errorf("buffer = %q, want 8 whole writes", got)
	}
	s := &Server{output: &b}
	if s.Output() != b.String() {
		t.Error("Output does not return the buffer's content")
	}
}

// TestBuildFailureCarriesTheCompilerOutput checks a failed build reports the
// compiler's output after the error and unwraps to the error.
func TestBuildFailureCarriesTheCompilerOutput(t *testing.T) {
	cause := errors.New("exit status 1")
	err := &buildFailure{output: "main.go:1: syntax error", err: cause}
	if err.Error() != "exit status 1\nmain.go:1: syntax error" || !errors.Is(err, cause) {
		t.Errorf("buildFailure = %q, unwraps to cause %v", err.Error(), errors.Is(err, cause))
	}
}
