package storage

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// testWatchBuffer is the Events channel depth every test uses.
const testWatchBuffer = 16

// waitForTypeChange waits until tw delivers an event matching wantTypeID and
// wantScenarioID, failing after a deadline, and returns every event seen.
func waitForTypeChange(t *testing.T, tw *TypeWatcher, wantTypeID, wantScenarioID string) []TypeChangedEvent {
	t.Helper()
	deadline := time.After(5 * time.Second)
	var seen []TypeChangedEvent
	for {
		select {
		case ev := <-tw.Events():
			seen = append(seen, ev)
			if ev.TypeID == wantTypeID && ev.ScenarioID == wantScenarioID {
				return seen
			}
		case <-deadline:
			t.Fatalf("timed out waiting for a TypeChangedEvent{TypeID: %q, ScenarioID: %q}", wantTypeID, wantScenarioID)
		}
	}
}

// waitForWatch blocks until tw has a watch on dir, or fails after a deadline.
func waitForWatch(t *testing.T, tw *TypeWatcher, dir string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !slices.Contains(tw.w.WatchList(), dir) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for a watch on %s (watching %v)", dir, tw.w.WatchList())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// drainTypeChanges returns, in order, every event tw delivers within window.
func drainTypeChanges(tw *TypeWatcher, window time.Duration) []TypeChangedEvent {
	var got []TypeChangedEvent
	deadline := time.After(window)
	for {
		select {
		case ev := <-tw.Events():
			got = append(got, ev)
		case <-deadline:
			return got
		}
	}
}

// writeAtomic writes data to path through a temp file and a rename.
func writeAtomic(t *testing.T, path, content string) {
	t.Helper()
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(content), 0o600); err != nil {
		t.Fatalf("write temp file: %v", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		t.Fatalf("rename into place: %v", err)
	}
}

// TestTypeWatcherDetectsSharedLibraryChange checks a write into nodeTypesDir
// publishes an event with an empty ScenarioID.
func TestTypeWatcherDetectsSharedLibraryChange(t *testing.T) {
	nodeTypesDir := t.TempDir()
	scenariosDir := t.TempDir()
	tw, err := NewTypeWatcher(nodeTypesDir, t.TempDir(), scenariosDir, testWatchBuffer, nil)
	if err != nil {
		t.Fatalf("NewTypeWatcher: %v", err)
	}
	defer func() { _ = tw.Close() }()

	if err := os.WriteFile(filepath.Join(nodeTypesDir, "linux.yaml"), []byte("runtime: image\n"), 0o600); err != nil {
		t.Fatalf("write type file: %v", err)
	}
	waitForTypeChange(t, tw, "linux", "")
}

// TestTypeWatcherKeepsAnEventWithoutABuffer checks a watcher asked for no
// buffer still holds one event for a reader that is not waiting yet, so a
// change made right after a subscription is never lost.
func TestTypeWatcherKeepsAnEventWithoutABuffer(t *testing.T) {
	nodeTypesDir := t.TempDir()
	tw, err := NewTypeWatcher(nodeTypesDir, t.TempDir(), t.TempDir(), 0, nil)
	if err != nil {
		t.Fatalf("NewTypeWatcher: %v", err)
	}
	defer func() { _ = tw.Close() }()

	if err := os.WriteFile(filepath.Join(nodeTypesDir, "linux.yaml"), []byte("runtime: image\n"), 0o600); err != nil {
		t.Fatalf("write type file: %v", err)
	}
	// Leave the watcher time to publish before anyone reads.
	time.Sleep(200 * time.Millisecond)
	waitForTypeChange(t, tw, "linux", "")
}

// TestTypeWatcherDetectsRenameIntoPlace checks a temp-file-then-rename write
// publishes an event for the destination path.
func TestTypeWatcherDetectsRenameIntoPlace(t *testing.T) {
	nodeTypesDir := t.TempDir()
	scenariosDir := t.TempDir()
	tw, err := NewTypeWatcher(nodeTypesDir, t.TempDir(), scenariosDir, testWatchBuffer, nil)
	if err != nil {
		t.Fatalf("NewTypeWatcher: %v", err)
	}
	defer func() { _ = tw.Close() }()

	writeAtomic(t, filepath.Join(nodeTypesDir, "router.yaml"), "network_device:\n  router: true\n")
	waitForTypeChange(t, tw, "router", "")
}

// TestTypeWatcherDetectsScenarioLocalOverride checks a change under a
// scenario's src/nodes/ publishes an event tagged with that scenario's id.
func TestTypeWatcherDetectsScenarioLocalOverride(t *testing.T) {
	scenariosDir := t.TempDir()
	localNodes := filepath.Join(scenariosDir, "demo", "src", "nodes")
	if err := os.MkdirAll(localNodes, 0o750); err != nil {
		t.Fatalf("mkdir local nodes dir: %v", err)
	}

	tw, err := NewTypeWatcher(t.TempDir(), t.TempDir(), scenariosDir, testWatchBuffer, nil)
	if err != nil {
		t.Fatalf("NewTypeWatcher: %v", err)
	}
	defer func() { _ = tw.Close() }()

	if err := os.WriteFile(filepath.Join(localNodes, "linux.yaml"), []byte("runtime: image\nimage: alpine:3.20\n"), 0o600); err != nil {
		t.Fatalf("write local override: %v", err)
	}
	waitForTypeChange(t, tw, "linux", "demo")
}

// TestTypeWatcherFollowsANewScenarioIntoExistence checks the watcher follows
// a scenario created after it started and reports its first local type.
func TestTypeWatcherFollowsANewScenarioIntoExistence(t *testing.T) {
	scenariosDir := t.TempDir()
	tw, err := NewTypeWatcher(t.TempDir(), t.TempDir(), scenariosDir, testWatchBuffer, nil)
	if err != nil {
		t.Fatalf("NewTypeWatcher: %v", err)
	}
	defer func() { _ = tw.Close() }()

	localNodes := filepath.Join(scenariosDir, "fresh", "src", "nodes")
	if err := os.MkdirAll(localNodes, 0o750); err != nil {
		t.Fatalf("mkdir local nodes dir after watcher start: %v", err)
	}
	// Wait for the watch on src/nodes so the write below is seen by the watch,
	// not by follow's scan.
	waitForWatch(t, tw, localNodes)
	if err := os.WriteFile(filepath.Join(localNodes, "router.yaml"), []byte("network_device:\n  router: true\n"), 0o600); err != nil {
		t.Fatalf("write local override: %v", err)
	}
	waitForTypeChange(t, tw, "router", "fresh")
}

// TestTypeWatcherPublishesTypesMaterializedBeforeItsWatchCaughtUp checks a
// type file written together with its directories is still reported.
func TestTypeWatcherPublishesTypesMaterializedBeforeItsWatchCaughtUp(t *testing.T) {
	scenariosDir := t.TempDir()
	tw, err := NewTypeWatcher(t.TempDir(), t.TempDir(), scenariosDir, testWatchBuffer, nil)
	if err != nil {
		t.Fatalf("NewTypeWatcher: %v", err)
	}
	defer func() { _ = tw.Close() }()

	localNodes := filepath.Join(scenariosDir, "imported", "src", "nodes")
	if err := os.MkdirAll(localNodes, 0o750); err != nil {
		t.Fatalf("mkdir local nodes dir after watcher start: %v", err)
	}
	if err := os.WriteFile(filepath.Join(localNodes, "plc.yaml"), []byte("runtime: image\nimage: alpine:3.20\n"), 0o600); err != nil {
		t.Fatalf("write imported type: %v", err)
	}
	waitForTypeChange(t, tw, "plc", "imported")
}

// TestTypeWatcherIgnoresNonYAMLFiles checks a non-.yaml file publishes nothing.
func TestTypeWatcherIgnoresNonYAMLFiles(t *testing.T) {
	nodeTypesDir := t.TempDir()
	tw, err := NewTypeWatcher(nodeTypesDir, t.TempDir(), t.TempDir(), testWatchBuffer, nil)
	if err != nil {
		t.Fatalf("NewTypeWatcher: %v", err)
	}
	defer func() { _ = tw.Close() }()

	if err := os.WriteFile(filepath.Join(nodeTypesDir, "README.md"), []byte("not a type"), 0o600); err != nil {
		t.Fatalf("write non-yaml file: %v", err)
	}
	// Write a real type file after it and expect only that one.
	if err := os.WriteFile(filepath.Join(nodeTypesDir, "linux.yaml"), []byte("runtime: image\n"), 0o600); err != nil {
		t.Fatalf("write type file: %v", err)
	}
	waitForTypeChange(t, tw, "linux", "")
}

// TestTypeWatcherIgnoresScenarioDescriptor checks saving src/scenario.yaml is
// not reported as a node-type change.
func TestTypeWatcherIgnoresScenarioDescriptor(t *testing.T) {
	scenariosDir := t.TempDir()
	nodesDir := filepath.Join(scenariosDir, "demo", "src", "nodes")
	if err := os.MkdirAll(nodesDir, 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	tw, err := NewTypeWatcher(t.TempDir(), t.TempDir(), scenariosDir, testWatchBuffer, nil)
	if err != nil {
		t.Fatalf("NewTypeWatcher: %v", err)
	}
	defer func() { _ = tw.Close() }()

	writeAtomic(t, filepath.Join(scenariosDir, "demo", "src", "scenario.yaml"), "id: demo\n")
	// A real local type written afterwards must be the first event delivered.
	writeAtomic(t, filepath.Join(nodesDir, "box.yaml"), "runtime: image\n")
	select {
	case ev := <-tw.Events():
		if ev.TypeID != "box" || ev.ScenarioID != "demo" {
			t.Fatalf("first event = %+v, want the box type in demo (scenario.yaml must be ignored)", ev)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for the box type change")
	}
}

// TestTypeWatcherFollowPublishesOnlyNodeTypesAlreadyThere calls follow
// directly on a populated src/nodes/ and checks only its type files are
// published, and that a missing directory publishes nothing.
func TestTypeWatcherFollowPublishesOnlyNodeTypesAlreadyThere(t *testing.T) {
	scenariosDir := t.TempDir()
	scenarioDir := filepath.Join(scenariosDir, "imported")
	localNodes := filepath.Join(scenarioDir, "src", "nodes")
	mustMkdir(t, localNodes)
	writeFile(t, filepath.Join(localNodes, "plc.yaml"), "runtime: image\nimage: alpine:3.20\n")
	writeFile(t, filepath.Join(localNodes, "README.md"), "not a type\n")
	writeFile(t, filepath.Join(localNodes, "plc.yaml.tmp"), "half-written\n")
	writeFile(t, filepath.Join(scenarioDir, "src", "scenario.yaml"), "id: imported\n")

	// Everything exists before the watcher starts, so only follow publishes.
	tw, err := NewTypeWatcher(t.TempDir(), t.TempDir(), scenariosDir, testWatchBuffer, nil)
	if err != nil {
		t.Fatalf("NewTypeWatcher: %v", err)
	}
	defer func() { _ = tw.Close() }()

	tw.follow(scenarioDir)
	want := []TypeChangedEvent{{TypeID: "plc", ScenarioID: "imported"}}
	if got := drainTypeChanges(tw, 200*time.Millisecond); !reflect.DeepEqual(got, want) {
		t.Fatalf("follow(%s) published %+v, want %+v", scenarioDir, got, want)
	}

	tw.follow(filepath.Join(scenariosDir, "never"))
	if got := drainTypeChanges(tw, 100*time.Millisecond); len(got) != 0 {
		t.Fatalf("follow of a missing directory published %+v, want nothing", got)
	}
}

// TestTypeWatcherFollowsACategoryRenamedIntoTheLibrary checks a category
// renamed into nodeTypesDir has its type files published for the library.
func TestTypeWatcherFollowsACategoryRenamedIntoTheLibrary(t *testing.T) {
	nodeTypesDir := t.TempDir()
	tw, err := NewTypeWatcher(nodeTypesDir, t.TempDir(), t.TempDir(), testWatchBuffer, nil)
	if err != nil {
		t.Fatalf("NewTypeWatcher: %v", err)
	}
	defer func() { _ = tw.Close() }()

	staging := filepath.Join(t.TempDir(), "ot")
	mustMkdir(t, staging)
	writeFile(t, filepath.Join(staging, "plc.yaml"), "runtime: image\nimage: alpine:3.20\n")
	if err := os.Rename(staging, filepath.Join(nodeTypesDir, "ot")); err != nil {
		t.Fatalf("rename category into the library: %v", err)
	}
	waitForTypeChange(t, tw, "plc", "")
}

// TestTypeWatcherObservesImportAndMaterializeTypes checks a real Import and
// MaterializeTypes each reach the watcher as a change to the right scenario,
// with no event under the import's staging name.
func TestTypeWatcherObservesImportAndMaterializeTypes(t *testing.T) {
	root := t.TempDir()
	shared := t.TempDir()
	srcDir := filepath.Join(root, "demo", "src")
	mustMkdir(t, srcDir)
	writeFile(t, filepath.Join(shared, "box.yaml"), "runtime: image\nimage: {ref: shared:latest}\n")
	writeFile(t, filepath.Join(srcDir, "scenario.yaml"), "id: demo\nnodes:\n  - {name: n, type: box}\n")
	repo := NewRepository(root, shared, t.TempDir())

	tw, err := NewTypeWatcher(shared, t.TempDir(), root, testWatchBuffer, nil)
	if err != nil {
		t.Fatalf("NewTypeWatcher: %v", err)
	}
	defer func() { _ = tw.Close() }()

	rc, err := exportForTest(repo, "demo")
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	var archive bytes.Buffer
	if _, err := io.Copy(&archive, rc); err != nil {
		t.Fatalf("drain: %v", err)
	}
	_ = rc.Close()
	if err := repo.Import(t.Context(), "copy", &archive, testMaxBytes, testMaxEntries); err != nil {
		t.Fatalf("Import: %v", err)
	}
	seen := waitForTypeChange(t, tw, "box", "copy")

	if _, err := repo.MaterializeTypes(t.Context(), "demo"); err != nil {
		t.Fatalf("MaterializeTypes: %v", err)
	}
	seen = append(seen, waitForTypeChange(t, tw, "box", "demo")...)

	for _, ev := range seen {
		if strings.HasPrefix(ev.ScenarioID, ".import-") {
			t.Errorf("the import's staging directory leaked an event: %+v", ev)
		}
	}
}

// TestTypeWatcherSkipsGeneratedDirectories checks a scenario's var/ and
// dist/ trees are never watched, however deep they grow.
func TestTypeWatcherSkipsGeneratedDirectories(t *testing.T) {
	scenariosDir := t.TempDir()
	tw, err := NewTypeWatcher(t.TempDir(), t.TempDir(), scenariosDir, testWatchBuffer, nil)
	if err != nil {
		t.Fatalf("NewTypeWatcher: %v", err)
	}
	defer func() { _ = tw.Close() }()

	localNodes := filepath.Join(scenariosDir, "fresh", "src", "nodes")
	if err := os.MkdirAll(localNodes, 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	waitForWatch(t, tw, localNodes)
	generated := filepath.Join(scenariosDir, "fresh", "var", "runs", "r1")
	if err := os.MkdirAll(generated, 0o750); err != nil {
		t.Fatalf("mkdir var: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(scenariosDir, "fresh", "dist"), 0o750); err != nil {
		t.Fatalf("mkdir dist: %v", err)
	}
	drainTypeChanges(tw, 200*time.Millisecond)
	for _, w := range tw.w.WatchList() {
		if strings.Contains(w, string(filepath.Separator)+"var") || strings.HasSuffix(w, "dist") {
			t.Fatalf("watching generated directory %q", w)
		}
	}
}
