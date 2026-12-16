package vcs

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"heracles/backend/domain/scenario/storage"
	domainvcs "heracles/backend/domain/vcs"
)

func TestGitignoreFiltersNewFilesButKeepsTrackedChanges(t *testing.T) {
	for _, scenarioPath := range []string{".", "scenarios/plant"} {
		t.Run(scenarioPath, func(t *testing.T) {
			f := newFixture(t)
			prefix := domainvcs.SrcPrefix(scenarioPath)
			files := map[string]string{
				".gitignore":                  "*.log\n*.tmp\n__pycache__/\n",
				prefix + "/scenario.yaml":     "id: remote\nnodes: []\n",
				prefix + "/files/tracked.log": "tracked\n",
				prefix + "/files/deleted.log": "tracked\n",
				prefix + "/.gitignore":        "!keep.log\n",
			}
			path, head := f.bareSource("source.git", files)
			_, err := f.svc.ImportScenario(context.Background(), ImportRequest{RepositoryPath: path, Branch: "main", ScenarioPath: scenarioPath, ScenarioID: "local"})
			if err != nil {
				t.Fatal(err)
			}
			// The imported tracked logs remain present despite the rules.
			writeFile(t, f.src("local", "files/tracked.log"), "changed\n")
			if err := os.Remove(f.src("local", "files/deleted.log")); err != nil {
				t.Fatal(err)
			}
			writeFile(t, f.src("local", "files/drop.log"), "private local\n")
			writeFile(t, f.src("local", "files/keep.log"), "included\n")
			writeFile(t, f.src("local", "__pycache__/large.pyc"), strings.Repeat("x", int(f.cfg.VCS.SubtreeMaxFileBytes)+1))
			if err := os.Symlink("/does/not/exist", f.src("local", "files/link.tmp")); err != nil {
				t.Fatal(err)
			}
			st := f.status("local")
			if len(st.Changes) != 3 {
				t.Fatalf("changes = %+v", st.Changes)
			}
			prep, err := f.prepare("local")
			if err != nil {
				t.Fatal(err)
			}
			res, err := f.svc.Commit(context.Background(), "local", prep.ID, "versioned only", author)
			if err != nil {
				t.Fatal(err)
			}
			store, err := f.svc.openStore(t.Context(), "local")
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = store.Close() }()
			entries, err := store.ListTree(res.Commit.Hash, prefix)
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range entries {
				if strings.Contains(e.Path, "drop.log") || strings.Contains(e.Path, "large.pyc") || strings.Contains(e.Path, "link.tmp") || strings.Contains(e.Path, "deleted.log") {
					t.Fatalf("unexpected committed path %q", e.Path)
				}
			}
			if st := f.status("local"); len(st.Changes) != 0 {
				t.Fatalf("dirty after commit: %+v", st.Changes)
			}
			if _, err := f.prepare("local"); !errors.Is(err, ErrNothingToCommit) {
				t.Fatalf("ignored files offered for commit: %v", err)
			}
			// Uncommitted ignore edits change inclusion immediately.
			writeFile(t, f.src("local", ".gitignore"), "!keep.log\n!drop.log\n")
			if st := f.status("local"); len(st.Changes) != 2 {
				t.Fatalf("working ignore rules not used: %+v", st.Changes)
			}
			if err := os.Remove(f.src("local", ".gitignore")); err != nil {
				t.Fatal(err)
			}
			if st := f.status("local"); len(st.Changes) != 1 || st.Changes[0].Path != ".gitignore" {
				t.Fatalf("deleted ignore still applied: %+v", st.Changes)
			}
			if head == res.Commit.Hash {
				t.Fatal("commit did not advance")
			}
		})
	}
}

func TestGitignorePreservesLocalFilesOnBranchSwitchAndRefusesCollisions(t *testing.T) {
	f := newFixture(t)
	path, head := f.bareSource("source.git", map[string]string{".gitignore": "cache/\n", "src/scenario.yaml": "id: remote\nnodes: []\n", "src/files/run.py": "v1\n"})
	_, err := f.svc.ImportScenario(context.Background(), ImportRequest{RepositoryPath: path, Branch: "main", ScenarioPath: ".", ScenarioID: "local"})
	if err != nil {
		t.Fatal(err)
	}
	st := f.status("local")
	if _, err := f.svc.CreateBranch(context.Background(), "local", st.Revision, st.Binding.State, "work", FromCurrent); err != nil {
		t.Fatal(err)
	}
	writeFile(t, f.src("local", "files/run.py"), "work\n")
	prep, err := f.prepare("local")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Commit(context.Background(), "local", prep.ID, "work", author); err != nil {
		t.Fatal(err)
	}
	writeFile(t, f.src("local", "cache/local.txt"), "keep me\n")
	if err := os.Symlink("missing", f.src("local", "cache/link")); err != nil {
		t.Fatal(err)
	}
	st = f.status("local")
	if _, err := f.svc.SwitchBranch(context.Background(), "local", st.Revision, st.Binding.State, "main"); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(f.src("local", "cache/local.txt")); string(data) != "keep me\n" {
		t.Fatalf("ignored file lost: %q", data)
	}
	if link, err := os.Readlink(f.src("local", "cache/link")); err != nil || link != "missing" {
		t.Fatalf("ignored link lost: %q, %v", link, err)
	}
	if data, _ := os.ReadFile(f.src("local", "files/run.py")); string(data) != "v1\n" {
		t.Fatalf("tracked file not switched: %q", data)
	}
	store, err := f.svc.openStore(t.Context(), "local")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	hash, err := store.WriteBlob(strings.NewReader("incoming\n"), 9)
	if err != nil {
		t.Fatal(err)
	}
	base, err := store.TreeOf(head)
	if err != nil {
		t.Fatal(err)
	}
	tree, err := store.ReplaceSubtree(base, "src/cache", []domainvcs.FileSpec{{Path: "local.txt", Mode: domainvcs.ModeRegular, Hash: hash}})
	if err != nil {
		t.Fatal(err)
	}
	commit, err := store.WriteCommit(tree, []string{head}, domainvcs.Signature{Name: author.Name, Email: author.Email, When: f.clock}, "collision")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.CreateBranch("collision", commit); err != nil {
		t.Fatal(err)
	}
	st = f.status("local")
	_, err = f.svc.SwitchBranch(context.Background(), "local", st.Revision, st.Binding.State, "collision")
	if !errors.Is(err, ErrDirtySources) {
		t.Fatalf("collision accepted: %v", err)
	}
	if now := f.status("local"); now.Binding.State != st.Binding.State || now.Current.Hash != head {
		t.Fatalf("refused switch moved state: %+v", now)
	}
	if data, _ := os.ReadFile(f.src("local", "cache/local.txt")); string(data) != "keep me\n" {
		t.Fatal("collision overwrote local file")
	}
}

// TestGitignoreLevelsOrdersByDepth checks a root .gitignore comes before a
// deeper one even when the deeper directory sorts first.
func TestGitignoreLevelsOrdersByDepth(t *testing.T) {
	entries := []storage.SourceEntry{
		{Path: "-tmp/.gitignore", Kind: storage.EntryFile},
		{Path: ".gitignore", Kind: storage.EntryFile},
		{Path: "files/a.py", Kind: storage.EntryFile},
		{Path: "files", Kind: storage.EntryDir},
		{Path: "a/b/.gitignore", Kind: storage.EntryFile},
	}
	levels := gitignoreLevels(entries)
	if len(levels) != 3 || len(levels[0]) != 1 || levels[0][0].Path != ".gitignore" ||
		len(levels[1]) != 1 || levels[1][0].Path != "-tmp/.gitignore" || levels[2][0].Path != "a/b/.gitignore" {
		t.Fatalf("levels = %+v", levels)
	}
}
