package vcs

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"heracles/backend/config"
	domainvcs "heracles/backend/domain/vcs"
)

// TestErrorMessages checks the structured errors' text and that a
// divergence matches ErrDiverged.
func TestErrorMessages(t *testing.T) {
	rl := &RemoteRateLimitedError{RetryAfter: time.Minute}
	if !strings.Contains(rl.Error(), "1m0s") {
		t.Errorf("rate limit message = %q", rl.Error())
	}
	d := &DivergedError{Local: "0123456789", Remote: "abcdef0123", MergeBase: "fe", LocalOnly: 2, RemoteOnly: 3}
	if msg := d.Error(); !strings.Contains(msg, "0123456 has 2") || !strings.Contains(msg, "abcdef0 lacks, which has 3") || !strings.Contains(msg, `"fe"`) {
		t.Errorf("divergence message = %q", msg)
	}
	if !errors.Is(fmt.Errorf("push: %w", d), ErrDiverged) {
		t.Error("a divergence does not match ErrDiverged")
	}
}

// TestFailureCode checks every recorded failure code.
func TestFailureCode(t *testing.T) {
	cases := map[string]error{
		"rate-limited":     &RemoteRateLimitedError{},
		"not-found":        ErrRemoteNotFound,
		"access-denied":    ErrRemoteAccessDenied,
		"moved":            ErrRemoteMoved,
		"limit-exceeded":   ErrLimitExceeded,
		"incomplete":       ErrRepositoryUnsupported,
		"branch-not-found": ErrBranchNotFound,
		"interrupted":      context.DeadlineExceeded,
		"unavailable":      ErrRemoteUnavailable,
		"failed":           errors.New("other"),
	}
	for want, err := range cases {
		if got := failureCode(fmt.Errorf("wrapped: %w", err)); got != want {
			t.Errorf("failureCode(%v) = %q, want %q", err, got, want)
		}
	}
}

// TestStoreErrorMapping checks how store refusals map onto this package's
// errors, the original kept in the chain, and that nil and unknown errors
// pass through.
func TestStoreErrorMapping(t *testing.T) {
	other := errors.New("disk on fire")
	cases := []struct {
		name string
		got  func(error) error
		in   error
		want error
	}{
		{"repository: not a repository", repositoryError, domainvcs.ErrNotRepository, ErrRepositoryUnsupported},
		{"repository: unsupported layout", repositoryError, domainvcs.ErrUnsupportedRepository, ErrRepositoryUnsupported},
		{"repository: incomplete history", repositoryError, domainvcs.ErrIncompleteHistory, ErrRepositoryUnsupported},
		{"repository: limit", repositoryError, domainvcs.ErrLimitExceeded, ErrLimitExceeded},
		{"repository: unknown ref", repositoryError, domainvcs.ErrRefNotFound, ErrBranchNotFound},
		{"repository: other", repositoryError, other, other},
		{"branch: exists", branchError, domainvcs.ErrRefExists, ErrBranchExists},
		{"branch: unknown", branchError, domainvcs.ErrRefNotFound, ErrBranchNotFound},
		{"branch: other", branchError, other, other},
		{"content: limit", contentError, domainvcs.ErrLimitExceeded, ErrLimitExceeded},
		{"content: other", contentError, domainvcs.ErrUnsupportedContent, domainvcs.ErrUnsupportedContent},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.got(fmt.Errorf("wrapped: %w", tc.in))
			if !errors.Is(err, tc.want) || !errors.Is(err, tc.in) {
				t.Fatalf("mapped %v to %v, want %v wrapping it", tc.in, err, tc.want)
			}
		})
	}
	for name, mapper := range map[string]func(error) error{"repository": repositoryError, "branch": branchError} {
		if err := mapper(nil); err != nil {
			t.Errorf("%s mapping of nil = %v", name, err)
		}
	}
}

// TestBranchOriginValid checks the two origins and the zero value.
func TestBranchOriginValid(t *testing.T) {
	for origin, want := range map[BranchOrigin]bool{FromCurrent: true, FromBase: true, 0: false, FromBase + 1: false} {
		if origin.Valid() != want {
			t.Errorf("BranchOrigin(%d).Valid() = %v, want %v", origin, !want, want)
		}
	}
}

// TestProposalDiffOptions checks the configured bounds and that rename
// detection needs both rename settings.
func TestProposalDiffOptions(t *testing.T) {
	cfg := &config.AppConfig{
		VCS:    config.VCS{DiffMaxFileBytes: 1 << 20},
		GitHub: config.GitHub{PullRequestDiffMaxBytes: 1 << 16, PullRequestRenameSimilarity: 60, PullRequestRenameLimit: 500},
	}
	s := &Service{cfg: cfg}
	opts := s.proposalDiffOptions()
	if !opts.DetectRenames || opts.RenameScore != 60 || opts.RenameLimit != 500 || opts.MaxPatchBytes != cfg.GitHub.PullRequestDiffMaxBytes || opts.MaxFileBytes != cfg.VCS.DiffMaxFileBytes {
		t.Fatalf("options = %+v", opts)
	}
	cfg.GitHub.PullRequestRenameLimit = 0
	if opts := s.proposalDiffOptions(); opts.DetectRenames || opts.RenameLimit != 0 {
		t.Fatalf("options without a rename limit = %+v", opts)
	}
}
