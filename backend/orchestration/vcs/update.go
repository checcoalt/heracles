package vcs

import (
	"context"
	"errors"
	"fmt"

	domainvcs "heracles/backend/domain/vcs"
	"heracles/backend/orchestration/sources"
)

// updateKind says which remote branch a fast-forward applies.
type updateKind int

// The fast-forwards.
const (
	// pullUpdate applies the publication repository's copy of the selected
	// branch to the local selected branch.
	pullUpdate updateKind = iota + 1
	// baseUpdate applies the base repository's base branch to the selected
	// branch and to the local base branch.
	baseUpdate
)

// Pull fast-forwards the selected branch to its last fetched copy on the
// publication repository (see fastForward).
func (s *Service) Pull(ctx context.Context, id string, req UpdateRequest) (UpdateResult, error) {
	return s.fastForward(ctx, id, req, pullUpdate)
}

// UpdateFromBase fast-forwards the selected branch, and the local base
// branch, to the last fetched base branch (see fastForward).
func (s *Service) UpdateFromBase(ctx context.Context, id string, req UpdateRequest) (UpdateResult, error) {
	return s.fastForward(ctx, id, req, baseUpdate)
}

// fastForward moves the selected branch to a fetched remote-tracking commit,
// fast-forward only, in one critical section. The target and head must be
// the ones the client saw, with a current revision and binding, clean
// sources and no deploy. An advance replaces the sources with the target's
// subtree as one journaled transaction; a divergence is a *DivergedError.
func (s *Service) fastForward(ctx context.Context, id string, req UpdateRequest, kind updateKind) (UpdateResult, error) {
	ctx, cancel := s.withTimeout(ctx)
	defer cancel()
	if err := s.checkNotRunning(id); err != nil {
		return UpdateResult{}, err
	}
	var result UpdateResult
	rev, err := s.sources.Mutate(ctx, id, req.ExpectedRevision, sources.All(), func() error {
		if err := s.checkNotRunning(id); err != nil {
			return err
		}
		binding, store, err := s.bound(ctx, id)
		if err != nil {
			return err
		}
		defer func() { _ = store.Close() }()
		if err := checkBinding(binding, req.ExpectedBinding); err != nil {
			return err
		}
		result.Binding = binding
		plan, err := s.planFastForward(ctx, id, store, binding, req, kind)
		if err != nil {
			return err
		}
		result.Outcome, result.BaseAdvanced = plan.outcome, plan.baseAdvanced
		if plan.outcome != UpdateFastForwarded {
			// At most the local base branch moves: no source changes.
			return store.ApplyRefMoves(plan.moves)
		}
		if result.Binding, err = s.swapSources(ctx, id, store, binding, plan.target, plan.moves); err != nil {
			return err
		}
		result.SourcesReplaced = true
		return nil
	})
	if err != nil {
		return UpdateResult{}, err
	}
	result.Revision = rev
	s.dropCache(id)
	return result, nil
}

// fastForwardPlan is what a fast-forward decided under the lock.
type fastForwardPlan struct {
	target       string
	outcome      UpdateOutcome
	baseAdvanced bool
	moves        []domainvcs.RefMove
}

// planFastForward checks a fast-forward's preconditions and decides what it
// moves. The caller holds the scenario lock.
func (s *Service) planFastForward(ctx context.Context, id string, store domainvcs.Store, binding Binding, req UpdateRequest, kind updateKind) (fastForwardPlan, error) {
	if !binding.Remote.IsSet() {
		return fastForwardPlan{}, fmt.Errorf("scenario %q: %w", id, ErrNotRemote)
	}
	selected := binding.SelectedBranch()
	tracking := domainvcs.RemoteRefName(domainvcs.BaseRemote, binding.BaseBranch)
	if kind == pullUpdate {
		if !binding.Remote.HasPublication() {
			return fastForwardPlan{}, ErrPublicationRequired
		}
		tracking = domainvcs.RemoteRefName(domainvcs.PublicationRemote, selected)
	}
	target, err := store.RemoteRef(tracking)
	if errors.Is(err, domainvcs.ErrRefNotFound) {
		return fastForwardPlan{}, fmt.Errorf("%w: %s", ErrRemoteNotFetched, tracking)
	}
	if err != nil {
		return fastForwardPlan{}, err
	}
	if req.ExpectedTarget == "" || target != req.ExpectedTarget {
		return fastForwardPlan{}, ErrTargetChanged
	}
	head, err := store.Branch(selected)
	if err != nil {
		return fastForwardPlan{}, repositoryError(err)
	}
	if req.ExpectedHead == "" || head != req.ExpectedHead {
		return fastForwardPlan{}, ErrHeadChanged
	}
	if err := s.requireClean(ctx, id, store, binding, head); err != nil {
		return fastForwardPlan{}, err
	}
	limit := s.cfg.VCS.HistoryPageSize
	rel, err := store.Relation(head, target, limit)
	if err != nil {
		return fastForwardPlan{}, err
	}
	plan := fastForwardPlan{target: target}
	switch domainvcs.Classify(rel) {
	case domainvcs.RelationSame:
		plan.outcome = UpdateUnchanged
	case domainvcs.RelationAhead:
		plan.outcome = UpdateAlreadyAhead
	case domainvcs.RelationDiverged:
		return fastForwardPlan{}, &DivergedError{Local: head, Remote: target, MergeBase: rel.MergeBase, LocalOnly: rel.AOnly, RemoteOnly: rel.BOnly}
	default:
		plan.outcome = UpdateFastForwarded
		plan.moves = append(plan.moves, domainvcs.RefMove{Branch: selected, From: head, To: target})
	}
	if kind == baseUpdate && binding.WorkBranch != "" {
		baseHead, err := store.Branch(binding.BaseBranch)
		if err != nil {
			return fastForwardPlan{}, repositoryError(err)
		}
		baseRel, err := store.Relation(baseHead, target, limit)
		if err != nil {
			return fastForwardPlan{}, err
		}
		switch domainvcs.Classify(baseRel) {
		case domainvcs.RelationBehind:
			plan.moves = append(plan.moves, domainvcs.RefMove{Branch: binding.BaseBranch, From: baseHead, To: target})
			plan.baseAdvanced = true
		case domainvcs.RelationDiverged:
			// The remote base was rewritten: the local base is not in its
			// history.
			return fastForwardPlan{}, &DivergedError{Local: baseHead, Remote: target, MergeBase: baseRel.MergeBase, LocalOnly: baseRel.AOnly, RemoteOnly: baseRel.BOnly}
		}
	}
	return plan, nil
}

// requireClean refuses sources that differ from head's tree.
func (s *Service) requireClean(ctx context.Context, id string, store domainvcs.Store, binding Binding, head string) error {
	committed, err := subtreeOrEmpty(store, head, srcPrefix(binding))
	if err != nil {
		return err
	}
	working, err := s.workingFiles(ctx, id, store, binding, head, nil)
	if err != nil {
		return err
	}
	if changes := domainvcs.Compare(working, committed); len(changes) > 0 {
		return fmt.Errorf("%w: %s", ErrDirtySources, describeChanges(changes))
	}
	return nil
}

// UpdateRequest carries the client's preconditions for a fast-forward.
type UpdateRequest struct {
	ExpectedRevision string
	ExpectedBinding  string
	// ExpectedHead is the selected branch's head the client saw.
	ExpectedHead string
	// ExpectedTarget is the remote-tracking commit the client saw.
	ExpectedTarget string
}

// UpdateOutcome is what a fast-forward did.
type UpdateOutcome int

// The update outcomes.
const (
	// UpdateUnchanged: the selected branch already was the target.
	UpdateUnchanged UpdateOutcome = iota + 1
	// UpdateAlreadyAhead: the target is an ancestor of the selected branch;
	// nothing is rewound.
	UpdateAlreadyAhead
	// UpdateFastForwarded: the selected branch advanced to the target and
	// the sources were replaced.
	UpdateFastForwarded
)

// UpdateResult is a fast-forward's outcome.
type UpdateResult struct {
	BranchResult
	Outcome UpdateOutcome
	// BaseAdvanced reports that the local base branch advanced to the
	// remote base (UpdateFromBase with a work branch selected).
	BaseAdvanced bool
}
