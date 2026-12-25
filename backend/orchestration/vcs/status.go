package vcs

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	domainvcs "heracles/backend/domain/vcs"
)

// cachedHistory is a history as read from head, with the remote-tracking
// references that said what is published.
type cachedHistory struct {
	head    string
	refs    map[string]string
	commits []CommitInfo
	more    bool
}

// Status reports scenario id's version-control state at the returned
// revision: the binding, the base and selected heads, the changes of the
// sources against the selected head, the branches, the selected one's history
// and the last known remote state (no network). An unlinked scenario reports
// Linked false.
func (s *Service) Status(ctx context.Context, id string) (Status, error) {
	var st Status
	rev, err := s.sources.Read(ctx, id, func() error {
		binding, store, err := s.bound(ctx, id)
		if errors.Is(err, ErrNotLinked) {
			return nil
		}
		if err != nil {
			return err
		}
		defer func() { _ = store.Close() }()
		st.Linked, st.Binding = true, binding
		if st.Base, err = headOf(store, binding.BaseBranch); err != nil {
			return err
		}
		if st.Current, err = headOf(store, binding.SelectedBranch()); err != nil {
			return err
		}
		if st.Changes, err = s.uncommitted(ctx, id, store, binding, st.Current.Hash); err != nil {
			return err
		}
		if err := s.readHistory(id, store, &st); err != nil {
			return err
		}
		if binding.Remote.IsSet() {
			if st.Remote, err = s.remoteStatus(ctx, id, binding, store, st.Current.Hash); err != nil {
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

// headOf describes branch's last commit.
func headOf(store domainvcs.Store, branch string) (CommitInfo, error) {
	hash, err := store.Branch(branch)
	if err != nil {
		return CommitInfo{}, err
	}
	return store.Commit(hash)
}

// readHistory fills st's branches, and its history from the last read while no
// reference moved: a status read after every save must not walk the history.
// The caller holds the scenario lock.
func (s *Service) readHistory(id string, store domainvcs.Store, st *Status) error {
	refs, err := store.RemoteRefs()
	if err != nil {
		return err
	}
	branches, err := store.Branches()
	if err != nil {
		return err
	}
	for _, ref := range branches {
		_, seen := refs[domainvcs.RemoteRefName(ref.Name)]
		st.Branches = append(st.Branches, Branch{Name: ref.Name, OnGitHub: seen && st.Binding.Remote.IsSet()})
	}
	s.mu.Lock()
	h, ok := s.histories[id]
	s.mu.Unlock()
	if !ok || h.head != st.Current.Hash || !maps.Equal(h.refs, refs) {
		h = cachedHistory{head: st.Current.Hash, refs: refs}
		if h.commits, h.more, err = store.Log(h.head, slices.Collect(maps.Values(refs)), s.cfg.VCS.HistoryPageSize); err != nil {
			return err
		}
		s.mu.Lock()
		s.histories[id] = h
		s.mu.Unlock()
	}
	st.History, st.HistoryMore = h.commits, h.more
	return nil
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

// bound reads scenario id's binding and opens its storage, ErrRecoveryNeeded
// when the commit of the selected branch cannot be read. The caller holds the
// scenario lock and closes the store.
func (s *Service) bound(ctx context.Context, id string) (Binding, domainvcs.Store, error) {
	binding, err := s.readBinding(ctx, id)
	if err != nil {
		return Binding{}, nil, err
	}
	store, err := s.openStore(ctx, id)
	if err != nil {
		return Binding{}, nil, err
	}
	head, err := store.Branch(binding.SelectedBranch())
	if err == nil {
		_, err = store.TreeOf(head)
	}
	if err != nil {
		return Binding{}, nil, errors.Join(fmt.Errorf("scenario %q: %w: %w", id, ErrRecoveryNeeded, err), store.Close())
	}
	return binding, store, nil
}

// withStore runs fn on scenario id's binding and storage, under the scenario
// lock.
func (s *Service) withStore(ctx context.Context, id string, fn func(Binding, domainvcs.Store) error) error {
	return s.sources.Hold(ctx, id, func() error {
		binding, store, err := s.bound(ctx, id)
		if err != nil {
			return err
		}
		defer func() { _ = store.Close() }()
		return fn(binding, store)
	})
}

// withRemote is withStore for a scenario linked to GitHub (ErrNotRemote).
func (s *Service) withRemote(ctx context.Context, id string, fn func(Binding, domainvcs.Store) error) error {
	return s.withStore(ctx, id, func(b Binding, store domainvcs.Store) error {
		if err := requireRemote(id, b); err != nil {
			return err
		}
		return fn(b, store)
	})
}

// requireRemote refuses scenario id when b links it to no GitHub repository.
func requireRemote(id string, b Binding) error {
	if !b.Remote.IsSet() {
		return fmt.Errorf("scenario %q: %w", id, ErrNotRemote)
	}
	return nil
}

// sameRemote reports whether two reads of a binding name the same scenario
// instance and the same repository.
func sameRemote(a, b Binding) bool {
	return a.Instance == b.Instance && a.Remote == b.Remote
}
