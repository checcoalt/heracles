package management

import (
	"context"
	"encoding/binary"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"

	"heracles/backend/config"
	"heracles/backend/domain/vmimage"
	"heracles/backend/logging"
	"heracles/backend/schema"
)

// newVMLibrary returns a vmLibrary over a fresh directory, of images up to 1 KiB.
func newVMLibrary(t *testing.T) vmLibrary {
	t.Helper()
	return vmLibrary{dir: t.TempDir(), maxBytes: 1024}
}

// writeFile writes content at path.
func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("WriteFile %q: %v", path, err)
	}
}

// stagedFile writes content to a temporary staged upload and returns its path.
func stagedFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "upload.part")
	writeFile(t, path, content)
	return path
}

// TestListVMImages checks the listing holds only the library's images, sorted
// by name with their sizes, and skips directories and hidden staged files.
func TestListVMImages(t *testing.T) {
	l := newVMLibrary(t)
	if images, err := l.list(t.Context()); err != nil || len(images) != 0 {
		t.Fatalf("list(empty) = %v, %v; want no image", images, err)
	}
	writeFile(t, filepath.Join(l.dir, "windows.qcow2"), "b-content")
	writeFile(t, filepath.Join(l.dir, "debian.qcow2"), "a-content-longer")
	writeFile(t, filepath.Join(l.dir, ".tmp-x.qcow2-1"), "partial")
	if err := os.Mkdir(filepath.Join(l.dir, "isos"), 0o750); err != nil {
		t.Fatal(err)
	}

	images, err := l.list(t.Context())
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(images) != 2 || images[0].Name != "debian.qcow2" || images[0].SizeBytes != int64(len("a-content-longer")) ||
		images[1].Name != "windows.qcow2" || images[1].SizeBytes != int64(len("b-content")) {
		t.Fatalf("list = %+v, want debian.qcow2 then windows.qcow2 with their sizes", images)
	}
	info, err := os.Stat(filepath.Join(l.dir, "debian.qcow2"))
	if err != nil {
		t.Fatal(err)
	}
	if !images[0].ModifiedAt.Equal(info.ModTime()) {
		t.Fatalf("ModifiedAt = %v, want the file's mtime %v", images[0].ModifiedAt, info.ModTime())
	}
}

// qcow2Header returns the header of a plain qcow2 v3 image whose guest disk
// is virtualBytes large.
func qcow2Header(virtualBytes uint64) string {
	b := make([]byte, 104)
	binary.BigEndian.PutUint32(b, 0x514649fb)
	binary.BigEndian.PutUint32(b[4:], 3)
	binary.BigEndian.PutUint64(b[24:], virtualBytes)
	return string(b)
}

// imagesByName lists l and returns its images by name.
func imagesByName(t *testing.T, l vmLibrary) map[string]VMImage {
	t.Helper()
	images, err := l.list(t.Context())
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	byName := make(map[string]VMImage, len(images))
	for _, img := range images {
		byName[img.Name] = img
	}
	return byName
}

// TestListVMImagesDetection checks each image is listed with what its first
// bytes say, and that a file nobody can judge (empty, cut short, a link
// that dangles or leaves the library, a pipe) is reported for that image
// alone, the others listed normally.
func TestListVMImagesDetection(t *testing.T) {
	l := newVMLibrary(t)
	outside := filepath.Join(t.TempDir(), "outside.qcow2")
	writeFile(t, outside, qcow2Header(1<<30))
	writeFile(t, filepath.Join(l.dir, "disk.qcow2"), qcow2Header(8<<30))
	writeFile(t, filepath.Join(l.dir, "other.vmdk"), "KDMV and the rest of the header")
	writeFile(t, filepath.Join(l.dir, "empty.img"), "")
	writeFile(t, filepath.Join(l.dir, "cut.qcow2"), qcow2Header(8 << 30)[:40])
	writeFile(t, filepath.Join(l.dir, "stick.img"), strings.Repeat("x", 3*vmimage.HeaderBytes))
	if err := os.Mkdir(filepath.Join(l.dir, "folder"), 0o750); err != nil {
		t.Fatal(err)
	}
	for link, target := range map[string]string{
		"dangling.qcow2": "absent.qcow2",
		"escape.qcow2":   outside,
		"inside.qcow2":   "disk.qcow2",
		"dirlink":        "folder",
	} {
		if err := os.Symlink(target, filepath.Join(l.dir, link)); err != nil {
			t.Fatal(err)
		}
	}
	if err := syscall.Mkfifo(filepath.Join(l.dir, "pipe.img"), 0o600); err != nil {
		t.Fatal(err)
	}

	disk := []vmimage.Role{vmimage.RoleDisk}
	cases := []struct {
		name       string
		format     vmimage.Format
		text       string
		roles      []vmimage.Role
		unreadable bool
		problem    string // empty for none
	}{
		{name: "disk.qcow2", format: vmimage.FormatQcow2, text: "qcow2 v3", roles: disk},
		{name: "inside.qcow2", format: vmimage.FormatQcow2, text: "qcow2 v3", roles: disk},
		{name: "other.vmdk", format: vmimage.FormatVMDK, text: "VMware disk (vmdk)", problem: "convert it to qcow2"},
		{name: "empty.img", format: vmimage.FormatUnknown, text: "Empty file", problem: "is empty"},
		{name: "cut.qcow2", format: vmimage.FormatUnknown, text: "Truncated qcow2", problem: "cut short"},
		{name: "stick.img", format: vmimage.FormatRaw, text: "Raw", roles: []vmimage.Role{vmimage.RoleUSB}},
		{name: "dangling.qcow2", format: vmimage.FormatUnknown, text: "Unreadable", unreadable: true, problem: vmimage.ProblemLink},
		{name: "escape.qcow2", format: vmimage.FormatUnknown, text: "Unreadable", unreadable: true, problem: vmimage.ProblemLink},
		{name: "dirlink", format: vmimage.FormatUnknown, text: "Unreadable", unreadable: true, problem: vmimage.ProblemNotRegular},
		{name: "pipe.img", format: vmimage.FormatUnknown, text: "Unreadable", unreadable: true, problem: vmimage.ProblemNotRegular},
	}
	images := imagesByName(t, l)
	if len(images) != len(cases) {
		t.Fatalf("listed %d images, want %d (the directory is not one): %+v", len(images), len(cases), images)
	}
	for _, c := range cases {
		got := images[c.name]
		if got.Format != c.format || got.FormatText != c.text || !slices.Equal(got.UsableAs, c.roles) || got.Unreadable != c.unreadable {
			t.Errorf("%s = %+v, want format %d %q, roles %v, unreadable %v", c.name, got, c.format, c.text, c.roles, c.unreadable)
		}
		if (c.problem == "") != (got.Problem == "") || !strings.Contains(got.Problem, c.problem) {
			t.Errorf("%s problem = %q, want one holding %q", c.name, got.Problem, c.problem)
		}
	}
	if got := images["disk.qcow2"].VirtualBytes; got != 8<<30 {
		t.Errorf("disk.qcow2 virtual size = %d, want 8 GiB", got)
	}
}

// TestListVMImagesUnreadable checks an image this process may not open is
// listed as unreadable, is not remembered, and is read once it opens.
func TestListVMImagesUnreadable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root opens a file of any mode")
	}
	l := newVMLibrary(t)
	path := filepath.Join(l.dir, "locked.qcow2")
	writeFile(t, path, qcow2Header(1<<30))
	writeFile(t, filepath.Join(l.dir, "open.qcow2"), qcow2Header(1<<30))
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	images := imagesByName(t, l)
	if got := images["locked.qcow2"]; !got.Unreadable || got.Format != vmimage.FormatUnknown || got.Problem != vmimage.ProblemUnreadable {
		t.Fatalf("locked.qcow2 = %+v, want an unreadable image with the permission remedy", got)
	}
	if got := images["open.qcow2"]; got.Unreadable || got.Format != vmimage.FormatQcow2 {
		t.Fatalf("open.qcow2 = %+v, want it listed normally next to the unreadable one", got)
	}
	// A permission change moves neither size nor time: the failure must not stick
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := imagesByName(t, l)["locked.qcow2"]; got.Unreadable || got.Format != vmimage.FormatQcow2 {
		t.Fatalf("locked.qcow2 once readable = %+v, want a qcow2", got)
	}
}

// TestProblemsAreOneASCIISentence checks the sentences this package writes
// follow the rule the detection's own follow.
func TestProblemsAreOneASCIISentence(t *testing.T) {
	for _, p := range []string{vmimage.ProblemLink, vmimage.ProblemNotRegular, vmimage.ProblemUnreadable} {
		if !strings.HasSuffix(p, ".") || strings.Contains(p, ". ") || strings.ContainsFunc(p, func(r rune) bool { return r < ' ' || r > '~' }) {
			t.Errorf("problem %q is not one ASCII sentence", p)
		}
	}
}

// TestListVMImagesConcurrent lists the library from many goroutines while
// images change, appear and disappear; no listing fails.
func TestListVMImagesConcurrent(t *testing.T) {
	l := newVMLibrary(t)
	for _, name := range []string{"a.qcow2", "b.qcow2", "c.qcow2"} {
		writeFile(t, filepath.Join(l.dir, name), qcow2Header(1<<30))
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 50 {
				images, err := l.list(t.Context())
				if err != nil {
					t.Errorf("list: %v", err)
					return
				}
				for _, img := range images {
					if img.Name == "a.qcow2" && img.Format != vmimage.FormatQcow2 {
						t.Errorf("a.qcow2 = %+v, want a qcow2 in every listing", img)
					}
				}
			}
		})
	}
	wg.Go(func() {
		for i := range 50 {
			path := filepath.Join(l.dir, "b.qcow2")
			if i%2 == 0 {
				_ = os.Remove(path)
				continue
			}
			_ = os.WriteFile(path, []byte(qcow2Header(uint64(i)<<20)+strings.Repeat("x", i)), 0o600)
		}
	})
	wg.Wait()
}

// TestListVMImagesLibraryFacts checks the listing carries the library's
// folder as configured, its filesystem's size and free space and the upload
// limit, and reads no scenario and no node type.
func TestListVMImagesLibraryFacts(t *testing.T) {
	vmDir := t.TempDir()
	writeFile(t, filepath.Join(vmDir, "disk.qcow2"), qcow2Header(1<<30))
	cfg := testMgmtConfig(t.TempDir(), filepath.Join(t.TempDir(), "no-types"), "")
	cfg.Paths.VMDir, cfg.Management.VMImageMaxBytes = vmDir, 777
	listing, err := newLibrary(t, cfg).ListVMImages(t.Context())
	if err != nil {
		t.Fatalf("ListVMImages: %v", err)
	}
	if listing.Folder != vmDir || listing.TotalBytes != 2*testFreeBytes || listing.FreeBytes != testFreeBytes || listing.MaxUploadBytes != 777 {
		t.Fatalf("listing = %+v, want folder %q, %d of %d bytes free and a 777 byte limit", listing, vmDir, testFreeBytes, 2*testFreeBytes)
	}
	if len(listing.Images) != 1 || listing.Images[0].Format != vmimage.FormatQcow2 {
		t.Fatalf("images = %+v, want the qcow2", listing.Images)
	}
}

// TestListVMImagesMissingDir checks a library directory that does not exist
// is a fault of the host: neither an empty library nor something the caller
// named and is not there.
func TestListVMImagesMissingDir(t *testing.T) {
	l := vmLibrary{dir: filepath.Join(t.TempDir(), "missing")}
	if _, err := l.list(t.Context()); err == nil || errors.Is(err, os.ErrNotExist) {
		t.Fatalf("list of a missing vm directory = %v, want an error that is not a missing file", err)
	}
}

// TestValidateVMImageName checks only a bare, visible file name can be a new
// image's, in the words BeginVMImageUpload refuses it with.
func TestValidateVMImageName(t *testing.T) {
	cases := []struct {
		name    string
		problem string // a fragment; empty for a name that can be used
	}{
		{"debian12.qcow2", ""},
		{"", "must not be empty"},
		{"../evil.qcow2", "without folders"},
		{"sub/dir.qcow2", "without folders"},
		{"/", "without folders"},
		{`vm\disk.qcow2`, "without folders"},
		{" disk.qcow2", "must not start or end with a space"},
		{".hidden", `must not start with "."`},
		{"..", `must not start with "."`},
		{strings.Repeat("a", 255), ""},
		{strings.Repeat("a", 256), "at most 255 bytes"},
		{"a\x00b", "no control character"},
	}
	o := newLibrary(t, &config.AppConfig{Paths: config.Paths{VMDir: t.TempDir()}})
	for _, c := range cases {
		err := validateVMImageName(c.name)
		if c.problem == "" {
			if err != nil {
				t.Errorf("validateVMImageName(%q) = %v, want nil", c.name, err)
			}
			continue
		}
		if !errors.Is(err, ErrInvalidContent) || !strings.Contains(err.Error(), c.problem) {
			t.Errorf("validateVMImageName(%q) = %v, want %q", c.name, err, c.problem)
			continue
		}
		if _, _, begin := o.BeginVMImageUpload(t.Context(), c.name, 1); begin == nil || begin.Error() != err.Error() {
			t.Errorf("BeginVMImageUpload(%q) = %v, want %v", c.name, begin, err)
		}
	}
}

// TestPublishVMImage checks publish never overwrites an image and fails on a
// missing staged file.
func TestPublishVMImage(t *testing.T) {
	l := newVMLibrary(t)
	writeFile(t, filepath.Join(l.dir, "debian12.qcow2"), "existing")
	if err := l.publish(t.Context(), stagedFile(t, "new"), "debian12.qcow2"); !errors.Is(err, ErrVMImageExists) {
		t.Fatalf("publish over an existing image = %v, want ErrVMImageExists", err)
	}
	if data, _ := os.ReadFile(filepath.Join(l.dir, "debian12.qcow2")); string(data) != "existing" {
		t.Fatalf("existing image overwritten: %q", data)
	}
	if err := l.publish(t.Context(), filepath.Join(l.dir, "absent"), "other.qcow2"); err == nil {
		t.Fatal("publish of a missing staged file succeeded")
	}
}

// TestRemoveVMImage checks remove deletes any image the listing shows, by its
// exact name, a new one could not have included, and nothing else.
func TestRemoveVMImage(t *testing.T) {
	cases := []struct {
		name, image string
		want        error
	}{
		{"an image", "disk.qcow2", nil},
		{"an image whose name starts with a space", " disk.qcow2", nil},
		{"an image with a backslash in its name", `vm\disk.qcow2`, nil},
		{"a missing image", "absent.qcow2", ErrVMImageNotFound},
		{"a directory", "folder", ErrVMImageNotFound},
		{"a file in a directory", "folder/disk.qcow2", ErrVMImageNotFound},
		{"a file out of the library", "../outside.qcow2", ErrVMImageNotFound},
		{"a staged upload", ".upload-1", ErrVMImageNotFound},
		{"the library itself", "/", ErrVMImageNotFound},
		{"no name", "", ErrVMImageNotFound},
		{"a name with a NUL", "a\x00b", ErrVMImageNotFound},
		{"a name no file can have", strings.Repeat("a", 256), ErrVMImageNotFound},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := t.TempDir()
			l := vmLibrary{dir: filepath.Join(root, "vm")}
			if err := os.MkdirAll(filepath.Join(l.dir, "folder"), 0o750); err != nil {
				t.Fatal(err)
			}
			files := []string{"disk.qcow2", " disk.qcow2", `vm\disk.qcow2`, "folder/disk.qcow2", "../outside.qcow2", ".upload-1"}
			for _, f := range files {
				writeFile(t, filepath.Join(l.dir, f), "x")
			}
			if err := l.remove(t.Context(), c.image); !errors.Is(err, c.want) {
				t.Fatalf("remove = %v, want %v", err, c.want)
			}
			for _, f := range files {
				_, err := os.Lstat(filepath.Join(l.dir, f))
				if gone := errors.Is(err, os.ErrNotExist); gone != (c.want == nil && f == c.image) {
					t.Errorf("%q gone = %v", f, gone)
				}
			}
		})
	}
}

// TestLibraryVMImages checks ListVMImages and DeleteVMImage work on the
// configured vm/ library.
func TestLibraryVMImages(t *testing.T) {
	vmDir := t.TempDir()
	o := newLibrary(t, &config.AppConfig{Paths: config.Paths{VMDir: vmDir}, Management: config.Management{VMImageMaxBytes: 1 << 20}})
	writeFile(t, filepath.Join(vmDir, "debian12.qcow2"), "fake-qcow2")
	listing, err := o.ListVMImages(t.Context())
	if err != nil || len(listing.Images) != 1 || listing.Images[0].Name != "debian12.qcow2" || listing.Images[0].SizeBytes != int64(len("fake-qcow2")) {
		t.Fatalf("ListVMImages = %+v, %v", listing, err)
	}
	if listing.FreeBytes != testFreeBytes || listing.MaxUploadBytes != 1<<20 {
		t.Fatalf("listing = %d free, %d max; want the probe's free space and the configured limit", listing.FreeBytes, listing.MaxUploadBytes)
	}
	if err := o.DeleteVMImage(t.Context(), "debian12.qcow2"); err != nil {
		t.Fatalf("DeleteVMImage: %v", err)
	}
	if listing, err := o.ListVMImages(t.Context()); err != nil || len(listing.Images) != 0 {
		t.Fatalf("ListVMImages after delete = %+v, %v; want empty", listing, err)
	}
	if err := o.DeleteVMImage(t.Context(), "debian12.qcow2"); !errors.Is(err, ErrVMImageNotFound) {
		t.Fatalf("second DeleteVMImage = %v, want ErrVMImageNotFound", err)
	}
}

// TestVMLibraryOverAFile checks a library path that is not a directory fails
// every operation with an error other than the not-found and exists
// sentinels.
func TestVMLibraryOverAFile(t *testing.T) {
	file := stagedFile(t, "not a directory")
	l := vmLibrary{dir: file, maxBytes: 1024}
	ops := map[string]func() error{
		"checkNew": func() error { return l.checkNew(t.Context(), "disk.qcow2") },
		"remove":   func() error { return l.remove(t.Context(), "disk.qcow2") },
	}
	for name, op := range ops {
		err := op()
		if err == nil || errors.Is(err, ErrVMImageExists) || errors.Is(err, ErrVMImageNotFound) {
			t.Errorf("%s over a file = %v, want an I/O error", name, err)
		}
	}
}

// vmType is a vm node type body booting win.qcow2, with usb as its USB image
// when set and label as its ui label.
func vmType(usb, label string) string {
	body := "runtime: vm\nvm:\n  disk: win.qcow2\n  cpu: 1\n  memory_mib: 128\n  firmware: bios\n"
	if usb != "" {
		body += "  usb_image: " + usb + "\n"
	}
	return body + "ui: {label: " + label + "}\n"
}

// writeVMScenario writes scenario id under root, named name, with body as
// its descriptor's nodes.
func writeVMScenario(t *testing.T, root, id, name, nodes string) {
	t.Helper()
	dir := filepath.Join(root, id, "src")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "scenario.yaml"), "name: "+name+"\nnodes:\n"+nodes)
}

// TestListVMImageUsers checks who names images of the library is listed with
// them, the shared node types and then the scenarios, each sorted by id: that the
// node decides, not its type; that who names none is left out; and that a type
// or a scenario that does not load is listed with why.
func TestListVMImageUsers(t *testing.T) {
	scenarios, shared, custom := t.TempDir(), t.TempDir(), t.TempDir()
	if err := os.Mkdir(filepath.Join(shared, "it"), 0o750); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(shared, "it", "win_vm.yaml"), vmType("stick.img", "Windows"))
	writeFile(t, filepath.Join(shared, "it", "box.yaml"), "image: \"debian:12-slim\"\n")
	writeFile(t, filepath.Join(custom, "my_vm.yaml"), vmType("", "Mine"))
	writeFile(t, filepath.Join(custom, "broken_vm.yaml"), "runtime: vmx\n")
	// plant holds two nodes with the type's disk; lab's node configures its
	// own; own boots a file of the scenario; broken does not load.
	for id, body := range map[string]string{"plant": vmType("stick.img", "Windows"), "lab": vmType("", "Mine"), "own": vmType("", "Mine")} {
		dir := filepath.Join(scenarios, id, "src", "nodes")
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(dir, "win_vm.yaml"), body)
	}
	const win = "type: win_vm"
	writeVMScenario(t, scenarios, "plant", "Plant", "  - {name: a, "+win+"}\n  - {name: b, "+win+"}\n")
	writeVMScenario(t, scenarios, "lab", "", "  - {name: a, type: win_vm, vm: {disk: other.qcow2, usb_image: files/own.img, cpu: 1, memory_mib: 128, firmware: bios}}\n")
	writeVMScenario(t, scenarios, "own", "", "  - {name: a, type: win_vm, vm: {disk: files/own.qcow2, cpu: 1, memory_mib: 128, firmware: bios}}\n")
	writeVMScenario(t, scenarios, "broken", "", "  - {name: a, type: absent}\n")

	users, err := newLibrary(t, testMgmtConfig(scenarios, shared, custom)).ListVMImageUsers(t.Context())
	if err != nil {
		t.Fatalf("ListVMImageUsers: %v", err)
	}
	want := []VMImageUser{
		{Kind: VMImageUserNodeType, ID: "broken_vm", LoadError: "vmx"},
		{Kind: VMImageUserNodeType, ID: "my_vm", Name: "Mine", Images: []string{"win.qcow2"}},
		{Kind: VMImageUserNodeType, ID: "win_vm", Name: "Windows", Images: []string{"win.qcow2", "stick.img"}},
		{Kind: VMImageUserScenario, ID: "broken", LoadError: "absent"},
		{Kind: VMImageUserScenario, ID: "lab", Images: []string{"other.qcow2"}},
		{Kind: VMImageUserScenario, ID: "plant", Name: "Plant", Images: []string{"win.qcow2", "stick.img"}},
	}
	if len(users) != len(want) {
		t.Fatalf("users = %+v, want %d of them", users, len(want))
	}
	for i, u := range users {
		w := want[i]
		if u.Kind != w.Kind || u.ID != w.ID || u.Name != w.Name || !slices.Equal(u.Images, w.Images) {
			t.Errorf("user %d = %+v, want %+v", i, u, w)
		}
		if (w.LoadError == "") != (u.LoadError == "") || !strings.Contains(u.LoadError, w.LoadError) {
			t.Errorf("%s load error = %q, want one naming %q", u.ID, u.LoadError, w.LoadError)
		}
	}
}

// onLoad is a log handler that runs do when scenario id starts loading.
type onLoad struct {
	slog.Handler
	id string
	do func()
}

// Enabled takes every level: the load is traced.
func (onLoad) Enabled(context.Context, slog.Level) bool { return true }

// Handle runs do on the trace of the load, and writes nothing.
func (h onLoad) Handle(_ context.Context, r slog.Record) error {
	r.Attrs(func(a slog.Attr) bool {
		if r.Message == "load scenario" && a.Key == "scenario_id" && a.Value.String() == h.id {
			h.do()
		}
		return true
	})
	return nil
}

// TestListVMImageUsersDuringAChange checks a scenario deleted after the ids were
// read is no user, while one with a file that vanished during its read is listed
// as not read: what it uses is not known.
func TestListVMImageUsersDuringAChange(t *testing.T) {
	cases := []struct {
		name, loading, remove string
		want                  []string
	}{
		{"a scenario deleted before its read", "first", "second", []string{"first"}},
		{"a descriptor that vanishes during the read", "second", "second/src/scenario.yaml", []string{"first", "second"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			scenarios := t.TempDir()
			for _, id := range []string{"first", "second"} {
				writeVMScenario(t, scenarios, id, "", "  - {name: a, runtime: vm, vm: {disk: win.qcow2, cpu: 1, memory_mib: 128, firmware: bios}}\n")
			}
			ctx := logging.IntoContext(t.Context(), slog.New(onLoad{Handler: slog.DiscardHandler, id: c.loading, do: func() {
				if err := os.RemoveAll(filepath.Join(scenarios, c.remove)); err != nil {
					t.Error(err)
				}
			}}))
			users, err := newLibrary(t, testMgmtConfig(scenarios, t.TempDir(), t.TempDir())).ListVMImageUsers(ctx)
			if err != nil {
				t.Fatalf("ListVMImageUsers: %v", err)
			}
			var ids []string
			for _, u := range users {
				ids = append(ids, u.ID)
				if vanished := u.ID == "second"; vanished != (u.LoadError != "") || vanished != (len(u.Images) == 0) {
					t.Errorf("user = %+v", u)
				}
			}
			if !slices.Equal(ids, c.want) {
				t.Fatalf("users = %v, want %v", ids, c.want)
			}
		})
	}
}

// TestListVMImagesFreeSpaceError checks a library whose free space cannot
// be read fails the listing instead of reporting zero.
func TestListVMImagesFreeSpaceError(t *testing.T) {
	o := newLibrary(t, &config.AppConfig{Paths: config.Paths{VMDir: t.TempDir()}})
	failed := errors.New("statfs failed")
	o.disk = fakeDisk{err: failed}
	if _, err := o.ListVMImages(t.Context()); !errors.Is(err, failed) {
		t.Fatalf("ListVMImages = %v, want the probe's error", err)
	}
}

// TestVMImagesOf checks the disk, usb image and initrd of the nodes are returned
// once each, without the scenario's own files, and that a node that is no vm
// names none.
func TestVMImagesOf(t *testing.T) {
	cases := []struct {
		name string
		vms  []*schema.VMSource
		want []string
	}{
		{"no node", nil, nil},
		{"not a vm", []*schema.VMSource{nil}, nil},
		{"disk and usb", []*schema.VMSource{{Disk: "a.qcow2", USBImage: "b.img"}}, []string{"a.qcow2", "b.img"}},
		{"same image twice", []*schema.VMSource{{Disk: "a.img", USBImage: "a.img"}, {Disk: "a.img"}}, []string{"a.img"}},
		{"kernel and initrd", []*schema.VMSource{{Disk: "bzImage", Boot: schema.VMBootKernel, Initrd: "initrd.img"}}, []string{"bzImage", "initrd.img"}},
		{"the scenario's own disk", []*schema.VMSource{{Disk: "files/a.qcow2", USBImage: "b.img"}}, []string{"b.img"}},
	}
	for _, c := range cases {
		nodes := make([]schema.Node, len(c.vms))
		for i, vm := range c.vms {
			nodes[i].VM = vm
		}
		if got := vmImagesOf(nodes...); !slices.Equal(got, c.want) {
			t.Errorf("%s: vmImagesOf = %v, want %v", c.name, got, c.want)
		}
	}
}
