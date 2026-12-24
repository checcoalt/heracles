//go:build integration

package deployment

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"heracles/backend/domain/medium"
	"heracles/backend/domain/medium/signalloop"
	"heracles/backend/schema"
)

// startedSignalBus serves a signal front with no signals, its start instant
// already set, and returns the bus mount of every node in nodes that runs
// the runner, as the session would: a runner node waits on that front for
// the scenario's start instant before its first step. The front stops when
// the test ends.
func startedSignalBus(t *testing.T, nodes []schema.Node) map[string][]medium.Mount {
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
	mounts := make(map[string][]medium.Mount, len(nodes))
	for _, n := range nodes {
		mounts[n.Name] = sigMgr.GuestMounts(n)
	}
	return mounts
}
