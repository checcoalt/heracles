package storage

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"heracles/backend/domain/scenario"
)

// TestReadWriteFileRoundTrip checks WriteFile content reads back through ReadFile.
func TestReadWriteFileRoundTrip(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir(), nil)

	if err := r.WriteFile(t.Context(), "demo", "files/level_pid.py", "print('hi')", 1<<20); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	got, err := r.ReadFile(t.Context(), "demo", "files/level_pid.py")
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if got != "print('hi')" {
		t.Fatalf("ReadFile = %q, want %q", got, "print('hi')")
	}

	// The file really landed under src/files/, not somewhere else.
	data, err := os.ReadFile(filepath.Join(root, "demo", "src", "files", "level_pid.py"))
	if err != nil {
		t.Fatalf("file not written to the expected path: %v", err)
	}
	if string(data) != "print('hi')" {
		t.Fatalf("on-disk content = %q", data)
	}
}

// TestWriteFileOverwrites checks WriteFile replaces an existing file.
func TestWriteFileOverwrites(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir(), nil)

	if err := r.WriteFile(t.Context(), "demo", "files/a.sh", "first", 1<<20); err != nil {
		t.Fatalf("WriteFile first: %v", err)
	}
	if err := r.WriteFile(t.Context(), "demo", "files/a.sh", "second", 1<<20); err != nil {
		t.Fatalf("WriteFile second: %v", err)
	}
	got, err := r.ReadFile(t.Context(), "demo", "files/a.sh")
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if got != "second" {
		t.Fatalf("ReadFile = %q, want %q", got, "second")
	}
}

// TestWriteFileRejectsOversized checks WriteFile refuses content over maxBytes.
func TestWriteFileRejectsOversized(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir(), nil)

	if err := r.WriteFile(t.Context(), "demo", "files/a.sh", "0123456789", 5); !errors.Is(err, scenario.ErrInvalidContent) {
		t.Fatal("expected an error writing content past the byte cap")
	}
}

// TestWriteFileRejectsMissingScenario checks WriteFile refuses an absent scenario.
func TestWriteFileRejectsMissingScenario(t *testing.T) {
	r := NewRepository(t.TempDir(), t.TempDir(), t.TempDir(), nil)
	if err := r.WriteFile(t.Context(), "ghost", "files/a.sh", "x", 1<<20); err == nil {
		t.Fatal("expected an error writing to a missing scenario")
	}
}

// TestReadFileRejectsMissingScenario checks ReadFile refuses an absent scenario.
func TestReadFileRejectsMissingScenario(t *testing.T) {
	r := NewRepository(t.TempDir(), t.TempDir(), t.TempDir(), nil)
	if _, err := r.ReadFile(t.Context(), "ghost", "files/a.sh"); err == nil {
		t.Fatal("expected an error reading from a missing scenario")
	}
}

// TestReadFileRejectsMissingFile checks ReadFile fails for an absent file.
func TestReadFileRejectsMissingFile(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir(), nil)

	if _, err := r.ReadFile(t.Context(), "demo", "files/absent.sh"); err == nil {
		t.Fatal("expected an error reading a file that was never written")
	}
}

// TestWriteFileRejectsInvalidID checks WriteFile rejects a malformed id.
func TestWriteFileRejectsInvalidID(t *testing.T) {
	r := NewRepository(t.TempDir(), t.TempDir(), t.TempDir(), nil)
	if err := r.WriteFile(t.Context(), "../escape", "files/a.sh", "x", 1<<20); err == nil {
		t.Fatal("expected an error writing to an invalid scenario id")
	}
}

// TestReadFileRejectsUnsafePath checks ReadFile surfaces safeFilesPath's own
// rejection (traversal) rather than only being exercised standalone.
func TestReadFileRejectsUnsafePath(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir(), nil)

	if _, err := r.ReadFile(t.Context(), "demo", "../escape.sh"); err == nil {
		t.Fatal("expected an error reading an unsafe path")
	}
}

// TestWriteFileRejectsUnsafePath is WriteFile's counterpart to
// TestReadFileRejectsUnsafePath.
func TestWriteFileRejectsUnsafePath(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir(), nil)

	if err := r.WriteFile(t.Context(), "demo", "../escape.sh", "x", 1<<20); err == nil {
		t.Fatal("expected an error writing an unsafe path")
	}
}

// TestWriteFileMkdirAllFails checks WriteFile surfaces an error, rather than
// panicking, when src/files/ cannot be created because a plain file already
// occupies that path.
func TestWriteFileMkdirAllFails(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir(), nil)

	// Occupy the files/ directory's own path with a regular file, so MkdirAll
	// fails trying to create a directory there.
	if err := os.WriteFile(filepath.Join(root, "demo", srcRel, FilesDir), []byte("x"), 0o644); err != nil {
		t.Fatalf("seed a colliding file: %v", err)
	}

	if err := r.WriteFile(t.Context(), "demo", "files/a.sh", "x", 1<<20); !errors.Is(err, scenario.ErrInvalidContent) {
		t.Fatal("expected an error when src/files/ cannot be created")
	}
}

// TestSafeFilesPathRejectsTraversal checks safeFilesPath refuses ".." escapes.
func TestSafeFilesPathRejectsTraversal(t *testing.T) {
	srcDir := filepath.Join(t.TempDir(), "src")
	cases := []string{
		"../outside.sh",
		"files/../../outside.sh",
		"/etc/passwd",
		"..",
	}
	for _, rel := range cases {
		if _, err := safeFilesPath(srcDir, rel); err == nil {
			t.Errorf("safeFilesPath(%q) should have been rejected", rel)
		}
	}
}

// TestSafeFilesPathRejectsOutsideFilesDir checks safeFilesPath refuses a path
// under src/ but outside src/files/.
func TestSafeFilesPathRejectsOutsideFilesDir(t *testing.T) {
	srcDir := filepath.Join(t.TempDir(), "src")
	// A path that stays within srcDir but not under srcDir/files/ must still
	// be refused: this API may only ever touch the author's own script
	// files, never the descriptor or the node library.
	for _, rel := range []string{"scenario.yaml", "nodes/box.yaml"} {
		if _, err := safeFilesPath(srcDir, rel); err == nil {
			t.Errorf("safeFilesPath(%q) should have been rejected (outside files/)", rel)
		}
	}
}

// TestListFilesEmptyBeforeAnyFile checks ListFiles is empty without src/files/.
func TestListFilesEmptyBeforeAnyFile(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir(), nil)

	entries, err := r.ListFiles(t.Context(), "demo")
	if err != nil {
		t.Fatalf("ListFiles: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("ListFiles = %v, want empty", entries)
	}
}

// TestListFilesPathIsDirectlyUsableByDeleteFile checks a ListFiles path can
// be passed unchanged to DeleteFile (both relative to src/files/).
func TestListFilesPathIsDirectlyUsableByDeleteFile(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir(), nil)

	if err := r.UploadFile(t.Context(), "demo", "a.bin", strings.NewReader("x"), 1<<20); err != nil {
		t.Fatalf("UploadFile: %v", err)
	}
	entries, err := r.ListFiles(t.Context(), "demo")
	if err != nil {
		t.Fatalf("ListFiles: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("ListFiles = %v, want 1 entry", entries)
	}
	if err := r.DeleteFile(t.Context(), "demo", entries[0].Path); err != nil {
		t.Fatalf("DeleteFile(%q, the exact path ListFiles returned): %v", entries[0].Path, err)
	}
}

// TestListFilesReflectsUploadsAndDirectories checks ListFiles reports uploaded
// files and created directories, sorted.
func TestListFilesReflectsUploadsAndDirectories(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir(), nil)

	if err := r.MakeDirectory(t.Context(), "demo", "plc"); err != nil {
		t.Fatalf("MakeDirectory: %v", err)
	}
	if err := r.UploadFile(t.Context(), "demo", "plc/program.bin", strings.NewReader("binary"), 1<<20); err != nil {
		t.Fatalf("UploadFile: %v", err)
	}
	if err := r.UploadFile(t.Context(), "demo", "top.txt", strings.NewReader("hi"), 1<<20); err != nil {
		t.Fatalf("UploadFile: %v", err)
	}

	entries, err := r.ListFiles(t.Context(), "demo")
	if err != nil {
		t.Fatalf("ListFiles: %v", err)
	}
	want := map[string]bool{"plc": true, "plc/program.bin": false, "top.txt": false}
	if len(entries) != len(want) {
		t.Fatalf("ListFiles = %v, want %d entries", entries, len(want))
	}
	for _, e := range entries {
		isDir, ok := want[e.Path]
		if !ok {
			t.Fatalf("unexpected entry %q", e.Path)
		}
		if e.IsDir != isDir {
			t.Fatalf("entry %q IsDir = %v, want %v", e.Path, e.IsDir, isDir)
		}
		if e.Path == "plc/program.bin" && e.SizeBytes != int64(len("binary")) {
			t.Fatalf("entry %q SizeBytes = %d, want %d", e.Path, e.SizeBytes, len("binary"))
		}
	}
}

// TestListFilesRejectsMissingScenario checks ListFiles refuses an absent scenario.
func TestListFilesRejectsMissingScenario(t *testing.T) {
	r := NewRepository(t.TempDir(), t.TempDir(), t.TempDir(), nil)
	if _, err := r.ListFiles(t.Context(), "ghost"); err == nil {
		t.Fatal("expected an error listing a missing scenario")
	}
}

// TestUploadFileOverwritesAndRoundTrips checks UploadFile writes and overwrites.
func TestUploadFileOverwritesAndRoundTrips(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir(), nil)

	if err := r.UploadFile(t.Context(), "demo", "a.bin", strings.NewReader("first"), 1<<20); err != nil {
		t.Fatalf("UploadFile first: %v", err)
	}
	if err := r.UploadFile(t.Context(), "demo", "a.bin", strings.NewReader("second-content"), 1<<20); err != nil {
		t.Fatalf("UploadFile second: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(root, "demo", "src", "files", "a.bin"))
	if err != nil {
		t.Fatalf("read uploaded file: %v", err)
	}
	if string(data) != "second-content" {
		t.Fatalf("content = %q, want %q", data, "second-content")
	}
}

// TestUploadFileRejectsOversized checks UploadFile refuses content over maxBytes.
func TestUploadFileRejectsOversized(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir(), nil)

	if err := r.UploadFile(t.Context(), "demo", "a.bin", strings.NewReader("0123456789"), 5); !errors.Is(err, scenario.ErrInvalidContent) {
		t.Fatal("expected an error uploading content past the byte cap")
	}
	if _, err := os.Stat(filepath.Join(root, "demo", "src", "files", "a.bin")); !os.IsNotExist(err) {
		t.Fatalf("oversized upload left a file behind: err = %v", err)
	}
}

// TestUploadFileRejectsUnsafePath checks UploadFile refuses an escaping path.
func TestUploadFileRejectsUnsafePath(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir(), nil)

	if err := r.UploadFile(t.Context(), "demo", "../escape.bin", strings.NewReader("x"), 1<<20); err == nil {
		t.Fatal("expected an error uploading an unsafe path")
	}
}

// TestDownloadFileRoundTripsUploadedContent checks DownloadFile streams what was
// uploaded.
func TestDownloadFileRoundTripsUploadedContent(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir(), nil)

	if err := r.UploadFile(t.Context(), "demo", "images/a.png", strings.NewReader("binary-content"), 1<<20); err != nil {
		t.Fatalf("UploadFile: %v", err)
	}
	rc, err := r.DownloadFile(t.Context(), "demo", "images/a.png")
	if err != nil {
		t.Fatalf("DownloadFile: %v", err)
	}
	defer func() { _ = rc.Close() }()
	data, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if string(data) != "binary-content" {
		t.Fatalf("content = %q, want %q", data, "binary-content")
	}
}

// TestDownloadFileRejectsMissing checks DownloadFile returns ErrFileNotFound.
func TestDownloadFileRejectsMissing(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir(), nil)

	if _, err := r.DownloadFile(t.Context(), "demo", "images/ghost.png"); !errors.Is(err, ErrFileNotFound) {
		t.Fatalf("err = %v, want ErrFileNotFound", err)
	}
}

// TestDownloadFileRejectsDirectory checks DownloadFile refuses a directory.
func TestDownloadFileRejectsDirectory(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir(), nil)

	if err := r.MakeDirectory(t.Context(), "demo", "images"); err != nil {
		t.Fatalf("MakeDirectory: %v", err)
	}
	if _, err := r.DownloadFile(t.Context(), "demo", "images"); !errors.Is(err, scenario.ErrInvalidContent) {
		t.Fatal("expected an error downloading a directory")
	}
}

// TestDownloadFileRejectsUnsafePath checks DownloadFile refuses an escaping path.
func TestDownloadFileRejectsUnsafePath(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir(), nil)

	if _, err := r.DownloadFile(t.Context(), "demo", "../escape.bin"); err == nil {
		t.Fatal("expected an error downloading an unsafe path")
	}
}

// TestDownloadFileRejectsMissingScenario checks DownloadFile refuses an absent
// scenario.
func TestDownloadFileRejectsMissingScenario(t *testing.T) {
	root := t.TempDir()
	r := NewRepository(root, t.TempDir(), t.TempDir(), nil)

	if _, err := r.DownloadFile(t.Context(), "ghost", "images/a.png"); err == nil {
		t.Fatal("expected an error for a missing scenario")
	}
}

// TestDeleteFileRemovesFile checks DeleteFile removes a file.
func TestDeleteFileRemovesFile(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir(), nil)

	if err := r.WriteFile(t.Context(), "demo", "files/a.sh", "x", 1<<20); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if err := r.DeleteFile(t.Context(), "demo", "a.sh"); err != nil {
		t.Fatalf("DeleteFile: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "demo", "src", "files", "a.sh")); !os.IsNotExist(err) {
		t.Fatalf("file still present after DeleteFile: err = %v", err)
	}
}

// TestDeleteFileRemovesEmptyDirectory checks DeleteFile removes an empty directory.
func TestDeleteFileRemovesEmptyDirectory(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir(), nil)

	if err := r.MakeDirectory(t.Context(), "demo", "empty"); err != nil {
		t.Fatalf("MakeDirectory: %v", err)
	}
	if err := r.DeleteFile(t.Context(), "demo", "empty"); err != nil {
		t.Fatalf("DeleteFile: %v", err)
	}
}

// TestDeleteFileRejectsNonEmptyDirectory checks DeleteFile returns ErrDirNotEmpty.
func TestDeleteFileRejectsNonEmptyDirectory(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir(), nil)

	if err := r.UploadFile(t.Context(), "demo", "dir/a.bin", strings.NewReader("x"), 1<<20); err != nil {
		t.Fatalf("UploadFile: %v", err)
	}
	err := r.DeleteFile(t.Context(), "demo", "dir")
	if !errors.Is(err, ErrDirNotEmpty) {
		t.Fatalf("DeleteFile err = %v, want ErrDirNotEmpty", err)
	}
}

// TestDeleteFileRejectsMissing checks DeleteFile returns ErrFileNotFound.
func TestDeleteFileRejectsMissing(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir(), nil)

	err := r.DeleteFile(t.Context(), "demo", "absent.sh")
	if !errors.Is(err, ErrFileNotFound) {
		t.Fatalf("DeleteFile err = %v, want ErrFileNotFound", err)
	}
}

// TestDeleteFileRejectsUnsafePath checks DeleteFile refuses an escaping path.
func TestDeleteFileRejectsUnsafePath(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir(), nil)

	if err := r.DeleteFile(t.Context(), "demo", "../escape.sh"); err == nil {
		t.Fatal("expected an error deleting an unsafe path")
	}
}

// TestMakeDirectoryCreatesNestedParents checks MakeDirectory creates parents.
func TestMakeDirectoryCreatesNestedParents(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir(), nil)

	if err := r.MakeDirectory(t.Context(), "demo", "a/b/c"); err != nil {
		t.Fatalf("MakeDirectory: %v", err)
	}
	info, err := os.Stat(filepath.Join(root, "demo", "src", "files", "a", "b", "c"))
	if err != nil || !info.IsDir() {
		t.Fatalf("directory not created: err = %v", err)
	}
}

// TestMakeDirectoryRejectsExistingPath checks MakeDirectory returns ErrFileExists.
func TestMakeDirectoryRejectsExistingPath(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir(), nil)

	if err := r.MakeDirectory(t.Context(), "demo", "a"); err != nil {
		t.Fatalf("MakeDirectory first: %v", err)
	}
	err := r.MakeDirectory(t.Context(), "demo", "a")
	if !errors.Is(err, ErrFileExists) {
		t.Fatalf("MakeDirectory err = %v, want ErrFileExists", err)
	}
}

// TestMakeDirectoryRejectsUnsafePath checks MakeDirectory refuses an escaping path.
func TestMakeDirectoryRejectsUnsafePath(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir(), nil)

	if err := r.MakeDirectory(t.Context(), "demo", "../escape"); err == nil {
		t.Fatal("expected an error creating an unsafe directory")
	}
}

// TestRenameFileMovesFile checks RenameFile moves a file, creating parents.
func TestRenameFileMovesFile(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir(), nil)

	if err := r.WriteFile(t.Context(), "demo", "files/a.sh", "x", 1<<20); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if err := r.RenameFile(t.Context(), "demo", "a.sh", "sub/b.sh"); err != nil {
		t.Fatalf("RenameFile: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "demo", "src", "files", "a.sh")); !os.IsNotExist(err) {
		t.Fatalf("old path still present: err = %v", err)
	}
	data, err := os.ReadFile(filepath.Join(root, "demo", "src", "files", "sub", "b.sh"))
	if err != nil {
		t.Fatalf("new path not written: %v", err)
	}
	if string(data) != "x" {
		t.Fatalf("content = %q, want %q", data, "x")
	}
}

// TestRenameFileMovesDirectoryWithContents checks RenameFile moves a whole directory.
func TestRenameFileMovesDirectoryWithContents(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir(), nil)

	if err := r.UploadFile(t.Context(), "demo", "plc/a.bin", strings.NewReader("x"), 1<<20); err != nil {
		t.Fatalf("UploadFile: %v", err)
	}
	if err := r.RenameFile(t.Context(), "demo", "plc", "controllers/plc"); err != nil {
		t.Fatalf("RenameFile: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "demo", "src", "files", "controllers", "plc", "a.bin")); err != nil {
		t.Fatalf("moved directory's content not found: %v", err)
	}
}

// TestRenameFileRejectsMissingSource checks RenameFile returns ErrFileNotFound.
func TestRenameFileRejectsMissingSource(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir(), nil)

	err := r.RenameFile(t.Context(), "demo", "absent.sh", "b.sh")
	if !errors.Is(err, ErrFileNotFound) {
		t.Fatalf("RenameFile err = %v, want ErrFileNotFound", err)
	}
}

// TestRenameFileRejectsExistingDestination checks RenameFile returns ErrFileExists.
func TestRenameFileRejectsExistingDestination(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir(), nil)

	if err := r.WriteFile(t.Context(), "demo", "files/a.sh", "a", 1<<20); err != nil {
		t.Fatalf("WriteFile a: %v", err)
	}
	if err := r.WriteFile(t.Context(), "demo", "files/b.sh", "b", 1<<20); err != nil {
		t.Fatalf("WriteFile b: %v", err)
	}
	err := r.RenameFile(t.Context(), "demo", "a.sh", "b.sh")
	if !errors.Is(err, ErrFileExists) {
		t.Fatalf("RenameFile err = %v, want ErrFileExists", err)
	}
}

// TestRenameFileRejectsMovingDirectoryIntoItsOwnSubtree checks RenameFile refuses
// a move into the directory's own subtree.
func TestRenameFileRejectsMovingDirectoryIntoItsOwnSubtree(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir(), nil)

	if err := r.MakeDirectory(t.Context(), "demo", "plc"); err != nil {
		t.Fatalf("MakeDirectory: %v", err)
	}
	if err := r.RenameFile(t.Context(), "demo", "plc", "plc/nested"); !errors.Is(err, scenario.ErrInvalidContent) {
		t.Fatal("expected an error moving a directory into its own subtree")
	}
}

// TestRenameFileRejectsUnsafeOldPath checks RenameFile refuses an escaping source.
func TestRenameFileRejectsUnsafeOldPath(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir(), nil)

	if err := r.RenameFile(t.Context(), "demo", "../escape.sh", "b.sh"); err == nil {
		t.Fatal("expected an error renaming from an unsafe path")
	}
}

// TestRenameFileRejectsUnsafeNewPath checks RenameFile refuses an escaping target.
func TestRenameFileRejectsUnsafeNewPath(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir(), nil)

	if err := r.WriteFile(t.Context(), "demo", "files/a.sh", "x", 1<<20); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if err := r.RenameFile(t.Context(), "demo", "a.sh", "../escape.sh"); err == nil {
		t.Fatal("expected an error renaming to an unsafe path")
	}
}

// TestSafeFilesPathAcceptsNested checks safeFilesPath accepts a nested path.
func TestSafeFilesPathAcceptsNested(t *testing.T) {
	srcDir := filepath.Join(t.TempDir(), "src")
	got, err := safeFilesPath(srcDir, "files/sub/dir/a.sh")
	if err != nil {
		t.Fatalf("safeFilesPath: %v", err)
	}
	want := filepath.Join(srcDir, "files", "sub", "dir", "a.sh")
	if got != want {
		t.Fatalf("safeFilesPath = %q, want %q", got, want)
	}
	if !strings.HasPrefix(got, filepath.Join(srcDir, "files")) {
		t.Fatalf("result %q escaped files/", got)
	}
}

// TestOverwritingAScriptKeepsItExecutable checks a write and an upload over an
// executable file leave it executable, and a new file is not.
func TestOverwritingAScriptKeepsItExecutable(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir(), nil)
	const rel = "files/run.sh"
	path := filepath.Join(root, "demo", "src", rel)
	mode := func() os.FileMode {
		t.Helper()
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		return info.Mode().Perm()
	}
	if err := r.WriteFile(t.Context(), "demo", rel, "1", 10); err != nil || mode() != 0o644 {
		t.Fatalf("new file: %v, mode %v", err, mode())
	}
	if err := os.Chmod(path, 0o744); err != nil {
		t.Fatal(err)
	}
	if err := r.WriteFile(t.Context(), "demo", rel, "2", 10); err != nil || mode() != 0o755 {
		t.Fatalf("written over: %v, mode %v", err, mode())
	}
	if err := r.UploadFile(t.Context(), "demo", "run.sh", strings.NewReader("3"), 10); err != nil || mode() != 0o755 {
		t.Fatalf("uploaded over: %v, mode %v", err, mode())
	}
}

// TestReadFileRefusesWhatIsNotText checks a file that is not UTF-8 is refused
// rather than read altered, and still downloads as it is.
func TestReadFileRefusesWhatIsNotText(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	writeNested(t, filepath.Join(root, "demo", "src", "files", "latin.txt"), "citt\xe0")
	r := NewRepository(root, t.TempDir(), t.TempDir(), nil)
	if _, err := r.ReadFile(t.Context(), "demo", "files/latin.txt"); !errors.Is(err, ErrNotText) {
		t.Fatalf("ReadFile = %v, want ErrNotText", err)
	}
	rc, err := r.DownloadFile(t.Context(), "demo", "latin.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rc.Close() }()
	if data, err := io.ReadAll(rc); err != nil || string(data) != "citt\xe0" {
		t.Fatalf("DownloadFile = %q, %v", data, err)
	}
}
