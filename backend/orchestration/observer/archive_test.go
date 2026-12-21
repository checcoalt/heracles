package observer

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// readArchive reads a gzip-compressed tar whole into path-to-content, with
// the entries' order.
func readArchive(t *testing.T, r io.Reader) (map[string]string, []string) {
	t.Helper()
	gz, err := gzip.NewReader(r)
	if err != nil {
		t.Fatalf("gzip: %v", err)
	}
	tr := tar.NewReader(gz)
	files := map[string]string{}
	var order []string
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return files, order
		}
		if err != nil {
			t.Fatalf("tar: %v", err)
		}
		if hdr.Typeflag != tar.TypeReg {
			t.Fatalf("entry %q has type %q, want a regular file", hdr.Name, hdr.Typeflag)
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			t.Fatalf("read %q: %v", hdr.Name, err)
		}
		files[hdr.Name] = string(data)
		order = append(order, hdr.Name)
	}
}

// TestArchiveRun checks the archive holds exactly the run's regular files,
// by run-relative path and in path order, with their content, and neither a
// link nor what a link points at outside the run.
func TestArchiveRun(t *testing.T) {
	scenarioDir, older, _ := newScenarioWithRuns(t)
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(older.Dir, "out")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/etc/passwd", filepath.Join(older.Dir, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(older.Dir, "empty"), 0o750); err != nil {
		t.Fatal(err)
	}

	rc, err := ArchiveRun(t.Context(), scenarioDir, older.ID)
	if err != nil {
		t.Fatalf("ArchiveRun: %v", err)
	}
	files, order := readArchive(t, rc)
	if err := rc.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if !reflect.DeepEqual(order, []string{"logs/plc/plc-000001.log", "run.json"}) {
		t.Fatalf("archive entries = %q", order)
	}
	runJSON, err := os.ReadFile(filepath.Join(older.Dir, runFile))
	if err != nil {
		t.Fatal(err)
	}
	if files["logs/plc/plc-000001.log"] != "line\n" || files["run.json"] != string(runJSON) {
		t.Fatalf("archive content = %q", files)
	}
}

// TestArchiveRunOfALiveRun checks a run still open archives as a snapshot
// of what is on disk.
func TestArchiveRunOfALiveRun(t *testing.T) {
	scenarioDir, _, newer := newScenarioWithRuns(t)
	rc, err := ArchiveRun(t.Context(), scenarioDir, newer.ID)
	if err != nil {
		t.Fatalf("ArchiveRun: %v", err)
	}
	defer func() { _ = rc.Close() }()
	if files, _ := readArchive(t, rc); files["run.json"] == "" {
		t.Fatalf("live run archive = %q, want its run.json", files)
	}
}

// TestArchiveRunRefusesAnUnknownRun checks a run id naming no run, or not a
// single path element, is ErrRunNotFound before anything streams.
func TestArchiveRunRefusesAnUnknownRun(t *testing.T) {
	scenarioDir, _, _ := newScenarioWithRuns(t)
	for _, id := range []string{"missing", "", "..", "../.."} {
		if rc, err := ArchiveRun(t.Context(), scenarioDir, id); !errors.Is(err, ErrRunNotFound) {
			if rc != nil {
				_ = rc.Close()
			}
			t.Errorf("ArchiveRun(%q) = %v, want ErrRunNotFound", id, err)
		}
	}
}

// TestArchiveRunReportsAnUnreadableFile checks a file that cannot be read
// fails the stream instead of yielding a silently partial archive.
func TestArchiveRunReportsAnUnreadableFile(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads any file")
	}
	scenarioDir, older, _ := newScenarioWithRuns(t)
	if err := os.Chmod(filepath.Join(older.Dir, runFile), 0o000); err != nil {
		t.Fatal(err)
	}
	rc, err := ArchiveRun(t.Context(), scenarioDir, older.ID)
	if err != nil {
		t.Fatalf("ArchiveRun: %v", err)
	}
	defer func() { _ = rc.Close() }()
	if _, err := io.ReadAll(rc); err == nil {
		t.Fatal("an unreadable file archived without an error")
	}
}

// TestArchiveRunStopsWhenClosedEarly checks closing the reader before the
// end unblocks the writer, so an abandoned download leaks nothing.
func TestArchiveRunStopsWhenClosedEarly(t *testing.T) {
	scenarioDir, older, _ := newScenarioWithRuns(t)
	rc, err := ArchiveRun(t.Context(), scenarioDir, older.ID)
	if err != nil {
		t.Fatalf("ArchiveRun: %v", err)
	}
	if err := rc.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if _, err := rc.Read(make([]byte, 1)); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("read after close = %v, want io.ErrClosedPipe", err)
	}
}

// TestRunTempFileIsNeverPartOfTheRun checks the temporary file a live run
// rewrites run.json through is left out of the listing, the size and the
// archive, so none of them races the rename.
func TestRunTempFileIsNeverPartOfTheRun(t *testing.T) {
	scenarioDir, _, newer := newScenarioWithRuns(t)
	dir, err := runDir(scenarioDir, newer.ID)
	if err != nil {
		t.Fatal(err)
	}
	before, err := dirSize(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, runFile+".tmp-123"), []byte("half"), 0o600); err != nil {
		t.Fatal(err)
	}

	files, err := ListFiles(t.Context(), scenarioDir, newer.ID)
	if err != nil {
		t.Fatalf("ListFiles: %v", err)
	}
	for _, f := range files {
		if isRunTemp(filepath.Base(f.Path)) {
			t.Errorf("ListFiles lists %q", f.Path)
		}
	}
	if after, err := dirSize(dir); err != nil || after != before {
		t.Errorf("dirSize = %d, %v; want %d without the temporary file", after, err, before)
	}
	rc, err := ArchiveRun(t.Context(), scenarioDir, newer.ID)
	if err != nil {
		t.Fatalf("ArchiveRun: %v", err)
	}
	defer func() { _ = rc.Close() }()
	archived, _ := readArchive(t, rc)
	if _, ok := archived[runFile+".tmp-123"]; ok {
		t.Error("the archive holds the temporary file")
	}
}

// TestWalkSkipToleratesAVanishedEntry checks an entry gone between reading
// its directory and visiting it is passed over, while an error on the run
// directory itself still fails.
func TestWalkSkipToleratesAVanishedEntry(t *testing.T) {
	if skip, err := walkSkip("/run/x/file", "/run/x", nil, os.ErrNotExist); !skip || err != nil {
		t.Errorf("walkSkip(vanished entry) = %v, %v; want true, nil", skip, err)
	}
	if _, err := walkSkip("/run/x", "/run/x", nil, os.ErrNotExist); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("walkSkip(run dir gone) error = %v, want ErrNotExist", err)
	}
}
