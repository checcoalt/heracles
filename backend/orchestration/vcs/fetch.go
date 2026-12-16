package vcs

import (
	"context"
	"fmt"
	"slices"

	"heracles/backend/domain/scenario/storage"
	domainvcs "heracles/backend/domain/vcs"
	"heracles/backend/logging"
)

// installFetched installs a fetch's packfile (when one came) and verifies
// every requested head's history is complete, stopping at known commits.
func installFetched(store domainvcs.Store, pack string, report domainvcs.FetchReport, known []string) error {
	if report.Pack {
		if err := store.InstallPack(pack); err != nil {
			return err
		}
	}
	tips := make([]string, 0, len(report.Heads))
	for _, h := range report.Heads {
		tips = append(tips, h)
	}
	if err := store.VerifyComplete(tips, known); err != nil {
		return repositoryError(err)
	}
	return nil
}

// fetchPlan is what one fetch asks of each repository, read under the lock.
type fetchPlan struct {
	binding Binding
	haves   []string
	// pulls are the downloads, one per repository however many branches,
	// or names for one branch, it is asked for.
	pulls []fetchPull
}

// fetchPull is one repository's part of a fetch: the branches downloaded
// from it. Which remote-tracking references each updates is trackingRefs'.
type fetchPull struct {
	repo     RemoteRepository
	branches []string
}

// trackingRefs names the remote-tracking references that record branch of
// repo: base/<branch> for the base repository's base branch, and
// publication/<branch> for the publication repository; both when the two
// repositories are one.
func trackingRefs(b Binding, repo RemoteRepository, branch string) []string {
	var refs []string
	if repo.ID == b.Remote.Base.ID && branch == b.BaseBranch {
		refs = append(refs, domainvcs.RemoteRefName(domainvcs.BaseRemote, branch))
	}
	if b.Remote.HasPublication() && repo.ID == b.Remote.Publication.ID {
		refs = append(refs, domainvcs.RemoteRefName(domainvcs.PublicationRemote, branch))
	}
	return refs
}

// addPull adds branch of repo to plan, grouped with the other branches
// asked of the same repository, each branch once.
func (p *fetchPlan) addPull(repo RemoteRepository, branch string) {
	for i := range p.pulls {
		if p.pulls[i].repo.ID != repo.ID {
			continue
		}
		if !slices.Contains(p.pulls[i].branches, branch) {
			p.pulls[i].branches = append(p.pulls[i].branches, branch)
		}
		return
	}
	p.pulls = append(p.pulls, fetchPull{repo: repo, branches: []string{branch}})
}

// FetchRemote downloads the base branch from the base repository and the
// selected branch from the publication repository, then updates the
// remote-tracking references, never the sources or a local branch. The
// download runs outside the lock; a failure is recorded in the remote state.
func (s *Service) FetchRemote(ctx context.Context, auth RemoteAuthorization, id string) (Status, error) {
	if err := s.requireRemotes(); err != nil {
		return Status{}, err
	}
	plan, err := s.planFetch(ctx, id, "")
	if err != nil {
		return Status{}, err
	}
	if err := s.runFetch(ctx, auth, id, plan); err != nil {
		return Status{}, err
	}
	return s.Status(ctx, id)
}

// planFetch reads, under the lock, what a fetch of scenario id needs. With
// onlyBranch set only that branch of the publication repository is fetched
// (a push verification).
func (s *Service) planFetch(ctx context.Context, id, onlyBranch string) (fetchPlan, error) {
	var plan fetchPlan
	_, err := s.sources.Read(ctx, id, func() error {
		binding, store, err := s.bound(ctx, id)
		if err != nil {
			return err
		}
		defer func() { _ = store.Close() }()
		if !binding.Remote.IsSet() {
			return fmt.Errorf("scenario %q: %w", id, ErrNotRemote)
		}
		if plan.haves, err = store.Tips(); err != nil {
			return err
		}
		plan.binding = binding
		r := binding.Remote
		if onlyBranch != "" {
			plan.addPull(r.Publication, onlyBranch)
			return nil
		}
		plan.addPull(r.Base, binding.BaseBranch)
		if r.HasPublication() {
			plan.addPull(r.Publication, binding.SelectedBranch())
		}
		return nil
	})
	return plan, err
}

// runFetch downloads what plan asks, outside the lock, then installs it
// under the lock after re-checking the scenario's instance and remote, and
// records the verification. Every failure is recorded as such.
func (s *Service) runFetch(ctx context.Context, auth RemoteAuthorization, id string, plan fetchPlan) error {
	logging.Trace(ctx, s.logger, "run fetch", "scenario_id", id, "pulls", len(plan.pulls))
	rctx, cancel := s.remoteContext(ctx, auth)
	defer cancel()
	incoming, err := s.repo().NewIncoming(ctx, id)
	if err != nil {
		return err
	}
	defer incoming.Discard()
	reports := make([]domainvcs.FetchReport, len(plan.pulls))
	packs := make([]string, len(plan.pulls))
	for i, pull := range plan.pulls {
		packs[i] = fmt.Sprintf("%s.%d", incoming.PackPath(), i)
		if reports[i], err = s.downloadPull(rctx, auth, plan, pull, packs[i]); err != nil {
			return s.recordFetchFailure(ctx, id, plan.binding, err)
		}
	}
	if err := rctx.Err(); err != nil {
		return s.recordFetchFailure(ctx, id, plan.binding, remoteFailure(rctx, auth, err))
	}
	_, err = s.sources.Read(ctx, id, func() error {
		return s.installPulls(ctx, id, plan, packs, reports)
	})
	if err != nil {
		// A pack that does not install or verify is a failed fetch too: the
		// status must not keep calling the previous verification current.
		return s.recordFetchFailure(ctx, id, plan.binding, err)
	}
	return nil
}

// downloadPull confirms pull's repository identity and downloads its
// branches into the packfile pack. The base branch missing from the base
// repository is ErrBranchNotFound.
func (s *Service) downloadPull(ctx context.Context, auth RemoteAuthorization, plan fetchPlan, pull fetchPull, pack string) (domainvcs.FetchReport, error) {
	if err := s.confirmIdentity(ctx, auth, pull.repo); err != nil {
		return domainvcs.FetchReport{}, err
	}
	report, err := withToken(ctx, auth, func(token string) (domainvcs.FetchReport, error) {
		r, err := s.remoteOf(pull.repo.Owner, pull.repo.Name, token)
		if err != nil {
			return domainvcs.FetchReport{}, err
		}
		return r.Fetch(ctx, pull.branches, plan.haves, pack, s.transferLimits())
	})
	if err != nil {
		return domainvcs.FetchReport{}, remoteFailure(ctx, auth, err)
	}
	b := plan.binding
	if pull.repo.ID == b.Remote.Base.ID && slices.Contains(pull.branches, b.BaseBranch) {
		if _, ok := report.Heads[b.BaseBranch]; !ok {
			return domainvcs.FetchReport{}, fmt.Errorf("the base branch %q is gone from the remote: %w", b.BaseBranch, ErrBranchNotFound)
		}
	}
	return report, nil
}

// installPulls installs every pull's packfile, then moves the
// remote-tracking references to the reported heads and records the
// verification. The caller holds the scenario lock.
func (s *Service) installPulls(ctx context.Context, id string, plan fetchPlan, packs []string, reports []domainvcs.FetchReport) error {
	binding, store, err := s.bound(ctx, id)
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()
	if binding.Instance != plan.binding.Instance || binding.Remote != plan.binding.Remote {
		return ErrBindingChanged
	}
	for i := range plan.pulls {
		if err := installFetched(store, packs[i], reports[i], plan.haves); err != nil {
			return err
		}
	}
	// The references move only once every pull's objects are in place.
	for i, pull := range plan.pulls {
		for _, b := range pull.branches {
			head, ok := reports[i].Heads[b]
			for _, name := range trackingRefs(binding, pull.repo, b) {
				if !ok {
					if err := store.RemoveRemoteRefs(name); err != nil {
						return err
					}
					continue
				}
				if err := store.SetRemoteRef(name, head); err != nil {
					return err
				}
			}
		}
	}
	now := s.now()
	return s.updateRemoteState(ctx, id, binding, func(st *storage.RemoteState) {
		st.VerifiedAt, st.AttemptedAt, st.Failure = now, now, ""
	})
}

// recordFetchFailure notes a failed fetch in the remote state -- when, and
// why -- and returns err. The note is best effort: the scenario may be gone,
// and a failure to note it must not hide err.
func (s *Service) recordFetchFailure(ctx context.Context, id string, binding Binding, err error) error {
	code := failureCode(err)
	recordCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.cfg.VCS.OperationTimeout)
	defer cancel()
	_, rerr := s.sources.Read(recordCtx, id, func() error {
		current, store, rerr := s.bound(recordCtx, id)
		if rerr != nil {
			return rerr
		}
		_ = store.Close()
		if current.Instance != binding.Instance || current.Remote != binding.Remote {
			return ErrBindingChanged
		}
		now := s.now()
		return s.updateRemoteState(recordCtx, id, current, func(st *storage.RemoteState) {
			st.AttemptedAt, st.Failure = now, code
		})
	})
	if rerr != nil {
		logging.FromContext(ctx, s.logger).Warn("could not record a failed fetch", "scenario_id", id, "failure", code, "error", rerr)
		return err
	}
	logging.FromContext(ctx, s.logger).Debug("fetch failure recorded", "scenario_id", id, "failure", code)
	return err
}
