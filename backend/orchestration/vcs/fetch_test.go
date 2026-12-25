package vcs

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"testing"
	"time"

	domaingithub "heracles/backend/domain/github"
	domainvcs "heracles/backend/domain/vcs"
)

// downloads lists what fetches of alpha left in its temporary area.
func (r *remoteFixture) downloads() []string {
	left, err := filepath.Glob(filepath.Join(r.root, "alpha", ".heracles", "tmp", "fetch-*"))
	if err != nil {
		r.t.Fatal(err)
	}
	return left
}

func TestFetchLeavesSourcesAndLocalBranchesAndRecordsFailures(t *testing.T) {
	r := newRemoteFixture(t)
	r.seed()
	r.importPlant("alpha")
	r.workBranch("alpha", "work")
	local := r.commitEdit("alpha", "print('local')\n")
	before := r.status("alpha")
	srcDigest := dirDigest(t, filepath.Join(r.root, "alpha", "src"))
	remoteHead := r.advance("trunk", "scenarios/other/src", map[string]string{"scenario.yaml": "id: other\nnodes: []\n# v2\n"})
	r.clock = r.clock.Add(time.Minute)
	st := r.fetch("alpha")
	if st.Revision != before.Revision || st.Binding != before.Binding || st.Current.Hash != local || dirDigest(t, filepath.Join(r.root, "alpha", "src")) != srcDigest {
		t.Fatalf("fetch changed the scenario: %+v", st)
	}
	if r.branches("alpha")["trunk"] == remoteHead {
		t.Fatal("fetch moved the local base branch")
	}
	if rs := st.Remote; !rs.VerifiedAt.Equal(r.clock) || rs.Freshness != FreshnessCurrent || *rs.Base != (Comparison{LocalOnly: 1, RemoteOnly: 1}) || rs.Branch != nil {
		t.Fatalf("remote status after fetch = %+v", rs)
	}
	// The remote later fails: the earlier data stays, never as current.
	verified := r.clock
	r.srv.FailRequests(1)
	r.advance("trunk", "scenarios/other/src", map[string]string{"scenario.yaml": "id: other\nnodes: []\n# v3\n"})
	r.clock = r.clock.Add(time.Minute)
	if err := r.svc.FetchRemote(context.Background(), r.auth, "alpha"); !errors.Is(err, ErrRemoteUnavailable) {
		t.Fatalf("FetchRemote(unavailable) = %v", err)
	}
	if rs := r.status("alpha").Remote; rs.Freshness != FreshnessUnverifiable || rs.Base.RemoteOnly != 1 || !rs.FailedAt.Equal(r.clock) || !rs.VerifiedAt.Equal(verified) {
		t.Fatalf("remote status after a failed fetch = %+v", rs)
	}
	// Time alone makes a verified state stale.
	if rs := r.fetch("alpha").Remote; rs.Freshness != FreshnessCurrent || !rs.FailedAt.IsZero() {
		t.Fatalf("remote status once GitHub is back = %+v", rs)
	}
	r.clock = r.clock.Add(time.Hour)
	if stale := r.status("alpha").Remote; stale.Freshness != FreshnessStale {
		t.Fatalf("freshness after an hour = %v", stale.Freshness)
	}
	if left := r.downloads(); len(left) != 0 {
		t.Fatalf("downloads left behind: %v", left)
	}
}

// TestFetchChecksEveryLocalBranch checks one fetch, made on another branch, says
// what GitHub has of each: moved, removed or never there.
func TestFetchChecksEveryLocalBranch(t *testing.T) {
	r, local := pushFixture(t)
	r.push(local)
	r.workBranch("alpha", "never-pushed")
	r.switchTo("alpha", "trunk")
	r.advance("work", "docs", map[string]string{"n.md": "theirs\n"})
	st := r.fetch("alpha")
	on := map[string]bool{}
	for _, b := range st.Branches {
		on[b.Name] = b.OnGitHub
	}
	if !on["trunk"] || !on["work"] || on["never-pushed"] {
		t.Fatalf("branches on GitHub = %v", on)
	}
	r.switchTo("alpha", "work")
	if rs := r.status("alpha").Remote; rs.Freshness != FreshnessCurrent || *rs.Branch != (Comparison{RemoteOnly: 1}) {
		t.Fatalf("work after a fetch made on trunk = %+v (branch %+v)", rs, rs.Branch)
	}
	r.srv.DeleteBranch("owner", "repo", "work")
	if rs := r.fetch("alpha").Remote; rs.Branch != nil {
		t.Fatalf("a branch deleted on GitHub is still compared: %+v", rs.Branch)
	}
}

// TestOnlyWhatGitHubDidIsAFailedCheck checks a fetch that ended here -- the page
// closed, the account disconnected, the disk refusing the download -- leaves the
// last verification as it was, and one GitHub made fail does not.
func TestOnlyWhatGitHubDidIsAFailedCheck(t *testing.T) {
	for _, c := range []struct {
		name string
		arm  func(r *remoteFixture, leave context.CancelFunc)
		want error
		kept bool
	}{
		{"the page was closed", func(r *remoteFixture, leave context.CancelFunc) {
			r.svc.opener = gitOpener{srv: r.srv, onFetch: leave}
		}, context.Canceled, true},
		{"the authorization ended", func(r *remoteFixture, _ context.CancelFunc) {
			r.svc.opener = gitOpener{srv: r.srv, onFetch: r.auth.cancel}
		}, errAuthEnded, true},
		{"this host failed", func(r *remoteFixture, _ context.CancelFunc) {
			r.gh.fail = &fs.PathError{Op: "write", Path: "x.pack", Err: errors.New("no space left on device")}
		}, nil, true},
		{"it timed out", func(r *remoteFixture, _ context.CancelFunc) {
			r.gh.fail, r.cfg.GitHub.RemoteOperationTimeout = context.DeadlineExceeded, time.Nanosecond
		}, ErrRemoteUnavailable, false},
		{"the repository is gone", func(r *remoteFixture, _ context.CancelFunc) {
			r.gh.fail = domaingithub.ErrNotFound
		}, ErrRemoteNotFound, false},
		{"the base branch is gone", func(r *remoteFixture, _ context.CancelFunc) {
			r.srv.DeleteBranch("owner", "repo", "trunk")
		}, ErrBranchNotFound, false},
		{"its history is incomplete", func(r *remoteFixture, _ context.CancelFunc) {
			r.svc.opener = &hookedOpener{Opener: gitOpener{srv: r.srv}, failVerifyComplete: func() error {
				return fmt.Errorf("simulated: %w", domainvcs.ErrIncompleteHistory)
			}}
		}, ErrRepositoryUnsupported, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRemoteFixture(t)
			r.seed()
			r.importPlant("alpha")
			r.advance("trunk", "scenarios/other/src", map[string]string{"scenario.yaml": "id: other\nnodes: []\n# v2\n"})
			ctx, leave := context.WithCancel(context.Background())
			defer leave()
			c.arm(r, leave)
			err := r.svc.FetchRemote(ctx, r.auth, "alpha")
			if err == nil || c.want != nil && !errors.Is(err, c.want) {
				t.Fatalf("FetchRemote = %v, want %v", err, c.want)
			}
			rs := r.status("alpha").Remote
			if kept := rs.Freshness == FreshnessCurrent; kept != c.kept || *rs.Base != (Comparison{}) {
				t.Fatalf("remote status after the failed fetch = %+v (base %+v)", rs, rs.Base)
			}
			if left := r.downloads(); len(left) != 0 {
				t.Fatalf("downloads left behind: %v", left)
			}
		})
	}
}

func TestFetchRechecksTheScenarioAfterTheNetwork(t *testing.T) {
	ctx := context.Background()
	setup := func(t *testing.T) *remoteFixture {
		r := newRemoteFixture(t)
		r.seed()
		r.importPlant("alpha")
		r.advance("trunk", "scenarios/other/src", map[string]string{"scenario.yaml": "id: other\nnodes: []\n# v2\n"})
		return r
	}
	t.Run("linked elsewhere meanwhile", func(t *testing.T) {
		r := setup(t)
		other := r.srv.Repo("else", "repo")
		head := commitTo(t, other, "", "", baseFiles, "theirs")
		if err := other.CreateBranch("trunk", head); err != nil {
			t.Fatal(err)
		}
		_ = other.Close()
		r.gh.add(domaingithub.Repository{RepositoryRef: domaingithub.RepositoryRef{ID: 300, Owner: "else", Name: "repo"}})
		relinked := false
		r.svc.opener = gitOpener{srv: r.srv, onFetch: func() {
			if relinked {
				return
			}
			relinked = true
			if err := r.svc.UnlinkScenario(ctx, "alpha", r.status("alpha").Revision); err != nil {
				t.Errorf("unlink during the download: %v", err)
			}
			if _, err := r.svc.LinkRemoteScenario(ctx, r.auth, "alpha", r.status("alpha").Revision, RemoteLinkRequest{Owner: "else", Name: "repo", Branch: "trunk", ScenarioPath: "scenarios/plant"}); err != nil {
				t.Errorf("link during the download: %v", err)
			}
		}}
		if err := r.svc.FetchRemote(ctx, r.auth, "alpha"); !errors.Is(err, ErrBindingChanged) {
			t.Fatalf("FetchRemote = %v, want ErrBindingChanged", err)
		}
		if rs := r.status("alpha").Remote; rs.Freshness != FreshnessCurrent || *rs.Base != (Comparison{}) {
			t.Fatalf("the fetch of the old repository touched the new link: %+v", rs)
		}
	})
	for name, before := range map[string]bool{"pushed for the first time meanwhile": false, "pushed again meanwhile": true} {
		t.Run(name, func(t *testing.T) {
			r, local := pushFixture(t)
			if before {
				r.push(local)
				local = r.commitEdit("alpha", "print('again')\n")
			}
			r.svc.opener = gitOpener{srv: r.srv, onFetched: func() { r.push(local) }}
			if rs := r.fetch("alpha").Remote; rs.Branch == nil || *rs.Branch != (Comparison{}) {
				t.Fatalf("the fetch undid what the push recorded: %+v", rs.Branch)
			}
		})
	}
	t.Run("no scenario lock is held during the download", func(t *testing.T) {
		r := setup(t)
		var readErr error
		r.svc.opener = gitOpener{srv: r.srv, onFetch: func() {
			rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			_, readErr = r.svc.Status(rctx, "alpha")
		}}
		if err := r.svc.FetchRemote(ctx, r.auth, "alpha"); err != nil {
			t.Fatalf("FetchRemote = %v", err)
		}
		if readErr != nil {
			t.Fatalf("a status read during the download = %v: the scenario lock was held", readErr)
		}
	})
	t.Run("an unlinked scenario", func(t *testing.T) {
		r := newRemoteFixture(t)
		writeFile(t, r.src("local", "scenario.yaml"), "id: local\nnodes: []\n")
		if err := r.svc.FetchRemote(ctx, r.auth, "local"); !errors.Is(err, ErrNotLinked) {
			t.Fatalf("fetch of an unlinked scenario = %v", err)
		}
	})
}
