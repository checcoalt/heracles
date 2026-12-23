package management

import (
	"context"
	"fmt"
	"io"

	"heracles/backend/domain/scenario/storage"
	"heracles/backend/logging"
	"heracles/backend/orchestration/sources"
	"heracles/backend/schema"
)

// Export packages scenario id's source into an archive streamed from a
// snapshot taken under the scenario's lock; closing the reader removes it.
// The archive carries no secret unless includeSecrets asks for the values
// the scenario stores.
func (o *Library) Export(ctx context.Context, id string, includeSecrets bool) (io.ReadCloser, error) {
	var snap *storage.Snapshot
	if _, err := o.sources.Snapshot(ctx, id, func(s *storage.Snapshot) error {
		snap = s
		return nil
	}); err != nil {
		return nil, err
	}
	return o.repo().ExportSnapshot(ctx, snap, includeSecrets)
}

// importArchive unpacks src as the new scenario id: the commit step of a
// scenario-import upload, under id's lock so a concurrent Create is caught.
func (o *Library) importArchive(ctx context.Context, id string, src io.Reader) error {
	_, err := o.sources.Create(ctx, id, func() error {
		return o.repo().Import(ctx, id, src, o.cfg.Management.ImportMaxBytes, o.cfg.VCS.SubtreeMaxFiles)
	})
	return err
}

// CreateScenario makes a new scenario, empty or, with template set, a copy
// of that tutorial template, and returns its first revision.
func (o *Library) CreateScenario(ctx context.Context, id, name, description, icon, template string) (string, error) {
	var from string
	if template != "" {
		var err error
		if from, err = o.tutorials.TemplateDir(template); err != nil {
			return "", err
		}
	}
	return o.sources.Create(ctx, id, func() error {
		return o.repo().Create(ctx, id, name, description, icon, from)
	})
}

// DuplicateScenario copies scenario sourceID's sources at expectedRevision
// as the new scenario id, named name, and returns the copy's first
// revision. It reads a snapshot, as Export does, so the source may be
// running; the copy is sealed (no stored secret), unlinked and has no
// runtime state. The source's lock is released before id's is taken, so two
// duplicates can never wait on each other.
func (o *Library) DuplicateScenario(ctx context.Context, sourceID, expectedRevision, id, name string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	// Refuse a doomed copy before snapshotting the source.
	if err := o.repo().CheckImportTarget(ctx, id); err != nil {
		return "", err
	}
	var snap *storage.Snapshot
	if _, err := o.sources.SnapshotAt(ctx, sourceID, expectedRevision, func(s *storage.Snapshot) error {
		snap = s
		return nil
	}); err != nil {
		return "", err
	}
	rev, err := o.sources.Create(ctx, id, func() error {
		return o.repo().Duplicate(ctx, snap, id, name)
	})
	if rmErr := snap.Remove(ctx); rmErr != nil {
		logging.FromContext(ctx, o.logger).Warn("cannot remove the snapshot a duplicate read", "scenario_id", sourceID, "error", rmErr)
	}
	return rev, err
}

// GetTopology reads scenario id's topology with the revision it belongs to.
func (o *Library) GetTopology(ctx context.Context, id string) (schema.Topology, string, error) {
	var sc *schema.Scenario
	rev, err := o.sources.Read(ctx, id, func() error {
		var err error
		sc, err = o.repo().Load(ctx, id)
		return err
	})
	if err != nil {
		return schema.Topology{}, "", err
	}
	return sc.Topology(), rev, nil
}

// PutTopology validates and writes scenario id's topology at
// expectedRevision and returns the new revision. Every secret,
// protocol binding credentials included, is stored out of its source.
func (o *Library) PutTopology(ctx context.Context, id, expectedRevision string, topology schema.Topology) (string, error) {
	return o.sources.Mutate(ctx, id, expectedRevision, sources.Descriptor(), func() error {
		return o.repo().SaveTopology(ctx, id, topology)
	})
}

// Delete moves scenario id to the trash at expectedRevision. Under the
// scenario's lock it refuses a registered scenario, then asks the guard.
// Nothing on GitHub is touched.
func (o *Library) Delete(ctx context.Context, id, expectedRevision, removalToken, editingSession string) error {
	return o.sources.Remove(ctx, id, expectedRevision, func() error {
		if o.running.IsRunning(id) {
			return fmt.Errorf("scenario %q: %w", id, ErrScenarioRunning)
		}
		if err := o.guard.GuardRemoval(ctx, id, removalToken, editingSession); err != nil {
			return err
		}
		_, err := o.repo().Delete(ctx, id)
		return err
	})
}

// ListTrash lists the deleted scenarios, newest first.
func (o *Library) ListTrash(ctx context.Context) ([]TrashedScenario, error) {
	return o.repo().ListTrash(ctx)
}

// RestoreFromTrash brings deleted scenario name back as id, whole: sources,
// secrets, history and runs. It returns the scenario's revision.
func (o *Library) RestoreFromTrash(ctx context.Context, name, id string) (string, error) {
	return o.sources.Create(ctx, id, func() error {
		return o.repo().RestoreTrashed(ctx, name, id)
	})
}

// PurgeFromTrash removes deleted scenario name for good.
func (o *Library) PurgeFromTrash(ctx context.Context, name string) error {
	return o.repo().PurgeTrashed(ctx, name)
}

// WatchScenario sends emit scenario id's source revisions: the current one,
// then one per change made through the backend, coalesced while emit runs.
// It returns sources.ErrScenarioRemoved once the scenario is deleted, ctx's
// error once ctx ends, and emit's error as it is.
func (o *Library) WatchScenario(ctx context.Context, id string, emit func(sources.Change) error) error {
	w, change, err := o.sources.Watch(ctx, id)
	if err != nil {
		return err
	}
	defer w.Close()
	for {
		if err := emit(change); err != nil {
			return err
		}
		if change, err = w.Next(ctx); err != nil {
			return err
		}
	}
}

// UpdateMetadata writes scenario id's description and icon at
// expectedRevision and returns the new revision.
func (o *Library) UpdateMetadata(ctx context.Context, id, expectedRevision, description, icon string) (string, error) {
	return o.sources.Mutate(ctx, id, expectedRevision, sources.Descriptor(), func() error {
		return o.repo().SaveMetadata(ctx, id, description, icon)
	})
}
