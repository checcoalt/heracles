package management

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"heracles/backend/config"
)

// uploadTestEnv is a Library over temp scenarios, vm and upload directories,
// with a controllable clock for the session expiry.
type uploadTestEnv struct {
	o         *Library
	scenarios string
	vmDir     string
	uploadDir string
	now       time.Time
}

// newUploadTestEnv builds an uploadTestEnv with small upload limits.
func newUploadTestEnv(t *testing.T) *uploadTestEnv {
	t.Helper()
	env := &uploadTestEnv{
		scenarios: t.TempDir(),
		vmDir:     t.TempDir(),
		uploadDir: filepath.Join(t.TempDir(), "uploads"),
		now:       time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
	}
	cfg := &config.AppConfig{
		Paths: config.Paths{
			ScenariosDir:       env.scenarios,
			NodeTypesDir:       t.TempDir(),
			CustomNodeTypesDir: t.TempDir(),
			VMDir:              env.vmDir,
		},
		Management: config.Management{
			ImportMaxBytes:    1 << 20,
			ExportChunkBytes:  4096,
			VMImageMaxBytes:   16,
			UploadDir:         env.uploadDir,
			UploadChunkBytes:  8,
			UploadTTL:         time.Hour,
			MaxUploadSessions: 2,
		},
		VCS: config.VCS{SubtreeMaxFiles: 1000},
	}
	env.o = newLibrary(t, cfg, dummyRunningChecker{})
	env.o.uploads.now = func() time.Time { return env.now }
	return env
}

// stagedFiles lists the files currently in the upload directory.
func (env *uploadTestEnv) stagedFiles(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir(env.uploadDir)
	if err != nil {
		t.Fatalf("read upload dir: %v", err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// appendAll sends payload to session id in chunks of at most size bytes.
func appendAll(t *testing.T, o *Library, id string, payload []byte, size int) {
	t.Helper()
	var offset int64
	for len(payload) > 0 {
		n := min(size, len(payload))
		got, err := o.AppendUpload(context.Background(), id, offset, payload[:n])
		if err != nil {
			t.Fatalf("AppendUpload at %d: %v", offset, err)
		}
		offset += int64(n)
		if got != offset {
			t.Fatalf("AppendUpload received = %d, want %d", got, offset)
		}
		payload = payload[n:]
	}
}

// TestUploadVMImageSessionStoresPayload checks a chunked VM image upload is
// stored whole, leaves no staging, and ends its session.
func TestUploadVMImageSessionStoresPayload(t *testing.T) {
	env := newUploadTestEnv(t)
	ctx := context.Background()

	id, chunk, err := env.o.BeginUpload(ctx, UploadKindVMImage, "disk.qcow2")
	if err != nil {
		t.Fatalf("BeginUpload: %v", err)
	}
	if chunk != 8 {
		t.Fatalf("BeginUpload chunk = %d, want the configured 8", chunk)
	}
	appendAll(t, env.o, id, []byte("hello world"), chunk)
	if err := env.o.CommitUpload(ctx, id); err != nil {
		t.Fatalf("CommitUpload: %v", err)
	}

	got, err := os.ReadFile(filepath.Join(env.vmDir, "disk.qcow2"))
	if err != nil {
		t.Fatalf("read stored image: %v", err)
	}
	if string(got) != "hello world" {
		t.Fatalf("stored image = %q, want %q", got, "hello world")
	}
	if files := env.stagedFiles(t); len(files) != 0 {
		t.Fatalf("staged files after commit = %v, want none", files)
	}
	if _, err := env.o.AppendUpload(ctx, id, 11, []byte("x")); !errors.Is(err, ErrUploadNotFound) {
		t.Fatalf("AppendUpload after commit = %v, want ErrUploadNotFound", err)
	}
}

// TestUploadEmptyVMImage checks an upload with no chunk stores an empty image.
func TestUploadEmptyVMImage(t *testing.T) {
	env := newUploadTestEnv(t)
	ctx := context.Background()
	id, _, err := env.o.BeginUpload(ctx, UploadKindVMImage, "empty.img")
	if err != nil {
		t.Fatalf("BeginUpload: %v", err)
	}
	if err := env.o.CommitUpload(ctx, id); err != nil {
		t.Fatalf("CommitUpload: %v", err)
	}
	info, err := os.Stat(filepath.Join(env.vmDir, "empty.img"))
	if err != nil || info.Size() != 0 {
		t.Fatalf("stat stored image = %v, %v; want an empty file", info, err)
	}
}

// TestUploadScenarioImportSession checks an uploaded export imports as a new
// scenario.
func TestUploadScenarioImportSession(t *testing.T) {
	env := newUploadTestEnv(t)
	ctx := context.Background()
	writeScenario(t, env.scenarios, "id: demo\nnodes: []\n")
	rc, err := env.o.Export(ctx, "demo", false)
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	var archive bytes.Buffer
	if _, err := io.Copy(&archive, rc); err != nil {
		t.Fatalf("drain export: %v", err)
	}
	_ = rc.Close()

	id, chunk, err := env.o.BeginUpload(ctx, UploadKindScenarioImport, "copy")
	if err != nil {
		t.Fatalf("BeginUpload: %v", err)
	}
	appendAll(t, env.o, id, archive.Bytes(), chunk)
	if err := env.o.CommitUpload(ctx, id); err != nil {
		t.Fatalf("CommitUpload: %v", err)
	}
	if _, err := os.Stat(filepath.Join(env.scenarios, "copy", "src", "scenario.yaml")); err != nil {
		t.Fatalf("imported scenario missing: %v", err)
	}
}

// TestBeginUploadRefusesDoomedTargets checks a target no commit could reach
// is refused before anything is staged.
func TestBeginUploadRefusesDoomedTargets(t *testing.T) {
	env := newUploadTestEnv(t)
	ctx := context.Background()
	writeScenario(t, env.scenarios, "id: demo\nnodes: []\n")
	if err := os.WriteFile(filepath.Join(env.vmDir, "taken.qcow2"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name   string
		kind   UploadKind
		target string
		want   error
	}{
		{"existing scenario", UploadKindScenarioImport, "demo", ErrScenarioExists},
		{"invalid scenario id", UploadKindScenarioImport, "../escape", nil},
		{"existing vm image", UploadKindVMImage, "taken.qcow2", ErrVMImageExists},
		{"vm image path", UploadKindVMImage, "a/b.qcow2", nil},
		{"unknown kind", UploadKind(0), "x", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, _, err := env.o.BeginUpload(ctx, c.kind, c.target)
			if err == nil {
				t.Fatal("BeginUpload = nil error, want a refusal")
			}
			if c.want != nil && !errors.Is(err, c.want) {
				t.Fatalf("BeginUpload = %v, want %v", err, c.want)
			}
		})
	}
	if _, err := os.Stat(env.uploadDir); !os.IsNotExist(err) {
		t.Fatalf("a refused BeginUpload staged something: stat err = %v", err)
	}
}

// TestAppendUploadRefusesBadChunks checks an oversized chunk, a stale
// offset, growth past the cap and an unknown session are refused.
func TestAppendUploadRefusesBadChunks(t *testing.T) {
	env := newUploadTestEnv(t)
	ctx := context.Background()
	id, _, err := env.o.BeginUpload(ctx, UploadKindVMImage, "disk.qcow2")
	if err != nil {
		t.Fatalf("BeginUpload: %v", err)
	}
	if _, err := env.o.AppendUpload(ctx, id, 0, []byte("123456789")); !errors.Is(err, ErrInvalidContent) {
		t.Fatal("expected a chunk over upload_chunk_bytes to be refused")
	}
	if _, err := env.o.AppendUpload(ctx, id, 0, []byte("12345678")); err != nil {
		t.Fatalf("AppendUpload: %v", err)
	}
	if _, err := env.o.AppendUpload(ctx, id, 0, []byte("again")); !errors.Is(err, ErrUploadOffset) {
		t.Fatalf("AppendUpload at a stale offset = %v, want ErrUploadOffset", err)
	}
	if _, err := env.o.AppendUpload(ctx, id, 8, []byte("12345678")); err != nil {
		t.Fatalf("AppendUpload up to the cap: %v", err)
	}
	if _, err := env.o.AppendUpload(ctx, id, 16, []byte("x")); !errors.Is(err, ErrInvalidContent) {
		t.Fatal("expected a chunk past vm_image_max_bytes to be refused")
	}
	if _, err := env.o.AppendUpload(ctx, "nope", 0, []byte("x")); !errors.Is(err, ErrUploadNotFound) {
		t.Fatalf("AppendUpload to an unknown session = %v, want ErrUploadNotFound", err)
	}
}

// TestAbortUploadDeletesStagedBytes checks an abort deletes the staging,
// ends the session and stores nothing.
func TestAbortUploadDeletesStagedBytes(t *testing.T) {
	env := newUploadTestEnv(t)
	ctx := context.Background()
	id, _, err := env.o.BeginUpload(ctx, UploadKindVMImage, "disk.qcow2")
	if err != nil {
		t.Fatalf("BeginUpload: %v", err)
	}
	appendAll(t, env.o, id, []byte("partial"), 8)
	if err := env.o.AbortUpload(ctx, id); err != nil {
		t.Fatalf("AbortUpload: %v", err)
	}
	if files := env.stagedFiles(t); len(files) != 0 {
		t.Fatalf("staged files after abort = %v, want none", files)
	}
	if err := env.o.CommitUpload(ctx, id); !errors.Is(err, ErrUploadNotFound) {
		t.Fatalf("CommitUpload after abort = %v, want ErrUploadNotFound", err)
	}
	if err := env.o.AbortUpload(ctx, id); !errors.Is(err, ErrUploadNotFound) {
		t.Fatalf("second AbortUpload = %v, want ErrUploadNotFound", err)
	}
	if _, err := os.Stat(filepath.Join(env.vmDir, "disk.qcow2")); !os.IsNotExist(err) {
		t.Fatalf("an aborted upload stored an image: stat err = %v", err)
	}
}

// TestFailedCommitEndsSession checks a failed commit still ends the session
// and deletes its staging.
func TestFailedCommitEndsSession(t *testing.T) {
	env := newUploadTestEnv(t)
	ctx := context.Background()
	id, _, err := env.o.BeginUpload(ctx, UploadKindScenarioImport, "copy")
	if err != nil {
		t.Fatalf("BeginUpload: %v", err)
	}
	appendAll(t, env.o, id, []byte("not an archive"), 8)
	if err := env.o.CommitUpload(ctx, id); !errors.Is(err, ErrInvalidContent) {
		t.Fatal("expected a commit of a non-archive to fail")
	}
	if files := env.stagedFiles(t); len(files) != 0 {
		t.Fatalf("staged files after a failed commit = %v, want none", files)
	}
	if err := env.o.CommitUpload(ctx, id); !errors.Is(err, ErrUploadNotFound) {
		t.Fatalf("second CommitUpload = %v, want ErrUploadNotFound", err)
	}
}

// TestIdleUploadExpires checks the TTL counts from the last append and an
// expired session is gone with its staging.
func TestIdleUploadExpires(t *testing.T) {
	env := newUploadTestEnv(t)
	ctx := context.Background()
	id, _, err := env.o.BeginUpload(ctx, UploadKindVMImage, "disk.qcow2")
	if err != nil {
		t.Fatalf("BeginUpload: %v", err)
	}
	env.now = env.now.Add(30 * time.Minute)
	if _, err := env.o.AppendUpload(ctx, id, 0, []byte("x")); err != nil {
		t.Fatalf("AppendUpload within the TTL: %v", err)
	}
	// The append refreshed the session, so the TTL counts from it.
	env.now = env.now.Add(59 * time.Minute)
	if _, err := env.o.AppendUpload(ctx, id, 1, []byte("y")); err != nil {
		t.Fatalf("AppendUpload within the TTL of the last append: %v", err)
	}
	env.now = env.now.Add(61 * time.Minute)
	if _, err := env.o.AppendUpload(ctx, id, 2, []byte("z")); !errors.Is(err, ErrUploadNotFound) {
		t.Fatalf("AppendUpload after the TTL = %v, want ErrUploadNotFound", err)
	}
	if files := env.stagedFiles(t); len(files) != 0 {
		t.Fatalf("staged files after expiry = %v, want none", files)
	}
}

// TestSweepRemovesOrphanedStagedFiles checks an old staged file no session
// owns is deleted, and other files are kept.
func TestSweepRemovesOrphanedStagedFiles(t *testing.T) {
	env := newUploadTestEnv(t)
	ctx := context.Background()
	if err := os.MkdirAll(env.uploadDir, 0o750); err != nil {
		t.Fatal(err)
	}
	orphan := filepath.Join(env.uploadDir, "left-by-a-previous-run"+stagedSuffix)
	unrelated := filepath.Join(env.uploadDir, "keep.txt")
	for _, p := range []string{orphan, unrelated} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	old := env.now.Add(-2 * time.Hour)
	for _, p := range []string{orphan, unrelated} {
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}

	if _, _, err := env.o.BeginUpload(ctx, UploadKindVMImage, "disk.qcow2"); err != nil {
		t.Fatalf("BeginUpload: %v", err)
	}
	if _, err := os.Stat(orphan); !os.IsNotExist(err) {
		t.Fatalf("orphaned staged file survived the sweep: stat err = %v", err)
	}
	if _, err := os.Stat(unrelated); err != nil {
		t.Fatalf("the sweep removed a file that is not a staged upload: %v", err)
	}
}

// TestBeginUploadCapsOpenSessions checks a session beyond
// max_upload_sessions is refused and leaves no staged file, and one frees up
// once another ends.
func TestBeginUploadCapsOpenSessions(t *testing.T) {
	env := newUploadTestEnv(t)
	ctx := context.Background()
	first, _, err := env.o.BeginUpload(ctx, UploadKindVMImage, "a.qcow2")
	if err != nil {
		t.Fatalf("BeginUpload 1: %v", err)
	}
	if _, _, err := env.o.BeginUpload(ctx, UploadKindVMImage, "b.qcow2"); err != nil {
		t.Fatalf("BeginUpload 2: %v", err)
	}
	if _, _, err := env.o.BeginUpload(ctx, UploadKindVMImage, "c.qcow2"); !errors.Is(err, ErrTooManyUploads) {
		t.Fatalf("BeginUpload 3 = %v, want ErrTooManyUploads", err)
	}
	if entries, _ := os.ReadDir(env.uploadDir); len(entries) != 2 {
		t.Fatalf("staged files = %d, want 2", len(entries))
	}
	if err := env.o.AbortUpload(ctx, first); err != nil {
		t.Fatalf("AbortUpload: %v", err)
	}
	if _, _, err := env.o.BeginUpload(ctx, UploadKindVMImage, "c.qcow2"); err != nil {
		t.Fatalf("BeginUpload after a slot freed: %v", err)
	}
}

// TestBeginUploadWithoutStaging checks a staging file that cannot be created
// fails BeginUpload without taking a session slot.
func TestBeginUploadWithoutStaging(t *testing.T) {
	env := newUploadTestEnv(t)
	if err := os.MkdirAll(env.uploadDir, 0o750); err != nil {
		t.Fatal(err)
	}
	makeUnreadable(t, env.uploadDir)
	if _, _, err := env.o.BeginUpload(t.Context(), UploadKindVMImage, "a.qcow2"); err == nil {
		t.Fatal("BeginUpload without a writable upload directory succeeded")
	}
	if n := len(env.o.uploads.sessions); n != 0 {
		t.Fatalf("open sessions = %d, want none", n)
	}
}

// TestBeginUploadOverAnUnlistableDirectory checks an upload directory the
// sweep cannot list still stages new uploads.
func TestBeginUploadOverAnUnlistableDirectory(t *testing.T) {
	env := newUploadTestEnv(t)
	if err := os.MkdirAll(env.uploadDir, 0o300); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(env.uploadDir, 0o750) })
	if os.Geteuid() == 0 {
		t.Skip("root lists regardless of permissions")
	}
	id, _, err := env.o.BeginUpload(t.Context(), UploadKindVMImage, "a.qcow2")
	if err != nil {
		t.Fatalf("BeginUpload: %v", err)
	}
	if _, err := os.Stat(filepath.Join(env.uploadDir, id+stagedSuffix)); err != nil {
		t.Fatalf("staged file missing: %v", err)
	}
}

// TestAppendUploadReportsAFailedRollback checks a chunk whose write fails is
// refused, and a rollback that also fails is joined to the error.
func TestAppendUploadReportsAFailedRollback(t *testing.T) {
	env := newUploadTestEnv(t)
	id, _, err := env.o.BeginUpload(t.Context(), UploadKindVMImage, "disk.qcow2")
	if err != nil {
		t.Fatalf("BeginUpload: %v", err)
	}
	// Close the staging file under the session, so write and rollback fail.
	if err := env.o.uploads.sessions[id].file.Close(); err != nil {
		t.Fatal(err)
	}
	_, err = env.o.AppendUpload(t.Context(), id, 0, []byte("x"))
	if err == nil || !strings.Contains(err.Error(), "stage chunk") || !strings.Contains(err.Error(), "roll back staged upload") {
		t.Fatalf("AppendUpload = %v, want the write and rollback failures", err)
	}
	if size := env.o.uploads.sessions[id].size; size != 0 {
		t.Fatalf("session size = %d after a failed write, want 0", size)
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
