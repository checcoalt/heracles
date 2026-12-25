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

	"heracles/backend/domain/scenario"
	"heracles/backend/domain/vcs"
)

const testMaxBytes = 1 << 20

// testMaxEntries is the import entry limit the archive tests use.
const testMaxEntries = 1000

// testLimits are the import limits the archive tests use.
var testLimits = withLimits(testMaxBytes, testMaxEntries)

// withLimits returns import limits of maxBytes in all and maxEntries entries.
func withLimits(maxBytes int64, maxEntries int) vcs.SubtreeLimits {
	return vcs.SubtreeLimits{MaxFiles: maxEntries, MaxFileBytes: testMaxBytes, MaxTotalBytes: maxBytes, MaxPathBytes: 1024}
}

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

// TestExportArchivesTheSource checks an export holds the descriptor and the
// author's files.
func TestExportArchivesTheSource(t *testing.T) {
	root := t.TempDir()
	srcDir := filepath.Join(root, "demo", "src")
	mustMkdir(t, srcDir)
	writeFile(t, filepath.Join(srcDir, "scenario.yaml"), "nodes:\n  - {name: n, image: box:1}\n")
	mustMkdir(t, filepath.Join(srcDir, "files"))
	writeFile(t, filepath.Join(srcDir, "files", "note.txt"), "hello")

	rc, err := exportForTest(NewRepository(root, t.TempDir(), t.TempDir(), nil), "demo")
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
}

// TestExportImportRoundTrip checks an exported scenario imports and loads.
func TestExportImportRoundTrip(t *testing.T) {
	root := t.TempDir()
	srcDir := filepath.Join(root, "demo", "src")
	mustMkdir(t, srcDir)
	writeFile(t, filepath.Join(srcDir, "scenario.yaml"), "nodes:\n  - {name: n, image: box:1}\n")

	repo := NewRepository(root, t.TempDir(), t.TempDir(), nil)
	rc, err := exportForTest(repo, "demo")
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	var archive bytes.Buffer
	if _, err := io.Copy(&archive, rc); err != nil {
		t.Fatalf("drain: %v", err)
	}
	_ = rc.Close()

	// Import into a fresh id.
	if _, err := repo.Import(t.Context(), "copy", &archive, testLimits); err != nil {
		t.Fatalf("Import: %v", err)
	}
	sc, err := NewRepository(root, t.TempDir(), t.TempDir(), nil).Load(t.Context(), "copy")
	if err != nil {
		t.Fatalf("Load after import: %v", err)
	}
	if sc.Nodes[0].Image == nil || sc.Nodes[0].Image.Ref != "box:1" {
		t.Fatalf("imported node image = %+v", sc.Nodes[0].Image)
	}
}

// TestImportRefusesExisting checks Import returns ErrExists for a taken id.
func TestImportRefusesExisting(t *testing.T) {
	root := t.TempDir()
	mustMkdir(t, filepath.Join(root, "demo", "src"))
	archive := makeArchive(t, map[string]string{"src/scenario.yaml": "nodes: []\n"})
	_, err := NewRepository(root, t.TempDir(), t.TempDir(), nil).Import(t.Context(), "demo", bytes.NewReader(archive), testLimits)
	if !errors.Is(err, ErrExists) {
		t.Fatalf("expected ErrExists, got %v", err)
	}
}

// TestImportRejectsTraversal checks Import refuses a ".." entry.
func TestImportRejectsTraversal(t *testing.T) {
	root := t.TempDir()
	archive := makeArchive(t, map[string]string{"../escape.yaml": "x"})
	if _, err := NewRepository(root, t.TempDir(), t.TempDir(), nil).Import(t.Context(), "evil", bytes.NewReader(archive), testLimits); !errors.Is(err, scenario.ErrInvalidContent) {
		t.Fatal("expected a traversal path to be rejected")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(root), "escape.yaml")); err == nil {
		t.Fatal("traversal wrote outside the root")
	}
}

// TestImportRejectsOutsideSrc checks Import refuses an entry outside src/.
func TestImportRejectsOutsideSrc(t *testing.T) {
	root := t.TempDir()
	archive := makeArchive(t, map[string]string{"var/leak.txt": "x", "src/scenario.yaml": "nodes: []\n"})
	if _, err := NewRepository(root, t.TempDir(), t.TempDir(), nil).Import(t.Context(), "x", bytes.NewReader(archive), testLimits); !errors.Is(err, scenario.ErrInvalidContent) {
		t.Fatal("expected an entry outside src/ to be rejected")
	}
}

// TestImportAcceptsArchivePackedOnMacOS checks the "./" root of an archive is
// taken, and the AppleDouble "._" entries macOS tar adds are named and never
// written.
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
		{name: "./src/scenario.yaml", body: "nodes: []\n"},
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
	ignored, err := NewRepository(root, t.TempDir(), t.TempDir(), nil).Import(t.Context(), "mac", &buf, testLimits)
	if err != nil {
		t.Fatalf("Import of a macOS-packed archive: %v", err)
	}
	if want := "./._src ./src/._scenario.yaml ./src/nodes/._box.yaml"; strings.Join(ignored, " ") != want {
		t.Errorf("left out %q, want %q", ignored, want)
	}
	err = filepath.WalkDir(filepath.Join(root, "mac"), func(p string, d fs.DirEntry, err error) error {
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
	if _, err := NewRepository(root, t.TempDir(), t.TempDir(), nil).Import(t.Context(), "x", bytes.NewReader(archive), testLimits); !errors.Is(err, scenario.ErrInvalidContent) {
		t.Fatal("expected an archive without a descriptor to be rejected")
	}
}

// TestImportEnforcesByteBudget checks an archive over the byte limit is
// refused, naming the limit, and nothing is committed.
func TestImportEnforcesByteBudget(t *testing.T) {
	root := t.TempDir()
	archive := makeArchive(t, map[string]string{"src/scenario.yaml": strings.Repeat("a", 64)})
	_, err := NewRepository(root, t.TempDir(), t.TempDir(), nil).Import(t.Context(), "x", bytes.NewReader(archive), withLimits(8, testMaxEntries))
	if !errors.Is(err, scenario.ErrInvalidContent) || !strings.Contains(err.Error(), "8-byte limit") {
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
	archive := makeArchive(t, map[string]string{"src/scenario.yaml": "bogus: true\n"})
	if _, err := NewRepository(root, t.TempDir(), t.TempDir(), nil).Import(t.Context(), "x", bytes.NewReader(archive), testLimits); !errors.Is(err, scenario.ErrInvalidContent) {
		t.Fatal("expected an invalid scenario to be rejected")
	}
	if _, err := os.Stat(filepath.Join(root, "x")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("invalid import left a directory behind")
	}
	// The staging directory must be cleaned up too.
	entries, _ := os.ReadDir(root)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), stagingPrefix) {
			t.Fatalf("staging directory leaked: %s", e.Name())
		}
	}
}

// TestImportRejectsInvalidID checks Import refuses a malformed id.
func TestImportRejectsInvalidID(t *testing.T) {
	if _, err := NewRepository(t.TempDir(), t.TempDir(), t.TempDir(), nil).Import(t.Context(), "../x", bytes.NewReader(nil), testLimits); !errors.Is(err, ErrInvalidID) {
		t.Fatal("expected an invalid id to be rejected")
	}
}

// TestCreateScaffoldsEmptyScenario checks Create writes a minimal, valid
// descriptor that Load can then read back.
func TestCreateScaffoldsEmptyScenario(t *testing.T) {
	root := t.TempDir()
	r := NewRepository(root, t.TempDir(), t.TempDir(), nil)

	if err := r.Create(t.Context(), "demo", "Demo Scenario", "A demo plant.", "Gauge", ""); err != nil {
		t.Fatalf("Create: %v", err)
	}

	sc, err := r.Load(t.Context(), "demo")
	if err != nil {
		t.Fatalf("Load after Create: %v", err)
	}
	if sc.Name != "Demo Scenario" {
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
	r := NewRepository(root, t.TempDir(), t.TempDir(), nil)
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
	if err := NewRepository(t.TempDir(), t.TempDir(), t.TempDir(), nil).Create(t.Context(), "../x", "x", "", "", ""); err == nil {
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
	archive := makeArchive(t, map[string]string{"src/scenario.yaml": "nodes: []\n", "src/a": "", "src/b": ""})
	_, err := NewRepository(root, t.TempDir(), t.TempDir(), nil).Import(t.Context(), "x", bytes.NewReader(archive), withLimits(testMaxBytes, 2))
	if !errors.Is(err, scenario.ErrInvalidContent) || !strings.Contains(err.Error(), "more than 2 entries") {
		t.Fatalf("Import = %v, want the entry limit refusal", err)
	}
	if _, err := os.Stat(filepath.Join(root, "x")); err == nil {
		t.Fatal("over-limit import was committed")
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
