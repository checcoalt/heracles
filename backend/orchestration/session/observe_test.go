package session

import (
	"archive/tar"
	"bytes"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"heracles/backend/orchestration/events"
	"heracles/backend/orchestration/observer"
	"heracles/backend/schema"
)

// closeCounter counts its Close calls.
type closeCounter struct{ n atomic.Int32 }

// Close counts one call.
func (c *closeCounter) Close() error {
	c.n.Add(1)
	return nil
}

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
// seeded and compiled files, the container logs, the signal samples and the
// files copied out at teardown; the deploy log is closed once.
func TestObservedSessionRecordsIntoItsRun(t *testing.T) {
	dir := t.TempDir()
	sc := simulatedScenario(t, dir)
	if err := os.WriteFile(filepath.Join(dir, "src", "seed.txt"), []byte("seed"), 0o600); err != nil {
		t.Fatal(err)
	}
	sc.Nodes[0].SeedFiles = []schema.SeedFile{{Src: "seed.txt", Dst: "/data/seed.txt"}}
	run := openTestRun(t, dir)
	bus := events.NewEventBus[events.Event](256)
	logger := events.NewEventLogger(slog.New(slog.NewTextHandler(io.Discard, nil)), func(e events.Event) { //nolint:sloglint // the event logger publishes only enabled records, so the base must be enabled
		e.Scenario = "demo"
		bus.Publish(e)
	})
	deployLog := &closeCounter{}
	s := New(Config{
		ID: "demo", Scenario: sc, Dir: dir, SrcDir: filepath.Join(dir, "src"),
		Deployer: &recordingDeployer{copied: tarOf(t, "seed.txt", "evidence")}, Linker: &recordingLinker{},
		WifiMgr: noWifi(), HardwareMgr: noHardware(), Bus: bus, Deployment: testDeployment(), VMDir: "vm",
		ReadyTimeout: time.Second, ReadyInterval: 10 * time.Millisecond,
		Run: run, Capturer: &openerLog{}, SignalSampleInterval: 5 * time.Millisecond, MediaQueueRecords: 16,
		EvidenceTimeout: time.Second, SignalMaxConns: 64,
		SignalStartMargin: time.Millisecond, SignalStartTimeout: 20 * time.Millisecond,
		Logging: LoggingConfig{Logger: logger, DeployLogFile: deployLog},
	})
	evs, _ := s.Events()

	stop := runSession(t, s)
	<-s.StartupDone()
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
	if got := deployLog.n.Load(); got != 1 {
		t.Fatalf("deploy log closed %d times, want once", got)
	}
}

// TestCollectFilesNotesWhatCannotBeCopied checks a path the observer cannot
// copy out is a warning and a note in the run, never a teardown error.
func TestCollectFilesNotesWhatCannotBeCopied(t *testing.T) {
	dir := t.TempDir()
	s, mgr := deployedSession(t, &recordingDeployer{}, &recordingLinker{})
	s.run = openTestRun(t, dir)
	s.sc.Nodes[0].SeedFiles = []schema.SeedFile{{Src: "seed.txt", Dst: "/data/seed.txt"}}
	evs, _ := s.Events()

	s.collectFiles(t.Context(), mgr)
	waitEvent(t, evs, "observer: plc1:/data/seed.txt not copied")
	if notes := runNotes(t, dir, s.run); len(notes) != 1 || !strings.Contains(notes[0], "plc1:/data/seed.txt not copied") {
		t.Fatalf("notes = %v, want the copy failure", notes)
	}
}

// TestObservedPaths checks the paths copied out of a node: its seed files'
// destinations and, for an actor, the workspace when one is configured.
func TestObservedPaths(t *testing.T) {
	seeded := schema.Node{SeedFiles: []schema.SeedFile{{Dst: "/a"}, {Dst: "/b"}}}
	actor := schema.Node{Actor: true, SeedFiles: []schema.SeedFile{{Dst: "/a"}}}
	cases := []struct {
		name      string
		node      schema.Node
		workspace string
		want      []string
	}{
		{"seed files", seeded, "/workspace", []string{"/a", "/b"}},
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

// TestEmitPublishesAtTheKindsLevel checks Emit logs each kind at its own
// level through the session's logger, which publishes it, and publishes
// straight to the bus without a logger.
func TestEmitPublishesAtTheKindsLevel(t *testing.T) {
	kinds := []events.EventKind{events.EventInfo, events.EventWarning, events.EventError}
	for _, withLogger := range []bool{true, false} {
		bus := events.NewEventBus[events.Event](8)
		s := &Session{id: "demo", bus: bus}
		if withLogger {
			s.logger = events.NewEventLogger(slog.New(slog.NewTextHandler(io.Discard, nil)), func(e events.Event) { //nolint:sloglint // the event logger publishes only enabled records, so the base must be enabled
				e.Scenario = "demo"
				bus.Publish(e)
			})
		}
		evs, _ := s.Events()
		for _, kind := range kinds {
			s.Emit(kind, "msg")
			if e := waitEvent(t, evs, "msg"); e.Kind != kind {
				t.Fatalf("logger %v: event = %+v, want %v", withLogger, e, kind)
			}
		}
	}
}
