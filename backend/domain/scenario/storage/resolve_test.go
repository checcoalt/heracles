package storage

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestRepositoryLoadResolvesLocalFirst checks a local src/nodes/ type wins over
// the shared one.
func TestRepositoryLoadResolvesLocalFirst(t *testing.T) {
	root := t.TempDir()
	shared := t.TempDir()
	srcDir := filepath.Join(root, "demo", "src")
	mustMkdir(t, filepath.Join(srcDir, "nodes"))

	// The shared library and the scenario-local dir both define "box"; local wins.
	writeFile(t, filepath.Join(shared, "box.yaml"), "runtime: image\nimage: {ref: shared:latest}\n")
	writeFile(t, filepath.Join(srcDir, "nodes", "box.yaml"), "runtime: image\nimage: {ref: local:latest}\n")
	writeFile(t, filepath.Join(srcDir, "scenario.yaml"), "id: demo\nnodes:\n  - {name: n, type: box}\n")

	sc, err := NewRepository(root, shared, t.TempDir()).Load(t.Context(), "demo")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if sc.Nodes[0].Image == nil || sc.Nodes[0].Image.Ref != "local:latest" {
		t.Fatalf("local type did not win: %+v", sc.Nodes[0].Image)
	}
}

// TestRepositoryLoadResolvesSharedSubfolder checks a type resolves from a
// shared-library category subfolder.
func TestRepositoryLoadResolvesSharedSubfolder(t *testing.T) {
	root := t.TempDir()
	shared := t.TempDir()
	srcDir := filepath.Join(root, "demo", "src")
	mustMkdir(t, srcDir)

	// The shared library organizes types into domain subfolders; the loader
	// finds "kali" one level deep without knowing its domain in advance.
	mustMkdir(t, filepath.Join(shared, "attack"))
	writeFile(t, filepath.Join(shared, "attack", "kali.yaml"), "runtime: image\nimage: {ref: kali:latest}\n")
	writeFile(t, filepath.Join(srcDir, "scenario.yaml"), "id: demo\nnodes:\n  - {name: n, type: kali}\n")

	sc, err := NewRepository(root, shared, t.TempDir()).Load(t.Context(), "demo")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if sc.Nodes[0].Image == nil || sc.Nodes[0].Image.Ref != "kali:latest" {
		t.Fatalf("type in shared subfolder not resolved: %+v", sc.Nodes[0].Image)
	}
}

// TestRepositoryLoadUnknownType checks Load fails for a type found nowhere.
func TestRepositoryLoadUnknownType(t *testing.T) {
	root := t.TempDir()
	srcDir := filepath.Join(root, "demo", "src")
	mustMkdir(t, srcDir)
	writeFile(t, filepath.Join(srcDir, "scenario.yaml"), "id: demo\nnodes:\n  - {name: n, type: absent}\n")
	if _, err := NewRepository(root, t.TempDir(), t.TempDir()).Load(t.Context(), "demo"); err == nil {
		t.Fatal("expected an error for an unknown node type")
	}
}

// TestMaterializeTypesCopiesFromShared checks MaterializeTypes copies a shared
// type into src/nodes/.
func TestMaterializeTypesCopiesFromShared(t *testing.T) {
	root := t.TempDir()
	shared := t.TempDir()
	srcDir := filepath.Join(root, "demo", "src")
	mustMkdir(t, srcDir)
	writeFile(t, filepath.Join(shared, "box.yaml"), "runtime: image\nimage: {ref: shared:latest}\n")
	writeFile(t, filepath.Join(srcDir, "scenario.yaml"), "id: demo\nnodes:\n  - {name: n, type: box}\n")

	repo := NewRepository(root, shared, t.TempDir())
	if _, err := repo.MaterializeTypes(t.Context(), "demo"); err != nil {
		t.Fatalf("MaterializeTypes: %v", err)
	}
	local := filepath.Join(srcDir, "nodes", "box.yaml")
	got, err := os.ReadFile(local)
	if err != nil || !strings.Contains(string(got), "shared:latest") {
		t.Fatalf("type not materialized: %q, %v", got, err)
	}
	// Now the scenario resolves without the shared library.
	if _, err := NewRepository(root, t.TempDir(), t.TempDir()).Load(t.Context(), "demo"); err != nil {
		t.Fatalf("Load after materialize (no shared): %v", err)
	}
}

// TestMaterializeTypesKeepsLocal checks MaterializeTypes leaves a local type alone.
func TestMaterializeTypesKeepsLocal(t *testing.T) {
	root := t.TempDir()
	shared := t.TempDir()
	srcDir := filepath.Join(root, "demo", "src")
	mustMkdir(t, filepath.Join(srcDir, "nodes"))
	writeFile(t, filepath.Join(shared, "box.yaml"), "runtime: image\nimage: {ref: shared:latest}\n")
	writeFile(t, filepath.Join(srcDir, "nodes", "box.yaml"), "runtime: image\nimage: {ref: local:latest}\n")
	writeFile(t, filepath.Join(srcDir, "scenario.yaml"), "id: demo\nnodes:\n  - {name: n, type: box}\n")

	repo := NewRepository(root, shared, t.TempDir())
	if _, err := repo.MaterializeTypes(t.Context(), "demo"); err != nil { // idempotent, keeps local
		t.Fatalf("MaterializeTypes: %v", err)
	}
	got, _ := os.ReadFile(filepath.Join(srcDir, "nodes", "box.yaml"))
	if !strings.Contains(string(got), "local:latest") {
		t.Fatalf("local type was overwritten: %q", got)
	}
}

// TestMaterializeTypesUnknown checks MaterializeTypes fails for a missing type.
func TestMaterializeTypesUnknown(t *testing.T) {
	root := t.TempDir()
	srcDir := filepath.Join(root, "demo", "src")
	mustMkdir(t, srcDir)
	writeFile(t, filepath.Join(srcDir, "scenario.yaml"), "id: demo\nnodes:\n  - {name: n, type: ghost}\n")
	if _, err := NewRepository(root, t.TempDir(), t.TempDir()).MaterializeTypes(t.Context(), "demo"); err == nil {
		t.Fatal("expected an error materializing an unknown type")
	}
}

// mustMkdir creates dir and its parents, failing the test on error.
func mustMkdir(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
}

// writeFile writes body to path, failing the test on error.
func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestSharedTypeCarriesFolderCategory checks a shared type keeps the category
// its library folder gives it, both when a node resolves it and in the copy a
// materialization writes into src/nodes/ -- the custom directory's types as
// "custom", the catalog root's with none, a declared category untouched.
func TestSharedTypeCarriesFolderCategory(t *testing.T) {
	root := t.TempDir()
	shared := t.TempDir()
	custom := t.TempDir()
	srcDir := filepath.Join(root, "demo", "src")
	mustMkdir(t, srcDir)
	mustMkdir(t, filepath.Join(shared, "debugging"))
	mustMkdir(t, filepath.Join(shared, "network"))
	const body = "# comment kept\nruntime: image\nimage: {ref: x:latest}\n"
	writeFile(t, filepath.Join(shared, "debugging", "tap.yaml"), body)
	writeFile(t, filepath.Join(shared, "network", "own.yaml"), body+"category: defense\n")
	writeFile(t, filepath.Join(shared, "flat.yaml"), body)
	writeFile(t, filepath.Join(custom, "mine.yaml"), body)
	writeFile(t, filepath.Join(srcDir, "scenario.yaml"), "id: demo\nnodes:\n"+
		"  - {name: a, type: tap}\n  - {name: b, type: own}\n  - {name: c, type: flat}\n"+
		"  - {name: d, type: mine}\n  - {name: e, type: tap, category: field}\n")
	want := map[string]string{"a": "debugging", "b": "defense", "c": "", "d": "custom", "e": "field"}
	repo := NewRepository(root, shared, custom)

	checkLoad := func(r *Repository, stage string) {
		t.Helper()
		sc, err := r.Load(t.Context(), "demo")
		if err != nil {
			t.Fatalf("%s: Load: %v", stage, err)
		}
		for _, n := range sc.Nodes {
			if n.Category != want[n.Name] {
				t.Fatalf("%s: node %s category = %q, want %q", stage, n.Name, n.Category, want[n.Name])
			}
		}
	}
	checkLoad(repo, "shared")

	if _, err := repo.MaterializeTypes(t.Context(), "demo"); err != nil {
		t.Fatalf("MaterializeTypes: %v", err)
	}
	copied, err := os.ReadFile(filepath.Join(srcDir, "nodes", "tap.yaml"))
	if err != nil || string(copied) != body+"category: debugging\n" {
		t.Fatalf("materialized tap.yaml = %q, %v", copied, err)
	}
	// The copies resolve alone, with the same categories.
	checkLoad(NewRepository(root, t.TempDir(), t.TempDir()), "materialized")
}
