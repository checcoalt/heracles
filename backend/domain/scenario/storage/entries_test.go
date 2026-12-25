package storage

import (
	"archive/tar"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"heracles/backend/domain/scenario"
)

// onlyFiles is what every refusal of a link or a special file says is allowed.
const onlyFiles = "holds only files and directories"

// TestSourceStateRefusesLinksAndSpecialFiles checks a scan of a link, wherever
// it leads, or of a FIFO still gives a state, whose Check refuses the entry by
// name and says how to get out; no snapshot is taken of it.
func TestSourceStateRefusesLinksAndSpecialFiles(t *testing.T) {
	for name, put := range map[string]func(path string) error{
		"a link inside src/": func(path string) error { return os.Symlink("run.py", path) },
		"a link out of src/": func(path string) error { return os.Symlink("/etc/hostname", path) },
		"a link to a folder": func(path string) error { return os.Symlink("../models", path) },
		"a link to nothing":  func(path string) error { return os.Symlink("missing", path) },
		"a FIFO":             func(path string) error { return syscall.Mkfifo(path, 0o600) },
	} {
		t.Run(name, func(t *testing.T) {
			r, srcDir := sourceFixture(t)
			if err := put(filepath.Join(srcDir, "files", "odd")); err != nil {
				t.Fatal(err)
			}
			st := mustObserve(t, r, "demo")
			_, snapErr := r.CreateSnapshot(t.Context(), "demo", st)
			for what, err := range map[string]error{"Check": st.Check(), "CreateSnapshot": snapErr} {
				if !errors.Is(err, ErrInvalidSource) || !strings.Contains(err.Error(), `"src/files/odd"`) || !strings.Contains(err.Error(), onlyFiles) || !strings.Contains(err.Error(), "remove it from the scenario's folder") {
					t.Errorf("%s = %v, want ErrInvalidSource naming src/files/odd", what, err)
				}
			}
			// Not versioned either
			files, err := r.ListWorkingFiles(t.Context(), "demo", nil)
			if err != nil || len(files) != 3 {
				t.Errorf("ListWorkingFiles = %+v, %v; want the three files", files, err)
			}
		})
	}
}

// TestSourceStateRefusesALinkedSrc checks a src/ that is a link is not taken
// for an empty one.
func TestSourceStateRefusesALinkedSrc(t *testing.T) {
	r, srcDir := sourceFixture(t)
	moved := filepath.Join(t.TempDir(), "elsewhere")
	if err := os.Rename(srcDir, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(moved, srcDir); err != nil {
		t.Fatal(err)
	}
	if err := mustObserve(t, r, "demo").Check(); !errors.Is(err, ErrInvalidSource) || !strings.Contains(err.Error(), `"src" is a link`) {
		t.Fatalf("Check = %v, want ErrInvalidSource naming src", err)
	}
}

// TestMissingFilesAreNotFound checks each call on a file already there says it
// is missing, and does not blame the content.
func TestMissingFilesAreNotFound(t *testing.T) {
	r, _ := sourceFixture(t)
	_, readErr := r.ReadFile(t.Context(), "demo", "files/gone", 1)
	_, downloadErr := r.DownloadFile(t.Context(), "demo", "files/gone")
	for what, err := range map[string]error{
		"read": readErr, "download": downloadErr,
		"delete": r.DeleteFile(t.Context(), "demo", "files/gone"),
		"rename": r.RenameFile(t.Context(), "demo", "files/gone", "files/new"),
	} {
		if !errors.Is(err, ErrFileNotFound) || errors.Is(err, scenario.ErrInvalidContent) {
			t.Errorf("%s = %v, want ErrFileNotFound alone", what, err)
		}
	}
}

// TestImportRefusesLinksAndSpecialFiles checks an archive holding a link of
// either kind or a FIFO is refused by the entry's name and leaves nothing.
func TestImportRefusesLinksAndSpecialFiles(t *testing.T) {
	descriptor := tarEntry{name: "src/scenario.yaml", body: "id: x\n", kind: tar.TypeReg}
	for name, odd := range map[string]tarEntry{
		"a link inside src/": {name: "src/files/odd", link: "../scenario.yaml", kind: tar.TypeSymlink},
		"a link out of src/": {name: "src/files/odd", link: "/etc/passwd", kind: tar.TypeSymlink},
		"a hard link":        {name: "src/files/odd", link: "src/scenario.yaml", kind: tar.TypeLink},
		"a FIFO":             {name: "src/files/odd", kind: tar.TypeFifo},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			r := NewRepository(root, t.TempDir(), t.TempDir(), nil)
			err := r.Import(t.Context(), "x", bytes.NewReader(makeTar(t, descriptor, odd)), testMaxBytes, testMaxEntries)
			if !errors.Is(err, scenario.ErrInvalidContent) || !strings.Contains(err.Error(), `"src/files/odd"`) || !strings.Contains(err.Error(), onlyFiles) {
				t.Fatalf("Import = %v, want ErrInvalidContent naming src/files/odd", err)
			}
			if left, err := os.ReadDir(root); err != nil || len(left) != 0 {
				t.Fatalf("the refused import left %v, %v", left, err)
			}
		})
	}
}

// TestFileCallsRefuseTheFilesFolderItself checks no file call takes an empty
// path, "." or src/files/ itself, and none of them creates or removes it.
func TestFileCallsRefuseTheFilesFolderItself(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir(), nil)
	for _, rel := range []string{"", ".", "files", "files/", "files/a/.."} {
		_, readErr := r.ReadFile(t.Context(), "demo", rel, 1)
		_, downloadErr := r.DownloadFile(t.Context(), "demo", rel)
		for what, err := range map[string]error{
			"read": readErr, "download": downloadErr,
			"write":       r.WriteFile(t.Context(), "demo", rel, []byte("x"), 1),
			"mkdir":       r.MakeDirectory(t.Context(), "demo", rel),
			"delete":      r.DeleteFile(t.Context(), "demo", rel),
			"rename from": r.RenameFile(t.Context(), "demo", rel, "files/b"),
			"rename to":   r.RenameFile(t.Context(), "demo", "files/a", rel),
		} {
			if !errors.Is(err, ErrUnsafePath) {
				t.Errorf("%s of %q = %v, want ErrUnsafePath", what, rel, err)
			}
		}
	}
	if _, err := os.Lstat(filepath.Join(root, "demo", "src", "files")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("src/files after the refusals: %v", err)
	}
}

// TestNewEntriesTakePortableNames checks a file, a folder and the target of a
// rename are refused a name a commit would refuse, while an entry that has one
// can be read, renamed away and deleted.
func TestNewEntriesTakePortableNames(t *testing.T) {
	r, srcDir := sourceFixture(t)
	for _, name := range []string{".git", "a:b", `c\d`, "aux", "end.", strings.Repeat("a", 256)} {
		for what, err := range map[string]error{
			"write":  r.WriteFile(t.Context(), "demo", "files/"+name, []byte("x"), 1),
			"mkdir":  r.MakeDirectory(t.Context(), "demo", "files/"+name),
			"parent": r.MakeDirectory(t.Context(), "demo", "files/"+name+"/sub"),
			"rename": r.RenameFile(t.Context(), "demo", "files/run.py", "files/"+name),
		} {
			if !errors.Is(err, scenario.ErrInvalidContent) {
				t.Errorf("%s of %.10q = %v, want ErrInvalidContent", what, name, err)
			}
		}
	}
	writeFile(t, filepath.Join(srcDir, "files", "a:b"), "x")
	writeFile(t, filepath.Join(srcDir, "files", "c:d"), "x")
	if got, err := r.ReadFile(t.Context(), "demo", "files/a:b", 1); err != nil || got != "x" {
		t.Errorf("read of a name already there = %q, %v", got, err)
	}
	if err := r.RenameFile(t.Context(), "demo", "files/a:b", "files/ab"); err != nil {
		t.Errorf("rename of a name already there = %v", err)
	}
	if err := r.DeleteFile(t.Context(), "demo", "files/c:d"); err != nil {
		t.Errorf("delete of a name already there = %v", err)
	}
}

// TestReadsOpenOnlyRegularFiles checks neither read opens a folder or a FIFO,
// which would block, and says the path is not a file.
func TestReadsOpenOnlyRegularFiles(t *testing.T) {
	r, srcDir := sourceFixture(t)
	mustMkdir(t, filepath.Join(srcDir, "files", "dir"))
	if err := syscall.Mkfifo(filepath.Join(srcDir, "files", "pipe"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"files/dir", "files/pipe"} {
		_, readErr := r.ReadFile(t.Context(), "demo", rel, 1)
		_, downloadErr := r.DownloadFile(t.Context(), "demo", rel)
		for what, err := range map[string]error{"read": readErr, "download": downloadErr} {
			if !errors.Is(err, scenario.ErrInvalidContent) || !strings.Contains(err.Error(), "not a file") {
				t.Errorf("%s of %s = %v, want ErrInvalidContent", what, rel, err)
			}
		}
	}
}

// TestReadFileRefusesWhatCannotBeSaved checks a file over the limit is refused
// with its size, one at the limit is read, and the download takes both.
func TestReadFileRefusesWhatCannotBeSaved(t *testing.T) {
	r, srcDir := sourceFixture(t)
	writeFile(t, filepath.Join(srcDir, "files", "log.txt"), "0123456789")
	if got, err := r.ReadFile(t.Context(), "demo", "files/log.txt", 10); err != nil || got != "0123456789" {
		t.Fatalf("ReadFile at the limit = %q, %v", got, err)
	}
	if _, err := r.ReadFile(t.Context(), "demo", "files/log.txt", 9); !errors.Is(err, ErrNotEditable) || !strings.Contains(err.Error(), "10 bytes") {
		t.Fatalf("ReadFile over the limit = %v, want ErrNotEditable with the size", err)
	}
	rc, err := r.DownloadFile(t.Context(), "demo", "files/log.txt")
	if err != nil {
		t.Fatalf("DownloadFile = %v", err)
	}
	_ = rc.Close()
}

// TestMakeDirectoryLeavesNothingOnFailure checks the parents a refused folder
// needed are removed again.
func TestMakeDirectoryLeavesNothingOnFailure(t *testing.T) {
	r, srcDir := sourceFixture(t)
	mustMkdir(t, filepath.Join(srcDir, "files", "locked"))
	defer chmodRestore(t, filepath.Join(srcDir, "files", "locked"), 0o500)()
	if err := r.MakeDirectory(t.Context(), "demo", "files/locked/a/b"); err == nil || errors.Is(err, scenario.ErrInvalidContent) {
		t.Fatalf("MakeDirectory in a read-only folder = %v, want the host's failure", err)
	}
	root, err := openSrcRoot(filepath.Dir(srcDir))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	// The folder itself cannot be made once its parents are: its name is too long
	if err := mkdirWithParents(root, "files/x/y/"+strings.Repeat("a", 256)); err == nil {
		t.Fatal("a name over the file system's limit was created")
	}
	if _, err := os.Lstat(filepath.Join(srcDir, "files", "x")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the failed call left its parents: %v", err)
	}
}
