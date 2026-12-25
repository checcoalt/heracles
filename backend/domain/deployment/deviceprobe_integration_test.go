//go:build integration

package deployment

import (
	"strings"
	"testing"
	"time"

	"heracles/backend/adapters/docker"
)

// TestDeviceProbeAgainstTheDaemon checks what the daemon really answers for a
// device it can hand to a container and for one its host lacks. /dev/null
// stands for a device that is there; its group is root's, which no node may join.
func TestDeviceProbeAgainstTheDaemon(t *testing.T) {
	cli, err := docker.New(2 * time.Second)
	if err != nil {
		t.Skipf("docker unavailable: %v", err)
	}
	defer func() { _ = cli.Close() }()
	ctx := t.Context()
	if _, _, err := cli.ServerInfo(ctx); err != nil {
		t.Skipf("docker daemon unreachable: %v", err)
	}
	const image = "alpine:3.20"
	probe := NewDeviceProbe(cli, itestHome, 64, 10*time.Second)
	if err := probe.Present(ctx, image, "/dev/null"); err != nil {
		t.Errorf("Present(/dev/null) = %v", err)
	}
	if _, err := probe.Group(ctx, image, "/dev/null"); err == nil || !strings.Contains(err.Error(), "group 0") {
		t.Errorf("Group(/dev/null) = %v, want the root group refused", err)
	}
	if err := probe.Present(ctx, image, "/dev/heracles-absent"); err == nil || !strings.Contains(err.Error(), "no such file") {
		t.Errorf("Present(absent) = %v, want the daemon to say it is missing", err)
	}
}
