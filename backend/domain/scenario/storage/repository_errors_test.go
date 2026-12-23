package storage

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"heracles/backend/schema"
)

// chmodRestore chmods path and returns a func restoring its original mode, so
// a permission-fault test never leaves an unremovable fixture behind for
// t.TempDir()'s own cleanup.
func chmodRestore(t *testing.T, path string, mode os.FileMode) func() {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %q: %v", path, err)
	}
	orig := info.Mode()
	if err := os.Chmod(path, mode); err != nil {
		t.Fatalf("chmod %q: %v", path, err)
	}
	return func() { _ = os.Chmod(path, orig) }
}

// TestPurgeRemoveAllFails checks PurgeTrashed surfaces an os.RemoveAll failure
// (here: a descriptor directory whose parent cannot be written to, so its
// entries cannot be unlinked) rather than reporting success.
func TestPurgeRemoveAllFails(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, "scenarios")
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir())
	name, err := r.Delete(t.Context(), "demo")
	if err != nil {
		t.Fatal(err)
	}

	defer chmodRestore(t, filepath.Join(home, "trash", name, "src"), 0o500)()

	if err := r.PurgeTrashed(t.Context(), name); err == nil {
		t.Fatal("expected an error when a descriptor's directory cannot be unlinked")
	}
}

// TestCreateStatError checks Create surfaces a Stat failure other than
// "not exist" (here: EACCES on the root) distinctly from ErrExists.
func TestCreateStatError(t *testing.T) {
	root := t.TempDir()
	defer chmodRestore(t, root, 0o000)()

	r := NewRepository(root, t.TempDir(), t.TempDir())
	if err := r.Create(t.Context(), "demo", "Demo", "", "", ""); err == nil {
		t.Fatal("expected an error when the root cannot be statted into")
	}
}

// TestCreateMkdirTempFails checks Create surfaces an os.MkdirTemp failure
// (here: a root that does not exist) rather than panicking.
func TestCreateMkdirTempFails(t *testing.T) {
	r := NewRepository(filepath.Join(t.TempDir(), "absent"), t.TempDir(), t.TempDir())
	if err := r.Create(t.Context(), "demo", "Demo", "", "", ""); err == nil {
		t.Fatal("expected an error when the scenarios root does not exist")
	}
}

// TestCreateSucceeds pins the success path end to end (id, name and the
// scaffolded empty topology all present after Load), since every other
// Create test in this file exercises an error branch.
func TestCreateSucceeds(t *testing.T) {
	root := t.TempDir()
	r := NewRepository(root, t.TempDir(), t.TempDir())
	if err := r.Create(t.Context(), "demo", "Demo", "a description", "flask", ""); err != nil {
		t.Fatalf("Create: %v", err)
	}
	sc, err := r.Load(t.Context(), "demo")
	if err != nil {
		t.Fatalf("Load after Create: %v", err)
	}
	if sc.ID != "demo" || sc.Name != "Demo" || sc.Description != "a description" || sc.Icon != "flask" {
		t.Fatalf("Load after Create = %+v, want the scaffolded metadata", sc)
	}
	if len(sc.Nodes) != 0 || len(sc.Links) != 0 || len(sc.Signals) != 0 {
		t.Fatalf("Load after Create = %+v, want an empty topology", sc)
	}
}

// TestSaveTopologyInvalidID checks SaveTopology surfaces r.Dir's own
// rejection for an id that cannot resolve to any directory.
func TestSaveTopologyInvalidID(t *testing.T) {
	r := NewRepository(t.TempDir(), t.TempDir(), t.TempDir())
	if err := r.SaveTopology(t.Context(), "../escape", schema.Topology{}); err == nil {
		t.Fatal("expected an error for an invalid scenario id")
	}
}

// TestSaveMetadataInvalidID is SaveMetadata's counterpart to
// TestSaveTopologyInvalidID.
func TestSaveMetadataInvalidID(t *testing.T) {
	r := NewRepository(t.TempDir(), t.TempDir(), t.TempDir())
	if err := r.SaveMetadata(t.Context(), "../escape", "d", "icon"); err == nil {
		t.Fatal("expected an error for an invalid scenario id")
	}
}

// TestSaveTopologyMalformedExistingDescriptor checks SaveTopology fails when
// the descriptor already on disk does not decode.
func TestSaveTopologyMalformedExistingDescriptor(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "demo", "src")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "scenario.yaml"), []byte("not: [valid"), 0o600); err != nil {
		t.Fatalf("write malformed descriptor: %v", err)
	}

	r := NewRepository(root, t.TempDir(), t.TempDir())
	if err := r.SaveTopology(t.Context(), "demo", schema.Topology{}); err == nil {
		t.Fatal("expected an error when the existing descriptor is malformed")
	}
}

// TestSaveMetadataMalformedExistingDescriptor is SaveMetadata's counterpart
// to TestSaveTopologyMalformedExistingDescriptor.
func TestSaveMetadataMalformedExistingDescriptor(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "demo", "src")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "scenario.yaml"), []byte("not: [valid"), 0o600); err != nil {
		t.Fatalf("write malformed descriptor: %v", err)
	}

	r := NewRepository(root, t.TempDir(), t.TempDir())
	if err := r.SaveMetadata(t.Context(), "demo", "d", "icon"); err == nil {
		t.Fatal("expected an error when the existing descriptor is malformed")
	}
}

// TestSaveMetadataRejectsPreExistingInvalidTopology checks SaveMetadata
// rejects a descriptor whose topology on disk is already invalid.
func TestSaveMetadataRejectsPreExistingInvalidTopology(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "demo", "src")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	body := "\nid: demo\nlinks:\n  - endpoints: [{node: solo, iface: eth0}, {node: solo, iface: eth1}]\n"
	if err := os.WriteFile(filepath.Join(dir, "scenario.yaml"), []byte(body), 0o600); err != nil {
		t.Fatalf("write descriptor: %v", err)
	}

	r := NewRepository(root, t.TempDir(), t.TempDir())
	if err := r.SaveMetadata(t.Context(), "demo", "d", "icon"); err == nil {
		t.Fatal("expected an error when the pre-existing topology on disk is invalid")
	}
}

// TestSaveTopologyReadDescriptorFails checks SaveTopology surfaces an
// os.ReadFile failure on the existing descriptor distinctly from a
// missing-scenario id.
func TestSaveTopologyReadDescriptorFails(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir())

	descriptor := filepath.Join(root, "demo", descriptorRel)
	defer chmodRestore(t, descriptor, 0o000)()

	if err := r.SaveTopology(t.Context(), "demo", schema.Topology{}); err == nil {
		t.Fatal("expected an error when the existing descriptor cannot be read")
	}
}

// TestSaveMetadataReadDescriptorFails is SaveMetadata's counterpart to
// TestSaveTopologyReadDescriptorFails.
func TestSaveMetadataReadDescriptorFails(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir())

	descriptor := filepath.Join(root, "demo", descriptorRel)
	defer chmodRestore(t, descriptor, 0o000)()

	if err := r.SaveMetadata(t.Context(), "demo", "d", "icon"); err == nil {
		t.Fatal("expected an error when the existing descriptor cannot be read")
	}
}

// TestWriteFileAtomicStagingFails checks writeFileAtomic surfaces a failure
// to stage the file (here: a staging directory that does not exist) and
// leaves the destination untouched.
func TestWriteFileAtomicStagingFails(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "out.yaml")
	if err := writeFileAtomic(filepath.Join(dir, "gone"), target, []byte("x")); err == nil {
		t.Fatal("expected an error when the staging directory does not exist")
	}
	if _, err := os.Stat(target); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("destination written despite the failure: %v", err)
	}
}

// TestWriteFileAtomicRenameFails checks writeFileAtomic surfaces a rename
// failure (here: the destination directory does not exist) and removes the
// staged file instead of leaving it behind.
func TestWriteFileAtomicRenameFails(t *testing.T) {
	staging := t.TempDir()
	target := filepath.Join(t.TempDir(), "gone", "out.yaml")
	if err := writeFileAtomic(staging, target, []byte("x")); err == nil {
		t.Fatal("expected an error when the destination directory does not exist")
	}
	left, err := os.ReadDir(staging)
	if err != nil || len(left) != 0 {
		t.Fatalf("staged file left behind: %v, %v", left, err)
	}
}

// TestMaterializeTypesInvalidID checks MaterializeTypes surfaces r.Dir's own
// rejection for an id that cannot resolve to any directory.
func TestMaterializeTypesInvalidID(t *testing.T) {
	r := NewRepository(t.TempDir(), t.TempDir(), t.TempDir())
	if _, err := r.MaterializeTypes(t.Context(), "../escape"); err == nil {
		t.Fatal("expected an error for an invalid scenario id")
	}
}

// TestMaterializeTypesMissingDescriptor checks MaterializeTypes surfaces a
// read failure for a well-formed but absent scenario id, distinct from an
// invalid one.
func TestMaterializeTypesMissingDescriptor(t *testing.T) {
	r := NewRepository(t.TempDir(), t.TempDir(), t.TempDir())
	if _, err := r.MaterializeTypes(t.Context(), "ghost"); err == nil {
		t.Fatal("expected an error for a scenario with no descriptor")
	}
}

// TestMaterializeTypesMalformedDescriptor checks MaterializeTypes surfaces a
// DecodeDescriptor failure for a malformed descriptor already on disk.
func TestMaterializeTypesMalformedDescriptor(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "demo", "src")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "scenario.yaml"), []byte("not: [valid"), 0o600); err != nil {
		t.Fatalf("write malformed descriptor: %v", err)
	}

	r := NewRepository(root, t.TempDir(), t.TempDir())
	if _, err := r.MaterializeTypes(t.Context(), "demo"); err == nil {
		t.Fatal("expected an error for a malformed descriptor")
	}
}

// TestMaterializeTypesWriteFails checks MaterializeTypes fails when a pending
// type cannot be written into an existing, unwritable src/nodes/.
func TestMaterializeTypesWriteFails(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	typesDir := t.TempDir()
	writeNodeType(t, typesDir, "kali.yaml", "runtime: image\nimage: kalilinux/kali-rolling:latest\n")

	sc := filepath.Join(root, "demo", "src", "scenario.yaml")
	body := "\nid: demo\nnodes:\n  - {name: a, type: kali}\n"
	if err := os.WriteFile(sc, []byte(body), 0o600); err != nil {
		t.Fatalf("write descriptor: %v", err)
	}
	localNodes := filepath.Join(root, "demo", "src", "nodes")
	if err := os.MkdirAll(localNodes, 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	defer chmodRestore(t, localNodes, 0o500)()

	r := NewRepository(root, typesDir, t.TempDir())
	if _, err := r.MaterializeTypes(t.Context(), "demo"); err == nil {
		t.Fatal("expected an error when src/nodes/ cannot be written to")
	}
}

// TestMaterializeTypesMkdirAllFails checks MaterializeTypes surfaces an
// os.MkdirAll failure (here: src/nodes/ colliding with a plain file) rather
// than silently skipping the pending type.
func TestMaterializeTypesMkdirAllFails(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	typesDir := t.TempDir()
	writeNodeType(t, typesDir, "kali.yaml", "runtime: image\nimage: kalilinux/kali-rolling:latest\n")

	sc := filepath.Join(root, "demo", "src", "scenario.yaml")
	body := "\nid: demo\nnodes:\n  - {name: a, type: kali}\n"
	if err := os.WriteFile(sc, []byte(body), 0o600); err != nil {
		t.Fatalf("write descriptor: %v", err)
	}
	// Occupy src/nodes's own path with a regular file.
	if err := os.RemoveAll(filepath.Join(root, "demo", "src", "nodes")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "demo", "src", "nodes"), []byte("x"), 0o644); err != nil {
		t.Fatalf("seed a colliding file: %v", err)
	}

	r := NewRepository(root, typesDir, t.TempDir())
	if _, err := r.MaterializeTypes(t.Context(), "demo"); err == nil {
		t.Fatal("expected an error when src/nodes/ cannot be created")
	}
}

// TestPendingTypesInvalidTypeID checks pendingTypes (via MaterializeTypes)
// rejects a referenced type id that fails validID, rather than reading past
// it into an escaping path.
func TestPendingTypesInvalidTypeID(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	sc := filepath.Join(root, "demo", "src", "scenario.yaml")
	body := "\nid: demo\nnodes:\n  - {name: a, type: \"../escape\"}\n"
	if err := os.WriteFile(sc, []byte(body), 0o600); err != nil {
		t.Fatalf("write descriptor: %v", err)
	}

	r := NewRepository(root, t.TempDir(), t.TempDir())
	if _, err := r.MaterializeTypes(t.Context(), "demo"); err == nil {
		t.Fatal("expected an error for a type id that escapes the node-types directory")
	}
}

// TestTypeLoaderInvalidTypeID is the typeLoader path's counterpart to
// TestPendingTypesInvalidTypeID: Load must reject the same escaping type id
// when resolving a node's `type:` reference, not only when materializing.
func TestTypeLoaderInvalidTypeID(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	sc := filepath.Join(root, "demo", "src", "scenario.yaml")
	body := "\nid: demo\nnodes:\n  - {name: a, type: \"../escape\"}\n"
	if err := os.WriteFile(sc, []byte(body), 0o600); err != nil {
		t.Fatalf("write descriptor: %v", err)
	}

	r := NewRepository(root, t.TempDir(), t.TempDir())
	if _, err := r.Load(t.Context(), "demo"); err == nil {
		t.Fatal("expected an error for a type id that escapes the node-types directory")
	}
}

// TestPendingTypesSharedReadDirError checks pendingTypes fails when the
// shared library's subfolders cannot be listed (search but no read permission).
func TestPendingTypesSharedReadDirError(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	sc := filepath.Join(root, "demo", "src", "scenario.yaml")
	body := "\nid: demo\nnodes:\n  - {name: a, type: kali}\n"
	if err := os.WriteFile(sc, []byte(body), 0o600); err != nil {
		t.Fatalf("write descriptor: %v", err)
	}

	typesDir := t.TempDir()
	// Execute-only: ReadFile(typesDir/kali.yaml) still correctly resolves to
	// ENOENT (search permission lets the kernel confirm absence), but
	// ReadDir(typesDir) cannot list its subfolders without read permission.
	defer chmodRestore(t, typesDir, 0o100)()

	r := NewRepository(root, typesDir, t.TempDir())
	if _, err := r.MaterializeTypes(t.Context(), "demo"); err == nil {
		t.Fatal("expected an error when the shared library's subfolders cannot be listed")
	}
}

// TestTypeLoaderDecodeError checks typeLoader surfaces a DecodeType
// failure for a type file that reads fine but does not parse as a valid node
// type (here: an unknown field, rejected by KnownFields(true)).
func TestTypeLoaderDecodeError(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	sc := filepath.Join(root, "demo", "src", "scenario.yaml")
	body := "\nid: demo\nnodes:\n  - {name: a, type: broken}\n"
	if err := os.WriteFile(sc, []byte(body), 0o600); err != nil {
		t.Fatalf("write descriptor: %v", err)
	}
	localNodes := filepath.Join(root, "demo", "src", "nodes")
	writeNodeType(t, localNodes, "broken.yaml", "runtime: image\nimage: alpine:3.20\nnot_a_real_field: true\n")

	r := NewRepository(root, t.TempDir(), t.TempDir())
	if _, err := r.Load(t.Context(), "demo"); err == nil {
		t.Fatal("expected an error for a node type file with an unknown field")
	}
}

// TestReadTypeFileOtherReadError checks readTypeFile (via typeLoader) surfaces
// a read failure that is not "not exist" (here: EACCES on the type file)
// distinctly from a genuinely absent type.
func TestReadTypeFileOtherReadError(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	sc := filepath.Join(root, "demo", "src", "scenario.yaml")
	body := "\nid: demo\nnodes:\n  - {name: a, type: kali}\n"
	if err := os.WriteFile(sc, []byte(body), 0o600); err != nil {
		t.Fatalf("write descriptor: %v", err)
	}
	localNodes := filepath.Join(root, "demo", "src", "nodes")
	writeNodeType(t, localNodes, "kali.yaml", "runtime: image\nimage: kalilinux/kali-rolling:latest\n")
	defer chmodRestore(t, filepath.Join(localNodes, "kali.yaml"), 0o000)()

	r := NewRepository(root, t.TempDir(), t.TempDir())
	if _, err := r.Load(t.Context(), "demo"); err == nil {
		t.Fatal("expected an error when the local type file cannot be read")
	}
}

// TestReadTypeFileRecursiveReadDirMissing checks a missing shared-library
// directory makes a type not found rather than an error.
func TestReadTypeFileRecursiveReadDirMissing(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	sc := filepath.Join(root, "demo", "src", "scenario.yaml")
	body := "\nid: demo\nnodes:\n  - {name: a, type: ghost}\n"
	if err := os.WriteFile(sc, []byte(body), 0o600); err != nil {
		t.Fatalf("write descriptor: %v", err)
	}

	r := NewRepository(root, filepath.Join(t.TempDir(), "absent-shared-library"), t.TempDir())
	_, err := r.Load(t.Context(), "demo")
	if err == nil || !strings.Contains(err.Error(), "unknown type") {
		t.Fatalf("Load() error = %v, want an unknown-type error, not a directory error", err)
	}
}

// TestReadTypeFileSubfolderReadError checks readTypeFile's one-level-deep
// shared-library fallback surfaces a read error that is not "not exist" from
// inside a subfolder, distinctly from the type simply not being there.
func TestReadTypeFileSubfolderReadError(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	sc := filepath.Join(root, "demo", "src", "scenario.yaml")
	body := "\nid: demo\nnodes:\n  - {name: a, type: kali}\n"
	if err := os.WriteFile(sc, []byte(body), 0o600); err != nil {
		t.Fatalf("write descriptor: %v", err)
	}

	typesDir := t.TempDir()
	sub := filepath.Join(typesDir, "attack")
	writeNodeType(t, sub, "kali.yaml", "runtime: image\nimage: kalilinux/kali-rolling:latest\n")
	defer chmodRestore(t, filepath.Join(sub, "kali.yaml"), 0o000)()

	r := NewRepository(root, typesDir, t.TempDir())
	if _, err := r.Load(t.Context(), "demo"); err == nil {
		t.Fatal("expected an error when the shared-library subfolder's type file cannot be read")
	}
}

// TestListTypesReadDirError checks ListTypes surfaces a root-listing failure
// that is not "not exist" (here: EACCES), distinctly from
// TestListTypesMissingDir's "the library was never created" case.
func TestListTypesReadDirError(t *testing.T) {
	typesDir := t.TempDir()
	defer chmodRestore(t, typesDir, 0o000)()

	r := NewRepository(t.TempDir(), typesDir, t.TempDir())
	if _, err := r.ListTypes(t.Context(), ""); err == nil {
		t.Fatal("expected an error when the node-types root cannot be listed")
	}
}

// TestListTypesSubfolderReadDirError checks listTypesIn surfaces a subfolder
// listing failure rather than skipping it silently.
func TestListTypesSubfolderReadDirError(t *testing.T) {
	typesDir := t.TempDir()
	sub := filepath.Join(typesDir, "attack")
	if err := os.MkdirAll(sub, 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	defer chmodRestore(t, sub, 0o000)()

	r := NewRepository(t.TempDir(), typesDir, t.TempDir())
	if _, err := r.ListTypes(t.Context(), ""); err == nil {
		t.Fatal("expected an error when a shared-library subfolder cannot be listed")
	}
}

// TestCreateTypeMkdirAllFails checks CreateType surfaces an os.MkdirAll
// failure preparing the custom node-types dir (here: colliding with a plain
// file) rather than silently discarding the body.
func TestCreateTypeMkdirAllFails(t *testing.T) {
	typesDir := t.TempDir()
	customDir := filepath.Join(t.TempDir(), customCategory)
	if err := os.WriteFile(customDir, []byte("x"), 0o644); err != nil {
		t.Fatalf("seed a colliding file: %v", err)
	}

	r := NewRepository(t.TempDir(), typesDir, customDir)
	body := []byte("runtime: image\nimage: alpine:3.20\n")
	if err := r.CreateType(t.Context(), "newtype", body); err == nil {
		t.Fatal("expected an error when the custom node-types dir cannot be created")
	}
}

// TestCreateTypeDuplicateCheckReadError checks CreateType fails, rather than
// returning ErrTypeExists, when the library's subfolders cannot be listed.
func TestCreateTypeDuplicateCheckReadError(t *testing.T) {
	typesDir := t.TempDir()
	defer chmodRestore(t, typesDir, 0o100)()

	r := NewRepository(t.TempDir(), typesDir, t.TempDir())
	body := []byte("runtime: image\nimage: alpine:3.20\n")
	if err := r.CreateType(t.Context(), "newtype", body); err == nil {
		t.Fatal("expected an error when the shared library's duplicate check cannot list subfolders")
	}
}

// TestDeleteTypeRemoveFails checks DeleteType surfaces an os.Remove failure
// (here: the custom node-types dir made unwritable after the file was
// created) distinctly from ErrTypeNotFound.
func TestDeleteTypeRemoveFails(t *testing.T) {
	typesDir := t.TempDir()
	customDir := t.TempDir()
	r := NewRepository(t.TempDir(), typesDir, customDir)
	body := []byte("runtime: image\nimage: alpine:3.20\n")
	if err := r.CreateType(t.Context(), "mytype", body); err != nil {
		t.Fatalf("CreateType: %v", err)
	}

	defer chmodRestore(t, customDir, 0o500)()

	if err := r.DeleteType(t.Context(), "mytype", typeRevision(body)); err == nil {
		t.Fatal("expected an error when the custom node-types dir cannot be written to")
	}
}

// TestCustomTypePathStatError checks customTypePath (via UpdateType) surfaces
// a Stat failure that is not "not exist" (here: EACCES on the custom
// node-types dir itself) distinctly from ErrTypeNotFound.
func TestCustomTypePathStatError(t *testing.T) {
	typesDir := t.TempDir()
	customDir := t.TempDir()
	defer chmodRestore(t, customDir, 0o000)()

	r := NewRepository(t.TempDir(), typesDir, customDir)
	body := []byte("runtime: image\nimage: alpine:3.20\n")
	_, err := r.UpdateType(t.Context(), "sometype", "r1", body)
	if err == nil {
		t.Fatal("expected an error when the custom node-types dir cannot be statted into")
	}
}

// TestDecodeTypeFileReadError checks decodeTypeFile (via ListTypes) surfaces
// a read failure on a present-but-unreadable type file rather than treating
// it as absent.
func TestDecodeTypeFileReadError(t *testing.T) {
	typesDir := t.TempDir()
	writeNodeType(t, typesDir, "kali.yaml", "runtime: image\nimage: kalilinux/kali-rolling:latest\n")
	defer chmodRestore(t, filepath.Join(typesDir, "kali.yaml"), 0o000)()

	r := NewRepository(t.TempDir(), typesDir, t.TempDir())
	if _, err := r.ListTypes(t.Context(), ""); err == nil {
		t.Fatal("expected an error when a root-level type file cannot be read")
	}
}
