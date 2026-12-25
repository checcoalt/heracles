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
	return newLibrary(t, cfg), vmDir
}

// TestInspectVMImage checks a file not uploaded yet gets the verdict its
// header would get in a listing, and its name the answer BeginVMImageUpload would
// give, as a field: free, taken, or invalid in BeginVMImageUpload's own words.
func TestInspectVMImage(t *testing.T) {
	o, vmDir := newVMImagesLibrary(t)
	writeFile(t, filepath.Join(vmDir, "taken.qcow2"), qcow2Header(1<<30))
	cases := []struct {
		name, header string
		format       vmimage.Format
		roles        []vmimage.Role
		fix          vmimage.Fix
		nameProblem  string // a fragment; empty for a name that can be used
	}{
		{name: "new.qcow2", header: qcow2Header(1 << 30), format: vmimage.FormatQcow2, roles: []vmimage.Role{vmimage.RoleDisk}},
		{name: "new.vmdk", header: "KDMV", format: vmimage.FormatVMDK, fix: vmimage.FixConvert},
		{name: "taken.qcow2", header: qcow2Header(1 << 30), format: vmimage.FormatQcow2, roles: []vmimage.Role{vmimage.RoleDisk}, nameProblem: "already has an image"},
		{name: "", header: "raw bytes", format: vmimage.FormatRaw, roles: []vmimage.Role{vmimage.RoleUSB}, nameProblem: "must not be empty"},
		{name: "sub/disk.qcow2", header: "", format: vmimage.FormatUnknown, nameProblem: "without folders"},
		{name: ".hidden", header: "raw bytes", format: vmimage.FormatRaw, roles: []vmimage.Role{vmimage.RoleUSB}, nameProblem: `must not start with "."`},
		{name: strings.Repeat("a", 256), header: "raw bytes", format: vmimage.FormatRaw, roles: []vmimage.Role{vmimage.RoleUSB}, nameProblem: "at most 255 bytes"},
		{name: " disk.qcow2", header: "raw bytes", format: vmimage.FormatRaw, roles: []vmimage.Role{vmimage.RoleUSB}, nameProblem: "must not start or end with a space"},
		{name: `vm\\disk.qcow2`, header: "raw bytes", format: vmimage.FormatRaw, roles: []vmimage.Role{vmimage.RoleUSB}, nameProblem: "without folders"},
		{name: "/", header: "raw bytes", format: vmimage.FormatRaw, roles: []vmimage.Role{vmimage.RoleUSB}, nameProblem: "without folders"},
		{name: "a\nb", header: "raw bytes", format: vmimage.FormatRaw, roles: []vmimage.Role{vmimage.RoleUSB}, nameProblem: "no control character"},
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
		if (c.nameProblem == "") != (got.NameProblem == "") || !strings.Contains(got.NameProblem, c.nameProblem) {
			t.Errorf("InspectVMImage(%q) name = %q, want %q", c.name, got.NameProblem, c.nameProblem)
		}
		// The words are the ones BeginVMImageUpload refuses the name with
		if _, _, beginErr := o.BeginVMImageUpload(t.Context(), c.name, 1); (beginErr == nil) != (got.NameProblem == "") || (beginErr != nil && beginErr.Error() != got.NameProblem) {
			t.Errorf("BeginVMImageUpload(%q) = %v, InspectVMImage says %q", c.name, beginErr, got.NameProblem)
		}
	}
	// A preview stores nothing: the library holds what it held
	if entries, err := os.ReadDir(vmDir); err != nil || slices.ContainsFunc(entries, func(e os.DirEntry) bool {
		return e.Name() != "taken.qcow2" && !strings.HasPrefix(e.Name(), stagedPrefix)
	}) {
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
	if _, err := o.InspectVMImage(t.Context(), "big.img", make([]byte, vmimage.HeaderBytes+1)); !errors.Is(err, ErrInvalidContent) {
		t.Fatalf("InspectVMImage(a header one byte too long) = %v, want ErrInvalidContent", err)
	}
}

// TestInspectVMImageLibraryError checks a library that cannot be looked
// into fails the preview instead of passing for a name problem.
func TestInspectVMImageLibraryError(t *testing.T) {
	file := stagedFile(t, "not a directory")
	o := newLibrary(t, &config.AppConfig{Paths: config.Paths{VMDir: file}})
	if got, err := o.InspectVMImage(t.Context(), "disk.qcow2", nil); err == nil {
		t.Fatalf("InspectVMImage over a file = %+v, want an error", got)
	}
}
