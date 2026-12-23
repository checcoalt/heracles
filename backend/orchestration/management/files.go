package management

import (
	"context"
	"errors"
	"fmt"
	"io"

	"heracles/backend/domain/scenario/storage"
	"heracles/backend/orchestration/sources"
)

// GetScenarioFile reads scenario id's authored file at srcPath (relative to
// src/) with the revision its content belongs to.
func (o *Library) GetScenarioFile(ctx context.Context, id, srcPath string) (string, string, error) {
	var content string
	rev, err := o.sources.Read(ctx, id, func() error {
		var err error
		content, err = o.repo().ReadFile(ctx, id, srcPath)
		return err
	})
	if err != nil {
		return "", "", err
	}
	return content, rev, nil
}

// PutScenarioFile writes scenario id's authored file at srcPath (relative
// to src/) at expectedRevision and returns the new revision.
func (o *Library) PutScenarioFile(ctx context.Context, id, expectedRevision, srcPath, content string) (string, error) {
	return o.sources.Mutate(ctx, id, expectedRevision, sources.Paths(srcPath), func() error {
		return o.repo().WriteFile(ctx, id, srcPath, content, o.cfg.Management.MaxFileBytes)
	})
}

// ListScenarioFiles returns every entry under scenario id's src/files/ with
// the revision the listing belongs to.
func (o *Library) ListScenarioFiles(ctx context.Context, id string) ([]storage.FileEntry, string, error) {
	var entries []storage.FileEntry
	rev, err := o.sources.Read(ctx, id, func() error {
		var err error
		entries, err = o.repo().ListFiles(ctx, id)
		return err
	})
	if err != nil {
		return nil, "", err
	}
	return entries, rev, nil
}

// UploadScenarioFile writes src at filesPath (relative to src/files/),
// replacing a file there, at expectedRevision, and returns the new revision.
// src is already in memory, so no transfer happens under the lock.
func (o *Library) UploadScenarioFile(ctx context.Context, id, expectedRevision, filesPath string, src io.Reader) (string, error) {
	return o.sources.Mutate(ctx, id, expectedRevision, filesScope(filesPath), func() error {
		return o.repo().UploadFile(ctx, id, filesPath, src, o.cfg.Management.MaxFileBytes)
	})
}

// DownloadScenarioFile opens scenario id's file at filesPath under the lock
// and returns it with its revision; a later write replaces the file by
// rename, so the stream read after the lock stays consistent.
func (o *Library) DownloadScenarioFile(ctx context.Context, id, filesPath string) (io.ReadCloser, string, error) {
	var rc io.ReadCloser
	rev, err := o.sources.Read(ctx, id, func() error {
		var err error
		rc, err = o.repo().DownloadFile(ctx, id, filesPath)
		return err
	})
	if err != nil {
		if rc != nil {
			_ = rc.Close()
		}
		return nil, "", fileError(filesPath, "", err)
	}
	return rc, rev, nil
}

// DeleteScenarioFile removes one file or empty directory under scenario
// id's src/files/ at expectedRevision and returns the new revision.
func (o *Library) DeleteScenarioFile(ctx context.Context, id, expectedRevision, filesPath string) (string, error) {
	rev, err := o.sources.Mutate(ctx, id, expectedRevision, filesScope(filesPath), func() error {
		return o.repo().DeleteFile(ctx, id, filesPath)
	})
	return rev, fileError(filesPath, filesPath, err)
}

// MakeScenarioDirectory creates one empty directory under scenario id's
// src/files/ at expectedRevision and returns the new revision.
func (o *Library) MakeScenarioDirectory(ctx context.Context, id, expectedRevision, filesPath string) (string, error) {
	rev, err := o.sources.Mutate(ctx, id, expectedRevision, filesScope(filesPath), func() error {
		return o.repo().MakeDirectory(ctx, id, filesPath)
	})
	return rev, fileError(filesPath, filesPath, err)
}

// RenameScenarioFile moves one entry under scenario id's src/files/ from
// oldPath to newPath at expectedRevision and returns the new revision.
func (o *Library) RenameScenarioFile(ctx context.Context, id, expectedRevision, oldPath, newPath string) (string, error) {
	rev, err := o.sources.Mutate(ctx, id, expectedRevision, filesScope(oldPath, newPath), func() error {
		return o.repo().RenameFile(ctx, id, oldPath, newPath)
	})
	return rev, fileError(oldPath, newPath, err)
}

// fileError maps the storage file errors to this package's: a missing
// source names src, an occupied target names dst. Any other error, nil
// included, passes through.
func fileError(src, dst string, err error) error {
	switch {
	case errors.Is(err, storage.ErrFileNotFound):
		return fmt.Errorf("scenario file %q: %w", src, ErrScenarioFileNotFound)
	case errors.Is(err, storage.ErrDirNotEmpty):
		return fmt.Errorf("scenario directory %q: %w", src, ErrScenarioFileNotEmpty)
	case errors.Is(err, storage.ErrFileExists):
		return fmt.Errorf("scenario path %q: %w", dst, ErrScenarioFileExists)
	default:
		return err
	}
}

// filesScope scopes a mutation to paths given relative to src/files/.
func filesScope(filesPaths ...string) sources.Scope {
	rel := make([]string, len(filesPaths))
	for i, p := range filesPaths {
		rel[i] = storage.FilesDir + "/" + p
	}
	return sources.Paths(rel...)
}
