package vcs

import (
	"context"
	"errors"
	"fmt"

	"heracles/backend/domain/scenario/storage"
	domainvcs "heracles/backend/domain/vcs"
)

// Status reports scenario id's version-control state at the returned
// revision: the binding, the base and selected heads, the changes of the
// sources against the selected head, and the last known remote state (no
// network). An unlinked scenario reports Linked false.
func (s *Service) Status(ctx context.Context, id string) (Status, error) {
	var st Status
	rev, err := s.sources.Read(ctx, id, func() error {
		binding, err := s.readBinding(ctx, id)
		if errors.Is(err, ErrNotLinked) {
			return nil
		}
		if err != nil {
			return err
		}
		store, err := s.openStore(ctx, id)
		if err != nil {
			return err
		}
		defer func() { _ = store.Close() }()
		st.Linked, st.Binding = true, binding
		if st.Base, st.Current, err = heads(store, binding); err != nil {
			return err
		}
		if st.Changes, err = s.uncommitted(ctx, id, store, binding, st.Current.Hash, s.cache(id)); err != nil {
			return err
		}
		if binding.Remote.IsSet() {
			if st.Remote, err = s.remoteStatus(ctx, id, binding, store, st.Current); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return Status{}, err
	}
	st.Revision = rev
	return st, nil
}

// heads returns the base branch's head and the selected branch's head (the
// base again when no work branch is selected).
func heads(store domainvcs.Reader, b Binding) (CommitInfo, CommitInfo, error) {
	baseHash, err := store.Branch(b.BaseBranch)
	if err != nil {
		return CommitInfo{}, CommitInfo{}, fmt.Errorf("base branch: %w", repositoryError(err))
	}
	base, err := store.Commit(baseHash)
	if err != nil {
		return CommitInfo{}, CommitInfo{}, err
	}
	if b.SelectedBranch() == b.BaseBranch {
		return base, base, nil
	}
	workHash, err := store.Branch(b.SelectedBranch())
	if err != nil {
		return CommitInfo{}, CommitInfo{}, fmt.Errorf("work branch: %w", repositoryError(err))
	}
	work, err := store.Commit(workHash)
	if err != nil {
		return CommitInfo{}, CommitInfo{}, err
	}
	return base, work, nil
}

// subtreeOrEmpty lists the subtree at prefix of commit hash, empty when the
// commit holds nothing there.
func subtreeOrEmpty(store domainvcs.Reader, hash, prefix string) ([]domainvcs.TreeEntry, error) {
	entries, err := store.ListTree(hash, prefix)
	if errors.Is(err, domainvcs.ErrPathNotFound) {
		return nil, nil
	}
	return entries, err
}

// ListBranches lists scenario id's local branches with the binding's base
// and selected work branch.
func (s *Service) ListBranches(ctx context.Context, id string) (BranchList, error) {
	var list BranchList
	_, err := s.readStore(ctx, id, func(binding Binding, store domainvcs.Store) error {
		refs, err := store.Branches()
		if err != nil {
			return err
		}
		list = BranchList{Branches: refs, BaseBranch: binding.BaseBranch, WorkBranch: binding.WorkBranch}
		return nil
	})
	return list, err
}

// History lists up to limit commits of scenario id's branch, newest first,
// bounded by the configured page size; an empty branch means the selected
// one.
func (s *Service) History(ctx context.Context, id, branch string, limit int) ([]CommitInfo, error) {
	pageSize := s.cfg.VCS.HistoryPageSize
	if limit <= 0 || limit > pageSize {
		limit = pageSize
	}
	var log []CommitInfo
	_, err := s.readStore(ctx, id, func(binding Binding, store domainvcs.Store) error {
		if branch == "" {
			branch = binding.SelectedBranch()
		}
		if err := s.validateBranch(branch); err != nil {
			return err
		}
		head, err := store.Branch(branch)
		if err != nil {
			return repositoryError(err)
		}
		log, err = store.Log(head, limit)
		return err
	})
	return log, err
}

// readBinding reads scenario id's binding. Without one the error is
// ErrNotLinked, and the binding still names the scenario's instance. The
// caller holds the scenario lock.
func (s *Service) readBinding(ctx context.Context, id string) (Binding, error) {
	instance, err := s.repo().EnsureInstance(ctx, id)
	if err != nil {
		return Binding{}, err
	}
	binding, err := s.repo().ReadBinding(ctx, id, instance)
	binding.Instance = instance
	return binding, err
}

// bound reads scenario id's binding and opens its storage. The caller holds
// the scenario lock and closes the store.
func (s *Service) bound(ctx context.Context, id string) (Binding, domainvcs.Store, error) {
	binding, err := s.readBinding(ctx, id)
	if err != nil {
		return Binding{}, nil, err
	}
	store, err := s.openStore(ctx, id)
	return binding, store, err
}

// readStore runs fn on scenario id's binding and storage, under the scenario
// lock, and returns the source revision it ran at.
func (s *Service) readStore(ctx context.Context, id string, fn func(Binding, domainvcs.Store) error) (string, error) {
	return s.sources.Read(ctx, id, func() error {
		binding, store, err := s.bound(ctx, id)
		if err != nil {
			return err
		}
		defer func() { _ = store.Close() }()
		return fn(binding, store)
	})
}

// uncommitted lists how scenario id's sources differ from commit head, reading
// the files' ids through cache when there is one. The caller holds the
// scenario lock.
func (s *Service) uncommitted(ctx context.Context, id string, store domainvcs.Reader, binding Binding, head string, cache *storage.BlobCache) ([]Change, error) {
	committed, err := subtreeOrEmpty(store, head, srcPrefix(binding))
	if err != nil {
		return nil, err
	}
	working, err := s.workingFiles(ctx, id, store, binding, head, cache)
	if err != nil {
		return nil, err
	}
	return domainvcs.Compare(working, committed), nil
}

// sameRemote reports whether two reads of a binding name the same scenario
// instance and the same repositories.
func sameRemote(a, b Binding) bool {
	return a.Instance == b.Instance && a.Remote == b.Remote
}
