package vcs

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"heracles/backend/domain/scenario/storage"
	domainvcs "heracles/backend/domain/vcs"
	"heracles/backend/logging"
	"heracles/backend/orchestration/sources"
)

// CreateBranch creates branch name and selects it as the work branch. From
// FromCurrent it starts at the selected head and only the binding changes;
// from FromBase, when the base head differs from the selected one, the
// sources are replaced by the base's tree (see replaceSources). It never
// moves an existing branch.
func (s *Service) CreateBranch(ctx context.Context, id, expectedRevision, expectedBinding, name string, from BranchOrigin) (BranchResult, error) {
	if err := s.validateBranch(name); err != nil {
		return BranchResult{}, err
	}
	if !from.Valid() {
		return BranchResult{}, ErrBranchOriginRequired
	}
	// Decide under the lock whether the sources must be replaced; the
	// replacement resolves the base head again in its own critical section.
	var (
		replace bool
		result  BranchResult
	)
	rev, err := s.sources.ReadAt(ctx, id, expectedRevision, func() error {
		binding, store, err := s.bound(ctx, id)
		if err != nil {
			return err
		}
		defer func() { _ = store.Close() }()
		if err := checkBinding(binding, expectedBinding); err != nil {
			return err
		}
		base, current, err := heads(store, binding)
		if err != nil {
			return err
		}
		if err := requireFreeName(store, name); err != nil {
			return err
		}
		if from == FromBase && base.Hash != current.Hash {
			replace = true
			return nil
		}
		if err := store.CreateBranch(name, current.Hash); err != nil {
			return branchError(err)
		}
		binding.WorkBranch = name
		written, err := s.repo().WriteBinding(ctx, id, binding)
		if err != nil {
			return err
		}
		result.Binding = written
		return nil
	})
	if err != nil {
		return BranchResult{}, err
	}
	if !replace {
		result.Revision = rev
		return result, nil
	}
	return s.replaceSources(ctx, id, expectedRevision, expectedBinding, name, true)
}

// SwitchBranch selects branch name, the base meaning no work branch, and
// replaces the sources with its tree (see replaceSources).
func (s *Service) SwitchBranch(ctx context.Context, id, expectedRevision, expectedBinding, name string) (BranchResult, error) {
	if err := s.validateBranch(name); err != nil {
		return BranchResult{}, err
	}
	return s.replaceSources(ctx, id, expectedRevision, expectedBinding, name, false)
}

// replaceSources replaces scenario id's src/ with a branch's subtree and
// selects the branch in one critical section: without create it switches to
// name, with create it creates name at the base head. It requires no deploy,
// a current expectedRevision and expectedBinding, and clean sources.
func (s *Service) replaceSources(ctx context.Context, id, expectedRevision, expectedBinding, name string, create bool) (BranchResult, error) {
	ctx, cancel := s.withTimeout(ctx)
	defer cancel()
	if err := s.checkNotRunning(id); err != nil {
		return BranchResult{}, err
	}
	var result BranchResult
	rev, err := s.sources.Mutate(ctx, id, expectedRevision, sources.All(), func() error {
		if err := s.checkNotRunning(id); err != nil {
			return err
		}
		binding, store, err := s.bound(ctx, id)
		if err != nil {
			return err
		}
		defer func() { _ = store.Close() }()
		if err := checkBinding(binding, expectedBinding); err != nil {
			return err
		}
		target, work := name, name
		if create {
			target = binding.BaseBranch
		} else if name == binding.BaseBranch {
			work = ""
		}
		targetHash, err := store.Branch(target)
		if err != nil {
			return branchError(err)
		}
		var moves []domainvcs.RefMove
		if create {
			// The new branch is created by the same transaction as the
			// sources it selects.
			if err := requireFreeName(store, work); err != nil {
				return err
			}
			moves = append(moves, domainvcs.RefMove{Branch: work, To: targetHash})
		}
		_, current, err := heads(store, binding)
		if err != nil {
			return err
		}
		if err := s.requireClean(ctx, id, store, binding, current.Hash); err != nil {
			return err
		}
		next := binding
		next.WorkBranch = work
		if result.Binding, err = s.swapSources(ctx, id, store, next, targetHash, moves); err != nil {
			return err
		}
		result.SourcesReplaced = true
		return nil
	})
	if err != nil {
		return BranchResult{}, err
	}
	result.Revision = rev
	s.dropCache(id)
	return result, nil
}

// swapSources replaces id's sources with the scenario subtree of commit
// target, makes moves and writes next as the binding, as one journaled
// storage.SourceReplacement. The staged sources must load as a scenario. It
// returns the binding written. The caller holds the scenario lock.
func (s *Service) swapSources(ctx context.Context, id string, store domainvcs.Store, next Binding, target string, moves []domainvcs.RefMove) (Binding, error) {
	logging.Trace(ctx, s.logger, "swap sources", "scenario_id", id, "target", target)
	repo := s.repo()
	// The binding being replaced, rather than the target branch, owns the
	// tracked paths and ignore rules of the current working sources.
	instance, err := repo.EnsureInstance(ctx, id)
	if err != nil {
		return Binding{}, err
	}
	previous, err := repo.ReadBinding(ctx, id, instance)
	if err != nil {
		return Binding{}, err
	}
	current, err := store.Branch(previous.SelectedBranch())
	if err != nil {
		return Binding{}, repositoryError(err)
	}
	include, err := s.ignoreFilter(ctx, id, store, previous, current)
	if err != nil {
		return Binding{}, err
	}
	tree, err := s.scenarioSubtree(store, target, srcPrefix(next))
	if err != nil {
		return Binding{}, err
	}
	sr, err := repo.BeginSourceReplacement(ctx, id, next, moves, s.opener)
	if err != nil {
		return Binding{}, err
	}
	// A no-op once the swap started: the transaction is then recovery's to
	// complete.
	defer sr.Abort()
	if err := storage.StageSubtree(ctx, sr.SrcDir(), tree, store.OpenBlob); err != nil {
		return Binding{}, contentError(err)
	}
	if err := repo.PreserveIgnored(ctx, id, sr.SrcDir(), include); err != nil {
		if errors.Is(err, storage.ErrIgnoredCollision) {
			return Binding{}, fmt.Errorf("%w: %w", ErrDirtySources, err)
		}
		return Binding{}, err
	}
	if _, err := repo.LoadScenarioDir(ctx, filepath.Dir(sr.SrcDir()), id); err != nil {
		return Binding{}, fmt.Errorf("the scenario of commit %s does not load: %w", target, err)
	}
	// The publication point: a call that ran out of time stops here, with
	// nothing outside the transaction changed.
	if err := ctx.Err(); err != nil {
		return Binding{}, err
	}
	if err := sr.Commit(ctx); err != nil {
		return Binding{}, err
	}
	return sr.Binding(), nil
}

// requireFreeName refuses a new branch name that a branch already has or
// clashes with: Git stores branches as paths, so "feature" and "feature/x"
// cannot both exist. It runs before anything changes, since a journaled
// transaction that cannot create its branch could never complete.
func requireFreeName(store domainvcs.Reader, name string) error {
	refs, err := store.Branches()
	if err != nil {
		return repositoryError(err)
	}
	for _, r := range refs {
		if r.Name == name || strings.HasPrefix(name, r.Name+"/") || strings.HasPrefix(r.Name, name+"/") {
			return fmt.Errorf("%w by branch %q", ErrBranchExists, r.Name)
		}
	}
	return nil
}

// branchError maps a store refusal about a branch.
func branchError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, domainvcs.ErrRefExists):
		return fmt.Errorf("%w: %w", ErrBranchExists, err)
	case errors.Is(err, domainvcs.ErrRefNotFound):
		return fmt.Errorf("%w: %w", ErrBranchNotFound, err)
	default:
		return err
	}
}
