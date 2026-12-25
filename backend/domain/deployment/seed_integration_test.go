//go:build integration

package deployment

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"heracles/backend/adapters/docker"
	"heracles/backend/schema"
)

// TestSeedFileLifecycle is a Tier-4 test for seed files through the real
// docker client: a scenario file is seeded into a container whose process
// runs as an unprivileged user, who can rewrite it; a restart (same
// container) keeps the change, and a redeploy (new container) brings back the
// author's file. Needs Docker only; it skips when Docker is unavailable.
func TestSeedFileLifecycle(t *testing.T) {
	cli, err := docker.New(2 * time.Second)
	if err != nil {
		t.Skipf("docker unavailable: %v", err)
	}
	defer func() { _ = cli.Close() }()
	ctx := context.Background()
	if _, _, err := cli.ServerInfo(ctx); err != nil {
		t.Skipf("docker daemon unreachable: %v", err)
	}

	scenarioID := fmt.Sprintf("seed%d", time.Now().UnixNano())
	defer func() {
		if _, err := cli.RemoveByLabels(context.Background(), map[string]string{docker.HomeLabel: itestHome, docker.ScenarioLabel: scenarioID}); err != nil {
			t.Errorf("final sweep: %v", err)
		}
	}()

	// The author's notebook in the scenario's src/
	src := t.TempDir()
	const authored = "# notebook v0\n"
	if err := os.MkdirAll(filepath.Join(src, "files"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "files", "notebook.md"), []byte(authored), 0o644); err != nil {
		t.Fatal(err)
	}

	m := NewManager(cli, scenarioID, itestConfig(itestImage, runnerDir(t), "", "", ""))
	nodes := []schema.Node{{
		Name:      "agent",
		Runtime:   schema.RuntimeImage,
		Image:     &schema.ImageSource{Ref: "alpine:3.20"},
		Cmd:       []string{"sleep", "300"},
		Security:  &schema.ContainerSecurity{User: "1000:1000"},
		SeedFiles: []schema.SeedFile{{Src: "files/notebook.md", Dst: "/home/agent/notebook.md"}},
	}}
	layout := Layout{SrcDir: src, SpecDir: t.TempDir()}
	if err := m.Deploy(ctx, nodes, nil, nil, layout, quiet); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	defer func() {
		if err := m.Teardown(context.Background()); err != nil {
			t.Errorf("Teardown: %v", err)
		}
	}()

	// read returns the notebook as the container's own user sees it
	read := func(t *testing.T) string {
		t.Helper()
		id, _ := m.ContainerID("agent")
		code, out, err := cli.Exec(ctx, id, []string{"cat", "/home/agent/notebook.md"})
		if err != nil || code != 0 {
			t.Fatalf("cat notebook: exit %d, %v: %s", code, err, out)
		}
		return out
	}

	if got := read(t); got != authored {
		t.Fatalf("seeded notebook = %q, want %q", got, authored)
	}

	// The unprivileged process can write its own copy
	id, _ := m.ContainerID("agent")
	if code, out, err := cli.Exec(ctx, id, []string{"sh", "-c", "echo learned >> /home/agent/notebook.md"}); err != nil || code != 0 {
		t.Fatalf("write notebook as uid 1000: exit %d, %v: %s", code, err, out)
	}
	changed := authored + "learned\n"
	if got := read(t); got != changed {
		t.Fatalf("notebook after write = %q, want %q", got, changed)
	}

	// A restart keeps the change: same container, same writable layer
	if err := cli.Restart(ctx, id); err != nil {
		t.Fatalf("Restart: %v", err)
	}
	if got := read(t); got != changed {
		t.Fatalf("notebook after restart = %q, want the change kept", got)
	}

	// A redeploy restores the author's file: a new container
	if _, err := m.RedeployNode(ctx, nodes[0], nodes, nil, nil, layout); err != nil {
		t.Fatalf("RedeployNode: %v", err)
	}
	if got := read(t); got != authored {
		t.Fatalf("notebook after redeploy = %q, want the author's %q", got, authored)
	}
}
