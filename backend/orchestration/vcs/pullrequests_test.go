package vcs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	domaingithub "heracles/backend/domain/github"
	"heracles/backend/orchestration/editing"
	"heracles/backend/orchestration/sources"
)

// prFixture is a remote fixture whose scenario alpha has its work branch
// published with one commit the base branch lacks.
type prFixture struct {
	*remoteFixture
	seed, local string
}

// newPRFixture imports alpha, chooses owner/name as its publication (extra
// adds repositories to the fake GitHub first), commits one edit on the work
// branch and pushes it.
func newPRFixture(t *testing.T, owner, name string, extra ...domaingithub.Repository) *prFixture {
	t.Helper()
	r := newRemoteFixture(t)
	seed := r.seed()
	for _, repo := range extra {
		r.gh.add(repo)
		_ = r.srv.Repo(repo.Owner, repo.Name).Close()
	}
	r.importPlant("alpha")
	r.publishTo("alpha", owner, name)
	r.workBranch("alpha", "work")
	local := r.commitEdit("alpha", "print('mine')\n")
	r.push("alpha", local)
	return &prFixture{remoteFixture: r, seed: seed, local: local}
}

// push publishes id's work branch at local.
func (r *remoteFixture) push(id, local string) {
	r.t.Helper()
	st := r.status(id)
	if _, err := r.svc.Push(context.Background(), r.auth, id, PushRequest{ExpectedBinding: st.Binding.State, ExpectedLocalHead: local}); err != nil {
		r.t.Fatalf("Push: %v", err)
	}
}

// preview reads alpha's pull request preview and fails the test on error.
func (r *remoteFixture) preview() PullRequestPreview {
	r.t.Helper()
	p, err := r.svc.PreviewPullRequest(context.Background(), r.auth, "alpha")
	if err != nil {
		r.t.Fatalf("PreviewPullRequest: %v", err)
	}
	return p
}

// create confirms a creation for alpha.
func (r *remoteFixture) create(req PullRequestRequest) (PullRequestResult, error) {
	return r.svc.CreatePullRequest(context.Background(), r.auth, "alpha", req)
}

// restart replaces the service with a new one over the same scenarios, as
// a restart of the backend does: only what is on disk survives.
func (r *remoteFixture) restart() {
	r.t.Helper()
	coord, err := sources.New(context.Background(), r.repo, gitOpener{}, slog.New(slog.DiscardHandler), time.Hour)
	if err != nil {
		r.t.Fatal(err)
	}
	r.coord = coord
	r.editing = editing.New(r.cfg, coord, func() time.Time { return r.clock })
	r.svc = New(r.cfg, discardLogger, r.running, coord, gitOpener{srv: r.srv}, r.gh, r.editing)
	r.svc.now = func() time.Time { return r.clock }
}

// request confirms preview p with its suggested title and description.
func request(p PullRequestPreview) PullRequestRequest {
	return PullRequestRequest{ExpectedBinding: p.BindingState, HeadSHA: p.Head.SHA, BaseSHA: p.Base.SHA, Title: p.SuggestedTitle, Body: p.SuggestedBody}
}

// baseRepository is the base repository's identity as the service names it.
var baseRepository = RemoteRepository{ID: 100, Owner: "owner", Name: "repo"}

func TestPullRequestWithinTheBaseRepository(t *testing.T) {
	r := newPRFixture(t, "owner", "repo")
	p := r.preview()
	if p.Blocked != nil || p.Account != fakeLogin ||
		p.Head != (PullRequestSide{Repository: baseRepository, Branch: "work", SHA: r.local}) ||
		p.Base != (PullRequestSide{Repository: baseRepository, Branch: "trunk", SHA: r.seed}) {
		t.Fatalf("preview = %+v", p)
	}
	if p.LocalHead != r.local || p.MergeBase != r.seed || p.MultipleMergeBases || len(p.Commits) != 1 || p.Commits[0].Hash != r.local ||
		p.Unpublished != 0 || p.Uncommitted != 0 || p.Open != nil || len(p.Others) != 0 || p.ListTruncated || p.BindingState != r.status("alpha").Binding.State {
		t.Fatalf("proposal = %+v", p)
	}
	if !p.ChangesComplete || p.PatchTruncated || len(p.Changes) != 1 || p.Changes[0].Path != "scenarios/plant/src/files/run.py" ||
		p.Changes[0].Kind != ChangeModified || !strings.Contains(p.Changes[0].Patch, "+print('mine')") || p.OutsideChanges != 0 || p.ScenarioPath != "scenarios/plant" {
		t.Fatalf("changes = %+v", p.Changes)
	}
	if p.SuggestedTitle != "edit" || p.SuggestedBody != "- edit\n" {
		t.Fatalf("suggestion = %q, %q", p.SuggestedTitle, p.SuggestedBody)
	}
	// Previewing created nothing.
	if r.gh.creates != 0 {
		t.Fatal("a preview reached the creation endpoint")
	}
	req := request(p)
	req.Title, req.Body = "Mine", "Edited run.py."
	res, err := r.create(req)
	if err != nil || res.Outcome != PullRequestCreated || res.HeadMoved || res.PullRequest == nil || res.PullRequest.Number != 1 ||
		res.PullRequest.URL != "https://github.com/owner/repo/pull/1" || res.PullRequest.State != PullRequestOpen ||
		res.PullRequest.HeadSHA != r.local || res.PullRequest.BaseSHA != r.seed || res.PullRequest.Author != fakeLogin {
		t.Fatalf("CreatePullRequest = %+v, %v", res, err)
	}
	if got := r.gh.requests; len(got) != 1 || got[0] != (domaingithub.NewPullRequest{Title: "Mine", Body: "Edited run.py.", Head: "work", Base: "trunk"}) {
		t.Fatalf("creation requests = %+v", got)
	}
	if rs := r.status("alpha").Remote; rs.PendingPullRequest != nil || rs.PullRequestInFlight {
		t.Fatalf("remote status after the creation = %+v", rs)
	}
	// The pair's open pull request is shown, and confirming again reuses it.
	again := r.preview()
	if again.Open == nil || again.Open.Number != 1 || again.Open.Title != "Mine" || again.Blocked != nil {
		t.Fatalf("preview with an open pull request = %+v", again)
	}
	res, err = r.create(request(again))
	if err != nil || res.Outcome != PullRequestReused || res.PullRequest.Number != 1 || r.gh.creates != 1 {
		t.Fatalf("second CreatePullRequest = %+v, %v (creates %d)", res, err, r.gh.creates)
	}
	// Nothing was ever pushed, saved or committed by the pull request.
	if h := r.srv.Branch("owner", "repo", "work"); h != r.local {
		t.Fatalf("remote work = %s", h)
	}
	if st := r.status("alpha"); st.Current.Hash != r.local || len(st.Changes) != 0 {
		t.Fatalf("local work after the pull request = %s, %d changes", st.Current.Hash, len(st.Changes))
	}
}

func TestPullRequestFromAForkNamesTheHeadAsGitHubRequires(t *testing.T) {
	sameOwner := domaingithub.Repository{RepositoryRef: domaingithub.RepositoryRef{ID: 300, Owner: "owner", Name: "repo-copy"}, DefaultBranch: "trunk", Fork: true,
		Parent: &domaingithub.RepositoryRef{ID: 100, Owner: "owner", Name: "repo"}, Source: &domaingithub.RepositoryRef{ID: 100, Owner: "owner", Name: "repo"}}
	for _, c := range []struct {
		repo           domaingithub.Repository
		head, headRepo string
	}{
		{fork, "me:work", ""},
		{sameOwner, "owner:work", "repo-copy"},
	} {
		t.Run(c.repo.Owner+"/"+c.repo.Name, func(t *testing.T) {
			r := newPRFixture(t, c.repo.Owner, c.repo.Name, c.repo)
			// An open pull request of a branch of the same name in the base
			// repository is another pair: never taken for this one.
			baseRef := base.RepositoryRef
			r.gh.pulls = append(r.gh.pulls, domaingithub.PullRequest{Number: 1, State: "open", Title: "theirs", Author: "someone",
				HTMLURL: "https://github.com/owner/repo/pull/1",
				Head:    domaingithub.PullRequestRef{Repository: &baseRef, Branch: "work", SHA: r.seed},
				Base:    domaingithub.PullRequestRef{Repository: &baseRef, Branch: "trunk", SHA: r.seed}})
			p := r.preview()
			if p.Blocked != nil || p.Head.Repository.ID != c.repo.ID || p.Base.Repository.ID != 100 || p.Head.SHA != r.local || p.Open != nil {
				t.Fatalf("preview from the fork = %+v", p)
			}
			res, err := r.create(request(p))
			if err != nil || res.Outcome != PullRequestCreated || res.PullRequest.Number != 2 || res.PullRequest.URL != "https://github.com/owner/repo/pull/2" {
				t.Fatalf("CreatePullRequest = %+v, %v", res, err)
			}
			if got := r.gh.requests[0]; got.Head != c.head || got.HeadRepo != c.headRepo || got.Base != "trunk" {
				t.Fatalf("creation request = %+v", got)
			}
			if again := r.preview(); again.Open == nil || again.Open.Number != 2 {
				t.Fatalf("preview after the creation = %+v", again)
			}
		})
	}
}

func TestClosedAndMergedPullRequestsAreShownNeverReused(t *testing.T) {
	r := newPRFixture(t, "owner", "repo")
	if _, err := r.create(request(r.preview())); err != nil {
		t.Fatal(err)
	}
	r.gh.setPullState(1, true)
	p := r.preview()
	if p.Open != nil || len(p.Others) != 1 || p.Others[0].Number != 1 || p.Others[0].State != PullRequestMerged || p.Blocked != nil {
		t.Fatalf("preview after the merge = %+v", p)
	}
	// A new proposal is an explicit creation, never a reopening.
	res, err := r.create(request(p))
	if err != nil || res.Outcome != PullRequestCreated || res.PullRequest.Number != 2 {
		t.Fatalf("CreatePullRequest after the merge = %+v, %v", res, err)
	}
	r.gh.setPullState(2, false)
	p = r.preview()
	if p.Open != nil || len(p.Others) != 2 || p.Others[0].State != PullRequestClosed || p.Others[1].State != PullRequestMerged {
		t.Fatalf("preview after the close = %+v", p)
	}
}

func TestPullRequestProposesOnlyPublishedFetchedWork(t *testing.T) {
	ctx := context.Background()
	t.Run("never pushed", func(t *testing.T) {
		r := newRemoteFixture(t)
		seed := r.seed()
		r.importPlant("alpha")
		r.publishTo("alpha", "owner", "repo")
		r.workBranch("alpha", "work")
		local := r.commitEdit("alpha", "print('mine')\n")
		p := r.preview()
		if !errors.Is(p.Blocked, ErrHeadNotPublished) || p.Head.SHA != "" || p.Unpublished != 1 || p.UnpublishedCapped {
			t.Fatalf("preview of an unpushed branch = %+v", p)
		}
		st := r.status("alpha")
		if _, err := r.create(PullRequestRequest{ExpectedBinding: st.Binding.State, HeadSHA: local, BaseSHA: seed, Title: "t"}); !errors.Is(err, ErrHeadNotPublished) {
			t.Fatalf("CreatePullRequest of an unpushed branch = %v", err)
		}
		if r.gh.creates != 0 || r.srv.Branch("owner", "repo", "work") != "" || r.status("alpha").Remote.PendingPullRequest != nil {
			t.Fatal("the refused creation pushed, created, or left a record")
		}
	})
	t.Run("local commits after the push", func(t *testing.T) {
		r := newPRFixture(t, "owner", "repo")
		next := r.commitEdit("alpha", "print('again')\n")
		p := r.preview()
		if !errors.Is(p.Blocked, ErrHeadNotPublished) || p.Head.SHA != r.local || p.LocalHead != next || p.Unpublished != 1 {
			t.Fatalf("preview with an unpushed commit = %+v", p)
		}
		// Neither the published head nor the local one can be proposed: one
		// is not the local branch any more, the other is not on GitHub.
		if _, err := r.create(request(p)); !errors.Is(err, ErrPreviewStale) {
			t.Fatalf("CreatePullRequest of the published head = %v", err)
		}
		req := request(p)
		req.HeadSHA = next
		if _, err := r.create(req); !errors.Is(err, ErrPreviewStale) {
			t.Fatalf("CreatePullRequest of the unpushed head = %v", err)
		}
		if r.gh.creates != 0 || r.srv.Branch("owner", "repo", "work") != r.local {
			t.Fatal("a refused creation pushed or created")
		}
	})
	t.Run("uncommitted changes stay local", func(t *testing.T) {
		r := newPRFixture(t, "owner", "repo")
		writeFile(t, r.src("alpha", "files/draft.py"), "print('draft')\n")
		p := r.preview()
		if p.Blocked != nil || p.Uncommitted != 1 || len(p.Changes) != 1 {
			t.Fatalf("preview with uncommitted work = %+v", p)
		}
		res, err := r.create(request(p))
		if err != nil || res.PullRequest.HeadSHA != r.local {
			t.Fatalf("CreatePullRequest = %+v, %v", res, err)
		}
		if st := r.status("alpha"); len(st.Changes) != 1 || st.Current.Hash != r.local {
			t.Fatal("the creation committed the saved changes")
		}
	})
	t.Run("nothing to propose", func(t *testing.T) {
		r := newRemoteFixture(t)
		seed := r.seed()
		r.importPlant("alpha")
		r.publishTo("alpha", "owner", "repo")
		r.workBranch("alpha", "work")
		r.push("alpha", seed)
		p := r.preview()
		if !errors.Is(p.Blocked, ErrNothingToPropose) || len(p.Changes) != 0 {
			t.Fatalf("preview of an empty proposal = %+v", p)
		}
		req := request(p)
		req.Title = "empty"
		if _, err := r.create(req); !errors.Is(err, ErrNothingToPropose) || r.gh.creates != 0 {
			t.Fatalf("CreatePullRequest of an empty proposal = %v", err)
		}
	})
	t.Run("published by someone else", func(t *testing.T) {
		r := newPRFixture(t, "owner", "repo")
		theirs := r.advance("owner", "work", "docs", map[string]string{"notes.md": "theirs\n"})
		if p := r.preview(); !errors.Is(p.Blocked, ErrRemoteNotFetched) || p.Head.SHA != theirs {
			t.Fatalf("preview before the fetch = %+v", p)
		}
		r.fetch("alpha")
		p := r.preview()
		if !errors.Is(p.Blocked, ErrRemoteChanged) {
			t.Fatalf("preview of a branch behind the published one = %+v", p)
		}
		if _, err := r.svc.CreatePullRequest(ctx, r.auth, "alpha", request(p)); !errors.Is(err, ErrPreviewStale) || r.gh.creates != 0 {
			t.Fatalf("CreatePullRequest = %v", err)
		}
	})
}

func TestPullRequestWaitsForAPendingPush(t *testing.T) {
	r := newPRFixture(t, "owner", "repo")
	next := r.commitEdit("alpha", "print('again')\n")
	r.srv.HangBeforeApply(true)
	r.cfg.GitHub.RemoteOperationTimeout = 300 * time.Millisecond
	st := r.status("alpha")
	if _, err := r.svc.Push(context.Background(), r.auth, "alpha", PushRequest{ExpectedBinding: st.Binding.State, ExpectedLocalHead: next, ExpectedRemoteHead: r.local}); !errors.Is(err, ErrPushUncertain) {
		t.Fatalf("Push = %v, want ErrPushUncertain", err)
	}
	r.srv.HangBeforeApply(false)
	r.cfg.GitHub.RemoteOperationTimeout = 30 * time.Second
	p := r.preview()
	if !errors.Is(p.Blocked, ErrPushPending) {
		t.Fatalf("preview with a pending push = %+v", p)
	}
	req := request(p)
	req.HeadSHA = next
	if _, err := r.create(req); !errors.Is(err, ErrPushPending) || r.gh.creates != 0 {
		t.Fatalf("CreatePullRequest with a pending push = %v", err)
	}
}

func TestUncertainPullRequestCreationIsReconciled(t *testing.T) {
	ctx := context.Background()
	for _, created := range []bool{true, false} {
		name := "not created"
		if created {
			name = "created"
		}
		t.Run(name, func(t *testing.T) {
			r := newPRFixture(t, "owner", "repo")
			p := r.preview()
			lost := fmt.Errorf("%w: connection reset", domaingithub.ErrOutcomeUnknown)
			if created {
				r.gh.lostAnswer = lost
			} else {
				r.gh.createErr = lost
			}
			if _, err := r.create(request(p)); !errors.Is(err, ErrPullRequestUncertain) {
				t.Fatalf("CreatePullRequest = %v, want ErrPullRequestUncertain", err)
			}
			pending := r.status("alpha").Remote.PendingPullRequest
			if pending == nil || !pending.Uncertain || pending.HeadSHA != r.local || pending.BaseSHA != r.seed || pending.HeadBranch != "work" ||
				pending.BaseBranch != "trunk" || pending.HeadRepositoryID != 100 || pending.BaseRepositoryID != 100 || pending.Title != "edit" {
				t.Fatalf("pending after an uncertain creation = %+v", pending)
			}
			r.gh.lostAnswer, r.gh.createErr = nil, nil
			// Never retried blindly: another creation waits for the
			// verification, and the preview says why.
			if _, err := r.create(request(p)); !errors.Is(err, ErrPullRequestPending) || r.gh.creates != 1 {
				t.Fatalf("second CreatePullRequest = %v (creates %d)", err, r.gh.creates)
			}
			if again := r.preview(); !errors.Is(again.Blocked, ErrPullRequestPending) {
				t.Fatalf("preview with a pending creation = %+v", again)
			}
			// Nor can the publication change under it: the record needs it.
			r.gh.add(fork)
			st := r.status("alpha")
			if _, err := r.svc.SetPublication(ctx, r.auth, "alpha", st.Binding.State, "me", "repo"); !errors.Is(err, ErrPullRequestPending) {
				t.Fatalf("SetPublication with a pending creation = %v", err)
			}
			// The record survives a restart of the backend.
			r.restart()
			if r.status("alpha").Remote.PendingPullRequest == nil {
				t.Fatal("the pending creation was lost on restart")
			}
			// GitHub unreachable: the record stays.
			r.gh.listErr = fmt.Errorf("%w: down", domaingithub.ErrUnavailable)
			if _, err := r.svc.ReconcilePullRequest(ctx, r.auth, "alpha"); !errors.Is(err, ErrRemoteUnavailable) {
				t.Fatalf("ReconcilePullRequest(unavailable) = %v", err)
			}
			r.gh.listErr = nil
			if !created {
				// A cut listing proves no absence: the record stays.
				r.gh.listTruncated = true
				if _, err := r.svc.ReconcilePullRequest(ctx, r.auth, "alpha"); !errors.Is(err, ErrPullRequestUncertain) {
					t.Fatalf("ReconcilePullRequest(truncated) = %v", err)
				}
				r.gh.listTruncated = false
			}
			if r.status("alpha").Remote.PendingPullRequest == nil {
				t.Fatal("an unverifiable creation lost its record")
			}
			res, err := r.svc.ReconcilePullRequest(ctx, r.auth, "alpha")
			want := PullRequestNotCreated
			if created {
				want = PullRequestCreated
			}
			if err != nil || res.Outcome != want || (created && (res.PullRequest == nil || res.PullRequest.Number != 1)) {
				t.Fatalf("ReconcilePullRequest = %+v, %v; want %v", res, err, want)
			}
			if r.status("alpha").Remote.PendingPullRequest != nil {
				t.Fatal("a verified creation kept its record")
			}
			if !created {
				// Verified absent: a new creation may go ahead.
				if res, err := r.create(request(r.preview())); err != nil || res.Outcome != PullRequestCreated {
					t.Fatalf("CreatePullRequest after verification = %+v, %v", res, err)
				}
			}
			if len(r.gh.pulls) != 1 {
				t.Fatalf("GitHub holds %d pull requests, want 1", len(r.gh.pulls))
			}
			if res, err := r.svc.ReconcilePullRequest(ctx, r.auth, "alpha"); err != nil || res.Outcome != PullRequestNothingPending {
				t.Fatalf("ReconcilePullRequest with nothing pending = %+v, %v", res, err)
			}
		})
	}
}

func TestACreationInterruptedByTheEndOfTheAuthorizationStaysUncertain(t *testing.T) {
	r := newPRFixture(t, "owner", "repo")
	p := r.preview()
	// The request reached GitHub, which created the pull request; the logout
	// comes while the answer is on its way.
	r.gh.onCreate = r.auth.cancel
	r.gh.lostAnswer = fmt.Errorf("%w: %w", domaingithub.ErrOutcomeUnknown, context.Canceled)
	if _, err := r.create(request(p)); !errors.Is(err, ErrPullRequestUncertain) {
		t.Fatalf("CreatePullRequest = %v, want ErrPullRequestUncertain", err)
	}
	if pending := r.status("alpha").Remote.PendingPullRequest; pending == nil || !pending.Uncertain {
		t.Fatalf("pending = %+v", pending)
	}
	if len(r.gh.pulls) != 1 {
		t.Fatal("the pull request was not created in this scenario")
	}
}

func TestOnlyOnePullRequestCreationRunsAtATime(t *testing.T) {
	r := newPRFixture(t, "owner", "repo")
	p := r.preview()
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	r.gh.onCreate = func() { once.Do(func() { close(entered); <-release }) }
	done := make(chan error, 1)
	go func() {
		_, err := r.create(request(p))
		done <- err
	}()
	<-entered
	// A double click, a push and a verification all wait for the creation.
	if _, err := r.create(request(p)); !errors.Is(err, ErrPullRequestPending) {
		t.Fatalf("concurrent CreatePullRequest = %v", err)
	}
	st := r.status("alpha")
	if !st.Remote.PullRequestInFlight || st.Remote.PendingPullRequest == nil {
		t.Fatalf("remote status during the creation = %+v", st.Remote)
	}
	if _, err := r.svc.Push(context.Background(), r.auth, "alpha", PushRequest{ExpectedBinding: st.Binding.State, ExpectedLocalHead: r.local}); !errors.Is(err, ErrPushPending) {
		t.Fatalf("Push during the creation = %v", err)
	}
	if _, err := r.svc.ReconcilePullRequest(context.Background(), r.auth, "alpha"); !errors.Is(err, ErrPullRequestPending) {
		t.Fatalf("ReconcilePullRequest during the creation = %v", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("CreatePullRequest = %v", err)
	}
	if r.gh.creates != 1 {
		t.Fatalf("creates = %d, want 1", r.gh.creates)
	}
	res, err := r.create(request(p))
	if err != nil || res.Outcome != PullRequestReused || len(r.gh.pulls) != 1 {
		t.Fatalf("CreatePullRequest after the creation = %+v, %v", res, err)
	}
}

func TestPullRequestRefusesAPreviewOvertakenOnGitHub(t *testing.T) {
	t.Run("base moved", func(t *testing.T) {
		r := newPRFixture(t, "owner", "repo")
		p := r.preview()
		r.advance("owner", "trunk", "docs", map[string]string{"notes.md": "upstream\n"})
		if _, err := r.create(request(p)); !errors.Is(err, ErrPreviewStale) || r.gh.creates != 0 {
			t.Fatalf("CreatePullRequest over a moved base = %v", err)
		}
		if r.status("alpha").Remote.PendingPullRequest != nil {
			t.Fatal("a certain refusal left a pending record")
		}
	})
	t.Run("published head moved", func(t *testing.T) {
		r := newPRFixture(t, "owner", "repo")
		p := r.preview()
		r.advance("owner", "work", "docs", map[string]string{"notes.md": "theirs\n"})
		if _, err := r.create(request(p)); !errors.Is(err, ErrPreviewStale) || r.gh.creates != 0 {
			t.Fatalf("CreatePullRequest over a moved head = %v", err)
		}
	})
	t.Run("base branch deleted", func(t *testing.T) {
		r := newPRFixture(t, "owner", "repo")
		p := r.preview()
		r.srv.DeleteBranch("owner", "repo", "trunk")
		if _, err := r.create(request(p)); !errors.Is(err, ErrBranchNotFound) || r.gh.creates != 0 {
			t.Fatalf("CreatePullRequest toward a deleted base = %v", err)
		}
		if _, err := r.svc.PreviewPullRequest(context.Background(), r.auth, "alpha"); !errors.Is(err, ErrBranchNotFound) {
			t.Fatalf("PreviewPullRequest toward a deleted base = %v", err)
		}
	})
	t.Run("head moved during the creation", func(t *testing.T) {
		r := newPRFixture(t, "owner", "repo")
		r.gh.answer = func(pr *domaingithub.PullRequest) { pr.Head.SHA = r.seed }
		res, err := r.create(request(r.preview()))
		if err != nil || res.Outcome != PullRequestCreated || !res.HeadMoved {
			t.Fatalf("CreatePullRequest = %+v, %v", res, err)
		}
	})
}

func TestPullRequestCreationRefusals(t *testing.T) {
	t.Run("GitHub refuses", func(t *testing.T) {
		for _, c := range []struct {
			name string
			err  error
			want func(error) bool
		}{
			{"forbidden", domaingithub.ErrForbidden, func(err error) bool { return errors.Is(err, ErrRemoteAccessDenied) }},
			{"rate limited", &domaingithub.RateLimitError{RetryAfter: time.Minute}, func(err error) bool {
				var rl *RemoteRateLimitedError
				return errors.As(err, &rl) && rl.RetryAfter == time.Minute
			}},
			{"invalid", &domaingithub.ValidationError{Messages: []string{"Validation Failed"}}, func(err error) bool {
				return errors.Is(err, ErrPullRequestRejected) && strings.Contains(err.Error(), "Validation Failed")
			}},
		} {
			t.Run(c.name, func(t *testing.T) {
				r := newPRFixture(t, "owner", "repo")
				r.gh.createErr = c.err
				if _, err := r.create(request(r.preview())); !c.want(err) {
					t.Fatalf("CreatePullRequest = %v", err)
				}
				if r.status("alpha").Remote.PendingPullRequest != nil || len(r.gh.pulls) != 0 {
					t.Fatal("a certain refusal left a record or a pull request")
				}
			})
		}
	})
	t.Run("created concurrently elsewhere", func(t *testing.T) {
		// Another client opens the pull request between the check and the
		// creation: GitHub's 422 is followed by a search, and the pair's
		// pull request is reused, never duplicated.
		r := newPRFixture(t, "owner", "repo")
		baseRef := base.RepositoryRef
		r.gh.onCreate = func() {
			r.gh.mu.Lock()
			defer r.gh.mu.Unlock()
			r.gh.pulls = append(r.gh.pulls, domaingithub.PullRequest{Number: 1, State: "open", Title: "other client", Author: "someone",
				HTMLURL: "https://github.com/owner/repo/pull/1",
				Head:    domaingithub.PullRequestRef{Repository: &baseRef, Branch: "work", SHA: r.local},
				Base:    domaingithub.PullRequestRef{Repository: &baseRef, Branch: "trunk", SHA: r.seed}})
		}
		res, err := r.create(request(r.preview()))
		if err != nil || res.Outcome != PullRequestReused || res.PullRequest.Title != "other client" || len(r.gh.pulls) != 1 {
			t.Fatalf("CreatePullRequest = %+v, %v", res, err)
		}
	})
	t.Run("answer of another pair", func(t *testing.T) {
		r := newPRFixture(t, "owner", "repo")
		r.gh.answer = func(pr *domaingithub.PullRequest) {
			pr.Head.Repository = &domaingithub.RepositoryRef{ID: 999, Owner: "else", Name: "x"}
		}
		if _, err := r.create(request(r.preview())); !errors.Is(err, ErrPullRequestUncertain) {
			t.Fatalf("CreatePullRequest = %v", err)
		}
		if p := r.status("alpha").Remote.PendingPullRequest; p == nil || !p.Uncertain {
			t.Fatalf("pending = %+v", p)
		}
		r.gh.answer = nil
		res, err := r.svc.ReconcilePullRequest(context.Background(), r.auth, "alpha")
		if err != nil || res.Outcome != PullRequestCreated || res.PullRequest.Number != 1 {
			t.Fatalf("ReconcilePullRequest = %+v, %v", res, err)
		}
	})
	t.Run("invalid confirmations", func(t *testing.T) {
		r := newPRFixture(t, "owner", "repo")
		p := r.preview()
		for name, edit := range map[string]func(*PullRequestRequest){
			"no title":       func(q *PullRequestRequest) { q.Title = " \t" },
			"long title":     func(q *PullRequestRequest) { q.Title = strings.Repeat("t", 257) },
			"long body":      func(q *PullRequestRequest) { q.Body = strings.Repeat("b", 4097) },
			"binary title":   func(q *PullRequestRequest) { q.Title = "\xff" },
			"no head commit": func(q *PullRequestRequest) { q.HeadSHA = "" },
			"no base commit": func(q *PullRequestRequest) { q.BaseSHA = "" },
		} {
			req := request(p)
			edit(&req)
			if _, err := r.create(req); !errors.Is(err, ErrPullRequestInvalid) {
				t.Fatalf("%s: CreatePullRequest = %v", name, err)
			}
		}
		req := request(p)
		req.ExpectedBinding = "old"
		if _, err := r.create(req); !errors.Is(err, ErrBindingChanged) {
			t.Fatalf("CreatePullRequest(stale binding) = %v", err)
		}
		if r.gh.creates != 0 || r.status("alpha").Remote.PendingPullRequest != nil {
			t.Fatal("an invalid confirmation reached GitHub or left a record")
		}
	})
	t.Run("authorization ended before sending", func(t *testing.T) {
		r := newPRFixture(t, "owner", "repo")
		p := r.preview()
		r.auth.cancel()
		if _, err := r.create(request(p)); !errors.Is(err, errAuthEnded) {
			t.Fatalf("CreatePullRequest after the authorization ended = %v", err)
		}
		if r.gh.creates != 0 || r.status("alpha").Remote.PendingPullRequest != nil {
			t.Fatal("an unsent creation reached GitHub or left a record")
		}
	})
	t.Run("not a GitHub proposal", func(t *testing.T) {
		r := newRemoteFixture(t)
		r.seed()
		r.importPlant("alpha")
		if _, err := r.svc.PreviewPullRequest(context.Background(), r.auth, "alpha"); !errors.Is(err, ErrPublicationRequired) {
			t.Fatalf("PreviewPullRequest without a publication = %v", err)
		}
		r.publishTo("alpha", "owner", "repo")
		if _, err := r.svc.PreviewPullRequest(context.Background(), r.auth, "alpha"); !errors.Is(err, ErrNoWorkBranch) {
			t.Fatalf("PreviewPullRequest without a work branch = %v", err)
		}
		writeFile(t, r.src("local", "scenario.yaml"), "id: local\nnodes: []\n")
		if _, err := r.svc.PreviewPullRequest(context.Background(), r.auth, "local"); !errors.Is(err, ErrNotLinked) {
			t.Fatalf("PreviewPullRequest of an unlinked scenario = %v", err)
		}
		if _, err := r.svc.ReconcilePullRequest(context.Background(), r.auth, "local"); !errors.Is(err, ErrNotLinked) {
			t.Fatalf("ReconcilePullRequest of an unlinked scenario = %v", err)
		}
	})
}

func TestPullRequestPreviewShowsTheWholeProposal(t *testing.T) {
	r := newRemoteFixture(t)
	seed := r.seed()
	r.importPlant("alpha")
	r.publishTo("alpha", "owner", "repo")
	r.workBranch("alpha", "work")
	r.push("alpha", seed)
	// Commits from elsewhere on the published work branch: a rename and a
	// binary file in the scenario, a file outside it, another scenario
	// removed.
	r.advance("owner", "work", "scenarios/plant/src/files", map[string]string{"main.py": "print('v1')\n", "image.bin": "\x00\x01\x02\x03binary"})
	r.advance("owner", "work", "docs", map[string]string{"guide.md": "outside\n"})
	theirs := r.advance("owner", "work", "scenarios/other", nil)
	st := r.fetch("alpha")
	if _, err := r.svc.Pull(context.Background(), "alpha", UpdateRequest{ExpectedRevision: st.Revision, ExpectedBinding: st.Binding.State, ExpectedHead: seed, ExpectedTarget: theirs}); err != nil {
		t.Fatalf("Pull: %v", err)
	}
	p := r.preview()
	if p.Blocked != nil || len(p.Commits) != 3 || !p.ChangesComplete || p.PatchTruncated || len(p.Changes) != 4 || p.OutsideChanges != 2 {
		t.Fatalf("preview = %+v", p)
	}
	byPath := map[string]Change{}
	for _, c := range p.Changes {
		byPath[c.Path] = c
	}
	if c := byPath["scenarios/plant/src/files/main.py"]; c.Kind != ChangeRenamed || c.FromPath != "scenarios/plant/src/files/run.py" {
		t.Fatalf("rename = %+v", c)
	}
	if c := byPath["scenarios/plant/src/files/image.bin"]; c.Kind != ChangeAdded || c.Textual || c.Patch != "" {
		t.Fatalf("binary file = %+v", c)
	}
	if c := byPath["docs/guide.md"]; c.Kind != ChangeAdded || !strings.Contains(c.Patch, "+outside") {
		t.Fatalf("outside file = %+v", c)
	}
	if c := byPath["scenarios/other/src/scenario.yaml"]; c.Kind != ChangeDeleted {
		t.Fatalf("removed scenario = %+v", c)
	}
	// Patches beyond the budget: every change still listed, nothing blocked.
	r.cfg.GitHub.PullRequestDiffMaxBytes = 8
	if p := r.preview(); !p.PatchTruncated || len(p.Changes) != 4 || p.Blocked != nil {
		t.Fatalf("preview with truncated patches = %+v", p)
	}
	r.cfg.GitHub.PullRequestDiffMaxBytes = 1 << 20
	// More files than the limit: shown as incomplete, never created from
	// here, whoever asks.
	r.cfg.GitHub.PullRequestMaxFiles = 2
	p = r.preview()
	if p.ChangesComplete || len(p.Changes) != 2 || p.OutsideChanges != 2 || !errors.Is(p.Blocked, ErrPreviewIncomplete) {
		t.Fatalf("preview over the file limit = %+v", p)
	}
	if _, err := r.create(request(p)); !errors.Is(err, ErrPreviewIncomplete) || r.gh.creates != 0 {
		t.Fatalf("CreatePullRequest over the file limit = %v", err)
	}
	r.cfg.GitHub.PullRequestMaxFiles = 100
	// A cut listing of the pair's pull requests is reported as such.
	r.gh.listTruncated = true
	if p := r.preview(); !p.ListTruncated {
		t.Fatalf("preview with a cut listing = %+v", p)
	}
}

func TestPullRequestOperationsNeedTheIntegration(t *testing.T) {
	f := newFixture(t)
	auth := newAuth()
	ctx := context.Background()
	if _, err := f.svc.PreviewPullRequest(ctx, auth, "x"); !errors.Is(err, ErrRemoteUnavailable) {
		t.Fatalf("PreviewPullRequest without GitHub = %v", err)
	}
	if _, err := f.svc.CreatePullRequest(ctx, auth, "x", PullRequestRequest{Title: "t", HeadSHA: "h", BaseSHA: "b"}); !errors.Is(err, ErrRemoteUnavailable) {
		t.Fatalf("CreatePullRequest without GitHub = %v", err)
	}
	if _, err := f.svc.ReconcilePullRequest(ctx, auth, "x"); !errors.Is(err, ErrRemoteUnavailable) {
		t.Fatalf("ReconcilePullRequest without GitHub = %v", err)
	}
}

// TestUncertainPullRequestIsReconciledFromTheBase checks a pending creation
// can be verified after a switch to the base branch, which has no work
// branch selected.
func TestUncertainPullRequestIsReconciledFromTheBase(t *testing.T) {
	ctx := context.Background()
	r := newPRFixture(t, "owner", "repo")
	r.gh.lostAnswer = fmt.Errorf("%w: connection reset", domaingithub.ErrOutcomeUnknown)
	if _, err := r.create(request(r.preview())); !errors.Is(err, ErrPullRequestUncertain) {
		t.Fatalf("CreatePullRequest = %v, want ErrPullRequestUncertain", err)
	}
	r.gh.lostAnswer = nil
	st := r.status("alpha")
	if _, err := r.svc.SwitchBranch(ctx, "alpha", st.Revision, st.Binding.State, "trunk"); err != nil {
		t.Fatalf("SwitchBranch(trunk): %v", err)
	}
	res, err := r.svc.ReconcilePullRequest(ctx, r.auth, "alpha")
	if err != nil || res.Outcome != PullRequestCreated {
		t.Fatalf("ReconcilePullRequest from the base = %+v, %v", res, err)
	}
	if r.status("alpha").Remote.PendingPullRequest != nil {
		t.Fatal("the verified creation kept its record")
	}
}
