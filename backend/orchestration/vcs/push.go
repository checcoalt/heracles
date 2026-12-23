package vcs

import (
	"context"
	"errors"
	"fmt"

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
	// Blocked is why the push cannot go ahead (nil when it can): nothing to
	// push, a remote that moved beyond what was fetched, a divergence.
	Blocked error
}

// PushRequest confirms a push with what the client saw in the preview.
type PushRequest struct {
	ExpectedBinding    string
	ExpectedLocalHead  string
	ExpectedRemoteHead string
}

// PushResult is a published push: the commit now on the remote branch, and
// the status after it.
type PushResult struct {
	Commit string
	Status Status
}

// pushTarget is what a push or its preview reads under the lock.
type pushTarget struct {
	binding   Binding
	localHead string
	baseTrack string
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
		t.binding = binding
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
			// What an uncertain push left is known now: it arrived.
			p.Blocked = ErrNothingToPush
			return trackPublished(store, binding, reference)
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
// as one non-forced update from the previewed remote head, sent without the
// lock. An outcome GitHub did not confirm is ErrPushUncertain, and needs no
// record: the next preview reads the remote branch, so a push that arrived
// leaves nothing to push, and one that did not is offered again.
func (s *Service) Push(ctx context.Context, auth RemoteAuthorization, id string, req PushRequest) (PushResult, error) {
	if err := s.requireRemotes(); err != nil {
		return PushResult{}, err
	}
	if !s.beginPublish(id) {
		return PushResult{}, ErrRemoteOperationPending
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
		binding = b
		return nil
	})
	if err != nil {
		return PushResult{}, err
	}
	if err := remoteFailure(ctx, auth, s.sendPush(ctx, auth, id, binding, req)); err != nil {
		return PushResult{}, err
	}
	res := PushResult{Commit: req.ExpectedLocalHead}
	if err := s.trackPush(ctx, id, binding, req.ExpectedLocalHead); err != nil {
		// Published all the same: the next fetch records it.
		logging.FromContext(ctx, s.logger).Warn("could not record a published push", "scenario_id", id, "error", err)
	}
	if res.Status, err = s.Status(ctx, id); err != nil {
		logging.FromContext(ctx, s.logger).Warn("could not read the status after a push", "scenario_id", id, "error", err)
	}
	return res, nil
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

// trackPush records that the pushed branch is at head on GitHub, with a
// context that outlives the request's own cancellation.
func (s *Service) trackPush(ctx context.Context, id string, binding Binding, head string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.cfg.VCS.OperationTimeout)
	defer cancel()
	_, err := s.sources.Read(ctx, id, func() error {
		current, store, err := s.bound(ctx, id)
		if err != nil {
			return err
		}
		defer func() { _ = store.Close() }()
		if current.Instance != binding.Instance || current.Remote != binding.Remote {
			return ErrBindingChanged
		}
		return trackPublished(store, binding, head)
	})
	return err
}

// trackPublished moves every remote-tracking reference of binding's selected
// branch on the publication repository to head.
func trackPublished(store domainvcs.Store, binding Binding, head string) error {
	for _, name := range trackingRefs(binding, binding.Remote.Publication, binding.SelectedBranch()) {
		if err := store.SetRemoteRef(name, head); err != nil {
			return err
		}
	}
	return nil
}

// beginPublish marks scenario id as sending a push or a pull request; false
// when it already is: one scenario never has two on the wire.
func (s *Service) beginPublish(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.publishing[id] {
		return false
	}
	s.publishing[id] = true
	return true
}

// endPublish clears beginPublish's mark.
func (s *Service) endPublish(id string) {
	s.mu.Lock()
	delete(s.publishing, id)
	s.mu.Unlock()
}

// isPublishing reports whether scenario id is sending a push or a pull
// request. Asked under the scenario lock it also covers those about to
// start, which take that lock after their mark and re-check the binding.
func (s *Service) isPublishing(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.publishing[id]
}
