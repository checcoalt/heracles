package vcs

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"heracles/backend/adapters/gitstore/gitstoretest"
	domainvcs "heracles/backend/domain/vcs"
)

// rootFiles is a repository whose scenario lies at its root -- src/ at the
// top level, as GENESIS is laid out -- beside files outside src/ and a
// second scenario in a subdirectory.
var rootFiles = map[string]string{
	"README.md":                          "genesis\n",
	"config/settings.toml":               "mode = \"lab\"\n",
	"src/scenario.yaml":                  "id: genesis\nnodes: []\n",
	"src/files/run.py":                   "print('root')\n",
	"scenarios/nested/src/scenario.yaml": "id: nested\nnodes: []\n",
}

// seedRoot creates the base repository with rootFiles on trunk and returns
// the head.
func (r *remoteFixture) seedRoot() string {
	r.t.Helper()
	st := r.srv.Repo("owner", "repo")
	defer func() { _ = st.Close() }()
	head := gitstoretest.Commit(r.t, st, "", "", rootFiles, "seed root")
	if err := st.CreateBranch("trunk", head); err != nil {
		r.t.Fatal(err)
	}
	return head
}

// importRoot imports the scenario at the repository root from trunk as id:
// the local id is the destination's name, never the repository's.
func (r *remoteFixture) importRoot(id string) LinkResult {
	r.t.Helper()
	res, err := r.svc.ImportRemoteScenario(context.Background(), r.auth, RemoteImportRequest{Owner: "owner", Name: "repo", Branch: "trunk", ScenarioPath: domainvcs.RootScenarioPath, ScenarioID: id})
	if err != nil {
		r.t.Fatalf("ImportRemoteScenario(root as %s): %v", id, err)
	}
	return res
}

// openStore opens scenario id's private storage afresh -- a handle opened
// before a fetch does not see the pack it installed -- closed when the test
// ends.
func (f *fixture) openStore(id string) domainvcs.Store {
	f.t.Helper()
	store, err := f.svc.openStore(context.Background(), id)
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { _ = store.Close() })
	return store
}

// outsideSrc maps every path of commit hash that is not under src/ to its
// blob: what a commit of a root scenario must leave untouched.
func outsideSrc(t *testing.T, store domainvcs.Reader, hash string) map[string]string {
	t.Helper()
	entries, err := store.ListTree(hash, "")
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, e := range entries {
		if !strings.HasPrefix(e.Path, "src/") {
			out[e.Path] = e.Hash
		}
	}
	return out
}

func TestRemoteImportOfAScenarioAtTheRepositoryRoot(t *testing.T) {
	r := newRemoteFixture(t)
	head := r.seedRoot()
	ctx := context.Background()

	// Discovery lists the root first, beside the nested scenario.
	list, err := r.svc.ListRemoteScenarios(ctx, r.auth, "owner", "repo", "trunk")
	if err != nil || strings.Join(list.Paths, ",") != ".,scenarios/nested" || list.Truncated {
		t.Fatalf("ListRemoteScenarios = %+v, %v", list, err)
	}
	// An empty path is never read as the root.
	if _, err := r.svc.ImportRemoteScenario(ctx, r.auth, RemoteImportRequest{Owner: "owner", Name: "repo", Branch: "trunk", ScenarioPath: "", ScenarioID: "genesis"}); !errors.Is(err, ErrInvalidScenarioPath) {
		t.Fatalf("import with an empty path = %v, want ErrInvalidScenarioPath", err)
	}
	if dirs := r.scenarioDirs(); len(dirs) != 0 {
		t.Fatalf("a refused import left %v behind", dirs)
	}

	// The local id names the destination directory, not the repository.
	res := r.importRoot("genesis")
	if res.Binding.Path != domainvcs.RootScenarioPath || res.Binding.BaseBranch != "trunk" || res.Binding.WorkBranch != "" || res.Binding.Remote.Base.ID != 100 {
		t.Fatalf("binding = %+v", res.Binding)
	}
	if _, err := os.Stat(filepath.Join(r.root, "genesis", "src", "scenario.yaml")); err != nil {
		t.Fatalf("the scenario is not at <scenarios_dir>/genesis/src: %v", err)
	}
	// src/ is exactly the commit's src/ subtree: the descriptor is not
	// rewritten, and nothing of the repository outside src/ lands in it.
	for rel, want := range map[string]string{"scenario.yaml": rootFiles["src/scenario.yaml"], "files/run.py": rootFiles["src/files/run.py"]} {
		if data, err := os.ReadFile(r.src("genesis", rel)); err != nil || string(data) != want {
			t.Fatalf("src/%s = %q, %v; want %q", rel, data, err, want)
		}
	}
	for _, stray := range []string{"README.md", "config", "scenarios", "src"} {
		if _, err := os.Stat(r.src("genesis", stray)); err == nil {
			t.Fatalf("%s of the repository landed inside src/", stray)
		}
	}
	st := r.status("genesis")
	if !st.Linked || st.Current.Hash != head || st.Base.Hash != head || len(st.Changes) != 0 || st.Remote == nil || st.Remote.BaseHead != head {
		t.Fatalf("status after the import = %+v (remote %+v)", st, st.Remote)
	}
	// The import pushed nothing and created nothing on GitHub.
	if r.srv.Pushes.Load() != 0 || r.gh.creates != 0 {
		t.Fatalf("the import wrote to GitHub: %d pushes, %d creations", r.srv.Pushes.Load(), r.gh.creates)
	}
	// The whole repository is in the private storage, the nested scenario
	// and the files outside src/ included.
	kept := outsideSrc(t, r.openStore("genesis"), head)
	for _, p := range []string{"README.md", "config/settings.toml", "scenarios/nested/src/scenario.yaml"} {
		if kept[p] == "" {
			t.Fatalf("%s is not in the private storage", p)
		}
	}

	// A second import under the same id is refused before GitHub is
	// contacted and leaves the existing scenario's files untouched.
	before := dirDigest(t, filepath.Join(r.root, "genesis"))
	calls := r.gh.calls
	if _, err := r.svc.ImportRemoteScenario(ctx, r.auth, RemoteImportRequest{Owner: "owner", Name: "repo", Branch: "trunk", ScenarioPath: domainvcs.RootScenarioPath, ScenarioID: "genesis"}); err == nil || !strings.Contains(err.Error(), "exists") {
		t.Fatalf("import over a taken id = %v", err)
	}
	if r.gh.calls != calls || dirDigest(t, filepath.Join(r.root, "genesis")) != before {
		t.Fatal("a refused import contacted GitHub or touched the existing scenario")
	}
	// The same scenario may be imported again under another local id.
	other := r.importRoot("genesis-copy")
	if other.Binding.Path != domainvcs.RootScenarioPath {
		t.Fatalf("second import's binding = %+v", other.Binding)
	}

	// The binding survives a restart: only what is on disk is read back.
	r.restart()
	after := r.status("genesis")
	if after.Binding.Path != domainvcs.RootScenarioPath || after.Binding.State != st.Binding.State || after.Current.Hash != head || len(after.Changes) != 0 {
		t.Fatalf("status after a restart = %+v", after)
	}

	// An update from the base of a root scenario replaces src/ only.
	next := r.advance("owner", "trunk", "src", map[string]string{"scenario.yaml": rootFiles["src/scenario.yaml"], "files/run.py": "print('v2')\n"})
	fetched := r.fetch("genesis")
	if fetched.Remote.BaseHead != next || fetched.Remote.Base.Kind != RelationBehind {
		t.Fatalf("remote after the base advanced = %+v", fetched.Remote)
	}
	up, err := r.svc.UpdateFromBase(ctx, "genesis", UpdateRequest{ExpectedRevision: fetched.Revision, ExpectedBinding: fetched.Binding.State, ExpectedHead: head, ExpectedTarget: next})
	if err != nil || up.Outcome != UpdateFastForwarded || !up.SourcesReplaced {
		t.Fatalf("UpdateFromBase = %+v, %v", up, err)
	}
	if data, _ := os.ReadFile(r.src("genesis", "files/run.py")); string(data) != "print('v2')\n" {
		t.Fatalf("run.py after the update = %q", data)
	}
	if _, err := os.Stat(r.src("genesis", "README.md")); err == nil {
		t.Fatal("the update brought a file outside src/ into the sources")
	}

	// A commit of the root scenario -- on the base branch itself, since no
	// work branch is selected -- replaces src/ and preserves README, the
	// configuration and the nested scenario.
	writeFile(t, r.src("genesis", "files/run.py"), "print('edited locally')\n")
	prep, err := r.prepare("genesis")
	if err != nil || prep.Branch != "trunk" || prep.ParentCommit != next || len(prep.Changes) != 1 || prep.Changes[0].Path != "files/run.py" {
		t.Fatalf("prepare on the root scenario = %+v, %v", prep, err)
	}
	committed, err := r.svc.Commit(ctx, "genesis", prep.ID, "edit the root scenario", author)
	if err != nil {
		t.Fatalf("Commit: %v", err)
	}
	c := committed.Commit.Hash
	store := r.openStore("genesis")
	if !maps.Equal(outsideSrc(t, store, c), outsideSrc(t, store, next)) {
		t.Fatalf("the commit changed files outside src/: %v vs %v", outsideSrc(t, store, c), outsideSrc(t, store, next))
	}
	src, err := store.ListTree(c, "src")
	if err != nil || len(src) != 2 {
		t.Fatalf("src/ of the commit = %v, %v", src, err)
	}
	final := r.status("genesis")
	if final.Current.Hash != c || final.Base.Hash != c || len(final.Changes) != 0 {
		t.Fatalf("status after the commit on the base = %+v", final)
	}
	if log, err := r.svc.History(ctx, "genesis", "", 0); err != nil || len(log) != 3 || log[0].Hash != c || log[2].Hash != head {
		t.Fatalf("history = %+v, %v", log, err)
	}
}

func TestRootImportFailuresLeaveNothing(t *testing.T) {
	ctx := context.Background()
	// arm prepares the failure and returns the context the import runs with.
	cases := []struct {
		name string
		arm  func(r *remoteFixture) context.Context
		want error
	}{
		{"GitHub unavailable during the download", func(r *remoteFixture) context.Context {
			r.srv.FailRequests(1)
			return ctx
		}, ErrRemoteUnavailable},
		{"authorization ends during the download", func(r *remoteFixture) context.Context {
			r.svc.opener = gitOpener{srv: r.srv, onFetch: r.auth.cancel}
			return ctx
		}, errAuthEnded},
		{"request cancelled during the download", func(r *remoteFixture) context.Context {
			cancelled, cancel := context.WithCancel(ctx)
			r.t.Cleanup(cancel)
			r.svc.opener = gitOpener{srv: r.srv, onFetch: cancel}
			return cancelled
		}, context.Canceled},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newRemoteFixture(t)
			r.seedRoot()
			callCtx := c.arm(r)
			_, err := r.svc.ImportRemoteScenario(callCtx, r.auth, RemoteImportRequest{Owner: "owner", Name: "repo", Branch: "trunk", ScenarioPath: domainvcs.RootScenarioPath, ScenarioID: "genesis"})
			if !errors.Is(err, c.want) {
				t.Fatalf("import = %v, want %v", err, c.want)
			}
			if dirs := r.scenarioDirs(); len(dirs) != 0 {
				t.Fatalf("a failed import left %v behind", dirs)
			}
			if r.srv.Pushes.Load() != 0 {
				t.Fatal("a failed import wrote to GitHub")
			}
		})
	}
}

func TestLocalImportOfAScenarioAtTheRepositoryRoot(t *testing.T) {
	f := newFixture(t)
	path, head := f.bareSource("genesis.git", rootFiles)
	ctx := context.Background()
	entries, err := f.svc.ListRepositoryScenarios(ctx, path, "main")
	if err != nil || len(entries) != 2 || entries[0] != domainvcs.RootScenarioPath || entries[1] != "scenarios/nested" {
		t.Fatalf("ListRepositoryScenarios = %+v, %v", entries, err)
	}
	res, err := f.svc.ImportScenario(ctx, ImportRequest{RepositoryPath: path, Branch: "main", ScenarioPath: domainvcs.RootScenarioPath, ScenarioID: "genesis"})
	if err != nil || res.Binding.Path != domainvcs.RootScenarioPath || res.Binding.SourceRepository != path {
		t.Fatalf("ImportScenario(root) = %+v, %v", res, err)
	}
	st := f.status("genesis")
	if st.Current.Hash != head || len(st.Changes) != 0 {
		t.Fatalf("status after the import = %+v", st)
	}
	if data, _ := os.ReadFile(f.src("genesis", "files/run.py")); string(data) != rootFiles["src/files/run.py"] {
		t.Fatalf("run.py = %q", data)
	}
	// A commit on the base branch itself preserves everything outside src/.
	writeFile(t, f.src("genesis", "files/run.py"), "print('local edit')\n")
	prep, err := f.prepare("genesis")
	if err != nil || prep.Branch != "main" {
		t.Fatalf("prepare = %+v, %v", prep, err)
	}
	committed, err := f.svc.Commit(ctx, "genesis", prep.ID, "edit", author)
	if err != nil {
		t.Fatalf("Commit: %v", err)
	}
	store := f.openStore("genesis")
	if !maps.Equal(outsideSrc(t, store, committed.Commit.Hash), outsideSrc(t, store, head)) {
		t.Fatal("the commit changed files outside src/")
	}
	// The link of a local scenario to the root follows the same rule as
	// any path: identical sources link, different ones are ambiguous.
	writeFile(t, f.src("twin", "scenario.yaml"), rootFiles["src/scenario.yaml"])
	writeFile(t, f.src("twin", "files/run.py"), rootFiles["src/files/run.py"])
	twin := f.status("twin")
	linked, err := f.svc.LinkScenario(ctx, "twin", twin.Revision, LinkRequest{RepositoryPath: path, Branch: "main", ScenarioPath: domainvcs.RootScenarioPath})
	if err != nil || linked.Binding.Path != domainvcs.RootScenarioPath {
		t.Fatalf("LinkScenario(root, identical sources) = %+v, %v", linked, err)
	}
	writeFile(t, f.src("odd", "scenario.yaml"), "id: odd\nnodes: []\n")
	odd := f.status("odd")
	if _, err := f.svc.LinkScenario(ctx, "odd", odd.Revision, LinkRequest{RepositoryPath: path, Branch: "main", ScenarioPath: domainvcs.RootScenarioPath}); !errors.Is(err, ErrLinkAmbiguous) {
		t.Fatalf("LinkScenario(root, different sources) = %v, want ErrLinkAmbiguous", err)
	}
}

// TestPullRequestPreviewOfARootScenario: a pull request of a root scenario
// counts no change as outside the scenario, since its directory is the
// whole repository, and names the root canonically.
func TestPullRequestPreviewOfARootScenario(t *testing.T) {
	r := newRemoteFixture(t)
	r.seedRoot()
	r.importRoot("genesis")
	r.publishTo("genesis", "owner", "repo")
	r.workBranch("genesis", "work")
	local := r.commitEdit("genesis", "print('proposed')\n")
	r.push("genesis", local)
	p, err := r.svc.PreviewPullRequest(context.Background(), r.auth, "genesis")
	if err != nil {
		t.Fatalf("PreviewPullRequest: %v", err)
	}
	if p.Blocked != nil || p.ScenarioPath != domainvcs.RootScenarioPath || p.OutsideChanges != 0 || len(p.Changes) != 1 || p.Changes[0].Path != "src/files/run.py" || p.Head.Branch != "work" || p.Base.Branch != "trunk" {
		t.Fatalf("preview of a root scenario = %+v", p)
	}
}
