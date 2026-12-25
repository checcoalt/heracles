package vcs

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"heracles/backend/domain/scenario/storage"
	domainvcs "heracles/backend/domain/vcs"
	"heracles/backend/orchestration/sources"
)

// provenance snapshots scenario id, as a deploy does, and returns the snapshot's
// provenance; meanwhile, when given, runs between the two.
func (f *fixture) provenance(ctx context.Context, id string, meanwhile ...func()) (domainvcs.Provenance, error) {
	f.t.Helper()
	var snap *storage.Snapshot
	revision, err := f.coord.Snapshot(ctx, id, func(s *storage.Snapshot) error {
		snap = s
		return nil
	})
	if err != nil {
		return domainvcs.Provenance{}, err
	}
	defer snap.Remove(context.Background())
	for _, do := range meanwhile {
		do()
	}
	return f.svc.SnapshotProvenance(ctx, id, revision, snap)
}

// treeOf is the tree id of files given as path to content, a .sh file
// executable as commitTo records it.
func treeOf(t *testing.T, files map[string]string) string {
	t.Helper()
	specs := make([]domainvcs.TreeEntry, 0, len(files))
	for p, content := range files {
		h, err := domainvcs.HashBlob(strings.NewReader(content), int64(len(content)))
		if err != nil {
			t.Fatal(err)
		}
		mode := domainvcs.ModeRegular
		if strings.HasSuffix(p, ".sh") {
			mode = domainvcs.ModeExecutable
		}
		specs = append(specs, domainvcs.TreeEntry{Path: p, Mode: mode, Hash: h})
	}
	tree, err := domainvcs.HashTree(specs)
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

func TestSnapshotProvenanceOfAnUnlinkedScenario(t *testing.T) {
	f := newFixture(t)
	yaml := "nodes:\n  - {name: a, image: box:1}\n"
	writeFile(t, f.src("local", "scenario.yaml"), yaml)
	p, err := f.provenance(context.Background(), "local")
	if err != nil {
		t.Fatalf("SnapshotProvenance: %v", err)
	}
	want := treeOf(t, map[string]string{"scenario.yaml": yaml})
	if p != (domainvcs.Provenance{Tree: want}) {
		t.Fatalf("provenance = %+v, want tree %s and no commit", p, want)
	}
	// The same content observed again has the same tree
	again, err := f.provenance(context.Background(), "local")
	if err != nil || again != p {
		t.Fatalf("second provenance = %+v, %v; want %+v", again, err, p)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := f.provenance(ctx, "local"); err == nil {
		t.Fatal("provenance computed after cancellation")
	}
}

func TestSnapshotProvenanceOfALinkedScenario(t *testing.T) {
	f := newFixture(t)
	path, _ := f.bareSource("lab.git", repoFiles)
	f.importPlant("plant", path)
	ctx := context.Background()
	st := f.status("plant")

	p, err := f.provenance(ctx, "plant")
	if err != nil {
		t.Fatalf("SnapshotProvenance: %v", err)
	}
	if p.Commit != st.Current.Hash || !p.Clean {
		t.Fatalf("provenance = %+v, want clean at %s", p, st.Current.Hash)
	}
	// The tree is what the deploy runs: the committed sources
	files := map[string]string{}
	for rel, content := range repoFiles {
		if src, ok := strings.CutPrefix(rel, "scenarios/plant/src/"); ok {
			files[src] = content
		}
	}
	if want := treeOf(t, files); p.Tree != want {
		t.Fatalf("tree = %s, want %s", p.Tree, want)
	}

	// An edit leaves the commit and makes the sources dirty and the tree new
	writeFile(t, f.src("plant", "files/run.py"), "print('v2')\n")
	edited, err := f.provenance(ctx, "plant")
	if err != nil {
		t.Fatalf("SnapshotProvenance after an edit: %v", err)
	}
	if edited.Commit != p.Commit || edited.Clean || edited.Tree == p.Tree {
		t.Fatalf("provenance after an edit = %+v, before %+v", edited, p)
	}
}

// TestSnapshotProvenanceOfSourcesEditedSince checks sources edited after the
// snapshot are not compared with the commit in its place: the tree is still the
// snapshot's, and the rest an error.
func TestSnapshotProvenanceOfSourcesEditedSince(t *testing.T) {
	f := newFixture(t)
	path, _ := f.bareSource("lab.git", repoFiles)
	f.importPlant("plant", path)
	before, err := f.provenance(t.Context(), "plant")
	if err != nil {
		t.Fatal(err)
	}
	p, err := f.provenance(t.Context(), "plant", func() {
		if err := os.Remove(f.src("plant", "files/run.py")); err != nil {
			t.Fatal(err)
		}
		writeFile(t, f.src("plant", "files/run.py"), "print('v2')\n")
	})
	if !errors.Is(err, sources.ErrStaleRevision) || p != (domainvcs.Provenance{Tree: before.Tree}) {
		t.Fatalf("provenance = %+v, %v; want the snapshot's tree %s alone and ErrStaleRevision", p, err, before.Tree)
	}
}

func TestSnapshotProvenanceRefusesAMissingStorage(t *testing.T) {
	f := newFixture(t)
	path, _ := f.bareSource("lab.git", repoFiles)
	f.importPlant("plant", path)
	repoDir, err := f.repo.GitRepositoryDir(t.Context(), "plant")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(repoDir); err != nil {
		t.Fatal(err)
	}
	// A binding without its storage is not an unlinked scenario
	if p, err := f.provenance(context.Background(), "plant"); err == nil {
		t.Fatalf("provenance = %+v without the private storage", p)
	}
}
