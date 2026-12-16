package observer

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

// newScenarioWithRuns opens two runs a minute apart in a fresh scenario
// directory, the older closed with reason destroy and two files, and returns
// the directory and both runs.
func newScenarioWithRuns(t *testing.T) (string, *Run, *Run) {
	t.Helper()
	scenarioDir := t.TempDir()
	limits := Limits{ChunkBytes: 1 << 20, MaxRunBytes: 1 << 30}
	older, err := Open(t.Context(), scenarioDir, "plant", "rev-1", nil, at, limits)
	if err != nil {
		t.Fatal(err)
	}
	if err := older.Note(t.Context(), "agent:/w not copied"); err != nil {
		t.Fatal(err)
	}
	w := older.newChunkWriter("logs/plc", "plc", ".log", nil)
	if err := w.write([]byte("line\n")); err != nil {
		t.Fatal(err)
	}
	_ = w.close()
	if err := older.Close(t.Context(), CloseDestroy, at.Add(30*time.Second)); err != nil {
		t.Fatal(err)
	}
	newer, err := Open(t.Context(), scenarioDir, "plant", "rev-2", nil, at.Add(time.Minute), limits)
	if err != nil {
		t.Fatal(err)
	}
	return scenarioDir, older, newer
}

// TestListRunsNewestFirst checks runs come back newest first with their
// metadata and size, and stray entries under observed/ are not runs.
func TestListRunsNewestFirst(t *testing.T) {
	scenarioDir, older, newer := newScenarioWithRuns(t)
	// A file and a directory without run.json are not runs
	if err := os.WriteFile(filepath.Join(scenarioDir, DirName, "stray"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(scenarioDir, DirName, "empty"), 0o750); err != nil {
		t.Fatal(err)
	}

	runs, err := ListRuns(t.Context(), scenarioDir)
	if err != nil {
		t.Fatalf("ListRuns: %v", err)
	}
	if len(runs) != 2 || runs[0].ID != newer.ID || runs[1].ID != older.ID {
		t.Fatalf("runs = %+v", runs)
	}
	got := runs[1]
	if got.Scenario != "plant" || got.FormatVersion != FormatVersion || got.Revision != "rev-1" || got.CloseReason != CloseDestroy ||
		!got.Closed.Equal(at.Add(30*time.Second)) || !reflect.DeepEqual(got.Notes, []string{"agent:/w not copied"}) || got.SizeBytes <= int64(len("line\n")) {
		t.Fatalf("older run = %+v", got)
	}
	if !runs[0].Closed.IsZero() || runs[0].CloseReason != "" {
		t.Fatalf("open run reports a closing: %+v", runs[0])
	}

	if none, err := ListRuns(t.Context(), t.TempDir()); err != nil || none != nil {
		t.Fatalf("ListRuns of a never deployed scenario = %v, %v", none, err)
	}
}

// TestReadRunRejectsBadIDs checks ids that are not a run are ErrRunNotFound.
func TestReadRunRejectsBadIDs(t *testing.T) {
	scenarioDir, _, _ := newScenarioWithRuns(t)
	if err := os.Mkdir(filepath.Join(scenarioDir, DirName, "bad"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(scenarioDir, DirName, "bad", runFile), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"", ".", "..", "../x", "missing", "bad"} {
		if _, err := ReadRun(t.Context(), scenarioDir, id); !errors.Is(err, ErrRunNotFound) {
			t.Errorf("ReadRun(t.Context(), %q) = %v, want ErrRunNotFound", id, err)
		}
	}
}

// TestListAndOpenFiles checks a run's regular files are listed with their
// sizes and opened by path, while links, directories and escaping paths are
// refused.
func TestListAndOpenFiles(t *testing.T) {
	scenarioDir, older, _ := newScenarioWithRuns(t)
	if err := os.Symlink("/etc/passwd", filepath.Join(older.Dir, "link")); err != nil {
		t.Fatal(err)
	}

	files, err := ListFiles(t.Context(), scenarioDir, older.ID)
	if err != nil {
		t.Fatalf("ListFiles: %v", err)
	}
	var paths []string
	for _, f := range files {
		paths = append(paths, f.Path)
	}
	if !reflect.DeepEqual(paths, []string{"logs/plc/plc-000001.log", "run.json"}) {
		t.Fatalf("paths = %q", paths)
	}

	rc, err := OpenFile(t.Context(), scenarioDir, older.ID, "logs/plc/plc-000001.log")
	if err != nil {
		t.Fatalf("OpenFile: %v", err)
	}
	data, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(data) != "line\n" {
		t.Fatalf("content = %q", data)
	}
	for _, rel := range []string{"link", "logs", "", "../../../etc/passwd", "missing"} {
		if _, err := OpenFile(t.Context(), scenarioDir, older.ID, rel); !errors.Is(err, ErrFileNotFound) {
			t.Errorf("OpenFile(t.Context(), %q) = %v, want ErrFileNotFound", rel, err)
		}
	}
	if _, err := ListFiles(t.Context(), scenarioDir, "missing"); !errors.Is(err, ErrRunNotFound) {
		t.Fatalf("ListFiles(t.Context(), missing) = %v", err)
	}
	if _, err := OpenFile(t.Context(), scenarioDir, "missing", "run.json"); !errors.Is(err, ErrRunNotFound) {
		t.Fatalf("OpenFile(t.Context(), missing run) = %v", err)
	}
}

// TestDeleteRun checks deleting a run removes its directory and reports the
// bytes it held, and a missing run is ErrRunNotFound.
func TestDeleteRun(t *testing.T) {
	scenarioDir, older, newer := newScenarioWithRuns(t)
	want, err := ReadRun(t.Context(), scenarioDir, older.ID)
	if err != nil {
		t.Fatal(err)
	}
	freed, err := DeleteRun(t.Context(), scenarioDir, older.ID)
	if err != nil || freed != want.SizeBytes {
		t.Fatalf("DeleteRun = %d, %v; want %d", freed, err, want.SizeBytes)
	}
	runs, _ := ListRuns(t.Context(), scenarioDir)
	if len(runs) != 1 || runs[0].ID != newer.ID {
		t.Fatalf("runs after delete = %+v", runs)
	}
	if _, err := DeleteRun(t.Context(), scenarioDir, older.ID); !errors.Is(err, ErrRunNotFound) {
		t.Fatalf("second DeleteRun = %v", err)
	}
}

// TestListRunsUnreadableTree checks an observed path that is not a
// directory is reported.
func TestListRunsUnreadableTree(t *testing.T) {
	scenarioDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(scenarioDir, DirName), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ListRuns(t.Context(), scenarioDir); err == nil {
		t.Fatal("ListRuns read a regular file as the observed tree")
	}
}

// TestStoreReportsUnreadableRun checks every reader of a run reports a
// subdirectory it cannot walk instead of a partial result.
func TestStoreReportsUnreadableRun(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads an unreadable directory")
	}
	scenarioDir, older, _ := newScenarioWithRuns(t)
	locked := filepath.Join(older.Dir, "logs")
	if err := os.Chmod(locked, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o750) })
	readers := map[string]func() error{
		"ListRuns":  func() error { _, err := ListRuns(t.Context(), scenarioDir); return err },
		"ReadRun":   func() error { _, err := ReadRun(t.Context(), scenarioDir, older.ID); return err },
		"ListFiles": func() error { _, err := ListFiles(t.Context(), scenarioDir, older.ID); return err },
		"DeleteRun": func() error { _, err := DeleteRun(t.Context(), scenarioDir, older.ID); return err },
	}
	for name, read := range readers {
		if err := read(); err == nil || errors.Is(err, ErrRunNotFound) {
			t.Errorf("%s = %v, want a walk error", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(older.Dir, runFile)); err != nil {
		t.Fatalf("a failed DeleteRun removed the run: %v", err)
	}
}

// TestOpenFileRefusesALinkOutOfTheRun checks a path through a directory
// link planted under the run is refused when the link leaves the run.
func TestOpenFileRefusesALinkOutOfTheRun(t *testing.T) {
	scenarioDir, older, _ := newScenarioWithRuns(t)
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(older.Dir, "out")); err != nil {
		t.Fatal(err)
	}
	if rc, err := OpenFile(t.Context(), scenarioDir, older.ID, "out/secret"); !errors.Is(err, ErrFileNotFound) {
		if rc != nil {
			_ = rc.Close()
		}
		t.Fatalf("OpenFile through an escaping link = %v, want ErrFileNotFound", err)
	}
}
