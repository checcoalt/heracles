package vcs

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	domaingithub "heracles/backend/domain/github"
)

func TestPushPreviewPublishAndRemoteRefusals(t *testing.T) {
	ctx := context.Background()
	setup := func(t *testing.T) (*remoteFixture, string) {
		r := newRemoteFixture(t)
		r.seed()
		r.importPlant("alpha")
		r.publishTo("alpha", "owner", "repo")
		r.workBranch("alpha", "work")
		return r, r.commitEdit("alpha", "print('mine')\n")
	}
	t.Run("publish a new branch", func(t *testing.T) {
		r, local := setup(t)
		p, err := r.svc.PreviewPush(ctx, r.auth, "alpha")
		if err != nil || p.Blocked != nil || p.RemoteHead != "" || p.LocalHead != local || len(p.Commits) != 1 || p.Commits[0].Hash != local || len(p.OutsideChanges) != 0 || p.Destination.ID != 100 {
			t.Fatalf("PreviewPush = %+v, %v", p, err)
		}
		st := r.status("alpha")
		res, err := r.svc.Push(ctx, r.auth, "alpha", PushRequest{ExpectedBinding: st.Binding.State, ExpectedLocalHead: local})
		if err != nil || res.Commit != local {
			t.Fatalf("Push = %+v, %v", res, err)
		}
		if h := r.srv.Branch("owner", "repo", "work"); h != local {
			t.Fatalf("remote work = %s", h)
		}
		after := r.status("alpha").Remote
		if after.PublicationHead != local || after.Publication.Kind != RelationSame {
			t.Fatalf("remote status after the push = %+v", after)
		}
		if p, _ := r.svc.PreviewPush(ctx, r.auth, "alpha"); !errors.Is(p.Blocked, ErrNothingToPush) {
			t.Fatalf("preview after the push = %+v", p)
		}
		// Login and remote operations leave the configured author alone.
		if r.cfg.VCS.AuthorName != "" || r.cfg.VCS.AuthorEmail != "" {
			t.Fatal("a remote operation set the commit author")
		}
	})
	t.Run("read only", func(t *testing.T) {
		r, _ := setup(t)
		r.srv.SetReadOnly(true)
		if _, err := r.svc.PreviewPush(ctx, r.auth, "alpha"); !errors.Is(err, ErrRemoteAccessDenied) {
			t.Fatalf("PreviewPush(read only) = %v", err)
		}
	})
	t.Run("remote moved after the preview", func(t *testing.T) {
		r, local := setup(t)
		st := r.status("alpha")
		if _, err := r.svc.Push(ctx, r.auth, "alpha", PushRequest{ExpectedBinding: st.Binding.State, ExpectedLocalHead: local}); err != nil {
			t.Fatal(err)
		}
		next := r.commitEdit("alpha", "print('again')\n")
		theirs := r.advance("owner", "work", "scenarios/other/src", map[string]string{"scenario.yaml": "x\n"})
		st = r.status("alpha")
		_, err := r.svc.Push(ctx, r.auth, "alpha", PushRequest{ExpectedBinding: st.Binding.State, ExpectedLocalHead: next, ExpectedRemoteHead: local})
		if !errors.Is(err, ErrRemoteChanged) {
			t.Fatalf("Push over a moved remote = %v", err)
		}
		if h := r.srv.Branch("owner", "repo", "work"); h != theirs {
			t.Fatal("someone else's work was overwritten")
		}
		// The preview after a fetch shows the divergence instead.
		r.fetch("alpha")
		if p, err := r.svc.PreviewPush(ctx, r.auth, "alpha"); err != nil || !errors.Is(p.Blocked, ErrDiverged) {
			t.Fatalf("preview of a diverged branch = %+v, %v", p, err)
		}
	})
	t.Run("server refuses", func(t *testing.T) {
		r, local := setup(t)
		r.srv.RejectWith("pre-receive hook declined")
		st := r.status("alpha")
		if _, err := r.svc.Push(ctx, r.auth, "alpha", PushRequest{ExpectedBinding: st.Binding.State, ExpectedLocalHead: local}); !errors.Is(err, ErrPushRejected) || errors.Is(err, ErrBranchProtected) || !strings.Contains(err.Error(), "hook declined") {
			t.Fatalf("Push = %v", err)
		}
	})
	t.Run("protected branch", func(t *testing.T) {
		// GitHub's refusal of a push to a protected branch is told apart from
		// any other rejection: certain, nothing moved, and only GitHub's
		// settings can change it.
		r, local := setup(t)
		r.srv.RejectWith("protected branch hook declined")
		st := r.status("alpha")
		if _, err := r.svc.Push(ctx, r.auth, "alpha", PushRequest{ExpectedBinding: st.Binding.State, ExpectedLocalHead: local}); !errors.Is(err, ErrBranchProtected) || errors.Is(err, ErrPushRejected) {
			t.Fatalf("Push to a protected branch = %v", err)
		}
		if r.srv.Branch("owner", "repo", "work") != "" {
			t.Fatal("a protected-branch refusal moved the branch")
		}
	})
	t.Run("stale preconditions", func(t *testing.T) {
		r, local := setup(t)
		st := r.status("alpha")
		if _, err := r.svc.Push(ctx, r.auth, "alpha", PushRequest{ExpectedBinding: "old", ExpectedLocalHead: local}); !errors.Is(err, ErrBindingChanged) {
			t.Fatalf("Push(binding) = %v", err)
		}
		if _, err := r.svc.Push(ctx, r.auth, "alpha", PushRequest{ExpectedBinding: st.Binding.State, ExpectedLocalHead: st.Base.Hash}); !errors.Is(err, ErrHeadChanged) {
			t.Fatalf("Push(head) = %v", err)
		}
		if r.srv.Pushes.Load() != 0 {
			t.Fatal("a refused push reached GitHub")
		}
	})
	t.Run("authorization ended before sending", func(t *testing.T) {
		r, local := setup(t)
		st := r.status("alpha")
		r.auth.cancel()
		if _, err := r.svc.Push(ctx, r.auth, "alpha", PushRequest{ExpectedBinding: st.Binding.State, ExpectedLocalHead: local}); !errors.Is(err, errAuthEnded) {
			t.Fatalf("Push after the authorization ended = %v", err)
		}
		if r.srv.Pushes.Load() != 0 {
			t.Fatal("an unsent push reached GitHub")
		}
	})
}

// TestAnUncertainPushIsSettledByTheNextOne checks a push whose answer was
// lost: when it arrived the next preview finds nothing to push and records
// it, when it did not the same push goes ahead.
func TestAnUncertainPushIsSettledByTheNextOne(t *testing.T) {
	ctx := context.Background()
	for _, applied := range []bool{true, false} {
		t.Run(fmt.Sprintf("applied %t", applied), func(t *testing.T) {
			r := newRemoteFixture(t)
			r.seed()
			r.importPlant("alpha")
			r.publishTo("alpha", "owner", "repo")
			r.workBranch("alpha", "work")
			local := r.commitEdit("alpha", "print('mine')\n")
			r.srv.HangAfterApply(applied)
			r.srv.HangBeforeApply(!applied)
			r.cfg.GitHub.RemoteOperationTimeout = 300 * time.Millisecond
			st := r.status("alpha")
			req := PushRequest{ExpectedBinding: st.Binding.State, ExpectedLocalHead: local}
			if _, err := r.svc.Push(ctx, r.auth, "alpha", req); !errors.Is(err, ErrPushUncertain) {
				t.Fatalf("Push = %v, want ErrPushUncertain", err)
			}
			if h := r.status("alpha").Remote.PublicationHead; h != "" {
				t.Fatalf("an uncertain push was recorded as published at %s", h)
			}
			r.srv.HangAfterApply(false)
			r.srv.HangBeforeApply(false)
			r.cfg.GitHub.RemoteOperationTimeout = 30 * time.Second
			p, err := r.svc.PreviewPush(ctx, r.auth, "alpha")
			if err != nil {
				t.Fatal(err)
			}
			if applied {
				if !errors.Is(p.Blocked, ErrNothingToPush) {
					t.Fatalf("preview of a push that arrived = %+v", p)
				}
			} else {
				if p.Blocked != nil {
					t.Fatalf("preview of a push that did not arrive = %+v", p)
				}
				if _, err := r.svc.Push(ctx, r.auth, "alpha", req); err != nil {
					t.Fatalf("second Push = %v", err)
				}
			}
			if h := r.srv.Branch("owner", "repo", "work"); h != local {
				t.Fatalf("remote work = %s, want %s", h, local)
			}
			if rs := r.status("alpha").Remote; rs.PublicationHead != local || rs.Publication.Kind != RelationSame {
				t.Fatalf("remote status once settled = %+v", rs)
			}
		})
	}
}

// TestPushInterruptedByTheEndOfTheAuthorizationStaysUncertain: the request
// reached GitHub, which applied it -- objects stored, the branch moved --
// and the authorization ended right then, before the client received a
// conclusive answer. The order is fixed by the server itself: the fake
// server ends the authorization from its after-apply hook, so the branch
// has moved before the client can learn of anything, and the client, whose
// request was written in full, never gets the report (the server hangs
// until the client gives up). The push must then be uncertain, not a
// certain failure.
func TestPushInterruptedByTheEndOfTheAuthorizationStaysUncertain(t *testing.T) {
	r := newRemoteFixture(t)
	r.seed()
	r.importPlant("alpha")
	r.publishTo("alpha", "owner", "repo")
	r.workBranch("alpha", "work")
	local := r.commitEdit("alpha", "print('mine')\n")
	applied := make(chan string, 1)
	r.srv.HangAfterApply(true)
	r.srv.AfterApply(func() {
		// 2 and 3: the remote has applied the push; 4: the authorization ends.
		applied <- r.srv.Branch("owner", "repo", "work")
		r.auth.cancel()
	})
	st := r.status("alpha")
	_, err := r.svc.Push(context.Background(), r.auth, "alpha", PushRequest{ExpectedBinding: st.Binding.State, ExpectedLocalHead: local})
	// 5 and 6: no conclusive answer reached the client; the outcome is
	// uncertain, never a certain failure such as ErrRemoteUnavailable or the
	// authorization's own end.
	if !errors.Is(err, ErrPushUncertain) {
		t.Fatalf("Push = %v, want ErrPushUncertain", err)
	}
	select {
	case h := <-applied:
		if h != local {
			t.Fatalf("the remote branch was %s when the authorization ended, want %s", h, local)
		}
	default:
		t.Fatal("the push returned before the remote applied it")
	}
	if h := r.srv.Branch("owner", "repo", "work"); h != local {
		t.Fatalf("remote work = %s after the push, want %s", h, local)
	}
	if r.srv.Pushes.Load() != 1 {
		t.Fatalf("the server received %d pushes, want 1", r.srv.Pushes.Load())
	}
	if rs := r.status("alpha").Remote; rs.PublicationHead == local {
		t.Fatal("an uncertain push was recorded as published")
	}
}

func TestSetPublication(t *testing.T) {
	r := newRemoteFixture(t)
	r.seed()
	r.importPlant("alpha")
	r.gh.add(fork)
	r.gh.add(domaingithub.Repository{RepositoryRef: domaingithub.RepositoryRef{ID: 300, Owner: "else", Name: "x"}})
	ctx := context.Background()
	st := r.status("alpha")
	if _, err := r.svc.SetPublication(ctx, r.auth, "alpha", st.Binding.State, "else", "x"); !errors.Is(err, ErrPublicationInvalid) {
		t.Fatalf("unrelated publication = %v", err)
	}
	if _, err := r.svc.SetPublication(ctx, r.auth, "alpha", "old", "me", "repo"); !errors.Is(err, ErrBindingChanged) {
		t.Fatalf("stale binding = %v", err)
	}
	b, err := r.svc.SetPublication(ctx, r.auth, "alpha", st.Binding.State, "me", "repo")
	if err != nil || b.Remote.Publication.ID != 200 || b.State == st.Binding.State {
		t.Fatalf("SetPublication(fork) = %+v, %v", b, err)
	}
	if _, err := r.svc.SetPublication(ctx, r.auth, "alpha", b.State, "owner", "repo"); err != nil {
		t.Fatalf("SetPublication(base) = %v", err)
	}
	writeFile(t, r.src("local", "scenario.yaml"), "id: local\nnodes: []\n")
	if _, err := r.svc.SetPublication(ctx, r.auth, "local", "x", "owner", "repo"); !errors.Is(err, ErrNotLinked) {
		t.Fatalf("publication of an unlinked scenario = %v", err)
	}
}

func TestPushToAForkShowsChangesOutsideTheScenario(t *testing.T) {
	r := newRemoteFixture(t)
	seed := r.seed()
	r.gh.add(fork)
	// The fork has the seed only; the base moved on outside the scenario.
	forkStore := r.srv.Repo("me", "repo")
	baseStore := r.srv.Repo("owner", "repo")
	_ = baseStore.Close()
	_ = forkStore.Close()
	r.importPlant("alpha")
	// Mirror the seed into the fork through a push from the scenario.
	r.publishTo("alpha", "me", "repo")
	r.workBranch("alpha", "work")
	st := r.status("alpha")
	if _, err := r.svc.Push(context.Background(), r.auth, "alpha", PushRequest{ExpectedBinding: st.Binding.State, ExpectedLocalHead: seed}); err != nil {
		t.Fatalf("seed push to the fork: %v", err)
	}
	next := r.advance("owner", "trunk", "scenarios/other/src", map[string]string{"scenario.yaml": "id: other\nnodes: []\n# upstream\n"})
	st = r.fetch("alpha")
	if _, err := r.svc.UpdateFromBase(context.Background(), "alpha", UpdateRequest{ExpectedRevision: st.Revision, ExpectedBinding: st.Binding.State, ExpectedHead: seed, ExpectedTarget: next}); err != nil {
		t.Fatal(err)
	}
	p, err := r.svc.PreviewPush(context.Background(), r.auth, "alpha")
	if err != nil || p.Blocked != nil || p.RemoteHead != seed || len(p.OutsideChanges) != 1 || p.OutsideChanges[0].Path != "scenarios/other/src/scenario.yaml" {
		t.Fatalf("preview to the fork = %+v, %v", p, err)
	}
}

func TestOnlyOnePushPerScenarioIsInFlight(t *testing.T) {
	r := newRemoteFixture(t)
	r.seed()
	r.gh.add(fork)
	r.importPlant("alpha")
	r.publishTo("alpha", "owner", "repo")
	r.workBranch("alpha", "work")
	local := r.commitEdit("alpha", "print('mine')\n")
	entered, release := make(chan struct{}), make(chan struct{})
	r.srv.BeforeApply(func() {
		close(entered)
		<-release
	})
	st := r.status("alpha")
	req := PushRequest{ExpectedBinding: st.Binding.State, ExpectedLocalHead: local}
	done := make(chan error, 1)
	go func() {
		_, err := r.svc.Push(context.Background(), r.auth, "alpha", req)
		done <- err
	}()
	<-entered
	// While the first push is on the wire nothing else may push, change
	// where it goes, or remove the scenario.
	if _, err := r.svc.Push(context.Background(), r.auth, "alpha", req); !errors.Is(err, ErrRemoteOperationPending) {
		t.Fatalf("concurrent Push = %v, want ErrRemoteOperationPending", err)
	}
	if _, err := r.svc.SetPublication(context.Background(), r.auth, "alpha", st.Binding.State, "me", "repo"); !errors.Is(err, ErrRemoteOperationPending) {
		t.Fatalf("SetPublication during a push = %v, want ErrRemoteOperationPending", err)
	}
	rep, err := r.svc.InspectRemoval(context.Background(), "alpha", "")
	if err != nil || !rep.RemotePending {
		t.Fatalf("removal report during a push = %+v, %v", rep, err)
	}
	if _, err := r.svc.UnlinkScenario(context.Background(), "alpha", rep.Revision, rep.Token, ""); !errors.Is(err, ErrRemoteOperationPending) {
		t.Fatalf("UnlinkScenario during a push = %v, want ErrRemoteOperationPending", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("first Push = %v", err)
	}
	if r.srv.Pushes.Load() != 1 {
		t.Fatalf("the server received %d pushes, want 1", r.srv.Pushes.Load())
	}
	if rs := r.status("alpha").Remote; rs.PublicationHead != local {
		t.Fatalf("status after the push = %+v", rs)
	}
}

func TestPreviewPushNamesWhyAPushCannotGoAhead(t *testing.T) {
	ctx := context.Background()
	r := newRemoteFixture(t)
	r.seed()
	r.importPlant("alpha")
	r.publishTo("alpha", "owner", "repo")
	r.workBranch("alpha", "work")
	first := r.commitEdit("alpha", "print('first')\n")
	st := r.status("alpha")
	if _, err := r.svc.Push(ctx, r.auth, "alpha", PushRequest{ExpectedBinding: st.Binding.State, ExpectedLocalHead: first}); err != nil {
		t.Fatalf("Push: %v", err)
	}
	blocked := func() error {
		t.Helper()
		p, err := r.svc.PreviewPush(ctx, r.auth, "alpha")
		if err != nil {
			t.Fatalf("PreviewPush: %v", err)
		}
		return p.Blocked
	}
	if err := blocked(); !errors.Is(err, ErrNothingToPush) {
		t.Fatalf("blocked after publishing = %v, want ErrNothingToPush", err)
	}
	// Someone else adds a commit: before a fetch it is unknown here.
	theirs := r.advance("owner", "work", "scenarios/other/src", map[string]string{"scenario.yaml": "id: other\nnodes: []\n# theirs\n"})
	if err := blocked(); !errors.Is(err, ErrRemoteChanged) {
		t.Fatalf("blocked before a fetch = %v, want ErrRemoteChanged", err)
	}
	r.fetch("alpha")
	if err := blocked(); !errors.Is(err, ErrRemoteAhead) {
		t.Fatalf("blocked once fetched = %v, want ErrRemoteAhead", err)
	}
	// A local commit on top of the old head diverges from it.
	r.commitEdit("alpha", "print('mine')\n")
	var div *DivergedError
	if err := blocked(); !errors.As(err, &div) || div.Remote != theirs || div.MergeBase != first {
		t.Fatalf("blocked after diverging = %v", err)
	}
	if r.srv.Pushes.Load() != 1 {
		t.Fatalf("a preview sent a push: %d pushes", r.srv.Pushes.Load())
	}
}

func TestChoosingAnotherPublicationForgetsTheOld(t *testing.T) {
	ctx := context.Background()
	r := newRemoteFixture(t)
	r.seed()
	r.gh.add(fork)
	_ = r.srv.Repo("me", "repo").Close()
	r.importPlant("alpha")
	r.publishTo("alpha", "owner", "repo")
	r.workBranch("alpha", "work")
	first := r.commitEdit("alpha", "print('first')\n")
	st := r.status("alpha")
	if _, err := r.svc.Push(ctx, r.auth, "alpha", PushRequest{ExpectedBinding: st.Binding.State, ExpectedLocalHead: first}); err != nil {
		t.Fatalf("Push: %v", err)
	}
	r.fetch("alpha")
	st = r.status("alpha")
	if st.Remote.PublicationHead != first || st.Remote.VerifiedAt.IsZero() {
		t.Fatalf("remote status before the change = %+v", st.Remote)
	}
	if _, err := r.svc.SetPublication(ctx, r.auth, "alpha", st.Binding.State, "me", "repo"); err != nil {
		t.Fatalf("SetPublication: %v", err)
	}
	// What was known of the old publication is gone, and nothing of the
	// new one is known yet.
	if rs := r.status("alpha").Remote; rs.PublicationHead != "" || !rs.VerifiedAt.IsZero() || rs.Freshness != FreshnessUnknown {
		t.Fatalf("remote status after the change = %+v", rs)
	}
}
