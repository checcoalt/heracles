package vmimage

import (
	"context"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// qcow2Header returns the header of a plain qcow2 v3 image.
func qcow2Header() []byte {
	b := make([]byte, 104)
	binary.BigEndian.PutUint32(b, 0x514649fb)
	binary.BigEndian.PutUint32(b[4:], 3)
	binary.BigEndian.PutUint64(b[24:], 1<<30)
	return b
}

// write writes content at the path of elems, creating its directory.
func write(t *testing.T, content []byte, elems ...string) {
	t.Helper()
	path := filepath.Join(elems...)
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestRead checks a file is judged by its header, with its size and time, in a
// subfolder and through a link that stays in the folder too, and that a name
// with no file, in a folder that does not exist too, is ErrNotFound.
func TestRead(t *testing.T) {
	dir := t.TempDir()
	write(t, qcow2Header(), dir, "disk.qcow2")
	write(t, []byte("raw bytes"), dir, "sub", "stick.img")
	if err := os.Symlink("disk.qcow2", filepath.Join(dir, "link.qcow2")); err != nil {
		t.Fatal(err)
	}
	for name, format := range map[string]Format{"disk.qcow2": FormatQcow2, "sub/stick.img": FormatRaw, "link.qcow2": FormatQcow2} {
		got, err := Read(t.Context(), dir, name)
		if err != nil || got.Format != format || got.Unreadable || got.SizeBytes == 0 || got.ModifiedAt.IsZero() {
			t.Errorf("Read(%q) = %+v, %v, want format %d", name, got, err, format)
		}
	}
	for _, name := range []string{"ghost.qcow2", "ghost/disk.qcow2"} {
		if got, err := Read(t.Context(), dir, name); !errors.Is(err, ErrNotFound) {
			t.Errorf("Read(%q) = %+v, %v, want ErrNotFound", name, got, err)
		}
	}
	if _, err := Read(t.Context(), filepath.Join(dir, "absent"), "disk.qcow2"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Read in an absent folder = %v, want ErrNotFound", err)
	}
}

// TestReadErrors checks a folder that is not one, and an ended context, are
// errors rather than a verdict on the file.
func TestReadErrors(t *testing.T) {
	dir := t.TempDir()
	write(t, []byte("x"), dir, "file")
	if _, err := Read(t.Context(), filepath.Join(dir, "file"), "disk.qcow2"); err == nil || errors.Is(err, ErrNotFound) {
		t.Errorf("Read in a file = %v, want an I/O error", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Read(ctx, dir, "file"); !errors.Is(err, context.Canceled) {
		t.Errorf("Read with an ended context = %v, want context.Canceled", err)
	}
}

// TestReadUnreadable checks a directory, a link out of the folder, a path
// through such a link and a file this process may not open each come back
// unreadable with their reason, never as an error.
func TestReadUnreadable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root opens a file of any mode")
	}
	dir, outside := t.TempDir(), t.TempDir()
	write(t, []byte("raw bytes"), outside, "stick.img")
	write(t, qcow2Header(), dir, "locked.qcow2")
	if err := errors.Join(
		os.Mkdir(filepath.Join(dir, "folder"), 0o750),
		os.Symlink(filepath.Join(outside, "stick.img"), filepath.Join(dir, "away.img")),
		os.Symlink("nowhere", filepath.Join(dir, "dangling.img")),
		os.Symlink(outside, filepath.Join(dir, "exit")),
		os.Chmod(filepath.Join(dir, "locked.qcow2"), 0),
		os.Mkdir(filepath.Join(dir, "closed"), 0),
	); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(dir, "closed"), 0o700) }) // #nosec G302 -- lets the test directory be removed
	for name, problem := range map[string]string{
		"folder":           ProblemNotRegular,
		"away.img":         ProblemLink,
		"dangling.img":     ProblemLink,
		"exit/stick.img":   ProblemLink,
		"locked.qcow2":     ProblemUnreadable,
		"closed/disk.qcow": ProblemUnreadable,
	} {
		got, err := Read(t.Context(), dir, name)
		if err != nil || !got.Unreadable || got.Problem != problem || len(got.UsableAs) != 0 {
			t.Errorf("Read(%q) = %+v, %v, want it unreadable: %s", name, got, err, problem)
		}
	}
}
