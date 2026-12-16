package storage

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testMaxBytes = 1 << 20

// testMaxEntries is the import entry limit the archive tests use.
const testMaxEntries = 1000

// readArchive drains an Export reader into a name->content map of its regular
// file entries.
func readArchive(t *testing.T, rc io.ReadCloser) map[string]string {
	t.Helper()
	defer func() { _ = rc.Close() }()
	gz, err := gzip.NewReader(rc)
	if err != nil {
		t.Fatalf("gzip: %v", err)
	}
	tr := tar.NewReader(gz)
	out := map[string]string{}
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("tar next: %v", err)
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		body, err := io.ReadAll(tr)
		if err != nil {
			t.Fatalf("tar read: %v", err)
		}
		out[hdr.Name] = string(body)
	}
	return out
}

// makeArchive builds a gzip'd tar from a name->content map, for import tests.
func makeArchive(t *testing.T, entries map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range entries {
		hdr := &tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// TestExportInlinesSharedTypesAndKeepsSourcePristine checks an export inlines
// the shared types into src/nodes/ without writing to the live src/.
func TestExportInlinesSharedTypesAndKeepsSourcePristine(t *testing.T) {
	root := t.TempDir()
	shared := t.TempDir()
	srcDir := filepath.Join(root, "demo", "src")
	mustMkdir(t, srcDir)
	writeFile(t, filepath.Join(shared, "box.yaml"), "runtime: image\nimage: {ref: shared:latest}\n")
	writeFile(t, filepath.Join(srcDir, "scenario.yaml"), "id: demo\nnodes:\n  - {name: n, type: box}\n")
	mustMkdir(t, filepath.Join(srcDir, "files"))
	writeFile(t, filepath.Join(srcDir, "files", "note.txt"), "hello")

	rc, err := exportForTest(NewRepository(root, shared, t.TempDir()), "demo")
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	files := readArchive(t, rc)

	if _, ok := files["src/scenario.yaml"]; !ok {
		t.Fatalf("descriptor missing from archive: %v keys", keys(files))
	}
	if files["src/files/note.txt"] != "hello" {
		t.Fatalf("author file not archived: %q", files["src/files/note.txt"])
	}
	if !strings.Contains(files["src/nodes/box.yaml"], "shared:latest") {
		t.Fatalf("shared type not inlined under src/nodes/: %v", keys(files))
	}
	// Export must not have written the shared type into the source on disk.
	if _, err := os.Stat(filepath.Join(srcDir, "nodes", "box.yaml")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Export mutated the source tree: %v", err)
	}
}

// TestExportImportRoundTrip checks an exported scenario imports and loads.
func TestExportImportRoundTrip(t *testing.T) {
	root := t.TempDir()
	shared := t.TempDir()
	srcDir := filepath.Join(root, "demo", "src")
	mustMkdir(t, srcDir)
	writeFile(t, filepath.Join(shared, "box.yaml"), "runtime: image\nimage: {ref: shared:latest}\n")
	writeFile(t, filepath.Join(srcDir, "scenario.yaml"), "id: demo\nnodes:\n  - {name: n, type: box}\n")

	repo := NewRepository(root, shared, t.TempDir())
	rc, err := exportForTest(repo, "demo")
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	var archive bytes.Buffer
	if _, err := io.Copy(&archive, rc); err != nil {
		t.Fatalf("drain: %v", err)
	}
	_ = rc.Close()

	// Import into a fresh id, and prove it resolves without the shared library.
	if err := repo.Import(t.Context(), "copy", &archive, testMaxBytes, testMaxEntries); err != nil {
		t.Fatalf("Import: %v", err)
	}
	sc, err := NewRepository(root, t.TempDir(), t.TempDir()).Load(t.Context(), "copy")
	if err != nil {
		t.Fatalf("Load after import (no shared): %v", err)
	}
	if sc.Nodes[0].Image == nil || sc.Nodes[0].Image.Ref != "shared:latest" {
		t.Fatalf("imported scenario lost its inlined type: %+v", sc.Nodes[0].Image)
	}
}

// TestImportRefusesExisting checks Import returns ErrExists for a taken id.
func TestImportRefusesExisting(t *testing.T) {
	root := t.TempDir()
	mustMkdir(t, filepath.Join(root, "demo", "src"))
	archive := makeArchive(t, map[string]string{"src/scenario.yaml": "id: demo\nnodes: []\n"})
	err := NewRepository(root, t.TempDir(), t.TempDir()).Import(t.Context(), "demo", bytes.NewReader(archive), testMaxBytes, testMaxEntries)
	if !errors.Is(err, ErrExists) {
		t.Fatalf("expected ErrExists, got %v", err)
	}
}

// TestImportRejectsTraversal checks Import refuses a ".." entry.
func TestImportRejectsTraversal(t *testing.T) {
	root := t.TempDir()
	archive := makeArchive(t, map[string]string{"../escape.yaml": "x"})
	if err := NewRepository(root, t.TempDir(), t.TempDir()).Import(t.Context(), "evil", bytes.NewReader(archive), testMaxBytes, testMaxEntries); err == nil {
		t.Fatal("expected a traversal path to be rejected")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(root), "escape.yaml")); err == nil {
		t.Fatal("traversal wrote outside the root")
	}
}

// TestImportRejectsOutsideSrc checks Import refuses an entry outside src/.
func TestImportRejectsOutsideSrc(t *testing.T) {
	root := t.TempDir()
	archive := makeArchive(t, map[string]string{"var/leak.txt": "x", "src/scenario.yaml": "id: x\nnodes: []\n"})
	if err := NewRepository(root, t.TempDir(), t.TempDir()).Import(t.Context(), "x", bytes.NewReader(archive), testMaxBytes, testMaxEntries); err == nil {
		t.Fatal("expected an entry outside src/ to be rejected")
	}
}

// TestImportAcceptsArchivePackedOnMacOS checks the "./" root and AppleDouble
// "._" entries macOS tar adds are skipped and never written.
func TestImportAcceptsArchivePackedOnMacOS(t *testing.T) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	appleDouble := "\x00\x05\x16\x07\x00\x02\x00\x00Mac OS X"
	for _, e := range []struct {
		name, body string
		dir        bool
	}{
		{name: "./", dir: true},
		{name: "./._src", body: appleDouble},
		{name: "./src/", dir: true},
		{name: "./src/._scenario.yaml", body: appleDouble},
		{name: "./src/scenario.yaml", body: "id: mac\nnodes: []\n"},
		{name: "./src/nodes/", dir: true},
		{name: "./src/nodes/._box.yaml", body: appleDouble},
	} {
		hdr := &tar.Header{Name: e.name, Mode: 0o644, Size: int64(len(e.body)), Typeflag: tar.TypeReg}
		if e.dir {
			hdr = &tar.Header{Name: e.name, Mode: 0o755, Typeflag: tar.TypeDir}
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}

	root := t.TempDir()
	if err := NewRepository(root, t.TempDir(), t.TempDir()).Import(t.Context(), "mac", &buf, testMaxBytes, testMaxEntries); err != nil {
		t.Fatalf("Import of a macOS-packed archive: %v", err)
	}
	err := filepath.WalkDir(filepath.Join(root, "mac"), func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if strings.HasPrefix(d.Name(), "._") {
			t.Errorf("AppleDouble entry written to disk: %s", p)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk imported scenario: %v", err)
	}
}

// TestImportRejectsMissingDescriptor checks Import refuses an archive without
// src/scenario.yaml.
func TestImportRejectsMissingDescriptor(t *testing.T) {
	root := t.TempDir()
	archive := makeArchive(t, map[string]string{"src/files/only.txt": "x"})
	if err := NewRepository(root, t.TempDir(), t.TempDir()).Import(t.Context(), "x", bytes.NewReader(archive), testMaxBytes, testMaxEntries); err == nil {
		t.Fatal("expected an archive without a descriptor to be rejected")
	}
}

// TestImportEnforcesByteBudget checks an archive over the byte limit is
// refused, naming the limit, and nothing is committed.
func TestImportEnforcesByteBudget(t *testing.T) {
	root := t.TempDir()
	archive := makeArchive(t, map[string]string{"src/scenario.yaml": strings.Repeat("a", 64)})
	err := NewRepository(root, t.TempDir(), t.TempDir()).Import(t.Context(), "x", bytes.NewReader(archive), 8, testMaxEntries)
	if err == nil || !strings.Contains(err.Error(), "8-byte limit") {
		t.Fatalf("Import = %v, want the 8-byte limit refusal", err)
	}
	if _, err := os.Stat(filepath.Join(root, "x")); err == nil {
		t.Fatal("over-budget import was committed")
	}
}

// TestImportRollsBackInvalidScenario checks an invalid imported scenario
// leaves neither the scenario nor its staging directory.
func TestImportRollsBackInvalidScenario(t *testing.T) {
	root := t.TempDir()
	// Valid tar, but the descriptor is not a valid scenario (unknown field).
	archive := makeArchive(t, map[string]string{"src/scenario.yaml": "id: x\nbogus: true\n"})
	if err := NewRepository(root, t.TempDir(), t.TempDir()).Import(t.Context(), "x", bytes.NewReader(archive), testMaxBytes, testMaxEntries); err == nil {
		t.Fatal("expected an invalid scenario to be rejected")
	}
	if _, err := os.Stat(filepath.Join(root, "x")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("invalid import left a directory behind")
	}
	// The staging directory must be cleaned up too.
	entries, _ := os.ReadDir(root)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".import-") {
			t.Fatalf("staging directory leaked: %s", e.Name())
		}
	}
}

// TestImportRejectsInvalidID checks Import refuses a malformed id.
func TestImportRejectsInvalidID(t *testing.T) {
	if err := NewRepository(t.TempDir(), t.TempDir(), t.TempDir()).Import(t.Context(), "../x", bytes.NewReader(nil), testMaxBytes, testMaxEntries); err == nil {
		t.Fatal("expected an invalid id to be rejected")
	}
}

// TestCreateScaffoldsEmptyScenario checks Create writes a minimal, valid
// descriptor that Load can then read back.
func TestCreateScaffoldsEmptyScenario(t *testing.T) {
	root := t.TempDir()
	r := NewRepository(root, t.TempDir(), t.TempDir())

	if err := r.Create(t.Context(), "demo", "Demo Scenario", "A demo plant.", "Gauge", ""); err != nil {
		t.Fatalf("Create: %v", err)
	}

	sc, err := r.Load(t.Context(), "demo")
	if err != nil {
		t.Fatalf("Load after Create: %v", err)
	}
	if sc.ID != "demo" || sc.Name != "Demo Scenario" {
		t.Fatalf("scenario = %+v, want id demo name %q", sc, "Demo Scenario")
	}
	if sc.Description != "A demo plant." || sc.Icon != "Gauge" {
		t.Fatalf("scenario = %+v, want the authored description and icon", sc)
	}
	if len(sc.Nodes) != 0 || len(sc.Links) != 0 || len(sc.Signals) != 0 {
		t.Fatalf("scenario = %+v, want an empty topology", sc)
	}
}

// TestCreateRefusesExisting checks Create never overwrites an id already in
// use.
func TestCreateRefusesExisting(t *testing.T) {
	root := t.TempDir()
	r := NewRepository(root, t.TempDir(), t.TempDir())
	if err := r.Create(t.Context(), "demo", "First", "", "", ""); err != nil {
		t.Fatalf("Create: %v", err)
	}

	err := r.Create(t.Context(), "demo", "Second", "", "", "")
	if !errors.Is(err, ErrExists) {
		t.Fatalf("expected ErrExists, got %v", err)
	}
	// The original scenario must be left untouched.
	sc, loadErr := r.Load(t.Context(), "demo")
	if loadErr != nil {
		t.Fatalf("Load: %v", loadErr)
	}
	if sc.Name != "First" {
		t.Fatalf("Name = %q, want %q (unchanged)", sc.Name, "First")
	}
}

// TestCreateRejectsInvalidID checks Create refuses a malformed id.
func TestCreateRejectsInvalidID(t *testing.T) {
	if err := NewRepository(t.TempDir(), t.TempDir(), t.TempDir()).Create(t.Context(), "../x", "x", "", "", ""); err == nil {
		t.Fatal("expected an invalid id to be rejected")
	}
}

// keys returns the keys of m.
func keys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// TestImportEnforcesEntryLimit checks an archive with more entries than the
// limit is refused before it is committed.
func TestImportEnforcesEntryLimit(t *testing.T) {
	root := t.TempDir()
	archive := makeArchive(t, map[string]string{"src/scenario.yaml": "id: x\n", "src/a": "", "src/b": ""})
	err := NewRepository(root, t.TempDir(), t.TempDir()).Import(t.Context(), "x", bytes.NewReader(archive), testMaxBytes, 2)
	if err == nil || !strings.Contains(err.Error(), "more than 2 entries") {
		t.Fatalf("Import = %v, want the entry limit refusal", err)
	}
	if _, err := os.Stat(filepath.Join(root, "x")); err == nil {
		t.Fatal("over-limit import was committed")
	}
}

// TestExportImportSymlink checks a symlink inside src/ survives an export
// and an import with its target.
func TestExportImportSymlink(t *testing.T) {
	root := t.TempDir()
	srcDir := filepath.Join(root, "demo", "src")
	mustMkdir(t, filepath.Join(srcDir, "files"))
	writeFile(t, filepath.Join(srcDir, "scenario.yaml"), "id: demo\n")
	writeFile(t, filepath.Join(srcDir, "files", "real.txt"), "hello")
	if err := os.Symlink("real.txt", filepath.Join(srcDir, "files", "alias.txt")); err != nil {
		t.Fatal(err)
	}
	repo := NewRepository(root, t.TempDir(), t.TempDir())
	rc, err := exportForTest(repo, "demo")
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	data, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("read export: %v", err)
	}
	if err := repo.Import(t.Context(), "copy", bytes.NewReader(data), testMaxBytes, testMaxEntries); err != nil {
		t.Fatalf("Import: %v", err)
	}
	if target, err := os.Readlink(filepath.Join(root, "copy", "src", "files", "alias.txt")); err != nil || target != "real.txt" {
		t.Fatalf("imported symlink = %q, %v", target, err)
	}
}

// tarEntry is one entry of an archive built by makeTar.
type tarEntry struct {
	name, body, link string
	kind             byte
}

// makeTar builds a gzip'd tar of entries in order, for import tests that need
// directories or symlinks.
func makeTar(t *testing.T, entries ...tarEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		hdr := &tar.Header{Name: e.name, Typeflag: e.kind, Mode: 0o644, Size: int64(len(e.body)), Linkname: e.link}
		if e.kind != tar.TypeReg {
			hdr.Size = 0
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// TestImportSymlinks checks an imported symlink must resolve inside src/,
// even through another symlink, and that no entry is ever written through a
// symlink outside the staging directory.
func TestImportSymlinks(t *testing.T) {
	descriptor := tarEntry{name: "src/scenario.yaml", body: "id: x\n", kind: tar.TypeReg}
	dirA := tarEntry{name: "src/a/", kind: tar.TypeDir}
	// src/a/b resolves to src/, so "a/b/../.." is src/ lexically but the
	// scenarios root physically.
	up := tarEntry{name: "src/a/b", link: "..", kind: tar.TypeSymlink}
	cases := []struct {
		name    string
		entries []tarEntry
		ok      bool
	}{
		{"absolute target", []tarEntry{descriptor, {name: "src/files/evil", link: "/etc/passwd", kind: tar.TypeSymlink}}, false},
		{"lexical escape", []tarEntry{descriptor, {name: "src/files/evil", link: "../../etc/passwd", kind: tar.TypeSymlink}}, false},
		{"escape through another symlink", []tarEntry{descriptor, dirA, up, {name: "src/c", link: "a/b/../..", kind: tar.TypeSymlink}}, false},
		{"write through an escaping symlink", []tarEntry{dirA, up, {name: "src/c", link: "a/b/../..", kind: tar.TypeSymlink}, {name: "src/c/pwned", body: "x", kind: tar.TypeReg}, descriptor}, false},
		{"chain resolving inside src", []tarEntry{descriptor, dirA, up, {name: "src/c", link: "a/b/scenario.yaml", kind: tar.TypeSymlink}}, true},
		{"symlink over an existing entry", []tarEntry{descriptor, {name: "src/scenario.yaml", link: "x", kind: tar.TypeSymlink}}, false},
		{"symlink beneath a file", []tarEntry{descriptor, {name: "src/scenario.yaml/x", link: "y", kind: tar.TypeSymlink}}, false},
		{"dangling inside src", []tarEntry{descriptor, {name: "src/files/later", link: "missing.txt", kind: tar.TypeSymlink}}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "scenarios")
			mustMkdir(t, root)
			repo := NewRepository(root, t.TempDir(), t.TempDir())
			err := repo.Import(t.Context(), "x", bytes.NewReader(makeTar(t, tc.entries...)), testMaxBytes, testMaxEntries)
			if (err == nil) != tc.ok {
				t.Fatalf("Import = %v, want ok %v", err, tc.ok)
			}
			entries, rerr := os.ReadDir(root)
			if rerr != nil {
				t.Fatal(rerr)
			}
			for _, e := range entries {
				if e.Name() != "x" {
					t.Errorf("scenarios root holds %q after the import", e.Name())
				}
			}
		})
	}
}
