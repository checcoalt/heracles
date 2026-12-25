package api

import (
	"log/slog"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"

	"heracles/backend/logging"
)

// staticAssetExts names extensions that belong to static assets rather than
// SPA client routes (a scenario id may contain dots such as "Lab_1.v2").
var staticAssetExts = map[string]struct{}{
	".css": {}, ".eot": {}, ".gif": {}, ".ico": {}, ".jpeg": {}, ".jpg": {},
	".js": {}, ".json": {}, ".map": {}, ".mjs": {}, ".png": {}, ".svg": {},
	".ttf": {}, ".wasm": {}, ".webmanifest": {}, ".webp": {}, ".woff": {}, ".woff2": {},
}

// isNonSPARoute reports whether clean URL path targets a static asset that
// should return 404 when absent instead of index.html.
func isNonSPARoute(clean string) bool {
	if strings.HasPrefix(clean, "/assets/") {
		return true
	}
	_, ok := staticAssetExts[strings.ToLower(path.Ext(clean))]
	return ok
}

// NewStaticSiteHandler serves the built frontend (frontend/dist/ after `npm
// run build`) at "/". A GET/HEAD request for a client-side route that is not a
// real file under dir falls back to index.html, while missing static assets,
// unknown RPC paths and non-GET/HEAD requests return 404 or 405 instead of
// index.html. When dir is empty, does not exist, or has no index.html, it
// serves a short explanatory message instead of the site, so an API-only
// deployment (or one with an incomplete build) still starts cleanly with no
// working frontend build present.
func NewStaticSiteHandler(dir string, logger *slog.Logger) (string, http.Handler) {
	logger = logging.WithComponent(logger, "api")
	if dir == "" {
		return "/", notBuiltHandler("no frontend directory configured (paths.frontend_dist_dir is empty)")
	}
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		logger.Warn("frontend dist directory not found, static site disabled", "dir", dir)
		return "/", notBuiltHandler("frontend build not found at " + dir + " -- run `npm run build` in frontend/")
	}
	if _, err := os.Stat(filepath.Join(dir, "index.html")); err != nil {
		logger.Warn("frontend dist directory has no index.html, static site disabled", "dir", dir)
		return "/", notBuiltHandler("frontend build incomplete at " + dir + " (missing index.html) -- run `npm run build` in frontend/")
	}
	fileServer := http.FileServer(spaFileSystem{http.Dir(dir)})
	return "/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		clean := path.Clean("/" + r.URL.Path)
		// An RPC the server does not have, or the list of the assets
		if strings.HasPrefix(clean, "/heracles.") || clean == "/assets" {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
			return
		}
		// A build names the files under assets/ after their content; every other
		// one keeps its name, so the browser asks whether it changed. An error
		// answer drops the header.
		if strings.HasPrefix(clean, "/assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		fileServer.ServeHTTP(w, r)
	})
}

// spaFileSystem serves index.html for a client-side route with no file, while
// leaving missing static assets as os.ErrNotExist (404). http.Dir's Open
// already refuses a path escaping the root, and a directory is left to
// FileServer, which serves its index.html itself.
type spaFileSystem struct {
	http.FileSystem
}

// Open implements http.FileSystem.
func (fs spaFileSystem) Open(name string) (http.File, error) {
	f, err := fs.FileSystem.Open(name)
	if err != nil {
		if os.IsNotExist(err) && !isNonSPARoute(path.Clean("/"+name)) {
			return fs.FileSystem.Open("index.html")
		}
		return nil, err
	}
	return f, nil
}

// notBuiltHandler answers every request with a plain-text explanation instead
// of the site, used when no frontend build is available to serve.
func notBuiltHandler(message string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(message + "\n"))
	})
}
