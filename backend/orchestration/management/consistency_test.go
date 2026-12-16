package management

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"heracles/backend/domain/scenario/scenariotest"
	"heracles/backend/orchestration/sources"
	"heracles/backend/schema"
)

// TestEveryMutationRequiresRevision checks each mutation of an existing
// scenario refuses a request without an expected revision and writes
// nothing.
func TestEveryMutationRequiresRevision(t *testing.T) {
	scenarios := t.TempDir()
	writeScenario(t, scenarios, "id: demo\nnodes: []\n")
	o := newTestMgmt(t, scenarios, t.TempDir(), t.TempDir())
	ctx := context.Background()
	before := revisionOf(t, o)

	calls := map[string]func() error{
		"PutTopology": func() error {
			_, err := o.PutTopology(ctx, "demo", "", scenariotest.Typed(schema.Topology{}))
			return err
		},
		"UpdateMetadata": func() error {
			_, err := o.UpdateMetadata(ctx, "demo", "", "d", "i")
			return err
		},
		"PutScenarioFile": func() error {
			_, err := o.PutScenarioFile(ctx, "demo", "", "files/a.py", "x")
			return err
		},
		"UploadScenarioFile": func() error {
			_, err := o.UploadScenarioFile(ctx, "demo", "", "a.bin", strings.NewReader("x"))
			return err
		},
		"DeleteScenarioFile": func() error { _, err := o.DeleteScenarioFile(ctx, "demo", "", "a.bin"); return err },
		"MakeScenarioDirectory": func() error {
			_, err := o.MakeScenarioDirectory(ctx, "demo", "", "dir")
			return err
		},
		"RenameScenarioFile": func() error {
			_, err := o.RenameScenarioFile(ctx, "demo", "", "a.bin", "b.bin")
			return err
		},
		"Delete": func() error { _, err := o.Delete(ctx, "demo", "", "", ""); return err },
	}
	for name, call := range calls {
		if err := call(); !errors.Is(err, sources.ErrRevisionRequired) {
			t.Fatalf("%s without a revision = %v, want ErrRevisionRequired", name, err)
		}
	}
	if after := revisionOf(t, o); after != before {
		t.Fatal("a refused mutation changed the scenario")
	}
}

// TestStaleTabCannotOverwrite checks the second-tab case: two clients read
// the same revision, the first writes, and the second's write -- of any
// source, not only the one the first touched -- is refused without effect.
func TestStaleTabCannotOverwrite(t *testing.T) {
	scenarios := t.TempDir()
	writeScenario(t, scenarios, "id: demo\nnodes: []\n")
	o := newTestMgmt(t, scenarios, t.TempDir(), t.TempDir())
	ctx := context.Background()
	seen := revisionOf(t, o)

	if _, err := o.UpdateMetadata(ctx, "demo", seen, "from tab one", ""); err != nil {
		t.Fatalf("first tab: %v", err)
	}
	if _, err := o.PutScenarioFile(ctx, "demo", seen, "files/a.py", "from tab two"); !errors.Is(err, sources.ErrStaleRevision) {
		t.Fatalf("stale tab PutScenarioFile = %v, want ErrStaleRevision", err)
	}
	if _, err := o.UpdateMetadata(ctx, "demo", seen, "from tab two", ""); !errors.Is(err, sources.ErrStaleRevision) {
		t.Fatalf("stale tab UpdateMetadata = %v, want ErrStaleRevision", err)
	}
	if _, err := os.Stat(filepath.Join(scenarios, "demo", "src", "files", "a.py")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stale write reached disk: %v", err)
	}
	data, _ := os.ReadFile(filepath.Join(scenarios, "demo", "src", "scenario.yaml"))
	if !strings.Contains(string(data), "from tab one") || strings.Contains(string(data), "from tab two") {
		t.Fatalf("descriptor = %q, want only the first tab's write", data)
	}
	if _, err := o.Delete(ctx, "demo", seen, "", ""); !errors.Is(err, sources.ErrStaleRevision) {
		t.Fatalf("stale Delete = %v, want ErrStaleRevision", err)
	}
}

// TestDraftNotDeployReadyIsSaved checks the editing contract stays separate
// from deploy readiness: a plant with no sensor or actuator, which a deploy
// refuses, is saved and read back.
func TestDraftNotDeployReadyIsSaved(t *testing.T) {
	scenarios := t.TempDir()
	writeScenario(t, scenarios, "id: demo\nnodes:\n  - name: tank\n    runtime: plant\n    plant: {script: files/x.py, step: 10ms}\n")
	o := newTestMgmt(t, scenarios, t.TempDir(), t.TempDir())
	ctx := context.Background()
	topology, rev, err := o.GetTopology(ctx, "demo")
	signals, nodes, links, buses, layout, annotations := topology.Signals, topology.Nodes, topology.Links, topology.Buses, topology.Layout, topology.Annotations
	if err != nil {
		t.Fatalf("GetTopology: %v", err)
	}
	nodes[0].Plant.Script = "files/y.py"
	if _, err := o.PutTopology(ctx, "demo", rev, scenariotest.Typed(schema.Topology{Signals: signals, Nodes: nodes, Links: links, Buses: buses, Layout: layout, Annotations: annotations})); err != nil {
		t.Fatalf("PutTopology of a draft: %v", err)
	}
	topology, _, err = o.GetTopology(ctx, "demo")
	got := topology.Nodes
	if err != nil || got[0].Plant.Script != "files/y.py" {
		t.Fatalf("draft not saved: %v, %+v", err, got)
	}
}

// TestPutTopologyPreservesTypeReferences checks a save keeps a node's type
// reference with only its overrides, alongside layout and annotations.
func TestPutTopologyPreservesTypeReferences(t *testing.T) {
	scenarios := t.TempDir()
	shared := t.TempDir()
	if err := os.WriteFile(filepath.Join(shared, "box.yaml"), []byte("runtime: image\nimage: {ref: shared:latest}\ncmd: [sleep, infinity]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	writeScenario(t, scenarios, "id: demo\nnodes:\n  - {name: a, type: box, image: {ref: override:1}}\nlayout:\n  a: {x: 3, y: 4}\nannotations:\n  - {id: n1, kind: text, x: 1, y: 2, w: 10, h: 5, text: hi}\n")
	o := newTestMgmt(t, scenarios, shared, t.TempDir())
	ctx := context.Background()
	topology, rev, err := o.GetTopology(ctx, "demo")
	signals, nodes, links, buses, layout, annotations := topology.Signals, topology.Nodes, topology.Links, topology.Buses, topology.Layout, topology.Annotations
	if err != nil {
		t.Fatalf("GetTopology: %v", err)
	}
	if _, err := o.PutTopology(ctx, "demo", rev, scenariotest.Typed(schema.Topology{Signals: signals, Nodes: nodes, Links: links, Buses: buses, Layout: layout, Annotations: annotations})); err != nil {
		t.Fatalf("PutTopology: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(scenarios, "demo", "src", "scenario.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, want := range []string{"type: box", "override:1", "text: hi"} {
		if !strings.Contains(text, want) {
			t.Fatalf("descriptor lost %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "infinity") {
		t.Fatalf("descriptor inlined the type's own fields:\n%s", text)
	}
	if topology, _, err := o.GetTopology(ctx, "demo"); err != nil || topology.Layout["a"].X != 3 || topology.Layout["a"].Y != 4 {
		t.Fatalf("layout lost: %v, %+v", err, topology.Layout)
	}
}

// TestExportIsConsistentDuringWrites checks an export streams the state of
// the moment it was requested even when the sources change before the
// client reads the stream, and that the archive never carries local metadata.
func TestExportIsConsistentDuringWrites(t *testing.T) {
	scenarios := t.TempDir()
	writeScenario(t, scenarios, "id: demo\nnodes: []\n")
	o := newTestMgmt(t, scenarios, t.TempDir(), t.TempDir())
	ctx := context.Background()
	rev, err := o.PutScenarioFile(ctx, "demo", revisionOf(t, o), "files/run.py", "v1")
	if err != nil {
		t.Fatal(err)
	}
	rc, err := o.Export(ctx, "demo", false)
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	if _, err := o.PutScenarioFile(ctx, "demo", rev, "files/run.py", "v2-changed"); err != nil {
		t.Fatalf("write during export: %v", err)
	}
	files := untar(t, rc)
	if files["src/files/run.py"] != "v1" {
		t.Fatalf("archived script = %q, want the pre-write v1", files["src/files/run.py"])
	}
	for name := range files {
		if strings.Contains(name, ".heracles") {
			t.Fatalf("archive carries local metadata: %s", name)
		}
	}
	left, _ := os.ReadDir(filepath.Join(scenarios, "demo", ".heracles", "snapshots"))
	if len(left) != 0 {
		t.Fatalf("export snapshot left behind: %v", left)
	}
}

// TestDownloadCarriesRevision checks a download is opened at a revision
// that agrees with a listing, and a missing file maps to this package's
// sentinel.
func TestDownloadCarriesRevision(t *testing.T) {
	scenarios := t.TempDir()
	writeScenario(t, scenarios, "id: demo\nnodes: []\n")
	o := newTestMgmt(t, scenarios, t.TempDir(), t.TempDir())
	ctx := context.Background()
	rev, err := o.UploadScenarioFile(ctx, "demo", revisionOf(t, o), "img.png", strings.NewReader("png"))
	if err != nil {
		t.Fatal(err)
	}
	rc, got, err := o.DownloadScenarioFile(ctx, "demo", "img.png")
	if err != nil || got != rev {
		t.Fatalf("DownloadScenarioFile = %q, %v; want revision %q", got, err, rev)
	}
	data, err := io.ReadAll(rc)
	_ = rc.Close()
	if err != nil || string(data) != "png" {
		t.Fatalf("download = %q, %v", data, err)
	}
	if _, _, err := o.DownloadScenarioFile(ctx, "demo", "absent.png"); !errors.Is(err, ErrScenarioFileNotFound) {
		t.Fatalf("missing download = %v, want ErrScenarioFileNotFound", err)
	}
}

// TestImportRefusedWhenTargetCreatedDuringUpload checks a scenario created
// under the import's id after BeginUpload accepted it makes CommitUpload
// fail cleanly, leaving the new scenario intact and no staging behind.
func TestImportRefusedWhenTargetCreatedDuringUpload(t *testing.T) {
	env := newUploadTestEnv(t)
	ctx := context.Background()
	src := newTestMgmt(t, t.TempDir(), t.TempDir(), t.TempDir())
	if _, err := src.CreateScenario(ctx, "origin", "Origin", "", "", ""); err != nil {
		t.Fatal(err)
	}
	rc, err := src.Export(ctx, "origin", false)
	if err != nil {
		t.Fatal(err)
	}
	archive, err := io.ReadAll(rc)
	_ = rc.Close()
	if err != nil {
		t.Fatal(err)
	}

	id, chunk, err := env.o.BeginUpload(ctx, UploadKindScenarioImport, "demo")
	if err != nil {
		t.Fatalf("BeginUpload: %v", err)
	}
	appendAll(t, env.o, id, archive, chunk)
	if _, err := env.o.CreateScenario(ctx, "demo", "Created meanwhile", "", "", ""); err != nil {
		t.Fatalf("CreateScenario during the upload: %v", err)
	}
	if err := env.o.CommitUpload(ctx, id); !errors.Is(err, ErrScenarioExists) {
		t.Fatalf("CommitUpload = %v, want ErrScenarioExists", err)
	}
	data, _ := os.ReadFile(filepath.Join(env.scenarios, "demo", "src", "scenario.yaml"))
	if !strings.Contains(string(data), "Created meanwhile") {
		t.Fatalf("the created scenario was overwritten: %q", data)
	}
	entries, _ := os.ReadDir(env.scenarios)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".import-") {
			t.Fatalf("import staging left behind: %s", e.Name())
		}
	}
}

// untar drains a gzip'd tar into a name->content map of its regular files.
func untar(t *testing.T, rc io.ReadCloser) map[string]string {
	t.Helper()
	defer func() { _ = rc.Close() }()
	gz, err := gzip.NewReader(rc)
	if err != nil {
		t.Fatalf("gzip: %v", err)
	}
	tr := tar.NewReader(gz)
	out := map[string]string{}
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatalf("tar: %v", err)
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		var buf bytes.Buffer
		if _, err := io.Copy(&buf, tr); err != nil {
			t.Fatalf("tar read: %v", err)
		}
		out[hdr.Name] = buf.String()
	}
}

// TestTypeUpdateInvalidatesEditorRevision checks a library write to a type a
// scenario uses goes through the coordinator and makes an editor's older
// revision stale, so a save computed against the old type is refused rather
// than turning inherited values into overrides.
func TestTypeUpdateInvalidatesEditorRevision(t *testing.T) {
	scenarios := t.TempDir()
	custom := t.TempDir()
	o := newTestMgmt(t, scenarios, t.TempDir(), custom)
	ctx := context.Background()
	box := schema.Node{Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "debian:12-slim"}}
	if err := o.CreateNodeType(ctx, "my_box", box); err != nil {
		t.Fatal(err)
	}
	writeScenario(t, scenarios, "id: demo\nnodes:\n  - {name: a, type: my_box}\n")
	topology, rev, err := o.GetTopology(ctx, "demo")
	signals, nodes, links, buses, layout, annotations := topology.Signals, topology.Nodes, topology.Links, topology.Buses, topology.Layout, topology.Annotations
	if err != nil {
		t.Fatal(err)
	}
	types, err := o.ListNodeTypes(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := o.UpdateNodeType(ctx, "my_box", types[0].Revision, schema.Node{Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "alpine:3.20"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := o.PutTopology(ctx, "demo", rev, scenariotest.Typed(schema.Topology{Signals: signals, Nodes: nodes, Links: links, Buses: buses, Layout: layout, Annotations: annotations})); !errors.Is(err, sources.ErrStaleRevision) {
		t.Fatalf("save against the old type = %v, want ErrStaleRevision", err)
	}
	data, _ := os.ReadFile(filepath.Join(scenarios, "demo", "src", "scenario.yaml"))
	if strings.Contains(string(data), "debian") {
		t.Fatalf("an inherited value became an override:\n%s", data)
	}
}

// TestEveryOperationRefusesACancelledContext checks each entry point that
// takes a ctx fails with context.Canceled once it is cancelled.
func TestEveryOperationRefusesACancelledContext(t *testing.T) {
	scenarios := t.TempDir()
	writeScenario(t, scenarios, "id: demo\nnodes: []\n")
	o := newTestMgmt(t, scenarios, t.TempDir(), t.TempDir())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	node := schema.Node{Runtime: schema.RuntimeImage}
	calls := map[string]func() error{
		"Export":         func() error { _, err := o.Export(ctx, "demo", false); return err },
		"CreateScenario": func() error { _, err := o.CreateScenario(ctx, "new", "New", "", "", ""); return err },
		"DuplicateScenario": func() error {
			_, err := o.DuplicateScenario(ctx, "demo", "any", "copy", "Copy")
			return err
		},
		"RenderNodeType": func() error { _, err := o.RenderNodeType(ctx, "custom", node); return err },
		"GetTopology":    func() error { _, _, err := o.GetTopology(ctx, "demo"); return err },
		"PutTopology": func() error {
			_, err := o.PutTopology(ctx, "demo", "any", scenariotest.Typed(schema.Topology{}))
			return err
		},
		"Delete":         func() error { _, err := o.Delete(ctx, "demo", "any", "", ""); return err },
		"UpdateMetadata": func() error { _, err := o.UpdateMetadata(ctx, "demo", "any", "d", "i"); return err },
		"ListNodeTypes":  func() error { _, err := o.ListNodeTypes(ctx, ""); return err },
		"WatchNodeTypes": func() error { _, err := o.WatchNodeTypes(ctx, ""); return err },
		"CreateNodeType": func() error { return o.CreateNodeType(ctx, "my_box", node) },
		"UpdateNodeType": func() error { _, err := o.UpdateNodeType(ctx, "my_box", "r1", node); return err },
		"DeleteNodeType": func() error { return o.DeleteNodeType(ctx, "my_box", "r1") },
		"ListProtocolTypes": func() error {
			_, err := o.ListProtocolTypes(ctx)
			return err
		},
		"GetScenarioFile": func() error { _, _, err := o.GetScenarioFile(ctx, "demo", "files/x.py"); return err },
		"PutScenarioFile": func() error { _, err := o.PutScenarioFile(ctx, "demo", "any", "files/x.py", "x"); return err },
		"ListScenarioFiles": func() error {
			_, _, err := o.ListScenarioFiles(ctx, "demo")
			return err
		},
		"DownloadScenarioFile": func() error { _, _, err := o.DownloadScenarioFile(ctx, "demo", "x.bin"); return err },
		"UploadScenarioFile": func() error {
			_, err := o.UploadScenarioFile(ctx, "demo", "any", "x.bin", strings.NewReader(""))
			return err
		},
		"DeleteScenarioFile":    func() error { _, err := o.DeleteScenarioFile(ctx, "demo", "any", "x.bin"); return err },
		"MakeScenarioDirectory": func() error { _, err := o.MakeScenarioDirectory(ctx, "demo", "any", "x"); return err },
		"RenameScenarioFile": func() error {
			_, err := o.RenameScenarioFile(ctx, "demo", "any", "x.bin", "y.bin")
			return err
		},
		"ListOpenPLCVariables": func() error { _, err := o.ListOpenPLCVariables(ctx, "demo", "x.zip"); return err },
		"ListVMImages":         func() error { _, err := o.ListVMImages(ctx); return err },
		"InspectVMImage":       func() error { _, err := o.InspectVMImage(ctx, "disk.qcow2", nil); return err },
		"NodeVMImage":          func() error { _, err := o.NodeVMImage(ctx, "", "disk.qcow2"); return err },
		"DeleteVMImage":        func() error { return o.DeleteVMImage(ctx, "disk.qcow2") },
		"BeginUpload":          func() error { _, _, err := o.BeginUpload(ctx, UploadKindVMImage, "disk.qcow2"); return err },
		"AppendUpload":         func() error { _, err := o.AppendUpload(ctx, "x", 0, nil); return err },
		"CommitUpload":         func() error { return o.CommitUpload(ctx, "x") },
		"AbortUpload":          func() error { return o.AbortUpload(ctx, "x") },
	}
	for name, call := range calls {
		if err := call(); !errors.Is(err, context.Canceled) {
			t.Errorf("%s with a cancelled context = %v, want context.Canceled", name, err)
		}
	}
}

// TestMissingScenarioIsNotExist checks an operation on a scenario that does
// not exist fails with fs.ErrNotExist, which the api reports as not found.
func TestMissingScenarioIsNotExist(t *testing.T) {
	o := newTestMgmt(t, t.TempDir(), t.TempDir(), t.TempDir())
	ctx := context.Background()
	calls := map[string]func() error{
		"GetTopology":    func() error { _, _, err := o.GetTopology(ctx, "ghost"); return err },
		"Delete":         func() error { _, err := o.Delete(ctx, "ghost", "any", "", ""); return err },
		"UpdateMetadata": func() error { _, err := o.UpdateMetadata(ctx, "ghost", "any", "d", "i"); return err },
	}
	for name, call := range calls {
		if err := call(); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s of a missing scenario = %v, want fs.ErrNotExist", name, err)
		}
	}
}
