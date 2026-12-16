package github

import (
	"errors"
	"fmt"
	"testing"
	"time"
)

// epoch is the fixed instant the credential tests start from.
var epoch = time.Unix(1_700_000_000, 0)

// TestNewCredentials converts relative expiries into absolute ones and drops the meaningless ones.
func TestNewCredentials(t *testing.T) {
	for _, tc := range []struct {
		name                    string
		token                   Token
		wantAccess, wantRefresh time.Time
	}{
		{"both expiries become absolute", Token{AccessToken: "a", RefreshToken: "r", ExpiresIn: 8 * time.Hour, RefreshTokenExpiresIn: 24 * time.Hour},
			epoch.Add(8 * time.Hour), epoch.Add(24 * time.Hour)},
		{"no expiry stays zero", Token{AccessToken: "a"}, time.Time{}, time.Time{}},
		{"a refresh token without expiry keeps a zero expiry", Token{AccessToken: "a", RefreshToken: "r", ExpiresIn: time.Hour},
			epoch.Add(time.Hour), time.Time{}},
		{"a refresh expiry without a refresh token is dropped", Token{AccessToken: "a", RefreshTokenExpiresIn: time.Hour}, time.Time{}, time.Time{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := NewCredentials(epoch, tc.token)
			if c.AccessToken != tc.token.AccessToken || c.RefreshToken != tc.token.RefreshToken {
				t.Fatalf("tokens = %q, %q", c.AccessToken, c.RefreshToken)
			}
			if !c.AccessExpiresAt.Equal(tc.wantAccess) || !c.RefreshExpiresAt.Equal(tc.wantRefresh) {
				t.Fatalf("expiries = %v, %v; want %v, %v", c.AccessExpiresAt, c.RefreshExpiresAt, tc.wantAccess, tc.wantRefresh)
			}
		})
	}
}

// TestCredentialsExpiry checks AccessExpired, NeedsRefresh and CanRefresh at their boundaries.
func TestCredentialsExpiry(t *testing.T) {
	const margin = 5 * time.Minute
	full := NewCredentials(epoch, Token{AccessToken: "a", RefreshToken: "r", ExpiresIn: 8 * time.Hour, RefreshTokenExpiresIn: 24 * time.Hour})
	bare := NewCredentials(epoch, Token{AccessToken: "a"})
	open := NewCredentials(epoch, Token{AccessToken: "a", RefreshToken: "r", ExpiresIn: time.Hour})
	far := epoch.Add(100 * 365 * 24 * time.Hour)
	for _, tc := range []struct {
		name                              string
		c                                 Credentials
		now                               time.Time
		expired, needsRefresh, canRefresh bool
	}{
		{"a fresh pair", full, epoch, false, false, true},
		{"one nanosecond before the margin", full, epoch.Add(8*time.Hour - margin - time.Nanosecond), false, false, true},
		{"at the margin", full, epoch.Add(8*time.Hour - margin), false, true, true},
		{"at the access expiry", full, epoch.Add(8 * time.Hour), true, true, true},
		{"one nanosecond before the refresh expiry", full, epoch.Add(24*time.Hour - time.Nanosecond), true, true, true},
		{"at the refresh expiry", full, epoch.Add(24 * time.Hour), true, true, false},
		{"no expiry and no refresh token", bare, far, false, false, false},
		{"a refresh token without expiry", open, far, true, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.c.AccessExpired(tc.now); got != tc.expired {
				t.Errorf("AccessExpired = %v, want %v", got, tc.expired)
			}
			if got := tc.c.NeedsRefresh(tc.now, margin); got != tc.needsRefresh {
				t.Errorf("NeedsRefresh = %v, want %v", got, tc.needsRefresh)
			}
			if got := tc.c.CanRefresh(tc.now); got != tc.canRefresh {
				t.Errorf("CanRefresh = %v, want %v", got, tc.canRefresh)
			}
		})
	}
}

// TestNextPollInterval adds the slow_down increment or takes GitHub's longer interval.
func TestNextPollInterval(t *testing.T) {
	for _, tc := range []struct {
		name     string
		current  time.Duration
		slowDown *SlowDownError
		want     time.Duration
	}{
		{"slow_down without an interval adds the increment", 5 * time.Second, &SlowDownError{}, 10 * time.Second},
		{"a longer named interval wins", 5 * time.Second, &SlowDownError{Interval: 30 * time.Second}, 30 * time.Second},
		{"a shorter named interval is ignored", 20 * time.Second, &SlowDownError{Interval: 10 * time.Second}, 25 * time.Second},
		{"nil slow_down adds the increment", 5 * time.Second, nil, 10 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := NextPollInterval(tc.current, tc.slowDown); got != tc.want {
				t.Fatalf("NextPollInterval = %s, want %s", got, tc.want)
			}
		})
	}
}

// TestTransientAndNotProcessed classifies failures as transient and as certainly unprocessed.
func TestTransientAndNotProcessed(t *testing.T) {
	limited := &RateLimitError{RetryAfter: 40 * time.Second}
	for _, tc := range []struct {
		name                    string
		err                     error
		transient, notProcessed bool
	}{
		{"unavailable", ErrUnavailable, true, false},
		{"wrapped unavailable", fmt.Errorf("x: %w", ErrUnavailable), true, false},
		{"timed out", fmt.Errorf("%w: request timed out", ErrUnavailable), true, false},
		{"rate limited", limited, true, true},
		{"wrapped rate limit", fmt.Errorf("x: %w", limited), true, true},
		{"never sent", fmt.Errorf("%w: %w: connection failed", ErrUnavailable, ErrNotSent), true, true},
		{"unauthorized", ErrUnauthorized, false, false},
		{"forbidden", ErrForbidden, false, false},
		{"bad refresh token", ErrBadRefreshToken, false, false},
		{"invalid response", ErrInvalidResponse, false, false},
		{"access denied", ErrAccessDenied, false, false},
		{"an unrelated error", errors.New("other"), false, false},
		{"nil", nil, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := Transient(tc.err); got != tc.transient {
				t.Errorf("Transient = %v, want %v", got, tc.transient)
			}
			if got := NotProcessed(tc.err); got != tc.notProcessed {
				t.Errorf("NotProcessed = %v, want %v", got, tc.notProcessed)
			}
		})
	}
}

// TestRetryWait takes the longer of the floor and a rate limit's wait.
func TestRetryWait(t *testing.T) {
	limited := &RateLimitError{RetryAfter: 40 * time.Second}
	for _, tc := range []struct {
		name    string
		err     error
		atLeast time.Duration
		want    time.Duration
	}{
		{"a longer rate-limit wait wins", limited, 2 * time.Second, 40 * time.Second},
		{"a wrapped rate limit is found", fmt.Errorf("x: %w", limited), 2 * time.Second, 40 * time.Second},
		{"a longer floor wins", limited, time.Minute, time.Minute},
		{"no rate limit gives the floor", ErrUnavailable, 2 * time.Second, 2 * time.Second},
		{"nil gives the floor", nil, 2 * time.Second, 2 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := RetryWait(tc.err, tc.atLeast); got != tc.want {
				t.Fatalf("RetryWait = %s, want %s", got, tc.want)
			}
		})
	}
}

// TestCanPublishFor accepts base and the forks of its network only.
func TestCanPublishFor(t *testing.T) {
	base := Repository{RepositoryRef: RepositoryRef{ID: 5, Owner: "org", Name: "s"}}
	fork := Repository{RepositoryRef: RepositoryRef{ID: 9, Owner: "me", Name: "s"}, Fork: true,
		Parent: &RepositoryRef{ID: 5}, Source: &RepositoryRef{ID: 5}}
	forkOfFork := Repository{RepositoryRef: RepositoryRef{ID: 10}, Fork: true, Parent: &RepositoryRef{ID: 9}, Source: &RepositoryRef{ID: 5}}
	other := Repository{RepositoryRef: RepositoryRef{ID: 11}}
	otherFork := Repository{RepositoryRef: RepositoryRef{ID: 12}, Fork: true, Parent: &RepositoryRef{ID: 11}, Source: &RepositoryRef{ID: 11}}
	sourceless := Repository{RepositoryRef: RepositoryRef{ID: 13}, Fork: true}
	for _, tc := range []struct {
		name      string
		base, pub Repository
		want      bool
	}{
		{"base itself", base, base, true},
		{"a fork of base", base, fork, true},
		{"a fork of a fork of base", base, forkOfFork, true},
		{"another fork of the network when base is a fork", fork, forkOfFork, true},
		{"the network root when base is a fork", fork, base, false},
		{"an unrelated repository", base, other, false},
		{"a fork of another network", base, otherFork, false},
		{"a fork with no known source", base, sourceless, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := CanPublishFor(tc.base, tc.pub); got != tc.want {
				t.Fatalf("CanPublishFor = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestRepositoryNameAndURLs checks the re-exported name rule and the URLs built on it.
func TestRepositoryNameAndURLs(t *testing.T) {
	if err := ValidateRepositoryName("lab", "plant"); err != nil {
		t.Fatalf("a valid name refused: %v", err)
	}
	if err := ValidateRepositoryName("lab", ".."); !errors.Is(err, ErrInvalidRepositoryName) {
		t.Fatalf("ValidateRepositoryName(..) = %v, want ErrInvalidRepositoryName", err)
	}
	if u, err := GitURL("lab", "plant"); err != nil || u != "https://github.com/lab/plant.git" {
		t.Fatalf("GitURL = %q, %v", u, err)
	}
	if u, err := GitURL("lab", "plant.git"); !errors.Is(err, ErrInvalidRepositoryName) || u != "" {
		t.Fatalf("GitURL(plant.git) = %q, %v; want ErrInvalidRepositoryName", u, err)
	}
	if got := InstallationURL(""); got != "" {
		t.Fatalf("InstallationURL without a slug = %q, want empty", got)
	}
	if got := InstallationURL("example-app"); got != "https://github.com/apps/example-app/installations/new" {
		t.Fatalf("InstallationURL = %q", got)
	}
}

// TestPullRequestHead names the head as GitHub requires for each repository relation.
func TestPullRequestHead(t *testing.T) {
	base := RepositoryRef{ID: 7, Owner: "lab", Name: "plant"}
	for _, tc := range []struct {
		name           string
		head           RepositoryRef
		spec, headRepo string
	}{
		{"the same repository gives the bare branch", base, "work", ""},
		{"a fork of another owner gives owner:branch", RepositoryRef{ID: 9, Owner: "me", Name: "plant"}, "me:work", ""},
		{"a fork of the same owner adds the head repository", RepositoryRef{ID: 11, Owner: "lab", Name: "plant-fork"}, "lab:work", "plant-fork"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if spec, repo := PullRequestHead(base, tc.head, "work"); spec != tc.spec || repo != tc.headRepo {
				t.Fatalf("PullRequestHead = %q, %q; want %q, %q", spec, repo, tc.spec, tc.headRepo)
			}
		})
	}
}

// TestMatchesPullRequestPair matches a pull request only on its exact repository ids and branches.
func TestMatchesPullRequestPair(t *testing.T) {
	base := RepositoryRef{ID: 7, Owner: "lab", Name: "plant"}
	fork := RepositoryRef{ID: 9, Owner: "me", Name: "plant"}
	impostor := RepositoryRef{ID: 99, Owner: "me", Name: "plant"}
	pr := PullRequest{Base: PullRequestRef{Repository: &base, Branch: "trunk"}, Head: PullRequestRef{Repository: &fork, Branch: "work"}}
	for _, tc := range []struct {
		name string
		pr   PullRequest
		want bool
	}{
		{"the exact pair", pr, true},
		{"another head repository with the same name", PullRequest{Base: pr.Base, Head: PullRequestRef{Repository: &impostor, Branch: "work"}}, false},
		{"another base repository", PullRequest{Base: PullRequestRef{Repository: &impostor, Branch: "trunk"}, Head: pr.Head}, false},
		{"another head branch", PullRequest{Base: pr.Base, Head: PullRequestRef{Repository: &fork, Branch: "work-2"}}, false},
		{"another base branch", PullRequest{Base: PullRequestRef{Repository: &base, Branch: "main"}, Head: pr.Head}, false},
		{"a deleted fork", PullRequest{Base: pr.Base, Head: PullRequestRef{Branch: "work"}}, false},
		{"a missing base repository", PullRequest{Base: PullRequestRef{Branch: "trunk"}, Head: pr.Head}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := MatchesPullRequestPair(tc.pr, base, fork, "work", "trunk"); got != tc.want {
				t.Fatalf("MatchesPullRequestPair = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestProtectedBranchRefusal recognises only GitHub's protected-branch refusal, in any letter case.
func TestProtectedBranchRefusal(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		want         bool
	}{
		{"the hook's lower-case refusal", "protected branch hook declined", true},
		{"the GH006 refusal", "GH006: Protected branch update failed for refs/heads/main.", true},
		{"an empty reason", "", false},
		{"another hook's refusal", "pre-receive hook declined", false},
		{"a non-fast-forward", "non-fast-forward", false},
		{"a read-only branch", "branch is read-only", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ProtectedBranchRefusal(tc.reason); got != tc.want {
				t.Fatalf("ProtectedBranchRefusal(%q) = %v, want %v", tc.reason, got, tc.want)
			}
		})
	}
}
