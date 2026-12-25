package management

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"heracles/backend/config"
)

// uploadTestEnv is a Library over temp scenarios, vm and upload directories.
type uploadTestEnv struct {
	o         *Library
	scenarios string
	vmDir     string
	uploadDir string
}

// newUploadTestEnv builds an uploadTestEnv with small upload limits.
func newUploadTestEnv(t *testing.T) *uploadTestEnv {
	t.Helper()
	env := &uploadTestEnv{
		scenarios: t.TempDir(),
		vmDir:     t.TempDir(),
		uploadDir: filepath.Join(t.TempDir(), "uploads"),
	}
	cfg := &config.AppConfig{
		Paths: config.Paths{
			ScenariosDir:       env.scenarios,
			NodeTypesDir:       t.TempDir(),
			CustomNodeTypesDir: t.TempDir(),
			VMDir:              env.vmDir,
		},
		Management: config.Management{
			ImportMaxBytes:     2048,
			DownloadChunkBytes: 4096,
			VMImageMaxBytes:    16,
			UploadDir:          env.uploadDir,
			UploadChunkBytes:   8,
			UploadTTL:          time.Hour,
			MaxUploadSessions:  2,
		},
		VCS: config.VCS{SubtreeMaxFiles: 1000, SubtreeMaxFileBytes: 1 << 20, SubtreeMaxBytes: 1 << 20, SubtreeMaxPathBytes: 1024},
	}
	env.o = newLibrary(t, cfg)
	return env
}

// begin opens the upload of a disk image of size bytes.
func (env *uploadTestEnv) begin(t *testing.T, name string, size int64) string {
	t.Helper()
	id, _, err := env.o.BeginVMImageUpload(t.Context(), name, size)
	if err != nil {
		t.Fatalf("BeginVMImageUpload(%q): %v", name, err)
	}
	return id
}

// stagedFiles lists the files staged in either directory.
func (env *uploadTestEnv) stagedFiles(t *testing.T) []string {
	t.Helper()
	var staged []string
	for _, dir := range []string{env.uploadDir, env.vmDir} {
		found, err := filepath.Glob(filepath.Join(dir, stagedPrefix+"*"))
		if err != nil {
			t.Fatal(err)
		}
		staged = append(staged, found...)
	}
	return staged
}

// appendAll sends payload to session id in chunks of at most size bytes.
func appendAll(t *testing.T, o *Library, id string, payload []byte, size int) {
	t.Helper()
	for offset := 0; offset < len(payload); offset += size {
		if err := o.AppendUpload(t.Context(), id, int64(offset), payload[offset:min(offset+size, len(payload))]); err != nil {
			t.Fatalf("AppendUpload at %d: %v", offset, err)
		}
	}
}

// TestUploadVMImageSessionStoresPayload checks a chunked VM image upload is
// staged beside its library, unseen by the listing, then stored whole with the
// image mode, leaving no staging and no session.
func TestUploadVMImageSessionStoresPayload(t *testing.T) {
	env := newUploadTestEnv(t)
	ctx := t.Context()
	id, chunk, err := env.o.BeginVMImageUpload(ctx, "disk.qcow2", 11)
	if err != nil || chunk != 8 {
		t.Fatalf("BeginVMImageUpload = chunk %d, %v; want the configured 8", chunk, err)
	}
	appendAll(t, env.o, id, []byte("hello world"), chunk)
	if staged := env.stagedFiles(t); len(staged) != 1 || filepath.Dir(staged[0]) != env.vmDir {
		t.Fatalf("staged files = %v, want one in the vm/ library", staged)
	}
	if listing, err := env.o.ListVMImages(ctx); err != nil || len(listing.Images) != 0 {
		t.Fatalf("ListVMImages during the upload = %+v, %v; want none", listing.Images, err)
	}
	if ignored, err := env.o.CommitUpload(ctx, id); err != nil || len(ignored) != 0 {
		t.Fatalf("CommitUpload = %v, %v", ignored, err)
	}
	path := filepath.Join(env.vmDir, "disk.qcow2")
	got, err := os.ReadFile(path)
	if err != nil || string(got) != "hello world" {
		t.Fatalf("stored image = %q, %v", got, err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != imagePerm {
		t.Fatalf("stored image = %v, %v; want mode %o", info, err, imagePerm)
	}
	if files := env.stagedFiles(t); len(files) != 0 {
		t.Fatalf("staged files after commit = %v, want none", files)
	}
	if err := env.o.AppendUpload(ctx, id, 11, []byte("x")); !errors.Is(err, ErrUploadNotFound) {
		t.Fatalf("AppendUpload after commit = %v, want ErrUploadNotFound", err)
	}
}

// TestUploadScenarioImportSession checks an uploaded export imports as a new
// scenario, and that the files macOS added to an archive are named.
func TestUploadScenarioImportSession(t *testing.T) {
	env := newUploadTestEnv(t)
	ctx := t.Context()
	writeScenario(t, env.scenarios, "nodes: []\n")
	appleDouble := filepath.Join(env.scenarios, "demo", "src", "files", "._note.txt")
	if err := os.MkdirAll(filepath.Dir(appleDouble), 0o750); err != nil {
		t.Fatal(err)
	}
	writeFile(t, appleDouble, "x")
	rc, err := env.o.Export(ctx, "demo", false)
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	var archive bytes.Buffer
	if _, err := io.Copy(&archive, rc); err != nil {
		t.Fatalf("drain export: %v", err)
	}
	_ = rc.Close()

	id, chunk, err := env.o.BeginImport(ctx, "copy", int64(archive.Len()))
	if err != nil {
		t.Fatalf("BeginImport: %v", err)
	}
	appendAll(t, env.o, id, archive.Bytes(), chunk)
	ignored, err := env.o.CommitUpload(ctx, id)
	if err != nil || len(ignored) != 1 || ignored[0] != "src/files/._note.txt" {
		t.Fatalf("CommitUpload = %v, %v; want the file left out", ignored, err)
	}
	if _, err := os.Stat(filepath.Join(env.scenarios, "copy", "src", "scenario.yaml")); err != nil {
		t.Fatalf("imported scenario missing: %v", err)
	}
	if files := env.stagedFiles(t); len(files) != 0 {
		t.Fatalf("staged files after commit = %v, want none", files)
	}
}

// TestBeginUploadRefusesDoomedUploads checks a target no commit could reach, a
// size no payload may have and one the disk has no room for are refused before
// anything is staged.
func TestBeginUploadRefusesDoomedUploads(t *testing.T) {
	env := newUploadTestEnv(t)
	env.o.disk = fakeDisk{free: 1024}
	writeScenario(t, env.scenarios, "nodes: []\n")
	writeFile(t, filepath.Join(env.vmDir, "taken.qcow2"), "x")
	for _, c := range []struct {
		name   string
		begin  func(ctx context.Context, target string, size int64) (string, int, error)
		target string
		size   int64
		want   error
	}{
		{"existing scenario", env.o.BeginImport, "demo", 1, ErrScenarioExists},
		{"invalid scenario id", env.o.BeginImport, "../escape", 1, ErrInvalidScenarioID},
		{"archive over the limit", env.o.BeginImport, "new", 2049, ErrInvalidContent},
		{"archive over the free space", env.o.BeginImport, "new", 1025, ErrNoSpace},
		{"existing vm image", env.o.BeginVMImageUpload, "taken.qcow2", 1, ErrVMImageExists},
		{"vm image path", env.o.BeginVMImageUpload, "a/b.qcow2", 1, ErrInvalidContent},
		{"vm image over the limit", env.o.BeginVMImageUpload, "disk.qcow2", 17, ErrInvalidContent},
		{"nothing", env.o.BeginVMImageUpload, "disk.qcow2", 0, ErrInvalidContent},
		{"less than nothing", env.o.BeginVMImageUpload, "disk.qcow2", -1, ErrInvalidContent},
	} {
		t.Run(c.name, func(t *testing.T) {
			if _, _, err := c.begin(t.Context(), c.target, c.size); !errors.Is(err, c.want) {
				t.Fatalf("begin = %v, want %v", err, c.want)
			}
		})
	}
	if files := env.stagedFiles(t); len(files) != 0 {
		t.Fatalf("a refused upload staged %v", files)
	}
	failed := errors.New("statfs failed")
	env.o.disk = fakeDisk{err: failed}
	if _, _, err := env.o.BeginImport(t.Context(), "new", 1); !errors.Is(err, failed) {
		t.Fatalf("BeginImport = %v, want the probe's error", err)
	}
}

// TestFailedChunkEndsTheSession checks an oversized chunk, one at another
// offset, one past the announced size and one that cannot be written each end
// the session and delete its staging.
func TestFailedChunkEndsTheSession(t *testing.T) {
	for _, c := range []struct {
		name   string
		offset int64
		chunk  string
		broken bool
		want   error
	}{
		{name: "over upload_chunk_bytes", offset: 2, chunk: "123456789", want: ErrInvalidContent},
		{name: "repeated", offset: 0, chunk: "ab", want: ErrUploadOffset},
		{name: "past the size", offset: 2, chunk: "abc", want: ErrInvalidContent},
		{name: "not written", offset: 2, chunk: "ab", broken: true, want: os.ErrClosed},
	} {
		t.Run(c.name, func(t *testing.T) {
			env := newUploadTestEnv(t)
			size := int64(4)
			if len(c.chunk) > 8 {
				// Within the size, so only the chunk limit refuses it
				size = 16
			}
			id := env.begin(t, "disk.qcow2", size)
			appendAll(t, env.o, id, []byte("ab"), 8)
			if c.broken {
				if err := env.o.uploads.sessions[id].file.Close(); err != nil {
					t.Fatal(err)
				}
			}
			if err := env.o.AppendUpload(t.Context(), id, c.offset, []byte(c.chunk)); !errors.Is(err, c.want) {
				t.Fatalf("AppendUpload = %v, want %v", err, c.want)
			}
			if err := env.o.AppendUpload(t.Context(), id, 2, []byte("cd")); !errors.Is(err, ErrUploadNotFound) {
				t.Errorf("AppendUpload after the failure = %v, want ErrUploadNotFound", err)
			}
			if files := env.stagedFiles(t); len(files) != 0 {
				t.Errorf("staged files after the failure = %v, want none", files)
			}
		})
	}
}

// TestAbortUploadDeletesStagedBytes checks an abort deletes the staging,
// ends the session and stores nothing.
func TestAbortUploadDeletesStagedBytes(t *testing.T) {
	env := newUploadTestEnv(t)
	ctx := t.Context()
	id := env.begin(t, "disk.qcow2", 8)
	appendAll(t, env.o, id, []byte("partial"), 8)
	if err := env.o.AbortUpload(ctx, id); err != nil {
		t.Fatalf("AbortUpload: %v", err)
	}
	if files := env.stagedFiles(t); len(files) != 0 {
		t.Fatalf("staged files after abort = %v, want none", files)
	}
	if _, err := env.o.CommitUpload(ctx, id); !errors.Is(err, ErrUploadNotFound) {
		t.Fatalf("CommitUpload after abort = %v, want ErrUploadNotFound", err)
	}
	if err := env.o.AbortUpload(ctx, id); !errors.Is(err, ErrUploadNotFound) {
		t.Fatalf("second AbortUpload = %v, want ErrUploadNotFound", err)
	}
	if entries, err := os.ReadDir(env.vmDir); err != nil || len(entries) != 0 {
		t.Fatalf("vm/ library after abort = %v, %v; want nothing", entries, err)
	}
}

// TestFailedCommitEndsSession checks a commit of a payload that is no archive,
// or that is not whole, fails, ends the session and deletes its staging.
func TestFailedCommitEndsSession(t *testing.T) {
	for name, size := range map[string]int64{"no archive": 14, "not whole": 15} {
		t.Run(name, func(t *testing.T) {
			env := newUploadTestEnv(t)
			id, _, err := env.o.BeginImport(t.Context(), "copy", size)
			if err != nil {
				t.Fatalf("BeginImport: %v", err)
			}
			appendAll(t, env.o, id, []byte("not an archive"), 8)
			if _, err := env.o.CommitUpload(t.Context(), id); !errors.Is(err, ErrInvalidContent) {
				t.Fatalf("CommitUpload = %v, want ErrInvalidContent", err)
			}
			if files := env.stagedFiles(t); len(files) != 0 {
				t.Fatalf("staged files after a failed commit = %v, want none", files)
			}
			if _, err := env.o.CommitUpload(t.Context(), id); !errors.Is(err, ErrUploadNotFound) {
				t.Fatalf("second CommitUpload = %v, want ErrUploadNotFound", err)
			}
		})
	}
}

// TestIncompleteImageIsNotStored checks the commit of an image with bytes missing
// is refused and puts nothing in the library.
func TestIncompleteImageIsNotStored(t *testing.T) {
	env := newUploadTestEnv(t)
	id := env.begin(t, "disk.qcow2", 8)
	appendAll(t, env.o, id, []byte("partial"), 8)
	if _, err := env.o.CommitUpload(t.Context(), id); !errors.Is(err, ErrInvalidContent) {
		t.Fatalf("CommitUpload = %v, want ErrInvalidContent", err)
	}
	if entries, err := os.ReadDir(env.vmDir); err != nil || len(entries) != 0 {
		t.Fatalf("vm/ library = %v, %v; want nothing", entries, err)
	}
}

// TestNewLibraryRemovesLeftoverUploads checks the start of a Library empties
// both staging directories.
func TestNewLibraryRemovesLeftoverUploads(t *testing.T) {
	cfg := testMgmtConfig(t.TempDir(), t.TempDir(), t.TempDir())
	cfg.Management.UploadDir, cfg.Paths.VMDir = t.TempDir(), t.TempDir()
	for _, dir := range []string{cfg.Management.UploadDir, cfg.Paths.VMDir} {
		writeFile(t, filepath.Join(dir, stagedPrefix+"left"), "x")
	}
	newLibrary(t, cfg)
	for _, dir := range []string{cfg.Management.UploadDir, cfg.Paths.VMDir} {
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
			t.Errorf("%s after the start = %v, %v; want nothing", dir, entries, err)
		}
	}
}

// TestIdleUploadExpires checks an idle session ends by itself, its staging
// deleted, once the TTL has passed since its last append.
func TestIdleUploadExpires(t *testing.T) {
	env := newUploadTestEnv(t)
	synctest.Test(t, func(t *testing.T) {
		id := env.begin(t, "disk.qcow2", 4)
		for offset := range int64(2) {
			time.Sleep(59 * time.Minute)
			if err := env.o.AppendUpload(t.Context(), id, offset, []byte("x")); err != nil {
				t.Fatalf("AppendUpload within the TTL: %v", err)
			}
		}
		time.Sleep(59 * time.Minute)
		if files := env.stagedFiles(t); len(files) != 1 {
			t.Fatalf("staged files within the TTL = %v, want one", files)
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		if files := env.stagedFiles(t); len(files) != 0 {
			t.Fatalf("staged files after the TTL = %v, want none", files)
		}
		if err := env.o.AppendUpload(t.Context(), id, 2, []byte("x")); !errors.Is(err, ErrUploadNotFound) {
			t.Fatalf("AppendUpload after the TTL = %v, want ErrUploadNotFound", err)
		}
	})
}

// TestStartRemovesLeftoverUploads checks a new Library deletes what an earlier
// one staged, in both directories, and nothing else, and warns of what it
// cannot delete.
func TestStartRemovesLeftoverUploads(t *testing.T) {
	env := newUploadTestEnv(t)
	if err := os.MkdirAll(env.uploadDir, 0o750); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{env.uploadDir, env.vmDir} {
		writeFile(t, filepath.Join(dir, stagedPrefix+"left"), "x")
		writeFile(t, filepath.Join(dir, "kept"), "x")
	}
	stuck := filepath.Join(env.uploadDir, stagedPrefix+"stuck")
	if err := os.MkdirAll(filepath.Join(stuck, "full"), 0o750); err != nil {
		t.Fatal(err)
	}
	var logged bytes.Buffer
	removeLeftoverUploads(slog.New(slog.NewTextHandler(&logged, nil)), env.uploadDir, env.vmDir, filepath.Join(env.vmDir, "absent"))
	if files := env.stagedFiles(t); len(files) != 1 || files[0] != stuck {
		t.Fatalf("staged files after the start = %v, want only %s", files, stuck)
	}
	if out := logged.String(); strings.Count(out, "level=WARN") != 1 || !strings.Contains(out, "stuck") {
		t.Fatalf("logged %q, want one warning naming what is left", out)
	}
	for _, dir := range []string{env.uploadDir, env.vmDir} {
		if _, err := os.Stat(filepath.Join(dir, "kept")); err != nil {
			t.Errorf("the start removed a file that is no upload: %v", err)
		}
	}
}

// TestBeginUploadCapsOpenSessions checks a session beyond
// max_upload_sessions is refused and leaves no staged file, and one frees up
// once another ends.
func TestBeginUploadCapsOpenSessions(t *testing.T) {
	env := newUploadTestEnv(t)
	first := env.begin(t, "a.qcow2", 1)
	env.begin(t, "b.qcow2", 1)
	if _, _, err := env.o.BeginVMImageUpload(t.Context(), "c.qcow2", 1); !errors.Is(err, ErrTooManyUploads) {
		t.Fatalf("third upload = %v, want ErrTooManyUploads", err)
	}
	if files := env.stagedFiles(t); len(files) != 2 {
		t.Fatalf("staged files = %v, want 2", files)
	}
	if err := env.o.AbortUpload(t.Context(), first); err != nil {
		t.Fatalf("AbortUpload: %v", err)
	}
	env.begin(t, "c.qcow2", 1)
}

// TestBeginUploadWithoutStaging checks a staging file that cannot be created
// fails the upload without taking a session slot.
func TestBeginUploadWithoutStaging(t *testing.T) {
	env := newUploadTestEnv(t)
	if err := os.MkdirAll(env.uploadDir, 0o750); err != nil {
		t.Fatal(err)
	}
	makeUnreadable(t, env.uploadDir)
	if _, _, err := env.o.BeginImport(t.Context(), "copy", 1); err == nil {
		t.Fatal("BeginImport without a writable upload directory succeeded")
	}
	if n := len(env.o.uploads.sessions); n != 0 {
		t.Fatalf("open sessions = %d, want none", n)
	}
}

// makeUnreadable removes every permission from path until the test ends; it
// skips the test under root, whom permissions do not stop.
func makeUnreadable(t *testing.T, path string) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root reads regardless of permissions")
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, info.Mode()) })
}
