package vcs

import (
	"errors"
	"fmt"
	"testing"

	domainvcs "heracles/backend/domain/vcs"
)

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
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.got(fmt.Errorf("wrapped: %w", tc.in))
			if !errors.Is(err, tc.want) || !errors.Is(err, tc.in) {
				t.Fatalf("mapped %v to %v, want %v wrapping it", tc.in, err, tc.want)
			}
		})
	}
	if err := repositoryError(nil); err != nil {
		t.Errorf("repository mapping of nil = %v", err)
	}
}
