package vcs

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"

	"heracles/backend/domain/scenario/storage"
	domainvcs "heracles/backend/domain/vcs"
)

// descriptorForm says how a commit records the descriptor's secrets.
type descriptorForm int

const (
	// asCommitted keeps the form the branch holds, while it is the same
	// descriptor with the same secrets, else seals it: what is left to commit.
	asCommitted descriptorForm = iota
	// asSealed keeps every secret out.
	asSealed
	// asRevealed has every stored secret in clear.
	asRevealed
)

// recorded is a scenario as a commit records it, beside what the branch holds.
type recorded struct {
	// files are the versioned files, by path relative to src/.
	files []domainvcs.WorkingFile
	// descriptor is the descriptor's bytes; nil when they are the file's.
	descriptor []byte
	// committed are the files of the branch's head.
	committed []domainvcs.TreeEntry
}

// recordedFiles lists scenario id's versioned files as a commit on head records
// them, the descriptor in the given form. The caller holds the scenario lock.
func (s *Service) recordedFiles(ctx context.Context, id string, store domainvcs.Store, binding Binding, head string, form descriptorForm) (recorded, error) {
	committed, err := store.ListTree(head, domainvcs.SrcPrefix(binding.Path))
	if err != nil && !errors.Is(err, domainvcs.ErrPathNotFound) {
		return recorded{}, err
	}
	include, err := s.ignoreFilter(ctx, id, store, binding, head, committed)
	if err != nil {
		return recorded{}, err
	}
	files, err := s.repo().ListWorkingFilesIncluding(ctx, id, s.cache(id), include)
	if err != nil {
		return recorded{}, err
	}
	rec := recorded{files: files, committed: committed}
	isDescriptor := func(e domainvcs.TreeEntry) bool { return e.Path == storage.DescriptorFile }
	i := slices.IndexFunc(files, isDescriptor)
	if i < 0 {
		return rec, nil
	}
	// The descriptor's bytes, then its entry
	switch j := slices.IndexFunc(committed, isDescriptor); {
	case form != asCommitted:
		var published map[string][]byte
		published, err = s.repo().PublishedFiles(id, form == asRevealed)
		rec.descriptor = published[storage.DescriptorFile]
	case j < 0:
		rec.descriptor, err = s.repo().RecordedDescriptor(id, nil)
	case committed[j].Hash != files[i].Hash:
		var theirs []byte
		if theirs, err = readBlob(store, committed[j].Hash); err == nil {
			rec.descriptor, err = s.repo().RecordedDescriptor(id, theirs)
		}
	}
	if err != nil || rec.descriptor == nil {
		return rec, err
	}
	files[i].Size = int64(len(rec.descriptor))
	files[i].Hash, err = domainvcs.HashBlob(bytes.NewReader(rec.descriptor), files[i].Size)
	return rec, err
}

// readBlob reads the whole blob hash.
func readBlob(store domainvcs.Store, hash string) ([]byte, error) {
	r, _, err := store.OpenBlob(hash)
	if err != nil {
		return nil, err
	}
	defer func() { _ = r.Close() }()
	return io.ReadAll(r)
}

// uncommitted lists how scenario id's sources differ from commit head. The
// caller holds the scenario lock.
func (s *Service) uncommitted(ctx context.Context, id string, store domainvcs.Store, binding Binding, head string) ([]Change, error) {
	rec, err := s.recordedFiles(ctx, id, store, binding, head, asCommitted)
	return domainvcs.Compare(rec.files, rec.committed), err
}

// DiffFile reports how the source file at path (relative to src/) differs from
// the selected branch's head, with its patch: the file as a commit would record
// it against the committed one; nil when it is as committed. It writes nothing,
// not even an object.
func (s *Service) DiffFile(ctx context.Context, id, path string) (*Change, error) {
	var (
		change   *Change
		from, to []byte
		limits   = s.patchLimits()
	)
	_, err := s.sources.Read(ctx, id, func() error {
		binding, store, err := s.bound(ctx, id)
		if err != nil {
			return err
		}
		defer func() { _ = store.Close() }()
		head, err := store.Branch(binding.SelectedBranch())
		if err != nil {
			return err
		}
		rec, err := s.recordedFiles(ctx, id, store, binding, head, asCommitted)
		if err != nil {
			return err
		}
		changes := domainvcs.Compare(rec.files, rec.committed)
		i := slices.IndexFunc(changes, func(c Change) bool { return c.Path == path })
		if i < 0 {
			return nil
		}
		change = &changes[i]
		if from, err = readText(store, change.FromHash, change.FromSize, limits); err != nil {
			return err
		}
		if path == storage.DescriptorFile && rec.descriptor != nil {
			to = rec.descriptor
			return nil
		}
		to, err = s.readWorkingText(ctx, id, change, limits)
		return err
	})
	if err != nil || change == nil {
		return nil, err
	}
	// Rendered without the scenario lock.
	filled, err := domainvcs.FilePatch(*change, from, to, limits)
	return &filled, err
}

// readWorkingText reads the working side of change, a file of scenario id; nil
// when the file is gone, or too large or of a kind that gets no patch.
func (s *Service) readWorkingText(ctx context.Context, id string, change *Change, limits domainvcs.PatchLimits) ([]byte, error) {
	if change.ToHash == "" || change.ToSize > limits.MaxFileBytes {
		return nil, nil
	}
	f, _, err := s.repo().OpenWorkingFile(ctx, id, change.Path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return io.ReadAll(io.LimitReader(f, change.ToSize))
}
