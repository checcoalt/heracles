package vcs

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"heracles/backend/adapters/gitstore"
	"heracles/backend/orchestration/management"
	"heracles/backend/orchestration/sources"
)

func TestImportFromBareRepository(t *testing.T) {
	f := newFixture(t)
	path, head := f.bareSource("lab.git", repoFiles)
	before := dirDigest(t, path)

	info, err := f.svc.InspectRepository(context.Background(), "lab.git")
	if err != nil || !info.Bare || info.Head != "main" || len(info.Branches) != 1 || info.Path != path || len(info.Roots) != 1 {
		t.Fatalf("InspectRepository = %+v, %v", info, err)
	}
	roots, err := f.svc.InspectRepository(context.Background(), "")
	if err != nil || len(roots.Repositories) != 1 || roots.Repositories[0] != path {
		t.Fatalf("InspectRepository(roots) = %+v, %v", roots, err)
	}
	entries, err := f.svc.ListRepositoryScenarios(context.Background(), path, "main")
	if err != nil || len(entries) != 1 || entries[0] != "scenarios/plant" {
		t.Fatalf("ListRepositoryScenarios = %+v, %v", entries, err)
	}

	res := f.importPlant("plant", path)
	if res.Revision == "" || res.Binding.Path != "scenarios/plant" || res.Binding.BaseBranch != "main" || res.Binding.WorkBranch != "" || res.Binding.State == "" {
		t.Fatalf("import result = %+v", res)
	}
	if data, _ := os.ReadFile(f.src("plant", "files/run.py")); string(data) != "print('v1')\n" {
		t.Fatalf("imported file = %q", data)
	}
	if info, err := os.Stat(f.src("plant", "files/tool.sh")); err != nil || info.Mode().Perm()&0o111 == 0 {
		t.Fatalf("executable bit lost: %v %v", info, err)
	}
	if _, err := f.repo.Load(t.Context(), "plant"); err != nil {
		t.Fatalf("imported scenario does not load: %v", err)
	}
	st := f.status("plant")
	if !st.Linked || st.Revision != res.Revision || st.Base.Hash != head || st.Current.Hash != head || len(st.Changes) != 0 {
		t.Fatalf("status after import = %+v", st)
	}
	if dirDigest(t, path) != before {
		t.Fatal("the source repository changed")
	}
	// The private storage stands alone: remove the source and keep working.
	if err := os.RemoveAll(path); err != nil {
		t.Fatal(err)
	}
	if st := f.status("plant"); st.Current.Hash != head {
		t.Fatalf("status without the source = %+v", st)
	}
	log, err := f.svc.History(context.Background(), "plant", "", 0)
	if err != nil || len(log) != 1 || log[0].Hash != head || log[0].Message != "initial\n" {
		t.Fatalf("History = %+v, %v", log, err)
	}
	// No storage, journal, or binding under src/, dist/, or var/.
	for _, rel := range []string{".heracles", ".git", "binding.json"} {
		if _, err := os.Lstat(f.src("plant", rel)); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("%s leaked into src/", rel)
		}
	}
}

func TestImportFromWorktreeReadsCommittedStateOnly(t *testing.T) {
	f := newFixture(t)
	// A working-tree repository: replicate the bare fixture's history into a
	// .git directory and add an uncommitted edit beside it.
	bare, head := f.bareSource("origin.git", repoFiles)
	wt := filepath.Join(f.repos, "checkout")
	if err := os.MkdirAll(wt, 0o750); err != nil {
		t.Fatal(err)
	}
	if _, err := gitstore.Replicate(context.Background(), bare, filepath.Join(wt, ".git"), []string{"main"}, gitstore.ReplicationLimits{MaxObjects: 1000, MaxBytes: 1 << 20}); err != nil {
		t.Fatal(err)
	}
	// A .git replicated as bare says so in its config; a real checkout's
	// does not. Rewrite it as a working-tree repository.
	writeFile(t, filepath.Join(wt, ".git", "config"), "[core]\n\tbare = false\n")
	writeFile(t, filepath.Join(wt, "scenarios", "plant", "src", "files", "run.py"), "print('uncommitted')\n")

	info, err := f.svc.InspectRepository(context.Background(), wt)
	if err != nil || info.Bare {
		t.Fatalf("InspectRepository(worktree) = %+v, %v", info, err)
	}
	res := f.importPlant("plant", wt)
	if data, _ := os.ReadFile(f.src("plant", "files/run.py")); string(data) != "print('v1')\n" {
		t.Fatalf("uncommitted working-tree content was imported: %q", data)
	}
	if st := f.status("plant"); st.Current.Hash != head || st.Revision != res.Revision {
		t.Fatalf("status = %+v", st)
	}
}

func TestImportRefusals(t *testing.T) {
	f := newFixture(t)
	path, _ := f.bareSource("lab.git", repoFiles)
	ctx := context.Background()
	f.importPlant("plant", path)
	req := ImportRequest{RepositoryPath: path, Branch: "main", ScenarioPath: "scenarios/plant", ScenarioID: "plant"}
	if _, err := f.svc.ImportScenario(ctx, req); !errors.Is(err, management.ErrScenarioExists) {
		t.Fatalf("existing id = %v, want ErrScenarioExists", err)
	}
	cases := map[string]struct {
		req  ImportRequest
		want error
	}{
		"outside roots":   {ImportRequest{RepositoryPath: t.TempDir(), Branch: "main", ScenarioPath: "scenarios/plant", ScenarioID: "x1"}, ErrRepositoryRootDenied},
		"relative escape": {ImportRequest{RepositoryPath: "../etc", Branch: "main", ScenarioPath: "scenarios/plant", ScenarioID: "x2"}, ErrRepositoryRootDenied},
		"missing repo":    {ImportRequest{RepositoryPath: "nope.git", Branch: "main", ScenarioPath: "scenarios/plant", ScenarioID: "x3"}, ErrRepositoryUnsupported},
		"missing branch":  {ImportRequest{RepositoryPath: path, Branch: "dev", ScenarioPath: "scenarios/plant", ScenarioID: "x4"}, ErrBranchNotFound},
		"invalid branch":  {ImportRequest{RepositoryPath: path, Branch: "bad name", ScenarioPath: "scenarios/plant", ScenarioID: "x5"}, ErrInvalidBranchName},
		"invalid path":    {ImportRequest{RepositoryPath: path, Branch: "main", ScenarioPath: "../plant", ScenarioID: "x6"}, ErrInvalidScenarioPath},
		"no scenario":     {ImportRequest{RepositoryPath: path, Branch: "main", ScenarioPath: "other", ScenarioID: "x7"}, ErrScenarioNotInTarget},
		"invalid id":      {ImportRequest{RepositoryPath: path, Branch: "main", ScenarioPath: "scenarios/plant", ScenarioID: "../x"}, nil},
	}
	for name, c := range cases {
		_, err := f.svc.ImportScenario(ctx, c.req)
		if err == nil || (c.want != nil && !errors.Is(err, c.want)) {
			t.Fatalf("%s: %v, want %v", name, err, c.want)
		}
	}
	// A shallow source is refused.
	writeFile(t, filepath.Join(path, "shallow"), "x\n")
	if _, err := f.svc.ImportScenario(ctx, ImportRequest{RepositoryPath: path, Branch: "main", ScenarioPath: "scenarios/plant", ScenarioID: "x8"}); !errors.Is(err, ErrRepositoryUnsupported) {
		t.Fatalf("shallow = %v", err)
	}
	_ = os.Remove(filepath.Join(path, "shallow"))
	// Limits are enforced during the copy, and a cancelled context stops it.
	f.cfg.VCS.ImportMaxObjects = 2
	if _, err := f.svc.ImportScenario(ctx, ImportRequest{RepositoryPath: path, Branch: "main", ScenarioPath: "scenarios/plant", ScenarioID: "x9"}); !errors.Is(err, ErrLimitExceeded) {
		t.Fatalf("object limit = %v", err)
	}
	f.cfg.VCS.ImportMaxObjects = 100000
	f.cfg.VCS.SubtreeMaxFiles = 1
	if _, err := f.svc.ImportScenario(ctx, ImportRequest{RepositoryPath: path, Branch: "main", ScenarioPath: "scenarios/plant", ScenarioID: "x10"}); !errors.Is(err, ErrLimitExceeded) {
		t.Fatalf("file limit = %v", err)
	}
	f.cfg.VCS.SubtreeMaxFiles = 500
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := f.svc.ImportScenario(cancelled, ImportRequest{RepositoryPath: path, Branch: "main", ScenarioPath: "scenarios/plant", ScenarioID: "x11"}); err == nil {
		t.Fatal("cancelled import succeeded")
	}
	ids, _ := f.repo.IDs(t.Context())
	if strings.Join(ids, ",") != "plant" {
		t.Fatalf("a failed import left a scenario: %v", ids)
	}
	entries, _ := os.ReadDir(f.root)
	if len(entries) != 1 {
		t.Fatalf("a failed import left staging in the root: %d entries", len(entries))
	}
}

func TestLinkNewPathMaterializesAndRefusesAmbiguity(t *testing.T) {
	f := newFixture(t)
	path, head := f.bareSource("lab.git", repoFiles)
	ctx := context.Background()

	// A local scenario referencing the shared type, linked at a new path.
	writeFile(t, f.src("local", "scenario.yaml"), "id: local\nnodes:\n  - {name: n, type: box}\n")
	writeFile(t, f.src("local", "files/x.py"), "x\n")
	st := f.status("local")
	if st.Linked {
		t.Fatal("an unlinked scenario reports a binding")
	}
	res, err := f.svc.LinkScenario(ctx, "local", st.Revision, LinkRequest{RepositoryPath: path, Branch: "main", ScenarioPath: "scenarios/local"})
	if err != nil {
		t.Fatalf("LinkScenario: %v", err)
	}
	if strings.Join(res.Materialized, ",") != "box" || res.Revision == st.Revision || res.Binding.Path != "scenarios/local" {
		t.Fatalf("link result = %+v", res)
	}
	if data, _ := os.ReadFile(f.src("local", "nodes/box.yaml")); !strings.Contains(string(data), "shared:latest") {
		t.Fatalf("type not materialized: %q", data)
	}
	linked := f.status("local")
	if !linked.Linked || linked.Revision != res.Revision || linked.Base.Hash != head || len(linked.Changes) != 3 || linked.Changes[0].Kind != ChangeAdded {
		t.Fatalf("status after link = %+v", linked)
	}
	if _, err := f.svc.LinkScenario(ctx, "local", linked.Revision, LinkRequest{RepositoryPath: path, Branch: "main", ScenarioPath: "scenarios/local"}); !errors.Is(err, ErrAlreadyLinked) {
		t.Fatalf("second link = %v, want ErrAlreadyLinked", err)
	}

	// A stale revision links nothing.
	writeFile(t, f.src("other", "scenario.yaml"), "id: other\nnodes: []\n")
	stale := f.status("other").Revision
	writeFile(t, f.src("other", "files/a.py"), "a\n")
	if _, err := f.svc.LinkScenario(ctx, "other", stale, LinkRequest{RepositoryPath: path, Branch: "main", ScenarioPath: "scenarios/other"}); !errors.Is(err, sources.ErrStaleRevision) {
		t.Fatalf("stale link = %v", err)
	}
	// An existing path with different content is ambiguous: refused, and
	// no staging or binding is left.
	st = f.status("other")
	_, err = f.svc.LinkScenario(ctx, "other", st.Revision, LinkRequest{RepositoryPath: path, Branch: "main", ScenarioPath: "scenarios/plant"})
	if !errors.Is(err, ErrLinkAmbiguous) || !strings.Contains(err.Error(), " more") {
		t.Fatalf("ambiguous link = %v", err)
	}
	if f.status("other").Linked {
		t.Fatal("an ambiguous link left a binding")
	}
	entries, _ := os.ReadDir(filepath.Join(f.root, "other", ".heracles"))
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "git") {
			t.Fatalf("link staging left behind: %s", e.Name())
		}
	}
	// A deployed scenario cannot be linked.
	f.running.running["other"] = true
	if _, err := f.svc.LinkScenario(ctx, "other", f.status("other").Revision, LinkRequest{RepositoryPath: path, Branch: "main", ScenarioPath: "scenarios/other"}); !errors.Is(err, ErrDeployActive) {
		t.Fatalf("link while deployed = %v", err)
	}
	f.running.running["other"] = false

	// Identical content at an existing path links cleanly and compares the
	// sources before materialization adds the type copy.
	for rel, content := range repoFiles {
		if sub, ok := strings.CutPrefix(rel, "scenarios/plant/src/"); ok {
			writeFile(t, f.src("same", sub), content)
		}
	}
	if err := os.Chmod(f.src("same", "files/tool.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	st = f.status("same")
	res, err = f.svc.LinkScenario(ctx, "same", st.Revision, LinkRequest{RepositoryPath: path, Branch: "main", ScenarioPath: "scenarios/plant"})
	if err != nil || strings.Join(res.Materialized, ",") != "box" {
		t.Fatalf("link of identical content = %+v, %v", res, err)
	}
	same := f.status("same")
	if len(same.Changes) != 1 || same.Changes[0].Path != "nodes/box.yaml" {
		t.Fatalf("after linking identical content only the materialized type should differ: %+v", same.Changes)
	}
}

func TestTwoInstancesOfOneRepositoryAreIndependent(t *testing.T) {
	f := newFixture(t)
	path, head := f.bareSource("lab.git", repoFiles)
	f.importPlant("one", path)
	f.importPlant("two", path)
	f.workBranch("one", "feature")
	oneBranches, _ := f.svc.ListBranches(context.Background(), "one")
	twoBranches, _ := f.svc.ListBranches(context.Background(), "two")
	if len(oneBranches.Branches) != 2 || oneBranches.WorkBranch != "feature" || len(twoBranches.Branches) != 1 || twoBranches.WorkBranch != "" {
		t.Fatalf("branches: one=%+v two=%+v", oneBranches, twoBranches)
	}
	one, two := f.status("one"), f.status("two")
	if one.Binding.State == two.Binding.State || one.Current.Hash != head || two.Current.Hash != head {
		t.Fatalf("instances share state: %+v / %+v", one.Binding, two.Binding)
	}
}

func TestImportStagesSourcesFromTheReplicatedHead(t *testing.T) {
	f := newFixture(t)
	path, _ := f.bareSource("lab.git", repoFiles)
	hooks := f.hook()
	// The source moves after the import was requested and before its
	// history is copied, as a push into it would: sources and history must
	// still come from one commit, the one the replica records as the head.
	var moved string
	hooks.beforeReplicate = func() {
		hooks.beforeReplicate = nil
		s, err := gitstore.Open(t.Context(), path)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = s.Close() }()
		head, err := s.Branch("main")
		if err != nil {
			t.Fatal(err)
		}
		subtree := map[string]string{}
		for rel, content := range repoFiles {
			if sub, ok := strings.CutPrefix(rel, "scenarios/plant/src/"); ok {
				subtree[sub] = content
			}
		}
		subtree["files/run.py"] = "print('moved')\n"
		moved = commitTo(t, s, head, "scenarios/plant/src", subtree, "moved after the request")
		if err := s.UpdateBranch("main", head, moved); err != nil {
			t.Fatal(err)
		}
	}
	f.importPlant("plant", path)
	st := f.status("plant")
	if st.Current.Hash != moved || len(st.Changes) != 0 {
		t.Fatalf("status after import = %+v, want head %s with no changes", st, moved)
	}
	if data, _ := os.ReadFile(f.src("plant", "files/run.py")); string(data) != "print('moved')\n" {
		t.Fatalf("sources staged from another commit than the replicated head: %q", data)
	}
}

// TestConfirmedLocalImportReplacesTheExistingScenario: an import from a
// local repository into an occupied id follows the GitHub import's rule --
// refused without the confirmation of the reviewed state, replaced whole
// with its recovery archive kept once confirmed.
func TestConfirmedLocalImportReplacesTheExistingScenario(t *testing.T) {
	f := newFixture(t)
	path, head := f.bareSource("lab.git", repoFiles)
	old := f.importPlant("plant", path)
	writeFile(t, f.src("plant", "files/local.txt"), "saved local work\n")
	ctx := context.Background()
	req := ImportRequest{RepositoryPath: path, Branch: "main", ScenarioPath: "scenarios/plant", ScenarioID: "plant"}
	if _, err := f.svc.ImportScenario(ctx, req); !errors.Is(err, management.ErrScenarioExists) {
		t.Fatalf("unconfirmed import over a taken id = %v, want ErrScenarioExists", err)
	}
	if data, _ := os.ReadFile(f.src("plant", "files/local.txt")); string(data) != "saved local work\n" {
		t.Fatal("a refused import touched the existing scenario")
	}
	report, err := f.svc.InspectRemoval(ctx, "plant", "")
	if err != nil {
		t.Fatal(err)
	}
	// The source moved on meanwhile: the replacement brings the new commit.
	src, err := gitstore.Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	next := commitTo(t, src, head, "scenarios/plant/src", map[string]string{"scenario.yaml": "id: plant\nnodes: []\n", "files/run.py": "print('v2')\n"}, "v2")
	if err := src.UpdateBranch("main", head, next); err != nil {
		t.Fatal(err)
	}
	_ = src.Close()
	req.Replacement = &ImportReplacement{ExpectedRevision: "stale", RemovalToken: report.Token}
	if _, err := f.svc.ImportScenario(ctx, req); !errors.Is(err, sources.ErrStaleRevision) {
		t.Fatalf("replacement with a stale revision = %v", err)
	}
	req.Replacement = &ImportReplacement{ExpectedRevision: report.Revision, RemovalToken: report.Token}
	res, err := f.svc.ImportScenario(ctx, req)
	if err != nil || res.Recovery == "" || res.Binding.Instance == old.Binding.Instance || res.Binding.SourceRepository != path {
		t.Fatalf("confirmed replacement = %+v, %v", res, err)
	}
	st := f.status("plant")
	if st.Current.Hash != next || len(st.Changes) != 0 {
		t.Fatalf("status after the replacement = %+v", st)
	}
	if data, _ := os.ReadFile(f.src("plant", "files/run.py")); string(data) != "print('v2')\n" {
		t.Fatalf("run.py after the replacement = %q", data)
	}
	if _, err := os.Stat(f.src("plant", "files/local.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the replacement kept the old local file")
	}
	if _, err := f.svc.RestoreRecovery(ctx, res.Recovery, "plant-before"); err != nil {
		t.Fatalf("RestoreRecovery: %v", err)
	}
	if data, _ := os.ReadFile(f.src("plant-before", "files/local.txt")); string(data) != "saved local work\n" {
		t.Fatalf("the recovery lost the local work: %q", data)
	}
}

// TestCheckPendingTypesRefusesAnUnscopedType checks a type that became
// shared after the scope was read is refused, and a scoped one passes.
func TestCheckPendingTypesRefusesAnUnscopedType(t *testing.T) {
	f := newFixture(t)
	dir := filepath.Join(f.root, "demo", "src")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "scenario.yaml"), "id: demo\nnodes:\n  - name: b1\n    type: box\n")
	if err := f.svc.checkPendingTypes(t.Context(), "demo", nil); !errors.Is(err, sources.ErrExternalChange) {
		t.Fatalf("checkPendingTypes(unscoped) = %v, want ErrExternalChange", err)
	}
	if err := f.svc.checkPendingTypes(t.Context(), "demo", []string{"box"}); err != nil {
		t.Fatalf("checkPendingTypes(scoped) = %v", err)
	}
}
