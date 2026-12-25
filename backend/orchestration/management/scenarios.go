package management

import (
	"context"
	"io"

	"heracles/backend/domain/scenario/storage"
	"heracles/backend/domain/vcs"
	"heracles/backend/orchestration/sources"
	"heracles/backend/schema"
)

// Export packages scenario id's source into an archive streamed from a
// snapshot taken under the scenario's lock; closing the reader removes it.
// The archive carries no secret unless includeSecrets asks for the values
// the scenario stores.
func (o *Library) Export(ctx context.Context, id string, includeSecrets bool) (io.ReadCloser, error) {
	var archive io.ReadCloser
	_, err := o.sources.Snapshot(ctx, id, func(s *storage.Snapshot) error {
		var err error
		archive, err = o.repo().ExportSnapshot(ctx, s, includeSecrets)
		return err
	})
	return archive, err
}

// importArchive unpacks src as the new scenario id, the commit step of its
// upload, within the limits of a scenario's source ([vcs] subtree_max_*). It
// returns the names of the archive's entries it left out.
func (o *Library) importArchive(ctx context.Context, id string, src io.Reader) ([]string, error) {
	v := o.cfg.VCS
	limits := vcs.SubtreeLimits{MaxFiles: v.SubtreeMaxFiles, MaxFileBytes: v.SubtreeMaxFileBytes, MaxTotalBytes: v.SubtreeMaxBytes, MaxPathBytes: v.SubtreeMaxPathBytes}
	var ignored []string
	err := o.sources.Create(ctx, id, func() error {
		var err error
		ignored, err = o.repo().Import(ctx, id, src, limits)
		return err
	})
	return ignored, err
}

// CreateScenario makes a new scenario: an empty one with the given description
// and icon or, with template set, a copy of that tutorial template, which keeps
// the template's.
func (o *Library) CreateScenario(ctx context.Context, id, name, description, icon, template string) error {
	var from string
	if template != "" {
		var err error
		if from, err = o.tutorials.TemplateDir(template); err != nil {
			return err
		}
	}
	return o.sources.Create(ctx, id, func() error {
		return o.repo().Create(ctx, id, name, description, icon, from)
	})
}

// DuplicateScenario copies scenario sourceID, as it is now, as the new scenario
// id, named name (storage.Repository.Duplicate). It reads a snapshot, as Export
// does, so the source may be running. The source's lock is released before id's
// is taken, so two duplicates can never wait on each other.
func (o *Library) DuplicateScenario(ctx context.Context, sourceID, id, name string) error {
	// Refuse a doomed copy before snapshotting the source.
	if err := o.repo().CheckFree(ctx, id); err != nil {
		return err
	}
	var snap *storage.Snapshot
	if _, err := o.sources.Snapshot(ctx, sourceID, func(s *storage.Snapshot) error {
		snap = s
		return nil
	}); err != nil {
		return err
	}
	defer snap.Remove(context.WithoutCancel(ctx))
	return o.sources.Create(ctx, id, func() error {
		return o.repo().Duplicate(ctx, snap, id, name)
	})
}

// GetScenario reads scenario id, its secrets included, with the revision it
// belongs to.
func (o *Library) GetScenario(ctx context.Context, id string) (*schema.Scenario, string, error) {
	var sc *schema.Scenario
	rev, err := o.sources.Read(ctx, id, func() error {
		var err error
		sc, err = o.repo().Load(ctx, id)
		return err
	})
	if err != nil {
		return nil, "", err
	}
	return sc, rev, nil
}

// PutTopology validates and writes scenario id's topology at
// expectedRevision and returns the new revision. Every secret,
// protocol binding credentials included, is stored out of its source.
func (o *Library) PutTopology(ctx context.Context, id, expectedRevision string, topology schema.Topology) (string, error) {
	return o.sources.Mutate(ctx, id, expectedRevision, sources.Descriptor(), func() error {
		return o.repo().SaveTopology(ctx, id, topology)
	})
}

// Delete moves scenario id to the trash at expectedRevision, unless the guard
// refuses it. Nothing on GitHub is touched.
func (o *Library) Delete(ctx context.Context, id, expectedRevision string) error {
	return o.sources.Remove(ctx, id, expectedRevision, func() error {
		return o.guard.GuardRemoval(ctx, id, func() error {
			_, err := o.repo().Delete(ctx, id)
			return err
		})
	})
}

// ListTrash lists the deleted scenarios, newest first.
func (o *Library) ListTrash(ctx context.Context) ([]TrashedScenario, error) {
	return o.repo().ListTrash(ctx)
}

// RestoreFromTrash brings deleted scenario name back as id, whole: sources,
// secrets, history and runs.
func (o *Library) RestoreFromTrash(ctx context.Context, name, id string) error {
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
func (o *Library) WatchScenario(ctx context.Context, id string, emit func(revision string) error) error {
	w, err := o.sources.Watch(ctx, id)
	if err != nil {
		return err
	}
	defer w.Close()
	for {
		revision, err := w.Next(ctx)
		if err != nil {
			return err
		}
		if err := emit(revision); err != nil {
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
