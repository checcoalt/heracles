package management

import (
	"context"
	"io"
	"strings"

	"heracles/backend/domain/scenario/storage"
	"heracles/backend/orchestration/sources"
)

// The paths below are relative to a scenario's src/, as scenario.yaml writes
// them, and name an entry of src/files/ ("files/plc/pid.py").

// GetScenarioFile reads the text of scenario id's file at path, one that
// PutScenarioFile could store back, with the revision it belongs to.
func (o *Library) GetScenarioFile(ctx context.Context, id, path string) (string, string, error) {
	var content string
	rev, err := o.sources.Read(ctx, id, func() error {
		var err error
		content, err = o.repo().ReadFile(ctx, id, path, o.cfg.Management.MaxFileBytes)
		return err
	})
	if err != nil {
		return "", "", err
	}
	return content, rev, nil
}

// PutScenarioFile writes scenario id's file at path at expectedRevision,
// creating missing parents and replacing a file there, and returns the new
// revision.
func (o *Library) PutScenarioFile(ctx context.Context, id, expectedRevision, path string, content []byte) (string, error) {
	return o.sources.Mutate(ctx, id, expectedRevision, sources.Paths(path), func() error {
		return o.repo().WriteFile(ctx, id, path, content, o.cfg.Management.MaxFileBytes)
	})
}

// ListScenarioFiles returns what scenario id's src/files/ holds with the
// revision the listing belongs to.
func (o *Library) ListScenarioFiles(ctx context.Context, id string) (FileListing, string, error) {
	listing := FileListing{MaxFileBytes: o.cfg.Management.MaxFileBytes}
	rev, err := o.sources.ReadState(ctx, id, func(st storage.SourceState) error {
		if err := st.Check(); err != nil {
			return err
		}
		for _, e := range st.Entries {
			if strings.HasPrefix(e.Path, storage.FilesDir+"/") {
				listing.Entries = append(listing.Entries, e)
			}
		}
		return nil
	})
	if err != nil {
		return FileListing{}, "", err
	}
	return listing, rev, nil
}

// DownloadScenarioFile opens scenario id's file at path under the lock. The
// stream read after it is whole: a write replaces the file by rename, and a
// change made in place by another program fails the stream at its end.
func (o *Library) DownloadScenarioFile(ctx context.Context, id, path string) (io.ReadCloser, error) {
	var rc io.ReadCloser
	err := o.sources.Access(ctx, id, func() error {
		var err error
		rc, err = o.repo().DownloadFile(ctx, id, path)
		return err
	})
	return rc, err
}

// DeleteScenarioFile removes scenario id's file or empty directory at path at
// expectedRevision and returns the new revision.
func (o *Library) DeleteScenarioFile(ctx context.Context, id, expectedRevision, path string) (string, error) {
	return o.sources.Mutate(ctx, id, expectedRevision, sources.Paths(path), func() error {
		return o.repo().DeleteFile(ctx, id, path)
	})
}

// MakeScenarioDirectory creates one empty directory of scenario id at path, and
// its missing parents, at expectedRevision and returns the new revision. A path
// that exists is refused.
func (o *Library) MakeScenarioDirectory(ctx context.Context, id, expectedRevision, path string) (string, error) {
	return o.sources.Mutate(ctx, id, expectedRevision, sources.Paths(path), func() error {
		return o.repo().MakeDirectory(ctx, id, path)
	})
}

// RenameScenarioFile moves scenario id's file or directory from oldPath to
// newPath at expectedRevision, with every field of its topology that names it,
// and returns the new revision.
func (o *Library) RenameScenarioFile(ctx context.Context, id, expectedRevision, oldPath, newPath string) (string, error) {
	return o.sources.Mutate(ctx, id, expectedRevision, sources.Paths(oldPath, newPath, storage.DescriptorFile, storage.TypesDir), func() error {
		return o.repo().RenameFile(ctx, id, oldPath, newPath)
	})
}
