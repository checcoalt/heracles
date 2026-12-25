package storage

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"heracles/backend/domain/scenario"
	"heracles/backend/schema"
)

// TestSaveTopologyKeepsTheTypesItsNodesName checks a save writes the type of
// a new node, leaves its file alone while the client sends the same type,
// replaces it by another version, and removes one no node names any more.
func TestSaveTopologyKeepsTheTypesItsNodesName(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir(), nil)
	path := filepath.Join(root, "demo", "src", "nodes", "box.yaml")
	box := schema.NodeType{ID: "box", Node: schema.Node{Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "box:1"}}}
	with := schema.Topology{Types: []schema.NodeType{box}, Nodes: []schema.Node{{Name: "a", Type: "box"}}}
	if err := r.SaveTopology(t.Context(), "demo", with); err != nil {
		t.Fatal(err)
	}
	authored := "# mine\nimage: {ref: \"box:1\"}\n"
	writeFile(t, path, authored)
	if err := r.SaveTopology(t.Context(), "demo", with); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != authored {
		t.Fatalf("held type = %q, %v, want it untouched", data, err)
	}
	with.Types[0].Node.Image = &schema.ImageSource{Ref: "box:2"}
	if err := r.SaveTopology(t.Context(), "demo", with); err != nil {
		t.Fatal(err)
	}
	if sc, err := r.Load(t.Context(), "demo"); err != nil || sc.Nodes[0].Image.Ref != "box:2" {
		t.Fatalf("Load = %+v, %v, want the image of the type sent", sc, err)
	}
	if err := r.SaveTopology(t.Context(), "demo", schema.Topology{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("unnamed type still there: %v", err)
	}
}

// TestLoadRefusesABadTypeFile checks a symlink and a malformed descriptor under
// src/nodes each fail the load, naming the culprit, and a file that is no
// .yaml does not.
func TestLoadRefusesABadTypeFile(t *testing.T) {
	for name, plant := range map[string]func(dir string) error{
		"":          func(dir string) error { return os.WriteFile(filepath.Join(dir, ".DS_Store"), nil, 0o600) },
		"link.yaml": func(dir string) error { return os.Symlink("/etc/hostname", filepath.Join(dir, "link.yaml")) },
		"bad": func(dir string) error {
			return os.WriteFile(filepath.Join(dir, "bad.yaml"), []byte("nope: 1\n"), 0o600)
		},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			writeScenarioDir(t, root, "demo")
			r := NewRepository(root, t.TempDir(), t.TempDir(), nil)
			dir := filepath.Join(root, "demo", "src", "nodes")
			if err := os.MkdirAll(dir, 0o750); err != nil {
				t.Fatal(err)
			}
			if err := plant(dir); err != nil {
				t.Fatal(err)
			}
			_, err := r.Load(t.Context(), "demo")
			if name == "" {
				if err != nil {
					t.Fatalf("Load = %v, want the stray file ignored", err)
				}
				return
			}
			if !errors.Is(err, ErrInvalidSource) || !strings.Contains(err.Error(), name) {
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
	r := NewRepository(root, t.TempDir(), t.TempDir(), nil)
	bad := schema.NodeType{ID: "../x", Node: schema.Node{Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "box:1"}}}
	if err := r.SaveTopology(t.Context(), "demo", schema.Topology{Types: []schema.NodeType{bad}, Nodes: []schema.Node{{Name: "a", Type: "../x"}}}); !errors.Is(err, scenario.ErrInvalidContent) {
		t.Fatal("SaveTopology accepted a type id that leaves src/nodes")
	}
	if _, err := os.Stat(filepath.Join(root, "demo", "src", "x.yaml")); !os.IsNotExist(err) {
		t.Fatalf("a file was written outside src/nodes: %v", err)
	}
}

// TestATypesPasswordIsNoSecretOfItsNodes checks a password that is a type's
// default is stored nowhere and leaves a hand-written source as it is, while
// one the node configures is sealed.
func TestATypesPasswordIsNoSecretOfItsNodes(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "demo", "src")
	if err := os.MkdirAll(filepath.Join(src, "nodes"), 0o750); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(src, "nodes", "scada.yaml"), "image: scada:1\nenv: [ADMIN_PASSWORD=public]\n")
	writeFile(t, filepath.Join(src, "scenario.yaml"), "# by hand\nid: demo\nnodes: [{name: a, type: scada}]\n")
	r := NewRepository(root, t.TempDir(), t.TempDir(), nil)
	if files, err := r.PublishedFiles("demo", false); err != nil || files != nil {
		t.Fatalf("PublishedFiles = %v, %v, want the source as it is", files, err)
	}
	sc, err := r.Load(t.Context(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	topo := sc.Topology
	if err := r.SaveTopology(t.Context(), "demo", topo); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "demo")
	if store, err := readSecretStore(dir); err != nil || len(store) != 0 {
		t.Fatalf("store = %v, %v, want nothing of the type's", store, err)
	}
	topo.Nodes[0].Env, topo.Nodes[0].Configured = []string{"ADMIN_PASSWORD=mine"}, []string{"env"}
	if err := r.SaveTopology(t.Context(), "demo", topo); err != nil {
		t.Fatal(err)
	}
	if store, err := readSecretStore(dir); err != nil || len(store) != 1 {
		t.Fatalf("store = %v, %v, want the node's password", store, err)
	}
	if sc, err := r.Load(t.Context(), "demo"); err != nil || sc.Nodes[0].Env[0] != "ADMIN_PASSWORD=mine" {
		t.Fatalf("Load = %+v, %v, want the node's password back", sc, err)
	}
}
