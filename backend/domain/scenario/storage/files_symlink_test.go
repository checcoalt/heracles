package storage

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// symlinkFixture builds scenario "demo" whose src/files/ holds plain.txt, a
// link "inside" to it, and two links leading outside the scenario: "out" to
// a directory holding victim.txt and "secret" to a file. It returns the
// repository and the outside directory.
func symlinkFixture(t *testing.T) (*Repository, string) {
	t.Helper()
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	files := filepath.Join(root, "demo", "src", "files")
	mustMkdir(t, files)
	writeFile(t, filepath.Join(files, "plain.txt"), "plain")
	outside := t.TempDir()
	writeFile(t, filepath.Join(outside, "victim.txt"), "victim")
	writeFile(t, filepath.Join(outside, "secret.txt"), "secret")
	for link, target := range map[string]string{
		"inside": "plain.txt",
		"out":    outside,
		"secret": filepath.Join(outside, "secret.txt"),
	} {
		if err := os.Symlink(target, filepath.Join(files, link)); err != nil {
			t.Fatal(err)
		}
	}
	return NewRepository(root, t.TempDir(), t.TempDir(), nil), outside
}

// TestFileAPIStaysInsideTheScenario checks no file operation follows a
// symlink out of the scenario, while links resolving inside it still work.
func TestFileAPIStaysInsideTheScenario(t *testing.T) {
	cases := []struct {
		name string
		op   func(r *Repository) error
		ok   bool
	}{
		{"read through a link to an outside file", func(r *Repository) error {
			_, err := r.ReadFile(t.Context(), "demo", "files/secret")
			return err
		}, false},
		{"read through a link inside the scenario", func(r *Repository) error {
			got, err := r.ReadFile(t.Context(), "demo", "files/inside")
			if err == nil && got != "plain" {
				t.Errorf("ReadFile(inside) = %q", got)
			}
			return err
		}, true},
		{"write beneath a link to an outside directory", func(r *Repository) error {
			return r.WriteFile(t.Context(), "demo", "files/out/new.txt", "x", 1<<20)
		}, false},
		{"write over a link replaces the link", func(r *Repository) error {
			return r.WriteFile(t.Context(), "demo", "files/secret", "x", 1<<20)
		}, true},
		{"upload beneath a link to an outside directory", func(r *Repository) error {
			return r.UploadFile(t.Context(), "demo", "out/up.txt", strings.NewReader("x"), 1<<20)
		}, false},
		{"download through a link to an outside file", func(r *Repository) error {
			rc, err := r.DownloadFile(t.Context(), "demo", "secret")
			if err == nil {
				_ = rc.Close()
			}
			return err
		}, false},
		{"delete beneath a link to an outside directory", func(r *Repository) error {
			return r.DeleteFile(t.Context(), "demo", "out/victim.txt")
		}, false},
		{"make a directory beneath a link to an outside directory", func(r *Repository) error {
			return r.MakeDirectory(t.Context(), "demo", "out/newdir")
		}, false},
		{"rename from beneath a link to an outside directory", func(r *Repository) error {
			return r.RenameFile(t.Context(), "demo", "out/victim.txt", "moved.txt")
		}, false},
		{"rename to beneath a link to an outside directory", func(r *Repository) error {
			return r.RenameFile(t.Context(), "demo", "plain.txt", "out/stolen.txt")
		}, false},
		{"open a working file through a link to an outside file", func(r *Repository) error {
			f, _, err := r.OpenWorkingFile(t.Context(), "demo", "files/secret")
			if err == nil {
				_ = f.Close()
			}
			return err
		}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r, outside := symlinkFixture(t)
			if err := tc.op(r); (err == nil) != tc.ok {
				t.Fatalf("err = %v, want ok %v", err, tc.ok)
			}
			// The outside directory holds exactly what it held, unchanged.
			entries, err := os.ReadDir(outside)
			if err != nil {
				t.Fatal(err)
			}
			var names []string
			for _, e := range entries {
				names = append(names, e.Name())
			}
			if strings.Join(names, ",") != "secret.txt,victim.txt" {
				t.Errorf("outside directory holds %v", names)
			}
			for name, want := range map[string]string{"secret.txt": "secret", "victim.txt": "victim"} {
				if got, _ := os.ReadFile(filepath.Join(outside, name)); !bytes.Equal(got, []byte(want)) {
					t.Errorf("%s = %q, want %q", name, got, want)
				}
			}
		})
	}
}

// TestDownloadFileThroughAnInsideLink checks a download through a link that
// resolves inside the scenario streams the target's bytes.
func TestDownloadFileThroughAnInsideLink(t *testing.T) {
	r, _ := symlinkFixture(t)
	rc, err := r.DownloadFile(t.Context(), "demo", "inside")
	if err != nil {
		t.Fatalf("DownloadFile: %v", err)
	}
	defer func() { _ = rc.Close() }()
	if got, err := io.ReadAll(rc); err != nil || string(got) != "plain" {
		t.Fatalf("download = %q, %v", got, err)
	}
}
