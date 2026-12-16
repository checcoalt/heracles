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
	tree, err := domainvcs.HashTree(domainvcs.ToFileSpecs(files))
	if err != nil {
		return domainvcs.Provenance{}, err
	}
	p := domainvcs.Provenance{Tree: tree}
	repo := s.repo()
	instance, err := repo.EnsureInstance(ctx, id)
	if err != nil {
		return domainvcs.Provenance{}, err
	}
	// Only a missing binding means unlinked: a binding whose storage cannot
	// be opened is an error, as for Status
	binding, err := repo.ReadBinding(ctx, id, instance)
	if errors.Is(err, ErrNotLinked) {
		return p, nil
	}
	if err != nil {
		return domainvcs.Provenance{}, err
	}
	store, err := s.openStore(ctx, id)
	if err != nil {
		return domainvcs.Provenance{}, err
	}
	defer func() { _ = store.Close() }()
	_, current, err := heads(store, binding)
	if err != nil {
		return domainvcs.Provenance{}, err
	}
	committed, err := subtreeOrEmpty(store, current.Hash, srcPrefix(binding))
	if err != nil {
		return domainvcs.Provenance{}, err
	}
	working, err := s.workingFiles(ctx, id, store, binding, current.Hash, nil)
	if err != nil {
		return domainvcs.Provenance{}, err
	}
	p.Commit = current.Hash
	p.Clean = len(domainvcs.Compare(working, committed)) == 0
	return p, nil
}
