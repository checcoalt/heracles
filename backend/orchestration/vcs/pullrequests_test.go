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
	"heracles/backend/orchestration/sources"
)

// prFixture is a push fixture whose work branch is published; it returns the
// commit proposed.
func prFixture(t *testing.T) (*remoteFixture, string) {
	t.Helper()
	r, local := pushFixture(t)
	r.push(local)
	return r, local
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
	r.svc = New(r.cfg, discardLogger, r.running, coord, gitOpener{srv: r.srv}, r.gh)
	r.svc.now = func() time.Time { return r.clock }
}

// request confirms preview p with a title.
func request(p PullRequestPreview) PullRequestRequest {
	return PullRequestRequest{ExpectedBinding: p.Binding.State, HeadSHA: p.HeadSHA, Title: "Mine", Body: p.SuggestedBody}
}

func TestPullRequestOfTheWorkBranch(t *testing.T) {
	r, local := prFixture(t)
	p := r.preview()
	if p.Blocked != nil || p.Open != nil || p.Account != fakeLogin || p.HeadSHA != local || p.Binding != r.status("alpha").Binding {
		t.Fatalf("preview = %+v", p)
	}
	if p.Commits != 1 || p.Files != 1 || p.SuggestedTitle != "edit" || p.SuggestedBody != "- edit\n" {
		t.Fatalf("proposal = %+v", p)
	}
	if r.gh.creates != 0 {
		t.Fatal("a preview reached the creation endpoint")
	}
	req := request(p)
	r.gh.lists = 0
	res, err := r.create(req)
	if err != nil || res.Reused || res.PullRequest.Number != 1 || res.PullRequest.HTMLURL != "https://github.com/owner/repo/pull/1" {
		t.Fatalf("CreatePullRequest = %+v, %v", res, err)
	}
	if r.gh.lists != 0 {
		t.Fatal("a creation searched before it asked GitHub")
	}
	if got := r.gh.requests; len(got) != 1 || got[0] != (domaingithub.NewPullRequest{Title: "Mine", Body: "- edit\n", Head: "work", Base: "trunk"}) {
		t.Fatalf("creation requests = %+v", got)
	}
	// The pair's open pull request is all a preview shows, also with a commit
	// not pushed yet, and confirming again returns it.
	if again, err := r.create(req); err != nil || !again.Reused || again.PullRequest != res.PullRequest || len(r.gh.pulls) != 1 {
		t.Fatalf("second CreatePullRequest = %+v, %v", again, err)
	}
	r.commitEdit("alpha", "print('later')\n")
	if open := r.preview(); open.Open == nil || open.Open.Number != 1 || open.Blocked != nil || open.Commits != 0 {
		t.Fatalf("preview with an open pull request = %+v", open)
	}
	// Closed, it is never reused.
	r.push(r.status("alpha").Current.Hash)
	r.gh.closePull(1)
	if res, err := r.create(request(r.preview())); err != nil || res.Reused || res.PullRequest.Number != 2 {
		t.Fatalf("CreatePullRequest after the close = %+v, %v", res, err)
	}
}

// TestAForksPullRequestIsNotOurs checks the pull request of a fork that has the
// repository's owner and a branch of the same name is not taken for this one.
func TestAForksPullRequestIsNotOurs(t *testing.T) {
	r, _ := prFixture(t)
	r.gh.pulls = append(r.gh.pulls, pull{PullRequest: PullRequest{Number: 1, HeadRepositoryID: 300}, head: "work", base: "trunk"})
	if p := r.preview(); p.Open != nil {
		t.Fatalf("preview = %+v", p)
	}
	if res, err := r.create(request(r.preview())); err != nil || res.Reused || res.PullRequest.Number != 2 {
		t.Fatalf("CreatePullRequest = %+v, %v", res, err)
	}
}

func TestPullRequestPreviewSaysWhatBlocksIt(t *testing.T) {
	blocked := func(t *testing.T, r *remoteFixture, want error) {
		t.Helper()
		if p := r.preview(); !errors.Is(p.Blocked, want) || p.Commits != 0 {
			t.Fatalf("preview = %+v, want it blocked by %v", p, want)
		}
	}
	t.Run("never pushed", func(t *testing.T) {
		r, _ := pushFixture(t)
		blocked(t, r, ErrHeadNotPublished)
	})
	t.Run("commits after the push", func(t *testing.T) {
		r, _ := prFixture(t)
		r.commitEdit("alpha", "print('again')\n")
		blocked(t, r, ErrHeadNotPublished)
	})
	t.Run("commits of someone else, unknown here and then fetched", func(t *testing.T) {
		r, _ := prFixture(t)
		r.advance("work", "docs", map[string]string{"notes.md": "theirs\n"})
		blocked(t, r, ErrRemoteAhead)
		r.fetch("alpha")
		blocked(t, r, ErrRemoteAhead)
	})
	t.Run("nothing the base lacks", func(t *testing.T) {
		r := newRemoteFixture(t)
		seed := r.seed()
		r.importPlant("alpha")
		r.workBranch("alpha", "work")
		r.push(seed)
		blocked(t, r, ErrNothingToPropose)
	})
	t.Run("a commit made while GitHub answered", func(t *testing.T) {
		r, _ := prFixture(t)
		r.gh.onList = func() { r.commitEdit("alpha", "print('meanwhile')\n") }
		blocked(t, r, ErrHeadNotPublished)
	})
	t.Run("not changes left to commit", func(t *testing.T) {
		r, _ := prFixture(t)
		writeFile(t, r.src("alpha", "files/draft.py"), "print('draft')\n")
		if p := r.preview(); p.Blocked != nil || p.Files != 1 {
			t.Fatalf("preview with uncommitted work = %+v", p)
		}
	})
	t.Run("not a base branch that moved on GitHub", func(t *testing.T) {
		r, _ := prFixture(t)
		p := r.preview()
		r.advance("trunk", "docs", map[string]string{"notes.md": "upstream\n"})
		if p := r.preview(); p.Blocked != nil || p.Commits != 1 || p.Files != 1 {
			t.Fatalf("preview after the base moved = %+v", p)
		}
		if _, err := r.create(request(p)); err != nil {
			t.Fatalf("CreatePullRequest after the base moved = %v", err)
		}
	})
}

// TestAnUncertainCreationIsSettledByTheNextOne checks a creation whose
// answer was lost: when GitHub made the pull request the next one reuses it,
// when it did not the next one makes it. A restart in between changes
// nothing.
func TestAnUncertainCreationIsSettledByTheNextOne(t *testing.T) {
	for _, created := range []bool{true, false} {
		t.Run(fmt.Sprintf("created %t", created), func(t *testing.T) {
			r, _ := prFixture(t)
			lost := fmt.Errorf("%w: connection reset", domaingithub.ErrOutcomeUnknown)
			if created {
				r.gh.lostAnswer = lost
			} else {
				r.gh.createErr = lost
			}
			req := request(r.preview())
			if _, err := r.create(req); !errors.Is(err, ErrPullRequestUncertain) {
				t.Fatalf("CreatePullRequest = %v, want ErrPullRequestUncertain", err)
			}
			r.gh.lostAnswer, r.gh.createErr = nil, nil
			r.restart()
			if p := r.preview(); p.Blocked != nil || (p.Open != nil) != created {
				t.Fatalf("preview after an uncertain creation = %+v", p)
			}
			if res, err := r.create(req); err != nil || res.Reused != created || res.PullRequest.Number != 1 {
				t.Fatalf("second CreatePullRequest = %+v, %v", res, err)
			}
			if len(r.gh.pulls) != 1 {
				t.Fatalf("GitHub holds %d pull requests, want 1", len(r.gh.pulls))
			}
		})
	}
}

func TestACreationInterruptedByTheEndOfTheAuthorizationStaysUncertain(t *testing.T) {
	r, _ := prFixture(t)
	p := r.preview()
	// The request reached GitHub, which created the pull request; the logout
	// comes while the answer is on its way.
	r.gh.onCreate = r.auth.cancel
	r.gh.lostAnswer = fmt.Errorf("%w: %w", domaingithub.ErrOutcomeUnknown, context.Canceled)
	if _, err := r.create(request(p)); !errors.Is(err, ErrPullRequestUncertain) {
		t.Fatalf("CreatePullRequest = %v, want ErrPullRequestUncertain", err)
	}
}

func TestOnlyOnePullRequestCreationRunsAtATime(t *testing.T) {
	r, local := prFixture(t)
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
	// A double click and a push wait for the creation.
	if _, err := r.create(request(p)); !errors.Is(err, ErrRemoteOperationPending) {
		t.Fatalf("concurrent CreatePullRequest = %v", err)
	}
	if err := r.tryPush("alpha", local); !errors.Is(err, ErrRemoteOperationPending) {
		t.Fatalf("Push during the creation = %v", err)
	}
	close(release)
	if err := <-done; err != nil || r.gh.creates != 1 {
		t.Fatalf("CreatePullRequest = %v after %d creations", err, r.gh.creates)
	}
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
				return errors.Is(err, ErrRemoteRateLimited) && strings.Contains(err.Error(), "retry after 1m0s")
			}},
			{"invalid", &domaingithub.ValidationError{Messages: []string{"title is too long"}}, func(err error) bool {
				return errors.Is(err, ErrPullRequestRejected) && strings.Contains(err.Error(), "title is too long")
			}},
		} {
			t.Run(c.name, func(t *testing.T) {
				r, _ := prFixture(t)
				r.gh.createErr = c.err
				if _, err := r.create(request(r.preview())); !c.want(err) {
					t.Fatalf("CreatePullRequest = %v", err)
				}
			})
		}
	})
	t.Run("GitHub refuses, and the search for an open one fails", func(t *testing.T) {
		r, _ := prFixture(t)
		req := request(r.preview())
		r.gh.createErr = &domaingithub.ValidationError{Messages: []string{"refused"}}
		r.gh.listErr = domaingithub.ErrUnavailable
		if _, err := r.create(req); !errors.Is(err, ErrPullRequestRejected) {
			t.Fatalf("CreatePullRequest = %v, want GitHub's refusal", err)
		}
	})
	t.Run("the work branch moved", func(t *testing.T) {
		for name, move := range map[string]func(r *remoteFixture){
			"here":      func(r *remoteFixture) { r.commitEdit("alpha", "print('again')\n") },
			"on GitHub": func(r *remoteFixture) { r.advance("work", "docs", map[string]string{"n.md": "x\n"}) },
			"away":      func(r *remoteFixture) { r.srv.DeleteBranch("owner", "repo", "work") },
		} {
			t.Run(name, func(t *testing.T) {
				r, _ := prFixture(t)
				req := request(r.preview())
				move(r)
				if _, err := r.create(req); !errors.Is(err, ErrPreviewStale) || r.gh.creates != 0 {
					t.Fatalf("CreatePullRequest = %v after %d creations", err, r.gh.creates)
				}
			})
		}
	})
	t.Run("invalid confirmations", func(t *testing.T) {
		r, _ := prFixture(t)
		p := r.preview()
		untitled, stale := request(p), request(p)
		untitled.Title, stale.ExpectedBinding = " \t", "old"
		if _, err := r.create(untitled); !errors.Is(err, ErrPullRequestInvalid) {
			t.Fatalf("CreatePullRequest without a title = %v", err)
		}
		if _, err := r.create(stale); !errors.Is(err, ErrBindingChanged) {
			t.Fatalf("CreatePullRequest(stale binding) = %v", err)
		}
		r.auth.cancel()
		if _, err := r.create(request(p)); !errors.Is(err, errAuthEnded) || r.gh.creates != 0 {
			t.Fatalf("CreatePullRequest after the authorization ended = %v", err)
		}
	})
	t.Run("not a GitHub proposal", func(t *testing.T) {
		r := newRemoteFixture(t)
		r.seed()
		r.importPlant("alpha")
		if _, err := r.svc.PreviewPullRequest(context.Background(), r.auth, "alpha"); !errors.Is(err, ErrNoWorkBranch) {
			t.Fatalf("PreviewPullRequest without a work branch = %v", err)
		}
		path, _ := r.bareSource("lab.git", repoFiles)
		r.fixture.importPlant("local", path)
		r.workBranch("local", "work")
		if _, err := r.svc.PreviewPullRequest(context.Background(), r.auth, "local"); !errors.Is(err, ErrNotRemote) {
			t.Fatalf("PreviewPullRequest of a local link = %v", err)
		}
	})
}

func TestPullRequestPreviewCountsTheWholeProposal(t *testing.T) {
	r := newRemoteFixture(t)
	seed := r.seed()
	r.importPlant("alpha")
	r.workBranch("alpha", "work")
	r.push(seed)
	// Commits from elsewhere on the published work branch: a rename and a
	// binary file in the scenario, a file outside it, another scenario
	// removed. The suggestion lists only a page of them.
	r.cfg.VCS.HistoryPageSize = 2
	r.advance("work", "scenarios/plant/src/files", map[string]string{"main.py": "print('v1')\n", "image.bin": "\x00\x01\x02\x03binary"})
	r.advance("work", "docs", map[string]string{"guide.md": "outside\n"})
	r.advance("work", "scenarios/other", nil)
	r.fetch("alpha")
	if _, err := r.update("alpha", "work"); err != nil {
		t.Fatalf("UpdateBranch: %v", err)
	}
	// A rename counts as the file removed and the one added.
	if p := r.preview(); p.Blocked != nil || p.Commits != 3 || p.Files != 5 || p.SuggestedTitle != "work" || strings.Count(p.SuggestedBody, "- ") != 3 || !strings.HasSuffix(p.SuggestedBody, "- ...\n") {
		t.Fatalf("preview = %+v", p)
	}
}
