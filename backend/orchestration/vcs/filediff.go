package vcs

import (
	"bytes"
	"context"
	"fmt"
	"io"

	domainvcs "heracles/backend/domain/vcs"
)

// FileDiff is one source file's change against the selected branch's head,
// at Revision. Change is nil when the file is as committed.
type FileDiff struct {
	Revision string
	Change   *Change
}

// DiffFile reports how the source file at path (relative to src/) differs
// from the selected branch's head, with its unified diff when textual: the
// file as a commit would record it (sealed, for the descriptor and node
// types) against the committed blob. It writes nothing, not even an object.
func (s *Service) DiffFile(ctx context.Context, id, path string) (FileDiff, error) {
	var out FileDiff
	rev, err := s.sources.Read(ctx, id, func() error {
		binding, store, err := s.bound(ctx, id)
		if err != nil {
			return err
		}
		defer func() { _ = store.Close() }()
		head, err := store.Branch(binding.SelectedBranch())
		if err != nil {
			return repositoryError(err)
		}
		committed, err := subtreeOrEmpty(store, head, srcPrefix(binding))
		if err != nil {
			return err
		}
		working, err := s.workingFiles(ctx, id, store, binding, head, s.cache(id))
		if err != nil {
			return err
		}
		published, err := s.repo().PublishedFiles(ctx, id, false)
		if err != nil {
			return err
		}
		mine, content, err := s.recordedFile(ctx, id, working, published, path)
		if err != nil {
			return err
		}
		change := findChange(domainvcs.Compare(mine, only(committed, path)), path)
		if change == nil {
			return nil
		}
		before, err := s.committedContent(store, change)
		if err != nil {
			return err
		}
		filled, err := domainvcs.FilePatch(*change, before, content, s.diffOptions().MaxFileBytes)
		if err != nil {
			return err
		}
		out.Change = &filled
		return nil
	})
	if err != nil {
		return FileDiff{}, err
	}
	out.Revision = rev
	return out, nil
}

// recordedFile is path's working entry as a commit would record it (none when
// the file is gone), and its content when small enough for a text diff.
func (s *Service) recordedFile(ctx context.Context, id string, working []domainvcs.WorkingFile, published map[string][]byte, path string) ([]domainvcs.WorkingFile, []byte, error) {
	for _, w := range working {
		if w.Path != path {
			continue
		}
		if data, ok := published[path]; ok {
			hash, err := domainvcs.HashBlob(bytes.NewReader(data), int64(len(data)))
			if err != nil {
				return nil, nil, err
			}
			w.Hash, w.Size = hash, int64(len(data))
			return []domainvcs.WorkingFile{w}, data, nil
		}
		if w.Size > s.diffOptions().MaxFileBytes {
			return []domainvcs.WorkingFile{w}, nil, nil
		}
		f, _, err := s.repo().OpenWorkingFile(ctx, id, path)
		if err != nil {
			return nil, nil, err
		}
		defer func() { _ = f.Close() }()
		data, err := io.ReadAll(io.LimitReader(f, w.Size+1))
		if err != nil {
			return nil, nil, fmt.Errorf("read %s: %w", path, err)
		}
		return []domainvcs.WorkingFile{w}, data, nil
	}
	return nil, nil, nil
}

// committedContent reads the committed side of change when small enough
// for a text diff; nil when the file is new or too large.
func (s *Service) committedContent(store domainvcs.Reader, change *Change) ([]byte, error) {
	if change.FromHash == "" || change.FromSize > s.diffOptions().MaxFileBytes {
		return nil, nil
	}
	r, _, err := store.OpenBlob(change.FromHash)
	if err != nil {
		return nil, err
	}
	defer func() { _ = r.Close() }()
	return io.ReadAll(io.LimitReader(r, change.FromSize+1))
}

// only keeps the committed entry at path.
func only(entries []domainvcs.TreeEntry, path string) []domainvcs.TreeEntry {
	for _, e := range entries {
		if e.Path == path {
			return []domainvcs.TreeEntry{e}
		}
	}
	return nil
}

// findChange is the change at path, or nil.
func findChange(changes []Change, path string) *Change {
	for i := range changes {
		if changes[i].Path == path {
			return &changes[i]
		}
	}
	return nil
}
