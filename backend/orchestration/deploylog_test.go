package orchestration

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// writeDeployLog writes content as dir's var/deploy.log.
func writeDeployLog(t *testing.T, dir, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, "var"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, deployLogRel), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestOpenDeployLogReadsIt checks the deploy log opens with its content.
func TestOpenDeployLogReadsIt(t *testing.T) {
	dir := t.TempDir()
	writeDeployLog(t, dir, "hello")
	rc, err := openDeployLog(t.Context(), dir)
	if err != nil {
		t.Fatalf("openDeployLog: %v", err)
	}
	defer func() { _ = rc.Close() }()
	got, err := io.ReadAll(rc)
	if err != nil || string(got) != "hello" {
		t.Fatalf("content = %q, %v; want hello", got, err)
	}
}

// TestOpenDeployLogMissingOrNotPlain checks a scenario never deployed, a
// log replaced by a symlink and a log that is a directory have no deploy log
// to open.
func TestOpenDeployLogMissingOrNotPlain(t *testing.T) {
	if _, err := openDeployLog(t.Context(), t.TempDir()); !errors.Is(err, ErrDeployLogNotFound) {
		t.Fatalf("never deployed: err = %v, want ErrDeployLogNotFound", err)
	}

	linked := t.TempDir()
	if err := os.MkdirAll(filepath.Join(linked, "var"), 0o755); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(outside, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(linked, deployLogRel)); err != nil {
		t.Fatal(err)
	}
	if _, err := openDeployLog(t.Context(), linked); !errors.Is(err, ErrDeployLogNotFound) {
		t.Fatalf("symlink: err = %v, want ErrDeployLogNotFound", err)
	}

	directory := t.TempDir()
	if err := os.MkdirAll(filepath.Join(directory, deployLogRel), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := openDeployLog(t.Context(), directory); !errors.Is(err, ErrDeployLogNotFound) {
		t.Fatalf("directory: err = %v, want ErrDeployLogNotFound", err)
	}
}

// TestDownloadDeployLogClosesOnContextCancel checks a cancelled ctx
// unblocks/closes the returned reader even if the caller never reads or
// closes it itself, so a client disconnect does not leak an open file.
func TestDownloadDeployLogClosesOnContextCancel(t *testing.T) {
	dir := t.TempDir()
	writeDeployLog(t, dir, "hello")
	rc, err := openDeployLog(t.Context(), dir)
	if err != nil {
		t.Fatalf("openDeployLog: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	wrapped := closeOnDone(ctx, rc)
	cancel()

	deadline := time.After(time.Second)
	for {
		if _, err := wrapped.Read(make([]byte, 1)); err != nil {
			break
		}
		select {
		case <-deadline:
			t.Fatal("reader was never closed after context cancellation")
		case <-time.After(time.Millisecond):
		}
	}
}

// TestDeployLogThroughTheOrchestrator checks a deploy's log is downloadable
// after its teardown, and a scenario never deployed has none.
func TestDeployLogThroughTheOrchestrator(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", "id: demo\nnodes: []\n")
	writeScenario(t, root, "idle", "id: idle\nnodes: []\n")
	o := newTestOrch(t, root, &recordingDeployer{}, &recordingLinker{})
	ctx := context.Background()
	if _, err := o.Deploy(ctx, "demo", revisionFor(o, "demo"), true); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	if err := destroy(ctx, o); err != nil {
		t.Fatalf("Destroy: %v", err)
	}
	rc, err := o.DownloadDeployLog(ctx, "demo")
	if err != nil {
		t.Fatalf("DownloadDeployLog: %v", err)
	}
	got, err := io.ReadAll(rc)
	_ = rc.Close()
	if err != nil || len(got) == 0 {
		t.Fatalf("deploy log = %q, %v; want the deploy's lines", got, err)
	}
	if _, err := o.DownloadDeployLog(ctx, "idle"); !errors.Is(err, ErrDeployLogNotFound) {
		t.Fatalf("DownloadDeployLog(idle) = %v, want ErrDeployLogNotFound", err)
	}
}
