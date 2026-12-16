package storage

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"heracles/backend/domain/vcs"
	"heracles/backend/logging"
)

// observeForTest assembles a SourceState from the domain primitives exactly
// the way the orchestration coordinator does, without its caching.
func observeForTest(r *Repository, id string) (SourceState, error) {
	entries, err := r.ScanSource(context.Background(), id)
	if err != nil {
		return SourceState{}, err
	}
	inst, err := r.EnsureInstance(context.Background(), id)
	if err != nil {
		return SourceState{}, err
	}
	ids, err := r.DescriptorTypes(context.Background(), id)
	if err != nil {
		ids = nil
	}
	deps, err := r.TypeDependencies(context.Background(), id, ids)
	if err != nil {
		return SourceState{}, err
	}
	return SourceState{Instance: inst, Entries: entries, Dependencies: deps}, nil
}

// exportForTest is the uncoordinated export path: observe, snapshot, export.
func exportForTest(r *Repository, id string) (io.ReadCloser, error) {
	st, err := observeForTest(r, id)
	if err != nil {
		return nil, err
	}
	snap, err := r.CreateSnapshot(context.Background(), id, st)
	if err != nil {
		return nil, err
	}
	return r.ExportSnapshot(context.Background(), snap, false)
}

// mustObserve is observeForTest that fails the test on error.
func mustObserve(t *testing.T, r *Repository, id string) SourceState {
	t.Helper()
	st, err := observeForTest(r, id)
	if err != nil {
		t.Fatalf("observe %q: %v", id, err)
	}
	return st
}

// sourceFixture lays down a scenario "demo" that references one shared type
// ("box") and one local type ("local"), with an authored script, and returns
// the repository, the scenario's src/ dir, and the shared library dir.
func sourceFixture(t *testing.T) (*Repository, string, string) {
	t.Helper()
	root := t.TempDir()
	shared := t.TempDir()
	srcDir := filepath.Join(root, "demo", "src")
	mustMkdir(t, filepath.Join(srcDir, "files"))
	mustMkdir(t, filepath.Join(srcDir, "nodes"))
	writeFile(t, filepath.Join(shared, "box.yaml"), "runtime: image\nimage: {ref: shared:latest}\n")
	writeFile(t, filepath.Join(srcDir, "nodes", "local.yaml"), "runtime: image\nimage: {ref: local:latest}\n")
	writeFile(t, filepath.Join(srcDir, "scenario.yaml"), "id: demo\nnodes:\n  - {name: a, type: box}\n  - {name: b, type: local}\n")
	writeFile(t, filepath.Join(srcDir, "files", "run.py"), "print('v1')\n")
	return NewRepository(root, shared, t.TempDir()), srcDir, shared
}

// TestScanSourceListsEveryEntry checks the scan reports files, directories,
// and symlinks with their src/-relative paths, sorted, and leaves the local
// metadata area out.
func TestScanSourceListsEveryEntry(t *testing.T) {
	r, srcDir, _ := sourceFixture(t)
	if err := os.Symlink("run.py", filepath.Join(srcDir, "files", "alias.py")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, err := r.EnsureInstance(t.Context(), "demo"); err != nil {
		t.Fatalf("EnsureInstance: %v", err)
	}
	entries, err := r.ScanSource(t.Context(), "demo")
	if err != nil {
		t.Fatalf("ScanSource: %v", err)
	}
	var got []string
	kinds := map[string]EntryKind{}
	for _, e := range entries {
		got = append(got, e.Path)
		kinds[e.Path] = e.Kind
	}
	want := []string{"files", "files/alias.py", "files/run.py", "nodes", "nodes/local.yaml", "scenario.yaml"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("entries = %v, want %v", got, want)
	}
	if kinds["files"] != EntryDir || kinds["files/alias.py"] != EntrySymlink || kinds["files/run.py"] != EntryFile {
		t.Fatalf("kinds = %v", kinds)
	}
	for _, e := range entries {
		if e.Path == "files/alias.py" && e.Target != "run.py" {
			t.Fatalf("symlink target = %q, want run.py", e.Target)
		}
	}
}

// TestSourceStateModTime checks the state dates the sources by their newest
// regular file, ignoring directories, links and shared dependencies, and is
// the zero time for a tree with no file.
func TestSourceStateModTime(t *testing.T) {
	r, srcDir, shared := sourceFixture(t)
	older := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	newest := time.Date(2021, 6, 7, 8, 9, 10, 11, time.UTC)
	later := newest.Add(time.Hour)
	for path, at := range map[string]time.Time{
		filepath.Join(srcDir, "scenario.yaml"):       older,
		filepath.Join(srcDir, "nodes", "local.yaml"): older,
		filepath.Join(srcDir, "files", "run.py"):     newest,
		// Neither a directory nor a shared type dates the scenario
		filepath.Join(srcDir, "files"):    later,
		filepath.Join(shared, "box.yaml"): later,
	} {
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatalf("chtimes %s: %v", path, err)
		}
	}
	if got := mustObserve(t, r, "demo").ModTime(); !got.Equal(newest) {
		t.Fatalf("ModTime = %v, want %v", got, newest)
	}
	empty := SourceState{Entries: []SourceEntry{{Path: "files", Kind: EntryDir}}}
	if got := empty.ModTime(); !got.IsZero() {
		t.Fatalf("ModTime of a tree with no file = %v, want the zero time", got)
	}
}

// TestScanSourceMissingScenario checks a scan of an absent scenario is a
// not-exist error, not an unstable source.
func TestScanSourceMissingScenario(t *testing.T) {
	r := NewRepository(t.TempDir(), t.TempDir(), t.TempDir())
	_, err := r.ScanSource(t.Context(), "ghost")
	if !errors.Is(err, fs.ErrNotExist) || errors.Is(err, ErrSourceUnstable) {
		t.Fatalf("ScanSource(ghost) = %v, want a not-exist error", err)
	}
}

// TestRevisionTracksEverySourceChange checks every kind of source change
// (rewrite, add, delete, rename, exec bit, shared type) moves the revision and
// an untouched tree keeps it.
func TestRevisionTracksEverySourceChange(t *testing.T) {
	r, srcDir, shared := sourceFixture(t)
	const epoch = "e1"
	revision := func() string { return mustObserve(t, r, "demo").Revision(epoch) }
	base := revision()
	if again := revision(); again != base {
		t.Fatalf("revision of an untouched tree changed: %s -> %s", base, again)
	}

	steps := []struct {
		name   string
		change func()
	}{
		{"rewrite through Heracles", func() {
			if err := r.WriteFile(t.Context(), "demo", "files/run.py", "print('v2')\n", testMaxBytes); err != nil {
				t.Fatal(err)
			}
		}},
		{"add a file", func() { writeFile(t, filepath.Join(srcDir, "files", "new.py"), "x") }},
		{"delete a file", func() {
			if err := os.Remove(filepath.Join(srcDir, "files", "new.py")); err != nil {
				t.Fatal(err)
			}
		}},
		{"rename a file", func() {
			if err := r.RenameFile(t.Context(), "demo", "run.py", "moved.py"); err != nil {
				t.Fatal(err)
			}
		}},
		{"set the executable bit", func() {
			if err := os.Chmod(filepath.Join(srcDir, "files", "moved.py"), 0o755); err != nil {
				t.Fatal(err)
			}
		}},
		{"change the shared type", func() {
			writeFile(t, filepath.Join(shared, "box.yaml"), "runtime: image\nimage: {ref: shared:v2}\n")
		}},
		{"change the local type", func() {
			if err := writeSourceFile(filepath.Dir(srcDir), filepath.Join(srcDir, "nodes", "local.yaml"), []byte("runtime: image\nimage: {ref: local:v2}\n")); err != nil {
				t.Fatal(err)
			}
		}},
	}
	prev := base
	for _, step := range steps {
		step.change()
		rev := revision()
		if rev == prev {
			t.Fatalf("%s: revision unchanged (%s)", step.name, rev)
		}
		prev = rev
	}
}

// TestRevisionDependsOnEpochAndInstance checks the same tree yields
// different revisions for another epoch or another instance identity.
func TestRevisionDependsOnEpochAndInstance(t *testing.T) {
	r, _, _ := sourceFixture(t)
	st := mustObserve(t, r, "demo")
	if st.Revision("a") == st.Revision("b") {
		t.Fatal("revision ignores the epoch")
	}
	other := st
	other.Instance = "another"
	if st.Revision("a") == other.Revision("a") {
		t.Fatal("revision ignores the instance identity")
	}
	if len(st.Revision("a")) != revisionHexLen {
		t.Fatalf("revision length = %d, want %d", len(st.Revision("a")), revisionHexLen)
	}
}

// TestChangesNamesWhatDiffers checks Changes reports paths, dependencies,
// and an instance change, sorted, and nothing for equal states.
func TestChangesNamesWhatDiffers(t *testing.T) {
	a := SourceState{
		Instance:     "i",
		Entries:      []SourceEntry{{Path: "a", Kind: EntryFile, Stamp: Stamp{Inode: 1}}, {Path: "b", Kind: EntryFile}},
		Dependencies: []TypeDependency{{TypeID: "box", Path: "/x"}, {TypeID: "gone"}},
	}
	if got := a.Changes(a); len(got) != 0 {
		t.Fatalf("Changes(self) = %v, want none", got)
	}
	b := SourceState{
		Instance:     "j",
		Entries:      []SourceEntry{{Path: "a", Kind: EntryFile, Stamp: Stamp{Inode: 2}}, {Path: "c", Kind: EntryDir}},
		Dependencies: []TypeDependency{{TypeID: "box", Path: "/y"}, {TypeID: "new"}},
	}
	got := strings.Join(a.Changes(b), ",")
	want := strings.Join([]string{"", DependencyChangePrefix + "box", DependencyChangePrefix + "gone", DependencyChangePrefix + "new", "a", "b", "c"}, ",")
	if got != want {
		t.Fatalf("Changes = %q, want %q", got, want)
	}
}

// TestChangesKeepsPathsAndTypesApart checks a src/ entry named like a
// dependency change is never reported as one.
func TestChangesKeepsPathsAndTypesApart(t *testing.T) {
	for _, name := range []string{"type:box", "type:", strings.TrimPrefix(DependencyChangePrefix, "/") + "box"} {
		before := SourceState{}
		after := SourceState{Entries: []SourceEntry{{Path: name, Kind: EntryFile}}}
		for _, change := range before.Changes(after) {
			if strings.HasPrefix(change, DependencyChangePrefix) {
				t.Errorf("the entry %q is reported as the dependency change %q", name, change)
			}
		}
	}
	dep := SourceState{Dependencies: []TypeDependency{{TypeID: "box"}}}
	if got := (SourceState{}).Changes(dep); len(got) != 1 || got[0] != DependencyChangePrefix+"box" {
		t.Fatalf("dependency change = %v", got)
	}
}

// TestTypeDependencies checks a locally provided type is skipped, a shared
// one is fingerprinted at its resolved path, and a missing one is reported
// with no path rather than as an error.
func TestTypeDependencies(t *testing.T) {
	r, _, shared := sourceFixture(t)
	deps, err := r.TypeDependencies(t.Context(), "demo", []string{"local", "box", "ghost"})
	if err != nil {
		t.Fatalf("TypeDependencies: %v", err)
	}
	if len(deps) != 2 || deps[0].TypeID != "box" || deps[1].TypeID != "ghost" {
		t.Fatalf("deps = %+v, want box and ghost, sorted", deps)
	}
	if deps[0].Path != filepath.Join(shared, "box.yaml") || deps[0].Stamp.Inode == 0 {
		t.Fatalf("box dependency = %+v", deps[0])
	}
	if deps[1].Path != "" || deps[1].Stamp != (Stamp{}) {
		t.Fatalf("missing dependency = %+v, want empty", deps[1])
	}
	if _, err := r.TypeDependencies(t.Context(), "../escape", nil); err == nil {
		t.Fatal("expected an error for an invalid scenario id")
	}
}

// TestTypeDependenciesNeverFailOnTheDescriptorsContent checks an invalid type
// id, and a src/nodes that is not a directory, resolve as types the scenario
// does not provide, so a broken scenario stays observable.
func TestTypeDependenciesNeverFailOnTheDescriptorsContent(t *testing.T) {
	cases := []struct {
		name    string
		prepare func(t *testing.T, srcDir string)
		ids     []string
		want    []TypeDependency
	}{
		{"an invalid type id resolves nowhere", func(*testing.T, string) {}, []string{"../evil", "Bad Type"},
			[]TypeDependency{{TypeID: "../evil"}, {TypeID: "Bad Type"}}},
		{"a src/nodes file provides no type", func(t *testing.T, srcDir string) {
			nodes := filepath.Join(srcDir, "nodes")
			if err := os.RemoveAll(nodes); err != nil {
				t.Fatal(err)
			}
			writeFile(t, nodes, "not a directory")
		}, []string{"box", "local"}, []TypeDependency{{TypeID: "box", Path: "box"}, {TypeID: "local"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r, srcDir, shared := sourceFixture(t)
			tc.prepare(t, srcDir)
			deps, err := r.TypeDependencies(t.Context(), "demo", tc.ids)
			if err != nil {
				t.Fatalf("TypeDependencies: %v", err)
			}
			if len(deps) != len(tc.want) {
				t.Fatalf("deps = %+v, want %+v", deps, tc.want)
			}
			for i, w := range tc.want {
				wantPath := ""
				if w.Path != "" {
					wantPath = filepath.Join(shared, w.Path+".yaml")
				}
				if deps[i].TypeID != w.TypeID || deps[i].Path != wantPath {
					t.Errorf("deps[%d] = %+v, want %s at %q", i, deps[i], w.TypeID, wantPath)
				}
			}
		})
	}
}

// TestDescriptorTypes checks the referenced ids come from the descriptor and
// a malformed or missing descriptor is an error.
func TestDescriptorTypes(t *testing.T) {
	r, srcDir, _ := sourceFixture(t)
	ids, err := r.DescriptorTypes(t.Context(), "demo")
	if err != nil || strings.Join(ids, ",") != "box,local" {
		t.Fatalf("DescriptorTypes = %v, %v", ids, err)
	}
	writeFile(t, filepath.Join(srcDir, "scenario.yaml"), "not: [valid")
	if _, err := r.DescriptorTypes(t.Context(), "demo"); err == nil {
		t.Fatal("expected an error for a malformed descriptor")
	}
	if _, err := r.DescriptorTypes(t.Context(), "ghost"); err == nil {
		t.Fatal("expected an error for a missing descriptor")
	}
	if _, err := r.DescriptorTypes(t.Context(), "../escape"); err == nil {
		t.Fatal("expected an error for an invalid id")
	}
}

// TestEnsureInstance checks a legacy scenario gets one identity on first use
// that later calls keep, outside src/, and that a malformed identity file is
// replaced rather than wedging the scenario.
func TestEnsureInstance(t *testing.T) {
	r, srcDir, _ := sourceFixture(t)
	before := mustScan(t, r)
	first, err := r.EnsureInstance(t.Context(), "demo")
	if err != nil || first == "" {
		t.Fatalf("EnsureInstance = %q, %v", first, err)
	}
	second, err := r.EnsureInstance(t.Context(), "demo")
	if err != nil || second != first {
		t.Fatalf("second EnsureInstance = %q, %v; want %q", second, err, first)
	}
	if after := mustScan(t, r); len(SourceState{Entries: before}.Changes(SourceState{Entries: after})) != 0 {
		t.Fatal("EnsureInstance changed src/")
	}
	path := filepath.Join(filepath.Dir(srcDir), instanceRel)
	writeFile(t, path, "{broken")
	third, err := r.EnsureInstance(t.Context(), "demo")
	if err != nil || third == "" || third == first {
		t.Fatalf("EnsureInstance over a malformed file = %q, %v", third, err)
	}
	if _, err := r.EnsureInstance(t.Context(), "ghost"); err == nil {
		t.Fatal("expected an error for a missing scenario")
	}
}

// TestInstanceReadsWithoutWriting checks Instance reports the identity
// EnsureInstance wrote, reads a missing or malformed one as none without
// creating anything, and fails for a missing scenario.
func TestInstanceReadsWithoutWriting(t *testing.T) {
	r, srcDir, _ := sourceFixture(t)
	local := filepath.Join(filepath.Dir(srcDir), localRel)
	if got, err := r.Instance(t.Context(), "demo"); err != nil || got != "" {
		t.Fatalf("Instance before any identity = %q, %v", got, err)
	}
	if _, err := os.Stat(local); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Instance created the local area: %v", err)
	}
	want, err := r.EnsureInstance(t.Context(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := r.Instance(t.Context(), "demo"); err != nil || got != want {
		t.Fatalf("Instance = %q, %v; want %q", got, err, want)
	}
	path := filepath.Join(filepath.Dir(srcDir), instanceRel)
	writeFile(t, path, "{broken")
	if got, err := r.Instance(t.Context(), "demo"); err != nil || got != "" {
		t.Fatalf("Instance over a malformed file = %q, %v", got, err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "{broken" {
		t.Fatalf("Instance rewrote the malformed file: %q, %v", data, err)
	}
	if _, err := r.Instance(t.Context(), "ghost"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Instance of a missing scenario = %v", err)
	}
}

// mustScan is ScanSource("demo") that fails the test on error.
func mustScan(t *testing.T, r *Repository) []SourceEntry {
	t.Helper()
	entries, err := r.ScanSource(t.Context(), "demo")
	if err != nil {
		t.Fatalf("ScanSource: %v", err)
	}
	return entries
}

// TestRecreatedScenarioGetsNewInstance checks Create and Import each mint a
// fresh identity, so deleting and re-creating an id never revives the old
// instance's revisions even with identical content.
func TestRecreatedScenarioGetsNewInstance(t *testing.T) {
	root := t.TempDir()
	r := NewRepository(root, t.TempDir(), t.TempDir())
	if err := r.Create(t.Context(), "demo", "Demo", "", "", ""); err != nil {
		t.Fatalf("Create: %v", err)
	}
	first := mustObserve(t, r, "demo")
	if err := r.Delete(t.Context(), "demo"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if err := r.Create(t.Context(), "demo", "Demo", "", "", ""); err != nil {
		t.Fatalf("re-Create: %v", err)
	}
	second := mustObserve(t, r, "demo")
	if first.Instance == second.Instance || first.Revision("e") == second.Revision("e") {
		t.Fatal("re-created scenario kept the old instance identity")
	}

	archive := makeArchive(t, map[string]string{descriptorRel: "id: demo\n"})
	if err := r.Import(t.Context(), "copy", bytes.NewReader(archive), testMaxBytes, testMaxEntries); err != nil {
		t.Fatalf("Import: %v", err)
	}
	if imported := mustObserve(t, r, "copy"); imported.Instance == "" || imported.Instance == second.Instance {
		t.Fatalf("imported instance = %q", imported.Instance)
	}
}

// TestWritesStageOutsideSrc checks atomic writes stage in the local metadata
// area, so no temporary file is ever created inside src/.
func TestWritesStageOutsideSrc(t *testing.T) {
	r, srcDir, _ := sourceFixture(t)
	if err := r.WriteFile(t.Context(), "demo", "files/run.py", "print('v2')\n", testMaxBytes); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if err := r.UploadFile(t.Context(), "demo", "blob.bin", strings.NewReader("data"), testMaxBytes); err != nil {
		t.Fatalf("UploadFile: %v", err)
	}
	for _, e := range mustScan(t, r) {
		if strings.Contains(e.Path, ".tmp-") {
			t.Fatalf("temporary file %q left inside src/", e.Path)
		}
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(srcDir), localTmpRel)); err != nil {
		t.Fatalf("local staging area missing: %v", err)
	}
}

// TestRecoverLocalAndStaging checks the recovery sweeps remove what an
// interrupted operation leaves behind and nothing else.
func TestRecoverLocalAndStaging(t *testing.T) {
	r, srcDir, _ := sourceFixture(t)
	scenarioDir := filepath.Dir(srcDir)
	writeNested(t, filepath.Join(scenarioDir, localTmpRel, ".tmp-x-1"), "partial")
	writeNested(t, filepath.Join(scenarioDir, snapshotsRel, "snap-1", "src", "scenario.yaml"), "id: demo\n")
	if _, err := r.EnsureInstance(t.Context(), "demo"); err != nil {
		t.Fatal(err)
	}
	if err := r.RecoverLocal(t.Context(), "demo", testStores); err != nil {
		t.Fatalf("RecoverLocal: %v", err)
	}
	for _, rel := range []string{localTmpRel, snapshotsRel} {
		if _, err := os.Stat(filepath.Join(scenarioDir, rel)); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("%s survived recovery: %v", rel, err)
		}
	}
	if _, err := os.Stat(filepath.Join(scenarioDir, instanceRel)); err != nil {
		t.Fatalf("recovery removed the instance identity: %v", err)
	}
	if err := r.RecoverLocal(t.Context(), "../escape", testStores); err == nil {
		t.Fatal("expected an error for an invalid id")
	}

	root := filepath.Dir(scenarioDir)
	// Two interrupted stagings Heracles owns: each carries its own marker.
	for _, name := range []string{createStagingPrefix + "x-1", importStagingPrefix + "y-1"} {
		writeNested(t, filepath.Join(root, name, "src", "scenario.yaml"), "id: x\n")
		writeFile(t, filepath.Join(root, name, stagingMarker), name)
	}
	// A marker naming another directory proves nothing.
	writeNested(t, filepath.Join(root, createStagingPrefix+"copied", "src", "scenario.yaml"), "id: c\n")
	writeFile(t, filepath.Join(root, createStagingPrefix+"copied", stagingMarker), createStagingPrefix+"x-1")
	ids, err := r.IDs(t.Context())
	if err != nil || strings.Join(ids, ",") != createStagingPrefix+"copied,demo" {
		t.Fatalf("IDs with staging dirs present = %v, %v", ids, err)
	}
	if err := r.RecoverStaging(t.Context()); err != nil {
		t.Fatalf("RecoverStaging: %v", err)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	var left []string
	for _, e := range entries {
		left = append(left, e.Name())
	}
	if strings.Join(left, ",") != createStagingPrefix+"copied,demo" {
		t.Fatalf("root after RecoverStaging = %v", left)
	}
	if err := NewRepository(filepath.Join(root, "absent"), "", "").RecoverStaging(t.Context()); err != nil {
		t.Fatalf("RecoverStaging of a missing root = %v, want nothing to recover", err)
	}
	if err := NewRepository(filepath.Join(root, "demo", "src", "scenario.yaml"), "", "").RecoverStaging(t.Context()); err == nil {
		t.Fatal("expected an error for a root that is not a directory")
	}
}

// TestSnapshotIsolatedFromLaterWrites checks a snapshot keeps the state it
// was taken at while every kind of Heracles write changes the live tree, and
// that it loads without the shared library.
func TestSnapshotIsolatedFromLaterWrites(t *testing.T) {
	r, srcDir, shared := sourceFixture(t)
	st := mustObserve(t, r, "demo")
	snap, err := r.CreateSnapshot(t.Context(), "demo", st)
	if err != nil {
		t.Fatalf("CreateSnapshot: %v", err)
	}
	defer func() { _ = snap.Remove(t.Context()) }()

	if err := r.WriteFile(t.Context(), "demo", "files/run.py", "print('v2')\n", testMaxBytes); err != nil {
		t.Fatal(err)
	}
	if err := r.RenameFile(t.Context(), "demo", "run.py", "moved.py"); err != nil {
		t.Fatal(err)
	}
	if err := r.SaveMetadata(t.Context(), "demo", "changed", ""); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(shared, "box.yaml"), "runtime: image\nimage: {ref: shared:v2}\n")
	if err := os.Remove(filepath.Join(srcDir, "nodes", "local.yaml")); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(filepath.Join(snap.SrcDir(), "files", "run.py"))
	if err != nil || string(data) != "print('v1')\n" {
		t.Fatalf("snapshot script = %q, %v; want the original", data, err)
	}
	sc, err := NewRepository(t.TempDir(), t.TempDir(), t.TempDir()).LoadSnapshot(t.Context(), snap)
	if err != nil {
		t.Fatalf("LoadSnapshot without any library: %v", err)
	}
	if sc.Description != "" || sc.Nodes[0].Image.Ref != "shared:latest" || sc.Nodes[1].Image.Ref != "local:latest" {
		t.Fatalf("snapshot scenario = %+v", sc)
	}
	if err := snap.Remove(t.Context()); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if err := snap.Remove(t.Context()); err != nil {
		t.Fatalf("second Remove: %v", err)
	}
	if _, err := os.Stat(snap.SrcDir()); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("snapshot survived Remove: %v", err)
	}
}

// TestSnapshotWorkingFilesListsWhatADeployRuns checks the snapshot listing
// holds own files, inlined types and symlinks, refuses an in-place rewrite, and
// stops on cancellation.
func TestSnapshotWorkingFilesListsWhatADeployRuns(t *testing.T) {
	r, srcDir, _ := sourceFixture(t)
	if err := os.Symlink("run.py", filepath.Join(srcDir, "files", "alias.py")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	snap, err := r.CreateSnapshot(t.Context(), "demo", mustObserve(t, r, "demo"))
	if err != nil {
		t.Fatalf("CreateSnapshot: %v", err)
	}
	defer func() { _ = snap.Remove(t.Context()) }()
	files, err := snap.WorkingFiles(context.Background())
	if err != nil {
		t.Fatalf("WorkingFiles: %v", err)
	}
	var got []string
	for _, f := range files {
		got = append(got, f.Path+":"+f.Mode.String())
	}
	want := "files/alias.py:symlink,files/run.py:file,nodes/box.yaml:file,nodes/local.yaml:file,scenario.yaml:file"
	if strings.Join(got, ",") != want {
		t.Fatalf("listing = %v, want %s", got, want)
	}
	link, _ := vcs.HashBlob(strings.NewReader("run.py"), 6)
	script, _ := vcs.HashBlob(strings.NewReader("print('v1')\n"), 12)
	box, _ := vcs.HashBlob(strings.NewReader("runtime: image\nimage: {ref: shared:latest}\n"), 43)
	if files[0].Hash != link || files[1].Hash != script || files[1].Size != 12 || files[2].Hash != box {
		t.Fatalf("listing = %+v", files)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := snap.WorkingFiles(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("WorkingFiles after cancel = %v", err)
	}
	// The live file and the snapshot's share an inode
	appendTo(t, filepath.Join(srcDir, "files", "run.py"), "# in place\n")
	if _, err := snap.WorkingFiles(context.Background()); !errors.Is(err, ErrSourceUnstable) {
		t.Fatalf("WorkingFiles after an in-place edit = %v, want ErrSourceUnstable", err)
	}
}

// TestSnapshotChangedReportsInPlaceRewrites checks Changed reports a
// hard-linked file rewritten in place and a removed one, and stays silent
// for the writes Heracles makes, which replace files by rename.
func TestSnapshotChangedReportsInPlaceRewrites(t *testing.T) {
	r, srcDir, _ := sourceFixture(t)
	snap, err := r.CreateSnapshot(t.Context(), "demo", mustObserve(t, r, "demo"))
	if err != nil {
		t.Fatalf("CreateSnapshot: %v", err)
	}
	defer func() { _ = snap.Remove(t.Context()) }()
	if changed, err := snap.Changed(t.Context()); err != nil || len(changed) != 0 {
		t.Fatalf("Changed of a fresh snapshot = %v, %v", changed, err)
	}
	if err := r.WriteFile(t.Context(), "demo", "files/run.py", "print('v2')\n", testMaxBytes); err != nil {
		t.Fatal(err)
	}
	if changed, err := snap.Changed(t.Context()); err != nil || len(changed) != 0 {
		t.Fatalf("Changed after a Heracles write = %v, %v", changed, err)
	}
	// The live descriptor and the snapshot's share an inode
	appendTo(t, filepath.Join(srcDir, "scenario.yaml"), "# in place\n")
	if err := os.Remove(filepath.Join(snap.SrcDir(), "nodes", "local.yaml")); err != nil {
		t.Fatal(err)
	}
	changed, err := snap.Changed(t.Context())
	if err != nil || strings.Join(changed, ",") != "nodes/local.yaml,scenario.yaml" {
		t.Fatalf("Changed = %v, %v", changed, err)
	}
	// A snapshot directory that cannot be read is an error, not a change
	if os.Geteuid() == 0 {
		return
	}
	nodes := filepath.Join(snap.SrcDir(), "nodes")
	if err := os.Chmod(nodes, 0); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(nodes, 0o750) }()
	if _, err := snap.Changed(t.Context()); err == nil {
		t.Fatal("Changed read through an unreadable directory")
	}
}

// TestSnapshotDoesNotChangeRevision checks creating and removing a snapshot
// -- hard links, which update the linked files' change time -- leaves the
// source revision unchanged.
func TestSnapshotDoesNotChangeRevision(t *testing.T) {
	r, _, _ := sourceFixture(t)
	before := mustObserve(t, r, "demo")
	snap, err := r.CreateSnapshot(t.Context(), "demo", before)
	if err != nil {
		t.Fatalf("CreateSnapshot: %v", err)
	}
	during := mustObserve(t, r, "demo")
	if err := snap.Remove(t.Context()); err != nil {
		t.Fatal(err)
	}
	after := mustObserve(t, r, "demo")
	if ch := before.Changes(during); len(ch) != 0 {
		t.Fatalf("snapshot creation changed the source state: %v", ch)
	}
	if ch := before.Changes(after); len(ch) != 0 {
		t.Fatalf("snapshot removal changed the source state: %v", ch)
	}
}

// TestSnapshotRejectsStateMismatch checks a file that changed between the
// scan and the snapshot, or a dependency that changed, abandons the snapshot
// with ErrSourceUnstable and leaves nothing behind.
func TestSnapshotRejectsStateMismatch(t *testing.T) {
	r, srcDir, shared := sourceFixture(t)
	st := mustObserve(t, r, "demo")
	appendTo(t, filepath.Join(srcDir, "files", "run.py"), "# in place\n")
	if _, err := r.CreateSnapshot(t.Context(), "demo", st); !errors.Is(err, ErrSourceUnstable) {
		t.Fatalf("CreateSnapshot after an in-place edit = %v, want ErrSourceUnstable", err)
	}
	st = mustObserve(t, r, "demo")
	if err := os.Remove(filepath.Join(srcDir, "files", "run.py")); err != nil {
		t.Fatal(err)
	}
	if _, err := r.CreateSnapshot(t.Context(), "demo", st); !errors.Is(err, ErrSourceUnstable) {
		t.Fatalf("CreateSnapshot after a removal = %v, want ErrSourceUnstable", err)
	}
	st = mustObserve(t, r, "demo")
	appendTo(t, filepath.Join(shared, "box.yaml"), "# changed\n")
	if _, err := r.CreateSnapshot(t.Context(), "demo", st); !errors.Is(err, ErrSourceUnstable) {
		t.Fatalf("CreateSnapshot after a shared-type edit = %v, want ErrSourceUnstable", err)
	}
	left, err := os.ReadDir(filepath.Join(filepath.Dir(srcDir), snapshotsRel))
	if err != nil || len(left) != 0 {
		t.Fatalf("abandoned snapshots left behind: %v, %v", left, err)
	}
}

// TestSnapshotRejectsUnsupportedEntries checks a FIFO in src/ and a type
// that resolves nowhere both refuse the snapshot.
func TestSnapshotRejectsUnsupportedEntries(t *testing.T) {
	r, srcDir, _ := sourceFixture(t)
	if err := syscall.Mkfifo(filepath.Join(srcDir, "files", "pipe"), 0o600); err != nil {
		t.Skipf("mkfifo unavailable: %v", err)
	}
	if _, err := r.CreateSnapshot(t.Context(), "demo", mustObserve(t, r, "demo")); err == nil {
		t.Fatal("expected an error snapshotting a FIFO")
	}
	if err := os.Remove(filepath.Join(srcDir, "files", "pipe")); err != nil {
		t.Fatal(err)
	}
	st := mustObserve(t, r, "demo")
	st.Dependencies = append(st.Dependencies, TypeDependency{TypeID: "ghost"})
	if _, err := r.CreateSnapshot(t.Context(), "demo", st); err == nil || !strings.Contains(err.Error(), "ghost") {
		t.Fatalf("CreateSnapshot with an unresolved type = %v", err)
	}
	if _, err := r.CreateSnapshot(t.Context(), "ghost", SourceState{}); err == nil {
		t.Fatal("expected an error snapshotting a missing scenario")
	}
}

// TestCopyVerified checks the copy fallback reproduces content and
// permissions and refuses a source that is not the observed file.
func TestCopyVerified(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "a.sh")
	writeFile(t, source, "#!/bin/sh\n")
	if err := os.Chmod(source, 0o755); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(source)
	if err != nil {
		t.Fatal(err)
	}
	observed := stampOf(info)
	target := filepath.Join(dir, "b.sh")
	stamp, err := copyVerified(source, target, observed)
	if err != nil {
		t.Fatalf("copyVerified: %v", err)
	}
	data, _ := os.ReadFile(target)
	if string(data) != "#!/bin/sh\n" || stamp.Mode.Perm() != 0o755 || stamp.Inode == observed.Inode {
		t.Fatalf("copy = %q, %+v", data, stamp)
	}
	stale := observed
	stale.Size++
	if _, err := copyVerified(source, filepath.Join(dir, "c.sh"), stale); !errors.Is(err, ErrSourceUnstable) {
		t.Fatalf("copyVerified with a stale stamp = %v, want ErrSourceUnstable", err)
	}
	if _, err := copyVerified(filepath.Join(dir, "absent"), filepath.Join(dir, "d.sh"), observed); !errors.Is(err, ErrSourceUnstable) {
		t.Fatalf("copyVerified of a vanished source = %v, want ErrSourceUnstable", err)
	}
	if _, err := copyVerified(source, target, observed); err == nil {
		t.Fatal("expected an error copying over an existing target")
	}
}

// TestLinkOrCopy checks a vanished source is reported as unstable and a
// replaced one is caught by the inode check.
func TestLinkOrCopy(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "a")
	writeFile(t, source, "one")
	info, err := os.Lstat(source)
	if err != nil {
		t.Fatal(err)
	}
	observed := stampOf(info)
	if _, err := linkOrCopy(filepath.Join(dir, "absent"), filepath.Join(dir, "x"), observed); !errors.Is(err, ErrSourceUnstable) {
		t.Fatalf("linkOrCopy of a vanished source = %v", err)
	}
	if err := os.Remove(source); err != nil {
		t.Fatal(err)
	}
	writeFile(t, source, "two")
	if _, err := linkOrCopy(source, filepath.Join(dir, "y"), observed); !errors.Is(err, ErrSourceUnstable) {
		t.Fatalf("linkOrCopy of a replaced source = %v, want ErrSourceUnstable", err)
	}
}

// TestExportDetectsInPlaceChange checks a file rewritten in place through
// the shared inode after the snapshot was taken fails the stream instead of
// producing a mixed archive, and that closing still removes the snapshot.
func TestExportDetectsInPlaceChange(t *testing.T) {
	r, srcDir, _ := sourceFixture(t)
	snap, err := r.CreateSnapshot(t.Context(), "demo", mustObserve(t, r, "demo"))
	if err != nil {
		t.Fatalf("CreateSnapshot: %v", err)
	}
	appendTo(t, filepath.Join(srcDir, "files", "run.py"), "# in place\n")
	rc, err := r.ExportSnapshot(t.Context(), snap, false)
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	if _, err := io.Copy(io.Discard, rc); !errors.Is(err, ErrSourceUnstable) {
		t.Fatalf("export stream = %v, want ErrSourceUnstable", err)
	}
	if err := rc.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := os.Stat(snap.SrcDir()); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("snapshot survived Close: %v", err)
	}
}

// TestExportExcludesLocalMetadata checks the archive carries src/ only: no
// instance identity, staging, or snapshot of the local metadata area.
func TestExportExcludesLocalMetadata(t *testing.T) {
	r, _, _ := sourceFixture(t)
	if err := r.WriteFile(t.Context(), "demo", "files/run.py", "print('v2')\n", testMaxBytes); err != nil {
		t.Fatal(err)
	}
	rc, err := exportForTest(r, "demo")
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	for name := range readArchive(t, rc) {
		if !strings.HasPrefix(name, "src/") || strings.Contains(name, localRel) {
			t.Fatalf("archive entry %q is outside src/", name)
		}
	}
}

// TestDownloadFileDetectsInPlaceChange checks a download stream ends in
// ErrSourceUnstable, not a clean EOF, when the file is rewritten in place
// while it is read, and a clean EOF otherwise.
func TestDownloadFileDetectsInPlaceChange(t *testing.T) {
	r, srcDir, _ := sourceFixture(t)
	rc, err := r.DownloadFile(t.Context(), "demo", "run.py")
	if err != nil {
		t.Fatalf("DownloadFile: %v", err)
	}
	if _, err := io.ReadAll(rc); err != nil {
		t.Fatalf("clean download: %v", err)
	}
	_ = rc.Close()

	rc, err = r.DownloadFile(t.Context(), "demo", "run.py")
	if err != nil {
		t.Fatalf("DownloadFile: %v", err)
	}
	defer func() { _ = rc.Close() }()
	appendTo(t, filepath.Join(srcDir, "files", "run.py"), "# in place\n")
	if _, err := io.ReadAll(rc); !errors.Is(err, ErrSourceUnstable) {
		t.Fatalf("download after an in-place edit = %v, want ErrSourceUnstable", err)
	}
}

// appendTo appends text to path in place, keeping its inode.
func appendTo(t *testing.T, path, text string) {
	t.Helper()
	// #nosec G304 -- test fixture path.
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(text); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

// writeNested writes body to path, creating its parent directories.
func writeNested(t *testing.T, path, body string) {
	t.Helper()
	mustMkdir(t, filepath.Dir(path))
	writeFile(t, path, body)
}

// TestScenarioNamedLikeStagingIsKept checks a scenario whose id merely
// starts with a staging prefix is created, listed, and survives the startup
// recovery: only marked directories are staging.
func TestScenarioNamedLikeStagingIsKept(t *testing.T) {
	root := t.TempDir()
	r := NewRepository(root, t.TempDir(), t.TempDir())
	for _, id := range []string{".create-lab", ".import-lab"} {
		if err := r.Create(t.Context(), id, "Lab", "", "", ""); err != nil {
			t.Fatalf("Create(%q): %v", id, err)
		}
		if _, err := os.Stat(filepath.Join(root, id, stagingMarker)); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("published scenario %q kept its staging marker: %v", id, err)
		}
	}
	if err := r.RecoverStaging(t.Context()); err != nil {
		t.Fatal(err)
	}
	ids, err := r.IDs(t.Context())
	if err != nil || strings.Join(ids, ",") != ".create-lab,.import-lab" {
		t.Fatalf("IDs after recovery = %v, %v", ids, err)
	}
}

// TestFailedPublicationLeavesNoStaging checks a Create refused at
// publication removes its whole staging directory.
func TestFailedPublicationLeavesNoStaging(t *testing.T) {
	root := t.TempDir()
	r := NewRepository(root, t.TempDir(), t.TempDir())
	st, err := r.newStaging(createStagingPrefix, "demo")
	if err != nil {
		t.Fatal(err)
	}
	if !r.isOwnedStaging(filepath.Base(st.path)) {
		t.Fatal("a fresh staging directory is not recognized as owned")
	}
	mustMkdir(t, filepath.Join(root, "demo"))
	if err := st.publish(t.Context(), r, "demo"); !errors.Is(err, ErrExists) {
		t.Fatalf("publish over an existing id = %v, want ErrExists", err)
	}
	st.discard()
	entries, _ := os.ReadDir(root)
	if len(entries) != 1 || entries[0].Name() != "demo" {
		t.Fatalf("root after a refused publication = %v", entries)
	}
	if _, err := NewRepository(filepath.Join(root, "absent"), "", "").newStaging(createStagingPrefix, "x"); err == nil {
		t.Fatal("expected an error staging under a missing root")
	}
}

// TestFailedWritesLeaveNoDirectories checks an oversized upload or script
// write to a path under new directories leaves src/ exactly as it was: the
// size is checked on the staged payload before any parent is created.
func TestFailedWritesLeaveNoDirectories(t *testing.T) {
	r, _, _ := sourceFixture(t)
	before := mustScan(t, r)
	if err := r.UploadFile(t.Context(), "demo", "new/deep/big.bin", strings.NewReader("too large"), 3); err == nil {
		t.Fatal("expected the oversized upload to fail")
	}
	if err := r.WriteFile(t.Context(), "demo", "files/other/deep/x.py", "too large", 3); err == nil {
		t.Fatal("expected the oversized write to fail")
	}
	after := mustScan(t, r)
	if ch := (SourceState{Entries: before}).Changes(SourceState{Entries: after}); len(ch) != 0 {
		t.Fatalf("failed writes changed src/: %v", ch)
	}
}

// TestPublishStagedRemovesCreatedParents checks a publication that fails
// after creating parent directories removes exactly those directories, and a
// successful one creates them.
func TestPublishStagedRemovesCreatedParents(t *testing.T) {
	dir := t.TempDir()
	tree := filepath.Join(dir, "tree")
	mustMkdir(t, filepath.Join(tree, "a"))
	root, err := os.OpenRoot(tree)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	if err := publishStaged(root, filepath.Join(dir, "missing"), filepath.Join("a", "b", "c", "file")); err == nil {
		t.Fatal("expected publishing a missing staged file to fail")
	}
	if _, err := os.Stat(filepath.Join(tree, "a", "b")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("parent created for a failed publication survived: %v", err)
	}
	if _, err := os.Stat(filepath.Join(tree, "a")); err != nil {
		t.Fatalf("pre-existing parent removed: %v", err)
	}
	staged := filepath.Join(dir, "staged")
	writeFile(t, staged, "x")
	if err := publishStaged(root, staged, filepath.Join("c", "d", "file")); err != nil {
		t.Fatalf("publishStaged: %v", err)
	}
	if data, _ := os.ReadFile(filepath.Join(tree, "c", "d", "file")); string(data) != "x" {
		t.Fatalf("published content = %q", data)
	}
	// A parent path occupied by a file cannot be created.
	if _, err := mkdirParents(root, filepath.Join("c", "d", "file", "child", "file")); err == nil {
		t.Fatal("expected creating a directory under a file to fail")
	}
}

// TestOperationsTraceThroughTheContextLogger checks the repository traces its
// I/O through the logger ctx carries, with the scenario it touched.
func TestOperationsTraceThroughTheContextLogger(t *testing.T) {
	r, _, _ := sourceFixture(t)
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: logging.LevelTrace}))
	ctx := logging.IntoContext(t.Context(), logger)
	if _, err := r.ScanSource(ctx, "demo"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.ReadFile(ctx, "demo", "files/run.py"); err != nil {
		t.Fatal(err)
	}
	snap, err := r.CreateSnapshot(ctx, "demo", mustObserve(t, r, "demo"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := snap.Changed(ctx); err != nil {
		t.Fatal(err)
	}
	if err := snap.Remove(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := ListRecoveries(ctx, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`msg="sources scanned" scenario_id=demo entries=`,
		`msg="read scenario file" scenario_id=demo path=files/run.py`,
		`msg="snapshot changes checked" scenario_id=demo changed=0`,
		`msg="remove snapshot" scenario_id=demo`,
		`msg="list recovery archives"`,
	} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("trace output lacks %q:\n%s", want, buf.String())
		}
	}
}
