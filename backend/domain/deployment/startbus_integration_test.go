//go:build integration

package deployment

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"heracles/backend/domain/medium/signalloop"
	"heracles/backend/schema"
)

// startedSignalBus serves a signal front with no signals, its start instant
// already set, and returns its socket's directory: a runner node waits on that front for
// the scenario's start instant before its first step. The front stops when
// the test ends.
func startedSignalBus(t *testing.T) string {
	t.Helper()
	// World-traversable, as the session makes it: the runner is unprivileged
	busDir := t.TempDir()
	if err := os.Chmod(busDir, 0o755); err != nil { // #nosec G302 -- the session's own bus directory mode.
		t.Fatal(err)
	}
	socketPath := filepath.Join(busDir, "signalloop.sock")
	sigMgr := signalloop.Build(&schema.Scenario{}, socketPath, 64)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() { _ = sigMgr.Run(ctx) }()
	waitUntil(t, "bus front listening", func() bool {
		_, err := os.Stat(socketPath)
		return err == nil
	})
	if _, _, err := sigMgr.StartNodes(context.Background(), nil, 0, 0); err != nil {
		t.Fatalf("StartNodes: %v", err)
	}
	return busDir
}
