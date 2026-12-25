package vcs

import (
	"context"
	"errors"
	"fmt"
	"testing"

	domaingithub "heracles/backend/domain/github"
	domainvcs "heracles/backend/domain/vcs"
)

// TestRemoteFailure checks what each kind of failure becomes: what was sent stays
// uncertain whatever ended the call, then why the authorization ended, then the
// caller's own cancellation, then the remote's answer.
func TestRemoteFailure(t *testing.T) {
	live, left := context.Background(), cancelled(context.Background())
	ended := newAuth()
	ended.cancel()
	for _, c := range []struct {
		name string
		ctx  context.Context
		auth *fakeAuth
		err  error
		want error
	}{
		{"nothing", live, ended, nil, nil},
		{"a push sent", left, ended, fmt.Errorf("%w: %w", domainvcs.ErrOutcomeUnknown, context.Canceled), ErrPushUncertain},
		{"a pull request sent", left, ended, fmt.Errorf("%w: %w", domaingithub.ErrOutcomeUnknown, context.Canceled), ErrPullRequestUncertain},
		{"the authorization ended", live, ended, context.Canceled, errAuthEnded},
		{"the caller left", left, newAuth(), context.Canceled, context.Canceled},
		{"the operation timed out", live, newAuth(), context.DeadlineExceeded, ErrRemoteUnavailable},
		{"a repository name", live, newAuth(), fmt.Errorf("x: %w", domaingithub.ErrInvalidRepositoryName), ErrInvalidRemoteName},
		{"a refusal of this package", live, newAuth(), ErrLinkAmbiguous, ErrLinkAmbiguous},
	} {
		if err := remoteFailure(c.ctx, c.auth, c.err); !errors.Is(err, c.want) {
			t.Errorf("%s: remoteFailure = %v, want %v", c.name, err, c.want)
		}
	}
}

// cancelled returns ctx, ended.
func cancelled(ctx context.Context) context.Context {
	ctx, cancel := context.WithCancel(ctx)
	cancel()
	return ctx
}

// TestWithTokenFailsOnASecondUnauthorized checks a call refused with both
// tokens ends the authorization.
func TestWithTokenFailsOnASecondUnauthorized(t *testing.T) {
	calls := 0
	auth := newAuth()
	auth.renew = "again"
	_, err := withToken(context.Background(), auth, func(string) (int, error) {
		calls++
		return 0, domaingithub.ErrUnauthorized
	})
	if !errors.Is(err, errAuthEnded) || calls != 2 {
		t.Fatalf("withToken = %v after %d calls, want the end of the authorization after 2", err, calls)
	}
}
