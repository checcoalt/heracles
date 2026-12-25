package vcs

import (
	"context"
	"errors"
	"maps"
	"slices"

	"heracles/backend/domain/scenario/storage"
	domainvcs "heracles/backend/domain/vcs"
)

// RemovalBranch is a local branch as a removal summary shows it.
type RemovalBranch struct {
	Name string
	// Unpublished counts the branch's commits no remote-tracking reference
	// reaches: neither GitHub nor the repository it was linked to holds them.
	Unpublished int
}

// RemovalReport is what of a scenario exists nowhere else, which a delete, a
// replacement and an unlink leave in the trash alone.
type RemovalReport struct {
	Revision string
	// Linked is false for a scenario without Git storage.
	Linked      bool
	Uncommitted []Change
	Branches    []RemovalBranch
	// StorageDamaged reports a linked scenario whose binding or repository is
	// missing or cannot be read: nothing is known of its branches, and it can
	// only be unlinked or deleted.
	StorageDamaged bool
	// RemotePending reports a push or a pull request being sent now: the
	// removal is refused until it ends.
	RemotePending bool
}

// InspectRemoval reports what of scenario id exists nowhere else, uncommitted
// changes and unpublished commits per branch, and a pending remote operation.
func (s *Service) InspectRemoval(ctx context.Context, id string) (RemovalReport, error) {
	var r RemovalReport
	// Whatever src/ holds, since any scenario can be deleted
	rev, err := s.sources.ReadState(ctx, id, func(storage.SourceState) error {
		err := s.inspectLinked(ctx, id, &r)
		if errors.Is(err, ErrNotLinked) {
			return nil
		}
		if errors.Is(err, ErrRepositoryMissing) || errors.Is(err, ErrRecoveryNeeded) {
			r = RemovalReport{Linked: true, StorageDamaged: true, RemotePending: s.isPublishing(id)}
			return nil
		}
		return err
	})
	if err != nil {
		return RemovalReport{}, err
	}
	r.Revision = rev
	return r, nil
}

// inspectLinked fills r for scenario id, ErrNotLinked when it has no Git
// storage. The caller holds the scenario lock.
func (s *Service) inspectLinked(ctx context.Context, id string, r *RemovalReport) error {
	binding, store, err := s.bound(ctx, id)
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()
	r.Linked, r.RemotePending = true, s.isPublishing(id)
	head, err := store.Branch(binding.SelectedBranch())
	if err != nil {
		return err
	}
	if r.Uncommitted, err = s.uncommitted(ctx, id, store, binding, head); err != nil {
		return err
	}
	r.Branches, err = removalBranches(store)
	return err
}

// removalBranches lists the local branches with their unpublished commits.
func removalBranches(store domainvcs.Store) ([]RemovalBranch, error) {
	refs, err := store.Branches()
	if err != nil {
		return nil, err
	}
	remote, err := store.RemoteRefs()
	if err != nil {
		return nil, err
	}
	heads := make([]string, len(refs))
	for i, ref := range refs {
		heads[i] = ref.Hash
	}
	counts, err := store.Unpublished(heads, slices.Collect(maps.Values(remote)))
	if err != nil {
		return nil, err
	}
	out := make([]RemovalBranch, len(refs))
	for i, ref := range refs {
		out[i] = RemovalBranch{Name: ref.Name, Unpublished: counts[i]}
	}
	return out, nil
}

// GuardRemoval runs remove, which moves scenario id to the trash, unless the scenario
// is deployed (ErrDeployActive), is sending a push or a pull request
// (ErrRemoteOperationPending), or what its last run left on the host cannot be cleared
// first, then drops what the service keeps of it in memory. It reads nothing of the
// scenario, so a damaged one can be removed. The caller holds the scenario lock.
func (s *Service) GuardRemoval(ctx context.Context, id string, remove func() error) error {
	if err := s.checkNotRunning(id); err != nil {
		return err
	}
	if s.isPublishing(id) {
		return ErrRemoteOperationPending
	}
	if err := s.runtime.ClearLeftovers(ctx, id); err != nil {
		return err
	}
	if err := remove(); err != nil {
		return err
	}
	s.forget(id)
	return nil
}

// UnlinkScenario takes scenario id's Git storage away at expectedRevision and
// keeps its sources; the scenario as it was, still linked, is in the trash
// (storage.Unlink). It is allowed while the scenario is deployed, and when its
// storage does not open. Nothing on GitHub is touched.
func (s *Service) UnlinkScenario(ctx context.Context, id, expectedRevision string) error {
	return s.sources.HoldAt(ctx, id, expectedRevision, func() error {
		if s.isPublishing(id) {
			return ErrRemoteOperationPending
		}
		if err := s.repo().Unlink(ctx, id); err != nil {
			return err
		}
		s.forget(id)
		return nil
	})
}

// forget drops every in-memory record of scenario id: its blob cache,
// preparation, history and cached remote comparisons.
func (s *Service) forget(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.caches, id)
	delete(s.preparations, id)
	delete(s.histories, id)
	for key := range s.relations {
		if key.id == id {
			delete(s.relations, key)
		}
	}
}
