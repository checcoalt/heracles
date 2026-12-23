package storage

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"heracles/backend/domain/scenario"
	"heracles/backend/domain/scenario/scenariotest"
	"heracles/backend/schema"
)

// writeScenarioDir lays down <root>/<id>/src/scenario.yaml with a minimal valid
// descriptor, and the fixture node types in its src/nodes/.
func writeScenarioDir(t *testing.T, root, id string) {
	t.Helper()
	dir := filepath.Join(root, id, "src")
	scenariotest.WriteTypes(t, filepath.Join(dir, "nodes"))
	body := "\nid: " + id + "\nsignals:\n  - id: s\n"
	if err := os.WriteFile(filepath.Join(dir, "scenario.yaml"), []byte(body), 0o600); err != nil {
		t.Fatalf("write descriptor: %v", err)
	}
}

// TestIDs checks IDs lists only subdirectories that hold a descriptor, sorted,
// ignoring stray files and descriptor-less directories.
func TestIDs(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "bravo")
	writeScenarioDir(t, root, "alpha")
	// A directory without a descriptor must be skipped.
	if err := os.MkdirAll(filepath.Join(root, "empty"), 0o750); err != nil {
		t.Fatalf("mkdir empty: %v", err)
	}
	// A stray file at the root must be ignored.
	if err := os.WriteFile(filepath.Join(root, "note.txt"), []byte("x"), 0o600); err != nil {
		t.Fatalf("write note: %v", err)
	}

	ids, err := NewRepository(root, t.TempDir(), t.TempDir()).IDs(t.Context())
	if err != nil {
		t.Fatalf("IDs() = %v", err)
	}
	if len(ids) != 2 || ids[0] != "alpha" || ids[1] != "bravo" {
		t.Fatalf("IDs() = %v, want [alpha bravo]", ids)
	}
}

// TestIDsMissingRoot checks a non-existent root surfaces an error.
func TestIDsMissingRoot(t *testing.T) {
	if _, err := NewRepository(filepath.Join(t.TempDir(), "absent"), t.TempDir(), t.TempDir()).IDs(t.Context()); err == nil {
		t.Fatal("IDs() = nil error, want an error for a missing root")
	}
}

// TestDir checks Dir and SrcDir return absolute paths for a valid id and
// reject ids that could escape the root.
func TestDir(t *testing.T) {
	r := NewRepository("scenarios", "nodes", t.TempDir())
	dir, err := r.Dir("demo")
	if err != nil {
		t.Fatalf("Dir(demo) = %v", err)
	}
	if !filepath.IsAbs(dir) {
		t.Fatalf("Dir(demo) = %q, want an absolute path", dir)
	}
	for _, bad := range []string{"", ".", "..", "a/b", "../evil"} {
		if _, err := r.Dir(bad); err == nil {
			t.Errorf("Dir(%q) should be rejected", bad)
		}
	}
	if src, err := r.SrcDir("demo"); err != nil || src != filepath.Join(dir, "src") {
		t.Fatalf("SrcDir(demo) = %q, %v, want %q", src, err, filepath.Join(dir, "src"))
	}
	if _, err := r.SrcDir(".."); err == nil {
		t.Error("SrcDir(..) should be rejected")
	}
}

// TestLoad checks Load parses a present descriptor and errors on a bad id or a
// missing scenario.
func TestLoad(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir())

	sc, err := r.Load(t.Context(), "demo")
	if err != nil {
		t.Fatalf("Load(demo) = %v", err)
	}
	if sc.ID != "demo" {
		t.Fatalf("loaded scenario ID = %q, want demo", sc.ID)
	}

	if _, err := r.Load(t.Context(), "../evil"); err == nil {
		t.Error("Load with an escaping id should error")
	}
	if _, err := r.Load(t.Context(), "absent"); err == nil {
		t.Error("Load of a missing scenario should error")
	}
}

// TestDelete checks Delete removes a scenario directory.
func TestDelete(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir())

	if _, err := r.Delete(t.Context(), "demo"); err != nil {
		t.Fatalf("Delete(demo) = %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "demo")); !os.IsNotExist(err) {
		t.Fatalf("scenario directory still exists, err = %v", err)
	}
}

// TestDeleteMissing checks Delete fails for an absent scenario.
func TestDeleteMissing(t *testing.T) {
	r := NewRepository(t.TempDir(), t.TempDir(), t.TempDir())
	if _, err := r.Delete(t.Context(), "absent"); err == nil {
		t.Error("Delete of a missing scenario should error")
	}
}

// TestDeleteEscapingID checks Delete refuses an id escaping the root.
func TestDeleteEscapingID(t *testing.T) {
	r := NewRepository(t.TempDir(), t.TempDir(), t.TempDir())
	if _, err := r.Delete(t.Context(), "../evil"); err == nil {
		t.Error("Delete with an escaping id should error")
	}
}

// writeNodeType writes a minimal valid node-type file at <dir>/<name>.
func writeNodeType(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatalf("mkdir %q: %v", dir, err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
		t.Fatalf("write %q: %v", name, err)
	}
}

// TestListTypes checks ListTypes reports a root-level type (category ""), a
// type nested one subfolder deep (category = subfolder name), sorted by
// category then id, with its UI block carried through.
func TestListTypes(t *testing.T) {
	typesDir := t.TempDir()
	writeNodeType(t, typesDir, "linux.yaml", "runtime: image\nimage: debian:12-slim\n")
	writeNodeType(t, filepath.Join(typesDir, "attack"), "kali.yaml",
		"runtime: image\nimage: kalilinux/kali-rolling:latest\nui:\n  icon: Terminal\n  label: \"Kali Attacker\"\n")
	writeNodeType(t, filepath.Join(typesDir, "network"), "vyos.yaml",
		"runtime: vm\nvm: {disk: vyos.qcow2, cpu: 2, memory_mib: 2048, firmware: bios, nic: virtio}\n")

	r := NewRepository(t.TempDir(), typesDir, t.TempDir())
	types, err := r.ListTypes(t.Context(), "")
	if err != nil {
		t.Fatalf("ListTypes() = %v", err)
	}
	if len(types) != 3 {
		t.Fatalf("ListTypes() returned %d types, want 3: %+v", len(types), types)
	}

	// Sorted by category ("" < "attack" < "network") then id.
	if types[0].Category != "" || types[0].ID != "linux" {
		t.Errorf("types[0] = %+v, want category \"\" id linux", types[0])
	}
	if types[1].Category != "attack" || types[1].ID != "kali" {
		t.Errorf("types[1] = %+v, want category attack id kali", types[1])
	}
	if types[1].Node.UI == nil || types[1].Node.UI.Icon != "Terminal" || types[1].Node.UI.Label != "Kali Attacker" {
		t.Errorf("types[1].Node.UI = %+v, want {Terminal, Kali Attacker}", types[1].Node.UI)
	}
	if types[2].Category != "network" || types[2].ID != "vyos" {
		t.Errorf("types[2] = %+v, want category network id vyos", types[2])
	}
	if types[2].Node.Runtime != schema.RuntimeVM || types[2].Node.VM == nil || types[2].Node.VM.Disk != "vyos.qcow2" {
		t.Errorf("types[2].Node = %+v, want a vm node with disk vyos.qcow2", types[2].Node)
	}
}

// TestListTypesScenarioLocalOverride checks ListTypes with a scenario id
// reports that scenario's own src/nodes/ copy of a type over the shared one.
func TestListTypesScenarioLocalOverride(t *testing.T) {
	typesDir := t.TempDir()
	writeNodeType(t, typesDir, "linux.yaml", "runtime: image\nimage: debian:12-slim\n")

	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	localDir := filepath.Join(root, "demo", "src", "nodes")
	if err := os.MkdirAll(localDir, 0o750); err != nil {
		t.Fatalf("mkdir local nodes dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(localDir, "linux.yaml"), []byte("runtime: image\nimage: alpine:3.20\n"), 0o600); err != nil {
		t.Fatalf("write local override: %v", err)
	}

	r := NewRepository(root, typesDir, t.TempDir())

	shared, err := r.ListTypes(t.Context(), "")
	if err != nil {
		t.Fatalf("ListTypes(\"\") = %v", err)
	}
	if len(shared) != 1 || shared[0].Node.Image == nil || shared[0].Node.Image.Ref != "debian:12-slim" {
		t.Fatalf("ListTypes(\"\") = %+v, want the shared library's own debian:12-slim", shared)
	}

	scoped, err := r.ListTypes(t.Context(), "demo")
	if err != nil {
		t.Fatalf("ListTypes(\"demo\") = %v", err)
	}
	if len(scoped) != 1 || scoped[0].Node.Image == nil || scoped[0].Node.Image.Ref != "alpine:3.20" {
		t.Fatalf("ListTypes(\"demo\") = %+v, want demo's own local override (alpine:3.20)", scoped)
	}
}

// TestListTypesBusRuntime checks a runtime: bus type (e.g. can-bus.yaml)
// under a category folder like "field" is decoded and listed with its UI block.
func TestListTypesBusRuntime(t *testing.T) {
	typesDir := t.TempDir()
	writeNodeType(t, filepath.Join(typesDir, "field"), "can-bus.yaml",
		"runtime: bus\nui:\n  icon: Activity\n  label: \"CAN Bus (ISO 11898)\"\n  description: \"Shared CAN broadcast medium\"\n")

	r := NewRepository(t.TempDir(), typesDir, t.TempDir())
	types, err := r.ListTypes(t.Context(), "")
	if err != nil {
		t.Fatalf("ListTypes() = %v", err)
	}
	if len(types) != 1 {
		t.Fatalf("ListTypes() returned %d types, want 1: %+v", len(types), types)
	}
	if types[0].ID != "can-bus" || types[0].Category != "field" || types[0].Node.Runtime != schema.RuntimeBus {
		t.Errorf("types[0] = %+v, want id can-bus category field runtime bus", types[0])
	}
	if types[0].Node.UI == nil || types[0].Node.UI.Icon != "Activity" || types[0].Node.UI.Label != "CAN Bus (ISO 11898)" {
		t.Errorf("types[0].Node.UI = %+v, want {Activity, CAN Bus (ISO 11898)}", types[0].Node.UI)
	}
}

// TestListTypesSortsByIDWithinCategory checks types sharing a category are
// ordered by id.
func TestListTypesSortsByIDWithinCategory(t *testing.T) {
	typesDir := t.TempDir()
	writeNodeType(t, filepath.Join(typesDir, "attack"), "zeta.yaml", "runtime: image\nimage: debian:12-slim\n")
	writeNodeType(t, filepath.Join(typesDir, "attack"), "alpha.yaml", "runtime: image\nimage: debian:12-slim\n")

	r := NewRepository(t.TempDir(), typesDir, t.TempDir())
	types, err := r.ListTypes(t.Context(), "")
	if err != nil {
		t.Fatalf("ListTypes() = %v", err)
	}
	if len(types) != 2 || types[0].ID != "alpha" || types[1].ID != "zeta" {
		t.Fatalf("ListTypes() = %+v, want [alpha zeta] within the shared category", types)
	}
}

// TestListTypesIgnoresNestedSubfolder checks listTypesIn skips a directory
// entry one level below a category subfolder (the shared library is only
// ever one level deep), rather than erroring or recursing into it.
func TestListTypesIgnoresNestedSubfolder(t *testing.T) {
	typesDir := t.TempDir()
	writeNodeType(t, filepath.Join(typesDir, "attack"), "kali.yaml", "runtime: image\nimage: debian:12-slim\n")
	if err := os.MkdirAll(filepath.Join(typesDir, "attack", "nested"), 0o750); err != nil {
		t.Fatalf("mkdir nested: %v", err)
	}

	r := NewRepository(t.TempDir(), typesDir, t.TempDir())
	types, err := r.ListTypes(t.Context(), "")
	if err != nil {
		t.Fatalf("ListTypes() = %v", err)
	}
	if len(types) != 1 || types[0].ID != "kali" {
		t.Fatalf("ListTypes() = %+v, want just [kali], the nested dir ignored", types)
	}
}

// TestListTypesMalformedInSubfolder is TestListTypesMalformed's counterpart
// one level down, exercising listTypesIn's own decodeTypeFile error branch
// rather than ListTypes' root-level one.
func TestListTypesMalformedInSubfolder(t *testing.T) {
	typesDir := t.TempDir()
	writeNodeType(t, filepath.Join(typesDir, "attack"), "broken.yaml", "runtime: not-a-real-runtime\n")

	r := NewRepository(t.TempDir(), typesDir, t.TempDir())
	if _, err := r.ListTypes(t.Context(), ""); err == nil {
		t.Error("ListTypes() with a malformed type file in a subfolder should error")
	}
}

// TestListTypesRejectsInvalidIDFromFilename checks decodeTypeFile rejects a
// .yaml file whose name, minus the extension, is not a valid id (here: a file
// literally named "..yaml", whose id would be ".").
func TestListTypesRejectsInvalidIDFromFilename(t *testing.T) {
	typesDir := t.TempDir()
	writeNodeType(t, typesDir, "..yaml", "runtime: image\nimage: debian:12-slim\n")

	r := NewRepository(t.TempDir(), typesDir, t.TempDir())
	if _, err := r.ListTypes(t.Context(), ""); err == nil {
		t.Error("ListTypes() with a \"..yaml\" file should error")
	}
}

// TestListTypesRejectsMalformedYAML checks decodeTypeFile surfaces a
// DecodeType parse failure (malformed YAML) distinctly from
// TestListTypesMalformed's semantically-invalid-but-well-formed case.
func TestListTypesRejectsMalformedYAML(t *testing.T) {
	typesDir := t.TempDir()
	writeNodeType(t, typesDir, "broken.yaml", "not: [valid")

	r := NewRepository(t.TempDir(), typesDir, t.TempDir())
	if _, err := r.ListTypes(t.Context(), ""); err == nil {
		t.Error("ListTypes() with malformed YAML should error")
	}
}

// TestListTypesMissingDir checks a non-existent node-types directory reports
// an empty list, not an error (a fresh install may have no shared library yet).
func TestListTypesMissingDir(t *testing.T) {
	r := NewRepository(t.TempDir(), filepath.Join(t.TempDir(), "absent"), t.TempDir())
	types, err := r.ListTypes(t.Context(), "")
	if err != nil {
		t.Fatalf("ListTypes() = %v, want no error for a missing dir", err)
	}
	if types != nil {
		t.Fatalf("ListTypes() = %v, want nil for a missing dir", types)
	}
}

// TestListTypesMalformed checks a malformed type file surfaces an error rather
// than being silently skipped, matching typeLoader's existing behavior.
func TestListTypesMalformed(t *testing.T) {
	typesDir := t.TempDir()
	writeNodeType(t, typesDir, "broken.yaml", "runtime: not-a-real-runtime\n")

	r := NewRepository(t.TempDir(), typesDir, t.TempDir())
	if _, err := r.ListTypes(t.Context(), ""); err == nil {
		t.Error("ListTypes() with a malformed type file should error")
	}
}

// TestListTypesIgnoresNonYAML checks a stray non-.yaml file under the library
// root or a subfolder is skipped, not treated as a type.
func TestListTypesIgnoresNonYAML(t *testing.T) {
	typesDir := t.TempDir()
	writeNodeType(t, typesDir, "README.md", "not a node type")
	writeNodeType(t, typesDir, "linux.yaml", "runtime: image\nimage: debian:12-slim\n")

	r := NewRepository(t.TempDir(), typesDir, t.TempDir())
	types, err := r.ListTypes(t.Context(), "")
	if err != nil {
		t.Fatalf("ListTypes() = %v", err)
	}
	if len(types) != 1 || types[0].ID != "linux" {
		t.Fatalf("ListTypes() = %+v, want just [linux]", types)
	}
}

// minimalTypeBody is a complete, valid node-type definition used by the
// authoring tests.
const minimalTypeBody = "# my box\nruntime: image\nimage: debian:12-slim\n"

// TestCreateType checks CreateType persists the body verbatim under the custom
// category and that ListTypes immediately reports the new type.
func TestCreateType(t *testing.T) {
	typesDir := t.TempDir()
	customDir := t.TempDir()
	r := NewRepository(t.TempDir(), typesDir, customDir)

	if err := r.CreateType(t.Context(), "my_box", []byte(minimalTypeBody)); err != nil {
		t.Fatalf("CreateType() = %v", err)
	}
	got, err := os.ReadFile(filepath.Join(customDir, "my_box.yaml"))
	if err != nil {
		t.Fatalf("read created type: %v", err)
	}
	if string(got) != minimalTypeBody {
		t.Fatalf("stored body = %q, want the input verbatim %q", got, minimalTypeBody)
	}

	types, err := r.ListTypes(t.Context(), "")
	if err != nil {
		t.Fatalf("ListTypes() = %v", err)
	}
	if len(types) != 1 || types[0].ID != "my_box" || types[0].Category != "custom" {
		t.Fatalf("ListTypes() = %+v, want [my_box in custom]", types)
	}
}

// TestCreateTypeDuplicate checks CreateType refuses an id already taken
// anywhere in the library - at the root, in a framework subfolder, or under
// custom itself - with ErrTypeExists.
func TestCreateTypeDuplicate(t *testing.T) {
	typesDir := t.TempDir()
	writeNodeType(t, typesDir, "rootly.yaml", minimalTypeBody)
	writeNodeType(t, filepath.Join(typesDir, "attack"), "kali.yaml", minimalTypeBody)
	r := NewRepository(t.TempDir(), typesDir, t.TempDir())
	if err := r.CreateType(t.Context(), "mine", []byte(minimalTypeBody)); err != nil {
		t.Fatalf("CreateType(mine) = %v", err)
	}

	for _, id := range []string{"rootly", "kali", "mine"} {
		if err := r.CreateType(t.Context(), id, []byte(minimalTypeBody)); !errors.Is(err, ErrTypeExists) {
			t.Errorf("CreateType(%q) = %v, want ErrTypeExists", id, err)
		}
	}
}

// TestCreateTypeInvalid checks CreateType rejects bad ids and bad bodies
// without writing anything to the library.
func TestCreateTypeInvalid(t *testing.T) {
	typesDir := t.TempDir()
	customDir := t.TempDir()
	r := NewRepository(t.TempDir(), typesDir, customDir)

	longID := strings.Repeat("a", 64)
	for _, id := range []string{"", "9box", "My_Box", "a-b", "../evil", "a/b", longID} {
		if err := r.CreateType(t.Context(), id, []byte(minimalTypeBody)); err == nil {
			t.Errorf("CreateType(%q) should reject the id", id)
		}
	}

	badBodies := map[string]string{
		"malformed yaml":  "runtime: [",
		"unknown field":   "runtime: image\nimage: debian:12\nbogus: 1\n",
		"invalid runtime": "runtime: not-a-real-runtime\n",
		"missing image":   "runtime: image\n",
		"explicit name":   "name: intruder\n" + minimalTypeBody,
		"type reference":  "type: kali\n",
	}
	for what, body := range badBodies {
		if err := r.CreateType(t.Context(), "my_box", []byte(body)); err == nil {
			t.Errorf("CreateType with %s should be rejected", what)
		}
	}

	if _, err := os.Stat(filepath.Join(customDir, "my_box.yaml")); !os.IsNotExist(err) {
		t.Fatalf("a rejected create must not leave a file behind, stat err = %v", err)
	}
}

// TestUpdateType checks UpdateType replaces a custom type's body verbatim.
func TestUpdateType(t *testing.T) {
	typesDir := t.TempDir()
	customDir := t.TempDir()
	r := NewRepository(t.TempDir(), typesDir, customDir)
	if err := r.CreateType(t.Context(), "my_box", []byte(minimalTypeBody)); err != nil {
		t.Fatalf("CreateType() = %v", err)
	}

	updated := "runtime: image\nimage: alpine:3.20\nui:\n  label: Mine\n"
	rev, err := r.UpdateType(t.Context(), "my_box", typeRevision([]byte(minimalTypeBody)), []byte(updated))
	if err != nil {
		t.Fatalf("UpdateType() = %v", err)
	}
	if rev != typeRevision([]byte(updated)) {
		t.Fatalf("revision = %q, want the digest of the written body", rev)
	}
	got, err := os.ReadFile(filepath.Join(customDir, "my_box.yaml"))
	if err != nil {
		t.Fatalf("read updated type: %v", err)
	}
	if string(got) != updated {
		t.Fatalf("stored body = %q, want %q", got, updated)
	}
}

// TestUpdateTypeNotFound checks UpdateType reports ErrTypeNotFound for an
// absent id and for a framework type outside custom/, which stays untouched.
func TestUpdateTypeNotFound(t *testing.T) {
	typesDir := t.TempDir()
	writeNodeType(t, filepath.Join(typesDir, "attack"), "kali.yaml", minimalTypeBody)
	r := NewRepository(t.TempDir(), typesDir, t.TempDir())

	for _, id := range []string{"absent", "kali"} {
		if _, err := r.UpdateType(t.Context(), id, typeRevision([]byte(minimalTypeBody)), []byte(minimalTypeBody)); !errors.Is(err, ErrTypeNotFound) {
			t.Errorf("UpdateType(%q) = %v, want ErrTypeNotFound", id, err)
		}
	}
	got, err := os.ReadFile(filepath.Join(typesDir, "attack", "kali.yaml"))
	if err != nil || string(got) != minimalTypeBody {
		t.Fatalf("framework type changed: body %q, err %v", got, err)
	}
}

// TestUpdateTypeInvalidBody checks a bad body is rejected before the existing
// file is touched.
func TestUpdateTypeInvalidBody(t *testing.T) {
	typesDir := t.TempDir()
	customDir := t.TempDir()
	r := NewRepository(t.TempDir(), typesDir, customDir)
	if err := r.CreateType(t.Context(), "my_box", []byte(minimalTypeBody)); err != nil {
		t.Fatalf("CreateType() = %v", err)
	}

	if _, err := r.UpdateType(t.Context(), "my_box", typeRevision([]byte(minimalTypeBody)), []byte("runtime: [")); err == nil {
		t.Fatal("UpdateType with malformed YAML should be rejected")
	}
	got, err := os.ReadFile(filepath.Join(customDir, "my_box.yaml"))
	if err != nil || string(got) != minimalTypeBody {
		t.Fatalf("a rejected update must leave the file intact: body %q, err %v", got, err)
	}
}

// TestUpdateTypeRevision checks UpdateType refuses a missing or stale
// expected revision without touching the file, and that ListTypes reports
// the revision an update must name.
func TestUpdateTypeRevision(t *testing.T) {
	customDir := t.TempDir()
	r := NewRepository(t.TempDir(), t.TempDir(), customDir)
	if err := r.CreateType(t.Context(), "my_box", []byte(minimalTypeBody)); err != nil {
		t.Fatalf("CreateType() = %v", err)
	}
	types, err := r.ListTypes(t.Context(), "")
	if err != nil || len(types) != 1 || types[0].Revision != typeRevision([]byte(minimalTypeBody)) {
		t.Fatalf("ListTypes() = %+v (err %v), want my_box with its content revision", types, err)
	}

	updated := []byte("runtime: image\nimage: alpine:3.20\n")
	if _, err := r.UpdateType(t.Context(), "my_box", "", updated); !errors.Is(err, ErrTypeRevisionRequired) {
		t.Fatalf("UpdateType(no revision) = %v, want ErrTypeRevisionRequired", err)
	}
	if _, err := r.UpdateType(t.Context(), "my_box", "stale", updated); !errors.Is(err, ErrTypeStale) {
		t.Fatalf("UpdateType(stale revision) = %v, want ErrTypeStale", err)
	}
	got, err := os.ReadFile(filepath.Join(customDir, "my_box.yaml"))
	if err != nil || string(got) != minimalTypeBody {
		t.Fatalf("a refused update must leave the file intact: body %q, err %v", got, err)
	}
}

// TestTypeRevision checks the revision follows the content: equal bytes give
// equal revisions, any change gives another.
func TestTypeRevision(t *testing.T) {
	a, b := typeRevision([]byte("x")), typeRevision([]byte("y"))
	if a != typeRevision([]byte("x")) || a == b || len(a) != revisionHexLen {
		t.Fatalf("typeRevision = %q/%q, want stable, distinct, %d hex chars", a, b, revisionHexLen)
	}
}

// TestDeleteType checks DeleteType refuses a missing or stale revision and
// removes a custom type at its current one, after which ListTypes
// no longer reports it and the id is free for re-creation.
func TestDeleteType(t *testing.T) {
	typesDir := t.TempDir()
	r := NewRepository(t.TempDir(), typesDir, t.TempDir())
	if err := r.CreateType(t.Context(), "my_box", []byte(minimalTypeBody)); err != nil {
		t.Fatalf("CreateType() = %v", err)
	}

	if err := r.DeleteType(t.Context(), "my_box", ""); !errors.Is(err, ErrTypeRevisionRequired) {
		t.Fatalf("DeleteType() without revision = %v, want ErrTypeRevisionRequired", err)
	}
	if err := r.DeleteType(t.Context(), "my_box", "stale"); !errors.Is(err, ErrTypeStale) {
		t.Fatalf("DeleteType() with a stale revision = %v, want ErrTypeStale", err)
	}
	if err := r.DeleteType(t.Context(), "my_box", typeRevision([]byte(minimalTypeBody))); err != nil {
		t.Fatalf("DeleteType() = %v", err)
	}
	types, err := r.ListTypes(t.Context(), "")
	if err != nil {
		t.Fatalf("ListTypes() = %v", err)
	}
	if len(types) != 0 {
		t.Fatalf("ListTypes() after delete = %+v, want empty", types)
	}
	if err := r.CreateType(t.Context(), "my_box", []byte(minimalTypeBody)); err != nil {
		t.Fatalf("CreateType after delete = %v, want the id to be free again", err)
	}
}

// TestDeleteTypeNotFound checks DeleteType rejects an invalid id, an absent id,
// and a framework type outside custom/, which stays on disk.
func TestDeleteTypeNotFound(t *testing.T) {
	typesDir := t.TempDir()
	writeNodeType(t, filepath.Join(typesDir, "attack"), "kali.yaml", minimalTypeBody)
	r := NewRepository(t.TempDir(), typesDir, t.TempDir())

	if err := r.DeleteType(t.Context(), "../evil", "rev"); err == nil {
		t.Error("DeleteType with an escaping id should be rejected")
	}
	for _, id := range []string{"absent", "kali"} {
		if err := r.DeleteType(t.Context(), id, "rev"); !errors.Is(err, ErrTypeNotFound) {
			t.Errorf("DeleteType(%q) = %v, want ErrTypeNotFound", id, err)
		}
	}
	if _, err := os.Stat(filepath.Join(typesDir, "attack", "kali.yaml")); err != nil {
		t.Fatalf("framework type must survive: %v", err)
	}
}

// TestCreateTypeResolvesFromScenario checks the authored type is immediately
// usable: a scenario node referencing it by `type:` resolves against the
// custom category like any other library type.
func TestCreateTypeResolvesFromScenario(t *testing.T) {
	typesDir := t.TempDir()
	root := t.TempDir()
	r := NewRepository(root, typesDir, t.TempDir())
	if err := r.CreateType(t.Context(), "my_box", []byte(minimalTypeBody)); err != nil {
		t.Fatalf("CreateType() = %v", err)
	}

	dir := filepath.Join(root, "demo", "src")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	body := "id: demo\nnodes:\n  - name: box1\n    type: my_box\n"
	if err := os.WriteFile(filepath.Join(dir, "scenario.yaml"), []byte(body), 0o600); err != nil {
		t.Fatalf("write descriptor: %v", err)
	}

	sc, err := r.Load(t.Context(), "demo")
	if err != nil {
		t.Fatalf("Load(demo) = %v", err)
	}
	if len(sc.Nodes) != 1 || sc.Nodes[0].Image == nil || sc.Nodes[0].Image.Ref != "debian:12-slim" {
		t.Fatalf("resolved node = %+v, want image ref debian:12-slim from the type", sc.Nodes[0])
	}
}

// TestEncodeTypeRoundTrip checks a node encoded as a type body validates and
// decodes back to the same node, named after the type id.
func TestEncodeTypeRoundTrip(t *testing.T) {
	limit := int64(64)
	node := schema.Node{
		Name:     "ignored",
		Runtime:  schema.RuntimeImage,
		Image:    &schema.ImageSource{Ref: "debian:12"},
		Cmd:      []string{"sleep", "infinity"},
		Env:      []string{"A=1"},
		UI:       &schema.NodeUI{Label: "Box"},
		Security: &schema.ContainerSecurity{PidsLimit: &limit, CapAdd: []schema.Capability{schema.CapabilityNetRaw}},
	}
	body, err := scenario.EncodeType(node)
	if err != nil {
		t.Fatalf("EncodeType: %v", err)
	}
	if strings.Contains(string(body), "name:") {
		t.Fatalf("type body carries a name:\n%s", body)
	}
	if err := scenario.ValidateTypeBody("box", body); err != nil {
		t.Fatalf("validateTypeBody: %v", err)
	}
	nt, err := decodeTypeBytes(body, "box", "custom")
	if err != nil {
		t.Fatalf("decodeTypeBytes: %v", err)
	}
	node.Name = "box"
	if !reflect.DeepEqual(nt.Node, node) {
		t.Fatalf("round trip = %+v, want %+v", nt.Node, node)
	}
}

// TestDecodeTypeBytesRefusesName checks a type file naming itself is refused
// on read as on write.
func TestDecodeTypeBytesRefusesName(t *testing.T) {
	if _, err := decodeTypeBytes([]byte("name: x\nruntime: image\nimage: debian:12\n"), "box", ""); err == nil {
		t.Fatal("type with a name accepted")
	}
}

// TestPendingTypeIDs checks a shared type a scenario references is pending
// until materialized into its src/nodes/.
func TestPendingTypeIDs(t *testing.T) {
	root, shared := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(shared, "box.yaml"), "runtime: image\nimage: {ref: shared:latest}\n")
	mustMkdir(t, filepath.Join(root, "demo", "src"))
	writeFile(t, filepath.Join(root, "demo", "src", "scenario.yaml"), "id: demo\nnodes:\n  - {name: n, type: box}\n")
	r := NewRepository(root, shared, t.TempDir())
	if got, err := r.PendingTypeIDs(t.Context(), "demo"); err != nil || !reflect.DeepEqual(got, []string{"box"}) {
		t.Fatalf("PendingTypeIDs = %v, %v, want [box]", got, err)
	}
	if _, err := r.MaterializeTypes(t.Context(), "demo"); err != nil {
		t.Fatalf("MaterializeTypes: %v", err)
	}
	if got, err := r.PendingTypeIDs(t.Context(), "demo"); err != nil || len(got) != 0 {
		t.Fatalf("PendingTypeIDs after materializing = %v, %v, want none", got, err)
	}
	if _, err := r.PendingTypeIDs(t.Context(), "ghost"); err == nil {
		t.Fatal("PendingTypeIDs of a missing scenario succeeded")
	}
}

// TestLoadScenarioDir checks a staged scenario is loaded and validated as a
// load would read it.
func TestLoadScenarioDir(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "good")
	r := NewRepository(root, t.TempDir(), t.TempDir())
	if sc, err := r.LoadScenarioDir(t.Context(), filepath.Join(root, "good"), "good"); err != nil || sc == nil {
		t.Fatalf("valid dir refused: %v", err)
	}
	mustMkdir(t, filepath.Join(root, "bad", "src"))
	writeFile(t, filepath.Join(root, "bad", "src", "scenario.yaml"), "id: bad\nnodes:\n  - {name: n, type: missing}\n")
	if _, err := r.LoadScenarioDir(t.Context(), filepath.Join(root, "bad"), "bad"); err == nil {
		t.Fatal("dir referencing a missing type accepted")
	}
}

// TestWriteEditingSessionsRefusesBadID checks a session id the reader would
// refuse is never written.
func TestWriteEditingSessionsRefusesBadID(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir())
	if err := r.WriteEditingSessions(t.Context(), "demo", "inst", []EditingSession{{ID: "bad id!"}}); err == nil {
		t.Fatal("invalid session id written")
	}
}
