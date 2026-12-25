package storage

import (
	"errors"
	"testing"
)

// TestFileAPIRefusalsAreErrUnsafePath checks every file-API refusal of a path
// leaving src/files/, lexical or through a symlink out of the scenario, is
// ErrUnsafePath, and an ordinary failure is not.
func TestFileAPIRefusalsAreErrUnsafePath(t *testing.T) {
	cases := []struct {
		name   string
		op     func(r *Repository) error
		unsafe bool
	}{
		{"read of a lexical escape", func(r *Repository) error {
			_, err := r.ReadFile(t.Context(), "demo", "../escape.sh", 1<<20)
			return err
		}, true},
		{"write outside files/", func(r *Repository) error {
			return r.WriteFile(t.Context(), "demo", "scenario.yaml", []byte("x"), 1<<20)
		}, true},
		{"write of a lexical escape", func(r *Repository) error {
			return r.WriteFile(t.Context(), "demo", "../up.txt", []byte("x"), 1<<20)
		}, true},
		{"rename onto a lexical escape", func(r *Repository) error {
			return r.RenameFile(t.Context(), "demo", "files/plain.txt", "../moved.txt")
		}, true},
		{"write beneath a link to an outside directory", func(r *Repository) error {
			return r.WriteFile(t.Context(), "demo", "files/out/new.txt", []byte("x"), 1<<20)
		}, true},
		{"delete beneath a link to an outside directory", func(r *Repository) error {
			return r.DeleteFile(t.Context(), "demo", "files/out/victim.txt")
		}, true},
		{"make a directory beneath a link to an outside directory", func(r *Repository) error {
			return r.MakeDirectory(t.Context(), "demo", "files/out/newdir")
		}, true},
		{"rename from beneath a link to an outside directory", func(r *Repository) error {
			return r.RenameFile(t.Context(), "demo", "files/out/victim.txt", "files/moved.txt")
		}, true},
		{"rename to beneath a link to an outside directory", func(r *Repository) error {
			return r.RenameFile(t.Context(), "demo", "files/plain.txt", "files/out/moved.txt")
		}, true},
		{"read of a missing file", func(r *Repository) error {
			_, err := r.ReadFile(t.Context(), "demo", "files/absent.txt", 1<<20)
			return err
		}, false},
		{"download of a missing file", func(r *Repository) error {
			_, err := r.DownloadFile(t.Context(), "demo", "files/absent.txt")
			return err
		}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r, _ := symlinkFixture(t)
			err := c.op(r)
			if err == nil {
				t.Fatal("operation succeeded, want a refusal")
			}
			if got := errors.Is(err, ErrUnsafePath); got != c.unsafe {
				t.Fatalf("err = %v, ErrUnsafePath %v, want %v", err, got, c.unsafe)
			}
		})
	}
}
