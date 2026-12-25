package storage

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestTrashKeepsAScenarioWhole checks a deleted scenario, whatever its id
// and file names, is listed under its id and comes back with its sources,
// links, private storage and identity.
func TestTrashKeepsAScenarioWhole(t *testing.T) {
	root := filepath.Join(t.TempDir(), "scenarios")
	const id = "lab.v2-20260101T000000Z"
	writeScenarioDir(t, root, id)
	r := NewRepository(root, t.TempDir(), t.TempDir(), nil)
	instance, err := r.EnsureInstance(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	writeNested(t, filepath.Join(root, id, "src", "files", `odd\name`), "odd")
	writeNested(t, filepath.Join(root, id, ".heracles", "secrets.json"), "{}")
	if err := os.Symlink("/etc/hostname", filepath.Join(root, id, "src", "files", "absolute")); err != nil {
		t.Fatal(err)
	}
	before := time.Now().Add(-time.Second)
	name, err := r.Delete(t.Context(), id)
	if err != nil {
		t.Fatalf("Delete = %v", err)
	}
	if ids, err := r.IDs(t.Context()); err != nil || len(ids) != 0 {
		t.Fatalf("IDs after the delete = %v, %v", ids, err)
	}
	list, err := r.ListTrash(t.Context())
	if err != nil || len(list) != 1 || list[0].Name != name || list[0].Scenario != id || list[0].DeletedAt.Before(before.Truncate(time.Second)) {
		t.Fatalf("ListTrash = %+v, %v", list, err)
	}
	if err := r.RestoreTrashed(t.Context(), name, "back"); err != nil {
		t.Fatalf("RestoreTrashed = %v", err)
	}
	for _, rel := range []string{"src/scenario.yaml", `src/files/odd\name`, ".heracles/secrets.json"} {
		if _, err := os.Stat(filepath.Join(root, "back", rel)); err != nil {
			t.Errorf("%s did not come back: %v", rel, err)
		}
	}
	if target, err := os.Readlink(filepath.Join(root, "back", "src", "files", "absolute")); err != nil || target != "/etc/hostname" {
		t.Errorf("link = %q, %v", target, err)
	}
	if again, err := r.EnsureInstance(t.Context(), "back"); err != nil || again != instance {
		t.Errorf("identity = %q, %v; want %q", again, err, instance)
	}
	if list, err := r.ListTrash(t.Context()); err != nil || len(list) != 0 {
		t.Errorf("ListTrash after the restore = %+v, %v", list, err)
	}
}

// TestTrashRefusals checks a restore never replaces a scenario, and only a
// name of the trash is restored or purged.
func TestTrashRefusals(t *testing.T) {
	root := filepath.Join(t.TempDir(), "scenarios")
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir(), nil)
	if list, err := r.ListTrash(t.Context()); err != nil || len(list) != 0 {
		t.Fatalf("ListTrash without a trash = %v, %v", list, err)
	}
	name, err := r.Delete(t.Context(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	writeScenarioDir(t, root, "demo")
	if err := r.RestoreTrashed(t.Context(), name, "demo"); !errors.Is(err, ErrExists) {
		t.Fatalf("restore over a scenario = %v", err)
	}
	for _, bad := range []string{"", ".", "../scenarios", "../scenarios/demo", "demo-20260101T000000Z-0123abcd"} {
		if err := r.RestoreTrashed(t.Context(), bad, "other"); !errors.Is(err, ErrNotInTrash) {
			t.Errorf("RestoreTrashed(%q) = %v", bad, err)
		}
		if err := r.PurgeTrashed(t.Context(), bad); !errors.Is(err, ErrNotInTrash) {
			t.Errorf("PurgeTrashed(%q) = %v", bad, err)
		}
	}
	if err := r.PurgeTrashed(t.Context(), name); err != nil {
		t.Fatalf("PurgeTrashed = %v", err)
	}
	if list, err := r.ListTrash(t.Context()); err != nil || len(list) != 0 {
		t.Fatalf("ListTrash after the purge = %+v, %v", list, err)
	}
	if _, err := os.Stat(filepath.Join(root, "demo")); err != nil {
		t.Fatalf("the purge touched a live scenario: %v", err)
	}
}
