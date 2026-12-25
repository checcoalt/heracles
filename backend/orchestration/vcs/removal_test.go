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
	r.push(pushed)
	work := r.commitEdit("alpha", "print('work')\n")
	r.workBranch("alpha", "side")
	side := r.commitEdit("alpha", "print('side')\n")
	writeFile(t, r.src("alpha", "files/draft.py"), "print('draft')\n")
	return &removalFixture{remoteFixture: r, seed: seed, pushed: pushed, work: work, side: side}
}

// inspect reads id's removal report and fails the test on error.
func (f *fixture) inspect(id string) RemovalReport {
	f.t.Helper()
	rep, err := f.svc.InspectRemoval(context.Background(), id)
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
	lib, err := management.NewLibrary(f.cfg, slog.New(slog.DiscardHandler), f.coord, f.svc, noCompiler{}, &tutorial.Catalog{}, noDisk{}, noDisk{})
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
func (noDisk) KVMUsable() bool { return false }

// noCompiler is an OpenPLCCompiler the removal tests never reach.
type noCompiler struct{}

func (noCompiler) OpenPLCProgram(context.Context, []byte) ([]byte, error) {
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
	if rev, err := r.svc.UnlinkScenario(ctx, "alpha", rep.Revision, rep.Token); err != nil || rev == "" {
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

// TestDeletedScenarioComesBackWhole checks a delete moves the scenario to the
// trash at its current revision, and that a restore brings back its sources,
// branches, binding and remote state, offline.
func TestDeletedScenarioComesBackWhole(t *testing.T) {
	ctx := context.Background()
	r := newRemovalFixture(t)
	lib := r.library()
	stale := r.inspect("alpha").Revision
	writeFile(t, r.src("alpha", "files/draft.py"), "print('draft 2')\n")
	before := r.status("alpha")
	if err := lib.Delete(ctx, "alpha", stale); !errors.Is(err, sources.ErrStaleRevision) {
		t.Fatalf("Delete at a stale revision = %v", err)
	}
	if err := lib.Delete(ctx, "alpha", before.Revision); err != nil {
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
	if err := lib.RestoreFromTrash(ctx, trash[0].Name, "restored"); err != nil {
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
	// A scenario without Git storage goes to the trash too.
	writeFile(t, r.src("plain", "scenario.yaml"), "nodes: []\n")
	plain := r.inspect("plain")
	if plain.Linked || plain.Token != "" {
		t.Fatalf("report of an unlinked scenario = %+v", plain)
	}
	if err := lib.Delete(ctx, "plain", plain.Revision); err != nil {
		t.Fatalf("Delete of an unlinked scenario = %v", err)
	}
	if trash := r.trash(); len(trash) != 1 || trash[0].Scenario != "plain" {
		t.Fatalf("trash = %+v", trash)
	}
	if _, err := r.svc.UnlinkScenario(ctx, "restored", "x", ""); !errors.Is(err, sources.ErrStaleRevision) {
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
	if _, err := r.svc.UnlinkScenario(ctx, "alpha", rep.Revision, rep.Token); err != nil {
		t.Fatalf("UnlinkScenario after an uncertain push = %v", err)
	}
}

func TestUnlinkOfARunningScenarioIsRefused(t *testing.T) {
	r := newRemovalFixture(t)
	rep := r.inspect("alpha")
	r.running.running["alpha"] = true
	if _, err := r.svc.UnlinkScenario(context.Background(), "alpha", rep.Revision, rep.Token); !errors.Is(err, ErrDeployActive) {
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

// TestAScenarioWithALinkIsDeletedAndRestored checks a linked scenario whose src/
// holds a symbolic link is reviewed, deleted and restored whole, while its
// status and a commit are refused.
func TestAScenarioWithALinkIsDeletedAndRestored(t *testing.T) {
	ctx := context.Background()
	r := newRemovalFixture(t)
	link := r.src("alpha", "files/link")
	if err := os.Symlink("run.py", link); err != nil {
		t.Fatal(err)
	}
	rep := r.inspect("alpha")
	_, statusErr := r.svc.Status(ctx, "alpha")
	_, prepareErr := r.svc.PrepareCommit(ctx, "alpha", rep.Revision, "any", false)
	for name, err := range map[string]error{"Status": statusErr, "PrepareCommit": prepareErr} {
		if !errors.Is(err, storage.ErrInvalidSource) {
			t.Errorf("%s = %v, want ErrInvalidSource", name, err)
		}
	}
	if !rep.Linked || rep.Token == "" || rep.Revision == "" {
		t.Fatalf("report = %+v", rep)
	}
	lib := r.library()
	if err := lib.Delete(ctx, "alpha", rep.Revision); err != nil {
		t.Fatalf("Delete = %v", err)
	}
	list := r.trash()
	if len(list) != 1 {
		t.Fatalf("trash = %+v", list)
	}
	if err := lib.RestoreFromTrash(ctx, list[0].Name, "alpha"); err != nil {
		t.Fatalf("RestoreFromTrash = %v", err)
	}
	if target, err := os.Readlink(link); err != nil || target != "run.py" {
		t.Fatalf("the link after the restore = %q, %v", target, err)
	}
}

// TestDamagedScenarioIsDeleted checks a linked scenario whose binding, Git
// storage, journal or secrets cannot be read moves to the trash like any other.
func TestDamagedScenarioIsDeleted(t *testing.T) {
	for name, damage := range map[string]string{
		"binding": "git/binding.json", "storage": "git/repository.git/HEAD", "journal": "git/transactions/tx-1/journal.json", "secrets": "secrets.json",
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			path, _ := f.bareSource("lab.git", repoFiles)
			f.importPlant("plant", path)
			writeFile(t, filepath.Join(f.root, "plant", ".heracles", filepath.FromSlash(damage)), "{")
			// Read as the listing reads it, in a process that recovers it first.
			coord, err := sources.New(t.Context(), f.repo, gitOpener{}, slog.New(slog.DiscardHandler), time.Hour)
			if err != nil {
				t.Fatal(err)
			}
			f.coord = coord
			rev, err := coord.ReadState(t.Context(), "plant", func(storage.SourceState) error { return nil })
			if err != nil {
				t.Fatalf("ReadState = %v", err)
			}
			if err := f.library().Delete(t.Context(), "plant", rev); err != nil {
				t.Fatalf("Delete = %v", err)
			}
			if trash := f.trash(); len(trash) != 1 || trash[0].Scenario != "plant" {
				t.Fatalf("trash = %+v", trash)
			}
		})
	}
}

// TestGuardRemoval checks a deployed scenario and one that is sending a push are
// not removed, that a failed removal keeps what the service remembers of the
// scenario, and that one that succeeds drops it.
func TestGuardRemoval(t *testing.T) {
	f := newFixture(t)
	s := f.svc
	s.caches["a"] = storage.NewBlobCache()
	never := func() error {
		t.Error("a refused removal ran")
		return nil
	}
	f.running.running["a"] = true
	if err := s.GuardRemoval("a", never); !errors.Is(err, ErrDeployActive) {
		t.Errorf("GuardRemoval of a deployed scenario = %v, want ErrDeployActive", err)
	}
	delete(f.running.running, "a")
	s.publishing["a"] = true
	if err := s.GuardRemoval("a", never); !errors.Is(err, ErrRemoteOperationPending) {
		t.Errorf("GuardRemoval during a push = %v, want ErrRemoteOperationPending", err)
	}
	delete(s.publishing, "a")
	boom := errors.New("boom")
	if err := s.GuardRemoval("a", func() error { return boom }); !errors.Is(err, boom) || s.caches["a"] == nil {
		t.Errorf("a failed removal = %v, cache %v; want its error and the cache kept", err, s.caches["a"])
	}
	if err := s.GuardRemoval("a", func() error { return nil }); err != nil || s.caches["a"] != nil {
		t.Errorf("GuardRemoval = %v, cache %v; want the cache dropped", err, s.caches["a"])
	}
}
