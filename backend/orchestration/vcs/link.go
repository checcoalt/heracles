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
		return contentError(err)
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
	return s.importScenario(ctx, req.ScenarioID, req.ScenarioPath, req.Branch, req.Replacement, func(ctx context.Context, staging *storage.ImportStaging) (domainvcs.Store, string, Binding, storage.RemoteState, error) {
		resolved, err := s.resolveRepositoryPath(req.RepositoryPath)
		if err != nil {
			return nil, "", Binding{}, storage.RemoteState{}, repositoryError(err)
		}
		report, err := s.opener.Replicate(ctx, resolved, staging.RepositoryDir(), []string{req.Branch}, s.replicationLimits())
		if err != nil {
			return nil, "", Binding{}, storage.RemoteState{}, repositoryError(err)
		}
		store, err := s.opener.Open(ctx, staging.RepositoryDir())
		if err != nil {
			return nil, "", Binding{}, storage.RemoteState{}, err
		}
		return store, report.Branches[0].Hash, Binding{SourceRepository: resolved}, storage.RemoteState{}, nil
	}, func(err error) error { return err })
}

// importFill fills an import staging's private storage with a branch's
// history -- replicated from a local repository, or fetched from GitHub --
// and returns the open store, the branch's head, the binding fields that
// say where the history came from, and the remote state to record (empty
// for a local repository).
type importFill func(ctx context.Context, staging *storage.ImportStaging) (domainvcs.Store, string, Binding, storage.RemoteState, error)

// importScenario creates or replaces scenario id from branch: fill builds the
// private storage in a staging outside any lock, the subtree at path is
// checked and staged into src/, and the staging is published under the
// scenario lock. A replacement rechecks revision, deploy and removal token
// and archives the previous instance first. failure maps an ended context to
// the caller's error; nothing is left behind on failure.
func (s *Service) importScenario(ctx context.Context, id, path, branch string, replacement *ImportReplacement, fill importFill, failure func(error) error) (LinkResult, error) {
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
	store, head, origin, state, err := fill(ctx, staging)
	if err != nil {
		return LinkResult{}, err
	}
	entries, err := s.scenarioSubtree(store, head, domainvcs.SrcPrefix(path))
	if err == nil {
		err = storage.StageSubtree(ctx, staging.SrcDir(), entries, store.OpenBlob)
	}
	_ = store.Close()
	if err != nil {
		return LinkResult{}, contentError(err)
	}
	// The publication point: a call that ran out of time, was cancelled, or
	// whose authorization ended stops here and the staging is discarded.
	if err := ctx.Err(); err != nil {
		return LinkResult{}, failure(err)
	}
	binding := origin
	binding.Path, binding.BaseBranch = path, branch
	var rev, recovery string
	if replacement == nil {
		rev, err = s.sources.Create(ctx, id, func() error {
			return staging.Publish(ctx, repo, id, binding, state)
		})
	} else {
		rev, err = s.sources.Mutate(ctx, id, replacement.ExpectedRevision, sources.All(), func() error {
			var err error
			recovery, err = s.publishReplacement(ctx, id, replacement, staging, binding, state, failure)
			return err
		})
	}
	if err != nil {
		return LinkResult{}, failure(err)
	}
	instance, err := repo.EnsureInstance(ctx, id)
	if err != nil {
		return LinkResult{}, err
	}
	written, err := repo.ReadBinding(ctx, id, instance)
	if err != nil {
		return LinkResult{}, err
	}
	if replacement != nil {
		s.forget(id)
	}
	return LinkResult{Revision: rev, Binding: written, Recovery: recovery}, nil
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

// publishReplacement replaces scenario id with the loaded staging: it
// archives the existing instance through GuardRemoval and returns the
// archive's name. The caller holds the scenario lock.
func (s *Service) publishReplacement(ctx context.Context, id string, replacement *ImportReplacement, staging *storage.ImportStaging, binding Binding, state storage.RemoteState, failure func(error) error) (string, error) {
	if err := s.checkNotRunning(id); err != nil {
		return "", err
	}
	// Validate the candidate before archiving or exchanging the instance.
	repo := s.repo()
	if _, err := repo.LoadScenarioDir(ctx, staging.Dir(), id); err != nil {
		return "", err
	}
	recovery, err := s.GuardRemoval(ctx, id, replacement.ExpectedRevision, replacement.RemovalToken, replacement.EditingSession, storage.RecoveryForReplace)
	if err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", failure(err)
	}
	if err := staging.Publish(ctx, repo, id, binding, state); err != nil {
		return "", err
	}
	// Drop the previous storage's records before the lock admits another
	// commit request.
	s.forget(id)
	return recovery, nil
}

// replicationLimits are the configured bounds of a local replication.
func (s *Service) replicationLimits() domainvcs.ReplicationLimits {
	v := s.cfg.VCS
	return domainvcs.ReplicationLimits{MaxObjects: v.ImportMaxObjects, MaxBytes: v.ImportMaxBytes}
}

// LinkScenario links existing scenario id to Branch of a local repository at
// ScenarioPath (see link).
func (s *Service) LinkScenario(ctx context.Context, id, expectedRevision string, req LinkRequest) (LinkResult, error) {
	if err := ctx.Err(); err != nil {
		return LinkResult{}, err
	}
	resolved, err := s.resolveRepositoryPath(req.RepositoryPath)
	if err != nil {
		return LinkResult{}, repositoryError(err)
	}
	ctx, cancel := s.withTimeout(ctx)
	defer cancel()
	return s.link(ctx, id, expectedRevision, req.ScenarioPath, req.Branch, func(ctx context.Context, staging *storage.LinkStaging) (domainvcs.Store, string, Binding, error) {
		report, err := s.opener.Replicate(ctx, resolved, staging.RepositoryDir(), []string{req.Branch}, s.replicationLimits())
		if err != nil {
			return nil, "", Binding{}, repositoryError(err)
		}
		store, err := s.opener.Open(ctx, staging.RepositoryDir())
		if err != nil {
			return nil, "", Binding{}, err
		}
		return store, report.Branches[0].Hash, Binding{SourceRepository: resolved}, nil
	})
}

// linkFill fills a link staging's private storage with a branch's history
// -- replicated from a local repository, or fetched from GitHub -- and
// returns the open store, the branch's head, and the binding fields that
// say where the history came from.
type linkFill func(ctx context.Context, staging *storage.LinkStaging) (domainvcs.Store, string, Binding, error)

// link binds existing scenario id to path on branch, with fill building the
// private storage in a staging outside the lock. A path the branch already
// holds must equal the local sources (ErrLinkAmbiguous otherwise). Under the
// lock it materializes the shared node types and publishes the staging. It
// requires expectedRevision and no deploy.
func (s *Service) link(ctx context.Context, id, expectedRevision, path, branch string, fill linkFill) (LinkResult, error) {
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
	// The storage is built outside the scenario lock, into a marked staging
	// that recovery removes if this run stops here.
	staging, err := repo.NewLinkStaging(ctx, id)
	if err != nil {
		return LinkResult{}, err
	}
	defer staging.Discard()
	store, head, origin, err := fill(ctx, staging)
	if err != nil {
		return LinkResult{}, err
	}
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
		binding := Binding{Instance: instance, Path: path, BaseBranch: branch, SourceRepository: origin.SourceRepository, Remote: origin.Remote}
		var state storage.RemoteState
		if binding.Remote.IsSet() {
			now := s.now()
			state = storage.RemoteState{VerifiedAt: now, AttemptedAt: now}
		}
		written, err := staging.Publish(ctx, repo, id, binding, state)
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
