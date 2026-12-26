package storage

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"heracles/backend/domain/scenario"
	"heracles/backend/schema"
)

// writeScenarioDir lays down <root>/<id>/src/scenario.yaml with a minimal valid
// descriptor.
func writeScenarioDir(t *testing.T, root, id string) {
	t.Helper()
	dir := filepath.Join(root, id, "src")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	body := "nodes:\n  - {name: solo, image: \"alpine:3.20\"}\n"
	if err := os.WriteFile(filepath.Join(dir, "scenario.yaml"), []byte(body), 0o600); err != nil {
		t.Fatalf("write descriptor: %v", err)
	}
}

// TestIDs checks IDs lists only subdirectories that hold a descriptor, sorted,
// ignoring stray files, descriptor-less directories and names that are no id.
func TestIDs(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "bravo")
	writeScenarioDir(t, root, "alpha")
	writeScenarioDir(t, root, "Bad Name")
	// A directory without a descriptor must be skipped.
	if err := os.MkdirAll(filepath.Join(root, "empty"), 0o750); err != nil {
		t.Fatalf("mkdir empty: %v", err)
	}
	// A stray file at the root must be ignored.
	if err := os.WriteFile(filepath.Join(root, "note.txt"), []byte("x"), 0o600); err != nil {
		t.Fatalf("write note: %v", err)
	}

	ids, err := NewRepository(root, t.TempDir(), t.TempDir(), nil).IDs(t.Context())
	if err != nil {
		t.Fatalf("IDs() = %v", err)
	}
	if len(ids) != 2 || ids[0] != "alpha" || ids[1] != "bravo" {
		t.Fatalf("IDs() = %v, want [alpha bravo]", ids)
	}
}

// TestIDsKeepsAnUnreadableScenario checks a scenario whose descriptor cannot be
// looked at, for any reason but its absence, keeps its place.
func TestIDsKeepsAnUnreadableScenario(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "locked")
	if err := os.MkdirAll(filepath.Join(root, "odd"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "odd", "src"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	defer chmodRestore(t, filepath.Join(root, "locked"), 0)()
	ids, err := NewRepository(root, t.TempDir(), t.TempDir(), nil).IDs(t.Context())
	if err != nil || !slices.Equal(ids, []string{"locked", "odd"}) {
		t.Fatalf("IDs() = %v, %v, want [locked odd]", ids, err)
	}
}

// TestIDsMissingRoot checks a non-existent root surfaces an error.
func TestIDsMissingRoot(t *testing.T) {
	if _, err := NewRepository(filepath.Join(t.TempDir(), "absent"), t.TempDir(), t.TempDir(), nil).IDs(t.Context()); err == nil {
		t.Fatal("IDs() = nil error, want an error for a missing root")
	}
}

// TestDir checks Dir and SrcDir return absolute paths for a valid id and
// reject ids that could escape the root.
func TestDir(t *testing.T) {
	r := NewRepository(t.TempDir(), "nodes", t.TempDir(), nil)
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
	r := NewRepository(root, t.TempDir(), t.TempDir(), nil)

	sc, err := r.Load(t.Context(), "demo")
	if err != nil {
		t.Fatalf("Load(demo) = %v", err)
	}
	if len(sc.Nodes) != 1 {
		t.Fatalf("loaded scenario = %+v, want its node", sc)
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
	r := NewRepository(root, t.TempDir(), t.TempDir(), nil)

	if _, err := r.Delete(t.Context(), "demo"); err != nil {
		t.Fatalf("Delete(demo) = %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "demo")); !os.IsNotExist(err) {
		t.Fatalf("scenario directory still exists, err = %v", err)
	}
}

// TestDeleteMissing checks Delete fails for an absent scenario.
func TestDeleteMissing(t *testing.T) {
	r := NewRepository(t.TempDir(), t.TempDir(), t.TempDir(), nil)
	if _, err := r.Delete(t.Context(), "absent"); err == nil {
		t.Error("Delete of a missing scenario should error")
	}
}

// TestDeleteEscapingID checks Delete refuses an id escaping the root.
func TestDeleteEscapingID(t *testing.T) {
	r := NewRepository(t.TempDir(), t.TempDir(), t.TempDir(), nil)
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

// TestListTypes checks ListTypes returns the catalog's types, of their
// folder's category, and the user's, of their file's, as one list sorted by id;
// any other file, at the catalog's root or deeper than its categories, is none.
func TestListTypes(t *testing.T) {
	typesDir, customDir := t.TempDir(), t.TempDir()
	writeNodeType(t, filepath.Join(typesDir, "network"), "switch.yaml", minimalTypeBody)
	writeNodeType(t, filepath.Join(typesDir, "field"), "can-bus.yaml", "runtime: bus\nui: {icon: Activity, label: CAN Bus}\n")
	writeNodeType(t, customDir, "mine.yaml", minimalTypeBody)
	writeNodeType(t, customDir, "vyos.yaml", "category: network\n"+minimalTypeBody)
	for _, dir := range []string{typesDir, filepath.Join(typesDir, "network", "nested"), filepath.Join(customDir, "nested")} {
		writeNodeType(t, dir, "elsewhere.yaml", minimalTypeBody)
	}
	writeNodeType(t, filepath.Join(typesDir, "field"), "README.md", "not a node type")

	types, err := NewRepository(t.TempDir(), typesDir, customDir, nil).ListTypes(t.Context())
	if err != nil {
		t.Fatalf("ListTypes() = %v", err)
	}
	image := schema.Node{Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "debian:12-slim"}}
	inNetwork := image
	inNetwork.Category = "network"
	want := []schema.NodeType{
		{ID: "can-bus", Node: schema.Node{Runtime: schema.RuntimeBus, Category: "field", UI: &schema.NodeUI{Icon: "Activity", Label: "CAN Bus"}}},
		{ID: "mine", Node: image, Custom: true},
		{ID: "switch", Node: inNetwork},
		{ID: "vyos", Node: inNetwork, Custom: true},
	}
	for i := range types {
		if types[i].Revision == "" {
			t.Errorf("type %s has no revision", types[i].ID)
		}
		types[i].Revision = ""
	}
	if !reflect.DeepEqual(types, want) {
		t.Fatalf("ListTypes() = %+v, want %+v", types, want)
	}
}

// TestListTypesMissingDirs checks a missing catalog is an error, which does not
// read as a missing resource, and a missing custom directory holds no type.
func TestListTypesMissingDirs(t *testing.T) {
	absent := filepath.Join(t.TempDir(), "absent")
	_, err := NewRepository(t.TempDir(), absent, t.TempDir(), nil).ListTypes(t.Context())
	if err == nil || errors.Is(err, os.ErrNotExist) || !strings.Contains(err.Error(), absent) {
		t.Errorf("ListTypes() without a catalog = %v, want an error naming it", err)
	}
	if types, err := NewRepository(t.TempDir(), t.TempDir(), absent, nil).ListTypes(t.Context()); err != nil || len(types) != 0 {
		t.Errorf("ListTypes() without a custom directory = %v, %v, want no type", types, err)
	}
}

// TestListTypesTakenID checks a user's file with the id of a built-in type is
// listed with the reason, next to the built-in one, and can be deleted alone
// but not updated.
func TestListTypesTakenID(t *testing.T) {
	typesDir, customDir := t.TempDir(), t.TempDir()
	writeNodeType(t, filepath.Join(typesDir, "network"), "switch.yaml", minimalTypeBody)
	writeNodeType(t, customDir, "switch.yaml", minimalTypeBody)
	r := NewRepository(t.TempDir(), typesDir, customDir, nil)
	types, err := r.ListTypes(t.Context())
	if err != nil || len(types) != 2 {
		t.Fatalf("ListTypes() = %+v, %v, want both", types, err)
	}
	builtIn, taken := types[0], types[1]
	if builtIn.Custom || builtIn.LoadError != "" || builtIn.Node.Runtime == "" {
		t.Errorf("built-in = %+v, want it usable", builtIn)
	}
	if !taken.Custom || taken.LoadError != "the id is taken by a built-in type" || !reflect.DeepEqual(taken.Node, schema.Node{}) {
		t.Errorf("user's = %+v, want the reason and no node", taken)
	}
	if _, err := r.UpdateType(t.Context(), "switch", taken.Revision, []byte(minimalTypeBody)); !errors.Is(err, ErrTypeExists) {
		t.Fatalf("UpdateType() = %v, want ErrTypeExists", err)
	}
	if err := r.DeleteType(t.Context(), "switch", taken.Revision); err != nil {
		t.Fatalf("DeleteType() = %v", err)
	}
	if types, err = r.ListTypes(t.Context()); err != nil || len(types) != 1 || types[0].Custom {
		t.Fatalf("ListTypes() after the delete = %+v, %v, want the built-in alone", types, err)
	}
}

// TestListTypesKeepsTheReadableOnes checks a type file that cannot be used, for
// any reason, is listed with why and hides no other type, and has a revision
// when it can be deleted.
func TestListTypesKeepsTheReadableOnes(t *testing.T) {
	typesDir, customDir := t.TempDir(), t.TempDir()
	writeNodeType(t, filepath.Join(typesDir, "attack"), "good.yaml", minimalTypeBody)
	writeNodeType(t, filepath.Join(typesDir, "attack"), "runtime.yaml", "runtime: not-a-real-runtime\n")
	writeNodeType(t, customDir, "syntax.yaml", "not: [valid")
	for _, id := range []string{"Up", "_x", "."} {
		writeNodeType(t, customDir, id+".yaml", minimalTypeBody)
	}

	types, err := NewRepository(t.TempDir(), typesDir, customDir, nil).ListTypes(t.Context())
	if err != nil {
		t.Fatalf("ListTypes() = %v", err)
	}
	listed := map[string]schema.NodeType{}
	for _, nt := range types {
		listed[nt.ID] = nt
	}
	badID := "invalid node type id"
	for id, want := range map[string]string{"good": "", "runtime": "unknown runtime", "syntax": "parse node type", "Up": badID, "_x": badID, ".": badID} {
		nt, ok := listed[id]
		if !ok || !strings.Contains(nt.LoadError, want) || (want == "") != (nt.LoadError == "") || (nt.Revision == "") != (want == badID) {
			t.Errorf("type %s = %+v (listed %v), want the error %q", id, nt, ok, want)
		}
	}
}

// TestListTypesSkipsAFileThatIsGone checks a file that no longer exists when
// it is read is no type, rather than a broken one.
func TestListTypesSkipsAFileThatIsGone(t *testing.T) {
	customDir := t.TempDir()
	// A dangling link is listed and not found, as a file deleted in between
	if err := os.Symlink(filepath.Join(customDir, "gone"), filepath.Join(customDir, "mine.yaml")); err != nil {
		t.Fatal(err)
	}
	if types, err := NewRepository(t.TempDir(), t.TempDir(), customDir, nil).ListTypes(t.Context()); err != nil || len(types) != 0 {
		t.Fatalf("ListTypes() = %+v, %v, want none", types, err)
	}
}

// TestShippedTypes checks every type of the repository's own catalog can be
// used, under an id of its own.
func TestShippedTypes(t *testing.T) {
	catalog := filepath.Join("..", "..", "..", "..", "nodes")
	types, err := NewRepository(t.TempDir(), catalog, filepath.Join(catalog, "..", "custom-node-examples"), nil).ListTypes(t.Context())
	if err != nil || len(types) == 0 {
		t.Fatalf("ListTypes() = %v, %v", types, err)
	}
	for _, nt := range types {
		if nt.LoadError != "" || nt.Node.Category == "" {
			t.Errorf("type %s = %q, category %q, want it usable in a category", nt.ID, nt.LoadError, nt.Node.Category)
		}
	}
}

// minimalTypeBody is a complete, valid node-type definition used by the
// authoring tests.
const minimalTypeBody = "# my box\nruntime: image\nimage: debian:12-slim\n"

// TestCreateType checks CreateType persists the body verbatim in the custom
// directory and returns the revision ListTypes then reports the new type at.
func TestCreateType(t *testing.T) {
	typesDir := t.TempDir()
	customDir := t.TempDir()
	r := NewRepository(t.TempDir(), typesDir, customDir, nil)

	rev, err := r.CreateType(t.Context(), "my_box", []byte(minimalTypeBody))
	if err != nil {
		t.Fatalf("CreateType() = %v", err)
	}
	got, err := os.ReadFile(filepath.Join(customDir, "my_box.yaml"))
	if err != nil {
		t.Fatalf("read created type: %v", err)
	}
	if string(got) != minimalTypeBody {
		t.Fatalf("stored body = %q, want the input verbatim %q", got, minimalTypeBody)
	}

	types, err := r.ListTypes(t.Context())
	if err != nil {
		t.Fatalf("ListTypes() = %v", err)
	}
	if len(types) != 1 || types[0].ID != "my_box" || !types[0].Custom || types[0].Revision != rev || rev == "" {
		t.Fatalf("ListTypes() = %+v, want [my_box, the user's, at %q]", types, rev)
	}
}

// TestCreateTypeDuplicate checks CreateType refuses an id already taken
// in the library, by a built-in type or by the user's, with ErrTypeExists.
func TestCreateTypeDuplicate(t *testing.T) {
	typesDir := t.TempDir()
	writeNodeType(t, filepath.Join(typesDir, "attack"), "kali.yaml", minimalTypeBody)
	r := NewRepository(t.TempDir(), typesDir, t.TempDir(), nil)
	if _, err := r.CreateType(t.Context(), "mine", []byte(minimalTypeBody)); err != nil {
		t.Fatalf("CreateType(mine) = %v", err)
	}

	for _, id := range []string{"kali", "mine"} {
		if _, err := r.CreateType(t.Context(), id, []byte(minimalTypeBody)); !errors.Is(err, ErrTypeExists) {
			t.Errorf("CreateType(%q) = %v, want ErrTypeExists", id, err)
		}
	}
}

// TestCreateTypeInvalid checks CreateType rejects bad ids and bad bodies
// without writing anything to the library.
func TestCreateTypeInvalid(t *testing.T) {
	typesDir := t.TempDir()
	customDir := t.TempDir()
	r := NewRepository(t.TempDir(), typesDir, customDir, nil)

	longID := strings.Repeat("a", 64)
	for _, id := range []string{"", "9box", "My_Box", "-ab", "../evil", "a/b", longID} {
		if _, err := r.CreateType(t.Context(), id, []byte(minimalTypeBody)); !errors.Is(err, scenario.ErrInvalidContent) {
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
		if _, err := r.CreateType(t.Context(), "my_box", []byte(body)); !errors.Is(err, scenario.ErrInvalidContent) {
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
	r := NewRepository(t.TempDir(), typesDir, customDir, nil)
	if _, err := r.CreateType(t.Context(), "my_box", []byte(minimalTypeBody)); err != nil {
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
	r := NewRepository(t.TempDir(), typesDir, t.TempDir(), nil)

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
	r := NewRepository(t.TempDir(), typesDir, customDir, nil)
	if _, err := r.CreateType(t.Context(), "my_box", []byte(minimalTypeBody)); err != nil {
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

// TestUpdateTypeRevision checks UpdateType refuses an empty or stale
// expected revision without touching the file, and that ListTypes reports
// the revision an update must name.
func TestUpdateTypeRevision(t *testing.T) {
	customDir := t.TempDir()
	r := NewRepository(t.TempDir(), t.TempDir(), customDir, nil)
	if _, err := r.CreateType(t.Context(), "my_box", []byte(minimalTypeBody)); err != nil {
		t.Fatalf("CreateType() = %v", err)
	}
	types, err := r.ListTypes(t.Context())
	if err != nil || len(types) != 1 || types[0].Revision != typeRevision([]byte(minimalTypeBody)) {
		t.Fatalf("ListTypes() = %+v (err %v), want my_box with its content revision", types, err)
	}

	updated := []byte("runtime: image\nimage: alpine:3.20\n")
	for _, rev := range []string{"", "stale"} {
		if _, err := r.UpdateType(t.Context(), "my_box", rev, updated); !errors.Is(err, ErrTypeStale) {
			t.Fatalf("UpdateType(revision %q) = %v, want ErrTypeStale", rev, err)
		}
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

// TestDeleteType checks DeleteType refuses an empty or stale revision and
// removes a custom type at its current one, after which ListTypes
// no longer reports it and the id is free for re-creation.
func TestDeleteType(t *testing.T) {
	typesDir := t.TempDir()
	r := NewRepository(t.TempDir(), typesDir, t.TempDir(), nil)
	if _, err := r.CreateType(t.Context(), "my_box", []byte(minimalTypeBody)); err != nil {
		t.Fatalf("CreateType() = %v", err)
	}

	for _, rev := range []string{"", "stale"} {
		if err := r.DeleteType(t.Context(), "my_box", rev); !errors.Is(err, ErrTypeStale) {
			t.Fatalf("DeleteType(revision %q) = %v, want ErrTypeStale", rev, err)
		}
	}
	if err := r.DeleteType(t.Context(), "my_box", typeRevision([]byte(minimalTypeBody))); err != nil {
		t.Fatalf("DeleteType() = %v", err)
	}
	types, err := r.ListTypes(t.Context())
	if err != nil {
		t.Fatalf("ListTypes() = %v", err)
	}
	if len(types) != 0 {
		t.Fatalf("ListTypes() after delete = %+v, want empty", types)
	}
	if _, err := r.CreateType(t.Context(), "my_box", []byte(minimalTypeBody)); err != nil {
		t.Fatalf("CreateType after delete = %v, want the id to be free again", err)
	}
}

// TestTypeFile checks the file of a user's type is returned as it is on disk,
// valid or not, and that an id that is no user's type is refused.
func TestTypeFile(t *testing.T) {
	typesDir, customDir := t.TempDir(), t.TempDir()
	writeNodeType(t, filepath.Join(typesDir, "attack"), "kali.yaml", minimalTypeBody)
	const byHand = "# written by hand\nui: {label: Mine}   # last things first\nruntime: [\n"
	writeNodeType(t, customDir, "mine.yaml", byHand)
	r := NewRepository(t.TempDir(), typesDir, customDir, nil)

	path, text, err := r.TypeFile(t.Context(), "mine")
	if err != nil || string(text) != byHand || path != filepath.Join(customDir, "mine.yaml") {
		t.Fatalf("TypeFile(mine) = %q, %q, %v; want the file as written", path, text, err)
	}
	for _, id := range []string{"absent", "kali"} {
		if _, _, err := r.TypeFile(t.Context(), id); !errors.Is(err, ErrTypeNotFound) {
			t.Errorf("TypeFile(%q) = %v, want ErrTypeNotFound", id, err)
		}
	}
	if _, _, err := r.TypeFile(t.Context(), "../mine"); !errors.Is(err, scenario.ErrInvalidContent) {
		t.Errorf("TypeFile(../mine) = %v, want ErrInvalidContent", err)
	}
}

// TestDeleteTypeNotFound checks DeleteType rejects an invalid id, an absent id,
// and a framework type outside custom/, which stays on disk.
func TestDeleteTypeNotFound(t *testing.T) {
	typesDir := t.TempDir()
	writeNodeType(t, filepath.Join(typesDir, "attack"), "kali.yaml", minimalTypeBody)
	r := NewRepository(t.TempDir(), typesDir, t.TempDir(), nil)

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

// TestEncodeTypeRoundTrip checks a node encoded as a type body validates and
// decodes back to the same node, without the name.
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
	got, err := scenario.DecodeType(body, "box", "")
	if err != nil {
		t.Fatalf("DecodeType: %v", err)
	}
	node.Name = ""
	if !reflect.DeepEqual(got, node) {
		t.Fatalf("round trip = %+v, want %+v", got, node)
	}
}

// TestLoadScenarioDir checks a staged scenario is loaded and validated as a
// load would read it.
func TestLoadScenarioDir(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "good")
	r := NewRepository(root, t.TempDir(), t.TempDir(), nil)
	if sc, err := r.LoadScenarioDir(t.Context(), filepath.Join(root, "good"), "good"); err != nil || sc == nil {
		t.Fatalf("valid dir refused: %v", err)
	}
	mustMkdir(t, filepath.Join(root, "bad", "src"))
	writeFile(t, filepath.Join(root, "bad", "src", "scenario.yaml"), "nodes:\n  - {name: n, type: missing}\n")
	if _, err := r.LoadScenarioDir(t.Context(), filepath.Join(root, "bad"), "bad"); err == nil {
		t.Fatal("dir referencing a missing type accepted")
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
