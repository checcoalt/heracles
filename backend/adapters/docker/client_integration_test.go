//go:build integration

package docker

import (
	"context"
	"io"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestDeployLifecycleIntegration exercises the real daemon path: it deploys a
// container, then stops and removes it. It needs a running Docker daemon and is
// excluded from the standard gate by the `integration` build tag (so it never
// runs in the coverage pass). Teardown is guaranteed via defer even on failure,
// so no container is left behind.
func TestDeployLifecycleIntegration(t *testing.T) {
	c, err := New(2 * time.Second)
	if err != nil {
		t.Fatalf("New(2 * time.Second) = %v", err)
	}
	defer func() { _ = c.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	if _, _, err := c.ServerInfo(ctx); err != nil {
		t.Skipf("docker daemon not reachable: %v", err)
	}

	spec := ContainerSpec{
		Name:  "heracles-it-node",
		Image: "alpine:latest",
		Cmd:   []string{"sleep", "30"},
	}
	// Free the name in case a previous run was interrupted before teardown.
	_ = c.Remove(ctx, spec.Name)

	id, err := c.Deploy(ctx, spec)
	if err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	// Teardown: force-remove with a fresh context so it runs even if ctx expired.
	defer func() {
		if err := c.Remove(context.Background(), id); err != nil {
			t.Errorf("Remove() = %v", err)
		}
	}()
	if id == "" {
		t.Fatal("Deploy() returned an empty container ID")
	}

	// The running container must expose a network namespace on the host.
	started, err := c.Inspect(ctx, id)
	if err != nil {
		t.Fatalf("Inspect() = %v", err)
	}
	ns := started.Netns
	if !strings.HasPrefix(ns, "/proc/") {
		t.Fatalf("namespace = %q, want a /proc/<pid>/ns/net path", ns)
	}
	if _, err := os.Stat(ns); err != nil {
		t.Fatalf("namespace path %q does not exist: %v", ns, err)
	}

	// A pause freezes the container in place: same namespace, no exit
	if err := c.Pause(ctx, id); err != nil {
		t.Fatalf("Pause() = %v", err)
	}
	if st, err := c.Inspect(ctx, id); err != nil || st.State != StatusPaused || st.Netns != ns {
		t.Fatalf("Inspect() after Pause = %+v, %v; want paused, in the same namespace", st, err)
	}
	waitCtx, waitCancel := context.WithTimeout(ctx, time.Second)
	if _, err := c.Wait(waitCtx, id); err == nil {
		t.Fatal("Wait() on a frozen container returned an exit")
	}
	waitCancel()
	if err := c.Unpause(ctx, id); err != nil {
		t.Fatalf("Unpause() = %v", err)
	}
	if after, err := c.Inspect(ctx, id); err != nil || after.Netns != ns {
		t.Fatalf("Inspect() after a pause = %+v, %v; want namespace %q", after, err, ns)
	}

	// A frozen container can be stopped directly; the domain unpauses first anyway
	if err := c.Pause(ctx, id); err != nil {
		t.Fatalf("second Pause() = %v", err)
	}
	if err := c.Stop(ctx, id); err != nil {
		t.Fatalf("Stop() of a paused container = %v", err)
	}
}

// TestDeviceGroupAddIntegration checks against the real daemon the two facts
// the hardware-in-the-loop permission model rests on: a mapped device keeps
// its host owner group inside the container (what the domain's daemon-side
// probe reads with stat), and GroupAdd makes an unprivileged user a member of
// a numeric group the image does not name. /dev/null is used because every
// daemon host has it; its group is root's (0).
func TestDeviceGroupAddIntegration(t *testing.T) {
	c, err := New(2 * time.Second)
	if err != nil {
		t.Fatalf("New() = %v", err)
	}
	defer func() { _ = c.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if _, _, err := c.ServerInfo(ctx); err != nil {
		t.Skipf("docker daemon not reachable: %v", err)
	}

	spec := ContainerSpec{
		Name:        "heracles-it-device-group",
		Image:       "alpine:latest",
		User:        "1000:1000",
		GroupAdd:    []string{"4242"},
		Devices:     []string{"/dev/null:/dev/heracles-probe"},
		Entrypoint:  []string{"sh", "-c", "id -G; stat -L -c %g /dev/heracles-probe"},
		NetworkName: "none",
	}
	_ = c.Remove(ctx, spec.Name)
	id, err := c.Deploy(ctx, spec)
	if err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	defer func() {
		if err := c.Remove(context.Background(), id); err != nil {
			t.Errorf("Remove() = %v", err)
		}
	}()

	if code, err := c.Wait(ctx, id); err != nil || code != 0 {
		t.Fatalf("Wait() = %d, %v, want a clean exit", code, err)
	}
	rc, err := c.Logs(ctx, id, false, 10)
	if err != nil {
		t.Fatalf("Logs() = %v", err)
	}
	defer func() { _ = rc.Close() }()
	out, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("read logs: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) != 2 {
		t.Fatalf("output = %q, want the groups line and the device gid line", out)
	}
	if !slices.Contains(strings.Fields(lines[0]), "4242") {
		t.Errorf("groups = %q, want the supplementary gid 4242", lines[0])
	}
	if lines[1] != "0" {
		t.Errorf("device gid = %q, want /dev/null's host group 0", lines[1])
	}
}
