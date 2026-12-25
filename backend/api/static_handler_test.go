package api

import (
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// TestNewStaticSiteHandlerEmptyDir checks an unconfigured directory answers
// every request with the explanatory message instead of a site, so an
// API-only deployment starts with no frontend build present.
func TestNewStaticSiteHandlerEmptyDir(t *testing.T) {
	pattern, handler := NewStaticSiteHandler("", slog.New(slog.DiscardHandler))
	if pattern != "/" {
		t.Fatalf("pattern = %q, want \"/\"", pattern)
	}

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), "GET", "/", nil))
	if rec.Code != 404 {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

// TestNewStaticSiteHandlerMissingDir checks a configured but absent directory
// degrades the same way as an empty one, instead of failing to start.
func TestNewStaticSiteHandlerMissingDir(t *testing.T) {
	_, handler := NewStaticSiteHandler(filepath.Join(t.TempDir(), "absent"), slog.New(slog.DiscardHandler))

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), "GET", "/", nil))
	if rec.Code != 404 {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

// TestNewStaticSiteHandlerServesAsset checks a real file under dir is served
// as-is.
func TestNewStaticSiteHandlerServesAsset(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<html>root</html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "app.js"), []byte("console.log(1)"), 0o644); err != nil {
		t.Fatal(err)
	}

	_, handler := NewStaticSiteHandler(dir, slog.New(slog.DiscardHandler))

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), "GET", "/app.js", nil))
	if rec.Code != 200 || rec.Body.String() != "console.log(1)" {
		t.Fatalf("GET /app.js = %d %q, want 200 %q", rec.Code, rec.Body.String(), "console.log(1)")
	}
}

// TestNewStaticSiteHandlerFallsBackToIndex checks a path with no matching
// file falls back to index.html, so the SPA's client-side router (not the
// server) decides what that route renders.
func TestNewStaticSiteHandlerFallsBackToIndex(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<html>root</html>"), 0o644); err != nil {
		t.Fatal(err)
	}

	_, handler := NewStaticSiteHandler(dir, slog.New(slog.DiscardHandler))

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), "GET", "/scenarios/demo", nil))
	if rec.Code != 200 || rec.Body.String() != "<html>root</html>" {
		t.Fatalf("GET /scenarios/demo = %d %q, want 200 index.html body", rec.Code, rec.Body.String())
	}
}

// TestNewStaticSiteHandlerCaching checks the page itself is asked for again at
// every visit, so an update shows, while a file named after its content is kept,
// and a missing one is not remembered as missing.
func TestNewStaticSiteHandlerCaching(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"index.html", "favicon.svg", "assets/index-abc123.js"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	_, handler := NewStaticSiteHandler(dir, slog.New(slog.DiscardHandler))
	for path, want := range map[string]string{
		"/": "no-cache", "/scenarios/demo": "no-cache", "/favicon.svg": "no-cache",
		"/assets/index-abc123.js": "public, max-age=31536000, immutable", "/assets/index-gone.js": "",
	} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), "GET", path, nil))
		if got := rec.Header().Get("Cache-Control"); got != want {
			t.Errorf("GET %s = %d, Cache-Control %q, want %q", path, rec.Code, got, want)
		}
	}
}

// TestNewStaticSiteHandlerMissingIndex checks a dir that exists but has no
// index.html (a partial or corrupt build) degrades to the explanatory
// message, instead of a bare stdlib 404 with no explanation.
func TestNewStaticSiteHandlerMissingIndex(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "app.js"), []byte("console.log(1)"), 0o644); err != nil {
		t.Fatal(err)
	}

	_, handler := NewStaticSiteHandler(dir, slog.New(slog.DiscardHandler))

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), "GET", "/", nil))
	if rec.Code != 404 || rec.Body.String() == "404 page not found\n" {
		t.Fatalf("GET / = %d %q, want 404 with the explanatory message, not the bare stdlib 404", rec.Code, rec.Body.String())
	}
}

// TestNewStaticSiteHandlerRejectsTraversal checks a request path attempting
// to escape dir via ".." never reaches a file outside it -- spaFileSystem
// reuses http.Dir's own traversal-rejecting Open rather than a second,
// independent check that could drift out of sync with it.
func TestNewStaticSiteHandlerRejectsTraversal(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<html>root</html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(secret, []byte("do not serve me"), 0o644); err != nil {
		t.Fatal(err)
	}

	_, handler := NewStaticSiteHandler(dir, slog.New(slog.DiscardHandler))

	rec := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(t.Context(), "GET", "/../../../../etc/passwd", nil)
	handler.ServeHTTP(rec, req)
	if rec.Body.String() == "do not serve me" {
		t.Fatalf("traversal request served content outside dir")
	}
}

// TestNewStaticSiteHandlerRejectsMissingAssetsAndUnknownRPCs checks missing
// static assets, unknown Connect RPC paths and non-GET/HEAD methods never fall
// back to 200 index.html, while dotted SPA scenario routes still do.
func TestNewStaticSiteHandlerRejectsMissingAssetsAndUnknownRPCs(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<html>root</html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, handler := NewStaticSiteHandler(dir, slog.New(slog.DiscardHandler))

	for _, tc := range []struct {
		method string
		path   string
		want   int
	}{
		{"GET", "/assets/missing.js", 404},
		{"GET", "/assets/", 404},
		{"GET", "/missing.css", 404},
		{"POST", "/heracles.v1.UnknownService/Nope", 404},
		{"GET", "/heracles.v1.UnknownService/Nope", 404},
		{"POST", "/scenarios/demo", 405},
		{"GET", "/scenarios/Lab_1.v2", 200},
	} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), tc.method, tc.path, nil))
		if rec.Code != tc.want {
			t.Errorf("%s %s = %d, want %d (body=%q)", tc.method, tc.path, rec.Code, tc.want, rec.Body.String())
		}
		if tc.want == 405 && rec.Header().Get("Allow") != "GET, HEAD" {
			t.Errorf("%s %s Allow = %q, want %q", tc.method, tc.path, rec.Header().Get("Allow"), "GET, HEAD")
		}
	}
}
