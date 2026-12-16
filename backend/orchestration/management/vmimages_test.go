package management

import (
	"encoding/binary"
	"errors"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"heracles/backend/config"
	"heracles/backend/domain/vmimage"
	"heracles/backend/schema"
)

// newVMLibrary returns a vmLibrary over a fresh directory capped at maxBytes.
func newVMLibrary(t *testing.T, maxBytes int64) vmLibrary {
	t.Helper()
	return vmLibrary{dir: t.TempDir(), maxBytes: maxBytes, detected: newVMImageCache()}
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
	l := newVMLibrary(t, 1024)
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
	l := newVMLibrary(t, 1024)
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
		{name: "dangling.qcow2", format: vmimage.FormatUnknown, text: "Unreadable", unreadable: true, problem: problemLink},
		{name: "escape.qcow2", format: vmimage.FormatUnknown, text: "Unreadable", unreadable: true, problem: problemLink},
		{name: "dirlink", format: vmimage.FormatUnknown, text: "Unreadable", unreadable: true, problem: problemNotRegular},
		{name: "pipe.img", format: vmimage.FormatUnknown, text: "Unreadable", unreadable: true, problem: problemNotRegular},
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
	l := newVMLibrary(t, 1024)
	path := filepath.Join(l.dir, "locked.qcow2")
	writeFile(t, path, qcow2Header(1<<30))
	writeFile(t, filepath.Join(l.dir, "open.qcow2"), qcow2Header(1<<30))
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	images := imagesByName(t, l)
	if got := images["locked.qcow2"]; !got.Unreadable || got.Format != vmimage.FormatUnknown || got.Problem != problemUnreadable {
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
	for _, p := range []string{problemLink, problemNotRegular, problemUnreadable} {
		if !strings.HasSuffix(p, ".") || strings.Contains(p, ". ") || strings.ContainsFunc(p, func(r rune) bool { return r < ' ' || r > '~' }) {
			t.Errorf("problem %q is not one ASCII sentence", p)
		}
	}
}

// TestListVMImagesCache checks an unchanged image is not opened again (new
// content under the same size and time goes unseen), a changed one is read
// again, and a deleted one leaves the cache.
func TestListVMImagesCache(t *testing.T) {
	l := newVMLibrary(t, 1024)
	path := filepath.Join(l.dir, "disk.img")
	qcow2 := qcow2Header(1 << 30)
	writeFile(t, path, qcow2)
	stamp := time.Unix(1700000000, 0)
	if err := os.Chtimes(path, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	if got := imagesByName(t, l)["disk.img"]; got.Format != vmimage.FormatQcow2 {
		t.Fatalf("first listing = %+v, want a qcow2", got)
	}

	// Same size and time, other bytes: the cached answer stands
	writeFile(t, path, "KDMV"+qcow2[4:])
	if err := os.Chtimes(path, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	got := imagesByName(t, l)["disk.img"]
	if got.Format != vmimage.FormatQcow2 {
		t.Fatalf("unchanged image = %+v, want the remembered qcow2 without a read", got)
	}
	// The caller owns what it gets: changing it must not reach the cache
	got.UsableAs[0] = vmimage.RoleUSB
	if again := imagesByName(t, l)["disk.img"]; !slices.Equal(again.UsableAs, []vmimage.Role{vmimage.RoleDisk}) {
		t.Fatalf("roles after a caller changed its copy = %v, want disk", again.UsableAs)
	}

	// A new modification time is a new image
	later := stamp.Add(time.Second)
	if err := os.Chtimes(path, later, later); err != nil {
		t.Fatal(err)
	}
	if got := imagesByName(t, l)["disk.img"]; got.Format != vmimage.FormatVMDK {
		t.Fatalf("touched image = %+v, want it read again as a vmdk", got)
	}
	// So is a new size
	writeFile(t, path, qcow2+"tail")
	if err := os.Chtimes(path, later, later); err != nil {
		t.Fatal(err)
	}
	if got := imagesByName(t, l)["disk.img"]; got.Format != vmimage.FormatQcow2 {
		t.Fatalf("resized image = %+v, want it read again as a qcow2", got)
	}

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if images := imagesByName(t, l); len(images) != 0 || len(l.detected.entries) != 0 {
		t.Fatalf("after the delete: %d images, %d cached; want none of either", len(images), len(l.detected.entries))
	}
}

// TestVMImageCacheDropsStaleEntry checks a lookup under another size or
// time misses and forgets the entry, so an image that turned unreadable
// keeps no old answer.
func TestVMImageCacheDropsStaleEntry(t *testing.T) {
	c := newVMImageCache()
	stamp := time.Unix(1700000000, 0)
	c.put("a", 10, stamp, vmimage.Info{Format: vmimage.FormatRaw})
	if _, ok := c.get("absent", 10, stamp); ok {
		t.Fatal("get of an unknown image hit")
	}
	if got, ok := c.get("a", 10, stamp); !ok || got.Format != vmimage.FormatRaw {
		t.Fatalf("get = %+v, %v; want the entry", got, ok)
	}
	if _, ok := c.get("a", 11, stamp); ok {
		t.Fatal("get under another size hit")
	}
	if _, ok := c.get("a", 10, stamp); ok {
		t.Fatal("the stale entry survived its miss")
	}
}

// TestListVMImagesConcurrent lists the library from many goroutines while
// images change, appear and disappear; the race detector checks the cache.
func TestListVMImagesConcurrent(t *testing.T) {
	l := newVMLibrary(t, 1024)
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
// folder as configured, its filesystem's size and free space, the upload
// limit and the KVM probe's answer.
func TestListVMImagesLibraryFacts(t *testing.T) {
	vmDir := t.TempDir()
	writeFile(t, filepath.Join(vmDir, "disk.qcow2"), qcow2Header(1<<30))
	cfg := &config.AppConfig{Paths: config.Paths{VMDir: vmDir}, Management: config.Management{VMImageMaxBytes: 777}}
	o := newLibrary(t, cfg, dummyRunningChecker{})
	for _, kvm := range []bool{true, false} {
		o.kvm = fakeKVM(kvm)
		listing, err := o.ListVMImages(t.Context())
		if err != nil {
			t.Fatalf("ListVMImages: %v", err)
		}
		if listing.Folder != vmDir || listing.TotalBytes != 2*testFreeBytes || listing.FreeBytes != testFreeBytes ||
			listing.MaxUploadBytes != 777 || listing.KVMUsable != kvm {
			t.Fatalf("listing = %+v, want folder %q, %d of %d bytes free, a 777 byte limit and kvm %v", listing, vmDir, testFreeBytes, 2*testFreeBytes, kvm)
		}
		if len(listing.Images) != 1 || listing.Images[0].Format != vmimage.FormatQcow2 {
			t.Fatalf("images = %+v, want the qcow2", listing.Images)
		}
	}
}

// TestListVMImagesMissingDir checks a library directory that does not exist
// is an error, not an empty library.
func TestListVMImagesMissingDir(t *testing.T) {
	l := vmLibrary{dir: filepath.Join(t.TempDir(), "missing")}
	if _, err := l.list(t.Context()); err == nil {
		t.Fatal("list of a missing vm directory succeeded")
	}
}

// TestValidateVMImageName checks only a bare, visible file name is an image
// name.
func TestValidateVMImageName(t *testing.T) {
	cases := []struct {
		name string
		ok   bool
	}{
		{"debian12.qcow2", true},
		{"", false},
		{"../evil.qcow2", false},
		{"sub/dir.qcow2", false},
		{"/abs.qcow2", false},
		{".hidden", false},
		{"..", false},
	}
	for _, c := range cases {
		if err := validateVMImageName(c.name); (err == nil) != c.ok {
			t.Errorf("validateVMImageName(%q) = %v, want ok %v", c.name, err, c.ok)
		}
	}
}

// TestSaveVMImage checks save stores the content under the cap, including a
// cap at math.MaxInt64, and refuses an oversized image leaving nothing behind.
func TestSaveVMImage(t *testing.T) {
	cases := []struct {
		name     string
		maxBytes int64
		content  string
		stored   bool
	}{
		{"content under the cap", 1024, "fake-qcow2-bytes", true},
		{"content at the cap", 4, "qcow", true},
		{"a cap at the largest int64", math.MaxInt64, "fake-qcow2-bytes", true},
		{"content past the cap", 4, "qcow2", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			l := newVMLibrary(t, c.maxBytes)
			err := l.save(t.Context(), "disk.qcow2", strings.NewReader(c.content))
			if c.stored {
				got, readErr := os.ReadFile(filepath.Join(l.dir, "disk.qcow2"))
				if err != nil || readErr != nil || string(got) != c.content {
					t.Fatalf("save = %v, stored %q (%v), want %q", err, got, readErr, c.content)
				}
				return
			}
			if err == nil {
				t.Fatal("save accepted an image past the cap")
			}
			if entries, _ := os.ReadDir(l.dir); len(entries) != 0 {
				t.Fatalf("leftovers after a refused image: %v", entries)
			}
		})
	}
}

// TestSaveVMImageCopyError checks a failing source fails the save and leaves
// no staged file.
func TestSaveVMImageCopyError(t *testing.T) {
	l := newVMLibrary(t, 1024)
	if err := l.save(t.Context(), "disk.qcow2", failingReader{}); err == nil {
		t.Fatal("save from a failing source succeeded")
	}
	if entries, _ := os.ReadDir(l.dir); len(entries) != 0 {
		t.Fatalf("leftovers after a failed copy: %v", entries)
	}
}

// failingReader is an io.Reader that always fails.
type failingReader struct{}

// Read fails.
func (failingReader) Read([]byte) (int, error) { return 0, errors.New("read failed") }

// TestPublishVMImage checks publish never overwrites an image and fails on a
// missing staged file.
func TestPublishVMImage(t *testing.T) {
	l := newVMLibrary(t, 1024)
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

// TestStoreStagedVMImage checks a staged upload becomes the image with the
// image mode, and a taken or invalid name is refused.
func TestStoreStagedVMImage(t *testing.T) {
	l := newVMLibrary(t, 1024)
	staged := filepath.Join(l.dir, "upload.part")
	writeFile(t, staged, "disk")
	if err := l.storeStaged(t.Context(), staged, "debian.qcow2"); err != nil {
		t.Fatalf("storeStaged: %v", err)
	}
	info, err := os.Stat(filepath.Join(l.dir, "debian.qcow2"))
	if err != nil || info.Mode().Perm() != imagePerm || info.Size() != 4 {
		t.Fatalf("image = %v, %v; want 4 bytes with mode %o", info, err, imagePerm)
	}
	if err := l.storeStaged(t.Context(), staged, "debian.qcow2"); !errors.Is(err, ErrVMImageExists) {
		t.Fatalf("second store = %v, want ErrVMImageExists", err)
	}
	if err := l.storeStaged(t.Context(), staged, "../escape.qcow2"); err == nil {
		t.Fatal("store under an escaping name succeeded")
	}
}

// TestStoreStagedVMImageCopiesAcrossFilesystems checks a staged upload on
// another filesystem is copied under the cap rather than linked.
func TestStoreStagedVMImageCopiesAcrossFilesystems(t *testing.T) {
	other, err := os.MkdirTemp("/dev/shm", "heracles-vm-")
	if err != nil {
		t.Skipf("no tmpfs at /dev/shm: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(other) })
	staged := filepath.Join(other, "upload.part")
	writeFile(t, staged, "qcow2")

	small := newVMLibrary(t, 2)
	if err := small.storeStaged(t.Context(), staged, "too-big.qcow2"); err == nil {
		t.Fatal("storeStaged copied past the cap")
	}
	l := newVMLibrary(t, 1024)
	if err := l.storeStaged(t.Context(), staged, "debian12.qcow2"); err != nil {
		t.Fatalf("storeStaged = %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(l.dir, "debian12.qcow2")); err != nil || string(data) != "qcow2" {
		t.Fatalf("stored image = %q (err %v), want the staged content", data, err)
	}
	if err := l.storeStaged(t.Context(), filepath.Join(other, "absent.part"), "absent.qcow2"); err == nil {
		t.Fatal("storeStaged of a missing staged file succeeded")
	}
}

// TestRemoveVMImage checks remove deletes an image and refuses, without
// deleting anything, a name the listing never shows.
func TestRemoveVMImage(t *testing.T) {
	cases := []struct {
		name  string
		setup func(dir string)
		want  error
		gone  bool
	}{
		{"an image", func(dir string) { writeFile(t, filepath.Join(dir, "disk.qcow2"), "x") }, nil, true},
		{"a missing image", func(string) {}, ErrVMImageNotFound, true},
		{"a directory", func(dir string) { _ = os.Mkdir(filepath.Join(dir, "disk.qcow2"), 0o750) }, ErrVMImageNotFound, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			l := newVMLibrary(t, 1024)
			c.setup(l.dir)
			if err := l.remove(t.Context(), "disk.qcow2"); !errors.Is(err, c.want) || (c.want == nil && err != nil) {
				t.Fatalf("remove = %v, want %v", err, c.want)
			}
			_, statErr := os.Lstat(filepath.Join(l.dir, "disk.qcow2"))
			if gone := errors.Is(statErr, os.ErrNotExist); gone != c.gone {
				t.Fatalf("entry gone = %v, want %v", gone, c.gone)
			}
		})
	}
}

// TestRemoveVMImageRejectsInvalidName checks an escaping name is refused
// before anything is touched.
func TestRemoveVMImageRejectsInvalidName(t *testing.T) {
	l := newVMLibrary(t, 1024)
	if err := l.remove(t.Context(), "../escape.qcow2"); err == nil || errors.Is(err, ErrVMImageNotFound) {
		t.Fatalf("remove(escaping name) = %v, want a name error", err)
	}
}

// TestLibraryVMImages checks ListVMImages and DeleteVMImage work on the
// configured vm/ library.
func TestLibraryVMImages(t *testing.T) {
	vmDir := t.TempDir()
	o := newLibrary(t, &config.AppConfig{Paths: config.Paths{VMDir: vmDir}, Management: config.Management{VMImageMaxBytes: 1 << 20}}, dummyRunningChecker{})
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
	l := vmLibrary{dir: file, maxBytes: 1024, detected: newVMImageCache()}
	ops := map[string]func() error{
		"checkNew": func() error { return l.checkNew(t.Context(), "disk.qcow2") },
		"remove":   func() error { return l.remove(t.Context(), "disk.qcow2") },
		"save":     func() error { return l.save(t.Context(), "disk.qcow2", strings.NewReader("x")) },
	}
	for name, op := range ops {
		err := op()
		if err == nil || errors.Is(err, ErrVMImageExists) || errors.Is(err, ErrVMImageNotFound) {
			t.Errorf("%s over a file = %v, want an I/O error", name, err)
		}
	}
}

// vmType is a vm node type body booting disk, with usb as its USB image
// when set and label as its ui label.
func vmType(disk, usb, label string) string {
	body := "runtime: vm\nvm:\n  disk: " + disk + "\n  cpu: 1\n  memory_mib: 128\n  firmware: bios\n"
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
	writeFile(t, filepath.Join(dir, "scenario.yaml"), "id: "+id+"\nname: "+name+"\nnodes:\n"+nodes)
}

// TestListVMImagesUsedBy checks each image lists the shared node types that
// name it as disk or usb image, then the scenarios whose resolved vm nodes
// do, once each, sorted by id; that an override decides, not the type; and
// that a scenario that does not load is left out.
func TestListVMImagesUsedBy(t *testing.T) {
	scenarios, shared, custom, vmDir := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	if err := os.Mkdir(filepath.Join(shared, "it"), 0o750); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(shared, "it", "win_vm.yaml"), vmType("win.qcow2", "stick.img", "Windows"))
	writeFile(t, filepath.Join(custom, "my_vm.yaml"), vmType("win.qcow2", "", "Mine"))
	for _, image := range []string{"win.qcow2", "stick.img", "other.qcow2", "unused.qcow2"} {
		writeFile(t, filepath.Join(vmDir, image), "x")
	}
	// plant holds two nodes of the type; lab overrides the type's vm block
	// and names a file of its own; broken does not load.
	writeVMScenario(t, scenarios, "plant", "Plant", "  - {name: a, type: win_vm}\n  - {name: b, type: win_vm}\n")
	writeVMScenario(t, scenarios, "lab", "", "  - {name: a, type: my_vm, vm: {disk: other.qcow2, usb_image: files/own.img, cpu: 1, memory_mib: 128, firmware: bios}}\n")
	writeVMScenario(t, scenarios, "broken", "", "  - {name: a, type: absent}\n")

	cfg := testMgmtConfig(scenarios, shared, custom)
	cfg.Paths.VMDir = vmDir
	listing, err := newLibrary(t, cfg, dummyRunningChecker{}).ListVMImages(t.Context())
	if err != nil {
		t.Fatalf("ListVMImages: %v", err)
	}
	nodeType, scenario := VMImageUserNodeType, VMImageUserScenario
	want := map[string][]VMImageUser{
		"other.qcow2":  {{scenario, "lab", ""}},
		"stick.img":    {{nodeType, "win_vm", "Windows"}, {scenario, "plant", "Plant"}},
		"unused.qcow2": nil,
		"win.qcow2":    {{nodeType, "my_vm", "Mine"}, {nodeType, "win_vm", "Windows"}, {scenario, "plant", "Plant"}},
	}
	if len(listing.Images) != len(want) {
		t.Fatalf("images = %+v, want %d of them", listing.Images, len(want))
	}
	for _, img := range listing.Images {
		if !slices.Equal(img.UsedBy, want[img.Name]) {
			t.Errorf("%s used by %+v, want %+v", img.Name, img.UsedBy, want[img.Name])
		}
	}
}

// TestListVMImagesFreeSpaceError checks a library whose free space cannot
// be read fails the listing instead of reporting zero.
func TestListVMImagesFreeSpaceError(t *testing.T) {
	o := newLibrary(t, &config.AppConfig{Paths: config.Paths{VMDir: t.TempDir()}}, dummyRunningChecker{})
	failed := errors.New("statfs failed")
	o.disk = fakeDisk{err: failed}
	if _, err := o.ListVMImages(t.Context()); !errors.Is(err, failed) {
		t.Fatalf("ListVMImages = %v, want the probe's error", err)
	}
}

// TestVMImagesOf checks a node's disk, usb image and initrd are returned once each
// and a node that is no vm names none.
func TestVMImagesOf(t *testing.T) {
	cases := []struct {
		name string
		vm   *schema.VMSource
		want []string
	}{
		{"not a vm", nil, nil},
		{"disk only", &schema.VMSource{Disk: "a.qcow2"}, []string{"a.qcow2"}},
		{"disk and usb", &schema.VMSource{Disk: "a.qcow2", USBImage: "b.img"}, []string{"a.qcow2", "b.img"}},
		{"same image twice", &schema.VMSource{Disk: "a.img", USBImage: "a.img"}, []string{"a.img"}},
		{"kernel and initrd", &schema.VMSource{Disk: "bzImage", Boot: schema.VMBootKernel, Initrd: "initrd.img"}, []string{"bzImage", "initrd.img"}},
	}
	for _, c := range cases {
		if got := vmImagesOf(schema.Node{VM: c.vm}); !slices.Equal(got, c.want) {
			t.Errorf("%s: vmImagesOf = %v, want %v", c.name, got, c.want)
		}
	}
}
