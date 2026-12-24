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

func (d daemonlessDeployer) Prune(ctx context.Context, kind string) (docker.PruneResult, error) {
	return d.client.Prune(ctx, kind)
}

func (d daemonlessDeployer) Remove(ctx context.Context, id string) error {
	return d.client.Remove(ctx, id)
}

func (d daemonlessDeployer) RemoveImage(ctx context.Context, id string, force bool) error {
	return d.client.RemoveImage(ctx, id, force)
}

func (d daemonlessDeployer) RemoveVolume(ctx context.Context, name string) error {
	return d.client.RemoveVolume(ctx, name)
}

func (d daemonlessDeployer) RemoveNetwork(ctx context.Context, id string) error {
	return d.client.RemoveNetwork(ctx, id)
}

// dockerManagerCalls returns every Docker Manager operation of o by name.
func dockerManagerCalls(ctx context.Context, o *Orchestrator) map[string]func() error {
	return map[string]func() error{
		"ListDockerResources":   func() error { _, err := o.ListDockerResources(ctx); return err },
		"PruneDocker":           func() error { _, err := o.PruneDocker(ctx, DockerImages); return err },
		"RemoveDockerContainer": func() error { return o.RemoveDockerContainer(ctx, "abc") },
		"RemoveDockerImage":     func() error { return o.RemoveDockerImage(ctx, "abc") },
		"RemoveDockerVolume":    func() error { return o.RemoveDockerVolume(ctx, "data") },
		"RemoveDockerNetwork":   func() error { return o.RemoveDockerNetwork(ctx, "n1") },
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
	o := New(cfg, filepath.Join(root, "config.toml"), Adapters{Deployer: dep, Linker: &recordingLinker{}}, testCoordinator(t, cfg), slog.New(slog.DiscardHandler))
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
	boom := errors.New("conflict: image is being used by a running container")
	dep := &recordingDeployer{inventoryErr: boom, pruneErr: context.Canceled, removeErr: boom, removeImageErr: boom}
	root := t.TempDir()
	cfg := testOrchConfig(root)
	o := New(cfg, filepath.Join(root, "config.toml"), Adapters{Deployer: dep, Linker: &recordingLinker{}}, testCoordinator(t, cfg), slog.New(slog.DiscardHandler))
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
