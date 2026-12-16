package vcs

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	domainvcs "heracles/backend/domain/vcs"
)

// advertisements counts the reference advertisements the simulated server
// answered so far: one per fetch of one repository, whether or not a pack
// then had to be downloaded.
func (r *remoteFixture) advertisements() int {
	n := 0
	for _, p := range r.srv.Paths() {
		if strings.HasSuffix(p, "/info/refs") {
			n++
		}
	}
	return n
}

// TestCommitAndPushOnTheBaseBranch is the flow of a fork synchronized on
// GitHub and edited through Heracles: the scenario at the repository root
// is imported from the fork's main, edited, committed on main itself -- no
// work branch -- and pushed to the fork's main explicitly, with the preview
// naming the base branch and every file; a push over a remote that moved is
// refused without overwriting it.
func TestCommitAndPushOnTheBaseBranch(t *testing.T) {
	r := newRemoteFixture(t)
	head := r.seedRoot()
	ctx := context.Background()
	r.importRoot("genesis")
	r.publishTo("genesis", "owner", "repo")

	// Save, then commit: the commit lands on the base branch itself.
	local := r.commitEdit("genesis", "print('mine')\n")
	st := r.status("genesis")
	if st.Binding.WorkBranch != "" || st.Current.Hash != local || st.Base.Hash != local {
		t.Fatalf("status after a commit on the base = %+v", st)
	}
	if st.Remote.Base.Kind != RelationAhead || st.Remote.Base.LocalOnly != 1 || !st.Remote.Publication.Known || st.Remote.Publication.LocalOnly != 1 {
		t.Fatalf("remote comparisons after the commit = %+v", st.Remote)
	}

	// The preview names the base branch, the commit and the files; nothing
	// lies outside a root scenario.
	p, err := r.svc.PreviewPush(ctx, r.auth, "genesis")
	if err != nil || p.Blocked != nil || p.Destination.ID != 100 || p.Branch != "trunk" || p.RemoteHead != head || p.LocalHead != local {
		t.Fatalf("PreviewPush = %+v, %v", p, err)
	}
	if len(p.Commits) != 1 || p.Commits[0].Hash != local || len(p.Changes) != 1 || p.Changes[0].Path != "src/files/run.py" || p.ChangesCapped || len(p.OutsideChanges) != 0 {
		t.Fatalf("preview content = commits %+v, changes %+v, outside %+v", p.Commits, p.Changes, p.OutsideChanges)
	}
	if r.srv.Pushes.Load() != 0 {
		t.Fatal("the preview sent something")
	}

	// The push publishes exactly the previewed commit on main, non-forced.
	res, err := r.svc.Push(ctx, r.auth, "genesis", PushRequest{ExpectedBinding: st.Binding.State, ExpectedLocalHead: local, ExpectedRemoteHead: head})
	if err != nil || res.Outcome != PushPublished || res.Commit != local {
		t.Fatalf("Push = %+v, %v", res, err)
	}
	if got := r.srv.Branch("owner", "repo", "trunk"); got != local {
		t.Fatalf("remote trunk = %s, want %s", got, local)
	}
	// The one remote branch is recorded under both names that denote it:
	// the base's and the publication's.
	after := r.status("genesis").Remote
	if after.BaseHead != local || after.PublicationHead != local || after.Base.Kind != RelationSame || after.Publication.Kind != RelationSame || after.Pending != nil {
		t.Fatalf("remote status after the push = %+v", after)
	}
	if p, err := r.svc.PreviewPush(ctx, r.auth, "genesis"); err != nil || !errors.Is(p.Blocked, ErrNothingToPush) {
		t.Fatalf("preview after the push = %+v, %v", p, err)
	}

	// A fetch downloads the one repository once, however many names the
	// branch has.
	before := r.advertisements()
	fetched := r.fetch("genesis")
	if r.advertisements()-before != 1 || fetched.Remote.BaseHead != local || fetched.Remote.PublicationHead != local {
		t.Fatalf("fetch of a base published to itself: %d fetches, remote %+v", r.advertisements()-before, fetched.Remote)
	}

	// A pull request needs a work branch distinct from the base.
	if _, err := r.svc.PreviewPullRequest(ctx, r.auth, "genesis"); !errors.Is(err, ErrNoWorkBranch) {
		t.Fatalf("PreviewPullRequest on the base = %v, want ErrNoWorkBranch", err)
	}

	// The remote advanced after the preview: the push from the stale
	// preview is refused with nothing sent, and after a fetch the preview
	// shows the divergence instead of offering anything.
	theirs := r.advance("owner", "trunk", "src", map[string]string{"scenario.yaml": rootFiles["src/scenario.yaml"], "files/run.py": "print('theirs')\n"})
	next := r.commitEdit("genesis", "print('mine again')\n")
	st = r.status("genesis")
	if _, err := r.svc.Push(ctx, r.auth, "genesis", PushRequest{ExpectedBinding: st.Binding.State, ExpectedLocalHead: next, ExpectedRemoteHead: local}); !errors.Is(err, ErrRemoteChanged) {
		t.Fatalf("Push over a moved main = %v, want ErrRemoteChanged", err)
	}
	if got := r.srv.Branch("owner", "repo", "trunk"); got != theirs {
		t.Fatal("the remote main was overwritten")
	}
	if r.status("genesis").Remote.Pending != nil {
		t.Fatal("a certain refusal left a pending push")
	}
	r.fetch("genesis")
	if p, err := r.svc.PreviewPush(ctx, r.auth, "genesis"); err != nil || !errors.Is(p.Blocked, ErrDiverged) {
		t.Fatalf("preview of a diverged main = %+v, %v", p, err)
	}

	// A work branch created now carries the selection: pushes go to it.
	r.workBranch("genesis", "work")
	if p, err := r.svc.PreviewPush(ctx, r.auth, "genesis"); err != nil || p.Branch != "work" || p.RemoteHead != "" {
		t.Fatalf("preview after selecting a work branch = %+v, %v", p, err)
	}
}

// TestBaseBranchPublishedToAFork keeps the base repository and the
// publication repository distinct while the base branch itself is selected:
// the fork's main receives the pushes, a sync of the fork on GitHub is
// pulled from it, and nothing is ever published to the base repository.
func TestBaseBranchPublishedToAFork(t *testing.T) {
	r := newRemoteFixture(t)
	head := r.seedRoot()
	r.gh.add(fork)
	_ = r.srv.Repo("me", "repo").Close()
	ctx := context.Background()
	r.importRoot("genesis")
	r.publishTo("genesis", "me", "repo")

	// The fork is empty: the first push creates its main from the base's
	// history, previewed as a new branch.
	st := r.status("genesis")
	p, err := r.svc.PreviewPush(ctx, r.auth, "genesis")
	if err != nil || p.Blocked != nil || p.Destination.ID != 200 || p.Branch != "trunk" || p.RemoteHead != "" {
		t.Fatalf("preview to the empty fork = %+v, %v", p, err)
	}
	if _, err := r.svc.Push(ctx, r.auth, "genesis", PushRequest{ExpectedBinding: st.Binding.State, ExpectedLocalHead: head}); err != nil {
		t.Fatalf("Push to the fork: %v", err)
	}
	if r.srv.Branch("me", "repo", "trunk") != head || r.srv.Branch("owner", "repo", "trunk") != head {
		t.Fatal("the fork's main was not created, or the base moved")
	}
	after := r.status("genesis").Remote
	if after.PublicationHead != head || after.BaseHead != head {
		t.Fatalf("remote status after seeding the fork = %+v", after)
	}

	// A fetch reads the base from the base repository and main from the
	// fork: two downloads, one per repository.
	before := r.advertisements()
	r.fetch("genesis")
	if r.advertisements()-before != 2 {
		t.Fatalf("fetch with a distinct publication: %d fetches, want 2", r.advertisements()-before)
	}

	// The fork's main advances on GitHub (a sync from the base done there):
	// after a fetch it is pulled, fast-forward only, into the local main.
	synced := r.advance("me", "trunk", "src", map[string]string{"scenario.yaml": rootFiles["src/scenario.yaml"], "files/run.py": "print('synced')\n"})
	fetched := r.fetch("genesis")
	if fetched.Remote.PublicationHead != synced || fetched.Remote.Publication.Kind != RelationBehind || fetched.Remote.BaseHead != head {
		t.Fatalf("remote after the fork advanced = %+v", fetched.Remote)
	}
	pulled, err := r.svc.Pull(ctx, "genesis", UpdateRequest{ExpectedRevision: fetched.Revision, ExpectedBinding: fetched.Binding.State, ExpectedHead: head, ExpectedTarget: synced})
	if err != nil || pulled.Outcome != UpdateFastForwarded || !pulled.SourcesReplaced {
		t.Fatalf("Pull of the fork's main = %+v, %v", pulled, err)
	}
	if data, _ := os.ReadFile(r.src("genesis", "files/run.py")); string(data) != "print('synced')\n" {
		t.Fatalf("run.py after the pull = %q", data)
	}
	st = r.status("genesis")
	if st.Current.Hash != synced || st.Base.Hash != synced || st.Remote.Publication.Kind != RelationSame {
		t.Fatalf("status after the pull = %+v (remote %+v)", st, st.Remote)
	}
	// The base repository never received anything.
	if r.srv.Branch("owner", "repo", "trunk") != head {
		t.Fatal("the base repository's main moved")
	}
}

// TestUncertainPushOnTheBaseBranchIsReconciled: an uncertain outcome on the
// base branch is recorded like any other and verified through the same
// reconciliation, which then records the branch under both of its names.
func TestUncertainPushOnTheBaseBranchIsReconciled(t *testing.T) {
	r := newRemoteFixture(t)
	r.seedRoot()
	r.importRoot("genesis")
	r.publishTo("genesis", "owner", "repo")
	local := r.commitEdit("genesis", "print('mine')\n")
	ctx := context.Background()
	r.srv.HangAfterApply(true)
	r.cfg.GitHub.RemoteOperationTimeout = 300 * time.Millisecond
	st := r.status("genesis")
	req := PushRequest{ExpectedBinding: st.Binding.State, ExpectedLocalHead: local, ExpectedRemoteHead: st.Remote.BaseHead}
	if _, err := r.svc.Push(ctx, r.auth, "genesis", req); !errors.Is(err, ErrPushUncertain) {
		t.Fatalf("Push = %v, want ErrPushUncertain", err)
	}
	rs := r.status("genesis").Remote
	if rs.Pending == nil || !rs.Pending.Uncertain || rs.Pending.Branch != "trunk" || rs.Pending.New != local || rs.BaseHead == local {
		t.Fatalf("pending after an uncertain push on the base = %+v (base head %s)", rs.Pending, rs.BaseHead)
	}
	if _, err := r.svc.Push(ctx, r.auth, "genesis", req); !errors.Is(err, ErrPushPending) {
		t.Fatalf("second Push = %v, want ErrPushPending", err)
	}
	r.srv.HangAfterApply(false)
	r.cfg.GitHub.RemoteOperationTimeout = 30 * time.Second
	res, err := r.svc.ReconcilePush(ctx, r.auth, "genesis")
	if err != nil || res.Outcome != PushPublished || res.Commit != local {
		t.Fatalf("ReconcilePush = %+v, %v", res, err)
	}
	after := r.status("genesis").Remote
	if after.Pending != nil || after.BaseHead != local || after.PublicationHead != local {
		t.Fatalf("remote status after the reconciliation = %+v", after)
	}
	// The remote-tracking names both record the verified branch.
	store, err := r.svc.openStore(t.Context(), "genesis")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	for _, name := range []string{domainvcs.RemoteRefName(domainvcs.BaseRemote, "trunk"), domainvcs.RemoteRefName(domainvcs.PublicationRemote, "trunk")} {
		if h, err := store.RemoteRef(name); err != nil || h != local {
			t.Fatalf("%s = %s, %v; want %s", name, h, err, local)
		}
	}
}

// TestPushToAProtectedBaseBranchIsRefused: GitHub's protection of main
// refuses the push, which is told apart from any other rejection; nothing
// moved, no record stays, and the protection is never touched.
func TestPushToAProtectedBaseBranchIsRefused(t *testing.T) {
	r := newRemoteFixture(t)
	head := r.seedRoot()
	r.importRoot("genesis")
	r.publishTo("genesis", "owner", "repo")
	local := r.commitEdit("genesis", "print('mine')\n")
	ctx := context.Background()
	r.srv.RejectWith("protected branch hook declined")
	st := r.status("genesis")
	req := PushRequest{ExpectedBinding: st.Binding.State, ExpectedLocalHead: local, ExpectedRemoteHead: head}
	if _, err := r.svc.Push(ctx, r.auth, "genesis", req); !errors.Is(err, ErrBranchProtected) || errors.Is(err, ErrPushRejected) {
		t.Fatalf("Push to a protected main = %v, want ErrBranchProtected", err)
	}
	if r.srv.Branch("owner", "repo", "trunk") != head || r.status("genesis").Remote.Pending != nil {
		t.Fatal("a protected-branch refusal moved main or left a pending push")
	}
	// Once GitHub's settings allow it, the same explicit push goes through.
	r.srv.RejectWith("")
	if res, err := r.svc.Push(ctx, r.auth, "genesis", req); err != nil || res.Outcome != PushPublished {
		t.Fatalf("Push after the protection was lifted = %+v, %v", res, err)
	}
}

// TestPushPreviewCapsItsChangeLists: the lists of changed and outside paths
// stop at the history page size and say so.
func TestPushPreviewCapsItsChangeLists(t *testing.T) {
	r := newRemoteFixture(t)
	seed := r.seed()
	r.gh.add(fork)
	_ = r.srv.Repo("me", "repo").Close()
	r.importPlant("alpha")
	r.publishTo("alpha", "me", "repo")
	r.workBranch("alpha", "work")
	ctx := context.Background()
	st := r.status("alpha")
	if _, err := r.svc.Push(ctx, r.auth, "alpha", PushRequest{ExpectedBinding: st.Binding.State, ExpectedLocalHead: seed}); err != nil {
		t.Fatalf("seed push to the fork: %v", err)
	}
	// The base moves on with more files outside the scenario than one page
	// holds; the work branch acquires them.
	many := map[string]string{"scenario.yaml": "id: other\nnodes: []\n"}
	for i := 0; i < r.cfg.VCS.HistoryPageSize+2; i++ {
		many[fmt.Sprintf("files/f%02d.txt", i)] = "x\n"
	}
	next := r.advance("owner", "trunk", "scenarios/other/src", many)
	st = r.fetch("alpha")
	if _, err := r.svc.UpdateFromBase(ctx, "alpha", UpdateRequest{ExpectedRevision: st.Revision, ExpectedBinding: st.Binding.State, ExpectedHead: seed, ExpectedTarget: next}); err != nil {
		t.Fatal(err)
	}
	p, err := r.svc.PreviewPush(ctx, r.auth, "alpha")
	if err != nil || p.Blocked != nil {
		t.Fatalf("PreviewPush = %+v, %v", p, err)
	}
	limit := r.cfg.VCS.HistoryPageSize
	if len(p.Changes) != limit || !p.ChangesCapped || len(p.OutsideChanges) != limit || !p.OutsideCapped {
		t.Fatalf("caps: %d changes (capped %v), %d outside (capped %v); want %d each, capped", len(p.Changes), p.ChangesCapped, len(p.OutsideChanges), p.OutsideCapped, limit)
	}
	for _, c := range p.OutsideChanges {
		if domainvcs.InScenario("scenarios/plant", c.Path) {
			t.Fatalf("%s listed as outside the scenario", c.Path)
		}
	}
}

func TestFetchPlanGroupsByRepository(t *testing.T) {
	baseRepo := RemoteRepository{ID: 100, Owner: "owner", Name: "repo"}
	forkRepo := RemoteRepository{ID: 200, Owner: "me", Name: "repo"}
	var plan fetchPlan
	plan.addPull(baseRepo, "trunk")
	plan.addPull(baseRepo, "trunk")
	plan.addPull(baseRepo, "work")
	plan.addPull(forkRepo, "trunk")
	if len(plan.pulls) != 2 {
		t.Fatalf("pulls = %+v, want one per repository", plan.pulls)
	}
	if plan.pulls[0].repo != baseRepo || strings.Join(plan.pulls[0].branches, ",") != "trunk,work" {
		t.Fatalf("base pull = %+v: a branch is downloaded once per repository", plan.pulls[0])
	}
	if plan.pulls[1].repo != forkRepo || strings.Join(plan.pulls[1].branches, ",") != "trunk" {
		t.Fatalf("fork pull = %+v", plan.pulls[1])
	}
}

func TestTrackingRefsNameEveryReferenceOfABranch(t *testing.T) {
	baseRepo := RemoteRepository{ID: 100, Owner: "owner", Name: "repo"}
	forkRepo := RemoteRepository{ID: 200, Owner: "me", Name: "repo"}
	toBase := Binding{BaseBranch: "trunk", Remote: Remote{Provider: "github.com", Base: baseRepo, Publication: baseRepo}}
	toFork := Binding{BaseBranch: "trunk", Remote: Remote{Provider: "github.com", Base: baseRepo, Publication: forkRepo}}
	unpublished := Binding{BaseBranch: "trunk", Remote: Remote{Provider: "github.com", Base: baseRepo}}
	cases := []struct {
		name   string
		b      Binding
		repo   RemoteRepository
		branch string
		want   string
	}{
		{"base branch on the base, published to the base itself", toBase, baseRepo, "trunk", "base/trunk,publication/trunk"},
		{"work branch on the base, published to the base itself", toBase, baseRepo, "work", "publication/work"},
		{"base branch on the base, published to a fork", toFork, baseRepo, "trunk", "base/trunk"},
		{"base branch on the fork", toFork, forkRepo, "trunk", "publication/trunk"},
		{"work branch on the fork", toFork, forkRepo, "work", "publication/work"},
		{"base branch on the base, no publication", unpublished, baseRepo, "trunk", "base/trunk"},
		{"other branch on the base, no publication", unpublished, baseRepo, "work", ""},
	}
	for _, c := range cases {
		if got := strings.Join(trackingRefs(c.b, c.repo, c.branch), ","); got != c.want {
			t.Fatalf("%s: trackingRefs = %q, want %q", c.name, got, c.want)
		}
	}
}
