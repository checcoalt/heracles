package management

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"heracles/backend/config"
	"heracles/backend/domain/scenario/storage"
	"heracles/backend/domain/tutorial"
	"heracles/backend/orchestration/sources"
	"heracles/backend/schema"
)

// dummyRunningChecker is a RunningChecker with nothing running.
type dummyRunningChecker struct{}

// IsRunning reports no scenario as running.
func (dummyRunningChecker) IsRunning(_ string) bool { return false }

// staticRunningChecker is a RunningChecker over a fixed running set.
type staticRunningChecker struct{ running map[string]bool }

// IsRunning reports whether id is in the running set.
func (s staticRunningChecker) IsRunning(id string) bool { return s.running[id] }

// writeScenario writes yaml as scenario demo's descriptor under root.
func writeScenario(t *testing.T, root, yaml string) {
	const id = "demo"
	t.Helper()
	dir := filepath.Join(root, id, "src")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "scenario.yaml"), []byte(yaml), 0o600); err != nil {
		t.Fatalf("write scenario.yaml: %v", err)
	}
}

// testMgmtConfig returns a configuration over the given roots with small
// management limits.
func testMgmtConfig(scenariosDir, nodeTypesDir, customNodeTypesDir string) *config.AppConfig {
	return &config.AppConfig{
		Paths: config.Paths{
			ScenariosDir:       scenariosDir,
			NodeTypesDir:       nodeTypesDir,
			CustomNodeTypesDir: customNodeTypesDir,
		},
		Management: config.Management{ImportMaxBytes: 1 << 20, ExportChunkBytes: 4096, MaxFileBytes: 1 << 20, NodeCodeMaxBytes: 1 << 20},
		VCS:        config.VCS{SubtreeMaxFiles: 1000},
	}
}

// newTestMgmt builds a Library whose scenarios and shared node types live
// under the given roots, with no scenario ever reported as running.
func newTestMgmt(t *testing.T, scenariosDir, nodeTypesDir, customNodeTypesDir string) *Library {
	t.Helper()
	return newLibrary(t, testMgmtConfig(scenariosDir, nodeTypesDir, customNodeTypesDir), dummyRunningChecker{})
}

// newLibrary builds a Library over cfg and running with its own source
// coordinator and the shipped protocols, giving cfg a scenarios root and a node
// type catalog when it has none.
func newLibrary(t *testing.T, cfg *config.AppConfig, running RunningChecker) *Library {
	t.Helper()
	if cfg.Paths.ScenariosDir == "" {
		cfg.Paths.ScenariosDir = t.TempDir()
	}
	if cfg.Paths.NodeTypesDir == "" {
		cfg.Paths.NodeTypesDir = t.TempDir()
	}
	protocols, err := storage.ReadProtocols(t.Context(), filepath.Join("..", "..", "..", "protocols"))
	if err != nil {
		t.Fatalf("ReadProtocols: %v", err)
	}
	repo := storage.NewRepository(cfg.Paths.ScenariosDir, cfg.Paths.NodeTypesDir, cfg.Paths.CustomNodeTypesDir, protocols)
	coord, err := sources.New(t.Context(), repo, nil, slog.New(slog.DiscardHandler), time.Hour)
	if err != nil {
		t.Fatalf("sources.New: %v", err)
	}
	lib, err := NewLibrary(cfg, slog.New(slog.DiscardHandler), running, coord, &recordingGuard{}, &fakeCompiler{}, &tutorial.Catalog{}, fakeDisk{free: testFreeBytes}, fakeKVM(true))
	if err != nil {
		t.Fatalf("NewLibrary: %v", err)
	}
	return lib
}

// testFreeBytes is the free space the test libraries' disk probe reports.
const testFreeBytes = 4096

// fakeDisk is a DiskProbe answering every path with free and err.
type fakeDisk struct {
	free uint64
	err  error
}

// DiskUsage answers free and err, on a filesystem of twice that size.
func (f fakeDisk) DiskUsage(context.Context, string) (total, free uint64, err error) {
	return 2 * f.free, f.free, f.err
}

// fakeKVM is a KVMProbe that always answers its own value.
type fakeKVM bool

// KVMUsable answers f.
func (f fakeKVM) KVMUsable(context.Context) bool { return bool(f) }

// fakeCompiler is an OpenPLCCompiler taking every archive for a compiled one.
type fakeCompiler struct{}

// OpenPLCProgram answers archive itself.
func (*fakeCompiler) OpenPLCProgram(_ context.Context, archive []byte) ([]byte, error) {
	return archive, nil
}

// recordingGuard is a RemovalGuard that records its calls and answers err.
type recordingGuard struct {
	calls []string
	err   error
}

// GuardRemoval records the call and answers err.
func (g *recordingGuard) GuardRemoval(_ context.Context, id, token, requester string) error {
	g.calls = append(g.calls, id+" "+token+" "+requester)
	return g.err
}

// revisionOf returns scenario id's current source revision.
func revisionOf(t *testing.T, o *Library) string {
	const id = "demo"
	t.Helper()
	_, rev, err := o.GetScenario(context.Background(), id)
	if err != nil {
		t.Fatalf("GetScenario(%q): %v", id, err)
	}
	return rev
}

// TestExportImportRoundTrip checks an exported scenario imports as a new
// scenario under another id.
func TestExportImportRoundTrip(t *testing.T) {
	scenarios := t.TempDir()
	writeScenario(t, scenarios, "id: demo\nnodes:\n  - {name: n, image: box:1}\n")

	o := newTestMgmt(t, scenarios, t.TempDir(), t.TempDir())
	rc, err := o.Export(context.Background(), "demo", false)
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	var archive bytes.Buffer
	if _, err := io.Copy(&archive, rc); err != nil {
		t.Fatalf("drain: %v", err)
	}
	_ = rc.Close()

	if err := o.importArchive(context.Background(), "copy", &archive); err != nil {
		t.Fatalf("importArchive: %v", err)
	}
	// Listing scenarios is Control's job, so the copy is checked on disk.
	if _, err := os.Stat(filepath.Join(scenarios, "copy")); err != nil {
		t.Fatalf("imported scenario directory missing: %v", err)
	}
}

// TestCreateScenario checks a new scenario carries its name, description and
// icon, and its first revision is the current one.
func TestCreateScenario(t *testing.T) {
	scenarios := t.TempDir()
	o := newTestMgmt(t, scenarios, t.TempDir(), t.TempDir())

	rev, err := o.CreateScenario(context.Background(), "demo", "Demo Scenario", "A demo plant.", "Gauge", "")
	if err != nil {
		t.Fatalf("CreateScenario: %v", err)
	}
	if rev == "" || rev != revisionOf(t, o) {
		t.Fatalf("CreateScenario revision = %q, want the scenario's current one", rev)
	}
	data, err := os.ReadFile(filepath.Join(scenarios, "demo", "src", "scenario.yaml"))
	if err != nil {
		t.Fatalf("read descriptor: %v", err)
	}
	for _, want := range []string{"name: Demo Scenario", "description: A demo plant.", "icon: Gauge"} {
		if !bytes.Contains(data, []byte(want)) {
			t.Fatalf("descriptor = %q, want it to contain %q", data, want)
		}
	}
}

// TestCreateScenarioRefusesExisting checks a taken id is ErrScenarioExists.
func TestCreateScenarioRefusesExisting(t *testing.T) {
	scenarios := t.TempDir()
	writeScenario(t, scenarios, "id: demo\nnodes: []\n")
	o := newTestMgmt(t, scenarios, t.TempDir(), t.TempDir())

	_, err := o.CreateScenario(context.Background(), "demo", "Demo Scenario", "", "", "")
	if !errors.Is(err, ErrScenarioExists) {
		t.Fatalf("expected ErrScenarioExists, got %v", err)
	}
}

// TestImportRejectsExisting checks an import under a taken id is
// ErrScenarioExists.
func TestImportRejectsExisting(t *testing.T) {
	scenarios := t.TempDir()
	shared := t.TempDir()
	writeScenario(t, scenarios, "id: demo\nnodes: []\n")
	o := newTestMgmt(t, scenarios, shared, t.TempDir())

	// Export demo, then try to import it back under the same id.
	rc, err := o.Export(context.Background(), "demo", false)
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	var archive bytes.Buffer
	_, _ = io.Copy(&archive, rc)
	_ = rc.Close()

	err = o.importArchive(context.Background(), "demo", &archive)
	if !errors.Is(err, ErrScenarioExists) {
		t.Fatalf("expected ErrScenarioExists, got %v", err)
	}
}

// TestGetPutTopologyRoundTrip checks a GetScenario after a PutTopology reads
// back every part of the topology at the revision the write returned.
func TestGetPutTopologyRoundTrip(t *testing.T) {
	scenarios := t.TempDir()
	writeScenario(t, scenarios, "id: demo\nnodes: []\nlinks: []\n")
	o := newTestMgmt(t, scenarios, t.TempDir(), t.TempDir())

	signals := []schema.Signal{{ID: "level"}}
	nodes := []schema.Node{{Name: "n1", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "alpine:3.20"}}}
	layout := map[string]schema.NodeLayout{"n1": {X: 5, Y: 6}}
	annotations := []schema.Annotation{{ID: "note-1", Kind: schema.AnnotationKindText, X: 1, Y: 2, W: 100, H: 50, Text: "hello"}}
	written, err := o.PutTopology(context.Background(), "demo", revisionOf(t, o), schema.Topology{Signals: signals, Nodes: nodes, Layout: layout, Annotations: annotations})
	if err != nil {
		t.Fatalf("PutTopology: %v", err)
	}

	topology, gotRev, err := o.GetScenario(context.Background(), "demo")
	if err != nil {
		t.Fatalf("GetScenario: %v", err)
	}
	gotSignals, gotNodes, gotLinks, gotLayout, gotAnnotations := topology.Signals, topology.Nodes, topology.Links, topology.Layout, topology.Annotations
	if gotRev != written {
		t.Fatalf("GetScenario revision = %q, want PutTopology's %q", gotRev, written)
	}
	if len(gotSignals) != 1 || gotSignals[0].ID != "level" {
		t.Fatalf("GetScenario signals = %+v", gotSignals)
	}
	if len(gotNodes) != 1 || gotNodes[0].Name != "n1" {
		t.Fatalf("GetScenario nodes = %+v", gotNodes)
	}
	if len(gotLinks) != 0 {
		t.Fatalf("GetScenario links = %+v, want none", gotLinks)
	}
	if len(gotLayout) != 1 || gotLayout["n1"].X != 5 || gotLayout["n1"].Y != 6 {
		t.Fatalf("GetScenario layout = %+v", gotLayout)
	}
	if len(gotAnnotations) != 1 || gotAnnotations[0].ID != "note-1" || gotAnnotations[0].Text != "hello" {
		t.Fatalf("GetScenario annotations = %+v", gotAnnotations)
	}
}

// TestDeleteGoesThroughTheRemovalGuard checks Delete asks the guard, under
// the scenario lock, with the token and session it got: a refusal leaves the
// scenario in place, an accepted removal moves it to the trash, from where
// it is restored or purged.
func TestDeleteGoesThroughTheRemovalGuard(t *testing.T) {
	scenarios := t.TempDir()
	writeScenario(t, scenarios, "id: demo\nnodes: []\n")
	o := newTestMgmt(t, scenarios, t.TempDir(), t.TempDir())
	guard := o.guard.(*recordingGuard)
	rev := revisionOf(t, o)
	guard.err = errors.New("refused by the guard")
	if err := o.Delete(context.Background(), "demo", rev, "tok", "tab"); err == nil || err.Error() != "refused by the guard" {
		t.Fatalf("Delete refused by the guard = %v", err)
	}
	if _, err := os.Stat(filepath.Join(scenarios, "demo", "src", "scenario.yaml")); err != nil {
		t.Fatalf("a refused delete removed the scenario: %v", err)
	}
	guard.err = nil
	if err := o.Delete(context.Background(), "demo", rev, "tok", "tab"); err != nil {
		t.Fatalf("Delete = %v", err)
	}
	if len(guard.calls) != 2 || guard.calls[1] != "demo tok tab" {
		t.Fatalf("guard calls = %v", guard.calls)
	}
	if _, err := os.Stat(filepath.Join(scenarios, "demo")); !os.IsNotExist(err) {
		t.Fatalf("scenario directory still exists, err = %v", err)
	}
	trash, err := o.ListTrash(t.Context())
	if err != nil || len(trash) != 1 || trash[0].Scenario != "demo" {
		t.Fatalf("ListTrash = %+v, %v", trash, err)
	}
	if restored, err := o.RestoreFromTrash(t.Context(), trash[0].Name, "demo"); err != nil || restored != revisionOf(t, o) {
		t.Fatalf("RestoreFromTrash = %q, %v", restored, err)
	}
	if err := o.PurgeFromTrash(t.Context(), trash[0].Name); !errors.Is(err, ErrNotInTrash) {
		t.Fatalf("PurgeFromTrash of a restored scenario = %v", err)
	}
}

// TestDeleteRefusesRunning checks Delete refuses a scenario currently tracked
// as running in the registry, without touching its files.
func TestDeleteRefusesRunning(t *testing.T) {
	scenarios := t.TempDir()
	writeScenario(t, scenarios, "id: demo\nnodes: []\n")
	reg := staticRunningChecker{running: map[string]bool{"demo": true}}
	o := newLibrary(t, testMgmtConfig(scenarios, t.TempDir(), t.TempDir()), reg)

	err := o.Delete(context.Background(), "demo", revisionOf(t, o), "", "")
	if !errors.Is(err, ErrScenarioRunning) {
		t.Fatalf("expected ErrScenarioRunning, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(scenarios, "demo")); err != nil {
		t.Fatalf("scenario directory should still exist: %v", err)
	}
}

// TestUpdateMetadata checks the description and icon reach the descriptor on
// disk.
func TestUpdateMetadata(t *testing.T) {
	scenarios := t.TempDir()
	writeScenario(t, scenarios, "id: demo\nnodes: []\n")
	o := newTestMgmt(t, scenarios, t.TempDir(), t.TempDir())

	if _, err := o.UpdateMetadata(context.Background(), "demo", revisionOf(t, o), "a plant", "flask"); err != nil {
		t.Fatalf("UpdateMetadata: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(scenarios, "demo", "src", "scenario.yaml"))
	if err != nil {
		t.Fatalf("read descriptor: %v", err)
	}
	got := string(data)
	for _, want := range []string{"description: a plant", "icon: flask"} {
		if !bytes.Contains([]byte(got), []byte(want)) {
			t.Fatalf("descriptor = %q, want it to contain %q", got, want)
		}
	}
}

// TestNodeTypeAuthoringRoundTrip checks create, list, update (refusing a
// stale revision) and delete of a custom type, and the YAML it stores.
func TestNodeTypeAuthoringRoundTrip(t *testing.T) {
	shared := t.TempDir()
	custom := t.TempDir()
	o := newTestMgmt(t, t.TempDir(), shared, custom)
	ctx := context.Background()
	box := schema.Node{Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "debian:12-slim"}}

	if err := o.CreateNodeType(ctx, "my_box", box); err != nil {
		t.Fatalf("CreateNodeType: %v", err)
	}
	types, err := o.ListNodeTypes(ctx)
	if err != nil {
		t.Fatalf("ListNodeTypes: %v", err)
	}
	if len(types) != 1 || types[0].ID != "my_box" || !types[0].Custom {
		t.Fatalf("ListNodeTypes = %+v, want [my_box, the user's]", types)
	}

	// A placed node's id is dropped: a type body has none.
	updated := schema.Node{ID: "placed-1", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "alpine:3.20"}}
	rev, err := o.UpdateNodeType(ctx, "my_box", types[0].Revision, updated)
	if err != nil {
		t.Fatalf("UpdateNodeType: %v", err)
	}
	// A second writer still holding the first revision is refused, not merged.
	if _, err := o.UpdateNodeType(ctx, "my_box", types[0].Revision, box); !errors.Is(err, ErrNodeTypeStale) {
		t.Fatalf("UpdateNodeType(stale revision) = %v, want ErrNodeTypeStale", err)
	}
	if relisted, err := o.ListNodeTypes(ctx); err != nil || relisted[0].Revision != rev {
		t.Fatalf("ListNodeTypes after update = %+v (err %v), want revision %q", relisted, err, rev)
	}
	// The server renders the stored document, so the assertion is on what it
	// wrote, not on a body the caller handed it.
	want := "runtime: image\nimage:\n    ref: alpine:3.20\n"
	data, err := os.ReadFile(filepath.Join(custom, "my_box.yaml"))
	if err != nil || string(data) != want {
		t.Fatalf("stored body = %q (err %v), want %q", data, err, want)
	}

	if err := o.DeleteNodeType(ctx, "my_box", rev); err != nil {
		t.Fatalf("DeleteNodeType: %v", err)
	}
	types, err = o.ListNodeTypes(ctx)
	if err != nil {
		t.Fatalf("ListNodeTypes after delete: %v", err)
	}
	if len(types) != 0 {
		t.Fatalf("ListNodeTypes after delete = %+v, want empty", types)
	}
}

// TestNodeTypeIDOfABuiltIn checks creating or updating a type with the id of a
// built-in one is ErrNodeTypeExists.
func TestNodeTypeIDOfABuiltIn(t *testing.T) {
	shared, custom := t.TempDir(), t.TempDir()
	if err := os.Mkdir(filepath.Join(shared, "endpoints"), 0o750); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(shared, "endpoints", "box.yaml"), "runtime: image\nimage: shared:latest\n")
	o := newTestMgmt(t, t.TempDir(), shared, custom)

	box := schema.Node{Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "debian:12-slim"}}
	if err := o.CreateNodeType(t.Context(), "box", box); !errors.Is(err, ErrNodeTypeExists) {
		t.Fatalf("CreateNodeType = %v, want ErrNodeTypeExists", err)
	}
	// A file copied into the user's directory by hand
	writeFile(t, filepath.Join(custom, "box.yaml"), "runtime: image\nimage: mine:latest\n")
	types, err := o.ListNodeTypes(t.Context())
	if err != nil || len(types) != 2 {
		t.Fatalf("ListNodeTypes = %+v, %v, want both", types, err)
	}
	if _, err := o.UpdateNodeType(t.Context(), "box", types[1].Revision, box); !errors.Is(err, ErrNodeTypeExists) {
		t.Fatalf("UpdateNodeType = %v, want ErrNodeTypeExists", err)
	}
}

// TestUpdateDeleteNodeTypeMissing checks an edit of a type that does not
// exist is ErrNodeTypeNotFound.
func TestUpdateDeleteNodeTypeMissing(t *testing.T) {
	o := newTestMgmt(t, t.TempDir(), t.TempDir(), t.TempDir())
	ctx := context.Background()

	if _, err := o.UpdateNodeType(ctx, "absent", "r1", schema.Node{Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "x:1"}}); !errors.Is(err, ErrNodeTypeNotFound) {
		t.Fatalf("UpdateNodeType = %v, want ErrNodeTypeNotFound", err)
	}
	if err := o.DeleteNodeType(ctx, "absent", "r1"); !errors.Is(err, ErrNodeTypeNotFound) {
		t.Fatalf("DeleteNodeType = %v, want ErrNodeTypeNotFound", err)
	}
}

// TestScenarioFileRoundTrip checks Get/PutScenarioFile delegate to the
// scenario repository correctly: a write is readable back verbatim, and the
// file lands under src/files/ on disk (proving the "creates src/files/ if
// absent" behavior PutScenarioFile documents is actually wired, not just
// declared).
func TestScenarioFileRoundTrip(t *testing.T) {
	scenarios := t.TempDir()
	writeScenario(t, scenarios, "id: demo\nnodes: []\n")
	o := newTestMgmt(t, scenarios, t.TempDir(), t.TempDir())
	ctx := context.Background()

	written, err := o.PutScenarioFile(ctx, "demo", revisionOf(t, o), "files/plant.py", "print('hello')\n")
	if err != nil {
		t.Fatalf("PutScenarioFile: %v", err)
	}
	got, rev, err := o.GetScenarioFile(ctx, "demo", "files/plant.py")
	if err != nil {
		t.Fatalf("GetScenarioFile: %v", err)
	}
	if got != "print('hello')\n" || rev != written {
		t.Fatalf("GetScenarioFile = %q at %q, want the written content at %q", got, rev, written)
	}
	if _, err := os.Stat(filepath.Join(scenarios, "demo", "src", "files", "plant.py")); err != nil {
		t.Fatalf("file not staged under src/files/: %v", err)
	}
}

// TestScenarioFileRejectsUnsafePath checks Get/PutScenarioFile refuse a path
// escaping src/files/.
func TestScenarioFileRejectsUnsafePath(t *testing.T) {
	scenarios := t.TempDir()
	writeScenario(t, scenarios, "id: demo\nnodes: []\n")
	o := newTestMgmt(t, scenarios, t.TempDir(), t.TempDir())
	ctx := context.Background()

	if _, _, err := o.GetScenarioFile(ctx, "demo", "../../etc/passwd"); err == nil {
		t.Fatal("expected GetScenarioFile to reject a path escaping src/files/")
	}
	if _, err := o.PutScenarioFile(ctx, "demo", revisionOf(t, o), "../../etc/passwd", "x"); err == nil {
		t.Fatal("expected PutScenarioFile to reject a path escaping src/files/")
	}
}

// TestScenarioFileManagerRoundTrip checks a directory and an upload are
// listed at the revision of the last write, and a delete removes the file.
func TestScenarioFileManagerRoundTrip(t *testing.T) {
	scenarios := t.TempDir()
	writeScenario(t, scenarios, "id: demo\nnodes: []\n")
	o := newTestMgmt(t, scenarios, t.TempDir(), t.TempDir())
	ctx := context.Background()

	rev, err := o.MakeScenarioDirectory(ctx, "demo", revisionOf(t, o), "plc")
	if err != nil {
		t.Fatalf("MakeScenarioDirectory: %v", err)
	}
	rev, err = o.UploadScenarioFile(ctx, "demo", rev, "plc/program.bin", bytes.NewReader([]byte("binary")))
	if err != nil {
		t.Fatalf("UploadScenarioFile: %v", err)
	}
	entries, listed, err := o.ListScenarioFiles(ctx, "demo")
	if err != nil {
		t.Fatalf("ListScenarioFiles: %v", err)
	}
	if len(entries) != 2 || listed != rev {
		t.Fatalf("ListScenarioFiles = %v at %q, want 2 entries at %q", entries, listed, rev)
	}
	if _, err := o.DeleteScenarioFile(ctx, "demo", rev, "plc/program.bin"); err != nil {
		t.Fatalf("DeleteScenarioFile: %v", err)
	}
	entries, _, err = o.ListScenarioFiles(ctx, "demo")
	if err != nil {
		t.Fatalf("ListScenarioFiles after delete: %v", err)
	}
	if len(entries) != 1 || entries[0].Path != "plc" {
		t.Fatalf("ListScenarioFiles after delete = %v, want just the empty plc/ dir", entries)
	}
}

// TestDeleteScenarioFileTranslatesSentinels checks a missing file and a
// non-empty directory surface as this package's sentinels.
func TestDeleteScenarioFileTranslatesSentinels(t *testing.T) {
	scenarios := t.TempDir()
	writeScenario(t, scenarios, "id: demo\nnodes: []\n")
	o := newTestMgmt(t, scenarios, t.TempDir(), t.TempDir())
	ctx := context.Background()

	if _, err := o.DeleteScenarioFile(ctx, "demo", revisionOf(t, o), "absent.bin"); !errors.Is(err, ErrScenarioFileNotFound) {
		t.Fatalf("DeleteScenarioFile err = %v, want ErrScenarioFileNotFound", err)
	}

	rev, err := o.UploadScenarioFile(ctx, "demo", revisionOf(t, o), "dir/a.bin", bytes.NewReader([]byte("x")))
	if err != nil {
		t.Fatalf("UploadScenarioFile: %v", err)
	}
	if _, err := o.DeleteScenarioFile(ctx, "demo", rev, "dir"); !errors.Is(err, ErrScenarioFileNotEmpty) {
		t.Fatalf("DeleteScenarioFile err = %v, want ErrScenarioFileNotEmpty", err)
	}
}

// TestMakeScenarioDirectoryTranslatesSentinel checks a second
// MakeScenarioDirectory at the same path surfaces this package's own
// ErrScenarioFileExists.
func TestMakeScenarioDirectoryTranslatesSentinel(t *testing.T) {
	scenarios := t.TempDir()
	writeScenario(t, scenarios, "id: demo\nnodes: []\n")
	o := newTestMgmt(t, scenarios, t.TempDir(), t.TempDir())
	ctx := context.Background()

	rev, err := o.MakeScenarioDirectory(ctx, "demo", revisionOf(t, o), "a")
	if err != nil {
		t.Fatalf("MakeScenarioDirectory first: %v", err)
	}
	if _, err := o.MakeScenarioDirectory(ctx, "demo", rev, "a"); !errors.Is(err, ErrScenarioFileExists) {
		t.Fatalf("MakeScenarioDirectory err = %v, want ErrScenarioFileExists", err)
	}
}

// TestRenameScenarioFileTranslatesSentinels checks a missing source and a
// taken target surface as this package's sentinels.
func TestRenameScenarioFileTranslatesSentinels(t *testing.T) {
	scenarios := t.TempDir()
	writeScenario(t, scenarios, "id: demo\nnodes: []\n")
	o := newTestMgmt(t, scenarios, t.TempDir(), t.TempDir())
	ctx := context.Background()

	if _, err := o.RenameScenarioFile(ctx, "demo", revisionOf(t, o), "absent.bin", "b.bin"); !errors.Is(err, ErrScenarioFileNotFound) {
		t.Fatalf("RenameScenarioFile err = %v, want ErrScenarioFileNotFound", err)
	}

	rev, err := o.UploadScenarioFile(ctx, "demo", revisionOf(t, o), "a.bin", bytes.NewReader([]byte("x")))
	if err != nil {
		t.Fatalf("UploadScenarioFile a: %v", err)
	}
	rev, err = o.UploadScenarioFile(ctx, "demo", rev, "b.bin", bytes.NewReader([]byte("y")))
	if err != nil {
		t.Fatalf("UploadScenarioFile b: %v", err)
	}
	if _, err := o.RenameScenarioFile(ctx, "demo", rev, "a.bin", "b.bin"); !errors.Is(err, ErrScenarioFileExists) {
		t.Fatalf("RenameScenarioFile err = %v, want ErrScenarioFileExists", err)
	}
}

// TestRenameScenarioFileMoves checks a successful rename actually relocates
// the entry, visible through ListScenarioFiles.
func TestRenameScenarioFileMoves(t *testing.T) {
	scenarios := t.TempDir()
	writeScenario(t, scenarios, "id: demo\nnodes: []\n")
	o := newTestMgmt(t, scenarios, t.TempDir(), t.TempDir())
	ctx := context.Background()

	rev, err := o.UploadScenarioFile(ctx, "demo", revisionOf(t, o), "a.bin", bytes.NewReader([]byte("x")))
	if err != nil {
		t.Fatalf("UploadScenarioFile: %v", err)
	}
	if _, err := o.RenameScenarioFile(ctx, "demo", rev, "a.bin", "sub/b.bin"); err != nil {
		t.Fatalf("RenameScenarioFile: %v", err)
	}
	entries, _, err := o.ListScenarioFiles(ctx, "demo")
	if err != nil {
		t.Fatalf("ListScenarioFiles: %v", err)
	}
	var found bool
	for _, e := range entries {
		if e.Path == "sub/b.bin" {
			found = true
		}
		if e.Path == "a.bin" {
			t.Fatalf("old path still listed: %v", entries)
		}
	}
	if !found {
		t.Fatalf("renamed entry not found: %v", entries)
	}
}

// TestScenarioFileWritesEnforceMaxBytes checks both file writes refuse
// content past management.max_file_bytes and leave nothing on disk.
func TestScenarioFileWritesEnforceMaxBytes(t *testing.T) {
	cases := map[string]func(o *Library, rev string) error{
		"PutScenarioFile": func(o *Library, rev string) error {
			_, err := o.PutScenarioFile(context.Background(), "demo", rev, "files/big.bin", "too long")
			return err
		},
		"UploadScenarioFile": func(o *Library, rev string) error {
			_, err := o.UploadScenarioFile(context.Background(), "demo", rev, "big.bin", bytes.NewReader([]byte("too long")))
			return err
		},
	}
	for name, write := range cases {
		t.Run(name, func(t *testing.T) {
			scenarios := t.TempDir()
			writeScenario(t, scenarios, "id: demo\nnodes: []\n")
			o := newTestMgmt(t, scenarios, t.TempDir(), t.TempDir())
			o.cfg.Management.MaxFileBytes = 4
			if err := write(o, revisionOf(t, o)); err == nil {
				t.Fatal("a write past the cap succeeded")
			}
			if _, err := os.Stat(filepath.Join(scenarios, "demo", "src", "files", "big.bin")); !os.IsNotExist(err) {
				t.Fatalf("an oversized file reached disk: stat err = %v", err)
			}
		})
	}
}

// TestScenarioFileReadsRefuseUnsafePaths checks a path leaving src/files/,
// lexically or through a symlink out of the scenario, is
// ErrScenarioFileUnsafe on every read of a scenario file.
func TestScenarioFileReadsRefuseUnsafePaths(t *testing.T) {
	scenarios := t.TempDir()
	writeScenario(t, scenarios, "id: demo\nnodes: []\n")
	files := filepath.Join(scenarios, "demo", "src", "files")
	if err := os.MkdirAll(files, 0o750); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(t.TempDir(), "secret.zip")
	writeFile(t, secret, "outside")
	if err := os.Symlink(secret, filepath.Join(files, "secret.zip")); err != nil {
		t.Fatal(err)
	}
	o := newTestMgmt(t, scenarios, t.TempDir(), t.TempDir())
	ctx := context.Background()
	reads := map[string]func(path string) error{
		"GetScenarioFile": func(path string) error {
			_, _, err := o.GetScenarioFile(ctx, "demo", "files/"+path)
			return err
		},
		"DownloadScenarioFile": func(path string) error {
			rc, _, err := o.DownloadScenarioFile(ctx, "demo", path)
			if err == nil {
				_ = rc.Close()
			}
			return err
		},
	}
	for name, read := range reads {
		for _, path := range []string{"../../escape.zip", "secret.zip"} {
			if err := read(path); !errors.Is(err, ErrScenarioFileUnsafe) {
				t.Errorf("%s(%q) = %v, want ErrScenarioFileUnsafe", name, path, err)
			}
		}
	}
}

// TestProtocolTypes checks the library serves the descriptors its repository
// was built with.
func TestProtocolTypes(t *testing.T) {
	o := newTestMgmt(t, t.TempDir(), t.TempDir(), t.TempDir())
	if got := o.ProtocolTypes(); len(got) == 0 || !reflect.DeepEqual(got, o.repo().Protocols()) {
		t.Fatalf("ProtocolTypes = %+v, want the repository's", got)
	}
}
