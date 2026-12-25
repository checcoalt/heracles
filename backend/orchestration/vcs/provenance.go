package vcs

import (
	"context"
	"errors"

	"heracles/backend/domain/scenario/storage"
	domainvcs "heracles/backend/domain/vcs"
)

// SnapshotProvenance identifies the sources snap holds: the Git tree of its
// src/ and, for a linked scenario, the selected head and whether the
// versioned sources equal it. The caller holds the lock snap was taken
// under.
func (s *Service) SnapshotProvenance(ctx context.Context, id string, snap *storage.Snapshot) (domainvcs.Provenance, error) {
	files, err := snap.WorkingFiles(ctx)
	if err != nil {
		return domainvcs.Provenance{}, err
	}
	tree, err := domainvcs.HashTree(files)
	if err != nil {
		return domainvcs.Provenance{}, err
	}
	p := domainvcs.Provenance{Tree: tree}
	// Only a missing binding means unlinked: a binding whose storage cannot
	// be opened is an error, as for Status
	binding, store, err := s.bound(ctx, id)
	if errors.Is(err, ErrNotLinked) {
		return p, nil
	}
	if err != nil {
		return domainvcs.Provenance{}, err
	}
	defer func() { _ = store.Close() }()
	head, err := store.Branch(binding.SelectedBranch())
	if err != nil {
		return domainvcs.Provenance{}, err
	}
	changes, err := s.uncommitted(ctx, id, store, binding, head)
	if err != nil {
		return domainvcs.Provenance{}, err
	}
	p.Commit = head
	p.Clean = len(changes) == 0
	return p, nil
}
