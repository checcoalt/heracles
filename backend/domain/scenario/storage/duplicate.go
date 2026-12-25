package storage

import (
	"context"

	"heracles/backend/logging"
)

// Duplicate makes the new scenario id (assemble), named name, from snapshot s of
// another scenario: its source, description and icon included, and its stored
// secrets, under a fresh instance identity. It has no repository link, no
// history and no runtime state. The caller removes the snapshot.
func (r *Repository) Duplicate(ctx context.Context, s *Snapshot, id, name string) error {
	logging.Trace(ctx, nil, "duplicate scenario", "scenario_id", id, "source", s.id)
	return r.assemble(ctx, id, func(dir string) error {
		store, err := readSecretStore(s.root)
		if err != nil {
			return err
		}
		if err := writeSecretStore(dir, store); err != nil {
			return err
		}
		return copyRenamed(ctx, s.SrcDir(), dir, name, s.entries)
	})
}
