package vcs

import (
	"context"
	"errors"
	"fmt"

	domainvcs "heracles/backend/domain/vcs"
	"heracles/backend/orchestration/sources"
)

// UpdateResult is what UpdateBranch left.
type UpdateResult struct {
	Revision string
	// SourcesReplaced reports that the branch moved and src/ with it.
	SourcesReplaced bool
}

// UpdateBranch fast-forwards the selected branch to source, a branch of GitHub
// as last fetched: its own copy there, or the base branch. A source with nothing
// new changes nothing; one that lacks commits of the selected branch is
// ErrDiverged. A move replaces the sources (swapSources), which must be clean,
// and needs a scenario that is not deployed. It requires a current
// expectedRevision and expectedBinding.
func (s *Service) UpdateBranch(ctx context.Context, id, expectedRevision, expectedBinding, source string) (UpdateResult, error) {
	if err := domainvcs.ValidateBranchName(source); err != nil {
		return UpdateResult{}, err
	}
	ctx, cancel := s.withTimeout(ctx)
	defer cancel()
	var replaced bool
	rev, err := s.sources.Mutate(ctx, id, expectedRevision, sources.All(), func() error {
		binding, store, err := s.bound(ctx, id)
		if err != nil {
			return err
		}
		defer func() { _ = store.Close() }()
		if err := checkBinding(binding, expectedBinding); err != nil {
			return err
		}
		if err := requireRemote(id, binding); err != nil {
			return err
		}
		head, err := store.Branch(binding.SelectedBranch())
		if err != nil {
			return err
		}
		c, err := s.compare(id, store, head, source)
		switch {
		case errors.Is(err, domainvcs.ErrRefNotFound):
			return fmt.Errorf("branch %q: %w", source, ErrRemoteNotFetched)
		case err != nil:
			return err
		case c.rel.BOnly == 0:
			return nil
		case c.rel.AOnly > 0:
			return fmt.Errorf("%w: %d commits only here, %d only on GitHub", ErrDiverged, c.rel.AOnly, c.rel.BOnly)
		}
		if err := s.checkNotRunning(id); err != nil {
			return err
		}
		if err := s.requireClean(ctx, id, store, binding, head); err != nil {
			return err
		}
		replaced = true
		move := domainvcs.RefMove{Branch: binding.SelectedBranch(), From: head, To: c.remote}
		_, err = s.swapSources(ctx, id, store, binding, head, binding, c.remote, []domainvcs.RefMove{move})
		return err
	})
	if err != nil {
		return UpdateResult{}, err
	}
	return UpdateResult{Revision: rev, SourcesReplaced: replaced}, nil
}

// requireClean refuses sources that differ from head's tree.
func (s *Service) requireClean(ctx context.Context, id string, store domainvcs.Store, binding Binding, head string) error {
	changes, err := s.uncommitted(ctx, id, store, binding, head)
	if err != nil {
		return err
	}
	if len(changes) > 0 {
		return fmt.Errorf("%w: %s", ErrDirtySources, describeChanges(changes))
	}
	return nil
}
