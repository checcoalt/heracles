package storage

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"heracles/backend/domain/scenario"
)

// TestRefusedTellsTheHostFromTheContent checks what a caller sent is blamed for
// its own mistakes and for a path that does not fit the tree, never for a
// failure of the host.
func TestRefusedTellsTheHostFromTheContent(t *testing.T) {
	path := func(errno syscall.Errno) error { return &fs.PathError{Op: "open", Path: "files/a", Err: errno} }
	for _, c := range []struct {
		err     error
		content bool
	}{
		{errors.New("not an archive"), true},
		{path(syscall.ENOTDIR), true},
		{path(syscall.ENAMETOOLONG), true},
		{path(syscall.ENOSPC), false},
		{path(syscall.EACCES), false},
		{path(syscall.ENOENT), true},
	} {
		got := refused(c.err)
		if errors.Is(got, scenario.ErrInvalidContent) != c.content || !errors.Is(got, c.err) {
			t.Errorf("refused(%v) = %v, want the content blamed: %v", c.err, got, c.content)
		}
	}
	for _, err := range []error{nil, path(syscall.ENOENT)} {
		if got := confined(err); !errors.Is(got, err) || errors.Is(got, scenario.ErrInvalidContent) {
			t.Errorf("confined(%v) = %v, want it unchanged", err, got)
		}
	}
}

// TestFileNamesUpToTheFileSystemsLimit checks both write paths take any name
// the file system does, and blame the caller for one it does not.
func TestFileNamesUpToTheFileSystemsLimit(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir(), nil)
	for what, write := range map[string]func(name string) error{
		"upload": func(name string) error {
			return r.UploadFile(t.Context(), "demo", name, strings.NewReader("x"), 1)
		},
		"write": func(name string) error { return r.WriteFile(t.Context(), "demo", "files/"+name, "x", 1) },
	} {
		for _, name := range []string{strings.Repeat("a", 245), strings.Repeat("a", 255)} {
			if err := write(name); err != nil {
				t.Errorf("%s of a %d-character name = %v", what, len(name), err)
			}
		}
		for _, name := range []string{strings.Repeat("a", 256), "a\x00b"} {
			if err := write(name); !errors.Is(err, scenario.ErrInvalidContent) {
				t.Errorf("%s of %.10q (%d bytes) = %v, want ErrInvalidContent", what, name, len(name), err)
			}
		}
	}
}

// TestMisfittingPathsAreRefusedContent checks each way a path can disagree with
// the tree it names is the caller's to fix.
func TestMisfittingPathsAreRefusedContent(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir(), nil)
	files := filepath.Join(root, "demo", "src", "files")
	mustMkdir(t, filepath.Join(files, "dir", "sub"))
	writeFile(t, filepath.Join(files, "file"), "x")
	if err := os.Symlink("loop", filepath.Join(files, "loop")); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"files/dir", "files/file/below", "files/loop/below"} {
		if err := r.WriteFile(t.Context(), "demo", rel, "x", 1); !errors.Is(err, scenario.ErrInvalidContent) {
			t.Errorf("WriteFile(%q) = %v, want ErrInvalidContent", rel, err)
		}
	}
}
