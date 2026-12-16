package session

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"heracles/backend/adapters/docker"
)

// TestDockerError checks only a daemon that could not be reached is marked,
// once, over its own error; nil and any other error pass unchanged.
func TestDockerError(t *testing.T) {
	t.Setenv("DOCKER_HOST", "unix://"+filepath.Join(t.TempDir(), "absent.sock"))
	client, err := docker.New(time.Second)
	if err != nil {
		t.Fatalf("docker.New: %v", err)
	}
	defer func() { _ = client.Close() }()
	unreachable := fmt.Errorf("deploy nodes: %w", client.Ping(context.Background()))

	if got := DockerError(nil); got != nil {
		t.Errorf("DockerError(nil) = %v, want nil", got)
	}
	refused := errors.New("conflict: container name in use")
	if got := DockerError(refused); got != refused { //nolint:errorlint // the same value must pass through
		t.Errorf("DockerError(refusal) = %v, want it unchanged", got)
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
