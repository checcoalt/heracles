package vcs

import (
	"context"

	domainvcs "heracles/backend/domain/vcs"
	"heracles/backend/logging"
)

// Push publishes the selected branch at expectedHead, the commit the user
// reviewed, as one non-forced update sent without the scenario lock. A commit
// GitHub already has is a success, so repeating a push GitHub did not confirm
// (ErrPushUncertain) settles it. Commits only GitHub has are ErrRemoteAhead.
func (s *Service) Push(ctx context.Context, auth RemoteAuthorization, id, expectedBinding, expectedHead string) error {
	if !s.beginPublish(id) {
		return ErrRemoteOperationPending
	}
	defer s.endPublish(id)
	var binding Binding
	err := s.withRemote(ctx, id, func(b Binding, store domainvcs.Store) error {
		if err := checkBinding(b, expectedBinding); err != nil {
			return err
		}
		head, err := store.Branch(b.SelectedBranch())
		if err != nil {
			return err
		}
		if head != expectedHead {
			return ErrHeadChanged
		}
		binding = b
		return nil
	})
	if err != nil {
		return err
	}
	if err := s.sendPush(ctx, auth, id, binding, expectedHead); err != nil {
		return err
	}
	// Published, whatever becomes of the request or of this record, which the
	// next fetch makes too.
	recordCtx, cancel := s.withTimeout(context.WithoutCancel(ctx))
	defer cancel()
	err = s.withStore(recordCtx, id, func(_ Binding, store domainvcs.Store) error {
		return store.SetRemoteRef(domainvcs.RemoteRefName(binding.SelectedBranch()), expectedHead)
	})
	if err != nil {
		logging.FromContext(ctx, s.logger).Warn("could not record a published push", "scenario_id", id, "error", err)
	}
	return nil
}

// sendPush sends binding's selected branch at head to GitHub. It reads the
// store without the scenario lock: a commit's objects never change.
func (s *Service) sendPush(ctx context.Context, auth RemoteAuthorization, id string, binding Binding, head string) error {
	logging.Trace(ctx, s.logger, "send push", "scenario_id", id, "branch", binding.SelectedBranch())
	store, err := s.openStore(ctx, id)
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()
	return s.onGitHub(ctx, auth, func(ctx context.Context) error {
		if err := s.confirmIdentity(ctx, auth, binding.Remote); err != nil {
			return err
		}
		_, err := withGit(ctx, s, auth, binding.Remote, func(r domainvcs.Remote) (struct{}, error) {
			return struct{}{}, r.Push(ctx, store, binding.SelectedBranch(), head, s.transferLimits())
		})
		return err
	})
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
