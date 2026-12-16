package vcs

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	domainvcs "heracles/backend/domain/vcs"
)

func TestFetchLeavesSourcesAndLocalBranchesAndRecordsFailures(t *testing.T) {
	r := newRemoteFixture(t)
	r.seed()
	r.importPlant("alpha")
	r.workBranch("alpha", "work")
	local := r.commitEdit("alpha", "print('local')\n")
	before := r.status("alpha")
	srcDigest := dirDigest(t, filepath.Join(r.root, "alpha", "src"))
	remoteHead := r.advance("owner", "trunk", "scenarios/other/src", map[string]string{"scenario.yaml": "id: other\nnodes: []\n# v2\n"})
	r.clock = r.clock.Add(time.Minute)
	st := r.fetch("alpha")
	if st.Revision != before.Revision || st.Binding != before.Binding || st.Current.Hash != local || dirDigest(t, filepath.Join(r.root, "alpha", "src")) != srcDigest {
		t.Fatalf("fetch changed the scenario: %+v", st)
	}
	branches, _ := r.svc.ListBranches(context.Background(), "alpha")
	for _, b := range branches.Branches {
		if b.Name == "trunk" && b.Hash == remoteHead {
			t.Fatal("fetch moved the local base branch")
		}
	}
	rs := st.Remote
	if rs.BaseHead != remoteHead || !rs.VerifiedAt.Equal(r.clock) || rs.Freshness != FreshnessCurrent || rs.Base.Kind != RelationDiverged || rs.Base.RemoteOnly != 1 || rs.Base.LocalOnly != 1 {
		t.Fatalf("remote status after fetch = %+v", rs)
	}
	// The remote later fails: the earlier data stays, never as current.
	r.srv.FailRequests(1)
	r.advance("owner", "trunk", "scenarios/other/src", map[string]string{"scenario.yaml": "id: other\nnodes: []\n# v3\n"})
	r.clock = r.clock.Add(time.Minute)
	if _, err := r.svc.FetchRemote(context.Background(), r.auth, "alpha"); !errors.Is(err, ErrRemoteUnavailable) {
		t.Fatalf("FetchRemote(unavailable) = %v", err)
	}
	failed := r.status("alpha").Remote
	if failed.Freshness != FreshnessUnverifiable || failed.Failure != "unavailable" || failed.BaseHead != remoteHead || !failed.AttemptedAt.Equal(r.clock) || failed.VerifiedAt.Equal(r.clock) {
		t.Fatalf("remote status after a failed fetch = %+v", failed)
	}
	// Time alone makes a verified state stale.
	r.fetch("alpha")
	r.clock = r.clock.Add(time.Hour)
	if stale := r.status("alpha").Remote; stale.Freshness != FreshnessStale {
		t.Fatalf("freshness after an hour = %v", stale.Freshness)
	}
	if entries, _ := os.ReadDir(filepath.Join(r.root, "alpha", ".heracles", "git", "incoming")); len(entries) != 0 {
		t.Fatalf("downloads left behind: %v", entries)
	}
}

func TestFetchRechecksEverythingAfterTheNetwork(t *testing.T) {
	ctx := context.Background()
	// setup imports alpha, fetches once, and advances the remote base, so a
	// further fetch has something to bring; it returns the tracked base head.
	setup := func(t *testing.T) (*remoteFixture, string) {
		r := newRemoteFixture(t)
		r.seed()
		r.importPlant("alpha")
		head := r.fetch("alpha").Remote.BaseHead
		r.advance("owner", "trunk", "scenarios/other/src", map[string]string{"scenario.yaml": "id: other\nnodes: []\n# v2\n"})
		r.clock = r.clock.Add(time.Minute)
		return r, head
	}
	// unchanged checks the tracked head did not move, the failure is shown,
	// and no download was left behind.
	unchanged := func(t *testing.T, r *remoteFixture, head string) {
		t.Helper()
		rs := r.status("alpha").Remote
		if rs.BaseHead != head || rs.Freshness != FreshnessUnverifiable || rs.Failure == "" {
			t.Fatalf("remote status after the failed fetch = %+v", rs)
		}
		if entries, _ := os.ReadDir(filepath.Join(r.root, "alpha", ".heracles", "git", "incoming")); len(entries) != 0 {
			t.Fatalf("downloads left behind: %v", entries)
		}
	}

	t.Run("a pack that does not verify is a failed fetch", func(t *testing.T) {
		r, head := setup(t)
		r.svc.opener = &hookedOpener{Opener: gitOpener{srv: r.srv}, failVerifyComplete: func() error {
			return fmt.Errorf("simulated: %w", domainvcs.ErrIncompleteHistory)
		}}
		if _, err := r.svc.FetchRemote(ctx, r.auth, "alpha"); err == nil {
			t.Fatal("a fetch whose pack does not verify succeeded")
		}
		unchanged(t, r, head)
	})

	t.Run("the remote identity changed during the download", func(t *testing.T) {
		r, head := setup(t)
		r.gh.add(fork)
		_ = r.srv.Repo("me", "repo").Close()
		var once sync.Once
		r.svc.opener = gitOpener{srv: r.srv, onFetch: func() {
			once.Do(func() {
				st := r.status("alpha")
				if _, err := r.svc.SetPublication(ctx, r.auth, "alpha", st.Binding.State, "me", "repo"); err != nil {
					t.Errorf("SetPublication during the download: %v", err)
				}
			})
		}}
		if _, err := r.svc.FetchRemote(ctx, r.auth, "alpha"); !errors.Is(err, ErrBindingChanged) {
			t.Fatalf("FetchRemote = %v, want ErrBindingChanged", err)
		}
		rs := r.status("alpha").Remote
		if rs.BaseHead != head {
			t.Fatalf("the base moved to %s although the binding changed", rs.BaseHead)
		}
		if entries, _ := os.ReadDir(filepath.Join(r.root, "alpha", ".heracles", "git", "incoming")); len(entries) != 0 {
			t.Fatalf("downloads left behind: %v", entries)
		}
	})

	t.Run("the authorization ended during the download", func(t *testing.T) {
		r, head := setup(t)
		r.svc.opener = gitOpener{srv: r.srv, onFetch: r.auth.cancel}
		if _, err := r.svc.FetchRemote(ctx, r.auth, "alpha"); !errors.Is(err, errAuthEnded) {
			t.Fatalf("FetchRemote = %v, want the end of the authorization", err)
		}
		unchanged(t, r, head)
	})

	t.Run("no scenario lock is held during the download", func(t *testing.T) {
		r, _ := setup(t)
		var readErr error
		r.svc.opener = gitOpener{srv: r.srv, onFetch: func() {
			rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			_, readErr = r.svc.Status(rctx, "alpha")
		}}
		if _, err := r.svc.FetchRemote(ctx, r.auth, "alpha"); err != nil {
			t.Fatalf("FetchRemote = %v", err)
		}
		if readErr != nil {
			t.Fatalf("a status read during the download = %v: the scenario lock was held", readErr)
		}
	})
}

func TestReconcileComparesTheHistoryNotTheBranchExistence(t *testing.T) {
	ctx := context.Background()
	setup := func(t *testing.T) (*remoteFixture, string, PushRequest) {
		r := newRemoteFixture(t)
		r.seed()
		r.importPlant("alpha")
		r.publishTo("alpha", "owner", "repo")
		r.workBranch("alpha", "work")
		first := r.commitEdit("alpha", "print('first')\n")
		st := r.status("alpha")
		if _, err := r.svc.Push(ctx, r.auth, "alpha", PushRequest{ExpectedBinding: st.Binding.State, ExpectedLocalHead: first}); err != nil {
			t.Fatalf("first Push: %v", err)
		}
		second := r.commitEdit("alpha", "print('second')\n")
		st = r.status("alpha")
		return r, second, PushRequest{ExpectedBinding: st.Binding.State, ExpectedLocalHead: second, ExpectedRemoteHead: first}
	}
	uncertain := func(t *testing.T, r *remoteFixture, req PushRequest) {
		t.Helper()
		r.cfg.GitHub.RemoteOperationTimeout = 300 * time.Millisecond
		if _, err := r.svc.Push(ctx, r.auth, "alpha", req); !errors.Is(err, ErrPushUncertain) {
			t.Fatalf("Push = %v, want ErrPushUncertain", err)
		}
		r.srv.HangAfterApply(false)
		r.srv.HangBeforeApply(false)
		r.cfg.GitHub.RemoteOperationTimeout = 30 * time.Second
	}

	t.Run("the branch still at the old commit is not published", func(t *testing.T) {
		r, second, req := setup(t)
		r.srv.HangBeforeApply(true)
		uncertain(t, r, req)
		res, err := r.svc.ReconcilePush(ctx, r.auth, "alpha")
		if err != nil || res.Outcome != PushNotPublished || res.Commit != second {
			t.Fatalf("ReconcilePush = %+v, %v; want not published", res, err)
		}
	})

	t.Run("a commit of someone else on top of it is published", func(t *testing.T) {
		r, second, req := setup(t)
		r.srv.HangAfterApply(true)
		uncertain(t, r, req)
		r.advance("owner", "work", "scenarios/other/src", map[string]string{"scenario.yaml": "id: other\nnodes: []\n# later\n"})
		res, err := r.svc.ReconcilePush(ctx, r.auth, "alpha")
		if err != nil || res.Outcome != PushPublished || res.Commit != second {
			t.Fatalf("ReconcilePush = %+v, %v; want published", res, err)
		}
	})
}

func TestAFetchMovesNoReferenceUntilEveryPackIsInstalled(t *testing.T) {
	r := newRemoteFixture(t)
	r.seed()
	// The publication is a fork: two repositories, so two pulls and two
	// packs (one repository is fetched once however many branches it holds).
	r.gh.add(fork)
	_ = r.srv.Repo("me", "repo").Close()
	r.importPlant("alpha")
	r.publishTo("alpha", "me", "repo")
	r.workBranch("alpha", "work")
	mine := r.commitEdit("alpha", "print('mine')\n")
	st := r.status("alpha")
	if _, err := r.svc.Push(context.Background(), r.auth, "alpha", PushRequest{ExpectedBinding: st.Binding.State, ExpectedLocalHead: mine}); err != nil {
		t.Fatalf("Push: %v", err)
	}
	head := r.fetch("alpha").Remote.BaseHead
	r.advance("owner", "trunk", "scenarios/other/src", map[string]string{"scenario.yaml": "id: other\nnodes: []\n# v2\n"})
	// The base pack verifies; the publication's, fetched second, does not.
	var verifications atomic.Int32
	r.svc.opener = &hookedOpener{Opener: gitOpener{srv: r.srv}, failVerifyComplete: func() error {
		if verifications.Add(1) > 1 {
			return fmt.Errorf("simulated: %w", domainvcs.ErrIncompleteHistory)
		}
		return nil
	}}
	if _, err := r.svc.FetchRemote(context.Background(), r.auth, "alpha"); err == nil {
		t.Fatal("a fetch whose second pack does not verify succeeded")
	}
	if verifications.Load() < 2 {
		t.Fatalf("only %d packs were verified: the fetch did not reach the publication", verifications.Load())
	}
	if rs := r.status("alpha").Remote; rs.BaseHead != head || rs.Freshness != FreshnessUnverifiable {
		t.Fatalf("remote status after the half-failed fetch = %+v: the base moved", rs)
	}
}
