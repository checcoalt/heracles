package storage

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// duplicateFixture writes scenario demo under root with clear secrets, a
// node of the shared type relay, a file, an empty directory, a symlink,
// stored local metadata and runtime state, and returns its repository.
func duplicateFixture(t *testing.T, root string) *Repository {
	t.Helper()
	shared := t.TempDir()
	writeNodeType(t, shared, "relay.yaml", "runtime: image\nimage: {ref: \"alpine:3.20\"}\n")
	writeSourceFileForTest(t, root, "scenario.yaml", "id: demo\nname: Demo\ndescription: a plant\nicon: factory\nnodes:\n"+
		"  - {name: n, type: box, env: [\"TOKEN=t0k\", \"MODE=fast\"]}\n  - {name: r, type: relay}\n")
	writeSourceFileForTest(t, root, "nodes/box.yaml", legacyType)
	writeSourceFileForTest(t, root, "files/plc/pid.py", "print('pid')\n")
	dir := filepath.Join(root, "demo")
	for _, rel := range []string{"src/files/empty", "dist", "var/observed", ".heracles/git"} {
		if err := os.MkdirAll(filepath.Join(dir, filepath.FromSlash(rel)), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("plc/pid.py", filepath.Join(dir, "src", "files", "link.py")); err != nil {
		t.Fatal(err)
	}
	writeStoreFile(t, root, `{"scenario.yaml":{"nodes.n.env.OTHER":"st0red"}}`)
	return NewRepository(root, shared, t.TempDir())
}

// duplicateForTest duplicates scenario demo as id through a fresh snapshot.
func duplicateForTest(t *testing.T, r *Repository, id, name string) error {
	t.Helper()
	snap, err := r.CreateSnapshot(t.Context(), "demo", mustObserve(t, r, "demo"))
	if err != nil {
		t.Fatalf("CreateSnapshot: %v", err)
	}
	defer func() { _ = snap.Remove(t.Context()) }()
	return r.Duplicate(t.Context(), snap, id, name)
}

// TestDuplicateCopiesTheSealedSource checks the copy has the new id and
// name, the source's description, icon, files, directories and symlinks, a
// sealed descriptor, its own node type, and no inlined shared type.
func TestDuplicateCopiesTheSealedSource(t *testing.T) {
	root := t.TempDir()
	r := duplicateFixture(t, root)
	before := readSourceFile(t, root, "demo", "scenario.yaml")

	if err := duplicateForTest(t, r, "copy", "The Copy"); err != nil {
		t.Fatalf("Duplicate: %v", err)
	}
	assertSealed(t, "the copy's descriptor", readSourceFile(t, root, "copy", "scenario.yaml"))
	if got := readSourceFile(t, root, "copy", "nodes/box.yaml"); got != legacyType {
		t.Fatalf("the copy's node type = %q, want it as authored", got)
	}
	if got := readSourceFile(t, root, "copy", "files/plc/pid.py"); got != "print('pid')\n" {
		t.Fatalf("copied file = %q", got)
	}
	if target, err := os.Readlink(filepath.Join(root, "copy", "src", "files", "link.py")); err != nil || target != "plc/pid.py" {
		t.Fatalf("copied symlink = %q, %v", target, err)
	}
	if info, err := os.Stat(filepath.Join(root, "copy", "src", "files", "empty")); err != nil || !info.IsDir() {
		t.Fatalf("empty directory not copied: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "copy", "src", "nodes", "relay.yaml")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the shared type was inlined into the copy: %v", err)
	}
	sc, err := r.Load(t.Context(), "copy")
	if err != nil {
		t.Fatalf("Load(copy): %v", err)
	}
	if sc.ID != "copy" || sc.Name != "The Copy" || sc.Description != "a plant" || sc.Icon != "factory" || len(sc.Nodes) != 2 {
		t.Fatalf("copy = %+v, want the new identity over the source's content", sc)
	}
	if got := readSourceFile(t, root, "demo", "scenario.yaml"); got != before {
		t.Fatalf("the source's descriptor changed:\n%s", got)
	}
}

// TestDuplicateIsIndependentOfItsSource checks the copy shares no file
// with the source and takes none of its local metadata or runtime state.
func TestDuplicateIsIndependentOfItsSource(t *testing.T) {
	root := t.TempDir()
	r := duplicateFixture(t, root)
	if err := duplicateForTest(t, r, "copy", ""); err != nil {
		t.Fatalf("Duplicate: %v", err)
	}
	for _, rel := range []string{secretsRel, "dist", "var", ".heracles/git", snapshotsRel} {
		if _, err := os.Stat(filepath.Join(root, "copy", filepath.FromSlash(rel))); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the copy has %s: %v", rel, err)
		}
	}
	src, err := os.Stat(filepath.Join(root, "demo", "src", "files", "plc", "pid.py"))
	if err != nil {
		t.Fatal(err)
	}
	dst, err := os.Stat(filepath.Join(root, "copy", "src", "files", "plc", "pid.py"))
	if err != nil {
		t.Fatal(err)
	}
	if os.SameFile(src, dst) {
		t.Fatal("the copy's file is a hard link to the source's")
	}
	own, err := r.Instance(t.Context(), "copy")
	if err != nil || own == "" {
		t.Fatalf("Instance(copy) = %q, %v; want an identity", own, err)
	}
	if from, _ := r.Instance(t.Context(), "demo"); from == own {
		t.Fatal("the copy shares the source's instance identity")
	}
}

// TestDuplicateRefusesATakenOrInvalidID checks a taken id is ErrExists, an
// invalid one is refused, and neither leaves a staging directory behind.
func TestDuplicateRefusesATakenOrInvalidID(t *testing.T) {
	root := t.TempDir()
	r := duplicateFixture(t, root)
	if err := duplicateForTest(t, r, "demo", "x"); !errors.Is(err, ErrExists) {
		t.Fatalf("Duplicate onto itself = %v, want ErrExists", err)
	}
	if err := duplicateForTest(t, r, "../evil", "x"); err == nil || !strings.Contains(err.Error(), "invalid scenario id") {
		t.Fatalf("Duplicate with an invalid id = %v", err)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "demo" {
		t.Fatalf("scenarios root = %v, want only demo", entries)
	}
}

// TestDuplicateRefusesAChangedSnapshot checks a snapshot file rewritten in
// place since it was verified fails with ErrSourceUnstable and publishes
// nothing.
func TestDuplicateRefusesAChangedSnapshot(t *testing.T) {
	root := t.TempDir()
	r := duplicateFixture(t, root)
	snap, err := r.CreateSnapshot(t.Context(), "demo", mustObserve(t, r, "demo"))
	if err != nil {
		t.Fatalf("CreateSnapshot: %v", err)
	}
	defer func() { _ = snap.Remove(t.Context()) }()
	if err := os.WriteFile(filepath.Join(snap.SrcDir(), "files", "plc", "pid.py"), []byte("changed in place, longer\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := r.Duplicate(t.Context(), snap, "copy", ""); !errors.Is(err, ErrSourceUnstable) {
		t.Fatalf("Duplicate = %v, want ErrSourceUnstable", err)
	}
	if _, err := os.Stat(filepath.Join(root, "copy")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a failed duplicate left the copy: %v", err)
	}
}
