package vcs

import (
	"context"
	"errors"
	"fmt"

	"heracles/backend/domain/scenario/storage"
	domainvcs "heracles/backend/domain/vcs"
	"heracles/backend/logging"
)

// PushPreview is what a push would do, read without sending anything.
type PushPreview struct {
	Destination RemoteRepository
	Branch      string
	// RemoteHead is the remote branch's head, "" when the branch does not
	// exist there yet; LocalHead the commit that would be published.
	RemoteHead string
	LocalHead  string
	// Commits are the local commits the remote branch lacks, newest first;
	// CommitsCapped reports that more exist.
	Commits       []CommitInfo
	CommitsCapped bool
	// Changes are the repository paths those commits change, relative to
	// the repository root and capped with ChangesCapped; OutsideChanges are
	// the ones among them outside the scenario's own directory (none for a
	// scenario at the repository root), capped with OutsideCapped.
	Changes        []Change
	ChangesCapped  bool
	OutsideChanges []Change
	OutsideCapped  bool
	// Blocked is why the push cannot go ahead (nil when it can): a pending
	// push, nothing to push, a remote that moved beyond what was fetched, a
	// divergence.
	Blocked error
}

// PushRequest confirms a push with what the client saw in the preview.
type PushRequest struct {
	ExpectedBinding    string
	ExpectedLocalHead  string
	ExpectedRemoteHead string
}

// PushOutcome is how a push or its verification ended.
type PushOutcome int

// The push outcomes.
const (
	// PushPublished: the remote branch has the commit.
	PushPublished PushOutcome = iota + 1
	// PushNotPublished: the verification found the commit absent; a new push
	// may go ahead.
	PushNotPublished
	// PushNothingPending: there was no push to verify.
	PushNothingPending
)

// PushResult is a push's or a verification's outcome and the remote state
// after it.
type PushResult struct {
	Outcome PushOutcome
	Commit  string
	Status  Status
}

// pushTarget is what a push or its preview reads under the lock.
type pushTarget struct {
	binding   Binding
	localHead string
	baseTrack string
	pending   *PendingPush
}

// readPushTarget reads, under the lock, the binding, the selected branch's
// head and the base's remote-tracking head. It requires a remote and a
// publication repository.
func (s *Service) readPushTarget(ctx context.Context, id string) (pushTarget, error) {
	var t pushTarget
	_, err := s.sources.Read(ctx, id, func() error {
		binding, store, err := s.bound(ctx, id)
		if err != nil {
			return err
		}
		defer func() { _ = store.Close() }()
		if err := requirePublication(id, binding); err != nil {
			return err
		}
		if t.localHead, err = store.Branch(binding.SelectedBranch()); err != nil {
			return repositoryError(err)
		}
		if t.baseTrack, err = trackingHead(store, domainvcs.BaseRemote, binding.BaseBranch); err != nil {
			return repositoryError(err)
		}
		state, err := s.repo().ReadRemoteState(ctx, id, binding.Instance, binding.Remote)
		if err != nil {
			return err
		}
		t.binding, t.pending = binding, state.Pending
		return nil
	})
	return t, err
}

// PreviewPush reads what pushing the selected branch would do: the remote
// head from the receive-pack advertisement (which also checks write access),
// the local commits it lacks and the paths they change, those outside the
// scenario directory apart. It sends nothing; a refusal is in Blocked.
func (s *Service) PreviewPush(ctx context.Context, auth RemoteAuthorization, id string) (PushPreview, error) {
	if err := s.requireRemotes(); err != nil {
		return PushPreview{}, err
	}
	t, err := s.readPushTarget(ctx, id)
	if err != nil {
		return PushPreview{}, err
	}
	rctx, cancel := s.remoteContext(ctx, auth)
	defer cancel()
	if err := s.confirmIdentity(rctx, auth, t.binding.Remote.Publication); err != nil {
		return PushPreview{}, err
	}
	refs, err := withToken(rctx, auth, func(token string) ([]Ref, error) {
		r, err := s.remoteOf(t.binding.Remote.Publication.Owner, t.binding.Remote.Publication.Name, token)
		if err != nil {
			return nil, err
		}
		return r.PushBranches(rctx, s.transferLimits())
	})
	if err != nil {
		return PushPreview{}, remoteFailure(rctx, auth, err)
	}
	preview := PushPreview{Destination: t.binding.Remote.Publication, Branch: t.binding.SelectedBranch(), LocalHead: t.localHead}
	for _, r := range refs {
		if r.Name == t.binding.SelectedBranch() {
			preview.RemoteHead = r.Hash
		}
	}
	if t.pending != nil {
		preview.Blocked = ErrPushPending
		return preview, nil
	}
	_, err = s.sources.Read(ctx, id, func() error {
		binding, store, err := s.bound(ctx, id)
		if err != nil {
			return err
		}
		defer func() { _ = store.Close() }()
		if binding != t.binding {
			return ErrBindingChanged
		}
		return s.describePush(ctx, store, binding, &preview, t.baseTrack)
	})
	return preview, err
}

// describePush fills a preview's commits, changes, outside changes, and
// blocking reason from the store. The caller holds the scenario lock.
func (s *Service) describePush(ctx context.Context, store domainvcs.Store, binding Binding, p *PushPreview, baseTrack string) error {
	limit := s.cfg.VCS.HistoryPageSize
	reference := p.RemoteHead
	if reference != "" {
		known, err := store.HasObject(reference)
		if err != nil {
			return err
		}
		if !known {
			p.Blocked = fmt.Errorf("%w: the remote branch has commits that were not fetched; fetch, then update", ErrRemoteChanged)
			return nil
		}
		rel, err := store.Relation(p.LocalHead, reference, limit)
		if err != nil {
			return err
		}
		switch domainvcs.Classify(rel) {
		case domainvcs.RelationSame:
			p.Blocked = ErrNothingToPush
			return nil
		case domainvcs.RelationBehind:
			p.Blocked = ErrRemoteAhead
			return nil
		case domainvcs.RelationDiverged:
			p.Blocked = &DivergedError{Local: p.LocalHead, Remote: reference, MergeBase: rel.MergeBase, LocalOnly: rel.AOnly, RemoteOnly: rel.BOnly}
			return nil
		}
	} else {
		reference = baseTrack
	}
	commits, capped, err := store.Unique(p.LocalHead, reference, limit)
	if err != nil {
		return err
	}
	p.Commits, p.CommitsCapped = commits, capped
	fromTree := ""
	if reference != "" {
		if fromTree, err = store.TreeOf(reference); err != nil {
			return err
		}
	}
	toTree, err := store.TreeOf(p.LocalHead)
	if err != nil {
		return err
	}
	diff, err := store.DiffTrees(ctx, fromTree, toTree, "", domainvcs.DiffOptions{})
	if err != nil {
		return err
	}
	for _, c := range diff.Changes {
		if len(p.Changes) < limit {
			p.Changes = append(p.Changes, c)
		} else {
			p.ChangesCapped = true
		}
		if domainvcs.InScenario(binding.Path, c.Path) {
			continue
		}
		if len(p.OutsideChanges) < limit {
			p.OutsideChanges = append(p.OutsideChanges, c)
		} else {
			p.OutsideCapped = true
		}
	}
	return nil
}

// Push publishes the selected branch's head on the publication repository
// as one non-forced update from the previewed remote head. The push is
// recorded as pending under the lock before it is sent without the lock;
// the outcome is then recorded: published, failed, or uncertain, which
// blocks further pushes until ReconcilePush.
func (s *Service) Push(ctx context.Context, auth RemoteAuthorization, id string, req PushRequest) (PushResult, error) {
	if err := s.requireRemotes(); err != nil {
		return PushResult{}, err
	}
	if !s.beginPublish(id, publishPush) {
		return PushResult{}, ErrPushPending
	}
	defer s.endPublish(id)
	var binding Binding
	_, err := s.sources.Read(ctx, id, func() error {
		b, store, err := s.bound(ctx, id)
		if err != nil {
			return err
		}
		defer func() { _ = store.Close() }()
		if err := checkBinding(b, req.ExpectedBinding); err != nil {
			return err
		}
		if err := requirePublication(id, b); err != nil {
			return err
		}
		head, err := store.Branch(b.SelectedBranch())
		if err != nil {
			return repositoryError(err)
		}
		if head != req.ExpectedLocalHead {
			return ErrHeadChanged
		}
		state, err := s.repo().ReadRemoteState(ctx, id, b.Instance, b.Remote)
		if err != nil {
			return err
		}
		if state.Pending != nil {
			return ErrPushPending
		}
		binding = b
		state.Pending = &PendingPush{Branch: b.SelectedBranch(), Old: req.ExpectedRemoteHead, New: head, StartedAt: s.now()}
		return s.repo().WriteRemoteState(ctx, id, b.Instance, b.Remote, state)
	})
	if err != nil {
		return PushResult{}, err
	}
	pushErr := s.sendPush(ctx, auth, id, binding, req)
	return s.recordPush(ctx, id, binding, req, remoteFailure(ctx, auth, pushErr))
}

// sendPush runs the push itself, without any lock.
func (s *Service) sendPush(ctx context.Context, auth RemoteAuthorization, id string, binding Binding, req PushRequest) error {
	logging.Trace(ctx, s.logger, "send push", "scenario_id", id, "branch", binding.SelectedBranch())
	rctx, cancel := s.remoteContext(ctx, auth)
	defer cancel()
	store, err := s.openStore(ctx, id)
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()
	pub := binding.Remote.Publication
	if err := s.confirmIdentity(rctx, auth, pub); err != nil {
		return err
	}
	update := domainvcs.RefUpdate{Branch: binding.SelectedBranch(), Old: req.ExpectedRemoteHead, New: req.ExpectedLocalHead}
	_, err = withToken(rctx, auth, func(token string) (struct{}, error) {
		r, err := s.remoteOf(pub.Owner, pub.Name, token)
		if err != nil {
			return struct{}{}, err
		}
		return struct{}{}, r.Push(rctx, store, update, s.pushLimits())
	})
	if err != nil && rctx.Err() != nil && ctx.Err() == nil && !errors.Is(err, domainvcs.ErrOutcomeUnknown) {
		// The remote timeout or the end of the authorization cut the push
		// before its request was written in full: certain, nothing applied.
		return fmt.Errorf("%w: %w", ErrRemoteUnavailable, err)
	}
	return err
}

// recordPush records a push's outcome under the lock, with a context that
// outlives the request's own cancellation (the outcome must be recorded
// even when the caller gave up), and returns it.
func (s *Service) recordPush(ctx context.Context, id string, binding Binding, req PushRequest, pushErr error) (PushResult, error) {
	uncertain := errors.Is(pushErr, ErrPushUncertain)
	recordCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.cfg.VCS.OperationTimeout)
	defer cancel()
	_, err := s.sources.Read(recordCtx, id, func() error {
		current, store, err := s.bound(recordCtx, id)
		if err != nil {
			return err
		}
		defer func() { _ = store.Close() }()
		if current.Instance != binding.Instance || current.Remote != binding.Remote {
			return ErrBindingChanged
		}
		if pushErr == nil {
			// Every tracking name of the pushed branch records the new head.
			for _, name := range trackingRefs(binding, binding.Remote.Publication, binding.SelectedBranch()) {
				if err := store.SetRemoteRef(name, req.ExpectedLocalHead); err != nil {
					return err
				}
			}
		}
		if uncertain {
			logging.FromContext(ctx, s.logger).Debug("push outcome unknown; pending record kept", "scenario_id", id, "commit", req.ExpectedLocalHead)
		}
		return s.updateRemoteState(recordCtx, id, current, func(st *storage.RemoteState) {
			if uncertain && st.Pending != nil {
				st.Pending.Uncertain, st.Pending.Failure = true, "uncertain"
				return
			}
			st.Pending = nil
		})
	})
	if pushErr != nil {
		if err != nil {
			logging.FromContext(ctx, s.logger).Warn("could not record a push outcome", "scenario_id", id, "error", err)
		}
		return PushResult{}, pushErr
	}
	if err != nil {
		// Published, but the record failed: the pending record stays and
		// the next verification finds the commit on the remote.
		return PushResult{}, fmt.Errorf("%w: the push was published but its record failed: %w", ErrPushUncertain, err)
	}
	st, err := s.Status(ctx, id)
	if err != nil {
		logging.FromContext(ctx, s.logger).Warn("could not read the status after a push", "scenario_id", id, "error", err)
		return PushResult{Outcome: PushPublished, Commit: req.ExpectedLocalHead}, nil
	}
	return PushResult{Outcome: PushPublished, Commit: req.ExpectedLocalHead, Status: st}, nil
}

// publishOp is what a scenario's publishing mark stands for.
type publishOp int

const (
	// publishPush is a push on the wire.
	publishPush publishOp = iota + 1
	// publishVerify is the verification of a pending push or pull request.
	publishVerify
	// publishPullRequest is a pull request creation on the wire.
	publishPullRequest
)

// beginPublish marks scenario id as pushing, creating a pull request, or
// verifying either in this process; false when any is already in flight,
// so a verification can never drop the record of an operation that started
// after it read the record, and one scenario never has two on the wire.
func (s *Service) beginPublish(id string, op publishOp) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.publishing[id] != 0 {
		return false
	}
	s.publishing[id] = op
	return true
}

// endPublish clears beginPublish's mark.
func (s *Service) endPublish(id string) {
	s.mu.Lock()
	delete(s.publishing, id)
	s.mu.Unlock()
}

// pullRequestInFlight reports whether scenario id has a pull request
// creation on the wire in this process.
func (s *Service) pullRequestInFlight(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.publishing[id] == publishPullRequest
}

// pushInFlight reports whether scenario id has a push on the wire in this
// process.
func (s *Service) pushInFlight(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.publishing[id] == publishPush
}

// ReconcilePush verifies a pending push by fetching its branch from the
// publication repository: the commit in that history means published,
// anything else drops the record. An unreachable GitHub keeps the record.
func (s *Service) ReconcilePush(ctx context.Context, auth RemoteAuthorization, id string) (PushResult, error) {
	if err := s.requireRemotes(); err != nil {
		return PushResult{}, err
	}
	if !s.beginPublish(id, publishVerify) {
		return PushResult{}, ErrPushPending
	}
	defer s.endPublish(id)
	t, err := s.readPushTarget(ctx, id)
	if err != nil {
		return PushResult{}, err
	}
	if t.pending == nil {
		st, err := s.Status(ctx, id)
		return PushResult{Outcome: PushNothingPending, Status: st}, err
	}
	pending := *t.pending
	plan, err := s.planFetch(ctx, id, pending.Branch)
	if err != nil {
		return PushResult{}, err
	}
	if err := s.runFetch(ctx, auth, id, plan); err != nil {
		return PushResult{}, err
	}
	outcome := PushNotPublished
	_, err = s.sources.Read(ctx, id, func() error {
		binding, store, err := s.bound(ctx, id)
		if err != nil {
			return err
		}
		defer func() { _ = store.Close() }()
		if binding.Instance != t.binding.Instance || binding.Remote != t.binding.Remote {
			return ErrBindingChanged
		}
		tracked, err := store.RemoteRef(domainvcs.RemoteRefName(domainvcs.PublicationRemote, pending.Branch))
		if err == nil {
			holds, err := store.Contains(tracked, pending.New)
			if err != nil {
				return err
			}
			if holds {
				outcome = PushPublished
			}
		} else if !errors.Is(err, domainvcs.ErrRefNotFound) {
			return err
		}
		return s.updateRemoteState(ctx, id, binding, func(st *storage.RemoteState) {
			// Only the record this verification read: never one written since.
			if st.Pending != nil && st.Pending.New == pending.New && st.Pending.StartedAt.Equal(pending.StartedAt) {
				st.Pending = nil
			}
		})
	})
	if err != nil {
		return PushResult{}, err
	}
	logging.FromContext(ctx, s.logger).Debug("pending push verified", "scenario_id", id, "commit", pending.New, "published", outcome == PushPublished)
	st, err := s.Status(ctx, id)
	return PushResult{Outcome: outcome, Commit: pending.New, Status: st}, err
}
