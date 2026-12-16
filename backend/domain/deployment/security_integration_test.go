//go:build integration

package deployment

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strconv"
	"testing"
	"time"

	"heracles/backend/adapters/docker"
	"heracles/backend/schema"
)

// runCaptureAndCheckAlive execs tcpdump inside containerID and reports
// whether it is still running (blocked past its own startup, in particular
// past any privilege-drop attempt) after a short deadline -- a process that
// exits on its own within the deadline failed at startup; one still running
// got past it. It does not depend on a real packet ever arriving on lo,
// since tcpdump's privilege-drop happens synchronously at startup, before it
// ever blocks waiting to capture one.
func runCaptureAndCheckAlive(t *testing.T, containerID string) (stillRunning bool, output string) {
	t.Helper()
	// #nosec G204 -- fixed args, a test-only exec into the container.
	cmd := exec.Command("docker", "exec", containerID, "tcpdump", "-i", "lo", "-w", "/tmp/t.pcap")
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	if err := cmd.Start(); err != nil {
		return false, err.Error()
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return false, fmt.Sprintf("%s (exited: %v)", buf.String(), err)
	case <-time.After(2 * time.Second):
		_ = cmd.Process.Kill()
		<-done
		return true, buf.String()
	}
}

// TestTcpdumpRequiresItsDocumentedCapabilities is a Tier-4 test for the
// capability gap of generic linux/kali nodes: tcpdump only works with the full capability set
// wireshark.yaml already grants (NET_RAW, NET_ADMIN, CHOWN, FOWNER,
// DAC_OVERRIDE, SETUID, SETGID) -- not with NET_RAW alone (linux.yaml's own
// default, see nodes/endpoints/linux.yaml), because the Debian package drops
// privileges to a dedicated "tcpdump" user right after opening the capture,
// which needs SETUID/SETGID/CHOWN/FOWNER/DAC_OVERRIDE the container does not
// have by default (every node drops every capability unless CapAdd grants it
// back, see security.go's secureCapDrop). Deploys the SAME image (one build)
// as two containers differing only in Security.CapAdd, and checks tcpdump
// exits immediately on one (privilege drop failure) and stays running on the
// other (privilege drop succeeded, now blocked capturing) -- the concrete,
// automated proof behind the package_catalog `requires_cap` warning the GUI
// now shows for this exact package
// (frontend/src/features/scenarios/canvas/config/tabs/ContainerTab.tsx).
//
// Needs Docker only, not root: neither node has a link, so this never calls
// ethernet.Manager.Attach (the netlink/netns operation that needs
// CAP_NET_ADMIN) -- only container creation, which needs Docker socket
// access.
func TestTcpdumpRequiresItsDocumentedCapabilities(t *testing.T) {
	cli, err := docker.New(2 * time.Second)
	if err != nil {
		t.Skipf("docker unavailable: %v", err)
	}
	defer func() { _ = cli.Close() }()
	ctx := context.Background()
	if err := cli.Ping(ctx); err != nil {
		t.Skipf("docker daemon unreachable: %v", err)
	}

	suffix := strconv.FormatInt(time.Now().UnixNano(), 10)
	underName := "heraclestcpu" + suffix
	overName := "heraclestcpo" + suffix

	img := &schema.ImageSource{Packages: &schema.ImagePackages{Base: "debian:12-slim", Apt: []string{"tcpdump"}}}
	underNode := schema.Node{
		Name: underName, Runtime: schema.RuntimeImage, Image: img, Cmd: []string{"sleep", "600"},
		Security: &schema.ContainerSecurity{CapAdd: []schema.Capability{schema.CapabilityNetRaw}},
	}
	overNode := schema.Node{
		Name: overName, Runtime: schema.RuntimeImage, Image: img, Cmd: []string{"sleep", "600"},
		Security: &schema.ContainerSecurity{CapAdd: []schema.Capability{
			schema.CapabilityNetRaw, schema.CapabilityNetAdmin, schema.CapabilityChown,
			schema.CapabilityFowner, schema.CapabilityDacOverride, schema.CapabilitySetuid,
			schema.CapabilitySetgid,
		}},
	}

	mgr := NewManager(cli, testScenarioID, itestConfig(itestImage, runnerDir(t), "", "", ""))
	// Each node's derived image is tagged by its own node name plus a content
	// hash (imagePlan's repo is per-node, not shared even for identical
	// Packages specs) -- both need their own cleanup.
	for _, n := range []schema.Node{underNode, overNode} {
		derivedRef, _, err := mgr.imagePlan(n)
		if err != nil {
			t.Fatalf("imagePlan(%s): %v", n.Name, err)
		}
		defer func() {
			// #nosec G204 -- test-only cleanup of a resolved, hash-tagged image.
			_ = exec.CommandContext(ctx, "docker", "rmi", "-f", derivedRef).Run()
		}()
	}

	layout := Layout{SpecDir: t.TempDir()}
	nodes := []schema.Node{underNode, overNode}
	if err := mgr.Deploy(ctx, nodes, nil, nil, layout, nil); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	defer func() {
		if err := mgr.Teardown(ctx); err != nil {
			t.Errorf("Teardown nodes: %v", err)
		}
	}()

	underID, ok := mgr.ContainerID(underName)
	if !ok {
		t.Fatal("under-provisioned container id not found after deploy")
	}
	overID, ok := mgr.ContainerID(overName)
	if !ok {
		t.Fatal("fully-provisioned container id not found after deploy")
	}

	if running, out := runCaptureAndCheckAlive(t, underID); running {
		t.Errorf("tcpdump kept running with only NET_RAW granted, want it to fail immediately on privilege drop (the documented gap):\n%s", out)
	}
	if running, out := runCaptureAndCheckAlive(t, overID); !running {
		t.Errorf("tcpdump exited immediately even with the full documented capability set, want it to stay running (privilege drop should succeed):\n%s", out)
	}
}
