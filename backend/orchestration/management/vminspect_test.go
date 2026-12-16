package management

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"heracles/backend/config"
	"heracles/backend/domain/vmimage"
)

// newVMImagesLibrary returns a Library over a fresh vm/ library folder.
func newVMImagesLibrary(t *testing.T) (*Library, string) {
	t.Helper()
	vmDir := t.TempDir()
	cfg := &config.AppConfig{Paths: config.Paths{VMDir: vmDir}, Management: config.Management{
		VMImageMaxBytes: 1 << 20, UploadDir: t.TempDir(), UploadChunkBytes: 8, UploadTTL: time.Hour, MaxUploadSessions: 16,
	}}
	return newLibrary(t, cfg, dummyRunningChecker{}), vmDir
}

// TestInspectVMImage checks a file not uploaded yet gets the verdict its
// header would get in a listing, and its name the answer BeginUpload would
// give, as a field: free, taken, or invalid in BeginUpload's own words.
func TestInspectVMImage(t *testing.T) {
	o, vmDir := newVMImagesLibrary(t)
	writeFile(t, filepath.Join(vmDir, "taken.qcow2"), qcow2Header(1<<30))
	cases := []struct {
		name, header string
		format       vmimage.Format
		roles        []vmimage.Role
		fix          vmimage.Fix
		nameProblem  string // a fragment; empty for a name that can be used
		taken        bool
	}{
		{name: "new.qcow2", header: qcow2Header(1 << 30), format: vmimage.FormatQcow2, roles: []vmimage.Role{vmimage.RoleDisk}},
		{name: "new.vmdk", header: "KDMV", format: vmimage.FormatVMDK, fix: vmimage.FixConvert},
		{name: "taken.qcow2", header: qcow2Header(1 << 30), format: vmimage.FormatQcow2, roles: []vmimage.Role{vmimage.RoleDisk}, nameProblem: "already exists", taken: true},
		{name: "", header: "raw bytes", format: vmimage.FormatRaw, roles: []vmimage.Role{vmimage.RoleUSB}, nameProblem: "must not be empty"},
		{name: "sub/disk.qcow2", header: "", format: vmimage.FormatUnknown, nameProblem: "must be a bare file name"},
		{name: ".hidden", header: "raw bytes", format: vmimage.FormatRaw, roles: []vmimage.Role{vmimage.RoleUSB}, nameProblem: `must not start with "."`},
	}
	for _, c := range cases {
		got, err := o.InspectVMImage(t.Context(), c.name, []byte(c.header))
		if err != nil {
			t.Fatalf("InspectVMImage(%q): %v", c.name, err)
		}
		want := vmimage.Detect([]byte(c.header))
		if got.Format != c.format || !slices.Equal(got.UsableAs, c.roles) || got.Fix != c.fix || got.Problem != want.Problem || got.FormatText != want.FormatText || got.VirtualBytes != want.VirtualBytes {
			t.Errorf("InspectVMImage(%q) = %+v, want the verdict of its header %+v", c.name, got.Info, want)
		}
		if (c.nameProblem == "") != (got.NameProblem == "") || !strings.Contains(got.NameProblem, c.nameProblem) || got.NameTaken != c.taken {
			t.Errorf("InspectVMImage(%q) name = %q taken %v, want %q taken %v", c.name, got.NameProblem, got.NameTaken, c.nameProblem, c.taken)
		}
		// The words are the ones BeginUpload refuses the name with
		if _, _, beginErr := o.BeginUpload(t.Context(), UploadKindVMImage, c.name); (beginErr == nil) != (got.NameProblem == "") || (beginErr != nil && beginErr.Error() != got.NameProblem) {
			t.Errorf("BeginUpload(%q) = %v, InspectVMImage says %q", c.name, beginErr, got.NameProblem)
		}
	}
	// A preview stores nothing: the library holds what it held
	if entries, err := os.ReadDir(vmDir); err != nil || len(entries) != 1 {
		t.Fatalf("library after the previews = %v, %v, want only taken.qcow2", entries, err)
	}
}

// TestInspectVMImageHeaderLimit checks a header of exactly the size a
// verdict reads is judged and one byte more is refused.
func TestInspectVMImageHeaderLimit(t *testing.T) {
	o, _ := newVMImagesLibrary(t)
	if got, err := o.InspectVMImage(t.Context(), "big.img", make([]byte, vmimage.HeaderBytes)); err != nil || got.Format != vmimage.FormatRaw {
		t.Fatalf("InspectVMImage(a full header) = %+v, %v, want a raw image", got, err)
	}
	if _, err := o.InspectVMImage(t.Context(), "big.img", make([]byte, vmimage.HeaderBytes+1)); !errors.Is(err, ErrVMImageHeaderTooLong) {
		t.Fatalf("InspectVMImage(a header one byte too long) = %v, want ErrVMImageHeaderTooLong", err)
	}
}

// TestInspectVMImageLibraryError checks a library that cannot be looked
// into fails the preview instead of passing for a name problem.
func TestInspectVMImageLibraryError(t *testing.T) {
	file := stagedFile(t, "not a directory")
	o := newLibrary(t, &config.AppConfig{Paths: config.Paths{VMDir: file}}, dummyRunningChecker{})
	if got, err := o.InspectVMImage(t.Context(), "disk.qcow2", nil); err == nil {
		t.Fatalf("InspectVMImage over a file = %+v, want an error", got)
	}
}

// TestNodeVMImage checks the file a vm node names is found in the library
// or, for a files/ name, under the scenario's sources, judged as a listing
// judges it, and that a missing one is ErrVMImageNotFound.
func TestNodeVMImage(t *testing.T) {
	o, vmDir := newVMImagesLibrary(t)
	srcDir := t.TempDir()
	writeFile(t, filepath.Join(vmDir, "disk.qcow2"), qcow2Header(1<<30))
	if err := os.MkdirAll(filepath.Join(vmDir, "sub"), 0o750); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(vmDir, "sub", "stick.img"), "raw bytes")
	if err := os.Mkdir(filepath.Join(srcDir, "files"), 0o750); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(srcDir, "files", "own.vmdk"), "KDMV")
	// A library file of the same name must not answer for the scenario's own
	writeFile(t, filepath.Join(vmDir, "own.vmdk"), qcow2Header(1<<30))
	cases := []struct {
		name   string
		format vmimage.Format
	}{
		{"disk.qcow2", vmimage.FormatQcow2},
		{"sub/stick.img", vmimage.FormatRaw},
		{"files/own.vmdk", vmimage.FormatVMDK},
	}
	for _, c := range cases {
		got, err := o.NodeVMImage(t.Context(), srcDir, c.name)
		if err != nil || got.Name != c.name || got.Format != c.format || got.Unreadable || got.SizeBytes == 0 {
			t.Errorf("NodeVMImage(%q) = %+v, %v, want format %d", c.name, got, err, c.format)
		}
	}
	for _, name := range []string{"ghost.qcow2", "files/ghost.img", "ghost/disk.qcow2"} {
		if got, err := o.NodeVMImage(t.Context(), srcDir, name); !errors.Is(err, ErrVMImageNotFound) {
			t.Errorf("NodeVMImage(%q) = %+v, %v, want ErrVMImageNotFound", name, got, err)
		}
	}
}

// TestNodeVMImageWithoutALibrary checks a library folder that does not
// exist holds no image, and one that is not a folder is an error.
func TestNodeVMImageWithoutALibrary(t *testing.T) {
	o := newLibrary(t, &config.AppConfig{Paths: config.Paths{VMDir: filepath.Join(t.TempDir(), "absent")}}, dummyRunningChecker{})
	if _, err := o.NodeVMImage(t.Context(), "", "disk.qcow2"); !errors.Is(err, ErrVMImageNotFound) {
		t.Fatalf("NodeVMImage in an absent library = %v, want ErrVMImageNotFound", err)
	}
	o = newLibrary(t, &config.AppConfig{Paths: config.Paths{VMDir: stagedFile(t, "not a directory")}}, dummyRunningChecker{})
	if _, err := o.NodeVMImage(t.Context(), "", "disk.qcow2"); err == nil || errors.Is(err, ErrVMImageNotFound) {
		t.Fatalf("NodeVMImage in a library that is a file = %v, want an I/O error", err)
	}
}

// TestNodeVMImageUnreadable checks a name that is a directory, a link out
// of the library, a path through such a link and a file this process may
// not open each come back unreadable with their reason, never as an error.
func TestNodeVMImageUnreadable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root opens a file of any mode")
	}
	o, vmDir := newVMImagesLibrary(t)
	outside := t.TempDir()
	writeFile(t, filepath.Join(outside, "stick.img"), "raw bytes")
	if err := os.Mkdir(filepath.Join(vmDir, "folder"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "stick.img"), filepath.Join(vmDir, "away.img")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(vmDir, "exit")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(vmDir, "locked.qcow2"), qcow2Header(1<<30))
	if err := os.Chmod(filepath.Join(vmDir, "locked.qcow2"), 0); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(vmDir, "closed"), 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(vmDir, "closed"), 0o700) }) // #nosec G302 -- lets the test directory be removed
	cases := map[string]string{
		"folder":           problemNotRegular,
		"away.img":         problemLink,
		"exit/stick.img":   problemLink,
		"locked.qcow2":     problemUnreadable,
		"closed/disk.qcow": problemUnreadable,
	}
	for name, problem := range cases {
		got, err := o.NodeVMImage(t.Context(), "", name)
		if err != nil || !got.Unreadable || got.Problem != problem || len(got.UsableAs) != 0 {
			t.Errorf("NodeVMImage(%q) = %+v, %v, want it unreadable: %s", name, got, err, problem)
		}
	}
}

// TestNodeVMImageUsesTheListingsCache checks a library image is read once
// while its file is unchanged, by a node's check as by a listing, and read
// again once it changes.
func TestNodeVMImageUsesTheListingsCache(t *testing.T) {
	o, vmDir := newVMImagesLibrary(t)
	path := filepath.Join(vmDir, "disk.qcow2")
	writeFile(t, path, qcow2Header(1<<30))
	if _, err := o.ListVMImages(t.Context()); err != nil {
		t.Fatalf("ListVMImages: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	// Same size and time, other bytes: only a read would notice
	writeFile(t, path, strings.Repeat("x", int(info.Size())))
	if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if got, err := o.NodeVMImage(t.Context(), "", "disk.qcow2"); err != nil || got.Format != vmimage.FormatQcow2 {
		t.Fatalf("NodeVMImage of an unchanged file = %+v, %v, want the remembered qcow2", got, err)
	}
	writeFile(t, path, "now raw, and of another size")
	if got, err := o.NodeVMImage(t.Context(), "", "disk.qcow2"); err != nil || got.Format != vmimage.FormatRaw {
		t.Fatalf("NodeVMImage of a changed file = %+v, %v, want it read again", got, err)
	}
}
