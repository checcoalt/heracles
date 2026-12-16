package api

import (
	"log/slog"
	"net/http"
	"os"
	"path/filepath"

	"heracles/backend/logging"
)

// NewStaticSiteHandler serves the built frontend (frontend/dist/ after `npm
// run build`) at "/". A request for a path that is not a real file under dir
// falls back to index.html, so the SPA's client-side router receives the
// request instead of a 404. When dir is empty, does not exist, or has no
// index.html, it serves a short explanatory message instead of the site, so
// an API-only deployment (or one with an incomplete build) still starts
// cleanly with no working frontend build present.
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
	return "/", http.FileServer(spaFileSystem{http.Dir(dir)})
}

// spaFileSystem serves index.html for a path with no file, so the SPA's
// router gets the request instead of a 404. http.Dir's Open already refuses
// a path escaping the root, and a directory is left to FileServer, which
// serves its index.html itself.
type spaFileSystem struct {
	http.FileSystem
}

// Open implements http.FileSystem.
func (fs spaFileSystem) Open(name string) (http.File, error) {
	f, err := fs.FileSystem.Open(name)
	if err != nil {
		if os.IsNotExist(err) {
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
