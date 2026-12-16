package vcs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"heracles/backend/domain/scenario/storage"
	domainvcs "heracles/backend/domain/vcs"
	"heracles/backend/logging"
	"heracles/backend/orchestration/sources"
)

// preparation is the in-memory record of a prepared commit, whose manifest
// lives under .heracles/git/preparations/. Service.mu guards summary, ready,
// attempted and committed; the slot is reserved before the build, so the
// configured maximum holds under concurrent requests.
type preparation struct {
	// mu serializes Commit with its own retries, so a second call for the
	// same preparation returns the first's outcome instead of a second
	// commit.
	mu      sync.Mutex
	summary Preparation
	// ready is set once the preparation is built and can be committed.
	ready bool
	// attempted is the commit the latest attempt wrote, noted before the
	// branch moves, so a retry recognizes exactly its own commit.
	attempted string
	// committed is the recorded commit, set the moment the branch moved.
	committed *CommitResult
}

// manifest is the on-disk content record of a preparation: exactly the
// files the commit records, by path, mode, and content id.
type manifest struct {
	Format int                  `json:"format"`
	Files  []domainvcs.FileSpec `json:"files"`
}

// manifestFormat is the preparation manifest format.
const manifestFormat = 1

// PrepareCommit stages a commit of scenario id's sources on the selected
// branch: it materializes the shared node types, writes every file's bytes as
// blobs, builds the tree, and renders the bounded diff against the head. The
// returned id is valid for vcs.preparation_ttl. The commit records no clear
// secret unless includeSecrets asks for the values the scenario stores. It
// requires expectedRevision and expectedBinding; a running deploy is allowed.
func (s *Service) PrepareCommit(ctx context.Context, id, expectedRevision, expectedBinding string, includeSecrets bool) (Preparation, error) {
	ctx, cancel := s.withTimeout(ctx)
	defer cancel()
	repo := s.repo()
	p, err := s.reserveSlot(ctx, id)
	if err != nil {
		return Preparation{}, err
	}
	prepID := p.summary.ID
	built := false
	defer func() {
		if !built {
			s.release(ctx, id, prepID)
		}
	}()
	pending, err := repo.PendingTypeIDs(ctx, id)
	if err != nil {
		return Preparation{}, err
	}
	prep := Preparation{ID: prepID, ScenarioID: id}
	var files []domainvcs.FileSpec
	rev, err := s.sources.Mutate(ctx, id, expectedRevision, sources.Materialized(pending...), func() error {
		var err error
		files, err = s.buildPreparation(ctx, id, expectedBinding, pending, includeSecrets, &prep)
		return err
	})
	if err != nil {
		return Preparation{}, err
	}
	// The publication point: a call out of time stops here, its blobs left
	// unreferenced.
	if err := ctx.Err(); err != nil {
		return Preparation{}, err
	}
	prep.Revision = rev
	prep.ExpiresAt = s.now().Add(s.cfg.VCS.PreparationTTL)
	data, err := json.Marshal(manifest{Format: manifestFormat, Files: files})
	if err != nil {
		return Preparation{}, fmt.Errorf("encode preparation: %w", err)
	}
	if err := repo.WritePreparation(ctx, id, prep.ID, data); err != nil {
		return Preparation{}, err
	}
	s.mu.Lock()
	p.summary, p.ready = prep, true
	s.mu.Unlock()
	built = true
	return prep, nil
}

// buildPreparation materializes the shared node types, writes the working
// files as blobs, the descriptor and node types as published (sealed, or
// with their secrets when includeSecrets), builds the commit tree and its
// diff into prep, and returns the working files the preparation stands for.
// The caller holds the scenario lock.
func (s *Service) buildPreparation(ctx context.Context, id, expectedBinding string, pending []string, includeSecrets bool, prep *Preparation) ([]domainvcs.FileSpec, error) {
	repo := s.repo()
	binding, store, err := s.bound(ctx, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = store.Close() }()
	if err := checkBinding(binding, expectedBinding); err != nil {
		return nil, err
	}
	if err := s.checkPendingTypes(ctx, id, pending); err != nil {
		return nil, err
	}
	materialized, err := repo.MaterializeTypes(ctx, id)
	if err != nil {
		return nil, err
	}
	// Read the versioned sources against the selected head.
	branch := binding.SelectedBranch()
	parent, err := store.Branch(branch)
	if err != nil {
		return nil, repositoryError(err)
	}
	working, err := s.workingFiles(ctx, id, store, binding, parent, nil)
	if err != nil {
		return nil, err
	}
	if err := checkScenarioTree(working, s.subtreeLimits()); err != nil {
		return nil, err
	}
	// Write the blobs and the tree with the scenario subtree replaced.
	parentTree, err := store.TreeOf(parent)
	if err != nil {
		return nil, err
	}
	files, err := s.writeBlobs(ctx, repo, store, id, working)
	if err != nil {
		return nil, err
	}
	published, err := repo.PublishedFiles(ctx, id, includeSecrets)
	if err != nil {
		return nil, err
	}
	recorded, err := publishedSpecs(store, files, published)
	if err != nil {
		return nil, err
	}
	tree, err := store.ReplaceSubtree(parentTree, srcPrefix(binding), recorded)
	if err != nil {
		return nil, err
	}
	if tree == parentTree {
		return nil, ErrNothingToCommit
	}
	diff, err := store.DiffTrees(ctx, parentTree, tree, srcPrefix(binding), s.diffOptions())
	if err != nil {
		return nil, err
	}
	prep.Binding, prep.Branch, prep.ParentCommit, prep.Tree = binding, branch, parent, tree
	prep.Changes, prep.Patch, prep.Truncated, prep.Materialized = diff.Changes, diff.Patch, diff.Truncated, materialized
	return files, nil
}

// writeBlobs streams every working file into the private storage, checking
// each file is still the one that was listed and hashes to the listed id,
// and returns the specs of the tree to build. It stops with ctx's error
// before the next file once ctx is done.
func (s *Service) writeBlobs(ctx context.Context, repo *storage.Repository, store domainvcs.Store, id string, working []domainvcs.WorkingFile) ([]domainvcs.FileSpec, error) {
	logging.Trace(ctx, s.logger, "write blobs", "scenario_id", id, "files", len(working))
	specs := make([]domainvcs.FileSpec, 0, len(working))
	for _, w := range working {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		f, stamp, err := repo.OpenWorkingFile(ctx, id, w.Path)
		if err != nil {
			return nil, err
		}
		hash, err := store.WriteBlob(f, stamp.Size)
		if err == nil {
			err = storage.UnchangedFile(ctx, f, stamp)
		}
		_ = f.Close()
		if err != nil {
			return nil, fmt.Errorf("%s: %w", w.Path, err)
		}
		if hash != w.Hash {
			return nil, fmt.Errorf("%s: %w", w.Path, storage.ErrSourceUnstable)
		}
		specs = append(specs, domainvcs.FileSpec{Path: w.Path, Mode: w.Mode, Hash: hash})
	}
	return specs, nil
}

// publishedSpecs returns files with each file in published recorded as
// those bytes, written as a blob, instead of the working copy's.
func publishedSpecs(store domainvcs.Store, files []domainvcs.FileSpec, published map[string][]byte) ([]domainvcs.FileSpec, error) {
	out := slices.Clone(files)
	for i, f := range out {
		data, ok := published[f.Path]
		if !ok {
			continue
		}
		hash, err := store.WriteBlob(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", f.Path, err)
		}
		out[i].Hash = hash
	}
	return out, nil
}

// reserveSlot drops scenario id's expired preparations and takes a slot for
// a new one, refused at the configured maximum of live ones. The slot is
// counted under the same lock as the others, so concurrent requests cannot
// exceed the maximum; the caller fills it once built, or releases it.
func (s *Service) reserveSlot(ctx context.Context, id string) (*preparation, error) {
	prepID, err := randomID()
	if err != nil {
		return nil, err
	}
	p, expired, err := s.takeSlot(id, prepID)
	// Expired manifests are removed outside the lock.
	for _, e := range expired {
		s.removePreparation(ctx, e.scenarioID, e.prepID)
	}
	return p, err
}

// preparationRef names one preparation's manifest.
type preparationRef struct {
	scenarioID, prepID string
}

// takeSlot forgets the expired preparations, returning their names, and
// records a new one with id prepID unless scenario id is at the configured
// maximum.
func (s *Service) takeSlot(id, prepID string) (*preparation, []preparationRef, error) {
	now := s.now()
	v := s.cfg.VCS
	s.mu.Lock()
	defer s.mu.Unlock()
	var expired []preparationRef
	live := 0
	for key, p := range s.preparations {
		if !now.Before(p.summary.ExpiresAt) {
			delete(s.preparations, key)
			expired = append(expired, preparationRef{scenarioID: p.summary.ScenarioID, prepID: key})
			continue
		}
		if p.summary.ScenarioID == id && p.committed == nil {
			live++
		}
	}
	if live >= v.PreparationMax {
		return nil, expired, fmt.Errorf("scenario %q: %w", id, ErrTooManyPreparations)
	}
	p := &preparation{summary: Preparation{ID: prepID, ScenarioID: id, ExpiresAt: now.Add(v.PreparationTTL)}}
	s.preparations[prepID] = p
	return p, expired, nil
}

// release drops a preparation that was not built, or that no precondition
// can ever make committable again.
func (s *Service) release(ctx context.Context, id, prepID string) {
	s.mu.Lock()
	delete(s.preparations, prepID)
	s.mu.Unlock()
	s.removePreparation(ctx, id, prepID)
}

// lookup returns a live, built preparation of scenario id.
func (s *Service) lookup(id, prepID string) (*preparation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.preparations[prepID]
	if !ok || !p.ready || p.summary.ScenarioID != id || !s.now().Before(p.summary.ExpiresAt) {
		return nil, fmt.Errorf("preparation %q: %w", prepID, ErrPreparationExpired)
	}
	return p, nil
}

// recorded returns the commit p recorded, if any.
func (s *Service) recorded(p *preparation) (CommitResult, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p.committed == nil {
		return CommitResult{}, false
	}
	return *p.committed, true
}

// record notes that p's commit is on the branch.
func (s *Service) record(p *preparation, result CommitResult) {
	s.mu.Lock()
	p.committed = &result
	s.mu.Unlock()
}

// noteAttempt records the commit an attempt is about to publish for p.
func (s *Service) noteAttempt(p *preparation, hash string) {
	s.mu.Lock()
	p.attempted = hash
	s.mu.Unlock()
}

// attempted returns the commit p's latest attempt set out to publish.
func (s *Service) attempted(p *preparation) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return p.attempted
}

// Commit records preparation prepID as a commit on its branch with message
// and author (or the configured one) and advances the branch. Revision,
// binding, branch head and the sources' bytes must still match the
// preparation. A retry after a lost outcome returns the commit the earlier
// attempt published instead of writing a second one.
func (s *Service) Commit(ctx context.Context, id, prepID, message string, author Author) (CommitResult, error) {
	message = strings.TrimSpace(message)
	v := s.cfg.VCS
	switch {
	case message == "":
		return CommitResult{}, ErrMessageRequired
	case len(message) > v.CommitMessageMaxBytes:
		return CommitResult{}, fmt.Errorf("a commit message of %d bytes is over vcs.commit_message_max_bytes (%d): %w", len(message), v.CommitMessageMaxBytes, ErrLimitExceeded)
	}
	resolved, err := domainvcs.ResolveAuthor(author, Author{Name: v.AuthorName, Email: v.AuthorEmail})
	if err != nil {
		return CommitResult{}, err
	}
	ctx, cancel := s.withTimeout(ctx)
	defer cancel()
	p, err := s.lookup(id, prepID)
	if err != nil {
		return CommitResult{}, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if done, ok := s.recorded(p); ok {
		return done, nil
	}
	prep := p.summary
	var (
		result   CommitResult
		recorded bool
	)
	sig := domainvcs.Signature{Name: resolved.Name, Email: resolved.Email}
	_, err = s.sources.ReadAt(ctx, id, prep.Revision, func() error {
		var err error
		result, recorded, err = s.commitPrepared(ctx, id, p, sig, message)
		return err
	})
	if recorded {
		// The branch moved: that is the outcome, whatever the coordinated
		// read reported afterwards.
		s.removePreparation(ctx, id, prepID)
		return result, nil
	}
	if errors.Is(err, sources.ErrStaleRevision) {
		// The sources moved since the preparation; an earlier attempt whose
		// outcome was lost may still have published its commit.
		if done, ok := s.reconcile(ctx, id, p, prep); ok {
			logging.FromContext(ctx, s.logger).Debug("commit found from an earlier attempt", "scenario_id", id, "preparation", prepID, "commit", done.Commit.Hash)
			s.removePreparation(ctx, id, prepID)
			return done, nil
		}
	}
	// A precondition that no longer holds never holds again: drop the
	// preparation so the client prepares anew.
	if errors.Is(err, sources.ErrStaleRevision) || errors.Is(err, ErrBindingChanged) || errors.Is(err, ErrHeadChanged) || errors.Is(err, ErrPreparationStale) {
		logging.FromContext(ctx, s.logger).Debug("commit preparation dropped", "scenario_id", id, "preparation", prepID, "reason", err)
		s.release(ctx, id, prepID)
	}
	return CommitResult{}, err
}

// commitPrepared writes p's commit and moves its branch, reporting whether
// the branch holds p's commit; a commit an earlier attempt published is
// returned as is. The caller holds the scenario lock and p.mu.
func (s *Service) commitPrepared(ctx context.Context, id string, p *preparation, sig domainvcs.Signature, message string) (CommitResult, bool, error) {
	prep := p.summary
	binding, store, err := s.bound(ctx, id)
	if err != nil {
		return CommitResult{}, false, err
	}
	defer func() { _ = store.Close() }()
	head, err := store.Branch(prep.Branch)
	if err != nil {
		return CommitResult{}, false, repositoryError(err)
	}
	info, own, err := s.published(store, p, head)
	if err != nil {
		return CommitResult{}, false, err
	}
	if own {
		result := CommitResult{Commit: info, Binding: binding}
		s.record(p, result)
		return result, true, nil
	}
	if binding.State != prep.Binding.State || binding.SelectedBranch() != prep.Branch {
		return CommitResult{}, false, ErrBindingChanged
	}
	if head != prep.ParentCommit {
		return CommitResult{}, false, ErrHeadChanged
	}
	m, err := readManifest(ctx, s.repo(), id, prep.ID)
	if err != nil {
		return CommitResult{}, false, err
	}
	working, err := s.workingFiles(ctx, id, store, binding, head, nil)
	if err != nil {
		return CommitResult{}, false, err
	}
	if !sameFiles(working, m.Files) {
		return CommitResult{}, false, ErrPreparationStale
	}
	sig.When = s.now()
	hash, err := store.WriteCommit(prep.Tree, []string{prep.ParentCommit}, sig, message)
	if err != nil {
		return CommitResult{}, false, err
	}
	if info, err = store.Commit(hash); err != nil {
		return CommitResult{}, false, err
	}
	// The publication point: nothing so far moved the branch, so a
	// call that ran out of time stops here with nothing recorded.
	if err := ctx.Err(); err != nil {
		return CommitResult{}, false, err
	}
	s.noteAttempt(p, hash)
	if err := store.UpdateBranch(prep.Branch, prep.ParentCommit, hash); err != nil {
		if errors.Is(err, domainvcs.ErrRefChanged) {
			return CommitResult{}, false, ErrHeadChanged
		}
		return CommitResult{}, false, err
	}
	result := CommitResult{Commit: info, Binding: binding}
	s.record(p, result)
	return result, true, nil
}

// published reports, with its description, the commit p's latest attempt
// set out to publish when the branch whose head is head holds it: at the
// head, or further back when others committed on top of it since. An
// attempt whose commit is not in that history was not published, however
// its object may linger unreferenced in the store.
func (s *Service) published(store domainvcs.Reader, p *preparation, head string) (CommitInfo, bool, error) {
	attempted := s.attempted(p)
	if attempted == "" {
		return CommitInfo{}, false, nil
	}
	holds, err := store.Contains(head, attempted)
	if err != nil || !holds {
		return CommitInfo{}, false, err
	}
	info, err := store.Commit(attempted)
	if err != nil {
		return CommitInfo{}, false, err
	}
	return info, true, nil
}

// reconcile reads the branch without a revision precondition and reports
// prep's commit when the branch holds the commit its latest attempt set out
// to publish.
func (s *Service) reconcile(ctx context.Context, id string, p *preparation, prep Preparation) (CommitResult, bool) {
	if s.attempted(p) == "" {
		return CommitResult{}, false
	}
	var (
		result CommitResult
		own    bool
	)
	_, err := s.sources.Read(ctx, id, func() error {
		binding, store, err := s.bound(ctx, id)
		if err != nil {
			return err
		}
		defer func() { _ = store.Close() }()
		head, err := store.Branch(prep.Branch)
		if err != nil {
			return repositoryError(err)
		}
		info, published, err := s.published(store, p, head)
		if err != nil || !published {
			return err
		}
		result, own = CommitResult{Commit: info, Binding: binding}, true
		return nil
	})
	if err != nil || !own {
		return CommitResult{}, false
	}
	s.record(p, result)
	return result, true
}

// readManifest loads preparation prepID's content manifest. It is read
// only when the commit is about to be recorded: a retry that finds its
// commit already on the branch needs none.
func readManifest(ctx context.Context, repo *storage.Repository, id, prepID string) (manifest, error) {
	data, err := repo.ReadPreparation(ctx, id, prepID)
	if errors.Is(err, storage.ErrPreparationNotFound) {
		return manifest{}, fmt.Errorf("preparation %q: %w", prepID, ErrPreparationExpired)
	}
	if err != nil {
		return manifest{}, err
	}
	var m manifest
	if err := json.Unmarshal(data, &m); err != nil || m.Format != manifestFormat {
		return manifest{}, fmt.Errorf("preparation %q: malformed manifest: %w", prepID, ErrPreparationExpired)
	}
	return m, nil
}

// sameFiles reports whether the working listing matches the prepared specs
// exactly: same paths, modes, and content ids.
func sameFiles(working []domainvcs.WorkingFile, files []domainvcs.FileSpec) bool {
	if len(working) != len(files) {
		return false
	}
	byPath := make(map[string]domainvcs.FileSpec, len(files))
	for _, f := range files {
		byPath[f.Path] = f
	}
	for _, w := range working {
		f, ok := byPath[w.Path]
		if !ok || f.Mode != w.Mode || f.Hash != w.Hash {
			return false
		}
	}
	return true
}

// removePreparation deletes a preparation's manifest; a failure only leaves
// a file the TTL makes inert, so it is logged, not returned.
func (s *Service) removePreparation(ctx context.Context, id, prepID string) {
	if err := s.repo().RemovePreparation(ctx, id, prepID); err != nil {
		logging.FromContext(ctx, s.logger).Warn("could not remove a commit preparation", "scenario_id", id, "preparation", prepID, "error", err)
	}
}
