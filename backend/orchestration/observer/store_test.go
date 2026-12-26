package observer

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// newScenarioWithRuns opens two runs a minute apart in a fresh scenario
// directory, the older closed with reason destroy and two files, and returns
// the directory and both runs.
func newScenarioWithRuns(t *testing.T) (string, *Run, *Run) {
	t.Helper()
	scenarioDir := t.TempDir()
	older, err := Open(t.Context(), scenarioDir, "plant", nil, at, testChunk)
	if err != nil {
		t.Fatal(err)
	}
	if err := older.Note(t.Context(), "agent:/w not copied"); err != nil {
		t.Fatal(err)
	}
	w := older.newChunkWriter("logs/plc", "plc", ".log", nil, func(m string) { t.Fatal(m) })
	w.write([]byte("line\n"))
	w.close()
	if err := older.Close(t.Context(), CloseDestroy, at.Add(30*time.Second)); err != nil {
		t.Fatal(err)
	}
	newer, err := Open(t.Context(), scenarioDir, "plant", nil, at.Add(time.Minute), testChunk)
	if err != nil {
		t.Fatal(err)
	}
	return scenarioDir, older, newer
}

// TestListRuns checks runs come back with their metadata and
// size, and stray entries under observed/ are not runs.
func TestListRuns(t *testing.T) {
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
	if len(runs) != 2 || runs[0].ID != older.ID || runs[1].ID != newer.ID {
		t.Fatalf("runs = %+v", runs)
	}
	got := runs[0]
	if got.Scenario != "plant" || got.FormatVersion != FormatVersion || got.Closed == nil || got.Closed.Reason != CloseDestroy ||
		!got.Closed.At.Equal(at.Add(30*time.Second)) || !reflect.DeepEqual(got.Notes, []string{"agent:/w not copied"}) || got.SizeBytes <= int64(len("line\n")) {
		t.Fatalf("older run = %+v", got)
	}
	if runs[1].Closed != nil {
		t.Fatalf("open run reports a closing: %+v", runs[1])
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

	rc, err := OpenFile(t.Context(), scenarioDir, older.ID, "logs/plc/plc-000001.log", 0)
	if err != nil {
		t.Fatalf("OpenFile: %v", err)
	}
	data, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(data) != "line\n" {
		t.Fatalf("content = %q", data)
	}
	for _, rel := range []string{"link", "logs", "", ".", "../../../etc/passwd", "missing", "../" + older.ID + "/run.json", "../run.json", "/run.json", "run.json/", "run.json/x"} {
		if _, err := OpenFile(t.Context(), scenarioDir, older.ID, rel, 0); !errors.Is(err, ErrFileNotFound) {
			t.Errorf("OpenFile(t.Context(), %q) = %v, want ErrFileNotFound", rel, err)
		}
	}
	if _, err := ListFiles(t.Context(), scenarioDir, "missing"); !errors.Is(err, ErrRunNotFound) {
		t.Fatalf("ListFiles(t.Context(), missing) = %v", err)
	}
	if _, err := OpenFile(t.Context(), scenarioDir, "missing", "run.json", 0); !errors.Is(err, ErrRunNotFound) {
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
	if rc, err := OpenFile(t.Context(), scenarioDir, older.ID, "out/secret", 0); err == nil {
		_ = rc.Close()
		t.Fatal("OpenFile followed a link out of the run")
	}
}

// TestAClosedRunIsNotMeasured checks the size of a closed run is the one its files had
// at the close, run.json included, and that of an open one what they have now.
func TestAClosedRunIsNotMeasured(t *testing.T) {
	scenarioDir, older, newer := newScenarioWithRuns(t)
	runJSON, err := os.Stat(filepath.Join(older.Dir, runFile))
	if err != nil {
		t.Fatal(err)
	}
	want := runJSON.Size() + int64(len("line\n"))
	for _, r := range []*Run{older, newer} {
		if err := os.WriteFile(filepath.Join(r.Dir, "later"), make([]byte, 1000), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := ReadRun(t.Context(), scenarioDir, older.ID); err != nil || got.SizeBytes != want {
		t.Errorf("size of the closed run = %d, %v; want the %d of its close", got.SizeBytes, err, want)
	}
	if got, err := ReadRun(t.Context(), scenarioDir, newer.ID); err != nil || got.SizeBytes <= 1000 {
		t.Errorf("size of the open run = %d, %v; want its files as they are", got.SizeBytes, err)
	}
}

// TestAnUnreadableRunIsListed checks a run.json that does not parse, or cannot be
// opened, leaves its run listed with the reason and the start its id tells, and keeps no
// other run out.
func TestAnUnreadableRunIsListed(t *testing.T) {
	scenarioDir, older, newer := newScenarioWithRuns(t)
	if err := os.WriteFile(filepath.Join(older.Dir, runFile), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(newer.Dir, runFile)); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(newer.Dir, runFile), 0o750); err != nil {
		t.Fatal(err)
	}
	runs, err := ListRuns(t.Context(), scenarioDir)
	if err != nil || len(runs) != 2 {
		t.Fatalf("ListRuns = %+v, %v; want both runs", runs, err)
	}
	for i, reason := range []string{"unexpected end of JSON", "is a directory"} {
		if !strings.Contains(runs[i].LoadError, reason) || !runs[i].Started.Equal(at.Add(time.Duration(i)*time.Minute)) {
			t.Errorf("run %d = %+v, want the reason %q and its start", i, runs[i], reason)
		}
	}
	if runs[0].SizeBytes != int64(len("{")+len("line\n")) {
		t.Errorf("size = %d, want the files measured", runs[0].SizeBytes)
	}
}

// TestARunThatCannotBeMeasuredIsListed checks a directory of the run that cannot be read
// is noted, and hides neither its run nor the others.
func TestARunThatCannotBeMeasuredIsListed(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads an unreadable directory")
	}
	scenarioDir, _, newer := newScenarioWithRuns(t)
	locked := filepath.Join(newer.Dir, "pcap")
	if err := os.Mkdir(locked, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })
	runs, err := ListRuns(t.Context(), scenarioDir)
	if err != nil || len(runs) != 2 || len(runs[1].Notes) != 1 || !strings.Contains(runs[1].Notes[0], "size of the run is not known") {
		t.Fatalf("ListRuns = %+v, %v; want both runs, the locked one noted", runs, err)
	}
}

// TestListRunsStopsWithItsClient checks a listing whose client left ends.
func TestListRunsStopsWithItsClient(t *testing.T) {
	scenarioDir, _, _ := newScenarioWithRuns(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := ListRuns(ctx, scenarioDir); !errors.Is(err, context.Canceled) {
		t.Fatalf("ListRuns = %v, want context.Canceled", err)
	}
}

// TestOpenFileFromAnOffset checks a file is read from any byte on, and from its end or
// past it gives nothing.
func TestOpenFileFromAnOffset(t *testing.T) {
	scenarioDir, older, _ := newScenarioWithRuns(t)
	for offset, want := range map[int64]string{0: "line\n", 2: "ne\n", 5: "", 99: ""} {
		rc, err := OpenFile(t.Context(), scenarioDir, older.ID, "logs/plc/plc-000001.log", offset)
		if err != nil {
			t.Fatalf("OpenFile from %d: %v", offset, err)
		}
		if got, err := io.ReadAll(rc); err != nil || string(got) != want {
			t.Errorf("content from %d = %q, %v; want %q", offset, got, err, want)
		}
		_ = rc.Close()
	}
}

// TestAnErrorIsNotARunNotFound checks a run or a file that is there but cannot be opened
// is told with its cause.
func TestAnErrorIsNotARunNotFound(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root opens any file")
	}
	scenarioDir, older, _ := newScenarioWithRuns(t)
	if err := os.Chmod(filepath.Join(older.Dir, runFile), 0o000); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenFile(t.Context(), scenarioDir, older.ID, runFile, 0); !errors.Is(err, os.ErrPermission) {
		t.Errorf("OpenFile of an unreadable file = %v, want the permission error", err)
	}
	observed := filepath.Join(scenarioDir, DirName)
	if err := os.Chmod(observed, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(observed, 0o700) })
	if _, err := ListFiles(t.Context(), scenarioDir, older.ID); !errors.Is(err, os.ErrPermission) {
		t.Errorf("ListFiles under an unreadable directory = %v, want the permission error", err)
	}
}

// TestAFailedOpenLeavesNoRun checks a run whose run.json cannot be written leaves no
// directory behind.
func TestAFailedOpenLeavesNoRun(t *testing.T) {
	if !alone(t) {
		return
	}
	scenarioDir := t.TempDir()
	lift := limitFileSize(t, 1)
	_, err := Open(t.Context(), scenarioDir, "plant", nil, at, testChunk)
	lift()
	if err == nil {
		t.Fatal("Open succeeded on a full disk")
	}
	if entries, err := os.ReadDir(filepath.Join(scenarioDir, DirName)); err != nil || len(entries) != 0 {
		t.Fatalf("observed/ after a failed Open = %v, %v; want it empty", entries, err)
	}
}

// TestAClosingWithoutASizeIsMeasured checks a closed run whose closing says no size for
// its files is measured, never shown as empty.
func TestAClosingWithoutASizeIsMeasured(t *testing.T) {
	scenarioDir, older, _ := newScenarioWithRuns(t)
	rec := mustReadRecord(t, older.Dir)
	rec.Closed.FilesBytes = 0
	data, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(older.Dir, runFile), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := ReadRun(t.Context(), scenarioDir, older.ID); err != nil || got.SizeBytes != int64(len(data)+len("line\n")) {
		t.Fatalf("size = %d, %v; want the files measured", got.SizeBytes, err)
	}
}

// TestReadRunFilesSumsWhatItLists checks a run read with its files has the size of
// exactly those.
func TestReadRunFilesSumsWhatItLists(t *testing.T) {
	scenarioDir, _, newer := newScenarioWithRuns(t)
	info, files, err := ReadRunFiles(t.Context(), scenarioDir, newer.ID)
	if err != nil || info.ID != newer.ID || len(files) != 1 || info.SizeBytes != files[0].SizeBytes {
		t.Fatalf("ReadRunFiles = %+v, %v, %v", info, files, err)
	}
	if _, _, err := ReadRunFiles(t.Context(), scenarioDir, "missing"); !errors.Is(err, ErrRunNotFound) {
		t.Fatalf("missing run = %v, want ErrRunNotFound", err)
	}
}
