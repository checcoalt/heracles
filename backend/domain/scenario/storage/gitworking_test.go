package storage

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"heracles/backend/domain/vcs"
)

// TestStageSubtree checks StageSubtree writes files with their modes and
// refuses LFS pointers and size mismatches.
func TestStageSubtree(t *testing.T) {
	blobs := map[string]string{
		"h1": "id: demo\n",
		"h2": "#!/bin/sh\necho hi\n",
		"h3": "version https://git-lfs.github.com/spec/v1\noid sha256:abc\nsize 12\n",
	}
	dir := filepath.Join(t.TempDir(), "src")
	entries := []vcs.TreeEntry{
		{Path: "scenario.yaml", Mode: vcs.ModeRegular, Hash: "h1", Size: 9},
		{Path: "files/bin/run.sh", Mode: vcs.ModeExecutable, Hash: "h2", Size: 18},
	}
	if err := StageSubtree(context.Background(), dir, entries, openBytes(blobs)); err != nil {
		t.Fatalf("StageSubtree: %v", err)
	}
	info, err := os.Stat(filepath.Join(dir, "files", "bin", "run.sh"))
	if err != nil || info.Mode().Perm()&0o111 == 0 {
		t.Fatalf("executable bit not applied: %v, %v", info, err)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "scenario.yaml")); string(data) != "id: demo\n" {
		t.Fatalf("content = %q", data)
	}
	cases := map[string][]vcs.TreeEntry{
		"lfs pointer":   {{Path: "big.bin", Mode: vcs.ModeRegular, Hash: "h3", Size: int64(len(blobs["h3"]))}},
		"size mismatch": {{Path: "x.txt", Mode: vcs.ModeRegular, Hash: "h1", Size: 3}},
		"missing blob":  {{Path: "x.txt", Mode: vcs.ModeRegular, Hash: "nope", Size: 1}},
		"symlink":       {{Path: "l", Mode: vcs.ModeSymlink, Hash: "h1", Size: 9}},
	}
	for name, entries := range cases {
		err := StageSubtree(context.Background(), filepath.Join(t.TempDir(), "src"), entries, openBytes(blobs))
		if err == nil {
			t.Fatalf("%s: accepted", name)
		}
		if (name == "lfs pointer" || name == "symlink") && !errors.Is(err, vcs.ErrUnsupportedContent) {
			t.Fatalf("%s: %v, want ErrUnsupportedContent", name, err)
		}
	}
	// A blob shorter than the listing says is detected.
	short := map[string]string{"h1": "id"}
	open := func(hash string) (io.ReadCloser, int64, error) {
		return io.NopCloser(strings.NewReader(short[hash])), 9, nil
	}
	if err := StageSubtree(context.Background(), filepath.Join(t.TempDir(), "src"), entries[:1], open); err == nil {
		t.Fatal("short blob accepted")
	}
}

// TestListWorkingFilesHashesAndCaches checks ListWorkingFiles reports modes
// and hashes and serves unchanged files from the cache.
func TestListWorkingFilesHashesAndCaches(t *testing.T) {
	r, srcDir, _ := sourceFixture(t)
	if err := os.Chmod(filepath.Join(srcDir, "files", "run.py"), 0o755); err != nil {
		t.Fatal(err)
	}
	cache := NewBlobCache()
	files, err := r.ListWorkingFiles(context.Background(), "demo", cache)
	if err != nil {
		t.Fatalf("ListWorkingFiles: %v", err)
	}
	var got []string
	for _, f := range files {
		got = append(got, f.Path+":"+f.Mode.String())
	}
	if strings.Join(got, ",") != "files/run.py:executable,nodes/local.yaml:file,scenario.yaml:file" {
		t.Fatalf("listing = %v", got)
	}
	want, _ := vcs.HashBlob(strings.NewReader("print('v1')\n"), 12)
	if files[0].Hash != want || files[0].Size != 12 {
		t.Fatalf("run.py = %+v, want hash %s", files[0], want)
	}
	// An in-place rewrite keeping size and mtime is served from the cache;
	// an uncached listing reads the new bytes.
	runPy := filepath.Join(srcDir, "files", "run.py")
	info, err := os.Stat(runPy)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(runPy, []byte("print('v2')\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(runPy, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	cached, err := r.ListWorkingFiles(context.Background(), "demo", cache)
	if err != nil || cached[0].Hash != want {
		t.Fatalf("cached listing = %+v, %v; want the remembered hash %s", cached, err, want)
	}
	fresh, err := r.ListWorkingFiles(context.Background(), "demo", nil)
	rewritten, _ := vcs.HashBlob(strings.NewReader("print('v2')\n"), 12)
	if err != nil || fresh[0].Hash != rewritten {
		t.Fatalf("uncached listing = %+v, %v; want %s", fresh, err, rewritten)
	}
	// A symlink is listed for the portability check to refuse; the cache
	// may be nil.
	if err := os.Symlink("run.py", filepath.Join(srcDir, "files", "alias.py")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	files, err = r.ListWorkingFiles(context.Background(), "demo", nil)
	if err != nil || files[0].Path != "files/alias.py" || files[0].Mode != vcs.ModeSymlink || files[0].Hash != "" {
		t.Fatalf("symlink listing = %+v, %v", files, err)
	}
	if err := vcs.CheckPortability(files, vcs.SubtreeLimits{MaxFiles: 10, MaxFileBytes: 1 << 20, MaxTotalBytes: 1 << 20, MaxPathBytes: 1024}); !errors.Is(err, vcs.ErrUnsupportedContent) {
		t.Fatalf("symlink passed portability: %v", err)
	}
	if _, err := r.ListWorkingFiles(context.Background(), "ghost", nil); err == nil {
		t.Fatal("missing scenario listed")
	}
}

// TestOpenWorkingFile checks OpenWorkingFile returns content and stamp, and
// UnchangedFile notices a rewrite.
func TestOpenWorkingFile(t *testing.T) {
	r, srcDir, _ := sourceFixture(t)
	f, stamp, err := r.OpenWorkingFile(t.Context(), "demo", "files/run.py")
	if err != nil {
		t.Fatalf("OpenWorkingFile: %v", err)
	}
	data, _ := io.ReadAll(f)
	if string(data) != "print('v1')\n" || stamp.Size != 12 {
		t.Fatalf("content = %q, stamp %+v", data, stamp)
	}
	if err := UnchangedFile(t.Context(), f, stamp); err != nil {
		t.Fatalf("UnchangedFile: %v", err)
	}
	writeFile(t, filepath.Join(srcDir, "files", "run.py"), "print('v2 longer')\n")
	if err := UnchangedFile(t.Context(), f, stamp); !errors.Is(err, ErrSourceUnstable) {
		t.Fatalf("UnchangedFile after rewrite = %v", err)
	}
	_ = f.Close()
	for _, rel := range []string{"../escape", "/abs", ".", "files"} {
		if f, _, err := r.OpenWorkingFile(t.Context(), "demo", rel); err == nil {
			_ = f.Close()
			t.Fatalf("%q accepted", rel)
		}
	}
	if _, _, err := r.OpenWorkingFile(t.Context(), "demo", "files/missing.py"); !errors.Is(err, ErrSourceUnstable) {
		t.Fatalf("missing file = %v, want ErrSourceUnstable", err)
	}
}

// TestStageSubtreeAndListWorkingFilesHonorCancellation checks both stop on a
// cancelled context.
func TestStageSubtreeAndListWorkingFilesHonorCancellation(t *testing.T) {
	blobs := map[string]string{"h1": "id: demo\n"}
	entries := []vcs.TreeEntry{{Path: "scenario.yaml", Mode: vcs.ModeRegular, Hash: "h1", Size: 9}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	dir := filepath.Join(t.TempDir(), "src")
	if err := StageSubtree(ctx, dir, entries, openBytes(blobs)); !errors.Is(err, context.Canceled) {
		t.Fatalf("StageSubtree(cancelled) = %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "scenario.yaml")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("a cancelled staging wrote a file")
	}
	r, _, _ := sourceFixture(t)
	if _, err := r.ListWorkingFiles(ctx, "demo", nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("ListWorkingFiles(cancelled) = %v", err)
	}
}
