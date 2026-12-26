package vcs

import (
	"context"
	"errors"
	"fmt"

	"heracles/backend/domain/scenario/storage"
	domainvcs "heracles/backend/domain/vcs"
	"heracles/backend/logging"
	"heracles/backend/orchestration/sources"
)

// CreateBranch creates branch name at the selected head and selects it as the
// work branch; the sources stay as they are, uncommitted changes included. It
// requires expectedBinding and returns the binding written. When a write after
// the creation fails the branch exists and is not selected: a switch selects it.
func (s *Service) CreateBranch(ctx context.Context, id, expectedBinding, name string) (Binding, error) {
	if err := domainvcs.ValidateBranchName(name); err != nil {
		return Binding{}, err
	}
	var written Binding
	err := s.withStore(ctx, id, func(binding Binding, store domainvcs.Store) error {
		if err := checkBinding(binding, expectedBinding); err != nil {
			return err
		}
		head, err := store.Branch(binding.SelectedBranch())
		if err != nil {
			return err
		}
		if err := store.CreateBranch(name, head); err != nil {
			return err
		}
		// The new branch starts with the secrets of the one it leaves.
		if err := s.repo().KeepBranchSecrets(ctx, id, binding.SelectedBranch()); err != nil {
			return err
		}
		binding.WorkBranch = name
		written, err = s.repo().WriteBinding(ctx, id, binding)
		return err
	})
	return written, err
}

// SwitchBranch selects branch name, the base meaning no work branch, and
// replaces the sources with its tree in one critical section. It requires no
// deploy, a current expectedRevision and expectedBinding, and clean sources.
func (s *Service) SwitchBranch(ctx context.Context, id, expectedRevision, expectedBinding, name string) (BindingResult, error) {
	if err := domainvcs.ValidateBranchName(name); err != nil {
		return BindingResult{}, err
	}
	ctx, cancel := s.withTimeout(ctx)
	defer cancel()
	var result BindingResult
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
		target, err := store.Branch(name)
		if err != nil {
			return err
		}
		head, err := store.Branch(binding.SelectedBranch())
		if err != nil {
			return err
		}
		if err := s.requireClean(ctx, id, store, binding, head); err != nil {
			return err
		}
		next := binding
		if next.WorkBranch = name; name == binding.BaseBranch {
			next.WorkBranch = ""
		}
		result.Binding, err = s.swapSources(ctx, id, store, binding, head, next, target, nil)
		return err
	})
	if err != nil {
		return BindingResult{}, err
	}
	result.Revision = rev
	return result, nil
}

// swapSources replaces id's sources, of binding at commit head, with the
// scenario subtree of commit target, makes moves and writes next as the
// binding, as one journaled storage.SourceReplacement. The staged sources must
// load as a scenario; their clear secrets go to the store of next's branch. It
// returns the binding written, also with storage.ErrHalfApplied, whose replay
// writes it. The caller holds the scenario lock.
func (s *Service) swapSources(ctx context.Context, id string, store domainvcs.Store, binding Binding, head string, next Binding, target string, moves []domainvcs.RefMove) (Binding, error) {
	logging.Trace(ctx, s.logger, "swap sources", "scenario_id", id, "target", target)
	repo := s.repo()
	// The binding being replaced, rather than the target branch, owns the
	// tracked paths and ignore rules of the current working sources.
	committed, err := store.ListTree(head, domainvcs.SrcPrefix(binding.Path))
	if err != nil && !errors.Is(err, domainvcs.ErrPathNotFound) {
		return Binding{}, err
	}
	include, err := s.ignoreFilter(ctx, id, store, binding, head, committed)
	if err != nil {
		return Binding{}, err
	}
	tree, err := s.scenarioSubtree(store, target, domainvcs.SrcPrefix(next.Path))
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
		return Binding{}, err
	}
	if err := repo.PreserveIgnored(ctx, id, sr.SrcDir(), include); err != nil {
		return Binding{}, err
	}
	if err := sr.Seal(ctx, repo, id, binding.SelectedBranch()); err != nil {
		return Binding{}, fmt.Errorf("the scenario of commit %s does not load: %w", target, err)
	}
	// The publication point: a call that ran out of time stops here, with
	// nothing outside the transaction changed.
	if err := ctx.Err(); err != nil {
		return Binding{}, err
	}
	return sr.Binding(), sr.Commit(ctx)
}
