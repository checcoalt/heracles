package session

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"heracles/backend/adapters/docker"

	cerrdefs "github.com/containerd/errdefs"
)

// TestDockerError checks a daemon that could not be reached and one that
// refused are marked, once, over their own error; nil and any other error pass
// unchanged.
func TestDockerError(t *testing.T) {
	t.Setenv("DOCKER_HOST", "unix://"+filepath.Join(t.TempDir(), "absent.sock"))
	client, err := docker.New(time.Second)
	if err != nil {
		t.Fatalf("docker.New: %v", err)
	}
	defer func() { _ = client.Close() }()
	_, _, down := client.ServerInfo(context.Background())
	unreachable := fmt.Errorf("deploy nodes: %w", down)

	if got := DockerError(nil); got != nil {
		t.Errorf("DockerError(nil) = %v, want nil", got)
	}
	other := errors.New("no space left on device")
	if got := DockerError(other); got != other { //nolint:errorlint // the same value must pass through
		t.Errorf("DockerError(other) = %v, want it unchanged", got)
	}
	inUse := fmt.Errorf("remove image x: %w", cerrdefs.ErrConflict)
	refused := DockerError(inUse)
	if !errors.Is(refused, ErrDockerRefused) || !errors.Is(refused, inUse) || errors.Is(refused, ErrDockerUnreachable) {
		t.Errorf("DockerError(conflict) = %v, want ErrDockerRefused over it", refused)
	}
	if again := DockerError(refused); again != refused { //nolint:errorlint // the same value must pass through
		t.Errorf("DockerError(refused) = %q, want it marked once", again)
	}
	if got := DockerError(context.Canceled); errors.Is(got, ErrDockerUnreachable) {
		t.Errorf("DockerError(context.Canceled) = %v, want it unmarked", got)
	}
	marked := DockerError(unreachable)
	if !errors.Is(marked, ErrDockerUnreachable) || !errors.Is(marked, unreachable) {
		t.Fatalf("DockerError(unreachable) = %v, want ErrDockerUnreachable over the SDK's error", marked)
	}
	if want := ErrDockerUnreachable.Error() + ": deploy nodes: "; len(marked.Error()) < len(want) || marked.Error()[:len(want)] != want {
		t.Errorf("DockerError(unreachable) = %q, want it to start with %q", marked, want)
	}
	wrapped := fmt.Errorf("scenario: %w", marked)
	if again := DockerError(wrapped); again != wrapped { //nolint:errorlint // the same value must pass through
		t.Errorf("DockerError(marked) = %q, want it marked once", again)
	}
}
