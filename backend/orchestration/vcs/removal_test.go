package vcs

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"heracles/backend/domain/scenario/storage"
	"heracles/backend/domain/tutorial"
	domainvcs "heracles/backend/domain/vcs"
	"heracles/backend/orchestration/editing"
	"heracles/backend/orchestration/management"
	"heracles/backend/orchestration/sources"
)

// removalFixture is a remote fixture whose scenario alpha holds work at
// every level of risk: trunk as imported, a work branch pushed once and
// committed on since, a selected side branch with a commit of its own, and
// a saved change never committed.
type removalFixture struct {
	*remoteFixture
	seed, pushed, work, side string
}

func newRemovalFixture(t *testing.T) *removalFixture {
	t.Helper()
	r := newRemoteFixture(t)
	seed := r.seed()
	r.importPlant("alpha")
	r.publishTo("alpha", "owner", "repo")
	r.workBranch("alpha", "work")
	pushed := r.commitEdit("alpha", "print('pushed')\n")
	r.push("alpha", pushed)
	work := r.commitEdit("alpha", "print('work')\n")
	r.workBranch("alpha", "side")
	side := r.commitEdit("alpha", "print('side')\n")
	writeFile(t, r.src("alpha", "files/draft.py"), "print('draft')\n")
	return &removalFixture{remoteFixture: r, seed: seed, pushed: pushed, work: work, side: side}
}

// inspect reads id's removal report and fails the test on error.
func (f *fixture) inspect(id string) RemovalReport {
	f.t.Helper()
	rep, err := f.svc.InspectRemoval(context.Background(), id, "")
	if err != nil {
		f.t.Fatalf("InspectRemoval(%s): %v", id, err)
	}
	return rep
}

// trash lists the deleted scenarios.
func (f *fixture) trash() []storage.TrashedScenario {
	f.t.Helper()
	list, err := f.repo.ListTrash(context.Background())
	if err != nil {
		f.t.Fatalf("ListTrash: %v", err)
	}
	return list
}

// library is the management library over the fixture, guarded by its
// service as the composition root wires it.
func (f *fixture) library() *management.Library {
	f.t.Helper()
	lib, err := management.NewLibrary(f.cfg, slog.New(slog.DiscardHandler), f.running, f.coord, f.svc, noCompiler{}, &tutorial.Catalog{}, noDisk{}, noDisk{})
	if err != nil {
		f.t.Fatalf("NewLibrary: %v", err)
	}
	return lib
}

// noDisk is a management.DiskProbe the removal tests never reach.
type noDisk struct{}

// DiskUsage reports an empty filesystem.
func (noDisk) DiskUsage(context.Context, string) (total, free uint64, err error) { return 0, 0, nil }

// KVMUsable reports a host without KVM; noDisk is also the management.KVMProbe
// the removal tests never reach.
func (noDisk) KVMUsable(context.Context) bool { return false }

// noCompiler is an OpenPLCCompiler the removal tests never reach.
type noCompiler struct{}

func (noCompiler) CompileOpenPLCProject(context.Context, []byte) ([]byte, error) {
	return nil, errors.New("not compiled in removal tests")
}

func TestInspectRemovalReportsWhatIsAtRisk(t *testing.T) {
	r := newRemovalFixture(t)
	rep := r.inspect("alpha")
	if !rep.Linked || rep.Revision != r.status("alpha").Revision || rep.RemotePending || rep.Token == "" {
		t.Fatalf("report = %+v", rep)
	}
	if len(rep.Uncommitted) != 1 || !strings.HasSuffix(rep.Uncommitted[0].Path, "files/draft.py") {
		t.Fatalf("uncommitted = %+v", rep.Uncommitted)
	}
	want := []RemovalBranch{
		{Name: "side", Head: r.side, Unpublished: 2, Selected: true},
		{Name: "trunk", Head: r.seed, Base: true},
		{Name: "work", Head: r.work, Unpublished: 1},
	}
	if len(rep.Branches) != len(want) {
		t.Fatalf("branches = %+v", rep.Branches)
	}
	for i := range want {
		if rep.Branches[i] != want[i] {
			t.Fatalf("branch %d = %+v, want %+v", i, rep.Branches[i], want[i])
		}
	}
	// The remote state is what this installation last knew of the selected
	// branch: side was never published, whatever happened to work.
	if rep.Remote == nil || rep.Remote.BaseHead != r.seed || rep.Remote.PublicationHead != "" {
		t.Fatalf("remote = %+v", rep.Remote)
	}
	// The token is a function of the state: the same state, the same token;
	// a save, a commit, or a fetch, another one.
	if again := r.inspect("alpha"); again.Token != rep.Token {
		t.Fatal("the same state gave another token")
	}
	tokens := map[string]bool{rep.Token: true}
	for name, change := range map[string]func(){
		"save":   func() { writeFile(t, r.src("alpha", "files/draft.py"), "print('draft 2')\n") },
		"commit": func() { r.commitEdit("alpha", "print('side 2')\n") },
		"fetch": func() {
			r.advance("owner", "trunk", "docs", map[string]string{"notes.md": "upstream\n"})
			r.fetch("alpha")
		},
	} {
		change()
		next := r.inspect("alpha").Token
		if tokens[next] {
			t.Fatalf("a %s left the token unchanged", name)
		}
		tokens[next] = true
	}
}

// TestInspectRemovalCountsCommitsOnTheBaseBranch checks that commits made
// on the base branch itself, never pushed, are reported as work only this
// installation holds, while a local-repository link counts its base as the
// source's.
func TestInspectRemovalCountsCommitsOnTheBaseBranch(t *testing.T) {
	r := newRemoteFixture(t)
	r.seed()
	r.importPlant("alpha")
	head := r.commitEdit("alpha", "print('on trunk')\n")
	rep := r.inspect("alpha")
	if len(rep.Branches) != 1 || rep.Branches[0] != (RemovalBranch{Name: "trunk", Head: head, Unpublished: 1, Selected: true, Base: true}) {
		t.Fatalf("branches = %+v, want trunk with one unpublished commit", rep.Branches)
	}

	f := newFixture(t)
	repoPath, seed := f.bareSource("lab.git", repoFiles)
	f.importPlant("beta", repoPath)
	local := f.inspect("beta")
	if len(local.Branches) != 1 || local.Branches[0] != (RemovalBranch{Name: "main", Head: seed, Selected: true, Base: true}) {
		t.Fatalf("local link branches = %+v, want main with nothing unpublished", local.Branches)
	}
}

func TestUnlinkKeepsTheSourcesOnly(t *testing.T) {
	ctx := context.Background()
	r := newRemovalFixture(t)
	pushes := r.srv.Pushes.Load()
	rep := r.inspect("alpha")
	if rev, err := r.svc.UnlinkScenario(ctx, "alpha", rep.Revision, rep.Token, ""); err != nil || rev == "" {
		t.Fatalf("UnlinkScenario = %q, %v", rev, err)
	}
	// The sources stay, the Git storage goes, GitHub is untouched.
	if st := r.status("alpha"); st.Linked {
		t.Fatal("the scenario is still linked")
	}
	if _, err := os.Stat(filepath.Join(r.root, "alpha", ".heracles", "git")); !os.IsNotExist(err) {
		t.Fatalf("the Git storage is still there: %v", err)
	}
	if b, err := os.ReadFile(r.src("alpha", "files/draft.py")); err != nil || string(b) != "print('draft')\n" {
		t.Fatalf("the saved sources changed: %q, %v", b, err)
	}
	if r.srv.Pushes.Load() != pushes || r.srv.Branch("owner", "repo", "work") != r.pushed || r.gh.creates != 0 {
		t.Fatal("unlinking touched GitHub")
	}
}

// TestDeletedScenarioComesBackWhole checks a delete needs the token of the
// current state, moves the scenario to the trash, and that a restore brings
// back its sources, branches, binding and remote state, offline.
func TestDeletedScenarioComesBackWhole(t *testing.T) {
	ctx := context.Background()
	r := newRemovalFixture(t)
	lib := r.library()
	rep := r.inspect("alpha")
	// Without the token of this state, nothing is removed.
	if err := lib.Delete(ctx, "alpha", rep.Revision, "", ""); !errors.Is(err, ErrHistoryLossUnacknowledged) {
		t.Fatalf("Delete without a token = %v", err)
	}
	writeFile(t, r.src("alpha", "files/draft.py"), "print('draft 2')\n")
	stale := rep
	rep = r.inspect("alpha")
	if err := lib.Delete(ctx, "alpha", rep.Revision, stale.Token, ""); !errors.Is(err, ErrRemovalStale) {
		t.Fatalf("Delete with a stale token = %v", err)
	}
	if len(r.trash()) != 0 || !r.status("alpha").Linked {
		t.Fatal("a refused delete removed the scenario")
	}
	before := r.status("alpha")
	if err := lib.Delete(ctx, "alpha", rep.Revision, rep.Token, ""); err != nil {
		t.Fatalf("Delete = %v", err)
	}
	if _, err := os.Stat(filepath.Join(r.root, "alpha")); !os.IsNotExist(err) {
		t.Fatalf("the scenario is still there: %v", err)
	}
	trash := r.trash()
	if len(trash) != 1 || trash[0].Scenario != "alpha" {
		t.Fatalf("trash = %+v", trash)
	}
	// Offline: the restore needs nothing from GitHub.
	r.gh.fail = errors.New("offline")
	r.srv.FailRequests(1000)
	if _, err := lib.RestoreFromTrash(ctx, trash[0].Name, "restored"); err != nil {
		t.Fatalf("RestoreFromTrash: %v", err)
	}
	after := r.status("restored")
	if after.Binding != before.Binding || after.Current.Hash != r.side || len(after.Changes) != 1 ||
		after.Remote == nil || after.Remote.BaseHead != r.seed || after.Remote.Base.LocalOnly != 3 {
		t.Fatalf("restored status = %+v, before %+v", after, before)
	}
	history, err := r.svc.History(ctx, "restored", "work", 10)
	if err != nil || len(history) != 3 || history[0].Hash != r.work || history[1].Hash != r.pushed || history[2].Hash != r.seed {
		t.Fatalf("restored history of work = %+v, %v", history, err)
	}
	if b, err := os.ReadFile(r.src("restored", "files/draft.py")); err != nil || string(b) != "print('draft 2')\n" {
		t.Fatalf("restored draft = %q, %v", b, err)
	}
	// A scenario without Git storage needs no token and goes to the trash too.
	writeFile(t, r.src("plain", "scenario.yaml"), "id: plain\nnodes: []\n")
	plain := r.inspect("plain")
	if plain.Linked || plain.Token == "" || len(plain.Sessions) != 0 {
		t.Fatalf("report of an unlinked scenario = %+v", plain)
	}
	if err := lib.Delete(ctx, "plain", plain.Revision, "", ""); err != nil {
		t.Fatalf("Delete of an unlinked scenario = %v", err)
	}
	if trash := r.trash(); len(trash) != 1 || trash[0].Scenario != "plain" {
		t.Fatalf("trash = %+v", trash)
	}
	if _, err := r.svc.UnlinkScenario(ctx, "restored", "x", "", ""); !errors.Is(err, sources.ErrStaleRevision) {
		t.Fatalf("UnlinkScenario at a stale revision = %v", err)
	}
}

// TestRemovalNeedsNoVerificationOfAnUncertainPush checks a push whose answer
// was lost does not hold a removal.
func TestRemovalNeedsNoVerificationOfAnUncertainPush(t *testing.T) {
	ctx := context.Background()
	r := newRemovalFixture(t)
	r.srv.HangBeforeApply(true)
	r.cfg.GitHub.RemoteOperationTimeout = 300 * time.Millisecond
	st := r.status("alpha")
	if _, err := r.svc.Push(ctx, r.auth, "alpha", PushRequest{ExpectedBinding: st.Binding.State, ExpectedLocalHead: r.side}); !errors.Is(err, ErrPushUncertain) {
		t.Fatalf("Push = %v", err)
	}
	rep := r.inspect("alpha")
	if rep.RemotePending {
		t.Fatalf("report after an uncertain push = %+v", rep)
	}
	if _, err := r.svc.UnlinkScenario(ctx, "alpha", rep.Revision, rep.Token, ""); err != nil {
		t.Fatalf("UnlinkScenario after an uncertain push = %v", err)
	}
}

func TestUnlinkOfARunningScenarioIsRefused(t *testing.T) {
	r := newRemovalFixture(t)
	rep := r.inspect("alpha")
	r.running.running["alpha"] = true
	if _, err := r.svc.UnlinkScenario(context.Background(), "alpha", rep.Revision, rep.Token, ""); !errors.Is(err, ErrDeployActive) {
		t.Fatalf("UnlinkScenario of a running scenario = %v", err)
	}
}

func TestInspectRemovalOfALocalLink(t *testing.T) {
	f := newFixture(t)
	path, head := f.bareSource("lab.git", repoFiles)
	f.importPlant("plant", path)
	rep := f.inspect("plant")
	if !rep.Linked || rep.Remote != nil || rep.RemotePending || len(rep.Branches) != 1 || rep.Branches[0].Head != head {
		t.Fatalf("report of a local link = %+v", rep)
	}
}

// open registers an editing session of id on the fixture's editing service.
func (f *fixture) open(id string, work editing.Work) {
	const session = "tab-aaaaaaaa"
	f.t.Helper()
	if _, err := f.editing.Open(context.Background(), id, editing.OpenRequest{SessionID: session, ClientID: "browser-1", Work: work}); err != nil {
		f.t.Fatalf("Open(%s): %v", session, err)
	}
}

var (
	cleanWork = editing.Work{Canvas: editing.CanvasSaved}
	dirtyWork = editing.Work{Canvas: editing.CanvasSaved, Buffers: []editing.Buffer{{Path: "files/run.py", State: editing.Dirty}}}
)

func TestAnEditingSessionElsewhereRefusesEveryRemoval(t *testing.T) {
	ctx := context.Background()
	for _, linked := range []bool{true, false} {
		name := "unlinked scenario"
		if linked {
			name = "linked scenario"
		}
		t.Run(name, func(t *testing.T) {
			var f *fixture
			id := "alpha"
			if linked {
				f = newRemovalFixture(t).fixture
			} else {
				f = newFixture(t)
				id = "plain"
				writeFile(t, f.src(id, "scenario.yaml"), "id: plain\nnodes: []\n")
			}
			lib := f.library()
			// Another tab holds the scenario open, clean: a removal from the list
			// (no session of its own) is refused, nothing written.
			f.open(id, cleanWork)
			rep, err := f.svc.InspectRemoval(ctx, id, "")
			if err != nil || len(rep.Sessions) != 1 || rep.Sessions[0].Requester || !rep.Sessions[0].Blocks() || rep.Token == "" {
				t.Fatalf("InspectRemoval = %+v, %v", rep, err)
			}
			if err := lib.Delete(ctx, id, rep.Revision, rep.Token, ""); !errors.Is(err, ErrEditingInProgress) {
				t.Fatalf("Delete with a session open elsewhere = %v", err)
			}
			if linked {
				if _, err := f.svc.UnlinkScenario(ctx, id, rep.Revision, rep.Token, ""); !errors.Is(err, ErrEditingInProgress) {
					t.Fatalf("UnlinkScenario with a session open elsewhere = %v", err)
				}
			}
			// Nor does naming another session as one's own help: the open one
			// still blocks.
			if err := lib.Delete(ctx, id, rep.Revision, rep.Token, "tab-bbbbbbbb"); !errors.Is(err, ErrEditingInProgress) {
				t.Fatalf("Delete as an unrelated session = %v", err)
			}
			if len(f.trash()) != 0 {
				t.Fatal("a refused removal wrote a recovery")
			}
			if _, err := os.Stat(f.src(id, "scenario.yaml")); err != nil {
				t.Fatalf("a refused removal removed the scenario: %v", err)
			}
			// From the session itself, clean, the removal may go ahead; with
			// unsaved work reported, it may not.
			if _, err := f.editing.Update(ctx, id, "tab-aaaaaaaa", 1, dirtyWork); err != nil {
				t.Fatal(err)
			}
			rep, err = f.svc.InspectRemoval(ctx, id, "tab-aaaaaaaa")
			if err != nil || !rep.Sessions[0].Requester || !rep.Sessions[0].Blocks() {
				t.Fatalf("InspectRemoval as the dirty session = %+v, %v", rep, err)
			}
			if err := lib.Delete(ctx, id, rep.Revision, rep.Token, "tab-aaaaaaaa"); !errors.Is(err, ErrEditingInProgress) {
				t.Fatalf("Delete from the session with unsaved work = %v", err)
			}
			if _, err := f.editing.Update(ctx, id, "tab-aaaaaaaa", 2, cleanWork); err != nil {
				t.Fatal(err)
			}
			// The report changed since the summary: its token is stale, whatever
			// the session now says.
			if err := lib.Delete(ctx, id, rep.Revision, rep.Token, "tab-aaaaaaaa"); !errors.Is(err, ErrRemovalStale) {
				t.Fatalf("Delete with the token of an earlier report = %v", err)
			}
			rep, err = f.svc.InspectRemoval(ctx, id, "tab-aaaaaaaa")
			if err != nil || rep.Sessions[0].Blocks() {
				t.Fatalf("InspectRemoval as the clean session = %+v, %v", rep, err)
			}
			if err := lib.Delete(ctx, id, rep.Revision, rep.Token, "tab-aaaaaaaa"); err != nil {
				t.Fatalf("Delete from the clean session = %v", err)
			}
			if _, err := os.Stat(filepath.Join(f.root, id)); !os.IsNotExist(err) {
				t.Fatalf("the scenario is still there: %v", err)
			}
			// The tab's next heartbeat finds the scenario gone.
			if err := f.editing.Touch(ctx, id, "tab-aaaaaaaa"); err == nil {
				t.Fatal("a heartbeat on a removed scenario succeeded")
			}
		})
	}
}

func TestASessionOpenedAfterTheSummaryInvalidatesIt(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	writeFile(t, f.src("plain", "scenario.yaml"), "id: plain\nnodes: []\n")
	lib := f.library()
	rep := f.inspect("plain")
	if rep.Linked || rep.Token == "" || len(rep.Sessions) != 0 {
		t.Fatalf("report of a plain scenario = %+v", rep)
	}
	// An editor opens between the summary and the confirmation: the session
	// refuses the removal; once it closes, the old token no longer fits the
	// state the summary showed either way.
	f.open("plain", cleanWork)
	if err := lib.Delete(ctx, "plain", rep.Revision, rep.Token, ""); !errors.Is(err, ErrEditingInProgress) {
		t.Fatalf("Delete after an editor opened = %v", err)
	}
	if err := f.editing.Close(ctx, "plain", "tab-aaaaaaaa"); err != nil {
		t.Fatal(err)
	}
	if err := lib.Delete(ctx, "plain", rep.Revision, rep.Token, ""); err != nil {
		t.Fatalf("Delete with the summary's token once the editor closed = %v", err)
	}
	// A plain scenario needs no token at all, but a wrong one is refused.
	writeFile(t, f.src("other", "scenario.yaml"), "id: other\nnodes: []\n")
	other := f.inspect("other")
	if err := lib.Delete(ctx, "other", other.Revision, "not-the-token", ""); !errors.Is(err, ErrRemovalStale) {
		t.Fatalf("Delete with a wrong token = %v", err)
	}
	if err := lib.Delete(ctx, "other", other.Revision, "", ""); err != nil {
		t.Fatalf("Delete without a token = %v", err)
	}
}

func TestAnUnreachableSessionBlocksUntilReleasedExplicitly(t *testing.T) {
	ctx := context.Background()
	f := newRemovalFixture(t)
	f.cfg.Editing.UnreachableAfter = time.Minute
	f.open("alpha", dirtyWork)
	lib := f.library()
	// Silent for longer than the threshold: still blocking, reported as
	// not reachable; nothing is released by the silence.
	f.clock = f.clock.Add(2 * time.Minute)
	rep := f.inspect("alpha")
	if len(rep.Sessions) != 1 || rep.Sessions[0].Reachable || !rep.Sessions[0].Blocks() {
		t.Fatalf("report with a silent session = %+v", rep.Sessions)
	}
	if err := lib.Delete(ctx, "alpha", rep.Revision, rep.Token, ""); !errors.Is(err, ErrEditingInProgress) {
		t.Fatalf("Delete with a silent session = %v", err)
	}
	// The explicit release, at the generation seen, then the removal with a
	// fresh summary; the old summary is stale.
	if err := f.editing.Release(ctx, "alpha", "tab-aaaaaaaa", rep.Sessions[0].Generation); err != nil {
		t.Fatalf("Release: %v", err)
	}
	if err := lib.Delete(ctx, "alpha", rep.Revision, rep.Token, ""); !errors.Is(err, ErrRemovalStale) {
		t.Fatalf("Delete with the summary from before the release = %v", err)
	}
	rep = f.inspect("alpha")
	if len(rep.Sessions) != 0 {
		t.Fatalf("sessions after the release = %+v", rep.Sessions)
	}
	if err := lib.Delete(ctx, "alpha", rep.Revision, rep.Token, ""); err != nil {
		t.Fatalf("Delete after the release = %v", err)
	}
}

func TestOtherScenariosSessionsNeverBlock(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	writeFile(t, f.src("one", "scenario.yaml"), "id: one\nnodes: []\n")
	writeFile(t, f.src("two", "scenario.yaml"), "id: two\nnodes: []\n")
	f.open("one", dirtyWork)
	rep := f.inspect("two")
	if len(rep.Sessions) != 0 {
		t.Fatalf("sessions of another scenario shown: %+v", rep.Sessions)
	}
	if err := f.library().Delete(ctx, "two", rep.Revision, rep.Token, ""); err != nil {
		t.Fatalf("Delete of a scenario without sessions = %v", err)
	}
	if got := f.inspect("one"); len(got.Sessions) != 1 {
		t.Fatalf("the other scenario's session is gone: %+v", got.Sessions)
	}
}

// TestForgetDropsEveryRecordOfTheScenario checks forget clears the cache,
// preparations and comparisons of one scenario and leaves the others.
func TestForgetDropsEveryRecordOfTheScenario(t *testing.T) {
	f := newFixture(t)
	s := f.svc
	s.caches["a"], s.caches["b"] = storage.NewBlobCache(), storage.NewBlobCache()
	s.preparations["p1"] = &preparation{summary: Preparation{ID: "p1", ScenarioID: "a"}}
	s.preparations["p2"] = &preparation{summary: Preparation{ID: "p2", ScenarioID: "b"}}
	s.relations[relationKey{"a", domainvcs.BaseRemote}] = cachedRelation{}
	s.relations[relationKey{"b", domainvcs.BaseRemote}] = cachedRelation{}

	s.forget("a")

	if _, ok := s.caches["a"]; ok || len(s.caches) != 1 {
		t.Errorf("caches = %v", s.caches)
	}
	if _, ok := s.preparations["p1"]; ok || len(s.preparations) != 1 {
		t.Errorf("preparations = %v", s.preparations)
	}
	if len(s.relations) != 1 {
		t.Errorf("relations = %v", s.relations)
	}
}
