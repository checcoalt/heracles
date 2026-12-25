package orchestration

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"heracles/backend/adapters/docker"
	"heracles/backend/orchestration/session"
)

// daemonlessDeployer is a recordingDeployer whose Docker Manager calls go
// to a real Docker client with no daemon behind its socket, so they fail
// with the SDK's own errors.
type daemonlessDeployer struct {
	*recordingDeployer
	client *docker.Client
}

func (d daemonlessDeployer) HostInventory(ctx context.Context) (docker.HostInventory, error) {
	return d.client.HostInventory(ctx)
}

func (d daemonlessDeployer) Prune(ctx context.Context, kind docker.ResourceKind) (docker.PruneResult, error) {
	return d.client.Prune(ctx, kind)
}

func (d daemonlessDeployer) RemoveResource(ctx context.Context, kind docker.ResourceKind, id string) error {
	return d.client.RemoveResource(ctx, kind, id)
}

// dockerManagerCalls returns every Docker Manager operation of o by name.
func dockerManagerCalls(ctx context.Context, o *Orchestrator) map[string]func() error {
	return map[string]func() error{
		"ListDockerResources":  func() error { _, err := o.ListDockerResources(ctx); return err },
		"PruneDocker":          func() error { _, err := o.PruneDocker(ctx, DockerImages); return err },
		"RemoveDockerResource": func() error { return o.RemoveDockerResource(ctx, DockerImages, "abc") },
	}
}

// TestDockerManagerMarksAnUnreachableDaemon checks every Docker Manager
// operation reports a daemon that cannot be reached as session.ErrDockerUnreachable,
// keeping the SDK's error under it.
func TestDockerManagerMarksAnUnreachableDaemon(t *testing.T) {
	t.Setenv("DOCKER_HOST", "unix://"+filepath.Join(t.TempDir(), "absent.sock"))
	client, err := docker.New(time.Second)
	if err != nil {
		t.Fatalf("docker.New: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	root := t.TempDir()
	cfg := testOrchConfig(root)
	dep := daemonlessDeployer{recordingDeployer: &recordingDeployer{}, client: client}
	o := newOrch(cfg, filepath.Join(root, "config.toml"), Adapters{Deployer: dep, Linker: &recordingLinker{}}, testCoordinator(t, cfg), slog.New(slog.DiscardHandler))
	for name, call := range dockerManagerCalls(context.Background(), o) {
		err := call()
		if !errors.Is(err, session.ErrDockerUnreachable) || !docker.DaemonUnreachable(err) {
			t.Errorf("%s without a daemon = %v, want session.ErrDockerUnreachable over the SDK's error", name, err)
		}
	}
}

// TestDockerManagerKeepsOtherFailures checks a failure of a daemon that
// answered, and a cancelled call, are not taken for an unreachable daemon.
func TestDockerManagerKeepsOtherFailures(t *testing.T) {
	boom := errors.New("driver failure")
	dep := &recordingDeployer{inventoryErr: boom, pruneErr: context.Canceled, removeResourceErr: boom}
	root := t.TempDir()
	cfg := testOrchConfig(root)
	o := newOrch(cfg, filepath.Join(root, "config.toml"), Adapters{Deployer: dep, Linker: &recordingLinker{}}, testCoordinator(t, cfg), slog.New(slog.DiscardHandler))
	for name, call := range dockerManagerCalls(context.Background(), o) {
		if err := call(); errors.Is(err, session.ErrDockerUnreachable) {
			t.Errorf("%s = %v, want it not marked as an unreachable daemon", name, err)
		}
	}
	if _, err := o.ListDockerResources(context.Background()); !errors.Is(err, boom) {
		t.Fatalf("ListDockerResources = %v, want the daemon's own error", err)
	}
	if _, err := o.PruneDocker(context.Background(), DockerImages); !errors.Is(err, context.Canceled) {
		t.Fatalf("PruneDocker = %v, want the context's error", err)
	}
}
