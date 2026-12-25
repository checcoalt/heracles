package vcs

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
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
	if !rep.Linked || rep.Revision != r.status("alpha").Revision || rep.RemotePending {
		t.Fatalf("report = %+v", rep)
	}
	if len(rep.Uncommitted) != 1 || !strings.HasSuffix(rep.Uncommitted[0].Path, "files/draft.py") {
		t.Fatalf("uncommitted = %+v", rep.Uncommitted)
	}
	if want := []RemovalBranch{{"side", 2}, {"trunk", 0}, {"work", 1}}; !slices.Equal(rep.Branches, want) {
		t.Fatalf("branches = %+v, want %+v", rep.Branches, want)
	}
}

// TestInspectRemovalCountsCommitsOnTheBaseBranch checks that commits made
// on the base branch itself, never pushed, are reported as work only this
// installation holds, while the imported ones are the source's.
func TestInspectRemovalCountsCommitsOnTheBaseBranch(t *testing.T) {
	r := newRemoteFixture(t)
	r.seed()
	r.importPlant("alpha")
	r.commitEdit("alpha", "print('on trunk')\n")
	rep := r.inspect("alpha")
	if !slices.Equal(rep.Branches, []RemovalBranch{{"trunk", 1}}) {
		t.Fatalf("branches = %+v, want trunk with one unpublished commit", rep.Branches)
	}

	f := newFixture(t)
	repoPath, _ := f.bareSource("lab.git", repoFiles)
	f.importPlant("beta", repoPath)
	local := f.inspect("beta")
	if !slices.Equal(local.Branches, []RemovalBranch{{"main", 0}}) {
		t.Fatalf("local link branches = %+v, want main with nothing unpublished", local.Branches)
	}
}

func TestUnlinkKeepsTheSourcesOnly(t *testing.T) {
	ctx := context.Background()
	r := newRemovalFixture(t)
	pushes := r.srv.Pushes.Load()
	rep := r.inspect("alpha")
	before := r.status("alpha")
	r.running.running["alpha"] = true
	if err := r.svc.UnlinkScenario(ctx, "alpha", rep.Revision); err != nil {
		t.Fatalf("UnlinkScenario of a deployed scenario = %v", err)
	}
	if _, ok := r.svc.histories["alpha"]; ok || r.svc.caches["alpha"] != nil {
		t.Fatal("the service remembers the storage that went")
	}
	// The sources stay, the Git storage goes, GitHub is untouched.
	if st := r.status("alpha"); st.Linked || st.Revision != rep.Revision {
		t.Fatalf("status after the unlink = %+v, want it unlinked at %s", st, rep.Revision)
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
	// The trash brings it back linked, every branch and change with it.
	if err := r.library().RestoreFromTrash(ctx, r.trash()[0].Name, "back"); err != nil {
		t.Fatalf("RestoreFromTrash: %v", err)
	}
	after := r.status("back")
	if after.Binding != before.Binding || after.Current.Hash != r.side || len(after.Changes) != 1 || !slices.Equal(after.Branches, before.Branches) {
		t.Fatalf("restored status = %+v, before %+v", after, before)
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
	if h := after.History; len(h) != 4 || h[1].Hash != r.work || h[1].Published || h[2].Hash != r.pushed || !h[2].Published || h[3].Hash != r.seed {
		t.Fatalf("restored history = %+v", h)
	}
	if b, err := os.ReadFile(r.src("restored", "files/draft.py")); err != nil || string(b) != "print('draft 2')\n" {
		t.Fatalf("restored draft = %q, %v", b, err)
	}
	// A scenario without Git storage goes to the trash too.
	writeFile(t, r.src("plain", "scenario.yaml"), "nodes: []\n")
	plain := r.inspect("plain")
	if plain.Linked {
		t.Fatalf("report of an unlinked scenario = %+v", plain)
	}
	if err := lib.Delete(ctx, "plain", plain.Revision); err != nil {
		t.Fatalf("Delete of an unlinked scenario = %v", err)
	}
	if trash := r.trash(); len(trash) != 1 || trash[0].Scenario != "plain" {
		t.Fatalf("trash = %+v", trash)
	}
	for revision, want := range map[string]error{"x": sources.ErrStaleRevision, "": sources.ErrRevisionRequired} {
		if err := r.svc.UnlinkScenario(ctx, "restored", revision); !errors.Is(err, want) {
			t.Fatalf("UnlinkScenario at revision %q = %v, want %v", revision, err, want)
		}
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
	if err := r.svc.UnlinkScenario(ctx, "alpha", rep.Revision); err != nil {
		t.Fatalf("UnlinkScenario after an uncertain push = %v", err)
	}
}

// TestADamagedStorageCanBeUnlinked checks a scenario whose repository or
// binding is gone or unreadable is unlinked like any other.
func TestADamagedStorageCanBeUnlinked(t *testing.T) {
	for name, damage := range map[string]func(gitDir string) error{
		"no repository": func(gitDir string) error { return os.RemoveAll(filepath.Join(gitDir, "repository.git")) },
		"malformed binding": func(gitDir string) error {
			return os.WriteFile(filepath.Join(gitDir, "binding.json"), []byte("{"), 0o600)
		},
		"broken repository": func(gitDir string) error {
			return os.WriteFile(filepath.Join(gitDir, "repository.git", "config"), []byte("[core\n"), 0o600)
		},
		"malformed remote state": func(gitDir string) error {
			return os.WriteFile(filepath.Join(gitDir, "remote.json"), []byte("{"), 0o600)
		},
		"no branch": func(gitDir string) error {
			repo := filepath.Join(gitDir, "repository.git")
			return errors.Join(os.RemoveAll(filepath.Join(repo, "refs", "heads")), os.RemoveAll(filepath.Join(repo, "packed-refs")))
		},
		"no objects": func(gitDir string) error {
			objects := filepath.Join(gitDir, "repository.git", "objects")
			return errors.Join(os.RemoveAll(objects), os.Mkdir(objects, 0o700))
		},
		"no binding": func(gitDir string) error { return os.Remove(filepath.Join(gitDir, "binding.json")) },
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			path, _ := f.bareSource("lab.git", repoFiles)
			rev := f.importPlant("plant", path).Revision
			if err := damage(filepath.Join(f.root, "plant", ".heracles", "git")); err != nil {
				t.Fatal(err)
			}
			want := ErrRecoveryNeeded
			switch name {
			case "no repository":
				want = ErrRepositoryMissing
			case "malformed remote state":
				want = nil // The status of a local link does not read it.
			}
			if _, err := f.svc.Status(t.Context(), "plant"); !errors.Is(err, want) {
				t.Fatalf("Status = %v, want %v", err, want)
			}
			if rep := f.inspect("plant"); !rep.Linked || rep.StorageDamaged != (want != nil) || rep.Revision != rev {
				t.Fatalf("report = %+v", rep)
			}
			if err := f.svc.UnlinkScenario(t.Context(), "plant", rev); err != nil {
				t.Fatalf("UnlinkScenario = %v", err)
			}
			if _, err := f.svc.LinkScenario(t.Context(), "plant", rev, LinkRequest{RepositoryPath: path, Branch: "main", ScenarioPath: "scenarios/plant"}); err != nil {
				t.Fatalf("linking it again = %v", err)
			}
		})
	}
}

func TestInspectRemovalOfALocalLink(t *testing.T) {
	f := newFixture(t)
	path, _ := f.bareSource("lab.git", repoFiles)
	f.importPlant("plant", path)
	rep := f.inspect("plant")
	if !rep.Linked || rep.RemotePending || rep.StorageDamaged || len(rep.Branches) != 1 {
		t.Fatalf("report of a local link = %+v", rep)
	}
}

// TestForgetDropsEveryRecordOfTheScenario checks forget clears the cache,
// preparations and comparisons of one scenario and leaves the others.
func TestForgetDropsEveryRecordOfTheScenario(t *testing.T) {
	f := newFixture(t)
	s := f.svc
	s.caches["a"], s.caches["b"] = storage.NewBlobCache(), storage.NewBlobCache()
	s.preparations["a"], s.preparations["b"] = &preparation{}, &preparation{}
	s.histories["a"], s.histories["b"] = cachedHistory{}, cachedHistory{}
	s.relations[relationKey{"a", domainvcs.BaseRemote}] = cachedRelation{}
	s.relations[relationKey{"b", domainvcs.BaseRemote}] = cachedRelation{}

	s.forget("a")

	if _, ok := s.caches["a"]; ok || len(s.caches) != 1 {
		t.Errorf("caches = %v", s.caches)
	}
	if _, ok := s.preparations["a"]; ok || len(s.preparations) != 1 {
		t.Errorf("preparations = %v", s.preparations)
	}
	if _, ok := s.histories["a"]; ok || len(s.histories) != 1 {
		t.Errorf("histories = %v", s.histories)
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
	if !rep.Linked || rep.Revision == "" {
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

// TestGuardRemoval checks a deployed scenario, one that is sending a push and one whose
// last run left something that cannot be cleared are not removed, that a failed removal keeps what the service remembers of the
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
	if err := s.GuardRemoval(t.Context(), "a", never); !errors.Is(err, ErrDeployActive) {
		t.Errorf("GuardRemoval of a deployed scenario = %v, want ErrDeployActive", err)
	}
	delete(f.running.running, "a")
	s.publishing["a"] = true
	if err := s.GuardRemoval(t.Context(), "a", never); !errors.Is(err, ErrRemoteOperationPending) {
		t.Errorf("GuardRemoval during a push = %v, want ErrRemoteOperationPending", err)
	}
	delete(s.publishing, "a")
	boom := errors.New("boom")
	f.running.clearErr = boom
	if err := s.GuardRemoval(t.Context(), "a", never); !errors.Is(err, boom) {
		t.Errorf("GuardRemoval with something left on the host = %v, want why it cannot be cleared", err)
	}
	f.running.clearErr = nil
	if err := s.GuardRemoval(t.Context(), "a", func() error { return boom }); !errors.Is(err, boom) || s.caches["a"] == nil {
		t.Errorf("a failed removal = %v, cache %v; want its error and the cache kept", err, s.caches["a"])
	}
	if err := s.GuardRemoval(t.Context(), "a", func() error { return nil }); err != nil || s.caches["a"] != nil {
		t.Errorf("GuardRemoval = %v, cache %v; want the cache dropped", err, s.caches["a"])
	}
}

// TestAFailedRecoveryCanBeUnlinked checks a scenario whose journal cannot be
// replayed is refused by its status, and reads like any other once unlinked.
func TestAFailedRecoveryCanBeUnlinked(t *testing.T) {
	f := newFixture(t)
	path, _ := f.bareSource("lab.git", repoFiles)
	f.importPlant("plant", path)
	writeFile(t, filepath.Join(f.root, "plant", ".heracles", "git", "transactions", "tx-1", "journal.json"), "{")
	coord, err := sources.New(t.Context(), f.repo, gitOpener{}, slog.New(slog.DiscardHandler), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	f.svc.sources = coord
	if _, err := f.svc.Status(t.Context(), "plant"); !errors.Is(err, ErrRecoveryNeeded) {
		t.Fatalf("Status = %v, want ErrRecoveryNeeded", err)
	}
	if err := f.svc.UnlinkScenario(t.Context(), "plant", f.inspect("plant").Revision); err != nil {
		t.Fatalf("UnlinkScenario = %v", err)
	}
	if st, err := f.svc.Status(t.Context(), "plant"); err != nil || st.Linked {
		t.Fatalf("Status after the unlink = %+v, %v", st, err)
	}
}
