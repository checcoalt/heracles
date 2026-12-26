package vcs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"heracles/backend/domain/scenario/storage"
	domainvcs "heracles/backend/domain/vcs"
	"heracles/backend/logging"
)

// Preparation is a commit ready for confirmation: what it changes on Branch,
// each change with its patch.
type Preparation struct {
	ID      string
	Branch  string
	Changes []Change
}

// preparation is a scenario's prepared commit, held in memory only.
type preparation struct {
	id string
	// binding is the state of the binding it was prepared under.
	binding string
	branch  string
	// parent is the branch's head.
	parent string
	// recorded is what was reviewed: the commit records exactly it.
	recorded recorded
	expires  time.Time
	// committed is the recorded commit, set once the branch moved; the
	// scenario lock guards it.
	committed *CommitInfo
}

// preparationTTL is how long a commit preparation stays valid without being
// committed.
const preparationTTL = 15 * time.Minute

// PrepareCommit stages a commit of scenario id's sources on the selected
// branch: it writes the changed files, and renders the changes. The descriptor
// is written by Commit, so a review given up leaves no secret it showed.
// It replaces the scenario's previous preparation and is valid for
// preparationTTL. The commit records no clear secret unless
// includeSecrets asks for the values the scenario stores. It requires
// expectedRevision and expectedBinding; a running deploy is allowed.
func (s *Service) PrepareCommit(ctx context.Context, id, expectedRevision, expectedBinding string, includeSecrets bool) (Preparation, error) {
	ctx, cancel := s.withTimeout(ctx)
	defer cancel()
	prepID, err := randomID()
	if err != nil {
		return Preparation{}, err
	}
	p := &preparation{id: prepID, binding: expectedBinding, expires: s.now().Add(preparationTTL)}
	var changes []Change
	if _, err := s.sources.ReadAt(ctx, id, expectedRevision, func() error {
		changes, err = s.stageCommit(ctx, id, includeSecrets, p)
		return err
	}); err != nil {
		return Preparation{}, err
	}
	// Rendered from what was read, so without the scenario lock.
	if err := s.renderPatches(ctx, id, changes, p.recorded.descriptor); err != nil {
		return Preparation{}, err
	}
	s.mu.Lock()
	s.preparations[id] = p
	s.mu.Unlock()
	return Preparation{ID: p.id, Branch: p.branch, Changes: changes}, nil
}

// stageCommit writes the files the selected head lacks, completes p and returns
// the changes. The caller holds the scenario lock.
func (s *Service) stageCommit(ctx context.Context, id string, includeSecrets bool, p *preparation) ([]Change, error) {
	binding, store, err := s.bound(ctx, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = store.Close() }()
	if err := checkBinding(binding, p.binding); err != nil {
		return nil, err
	}
	p.branch = binding.SelectedBranch()
	if p.parent, err = store.Branch(p.branch); err != nil {
		return nil, err
	}
	form := asSealed
	if includeSecrets {
		form = asRevealed
	}
	if p.recorded, err = s.recordedFiles(ctx, id, store, binding, p.parent, form); err != nil {
		return nil, err
	}
	if err := checkScenarioTree(p.recorded.files, s.subtreeLimits()); err != nil {
		return nil, err
	}
	changes := domainvcs.Compare(p.recorded.files, p.recorded.committed)
	if len(changes) == 0 {
		return nil, ErrNothingToCommit
	}
	return changes, s.writeBlobs(ctx, store, id, p.recorded)
}

// writeBlobs streams the recorded files the private storage lacks into it, a
// descriptor of other bytes than the file's apart, checking each is still the
// one that was listed. It stops with ctx's error before the next file once ctx
// is done.
func (s *Service) writeBlobs(ctx context.Context, store domainvcs.Store, id string, rec recorded) error {
	logging.Trace(ctx, s.logger, "write blobs", "scenario_id", id, "files", len(rec.files))
	for _, w := range rec.files {
		if err := ctx.Err(); err != nil {
			return err
		}
		if w.Path == storage.DescriptorFile && rec.descriptor != nil {
			continue
		}
		if stored, err := store.HasObject(w.Hash); err != nil {
			return err
		} else if stored {
			continue
		}
		f, stamp, err := s.repo().OpenWorkingFile(ctx, id, w.Path)
		if err != nil {
			return err
		}
		hash, err := store.WriteBlob(f, stamp.Size)
		if err == nil {
			err = storage.UnchangedFile(ctx, f, stamp)
		}
		_ = f.Close()
		if err != nil {
			return fmt.Errorf("%s: %w", w.Path, err)
		}
		if hash != w.Hash {
			return fmt.Errorf("%s: %w", w.Path, storage.ErrSourceUnstable)
		}
	}
	return nil
}

// renderPatches fills the patch of each of changes from the private storage and
// descriptor, the recorded descriptor's bytes unless nil, within the time and
// the size a whole diff may take: what does not fit has no patch, and the next
// one may.
func (s *Service) renderPatches(ctx context.Context, id string, changes []Change, descriptor []byte) error {
	store, err := s.openStore(ctx, id)
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()
	limits := s.patchLimits()
	deadline := time.Now().Add(limits.Timeout)
	for i, c := range changes {
		if err := ctx.Err(); err != nil {
			return err
		}
		from, err := readText(store, c.FromHash, c.FromSize, limits)
		if err != nil {
			return err
		}
		to := descriptor
		if c.Path != storage.DescriptorFile || descriptor == nil {
			if to, err = readText(store, c.ToHash, c.ToSize, limits); err != nil {
				return err
			}
		}
		limits.Timeout = time.Until(deadline)
		if changes[i], err = domainvcs.FilePatch(c, from, to, limits); err != nil {
			return err
		}
		limits.MaxPatchBytes -= int64(len(changes[i].Patch))
	}
	return nil
}

// readText reads blob hash of the given size; nil for the side a path is absent
// from, and for one too large to get a patch.
func readText(store domainvcs.Store, hash string, size int64, limits domainvcs.PatchLimits) ([]byte, error) {
	if hash == "" || size > limits.MaxFileBytes {
		return nil, nil
	}
	return readBlob(store, hash)
}

// maxCommitMessageBytes bounds a commit message.
const maxCommitMessageBytes = 64 << 10

// Commit records preparation prepID as a commit on its branch with message and
// the configured author, and advances the branch, which must be as it was
// prepared. It records what was reviewed: a later edit of the sources is an
// uncommitted change. A retry after a commit that went through returns that
// commit instead of writing a second one.
func (s *Service) Commit(ctx context.Context, id, prepID, message string) (CommitInfo, error) {
	message = strings.TrimSpace(message)
	switch {
	case message == "":
		return CommitInfo{}, ErrMessageRequired
	case len(message) > maxCommitMessageBytes:
		return CommitInfo{}, fmt.Errorf("a commit message of %d bytes is over the limit of %d: %w", len(message), maxCommitMessageBytes, ErrLimitExceeded)
	}
	name, email := s.runtime.CommitAuthor()
	if name == "" || email == "" {
		return CommitInfo{}, ErrAuthorRequired
	}
	ctx, cancel := s.withTimeout(ctx)
	defer cancel()
	var info CommitInfo
	err := s.sources.Hold(ctx, id, func() error {
		s.mu.Lock()
		p := s.preparations[id]
		s.mu.Unlock()
		if p == nil || p.id != prepID || !s.now().Before(p.expires) {
			return fmt.Errorf("preparation %q: %w", prepID, ErrPreparationExpired)
		}
		if p.committed == nil {
			if err := s.commitPrepared(ctx, id, p, domainvcs.Signature{Name: name, Email: email, When: s.now()}, message); err != nil {
				return err
			}
		}
		info = *p.committed
		return nil
	})
	return info, err
}

// commitPrepared writes p's descriptor, tree and commit, moves its branch and
// records it on p. The caller holds the scenario lock.
func (s *Service) commitPrepared(ctx context.Context, id string, p *preparation, sig domainvcs.Signature, message string) error {
	binding, store, err := s.bound(ctx, id)
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()
	if err := checkBinding(binding, p.binding); err != nil {
		return err
	}
	if data := p.recorded.descriptor; data != nil {
		if _, err := store.WriteBlob(bytes.NewReader(data), int64(len(data))); err != nil {
			return fmt.Errorf("%s: %w", storage.DescriptorFile, err)
		}
	}
	tree, err := store.TreeOf(p.parent)
	if err != nil {
		return err
	}
	if tree, err = store.ReplaceSubtree(tree, domainvcs.SrcPrefix(binding.Path), p.recorded.files); err != nil {
		return err
	}
	hash, err := store.WriteCommit(tree, []string{p.parent}, sig, message)
	if err != nil {
		return err
	}
	info, err := store.Commit(hash)
	if err != nil {
		return err
	}
	// The publication point: nothing so far moved the branch, so a
	// call that ran out of time stops here with nothing recorded.
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := store.UpdateBranch(p.branch, p.parent, hash); err != nil {
		if errors.Is(err, domainvcs.ErrRefChanged) {
			return ErrHeadChanged
		}
		return err
	}
	p.committed = &info
	return nil
}
