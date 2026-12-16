package vcs

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	domaingithub "heracles/backend/domain/github"
	"heracles/backend/orchestration/editing"
	"heracles/backend/orchestration/management"
	"heracles/backend/orchestration/sources"
)

func TestConfirmedRemoteImportReplacesTheExistingScenarioAndKeepsRecovery(t *testing.T) {
	r := newRemoteFixture(t)
	r.seed()
	old := r.importPlant("alpha")
	writeFile(t, r.src("alpha", "files/local.txt"), "saved local work\n")
	prepared, err := r.prepare("alpha")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.prepare("alpha"); err != nil {
		t.Fatal(err)
	}
	report, err := r.svc.InspectRemoval(context.Background(), "alpha", "")
	if err != nil {
		t.Fatal(err)
	}
	newHead := r.advance("owner", "trunk", "scenarios/plant/src", map[string]string{"scenario.yaml": "id: plant\nnodes: []\n", "files/run.py": "downloaded replacement\n"})
	req := RemoteImportRequest{Owner: "owner", Name: "repo", Branch: "trunk", ScenarioPath: "scenarios/plant", ScenarioID: "alpha"}
	if _, err := r.svc.ImportRemoteScenario(context.Background(), r.auth, req); !errors.Is(err, management.ErrScenarioExists) {
		t.Fatalf("unconfirmed import = %v", err)
	}
	req.Replacement = &ImportReplacement{ExpectedRevision: report.Revision, RemovalToken: report.Token}
	res, err := r.svc.ImportRemoteScenario(context.Background(), r.auth, req)
	if err != nil {
		t.Fatal(err)
	}
	if res.Binding.Instance == old.Binding.Instance || res.Recovery == "" || res.Revision == report.Revision {
		t.Fatalf("replacement = %+v", res)
	}
	st := r.status("alpha")
	if st.Current.Hash != newHead || len(st.Changes) != 0 {
		t.Fatalf("replacement status = %+v", st)
	}
	if _, err := os.Stat(r.src("alpha", "files/local.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("replacement retained old source files")
	}
	if _, err := r.svc.Commit(context.Background(), "alpha", prepared.ID, "stale preparation", author); !errors.Is(err, ErrPreparationExpired) {
		t.Fatalf("old preparation survived replacement: %v", err)
	}
	writeFile(t, r.src("alpha", "files/new.txt"), "new local work\n")
	if _, err := r.prepare("alpha"); err != nil {
		t.Fatalf("previous preparations block the fresh instance: %v", err)
	}
	if _, err := r.svc.RestoreRecovery(context.Background(), res.Recovery, "recovered"); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(r.src("recovered", "files/local.txt")); string(data) != "saved local work\n" {
		t.Fatalf("recovery lost local work: %q", data)
	}
}

func TestRemoteImportReplacementRefusalsKeepTheExistingInstance(t *testing.T) {
	for _, kind := range []string{"invalid scenario", "stale revision", "stale token", "missing revision", "missing token", "deployed", "editing", "changed during download", "download failure", "no recovery directory", "authorization ended"} {
		t.Run(kind, func(t *testing.T) {
			r := newRemoteFixture(t)
			r.seed()
			old := r.importPlant("alpha")
			report, err := r.svc.InspectRemoval(context.Background(), "alpha", "")
			if err != nil {
				t.Fatal(err)
			}
			req := RemoteImportRequest{Owner: "owner", Name: "repo", Branch: "trunk", ScenarioPath: "scenarios/plant", ScenarioID: "alpha", Replacement: &ImportReplacement{ExpectedRevision: report.Revision, RemovalToken: report.Token}}
			var want error
			switch kind {
			case "invalid scenario":
				r.advance("owner", "trunk", "scenarios/plant/src", map[string]string{"scenario.yaml": "broken: ["})
			case "stale revision":
				req.Replacement.ExpectedRevision = "stale"
				want = sources.ErrStaleRevision
			case "stale token":
				req.Replacement.RemovalToken = "stale"
				want = ErrRemovalStale
			case "missing revision":
				req.Replacement.ExpectedRevision = ""
				want = sources.ErrRevisionRequired
			case "missing token":
				req.Replacement.RemovalToken = ""
				want = ErrHistoryLossUnacknowledged
			case "deployed":
				r.running.running["alpha"] = true
				want = ErrDeployActive
			case "editing":
				if _, err := r.editing.Open(context.Background(), "alpha", editing.OpenRequest{SessionID: "tab-aaaaaaaa", ClientID: "browser-aaaaaaaa", Work: editing.Work{Canvas: editing.CanvasSaved}}); err != nil {
					t.Fatal(err)
				}
				want = ErrEditingInProgress
			case "changed during download":
				r.svc.opener = gitOpener{srv: r.srv, onFetch: func() { writeFile(t, r.src("alpha", "files/local.txt"), "arrived during download") }}
				want = sources.ErrStaleRevision
			case "download failure":
				r.gh.fail = errors.New("offline")
			case "no recovery directory":
				r.cfg.VCS.RecoveryDir = ""
				want = ErrRecoveryFailed
			case "authorization ended":
				r.auth.cancel()
			}
			if _, err := r.svc.ImportRemoteScenario(context.Background(), r.auth, req); err == nil || (want != nil && !errors.Is(err, want)) {
				t.Fatalf("replacement refusal = %v, want %v", err, want)
			}
			if instance, _ := r.repo.EnsureInstance(t.Context(), "alpha"); instance != old.Binding.Instance {
				t.Fatal("refused replacement changed identity")
			}
			if data, _ := os.ReadFile(r.src("alpha", "files/run.py")); string(data) != "print('v1')\n" {
				t.Fatalf("refused replacement changed sources: %q", data)
			}
			if st := r.status("alpha"); st.Binding.State != old.Binding.State {
				t.Fatal("refused replacement changed binding")
			}
		})
	}
}

func TestConfirmedRemoteImportCanReplaceAnUnlinkedLocalScenario(t *testing.T) {
	r := newRemoteFixture(t)
	r.seed()
	writeFile(t, r.src("alpha", "scenario.yaml"), "id: alpha\nnodes: []\n")
	writeFile(t, r.src("alpha", "files/local.txt"), "local draft\n")
	report, err := r.svc.InspectRemoval(context.Background(), "alpha", "")
	if err != nil {
		t.Fatal(err)
	}
	if report.Linked {
		t.Fatal("fixture is linked")
	}
	res, err := r.svc.ImportRemoteScenario(context.Background(), r.auth, RemoteImportRequest{Owner: "owner", Name: "repo", Branch: "trunk", ScenarioPath: "scenarios/plant", ScenarioID: "alpha", Replacement: &ImportReplacement{ExpectedRevision: report.Revision, RemovalToken: report.Token}})
	if err != nil || res.Recovery != "" {
		t.Fatalf("replace unlinked = %+v, %v", res, err)
	}
	if st := r.status("alpha"); !st.Linked || len(st.Changes) != 0 {
		t.Fatalf("imported scenario = %+v", st)
	}
	if _, err := os.Stat(r.src("alpha", "files/local.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("local draft survived confirmed replacement")
	}
}

func TestRemoteImportBringsTheChosenScenarioWithItsHistory(t *testing.T) {
	r := newRemoteFixture(t)
	head := r.seed()
	ctx := context.Background()
	list, err := r.svc.ListRemoteScenarios(ctx, r.auth, "owner", "repo", "trunk")
	if err != nil || strings.Join(list.Paths, ",") != "scenarios/other,scenarios/plant" || list.Truncated {
		t.Fatalf("ListRemoteScenarios = %+v, %v", list, err)
	}
	info, err := r.svc.InspectRemoteRepository(ctx, r.auth, "owner", "repo")
	if err != nil || info.Repository.ID != 100 || len(info.Branches) != 1 || info.Branches[0].Hash != head {
		t.Fatalf("InspectRemoteRepository = %+v, %v", info, err)
	}
	res := r.importPlant("alpha")
	want := Remote{Provider: "github.com", Base: RemoteRepository{ID: 100, Owner: "owner", Name: "repo"}}
	if res.Binding.Remote != want || res.Binding.BaseBranch != "trunk" || res.Binding.SourceRepository != "" || res.Revision == "" {
		t.Fatalf("binding = %+v", res.Binding)
	}
	if data, _ := os.ReadFile(r.src("alpha", "files/run.py")); string(data) != "print('v1')\n" {
		t.Fatalf("run.py = %q", data)
	}
	st := r.status("alpha")
	if st.Remote == nil || st.Remote.BaseHead != head || st.Remote.Freshness != FreshnessCurrent || st.Remote.Base.Kind != RelationSame || st.Current.Hash != head || len(st.Changes) != 0 {
		t.Fatalf("status after import = %+v (remote %+v)", st, st.Remote)
	}
	// The whole repository is in the private storage: the other scenario
	// and the content outside both, preserved for later commits.
	store, err := r.svc.openStore(t.Context(), "alpha")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	for _, prefix := range []string{"scenarios/other/src", ""} {
		if entries, err := store.ListTree(head, prefix); err != nil || len(entries) == 0 {
			t.Fatalf("ListTree(%q) = %v, %v", prefix, entries, err)
		}
	}
	if log, err := r.svc.History(ctx, "alpha", "", 0); err != nil || len(log) != 1 || log[0].Hash != head {
		t.Fatalf("history = %+v, %v", log, err)
	}
	// A commit on a work branch replaces only the scenario's subtree.
	r.workBranch("alpha", "work")
	c := r.commitEdit("alpha", "print('v2')\n")
	if entries, err := store.ListTree(c, "scenarios/other/src"); err != nil || len(entries) != 1 {
		t.Fatalf("the other scenario after a commit = %v, %v", entries, err)
	}
}

func TestRemoteImportFailuresLeaveNothing(t *testing.T) {
	ctx := context.Background()
	t.Run("taken id", func(t *testing.T) {
		r := newRemoteFixture(t)
		r.seed()
		r.importPlant("alpha")
		before := r.gh.calls
		_, err := r.svc.ImportRemoteScenario(ctx, r.auth, RemoteImportRequest{Owner: "owner", Name: "repo", Branch: "trunk", ScenarioPath: "scenarios/plant", ScenarioID: "alpha"})
		if err == nil || !strings.Contains(err.Error(), "exists") {
			t.Fatalf("import over a taken id = %v", err)
		}
		if r.gh.calls != before {
			t.Fatal("GitHub was contacted for a doomed import")
		}
	})
	cases := []struct {
		name string
		arm  func(r *remoteFixture)
		req  RemoteImportRequest
		want error
	}{
		{"missing scenario", nil, RemoteImportRequest{ScenarioPath: "scenarios/none"}, ErrScenarioNotInTarget},
		{"missing branch", nil, RemoteImportRequest{Branch: "gone"}, ErrBranchNotFound},
		{"missing repository", nil, RemoteImportRequest{Name: "nope"}, ErrRemoteNotFound},
		{"invalid name", nil, RemoteImportRequest{Name: "../x"}, ErrInvalidRemoteName},
		{"limits", func(r *remoteFixture) { r.cfg.GitHub.FetchMaxObjects = 1 }, RemoteImportRequest{}, ErrLimitExceeded},
		{"unrelated publication", func(r *remoteFixture) {
			r.gh.add(domaingithub.Repository{RepositoryRef: domaingithub.RepositoryRef{ID: 999, Owner: "else", Name: "x"}})
		}, RemoteImportRequest{PublicationOwner: "else", PublicationName: "x"}, ErrPublicationInvalid},
		{"authorization ends during the download", func(r *remoteFixture) {
			r.svc.opener = gitOpener{srv: r.srv, onFetch: r.auth.cancel}
		}, RemoteImportRequest{}, errAuthEnded},
		{"GitHub unavailable", func(r *remoteFixture) { r.srv.FailRequests(1) }, RemoteImportRequest{}, ErrRemoteUnavailable},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newRemoteFixture(t)
			r.seed()
			if c.arm != nil {
				c.arm(r)
			}
			req := RemoteImportRequest{Owner: "owner", Name: "repo", Branch: "trunk", ScenarioPath: "scenarios/plant", ScenarioID: "alpha"}
			if c.req.ScenarioPath != "" {
				req.ScenarioPath = c.req.ScenarioPath
			}
			if c.req.Branch != "" {
				req.Branch = c.req.Branch
			}
			if c.req.Name != "" {
				req.Name = c.req.Name
			}
			req.PublicationOwner, req.PublicationName = c.req.PublicationOwner, c.req.PublicationName
			_, err := r.svc.ImportRemoteScenario(ctx, r.auth, req)
			if !errors.Is(err, c.want) {
				t.Fatalf("import = %v, want %v", err, c.want)
			}
			if dirs := r.scenarioDirs(); len(dirs) != 0 {
				t.Fatalf("a failed import left %v behind", dirs)
			}
		})
	}
}

func TestLinkRemoteScenarioKeepsTheLocalRule(t *testing.T) {
	r := newRemoteFixture(t)
	r.seed()
	ctx := context.Background()
	// A new path: linked, nothing remote changed.
	writeFile(t, r.src("local", "scenario.yaml"), "id: local\nnodes: []\n")
	st := r.status("local")
	res, err := r.svc.LinkRemoteScenario(ctx, r.auth, "local", st.Revision, RemoteLinkRequest{Owner: "owner", Name: "repo", Branch: "trunk", ScenarioPath: "scenarios/local"})
	if err != nil || res.Binding.Remote.Base.ID != 100 || res.Binding.Path != "scenarios/local" {
		t.Fatalf("LinkRemoteScenario(new path) = %+v, %v", res, err)
	}
	if linked := r.status("local"); linked.Remote == nil || linked.Remote.Freshness != FreshnessCurrent || len(linked.Changes) != 1 {
		t.Fatalf("status after link = %+v", linked)
	}
	// An existing path with other content: refused, nothing written.
	writeFile(t, r.src("clash", "scenario.yaml"), "id: clash\nnodes: []\n")
	st = r.status("clash")
	before := dirDigest(t, filepath.Join(r.root, "clash"))
	_, err = r.svc.LinkRemoteScenario(ctx, r.auth, "clash", st.Revision, RemoteLinkRequest{Owner: "owner", Name: "repo", Branch: "trunk", ScenarioPath: "scenarios/plant"})
	if !errors.Is(err, ErrLinkAmbiguous) {
		t.Fatalf("ambiguous remote link = %v", err)
	}
	if r.status("clash").Linked || dirDigest(t, filepath.Join(r.root, "clash")) != before {
		t.Fatal("an ambiguous link wrote something")
	}
	// Identical content at an existing path: linked.
	writeFile(t, r.src("same", "scenario.yaml"), baseFiles["scenarios/plant/src/scenario.yaml"])
	writeFile(t, r.src("same", "files/run.py"), baseFiles["scenarios/plant/src/files/run.py"])
	st = r.status("same")
	if _, err := r.svc.LinkRemoteScenario(ctx, r.auth, "same", st.Revision, RemoteLinkRequest{Owner: "owner", Name: "repo", Branch: "trunk", ScenarioPath: "scenarios/plant"}); err != nil {
		t.Fatalf("link of identical content = %v", err)
	}
	if same := r.status("same"); len(same.Changes) != 0 {
		t.Fatalf("identical content shows changes: %+v", same.Changes)
	}
	// A scenario linked to a local repository is linked already.
	if _, err := r.svc.LinkRemoteScenario(ctx, r.auth, "same", r.status("same").Revision, RemoteLinkRequest{Owner: "owner", Name: "repo", Branch: "trunk", ScenarioPath: "scenarios/x"}); !errors.Is(err, ErrAlreadyLinked) {
		t.Fatalf("relink = %v", err)
	}
}

func TestRemoteImportCancelledByTheRequestLeavesNothing(t *testing.T) {
	r := newRemoteFixture(t)
	r.seed()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r.svc.opener = gitOpener{srv: r.srv, onFetch: cancel}
	_, err := r.svc.ImportRemoteScenario(ctx, r.auth, RemoteImportRequest{Owner: "owner", Name: "repo", Branch: "trunk", ScenarioPath: "scenarios/plant", ScenarioID: "alpha"})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("import = %v, want context.Canceled", err)
	}
	if dirs := r.scenarioDirs(); len(dirs) != 0 {
		t.Fatalf("a cancelled import left %v behind", dirs)
	}
	// The id stays free: the same import then succeeds.
	r.svc.opener = gitOpener{srv: r.srv}
	r.importPlant("alpha")
}

func TestANameNowHeldByAnotherRepositoryReceivesNothing(t *testing.T) {
	ctx := context.Background()
	r := newRemoteFixture(t)
	r.seed()
	r.importPlant("alpha")
	r.publishTo("alpha", "owner", "repo")
	r.workBranch("alpha", "work")
	local := r.commitEdit("alpha", "print('mine')\n")
	st := r.status("alpha")
	// owner/repo was renamed and its old name taken by another repository.
	impostor := base
	impostor.ID = 999
	r.gh.add(impostor)
	if _, err := r.svc.FetchRemote(ctx, r.auth, "alpha"); !errors.Is(err, ErrRemoteMoved) {
		t.Fatalf("FetchRemote = %v, want ErrRemoteMoved", err)
	}
	if rs := r.status("alpha").Remote; rs.Failure != "moved" || rs.Freshness != FreshnessUnverifiable {
		t.Fatalf("remote status after the refused fetch = %+v", rs)
	}
	if _, err := r.svc.PreviewPush(ctx, r.auth, "alpha"); !errors.Is(err, ErrRemoteMoved) {
		t.Fatalf("PreviewPush = %v, want ErrRemoteMoved", err)
	}
	if _, err := r.svc.Push(ctx, r.auth, "alpha", PushRequest{ExpectedBinding: st.Binding.State, ExpectedLocalHead: local}); !errors.Is(err, ErrRemoteMoved) {
		t.Fatalf("Push = %v, want ErrRemoteMoved", err)
	}
	if r.srv.Pushes.Load() != 0 || r.srv.Branch("owner", "repo", "work") != "" {
		t.Fatal("the push reached the repository now holding the name")
	}
	if r.status("alpha").Remote.Pending != nil {
		t.Fatal("a push refused before sending left a pending record")
	}
}

func TestAnIdTakenDuringTheDownloadKeepsTheOtherScenario(t *testing.T) {
	r := newRemoteFixture(t)
	r.seed()
	r.svc.opener = gitOpener{srv: r.srv, onFetch: func() {
		writeFile(t, r.src("alpha", "scenario.yaml"), "id: alpha\nnodes: []\n# local\n")
	}}
	_, err := r.svc.ImportRemoteScenario(context.Background(), r.auth, RemoteImportRequest{Owner: "owner", Name: "repo", Branch: "trunk", ScenarioPath: "scenarios/plant", ScenarioID: "alpha"})
	if err == nil || !strings.Contains(err.Error(), "exists") {
		t.Fatalf("import over an id taken meanwhile = %v", err)
	}
	if dirs := r.scenarioDirs(); len(dirs) != 1 || dirs[0] != "alpha" {
		t.Fatalf("scenarios after the refused import = %v", dirs)
	}
	if data, _ := os.ReadFile(r.src("alpha", "scenario.yaml")); string(data) != "id: alpha\nnodes: []\n# local\n" {
		t.Fatalf("the other scenario changed: %q", data)
	}
}
