package storage

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"heracles/backend/domain/scenario"
)

// referencesFixture writes scenario demo, whose nodes name files/plc/run.sh
// directly and through their type and hold a secret, and returns its repository
// and src/.
func referencesFixture(t *testing.T) (*Repository, string) {
	t.Helper()
	root := t.TempDir()
	src := filepath.Join(root, "demo", "src")
	writeNested(t, filepath.Join(src, "scenario.yaml"), `id: demo
nodes:
  - {name: a, image: "box:1", env: ["TOKEN=t0k"], seed_files: [{src: files/plc/run.sh, dst: /run.sh}]}
  - {name: b, type: box}
annotations:
  - {id: p, kind: image, path: files/plc/panel.png}
`)
	writeNested(t, filepath.Join(src, "nodes", "box.yaml"), "image: \"box:1\"\nbinds: [\"files/plc/run.sh:/run.sh:ro\"]\n")
	writeNested(t, filepath.Join(src, "files", "plc", "run.sh"), "#!/bin/sh\n")
	writeNested(t, filepath.Join(src, "files", "notes.txt"), "x")
	return NewRepository(root, t.TempDir(), t.TempDir(), nil), src
}

// TestRenameFileUpdatesWhatNamesIt checks the nodes, their type and a picture
// follow a renamed folder, and the scenario keeps its secrets.
func TestRenameFileUpdatesWhatNamesIt(t *testing.T) {
	r, _ := referencesFixture(t)
	if err := r.RenameFile(t.Context(), "demo", "files/plc", "files/unit/plc"); err != nil {
		t.Fatalf("RenameFile: %v", err)
	}
	sc, err := r.Load(t.Context(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	if got := sc.Nodes[0].SeedFiles[0].Src; got != "files/unit/plc/run.sh" {
		t.Errorf("the node's seed file = %q", got)
	}
	if got := sc.Types[0].Node.Binds[0]; got != "files/unit/plc/run.sh:/run.sh:ro" {
		t.Errorf("the type's bind = %q", got)
	}
	if b := sc.Nodes[1]; len(b.Binds) != 1 || b.Binds[0] != sc.Types[0].Node.Binds[0] || len(b.Configured) != 0 {
		t.Errorf("the node of the type = %q, configured %q; want its default", b.Binds, b.Configured)
	}
	if got := sc.Annotations[0].Path; got != "files/unit/plc/panel.png" {
		t.Errorf("the picture = %q", got)
	}
	if got := sc.Nodes[0].Env[0]; got != "TOKEN=t0k" {
		t.Errorf("the node's secret = %q", got)
	}
}

// TestRenameOfAFileNobodyNamesLeavesTheDescriptor checks such a rename does not
// write scenario.yaml.
func TestRenameOfAFileNobodyNamesLeavesTheDescriptor(t *testing.T) {
	r, src := referencesFixture(t)
	before, err := os.ReadFile(filepath.Join(src, "scenario.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := r.RenameFile(t.Context(), "demo", "files/notes.txt", "files/readme.txt"); err != nil {
		t.Fatalf("RenameFile: %v", err)
	}
	if after, err := os.ReadFile(filepath.Join(src, "scenario.yaml")); err != nil || string(after) != string(before) {
		t.Fatalf("the descriptor changed: %q, %v", after, err)
	}
}

// TestRenameFileGoesBackWhenTheDescriptorCannotBeWritten checks a failed write
// of scenario.yaml leaves the file, its folder and the bytes of the descriptor
// and of the types as they were, a reference to the new name included.
func TestRenameFileGoesBackWhenTheDescriptorCannotBeWritten(t *testing.T) {
	r, src := referencesFixture(t)
	const box = "# by hand\nimage: \"box:1\"\nbinds: [\"files/plc/run.sh:/run.sh:ro\", \"files/unit/start.sh:/start.sh\"]\n"
	writeFile(t, filepath.Join(src, "nodes", "box.yaml"), box)
	descriptor, err := os.ReadFile(filepath.Join(src, "scenario.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	defer chmodRestore(t, src, 0o500)()
	if err := r.RenameFile(t.Context(), "demo", "files/plc/run.sh", "files/unit/start.sh"); err == nil || errors.Is(err, scenario.ErrInvalidContent) {
		t.Fatalf("RenameFile = %v, want the host's failure", err)
	}
	if _, err := os.Stat(filepath.Join(src, "files", "plc", "run.sh")); err != nil {
		t.Errorf("the file did not go back: %v", err)
	}
	if _, err := os.Stat(filepath.Join(src, "files", "unit")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the new folder stayed: %v", err)
	}
	for rel, want := range map[string]string{"nodes/box.yaml": box, "scenario.yaml": string(descriptor)} {
		if data, err := os.ReadFile(filepath.Join(src, rel)); err != nil || string(data) != want {
			t.Errorf("%s = %q, %v; want %q", rel, data, err, want)
		}
	}
}

// TestRenameFileNeedsAReadableDescriptor checks a scenario whose nodes cannot be
// read is refused before anything moves.
func TestRenameFileNeedsAReadableDescriptor(t *testing.T) {
	r, src := referencesFixture(t)
	writeFile(t, filepath.Join(src, "scenario.yaml"), "nodes: [")
	if err := r.RenameFile(t.Context(), "demo", "files/notes.txt", "files/readme.txt"); !errors.Is(err, ErrInvalidSource) {
		t.Fatalf("RenameFile = %v, want ErrInvalidSource", err)
	}
	if _, err := os.Stat(filepath.Join(src, "files", "notes.txt")); err != nil {
		t.Fatalf("the refused rename moved the file: %v", err)
	}
}
