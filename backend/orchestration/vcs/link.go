package vcs

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"heracles/backend/domain/scenario/storage"
	domainvcs "heracles/backend/domain/vcs"
	"heracles/backend/orchestration/sources"
)

// InspectRepository describes the local repository at path, or with an empty
// path only the configured roots and the repositories directly under them.
// Nothing outside the roots is opened.
func (s *Service) InspectRepository(ctx context.Context, path string) (RepositoryInfo, error) {
	if err := ctx.Err(); err != nil {
		return RepositoryInfo{}, err
	}
	roots, err := s.resolvedRoots()
	if err != nil {
		return RepositoryInfo{}, err
	}
	info := RepositoryInfo{Roots: roots, Repositories: s.repositoriesUnder(ctx, roots)}
	if strings.TrimSpace(path) == "" {
		return info, nil
	}
	resolved, err := s.resolveRepositoryPath(path)
	if err != nil {
		return RepositoryInfo{}, repositoryError(err)
	}
	src, err := s.opener.Inspect(ctx, resolved)
	if err != nil {
		return RepositoryInfo{}, repositoryError(err)
	}
	info.Path, info.Bare, info.Head, info.Branches = resolved, src.Bare, src.Head, src.Branches
	return info, nil
}

// ListRepositoryScenarios lists the scenario paths committed on branch of
// the local repository at path: "." for src/scenario.yaml at the top level,
// and every <dir> holding <dir>/src/scenario.yaml.
func (s *Service) ListRepositoryScenarios(ctx context.Context, path, branch string) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := s.validateBranch(branch); err != nil {
		return nil, err
	}
	resolved, err := s.resolveRepositoryPath(path)
	if err != nil {
		return nil, repositoryError(err)
	}
	src, err := s.opener.OpenSource(ctx, resolved)
	if err != nil {
		return nil, repositoryError(err)
	}
	defer func() { _ = src.Close() }()
	head, err := src.Branch(branch)
	if err != nil {
		return nil, repositoryError(err)
	}
	entries, err := src.ListTree(head, "")
	if err != nil {
		return nil, repositoryError(err)
	}
	return domainvcs.ScenarioPaths(entries), nil
}

// scenarioSubtree lists and validates the scenario subtree at prefix (the
// bound path's src/) of commit head: it must exist, hold a descriptor, and
// pass the portability check within the configured limits.
func (s *Service) scenarioSubtree(store domainvcs.Reader, head, prefix string) ([]domainvcs.TreeEntry, error) {
	entries, err := store.ListTree(head, prefix)
	if errors.Is(err, domainvcs.ErrPathNotFound) {
		return nil, fmt.Errorf("commit %s: %w", head, ErrScenarioNotInTarget)
	}
	if err != nil {
		return nil, repositoryError(err)
	}
	if err := checkScenarioTree(entries, s.subtreeLimits()); err != nil {
		return nil, err
	}
	return entries, nil
}

// checkScenarioTree validates a subtree listing as a scenario's src/: it
// must carry the descriptor and pass the portability check.
func checkScenarioTree(entries []domainvcs.TreeEntry, limits domainvcs.SubtreeLimits) error {
	if err := domainvcs.CheckPortability(entries, limits); err != nil {
		return err
	}
	for _, e := range entries {
		if e.Path == "scenario.yaml" {
			return nil
		}
	}
	return fmt.Errorf("the subtree has no scenario.yaml: %w", ErrScenarioNotInTarget)
}

// ImportScenario creates scenario ScenarioID from Branch of a local
// repository: the branch's history is replicated into new private storage and
// the subtree at ScenarioPath, at the replicated head, becomes src/. With
// Replacement it replaces the existing scenario (see importScenario). The
// source repository is only read.
func (s *Service) ImportScenario(ctx context.Context, req ImportRequest) (LinkResult, error) {
	if err := ctx.Err(); err != nil {
		return LinkResult{}, err
	}
	ctx, cancel := s.withTimeout(ctx)
	defer cancel()
	return s.importScenario(ctx, req.ScenarioID, req.ScenarioPath, req.Branch, req.Replacement, s.localHistory(req.RepositoryPath, req.Branch))
}

// historyDir is the part of an import or link staging a history is built in.
type historyDir interface {
	// RepositoryDir is where the private storage is created.
	RepositoryDir() string
	// PackPath is where a packfile is downloaded.
	PackPath() string
}

// history is a new private storage holding one branch's history.
type history struct {
	store domainvcs.Store
	// head is the branch's head.
	head string
	// origin holds the binding fields that say where the history came from.
	origin Binding
}

// historySource builds a history in a staging, outside any lock.
type historySource func(ctx context.Context, dir historyDir) (history, error)

// localHistory replicates branch of the local repository at path.
func (s *Service) localHistory(path, branch string) historySource {
	return func(ctx context.Context, dir historyDir) (history, error) {
		resolved, err := s.resolveRepositoryPath(path)
		if err != nil {
			return history{}, repositoryError(err)
		}
		v := s.cfg.VCS
		head, err := s.opener.Replicate(ctx, resolved, dir.RepositoryDir(), branch, domainvcs.ReplicationLimits{MaxObjects: v.ImportMaxObjects, MaxBytes: v.ImportMaxBytes})
		if err != nil {
			return history{}, repositoryError(err)
		}
		store, err := s.opener.Open(ctx, dir.RepositoryDir())
		return history{store: store, head: head, origin: Binding{SourceRepository: resolved}}, err
	}
}

// firstRemoteState is the remote state of a scenario just bound: verified now
// when its history came from GitHub, nothing otherwise.
func (s *Service) firstRemoteState(b Binding) storage.RemoteState {
	if !b.Remote.IsSet() {
		return storage.RemoteState{}
	}
	now := s.now()
	return storage.RemoteState{VerifiedAt: now, AttemptedAt: now}
}

// importScenario creates or replaces scenario id from branch: source builds the
// private storage in a staging outside any lock, the subtree at path is
// checked and staged into src/, and the staging is published under the
// scenario lock. A replacement rechecks revision, deploy and removal token
// and moves the previous instance to the trash first. Nothing is left behind
// on failure.
func (s *Service) importScenario(ctx context.Context, id, path, branch string, replacement *ImportReplacement, source historySource) (LinkResult, error) {
	if err := s.validateBranch(branch); err != nil {
		return LinkResult{}, err
	}
	if err := domainvcs.ValidateScenarioPath(path); err != nil {
		return LinkResult{}, err
	}
	if replacement != nil {
		if err := s.checkReplacement(ctx, id, replacement); err != nil {
			return LinkResult{}, err
		}
	}
	repo := s.repo()
	staging, err := repo.NewImportStaging(ctx, id, replacement != nil)
	if err != nil {
		return LinkResult{}, err
	}
	defer staging.Discard()
	from, err := source(ctx, staging)
	if err != nil {
		return LinkResult{}, err
	}
	entries, err := s.scenarioSubtree(from.store, from.head, domainvcs.SrcPrefix(path))
	if err == nil {
		err = storage.StageSubtree(ctx, staging.SrcDir(), entries, from.store.OpenBlob)
	}
	_ = from.store.Close()
	if err != nil {
		return LinkResult{}, err
	}
	// The publication point: a call that ran out of time, was cancelled, or
	// whose authorization ended stops here and the staging is discarded.
	if err := ctx.Err(); err != nil {
		return LinkResult{}, err
	}
	binding := from.origin
	binding.Path, binding.BaseBranch = path, branch
	var rev string
	if replacement == nil {
		rev, err = s.sources.Create(ctx, id, func() error {
			return staging.Publish(ctx, repo, id, binding, s.firstRemoteState(binding))
		})
	} else {
		rev, err = s.sources.Mutate(ctx, id, replacement.ExpectedRevision, sources.All(), func() error {
			return s.publishReplacement(ctx, id, replacement, staging, binding)
		})
	}
	if err != nil {
		return LinkResult{}, err
	}
	written, err := s.readBinding(ctx, id)
	if err != nil {
		return LinkResult{}, err
	}
	return LinkResult{Revision: rev, Binding: written}, nil
}

// checkReplacement refuses, before anything is downloaded, a replacement
// without a revision or a removal token, of a deployed scenario, or of a
// revision that is no longer current.
func (s *Service) checkReplacement(ctx context.Context, id string, replacement *ImportReplacement) error {
	switch {
	case replacement.ExpectedRevision == "":
		return sources.ErrRevisionRequired
	case replacement.RemovalToken == "":
		return ErrHistoryLossUnacknowledged
	}
	if err := s.checkNotRunning(id); err != nil {
		return err
	}
	_, err := s.sources.ReadAt(ctx, id, replacement.ExpectedRevision, func() error { return nil })
	return err
}

// publishReplacement replaces scenario id with the loaded staging: the
// existing instance passes GuardRemoval and moves to the trash. The caller
// holds the scenario lock.
func (s *Service) publishReplacement(ctx context.Context, id string, replacement *ImportReplacement, staging *storage.ImportStaging, binding Binding) error {
	if err := s.checkNotRunning(id); err != nil {
		return err
	}
	// Validate the candidate before the existing instance moves.
	repo := s.repo()
	if _, err := repo.LoadScenarioDir(ctx, staging.Dir(), id); err != nil {
		return err
	}
	if err := s.GuardRemoval(ctx, id, replacement.RemovalToken, replacement.EditingSession); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return staging.Publish(ctx, repo, id, binding, s.firstRemoteState(binding))
}

// LinkScenario links existing scenario id to Branch of a local repository at
// ScenarioPath (see link).
func (s *Service) LinkScenario(ctx context.Context, id, expectedRevision string, req LinkRequest) (LinkResult, error) {
	ctx, cancel := s.withTimeout(ctx)
	defer cancel()
	return s.link(ctx, id, expectedRevision, req.ScenarioPath, req.Branch, s.localHistory(req.RepositoryPath, req.Branch))
}

// link binds existing scenario id to path on branch, with source building the
// private storage in a staging outside the lock. A path the branch already
// holds must equal the local sources (ErrLinkAmbiguous otherwise). Under the
// lock it materializes the shared node types and publishes the staging. It
// requires expectedRevision and no deploy.
func (s *Service) link(ctx context.Context, id, expectedRevision, path, branch string, source historySource) (LinkResult, error) {
	if err := s.validateBranch(branch); err != nil {
		return LinkResult{}, err
	}
	if err := domainvcs.ValidateScenarioPath(path); err != nil {
		return LinkResult{}, err
	}
	repo := s.repo()
	if err := s.checkNotRunning(id); err != nil {
		return LinkResult{}, err
	}
	// The storage is built outside the scenario lock, in a staging that
	// recovery removes if this run stops here.
	staging, err := repo.NewLinkStaging(ctx, id)
	if err != nil {
		return LinkResult{}, err
	}
	defer staging.Discard()
	from, err := source(ctx, staging)
	if err != nil {
		return LinkResult{}, err
	}
	store, head := from.store, from.head
	defer func() { _ = store.Close() }()
	committed, err := store.ListTree(head, domainvcs.SrcPrefix(path))
	pathExists := true
	if errors.Is(err, domainvcs.ErrPathNotFound) {
		pathExists, err = false, nil
	}
	if err != nil {
		return LinkResult{}, repositoryError(err)
	}
	pending, err := repo.PendingTypeIDs(ctx, id)
	if err != nil {
		return LinkResult{}, err
	}
	result := LinkResult{}
	rev, err := s.sources.Mutate(ctx, id, expectedRevision, sources.Materialized(pending...), func() error {
		if err := s.checkNotRunning(id); err != nil {
			return err
		}
		instance, err := repo.EnsureInstance(ctx, id)
		if err != nil {
			return err
		}
		if pathExists {
			working, err := s.workingFiles(ctx, id, store, Binding{Path: path}, head, nil)
			if err != nil {
				return err
			}
			if changes := domainvcs.Compare(working, committed); len(changes) > 0 {
				return fmt.Errorf("%w: %s", ErrLinkAmbiguous, describeChanges(changes))
			}
		}
		// The publication point: the materialization and the binding are
		// what a link changes, so a call that ran out of time stops here.
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := s.checkPendingTypes(ctx, id, pending); err != nil {
			return err
		}
		materialized, err := repo.MaterializeTypes(ctx, id)
		if err != nil {
			return err
		}
		binding := from.origin
		binding.Instance, binding.Path, binding.BaseBranch = instance, path, branch
		written, err := staging.Publish(ctx, repo, id, binding, s.firstRemoteState(binding))
		if err != nil {
			return err
		}
		result.Binding, result.Materialized = written, materialized
		return nil
	})
	if err != nil {
		return LinkResult{}, err
	}
	result.Revision = rev
	return result, nil
}

// describeChanges names the first change and how many more, for an error
// message.
func describeChanges(changes []Change) string {
	first := changes[0].Kind.String() + " " + changes[0].Path
	if len(changes) == 1 {
		return first
	}
	return fmt.Sprintf("%s and %d more", first, len(changes)-1)
}
