package vcs

import (
	"context"
	"errors"
	"fmt"
	"testing"

	domaingithub "heracles/backend/domain/github"
	domainvcs "heracles/backend/domain/vcs"
)

// TestRemoteFailureMapsInvalidNames keeps a repository-name refusal and a
// branch-name refusal apart.
func TestRemoteFailureMapsInvalidNames(t *testing.T) {
	ctx := context.Background()
	if err := remoteFailure(ctx, nil, fmt.Errorf("x: %w", domaingithub.ErrInvalidRepositoryName)); !errors.Is(err, ErrInvalidRemoteName) {
		t.Fatalf("repository name = %v", err)
	}
	if err := remoteFailure(ctx, nil, fmt.Errorf("x: %w", domaingithub.ErrInvalidBranchName)); !errors.Is(err, domainvcs.ErrInvalidBranchName) {
		t.Fatalf("branch name = %v", err)
	}
}

// lenientAuth is an authorization whose Rejected always hands out a token.
type lenientAuth struct{ *fakeAuth }

func (a lenientAuth) Rejected(context.Context) (string, error) { return "again", nil }

// TestWithTokenFailsOnASecondUnauthorized checks a call refused with both
// tokens fails even when the authorization still hands out tokens.
func TestWithTokenFailsOnASecondUnauthorized(t *testing.T) {
	calls := 0
	_, err := withToken(context.Background(), lenientAuth{newAuth()}, func(string) (int, error) {
		calls++
		return 0, domaingithub.ErrUnauthorized
	})
	if !errors.Is(err, domaingithub.ErrUnauthorized) || calls != 2 {
		t.Fatalf("withToken = %v after %d calls, want ErrUnauthorized after 2", err, calls)
	}
}
