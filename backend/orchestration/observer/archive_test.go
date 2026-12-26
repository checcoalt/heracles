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
	before, err := ReadRun(t.Context(), scenarioDir, newer.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(newer.Dir, runTempPrefix+"123"), []byte("half"), 0o600); err != nil {
		t.Fatal(err)
	}
	// A file a node wrote may have any name
	copied := "files/plc/data/" + runTempPrefix + "old"
	if err := os.MkdirAll(filepath.Join(newer.Dir, filepath.Dir(copied)), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(newer.Dir, copied), []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}

	files, err := ListFiles(t.Context(), scenarioDir, newer.ID)
	if err != nil {
		t.Fatalf("ListFiles: %v", err)
	}
	if len(files) != 2 || files[0].Path != copied || files[1].Path != runFile {
		t.Errorf("ListFiles = %v, want the copied file and run.json", files)
	}
	if after, err := ReadRun(t.Context(), scenarioDir, newer.ID); err != nil || after.SizeBytes != before.SizeBytes+4 {
		t.Errorf("size = %d, %v; want %d with the copied file alone", after.SizeBytes, err, before.SizeBytes+4)
	}
	rc, err := ArchiveRun(t.Context(), scenarioDir, newer.ID)
	if err != nil {
		t.Fatalf("ArchiveRun: %v", err)
	}
	defer func() { _ = rc.Close() }()
	archived, _ := readArchive(t, rc)
	if len(archived) != 2 || archived[copied] != "mine" {
		t.Errorf("archive = %v, want the copied file and run.json", archived)
	}
}

// TestArchiveRunFailsOnAFileThatGoes checks a file that goes while the run is archived is
// the reader's error, never a shorter archive.
func TestArchiveRunFailsOnAFileThatGoes(t *testing.T) {
	scenarioDir, older, _ := newScenarioWithRuns(t)
	root, err := openRun(scenarioDir, older.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	// The first file waits in the pipe while the run is deleted
	pr, pw := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- writeArchive(root, pw) }()
	if _, err := pr.Read(make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
	if _, err := DeleteRun(t.Context(), scenarioDir, older.ID); err != nil {
		t.Fatal(err)
	}
	go func() { _, _ = io.Copy(io.Discard, pr) }()
	if err := <-done; !errors.Is(err, os.ErrNotExist) && !errors.Is(err, ErrFileNotFound) {
		t.Fatalf("archive of a run deleted meanwhile = %v, want an error", err)
	}
}
