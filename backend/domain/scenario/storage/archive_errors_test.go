package storage

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestExportInvalidID checks Export surfaces r.Dir's own rejection for an id
// that cannot resolve to any directory.
func TestExportInvalidID(t *testing.T) {
	r := NewRepository(t.TempDir(), t.TempDir(), t.TempDir())
	if _, err := exportForTest(r, "../escape"); err == nil {
		t.Fatal("expected an error for an invalid scenario id")
	}
}

// TestExportMissingDescriptor checks Export surfaces a read failure for a
// well-formed but absent scenario id.
func TestExportMissingDescriptor(t *testing.T) {
	r := NewRepository(t.TempDir(), t.TempDir(), t.TempDir())
	if _, err := exportForTest(r, "ghost"); err == nil {
		t.Fatal("expected an error for a scenario with no descriptor")
	}
}

// TestExportMalformedDescriptor checks Export surfaces a DecodeDescriptor
// failure for a malformed descriptor already on disk.
func TestExportMalformedDescriptor(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "demo", "src")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "scenario.yaml"), []byte("not: [valid"), 0o600); err != nil {
		t.Fatalf("write malformed descriptor: %v", err)
	}
	r := NewRepository(root, t.TempDir(), t.TempDir())
	if _, err := exportForTest(r, "demo"); err == nil {
		t.Fatal("expected an error for a malformed descriptor")
	}
}

// TestExportPendingTypesError checks exporting fails when a referenced type
// is missing from both the scenario and the shared library.
func TestExportPendingTypesError(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	sc := filepath.Join(root, "demo", "src", "scenario.yaml")
	body := "\nid: demo\nnodes:\n  - {name: a, type: ghost}\n"
	if err := os.WriteFile(sc, []byte(body), 0o600); err != nil {
		t.Fatalf("write descriptor: %v", err)
	}
	r := NewRepository(root, t.TempDir(), t.TempDir())
	if _, err := exportForTest(r, "demo"); err == nil {
		t.Fatal("expected an error when a referenced type is missing everywhere")
	}
}

// TestImportStatError checks Import surfaces a Stat failure on the
// destination that is not "not exist" (here: EACCES on the root), distinctly
// from ErrExists.
func TestImportStatError(t *testing.T) {
	root := t.TempDir()
	defer chmodRestore(t, root, 0o000)()

	r := NewRepository(root, t.TempDir(), t.TempDir())
	if err := r.Import(t.Context(), "demo", bytes.NewReader(nil), testMaxBytes, testMaxEntries); err == nil {
		t.Fatal("expected an error when the root cannot be statted into")
	}
}

// TestImportMkdirTempFails checks Import surfaces an os.MkdirTemp failure
// (here: a root that does not exist) rather than panicking.
func TestImportMkdirTempFails(t *testing.T) {
	r := NewRepository(filepath.Join(t.TempDir(), "absent"), t.TempDir(), t.TempDir())
	if err := r.Import(t.Context(), "demo", bytes.NewReader(nil), testMaxBytes, testMaxEntries); err == nil {
		t.Fatal("expected an error when the scenarios root does not exist")
	}
}

// TestExportRejectsEscapingSymlink checks an export refuses a symlink an
// import would refuse: one pointing outside src/.
func TestExportRejectsEscapingSymlink(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	srcDir := filepath.Join(root, "demo", "src")
	if err := os.Symlink(filepath.Join(srcDir, "scenario.yaml"), filepath.Join(srcDir, "link.yaml")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	r := NewRepository(root, t.TempDir(), t.TempDir())
	rc, err := exportForTest(r, "demo")
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	defer func() { _ = rc.Close() }()
	buf := new(bytes.Buffer)
	if _, err := buf.ReadFrom(rc); err == nil || !strings.Contains(err.Error(), "absolute path") {
		t.Fatalf("read = %v, want the absolute-symlink refusal", err)
	}
}

// TestExportUnreadableSubdirectory checks an export of a scenario with a src/
// subdirectory that cannot be listed fails -- at the scan that precedes the
// snapshot -- rather than silently skipping it.
func TestExportUnreadableSubdirectory(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	sub := filepath.Join(root, "demo", "src", "files")
	if err := os.MkdirAll(sub, 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(sub, "a.py"), []byte("x"), 0o600); err != nil {
		t.Fatalf("seed a file: %v", err)
	}
	defer chmodRestore(t, sub, 0o000)()

	r := NewRepository(root, t.TempDir(), t.TempDir())
	if _, err := exportForTest(r, "demo"); err == nil {
		t.Fatal("expected an error exporting past the unreadable subdirectory")
	}
}

// TestExtractArchiveMkdirAllFails checks extractArchive fails when destDir/src
// cannot be created (here: a plain file is in the way).
func TestExtractArchiveMkdirAllFails(t *testing.T) {
	destDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(destDir, srcRel), []byte("x"), 0o644); err != nil {
		t.Fatalf("seed a colliding file: %v", err)
	}

	archive := makeArchive(t, map[string]string{descriptorRel: "id: demo\n"})
	if err := extractArchive(bytes.NewReader(archive), destDir, testMaxBytes, testMaxEntries); err == nil {
		t.Fatal("expected an error when destDir/src cannot be created")
	}
}

// TestExtractFileOpenFails checks extractFile surfaces an OpenFile failure
// (here: destDir/src made unwritable after MkdirAll ran) rather than losing
// the entry silently.
func TestExtractFileOpenFails(t *testing.T) {
	destDir := t.TempDir()
	srcDir := filepath.Join(destDir, srcRel)
	if err := os.MkdirAll(srcDir, 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	defer chmodRestore(t, srcDir, 0o500)()

	archive := makeArchive(t, map[string]string{descriptorRel: "id: demo\n"})
	if err := extractArchive(bytes.NewReader(archive), destDir, testMaxBytes, testMaxEntries); err == nil {
		t.Fatal("expected an error when the target file cannot be created")
	}
}

// TestExtractArchiveRejectsUnsupportedEntry checks extractArchive refuses an
// entry that is not a file, directory or symlink (here: a FIFO).
func TestExtractArchiveRejectsUnsupportedEntry(t *testing.T) {
	archive := makeTar(t,
		tarEntry{name: descriptorRel, body: "id: demo\n", kind: tar.TypeReg},
		tarEntry{name: srcRel + "/pipe", kind: tar.TypeFifo})
	err := extractArchive(bytes.NewReader(archive), t.TempDir(), testMaxBytes, testMaxEntries)
	if err == nil || !strings.Contains(err.Error(), "unsupported archive entry") {
		t.Fatalf("extractArchive = %v, want an unsupported entry error", err)
	}
}

// TestImportRejectsNonGzip checks extractArchive surfaces a gzip.NewReader
// failure for a stream that is not gzip at all.
func TestImportRejectsNonGzip(t *testing.T) {
	r := NewRepository(t.TempDir(), t.TempDir(), t.TempDir())
	if err := r.Import(t.Context(), "demo", bytes.NewReader([]byte("not a gzip stream")), testMaxBytes, testMaxEntries); err == nil {
		t.Fatal("expected an error importing a non-gzip stream")
	}
}

// TestImportRejectsCorruptTar checks extractArchive surfaces a tar.Reader
// failure for a gzip stream that does not wrap a valid tar.
func TestImportRejectsCorruptTar(t *testing.T) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	if _, err := gz.Write([]byte("not a tar stream, just garbage bytes padded out")); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}

	r := NewRepository(t.TempDir(), t.TempDir(), t.TempDir())
	if err := r.Import(t.Context(), "demo", &buf, testMaxBytes, testMaxEntries); err == nil {
		t.Fatal("expected an error importing a corrupt tar stream")
	}
}

// TestImportRejectsTruncatedEntry checks Import fails on a tar entry shorter
// than its declared size.
func TestImportRejectsTruncatedEntry(t *testing.T) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	body := "id: demo\n"
	hdr := &tar.Header{Name: descriptorRel, Mode: 0o644, Size: int64(len(body)) + 100, Typeflag: tar.TypeReg}
	if err := tw.WriteHeader(hdr); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write([]byte(body)); err != nil {
		t.Fatal(err)
	}
	// Deliberately not calling tw.Close(): a well-formed archive always pads
	// the last entry to its declared size, so closing here would let the tar
	// writer itself reject the mismatch before the reader ever sees it.
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}

	r := NewRepository(t.TempDir(), t.TempDir(), t.TempDir())
	if err := r.Import(t.Context(), "demo", &buf, testMaxBytes, testMaxEntries); err == nil {
		t.Fatal("expected an error importing an entry shorter than its declared size")
	}
}
