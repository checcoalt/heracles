package orchestration

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"heracles/backend/logging"
	"heracles/backend/orchestration/events"
)

// The deploy log's place under a scenario's directory, and its modes.
const (
	deployLogRel = "var/deploy.log"
	// varDirPerm matches the mode the session gives var/ for its signal bus.
	varDirPerm    = 0o755
	deployLogPerm = 0o600
)

// ErrDeployLogNotFound is returned by DownloadDeployLog when the scenario was
// never deployed.
var ErrDeployLogNotFound = errors.New("deploy log not found")

// DownloadDeployLog returns the events of id's last deploy, from its first to the
// end of its run or, while it runs, to the latest, as var/deploy.log keeps them.
func (o *Orchestrator) DownloadDeployLog(ctx context.Context, id string) ([]events.Event, error) {
	dir, err := o.sources.Repo().Dir(id)
	if err != nil {
		return nil, err
	}
	return readDeployLog(ctx, dir)
}

// createDeployLog starts scenarioDir's var/deploy.log for a deploy, creating var/
// when missing. It is a new file, so whoever still reads the last one reads it
// whole.
func createDeployLog(ctx context.Context, scenarioDir string) (*os.File, error) {
	path := filepath.Join(scenarioDir, deployLogRel)
	logging.Trace(ctx, nil, "create deploy log", "path", path)
	// #nosec G301 -- var/ also holds the signal bus socket, created with this mode.
	if err := os.MkdirAll(filepath.Dir(path), varDirPerm); err != nil {
		return nil, fmt.Errorf("create deploy log dir: %w", err)
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("remove the last deploy log: %w", err)
	}
	// #nosec G304 -- the path is the scenario's own var/deploy.log.
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, deployLogPerm)
	if err != nil {
		return nil, fmt.Errorf("create deploy log: %w", err)
	}
	return f, nil
}

// readDeployLog returns the events of scenarioDir's var/deploy.log, or
// ErrDeployLogNotFound without one.
func readDeployLog(ctx context.Context, scenarioDir string) ([]events.Event, error) {
	path := filepath.Join(scenarioDir, deployLogRel)
	logging.Trace(ctx, nil, "read deploy log", "path", path)
	f, err := os.Open(path) // #nosec G304 -- the path is the scenario's own var/deploy.log.
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrDeployLogNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("open deploy log: %w", err)
	}
	defer func() { _ = f.Close() }()
	out, err := events.ReadLog(f)
	if err != nil {
		return nil, fmt.Errorf("read deploy log: %w", err)
	}
	return out, nil
}
