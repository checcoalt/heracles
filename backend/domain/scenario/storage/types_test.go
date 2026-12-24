package storage

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"heracles/backend/schema"
)

// TestSaveTopologyKeepsTheTypesItsNodesName checks a save writes the type of
// a new node, never rewrites one the scenario holds, and removes one no node
// names any more.
func TestSaveTopologyKeepsTheTypesItsNodesName(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir())
	path := filepath.Join(root, "demo", "src", "nodes", "box.yaml")
	box := schema.NodeType{ID: "box", Node: schema.Node{Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "box:1"}}}
	with := schema.Topology{Types: []schema.NodeType{box}, Nodes: []schema.Node{{Name: "a", Type: "box"}}}
	if err := r.SaveTopology(t.Context(), "demo", with); err != nil {
		t.Fatal(err)
	}
	authored := "# mine\nimage: box:2\n"
	writeFile(t, path, authored)
	if err := r.SaveTopology(t.Context(), "demo", with); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != authored {
		t.Fatalf("held type = %q, %v, want it untouched", data, err)
	}
	if sc, err := r.Load(t.Context(), "demo"); err != nil || sc.Nodes[0].Image.Ref != "box:2" {
		t.Fatalf("Load = %+v, %v, want the held type's image", sc, err)
	}
	if err := r.SaveTopology(t.Context(), "demo", schema.Topology{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("unnamed type still there: %v", err)
	}
}

// TestLoadRefusesABadTypeFile checks a stray file, a symlink and a malformed
// descriptor under src/nodes each fail the load, naming the culprit.
func TestLoadRefusesABadTypeFile(t *testing.T) {
	for name, plant := range map[string]func(dir string) error{
		"notes.txt": func(dir string) error { return os.WriteFile(filepath.Join(dir, "notes.txt"), nil, 0o600) },
		"link.yaml": func(dir string) error { return os.Symlink("/etc/hostname", filepath.Join(dir, "link.yaml")) },
		"bad": func(dir string) error {
			return os.WriteFile(filepath.Join(dir, "bad.yaml"), []byte("nope: 1\n"), 0o600)
		},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			writeScenarioDir(t, root, "demo")
			r := NewRepository(root, t.TempDir(), t.TempDir())
			dir := filepath.Join(root, "demo", "src", "nodes")
			if err := os.MkdirAll(dir, 0o750); err != nil {
				t.Fatal(err)
			}
			if err := plant(dir); err != nil {
				t.Fatal(err)
			}
			if _, err := r.Load(t.Context(), "demo"); err == nil || !strings.Contains(err.Error(), name) {
				t.Fatalf("Load = %v, want an error naming %s", err, name)
			}
		})
	}
}

// TestSaveTopologyRefusesAnUnsafeTypeID checks a type id that is no file name
// never reaches the disk.
func TestSaveTopologyRefusesAnUnsafeTypeID(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir())
	bad := schema.NodeType{ID: "../x", Node: schema.Node{Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "box:1"}}}
	if err := r.SaveTopology(t.Context(), "demo", schema.Topology{Types: []schema.NodeType{bad}, Nodes: []schema.Node{{Name: "a", Type: "../x"}}}); err == nil {
		t.Fatal("SaveTopology accepted a type id that leaves src/nodes")
	}
	if _, err := os.Stat(filepath.Join(root, "demo", "src", "x.yaml")); !os.IsNotExist(err) {
		t.Fatalf("a file was written outside src/nodes: %v", err)
	}
}
