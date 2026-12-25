package vcs

import (
	"context"
	"errors"

	"heracles/backend/domain/scenario/storage"
	domainvcs "heracles/backend/domain/vcs"
)

// SnapshotProvenance identifies the sources snap holds, those of scenario id at
// revision: the Git tree of its src/ and, for a linked scenario, the selected head
// and whether the versioned sources equal it. The files are hashed without the
// scenario's lock and compared with the head under it; sources changed since the
// revision fail that second step, with the tree already in what is returned.
func (s *Service) SnapshotProvenance(ctx context.Context, id, revision string, snap *storage.Snapshot) (domainvcs.Provenance, error) {
	files, err := snap.WorkingFiles(ctx, s.cache(id))
	if err != nil {
		return domainvcs.Provenance{}, err
	}
	tree, err := domainvcs.HashTree(files)
	if err != nil {
		return domainvcs.Provenance{}, err
	}
	p := domainvcs.Provenance{Tree: tree}
	_, err = s.sources.ReadAt(ctx, id, revision, func() error {
		binding, store, err := s.bound(ctx, id)
		// Only a missing binding means unlinked: a binding whose storage cannot
		// be opened is an error, as for Status
		if errors.Is(err, ErrNotLinked) {
			return nil
		}
		if err != nil {
			return err
		}
		defer func() { _ = store.Close() }()
		head, err := store.Branch(binding.SelectedBranch())
		if err != nil {
			return err
		}
		changes, err := s.uncommitted(ctx, id, store, binding, head)
		if err != nil {
			return err
		}
		p.Commit, p.Clean = head, len(changes) == 0
		return nil
	})
	return p, err
}
