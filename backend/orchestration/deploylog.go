package orchestration

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"

	"heracles/backend/logging"
)

// The deploy log's place under a scenario's directory, and its modes.
const (
	deployLogRel = "var/deploy.log"
	// varDirPerm matches the mode the session gives var/ for its signal bus.
	varDirPerm    = 0o755
	deployLogPerm = 0o600
)

// ErrDeployLogNotFound is returned by DownloadDeployLog when the scenario
// has no deploy log: never built or deployed, or the file is not a plain
// one.
var ErrDeployLogNotFound = errors.New("deploy log not found")

// DownloadDeployLog opens id's var/deploy.log, the log of its latest build
// or deploy, whether or not it is running. The caller closes the reader.
func (o *Orchestrator) DownloadDeployLog(ctx context.Context, id string) (io.ReadCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	dir, err := o.sources.Repo().Dir(id)
	if err != nil {
		return nil, err
	}
	return openDeployLog(ctx, dir)
}

// createDeployLog starts scenarioDir's var/deploy.log afresh for a build or
// a deploy, creating var/ when missing. It never writes through a symlink,
// and appends, so a log truncated by a later build while a deploy still
// writes it gets no run of NUL bytes.
func createDeployLog(ctx context.Context, scenarioDir string) (*os.File, error) {
	path := filepath.Join(scenarioDir, deployLogRel)
	logging.Trace(ctx, nil, "create deploy log", "path", path)
	// #nosec G301 -- var/ also holds the signal bus socket, created with this mode.
	if err := os.MkdirAll(filepath.Dir(path), varDirPerm); err != nil {
		return nil, fmt.Errorf("create deploy log dir: %w", err)
	}
	// #nosec G304 -- the path is the scenario's own var/deploy.log.
	f, err := os.OpenFile(path, os.O_TRUNC|os.O_CREATE|os.O_WRONLY|os.O_APPEND|syscall.O_NOFOLLOW, deployLogPerm)
	if err != nil {
		return nil, fmt.Errorf("create deploy log: %w", err)
	}
	return f, nil
}

// openDeployLog opens scenarioDir's var/deploy.log for reading. A missing
// log, or one replaced by a symlink or anything but a plain file, is
// ErrDeployLogNotFound.
func openDeployLog(ctx context.Context, scenarioDir string) (io.ReadCloser, error) {
	path := filepath.Join(scenarioDir, deployLogRel)
	logging.Trace(ctx, nil, "open deploy log", "path", path)
	// Open without following a symlink, then check the opened file itself
	// #nosec G304 -- the path is the scenario's own var/deploy.log.
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ELOOP) {
			return nil, ErrDeployLogNotFound
		}
		return nil, fmt.Errorf("open deploy log: %w", err)
	}
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() {
		_ = f.Close()
		return nil, ErrDeployLogNotFound
	}
	return f, nil
}
