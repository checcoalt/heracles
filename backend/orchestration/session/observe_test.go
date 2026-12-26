package session

import (
	"archive/tar"
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"heracles/backend/orchestration/observer"
	"heracles/backend/schema"
)

// tarOf is a tar stream holding one file, name, with content.
func tarOf(t *testing.T, name, content string) []byte {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: int64(len(content)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write([]byte(content)); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// TestObservedSessionRecordsIntoItsRun runs a session built by New into an
// observer run, and checks the run holds what the session observed: the
// copied and compiled files, the container logs, the signal samples and the
// files copied out at teardown.
func TestObservedSessionRecordsIntoItsRun(t *testing.T) {
	dir := t.TempDir()
	sc := simulatedScenario(t, dir)
	if err := os.WriteFile(filepath.Join(dir, "src", "seed.txt"), []byte("seed"), 0o600); err != nil {
		t.Fatal(err)
	}
	sc.Nodes[1].Controller.Outputs = []string{"s"}
	sc.Nodes[0].Binds = []schema.Bind{{Source: "seed.txt", Path: "/data/seed.txt", Mode: schema.BindCopy}}
	run := openTestRun(t, dir)
	s := recordedSession(sc, dir, &recordingDeployer{copied: tarOf(t, "seed.txt", "evidence")}, run)
	s.cfg.SignalSampleInterval = 5 * time.Millisecond
	s.cfg.SignalStartMargin, s.cfg.SignalStartTimeout = time.Millisecond, 20*time.Millisecond
	evs, _ := follow(t, s)

	stop := runSession(t, s)
	<-s.Up()
	waitEvent(t, evs, "simulated nodes not ready")
	time.Sleep(30 * time.Millisecond)
	if err := stop(); err != nil {
		t.Fatalf("Run: %v", err)
	}

	files, err := observer.ListFiles(t.Context(), dir, run.ID)
	if err != nil {
		t.Fatalf("ListFiles: %v", err)
	}
	for _, prefix := range []string{"seeds/n/data/seed.txt", "specs/", "logs/n/", "signals", "files/n/data/seed.txt"} {
		found := false
		for _, f := range files {
			found = found || strings.HasPrefix(f.Path, prefix)
		}
		if !found {
			t.Errorf("run has no %s* among %v", prefix, files)
		}
	}
}

// TestCollectFilesNotesWhatCannotBeCopied checks a path the observer cannot
// copy out is a warning and a note in the run, never a teardown error.
func TestCollectFilesNotesWhatCannotBeCopied(t *testing.T) {
	dir := t.TempDir()
	s, mgr := deployedSession(t, &recordingDeployer{}, &recordingLinker{})
	s.run = openTestRun(t, dir)
	s.cfg.Scenario.Nodes[0].Binds = []schema.Bind{{Source: "seed.txt", Path: "/data/seed.txt", Mode: schema.BindCopy}}
	evs, _ := follow(t, s)

	s.collectEvidence(t.Context(), mgr)
	waitEvent(t, evs, "observer: plc1:/data/seed.txt not copied")
	if notes := runNotes(t, dir, s.run); len(notes) != 1 || !strings.Contains(notes[0], "plc1:/data/seed.txt not copied") {
		t.Fatalf("notes = %v, want the copy failure", notes)
	}
}

// TestObservedPaths checks the paths copied out of a node: its copied files,
// not its mounts, and, for an actor, the workspace when one is configured.
func TestObservedPaths(t *testing.T) {
	files := []schema.Bind{{Path: "/a", Mode: schema.BindCopy}, {Path: "/ro", Mode: schema.BindReadOnly}, {Source: "/srv", Path: "/rw", Mode: schema.BindReadWrite}, {Path: "/b", Mode: schema.BindCopy}}
	copying := schema.Node{Binds: files}
	actor := schema.Node{Actor: true, Binds: files[:1]}
	cases := []struct {
		name      string
		node      schema.Node
		workspace string
		want      []string
	}{
		{"copied files", copying, "/workspace", []string{"/a", "/b"}},
		{"actor with a workspace", actor, "/workspace", []string{"/a", "/workspace"}},
		{"actor without a workspace", actor, "", []string{"/a"}},
		{"nothing to copy", schema.Node{}, "/workspace", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := observedPaths(tc.node, tc.workspace)
			if strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Fatalf("observedPaths = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestEmitPublishesAtItsLevel checks Emit logs a message at the level it is given,
// through the session's logger, which publishes it.
func TestEmitPublishesAtItsLevel(t *testing.T) {
	s := newTestSession(&schema.Scenario{}, t.TempDir(), &recordingDeployer{}, &recordingLinker{})
	evs, _ := follow(t, s)
	for _, level := range []slog.Level{slog.LevelInfo, slog.LevelWarn, slog.LevelError} {
		s.Emit(level, "msg")
		if e := waitEvent(t, evs, "msg"); e.Level != level {
			t.Fatalf("event = %+v, want %v", e, level)
		}
	}
}
