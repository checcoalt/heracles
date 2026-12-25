package vcs

import (
	"context"
	"errors"
	"fmt"
	"io/fs"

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

// download fetches branches of repo into the packfile pack, but for the history
// haves reach. The repository must have required (ErrBranchNotFound).
func (s *Service) download(ctx context.Context, auth RemoteAuthorization, repo RemoteRepository, required string, branches, haves []string, pack string) (domainvcs.FetchReport, error) {
	logging.Trace(ctx, s.logger, "download", "repository", repo.Owner+"/"+repo.Name, "branches", branches)
	report, err := withGit(ctx, s, auth, repo, func(r domainvcs.Remote) (domainvcs.FetchReport, error) {
		return r.Fetch(ctx, branches, haves, pack, s.transferLimits())
	})
	if err != nil {
		return domainvcs.FetchReport{}, err
	}
	if _, ok := report.Heads[required]; !ok {
		return domainvcs.FetchReport{}, fmt.Errorf("branch %q of %s/%s: %w", required, repo.Owner, repo.Name, ErrBranchNotFound)
	}
	return report, nil
}

// FetchRemote downloads what GitHub has of every local branch and records it in
// the remote-tracking references, never in the sources or a local branch. The
// download runs without the scenario lock.
func (s *Service) FetchRemote(ctx context.Context, auth RemoteAuthorization, id string) error {
	var binding Binding
	var branches, haves []string
	var before map[string]string
	err := s.withRemote(ctx, id, func(b Binding, store domainvcs.Store) error {
		refs, err := store.Branches()
		if err != nil {
			return err
		}
		for _, ref := range refs {
			branches = append(branches, ref.Name)
		}
		binding = b
		if before, err = store.RemoteRefs(); err != nil {
			return err
		}
		haves, err = store.Tips()
		return err
	})
	if err != nil {
		return err
	}
	pack, remove, err := s.repo().NewFetchPack(ctx, id)
	if err != nil {
		return err
	}
	defer remove()
	var report domainvcs.FetchReport
	err = s.onGitHub(ctx, auth, func(ctx context.Context) error {
		err := s.confirmIdentity(ctx, auth, binding.Remote)
		if err == nil {
			report, err = s.download(ctx, auth, binding.Remote, binding.BaseBranch, branches, haves, pack)
		}
		return err
	})
	if err == nil {
		err = s.installFetch(ctx, id, binding, branches, before, haves, pack, report)
	}
	if err != nil {
		s.noteFailedFetch(ctx, auth, id, binding, err)
	}
	return err
}

// installFetch installs the packfile of a fetch, then moves the remote-tracking
// references of branches to the reported heads, those of the branches GitHub
// lacks removed, and records the verification. One that is not as in before, the
// references when the fetch began, stays: a push recorded it since. A scenario linked elsewhere since
// binding was read is ErrBindingChanged.
func (s *Service) installFetch(ctx context.Context, id string, binding Binding, branches []string, before map[string]string, haves []string, pack string, report domainvcs.FetchReport) error {
	return s.withStore(ctx, id, func(current Binding, store domainvcs.Store) error {
		if !sameRemote(current, binding) {
			return ErrBindingChanged
		}
		if err := installFetched(store, pack, report, haves); err != nil {
			return err
		}
		refs, err := store.RemoteRefs()
		if err != nil {
			return err
		}
		for _, branch := range branches {
			name := domainvcs.RemoteRefName(branch)
			if refs[name] != before[name] {
				continue
			}
			if head, ok := report.Heads[branch]; ok {
				err = store.SetRemoteRef(name, head)
			} else {
				err = store.RemoveRemoteRef(name)
			}
			if err != nil {
				return err
			}
		}
		return s.repo().WriteRemoteState(ctx, id, storage.RemoteState{VerifiedAt: s.now()})
	})
}

// noteFailedFetch records when a fetch failed with err, unless err says nothing
// of GitHub: the caller left, the authorization ended, or this host failed.
func (s *Service) noteFailedFetch(ctx context.Context, auth RemoteAuthorization, id string, binding Binding, err error) {
	var local *fs.PathError
	if ctx.Err() != nil || auth.Err() != nil || errors.Is(err, ErrBindingChanged) || errors.As(err, &local) {
		return
	}
	noteErr := s.withStore(ctx, id, func(current Binding, _ domainvcs.Store) error {
		if !sameRemote(current, binding) {
			return nil
		}
		state, err := s.repo().ReadRemoteState(ctx, id)
		if err != nil {
			return err
		}
		state.FailedAt = s.now()
		return s.repo().WriteRemoteState(ctx, id, state)
	})
	if noteErr != nil {
		logging.FromContext(ctx, s.logger).Warn("could not record a failed fetch", "scenario_id", id, "failure", err, "error", noteErr)
	}
}
