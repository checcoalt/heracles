package vcs

import (
	"context"
	"errors"
	"time"

	"heracles/backend/domain/scenario/storage"
	domainvcs "heracles/backend/domain/vcs"
)

// RemoteStatus is a scenario's remote state as far as this installation
// knows it, read from the private storage and remote.json only: a status
// read never reaches the network, so it is offline-safe and says how old
// its knowledge is instead.
type RemoteStatus struct {
	// BaseHead is the base repository's base branch as last fetched; "" when
	// never fetched.
	BaseHead string
	// PublicationHead is the publication repository's copy of the selected
	// branch as last fetched or pushed; "" when that branch is absent there
	// or was never observed.
	PublicationHead string
	// VerifiedAt is when the last fetch succeeded; AttemptedAt when the last
	// one was attempted, and Failure why it failed ("" when it succeeded).
	VerifiedAt  time.Time
	AttemptedAt time.Time
	Failure     string
	Freshness   Freshness
	// Base compares the selected branch with BaseHead: base updates
	// available (RemoteOnly) or local commits beyond the base (LocalOnly).
	Base Comparison
	// Publication compares the selected branch with PublicationHead -- or,
	// when that branch does not exist on the publication repository yet,
	// with BaseHead -- so LocalOnly counts the commits not yet published.
	Publication Comparison
	// Pending is a push whose outcome is not recorded yet; PushInFlight
	// reports that this process is sending it right now. A pending push
	// without PushInFlight was interrupted or failed uncertainly: it must be
	// verified (ReconcilePush) before another push.
	Pending      *PendingPush
	PushInFlight bool
	// PendingPullRequest is a pull request creation whose outcome is not
	// recorded yet; PullRequestInFlight reports it is being sent now.
	PendingPullRequest  *PendingPullRequest
	PullRequestInFlight bool
}

// Comparison is how a local branch's history relates to a remote one's.
// Known is false when there is nothing to compare with.
type Comparison struct {
	Known        bool
	Kind         RelationKind
	LocalOnly    int
	RemoteOnly   int
	LocalCapped  bool
	RemoteCapped bool
	MergeBase    string
}

// relationKey names one of a scenario's two comparisons: the selected
// branch against the base, or against its publication.
type relationKey struct {
	id   string
	kind string
}

// cachedRelation is the latest comparison of one kind and the commits it
// relates; a comparison of other commits replaces it.
type cachedRelation struct {
	local, remote string
	rel           domainvcs.Relation
}

// remoteStatus reads scenario id's remote state. The caller holds the
// scenario lock and passes the binding, the open store, and the heads of
// the base and selected branches.
func (s *Service) remoteStatus(ctx context.Context, id string, binding Binding, store domainvcs.Store, current CommitInfo) (*RemoteStatus, error) {
	state, err := s.repo().ReadRemoteState(ctx, id, binding.Instance, binding.Remote)
	if err != nil {
		return nil, err
	}
	rs := &RemoteStatus{
		VerifiedAt:   state.VerifiedAt,
		AttemptedAt:  state.AttemptedAt,
		Failure:      state.Failure,
		Pending:      state.Pending,
		PushInFlight: state.Pending != nil && s.pushInFlight(id),
		Freshness:    domainvcs.RemoteFreshness(state.VerifiedAt, state.Failure != "", s.now(), s.cfg.GitHub.RemoteStaleAfter),

		PendingPullRequest:  state.PendingPullRequest,
		PullRequestInFlight: state.PendingPullRequest != nil && s.pullRequestInFlight(id),
	}
	if rs.BaseHead, err = trackingHead(store, domainvcs.BaseRemote, binding.BaseBranch); err != nil {
		return nil, err
	}
	if binding.Remote.HasPublication() {
		if rs.PublicationHead, err = trackingHead(store, domainvcs.PublicationRemote, binding.SelectedBranch()); err != nil {
			return nil, err
		}
	}
	if rs.BaseHead != "" {
		if rs.Base, err = s.compare(relationKey{id, domainvcs.BaseRemote}, store, current.Hash, rs.BaseHead); err != nil {
			return nil, err
		}
	}
	if binding.Remote.HasPublication() {
		reference := rs.PublicationHead
		if reference == "" {
			reference = rs.BaseHead
		}
		if reference != "" {
			if rs.Publication, err = s.compare(relationKey{id, domainvcs.PublicationRemote}, store, current.Hash, reference); err != nil {
				return nil, err
			}
		}
	}
	return rs, nil
}

// trackingHead reads a remote-tracking reference, "" when absent.
func trackingHead(store domainvcs.Store, remote, branch string) (string, error) {
	h, err := store.RemoteRef(domainvcs.RemoteRefName(remote, branch))
	if errors.Is(err, domainvcs.ErrRefNotFound) {
		return "", nil
	}
	return h, err
}

// compare relates local to remote, reusing the latest comparison of the
// same kind when it related the same commits: the cache holds at most two
// entries per scenario. The caller holds the scenario lock.
func (s *Service) compare(key relationKey, store domainvcs.Store, local, remote string) (Comparison, error) {
	s.mu.Lock()
	cached, ok := s.relations[key]
	s.mu.Unlock()
	rel := cached.rel
	if !ok || cached.local != local || cached.remote != remote {
		var err error
		if rel, err = store.Relation(local, remote, s.cfg.VCS.HistoryPageSize); err != nil {
			return Comparison{}, err
		}
		s.mu.Lock()
		s.relations[key] = cachedRelation{local: local, remote: remote, rel: rel}
		s.mu.Unlock()
	}
	return Comparison{
		Known:        true,
		Kind:         domainvcs.Classify(rel),
		LocalOnly:    rel.AOnly,
		RemoteOnly:   rel.BOnly,
		LocalCapped:  rel.AOnlyCapped,
		RemoteCapped: rel.BOnlyCapped,
		MergeBase:    rel.MergeBase,
	}, nil
}

// updateRemoteState applies edit to scenario id's remote state. The caller
// holds the scenario lock.
func (s *Service) updateRemoteState(ctx context.Context, id string, binding Binding, edit func(*storage.RemoteState)) error {
	repo := s.repo()
	st, err := repo.ReadRemoteState(ctx, id, binding.Instance, binding.Remote)
	if err != nil {
		return err
	}
	edit(&st)
	return repo.WriteRemoteState(ctx, id, binding.Instance, binding.Remote, st)
}
