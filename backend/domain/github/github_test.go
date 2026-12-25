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
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := NextPollInterval(tc.current, tc.slowDown); got != tc.want {
				t.Fatalf("NextPollInterval = %s, want %s", got, tc.want)
			}
		})
	}
}

// TestTransient tells temporary failures from definitive ones.
func TestTransient(t *testing.T) {
	limited := &RateLimitError{RetryAfter: 40 * time.Second}
	for _, tc := range []struct {
		name      string
		err       error
		transient bool
	}{
		{"unavailable", ErrUnavailable, true},
		{"wrapped unavailable", fmt.Errorf("x: %w", ErrUnavailable), true},
		{"timed out", fmt.Errorf("%w: request timed out", ErrUnavailable), true},
		{"rate limited", limited, true},
		{"wrapped rate limit", fmt.Errorf("x: %w", limited), true},
		{"unauthorized", ErrUnauthorized, false},
		{"forbidden", ErrForbidden, false},
		{"bad refresh token", ErrBadRefreshToken, false},
		{"invalid response", ErrInvalidResponse, false},
		{"access denied", ErrAccessDenied, false},
		{"an unrelated error", errors.New("other"), false},
		{"nil", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := Transient(tc.err); got != tc.transient {
				t.Errorf("Transient = %v, want %v", got, tc.transient)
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

// TestURLs checks the URLs of a repository and of an App's installation.
func TestURLs(t *testing.T) {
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

// TestProtectedBranchRefusal recognises only the refusals of GitHub's branch protection and rulesets, in any letter case.
func TestProtectedBranchRefusal(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		want         bool
	}{
		{"the hook's lower-case refusal", "protected branch hook declined", true},
		{"the GH006 refusal", "GH006: Protected branch update failed for refs/heads/main.", true},
		{"a ruleset", "push declined due to repository rule violations", true},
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
