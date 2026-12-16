package vcs

import (
	"context"
	"os"
	"strings"
	"testing"

	"heracles/backend/domain/scenario/storage"
	domainvcs "heracles/backend/domain/vcs"
)

// provenance snapshots scenario id under its lock, as a deploy does, and
// returns the snapshot's provenance.
func (f *fixture) provenance(ctx context.Context, id string) (domainvcs.Provenance, error) {
	f.t.Helper()
	var p domainvcs.Provenance
	_, err := f.coord.Snapshot(ctx, id, func(snap *storage.Snapshot) error {
		defer func() { _ = snap.Remove(context.Background()) }()
		var err error
		p, err = f.svc.SnapshotProvenance(ctx, id, snap)
		return err
	})
	return p, err
}

// treeOf is the tree id of files given as path to content, a .sh file
// executable as commitTo records it.
func treeOf(t *testing.T, files map[string]string) string {
	t.Helper()
	specs := make([]domainvcs.FileSpec, 0, len(files))
	for p, content := range files {
		h, err := domainvcs.HashBlob(strings.NewReader(content), int64(len(content)))
		if err != nil {
			t.Fatal(err)
		}
		mode := domainvcs.ModeRegular
		if strings.HasSuffix(p, ".sh") {
			mode = domainvcs.ModeExecutable
		}
		specs = append(specs, domainvcs.FileSpec{Path: p, Mode: mode, Hash: h})
	}
	tree, err := domainvcs.HashTree(specs)
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

func TestSnapshotProvenanceOfAnUnlinkedScenario(t *testing.T) {
	f := newFixture(t)
	yaml := "id: local\nnodes:\n  - {name: a, type: box}\n"
	writeFile(t, f.src("local", "scenario.yaml"), yaml)
	p, err := f.provenance(context.Background(), "local")
	if err != nil {
		t.Fatalf("SnapshotProvenance: %v", err)
	}
	// The shared type the deploy inlines is part of what it runs
	want := treeOf(t, map[string]string{"scenario.yaml": yaml, "nodes/box.yaml": "runtime: image\nimage: {ref: shared:latest}\n"})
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
	// The tree is what the deploy runs: the committed sources plus the
	// shared type, which lives outside the repository
	files := map[string]string{"nodes/box.yaml": "runtime: image\nimage: {ref: shared:latest}\n"}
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
