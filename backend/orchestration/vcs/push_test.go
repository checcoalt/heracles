package vcs

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	domainvcs "heracles/backend/domain/vcs"
)

// pushFixture is a remote fixture with alpha on its work branch, one commit
// ahead of trunk and never pushed; it returns that commit.
func pushFixture(t *testing.T) (*remoteFixture, string) {
	t.Helper()
	r := newRemoteFixture(t)
	r.seed()
	r.importPlant("alpha")
	r.workBranch("alpha", "work")
	return r, r.commitEdit("alpha", "print('mine')\n")
}

func TestPushPublishesTheReviewedCommit(t *testing.T) {
	t.Run("a new branch, then what is there already", func(t *testing.T) {
		r, local := pushFixture(t)
		if rs := r.status("alpha").Remote; rs.Branch != nil {
			t.Fatalf("comparison with a branch GitHub does not have = %+v", rs.Branch)
		}
		for range 2 {
			if err := r.tryPush("alpha", local); err != nil {
				t.Fatalf("Push = %v", err)
			}
		}
		if h := r.srv.Branch("owner", "repo", "work"); h != local || r.srv.Pushes.Load() != 1 {
			t.Fatalf("remote work = %s after %d pushes, want %s after one", h, r.srv.Pushes.Load(), local)
		}
		st := r.status("alpha")
		if rs := st.Remote; rs.Branch == nil || *rs.Branch != (Comparison{}) {
			t.Fatalf("remote status after the push = %+v", rs)
		}
		for _, b := range st.Branches {
			if !b.OnGitHub {
				t.Fatalf("branch %s is not on GitHub after the push", b.Name)
			}
		}
	})
	t.Run("the page left once GitHub had it", func(t *testing.T) {
		r, local := pushFixture(t)
		ctx, leave := context.WithCancel(t.Context())
		r.svc.opener = gitOpener{srv: r.srv, onPushed: leave}
		if err := r.svc.Push(ctx, r.auth, "alpha", r.status("alpha").Binding.State, local); err != nil {
			t.Fatalf("Push = %v", err)
		}
		if rs := r.status("alpha").Remote; rs.Branch == nil || *rs.Branch != (Comparison{}) {
			t.Fatalf("the published push was not recorded: %+v", rs.Branch)
		}
	})
	t.Run("a commit added since is not sent", func(t *testing.T) {
		r, reviewed := pushFixture(t)
		r.commitEdit("alpha", "print('from another tab')\n")
		if err := r.tryPush("alpha", reviewed); !errors.Is(err, ErrHeadChanged) {
			t.Fatalf("Push of the commit reviewed = %v, want ErrHeadChanged", err)
		}
		if err := r.svc.Push(t.Context(), r.auth, "alpha", "old", reviewed); !errors.Is(err, ErrBindingChanged) {
			t.Fatalf("Push with an old binding = %v", err)
		}
		if r.srv.Pushes.Load() != 0 {
			t.Fatal("a refused push reached GitHub")
		}
	})
	t.Run("the authorization ended before sending", func(t *testing.T) {
		r, local := pushFixture(t)
		r.auth.cancel()
		if err := r.tryPush("alpha", local); !errors.Is(err, errAuthEnded) || r.srv.Pushes.Load() != 0 {
			t.Fatalf("Push = %v after %d pushes", err, r.srv.Pushes.Load())
		}
	})
	t.Run("not a scenario of GitHub's", func(t *testing.T) {
		r := newRemoteFixture(t)
		writeFile(t, r.src("local", "scenario.yaml"), "id: local\nnodes: []\n")
		if err := r.svc.Push(t.Context(), r.auth, "local", "x", "y"); !errors.Is(err, ErrNotLinked) {
			t.Fatalf("Push of an unlinked scenario = %v", err)
		}
	})
}

// TestPushNeverOverwrites checks a branch with commits the local one lacks is
// refused the same way before and after they are fetched, nothing sent.
func TestPushNeverOverwrites(t *testing.T) {
	r, local := pushFixture(t)
	r.push(local)
	theirs := r.advance("work", "scenarios/other/src", map[string]string{"scenario.yaml": "x\n"})
	refused := func(when, head string) {
		t.Helper()
		if err := r.tryPush("alpha", head); !errors.Is(err, ErrRemoteAhead) {
			t.Fatalf("%s: Push = %v, want ErrRemoteAhead", when, err)
		}
	}
	refused("unknown here", local)
	r.fetch("alpha")
	refused("behind", local)
	refused("diverged", r.commitEdit("alpha", "print('again')\n"))
	if h := r.srv.Branch("owner", "repo", "work"); h != theirs || r.srv.Pushes.Load() != 1 {
		t.Fatalf("remote work = %s after %d pushes", h, r.srv.Pushes.Load())
	}
}

func TestPushRefusedByGitHub(t *testing.T) {
	for _, c := range []struct {
		name, reason string
		want         error
	}{
		{"a hook", "pre-receive hook declined", ErrPushRejected},
		{"branch protection", "protected branch hook declined", ErrBranchProtected},
		{"a ruleset", "push declined due to repository rule violations", ErrBranchProtected},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, local := pushFixture(t)
			r.srv.RejectWith(c.reason)
			if err := r.tryPush("alpha", local); !errors.Is(err, c.want) || !strings.Contains(err.Error(), c.reason) {
				t.Fatalf("Push = %v, want %v with the reason", err, c.want)
			}
			if r.srv.Branch("owner", "repo", "work") != "" {
				t.Fatal("a refused push moved the branch")
			}
		})
	}
	t.Run("a read-only account", func(t *testing.T) {
		r, local := pushFixture(t)
		r.srv.SetReadOnly(true)
		if err := r.tryPush("alpha", local); !errors.Is(err, ErrRemoteAccessDenied) {
			t.Fatalf("Push = %v, want ErrRemoteAccessDenied", err)
		}
	})
}

// TestAnUncertainPushIsSettledByTheNextOne checks a push whose answer was
// lost: repeating it succeeds whether it arrived or not, and records it.
func TestAnUncertainPushIsSettledByTheNextOne(t *testing.T) {
	for _, applied := range []bool{true, false} {
		t.Run(fmt.Sprintf("applied %t", applied), func(t *testing.T) {
			r, local := pushFixture(t)
			r.srv.HangAfterApply(applied)
			r.srv.HangBeforeApply(!applied)
			r.cfg.GitHub.RemoteOperationTimeout = 300 * time.Millisecond
			err := r.tryPush("alpha", local)
			if !errors.Is(err, ErrPushUncertain) || !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("Push = %v, want ErrPushUncertain with its cause", err)
			}
			if rs := r.status("alpha").Remote; rs.Branch != nil {
				t.Fatalf("an uncertain push was recorded as published: %+v", rs.Branch)
			}
			r.srv.HangAfterApply(false)
			r.srv.HangBeforeApply(false)
			r.cfg.GitHub.RemoteOperationTimeout = 30 * time.Second
			r.push(local)
			if h := r.srv.Branch("owner", "repo", "work"); h != local {
				t.Fatalf("remote work = %s, want %s", h, local)
			}
			if rs := r.status("alpha").Remote; rs.Branch == nil || *rs.Branch != (Comparison{}) {
				t.Fatalf("remote status once settled = %+v", rs)
			}
		})
	}
}

// TestPushInterruptedByTheEndOfTheAuthorizationStaysUncertain: the server ends
// the authorization once it applied the push and never answers, so the client,
// whose request was written in full, cannot tell. That is uncertain, not the
// authorization's own end.
func TestPushInterruptedByTheEndOfTheAuthorizationStaysUncertain(t *testing.T) {
	r, local := pushFixture(t)
	applied := make(chan string, 1)
	r.srv.HangAfterApply(true)
	r.srv.AfterApply(func() {
		applied <- r.srv.Branch("owner", "repo", "work")
		r.auth.cancel()
	})
	if err := r.tryPush("alpha", local); !errors.Is(err, ErrPushUncertain) {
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
}

func TestOnlyOnePushPerScenarioIsInFlight(t *testing.T) {
	r, local := pushFixture(t)
	entered, release := make(chan struct{}), make(chan struct{})
	r.srv.BeforeApply(func() {
		close(entered)
		<-release
	})
	// The server waits for its requests to end: a failure below must let go.
	letGo := sync.OnceFunc(func() { close(release) })
	defer letGo()
	done := make(chan error, 1)
	go func() { done <- r.tryPush("alpha", local) }()
	<-entered
	// While the first push is on the wire nothing else may push or remove the
	// scenario.
	if err := r.tryPush("alpha", local); !errors.Is(err, ErrRemoteOperationPending) {
		t.Fatalf("concurrent Push = %v, want ErrRemoteOperationPending", err)
	}
	rep, err := r.svc.InspectRemoval(context.Background(), "alpha")
	if err != nil || !rep.RemotePending {
		t.Fatalf("removal report during a push = %+v, %v", rep, err)
	}
	if err := r.svc.UnlinkScenario(context.Background(), "alpha", rep.Revision); !errors.Is(err, ErrRemoteOperationPending) {
		t.Fatalf("UnlinkScenario during a push = %v, want ErrRemoteOperationPending", err)
	}
	letGo()
	if err := <-done; err != nil {
		t.Fatalf("first Push = %v", err)
	}
	if r.srv.Pushes.Load() != 1 {
		t.Fatalf("the server received %d pushes, want 1", r.srv.Pushes.Load())
	}
}

// TestCommitAndPushOnTheBaseBranch is the flow without a work branch: the
// scenario at the repository root is edited, committed and pushed on the base
// branch itself.
func TestCommitAndPushOnTheBaseBranch(t *testing.T) {
	r := newRemoteFixture(t)
	r.seedRoot()
	r.importRoot("genesis")
	local := r.commitEdit("genesis", "print('mine')\n")
	st := r.status("genesis")
	if st.Binding.WorkBranch != "" || st.Current.Hash != local || st.Base.Hash != local {
		t.Fatalf("status after a commit on the base = %+v", st)
	}
	if want := (Comparison{LocalOnly: 1}); *st.Remote.Base != want || *st.Remote.Branch != want {
		t.Fatalf("remote comparisons after the commit = %+v", st.Remote)
	}
	if err := r.tryPush("genesis", local); err != nil {
		t.Fatalf("Push = %v", err)
	}
	if got := r.srv.Branch("owner", "repo", "trunk"); got != local {
		t.Fatalf("remote trunk = %s, want %s", got, local)
	}
	if rs := r.status("genesis").Remote; *rs.Base != (Comparison{}) || *rs.Branch != (Comparison{}) {
		t.Fatalf("remote status after the push = %+v", rs)
	}
	if _, err := r.svc.PreviewPullRequest(t.Context(), r.auth, "genesis"); !errors.Is(err, ErrNoWorkBranch) {
		t.Fatalf("PreviewPullRequest on the base = %v, want ErrNoWorkBranch", err)
	}
	store, err := r.svc.openStore(t.Context(), "genesis")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	if h, err := store.RemoteRef(domainvcs.RemoteRefName("trunk")); err != nil || h != local {
		t.Fatalf("remote-tracking reference = %s, %v; want %s", h, err, local)
	}
}
