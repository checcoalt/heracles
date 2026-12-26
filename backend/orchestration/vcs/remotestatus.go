package vcs

import (
	"context"
	"errors"
	"time"

	domainvcs "heracles/backend/domain/vcs"
)

// RemoteStatus is a scenario's remote state as far as this installation
// knows it, read from the private storage and remote.json only: a status
// read never reaches the network, so it is offline-safe and says how old
// its knowledge is instead.
type RemoteStatus struct {
	// VerifiedAt is when the last fetch succeeded, FailedAt when a later one
	// failed (zero when none did).
	VerifiedAt time.Time
	FailedAt   time.Time
	Freshness  Freshness
	// Base compares the selected branch with the base branch of GitHub, Branch
	// with its own copy there, both as last seen; nil when GitHub has none.
	Base   *Comparison
	Branch *Comparison
}

// Comparison counts the commits only the selected branch has, and those only a
// branch of GitHub has.
type Comparison struct {
	LocalOnly  int
	RemoteOnly int
}

// relationKey names a comparison of a scenario's selected branch with a branch
// of GitHub.
type relationKey struct {
	id     string
	branch string
}

// cachedRelation is the latest comparison with a branch, and the commits it
// relates.
type cachedRelation struct {
	local, remote string
	rel           domainvcs.Relation
}

// remoteStaleAfter is how long a verified remote state is shown as current.
const remoteStaleAfter = 15 * time.Minute

// remoteStatus reads scenario id's remote state, with the selected branch of
// binding at commit head. The caller holds the scenario lock.
func (s *Service) remoteStatus(ctx context.Context, id string, binding Binding, store domainvcs.Store, head string) (*RemoteStatus, error) {
	state, err := s.repo().ReadRemoteState(ctx, id)
	if err != nil {
		return nil, err
	}
	rs := &RemoteStatus{
		VerifiedAt: state.VerifiedAt,
		FailedAt:   state.FailedAt,
		Freshness:  domainvcs.RemoteFreshness(state.VerifiedAt, state.FailedAt, s.now(), remoteStaleAfter),
	}
	compare := func(branch string) (*Comparison, error) {
		c, err := s.compare(id, store, head, branch)
		if errors.Is(err, domainvcs.ErrRefNotFound) {
			return nil, nil
		}
		return &Comparison{LocalOnly: c.rel.AOnly, RemoteOnly: c.rel.BOnly}, err
	}
	if rs.Base, err = compare(binding.BaseBranch); err != nil {
		return nil, err
	}
	rs.Branch, err = compare(binding.SelectedBranch())
	return rs, err
}

// compare relates commit local to branch of GitHub as last seen (ErrRefNotFound
// when it is not there), reusing the latest comparison with that branch while it
// relates the same commits. The caller holds the scenario lock.
func (s *Service) compare(id string, store domainvcs.Store, local, branch string) (cachedRelation, error) {
	remote, err := store.RemoteRef(domainvcs.RemoteRefName(branch))
	if err != nil {
		return cachedRelation{}, err
	}
	key := relationKey{id, branch}
	s.mu.Lock()
	c := s.relations[key]
	s.mu.Unlock()
	if c.local == local && c.remote == remote {
		return c, nil
	}
	rel, err := store.Relation(local, remote)
	if err != nil {
		return cachedRelation{}, repositoryError(err)
	}
	c = cachedRelation{local: local, remote: remote, rel: rel}
	s.mu.Lock()
	s.relations[key] = c
	s.mu.Unlock()
	return c, nil
}
