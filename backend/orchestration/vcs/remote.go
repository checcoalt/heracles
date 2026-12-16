package vcs

import (
	"context"
	"errors"
	"fmt"

	domaingithub "heracles/backend/domain/github"
	"heracles/backend/domain/scenario/storage"
	domainvcs "heracles/backend/domain/vcs"
	"heracles/backend/logging"
)

// RemoteAuthorization is one remote operation's hold on the GitHub
// authorization of the browser session that asked for it
// (githubauth.Grant): its context ends with that authorization, and its
// tokens are refreshed through the session's own refresh. A token never
// leaves this package except toward the adapters.
type RemoteAuthorization interface {
	// Context ends when the authorization ends (logout, expiry, a required
	// re-authorization, shutdown).
	Context() context.Context
	// Err reports why the authorization no longer holds, nil while it does.
	Err() error
	// Token returns a usable access token.
	Token(ctx context.Context) (string, error)
	// Rejected reports a 401 to the last token: a single forced refresh,
	// then a required re-authorization.
	Rejected(ctx context.Context) (string, error)
	// Login is the GitHub account the authorization belongs to.
	Login() string
}

// RemoteVersionControl is the remote half of the surface the api layer
// serves.
type RemoteVersionControl interface {
	InspectRemoteRepository(ctx context.Context, auth RemoteAuthorization, owner, name string) (RemoteRepositoryInfo, error)
	ListRemoteScenarios(ctx context.Context, auth RemoteAuthorization, owner, name, branch string) (RemoteScenarioList, error)
	ImportRemoteScenario(ctx context.Context, auth RemoteAuthorization, req RemoteImportRequest) (LinkResult, error)
	LinkRemoteScenario(ctx context.Context, auth RemoteAuthorization, id, expectedRevision string, req RemoteLinkRequest) (LinkResult, error)
	SetPublication(ctx context.Context, auth RemoteAuthorization, id, expectedBinding, owner, name string) (Binding, error)
	FetchRemote(ctx context.Context, auth RemoteAuthorization, id string) (Status, error)
	PreviewPush(ctx context.Context, auth RemoteAuthorization, id string) (PushPreview, error)
	Push(ctx context.Context, auth RemoteAuthorization, id string, req PushRequest) (PushResult, error)
	ReconcilePush(ctx context.Context, auth RemoteAuthorization, id string) (PushResult, error)
	Pull(ctx context.Context, id string, req UpdateRequest) (UpdateResult, error)
	UpdateFromBase(ctx context.Context, id string, req UpdateRequest) (UpdateResult, error)
	PreviewPullRequest(ctx context.Context, auth RemoteAuthorization, id string) (PullRequestPreview, error)
	CreatePullRequest(ctx context.Context, auth RemoteAuthorization, id string, req PullRequestRequest) (PullRequestResult, error)
	ReconcilePullRequest(ctx context.Context, auth RemoteAuthorization, id string) (PullRequestResult, error)
}

// RemoteRepositoryInfo is what InspectRemoteRepository reads of a GitHub
// repository.
type RemoteRepositoryInfo struct {
	Repository domaingithub.Repository
	// Branches are the branches a fetch would see.
	Branches []Ref
}

// RemoteScenarioList is the scenarios committed on a remote branch.
type RemoteScenarioList struct {
	Paths []string
	// Truncated reports that GitHub cut the tree listing: a scenario path
	// may still be named explicitly.
	Truncated bool
}

// RemoteImportRequest names what ImportRemoteScenario brings in.
type RemoteImportRequest struct {
	Owner, Name  string
	Branch       string
	ScenarioPath string
	ScenarioID   string
	// PublicationOwner and PublicationName name the publication repository,
	// both empty to choose it later.
	PublicationOwner, PublicationName string
	// Replacement confirms the existing local instance before overwriting it.
	Replacement *ImportReplacement
}

// RemoteLinkRequest names the GitHub repository a local scenario is linked
// to.
type RemoteLinkRequest struct {
	Owner, Name  string
	Branch       string
	ScenarioPath string
}

// remoteContext bounds ctx by the configured remote timeout and ends it with
// the authorization.
func (s *Service) remoteContext(ctx context.Context, auth RemoteAuthorization) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(ctx, s.cfg.GitHub.RemoteOperationTimeout)
	stop := context.AfterFunc(auth.Context(), cancel)
	return ctx, func() {
		stop()
		cancel()
	}
}

// transferLimits are the configured bounds of one remote transfer.
func (s *Service) transferLimits() domainvcs.TransferLimits {
	g := s.cfg.GitHub
	return domainvcs.TransferLimits{MaxBytes: g.FetchMaxBytes, MaxObjects: g.FetchMaxObjects, MaxObjectBytes: g.ObjectMaxBytes, MaxMessageBytes: g.RemoteMessageMaxBytes}
}

// pushLimits are the configured bounds of one push.
func (s *Service) pushLimits() domainvcs.TransferLimits {
	l := s.transferLimits()
	l.MaxBytes = s.cfg.GitHub.PushMaxBytes
	return l
}

// requireRemotes refuses a remote operation when no GitHub client exists.
func (s *Service) requireRemotes() error {
	if s.repos == nil {
		return fmt.Errorf("%w: the GitHub integration is not enabled", ErrRemoteUnavailable)
	}
	return nil
}

// withToken runs call with the authorization's token; a 401 triggers one
// forced refresh and retry, and a second 401 ends the authorization.
func withToken[T any](ctx context.Context, auth RemoteAuthorization, call func(token string) (T, error)) (T, error) {
	var zero T
	token, err := auth.Token(ctx)
	if err != nil {
		return zero, err
	}
	v, err := call(token)
	if !unauthorized(err) {
		return v, err
	}
	if token, err = auth.Rejected(ctx); err != nil {
		return zero, err
	}
	v, err = call(token)
	if unauthorized(err) {
		// The refreshed token was refused too: the authorization is spent.
		if _, rerr := auth.Rejected(ctx); rerr != nil {
			return zero, rerr
		}
		return zero, err
	}
	return v, err
}

// unauthorized reports a 401 from either GitHub client.
func unauthorized(err error) bool {
	return errors.Is(err, domainvcs.ErrRemoteUnauthorized) || errors.Is(err, domaingithub.ErrUnauthorized)
}

// remoteFailure maps a remote error onto this package's errors. An ended
// authorization reports why it ended; the caller's own cancellation stays.
func remoteFailure(ctx context.Context, auth RemoteAuthorization, err error) error {
	var rl *domaingithub.RateLimitError
	var rejected *domainvcs.PushRejectedError
	switch {
	case err == nil:
		return nil
	case errors.Is(err, domainvcs.ErrOutcomeUnknown), errors.Is(err, ErrPushUncertain):
		// Checked first: a push already sent stays uncertain whatever ended
		// the call afterwards, the authorization included.
		return ErrPushUncertain
	case auth != nil && auth.Err() != nil:
		return auth.Err()
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return err
	case errors.As(err, &rl):
		return &RemoteRateLimitedError{RetryAfter: rl.RetryAfter}
	case errors.As(err, &rejected):
		if domaingithub.ProtectedBranchRefusal(rejected.Reason) {
			return fmt.Errorf("%w: %s", ErrBranchProtected, rejected.Reason)
		}
		return fmt.Errorf("%w: %s", ErrPushRejected, rejected.Reason)
	case errors.Is(err, domainvcs.ErrRemoteChanged):
		return fmt.Errorf("%w: %w", ErrRemoteChanged, err)
	case errors.Is(err, domainvcs.ErrNotFastForward):
		return fmt.Errorf("%w: %w", ErrDiverged, err)
	case errors.Is(err, domaingithub.ErrInvalidRepositoryName):
		return fmt.Errorf("%w: %w", ErrInvalidRemoteName, err)
	case errors.Is(err, domaingithub.ErrInvalidBranchName):
		return fmt.Errorf("%w: %w", domainvcs.ErrInvalidBranchName, err)
	case errors.Is(err, domaingithub.ErrNotFound), errors.Is(err, domainvcs.ErrRemoteNotFound):
		return ErrRemoteNotFound
	case errors.Is(err, domaingithub.ErrForbidden), errors.Is(err, domainvcs.ErrRemoteForbidden):
		return ErrRemoteAccessDenied
	case errors.Is(err, domaingithub.ErrMoved), errors.Is(err, domainvcs.ErrRemoteMoved):
		return ErrRemoteMoved
	case errors.Is(err, domainvcs.ErrLimitExceeded):
		return fmt.Errorf("%w: %w", ErrLimitExceeded, err)
	case errors.Is(err, domainvcs.ErrIncompleteHistory):
		return fmt.Errorf("%w: %w", ErrRepositoryUnsupported, err)
	case errors.Is(err, domaingithub.ErrUnavailable), errors.Is(err, domaingithub.ErrInvalidResponse),
		errors.Is(err, domainvcs.ErrRemoteUnavailable), errors.Is(err, domainvcs.ErrRemoteProtocol), errors.Is(err, domaingithub.ErrGitHostRefused):
		return fmt.Errorf("%w: %w", ErrRemoteUnavailable, err)
	default:
		return err
	}
}

// failureCode is the short reason a failed fetch records in remote.json.
func failureCode(err error) string {
	var rl *RemoteRateLimitedError
	switch {
	case errors.As(err, &rl):
		return "rate-limited"
	case errors.Is(err, ErrRemoteNotFound):
		return "not-found"
	case errors.Is(err, ErrRemoteAccessDenied):
		return "access-denied"
	case errors.Is(err, ErrRemoteMoved):
		return "moved"
	case errors.Is(err, ErrLimitExceeded):
		return "limit-exceeded"
	case errors.Is(err, ErrRepositoryUnsupported):
		return "incomplete"
	case errors.Is(err, ErrBranchNotFound):
		return "branch-not-found"
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return "interrupted"
	case errors.Is(err, ErrRemoteUnavailable):
		return "unavailable"
	default:
		return "failed"
	}
}

// remoteOf opens owner/name with token.
func (s *Service) remoteOf(owner, name, token string) (domainvcs.Remote, error) {
	url, err := domaingithub.GitURL(owner, name)
	if err != nil {
		return nil, err
	}
	return s.opener.Remote(url, token), nil
}

// lookupRepository reads owner/name from GitHub under auth.
func (s *Service) lookupRepository(ctx context.Context, auth RemoteAuthorization, owner, name string) (domaingithub.Repository, error) {
	if err := domaingithub.ValidateRepositoryName(owner, name); err != nil {
		return domaingithub.Repository{}, fmt.Errorf("%w: %w", ErrInvalidRemoteName, err)
	}
	repo, err := withToken(ctx, auth, func(token string) (domaingithub.Repository, error) {
		return s.repos.GetRepository(ctx, token, owner, name)
	})
	return repo, remoteFailure(ctx, auth, err)
}

// confirmIdentity checks that owner/name on GitHub still has the numeric id
// the binding recorded, so a name reused by another repository never
// receives the scenario's fetches or pushes.
func (s *Service) confirmIdentity(ctx context.Context, auth RemoteAuthorization, want RemoteRepository) error {
	repo, err := s.lookupRepository(ctx, auth, want.Owner, want.Name)
	if err != nil {
		return err
	}
	if repo.ID != want.ID {
		return fmt.Errorf("%s/%s is now repository %d, not the linked %d: %w", want.Owner, want.Name, repo.ID, want.ID, ErrRemoteMoved)
	}
	return nil
}

// InspectRemoteRepository reads a GitHub repository's identity, fork
// network, state, the account's role permissions, and its branches.
func (s *Service) InspectRemoteRepository(ctx context.Context, auth RemoteAuthorization, owner, name string) (RemoteRepositoryInfo, error) {
	if err := s.requireRemotes(); err != nil {
		return RemoteRepositoryInfo{}, err
	}
	ctx, cancel := s.remoteContext(ctx, auth)
	defer cancel()
	repo, err := s.lookupRepository(ctx, auth, owner, name)
	if err != nil {
		return RemoteRepositoryInfo{}, err
	}
	branches, err := withToken(ctx, auth, func(token string) ([]Ref, error) {
		r, err := s.remoteOf(repo.Owner, repo.Name, token)
		if err != nil {
			return nil, err
		}
		return r.Branches(ctx, s.transferLimits())
	})
	if err != nil {
		return RemoteRepositoryInfo{}, remoteFailure(ctx, auth, err)
	}
	return RemoteRepositoryInfo{Repository: repo, Branches: branches}, nil
}

// ListRemoteScenarios lists the scenarios committed on branch of a GitHub
// repository, from the branch's tree listing; nothing is downloaded.
func (s *Service) ListRemoteScenarios(ctx context.Context, auth RemoteAuthorization, owner, name, branch string) (RemoteScenarioList, error) {
	if err := s.requireRemotes(); err != nil {
		return RemoteScenarioList{}, err
	}
	if err := s.validateBranch(branch); err != nil {
		return RemoteScenarioList{}, err
	}
	if err := domaingithub.ValidateRepositoryName(owner, name); err != nil {
		return RemoteScenarioList{}, fmt.Errorf("%w: %w", ErrInvalidRemoteName, err)
	}
	ctx, cancel := s.remoteContext(ctx, auth)
	defer cancel()
	tree, err := withToken(ctx, auth, func(token string) (domaingithub.Tree, error) {
		return s.repos.GetTree(ctx, token, owner, name, branch, s.cfg.GitHub.ListingMaxBytes)
	})
	if err != nil {
		return RemoteScenarioList{}, remoteFailure(ctx, auth, err)
	}
	entries := make([]domainvcs.TreeEntry, 0, len(tree.Entries))
	for _, e := range tree.Entries {
		if e.Type == "blob" {
			entries = append(entries, domainvcs.TreeEntry{Path: e.Path})
		}
	}
	return RemoteScenarioList{Paths: domainvcs.ScenarioPaths(entries), Truncated: tree.Truncated}, nil
}

// remoteIdentity converts a verified GitHub repository.
func remoteIdentity(r domaingithub.Repository) RemoteRepository {
	return RemoteRepository{ID: r.ID, Owner: r.Owner, Name: r.Name}
}

// fetchInto fetches branch's history from base into a new private store at
// storeDir through packfile pack, and creates the local branch and its base
// remote-tracking reference. It returns the open store and the head.
func (s *Service) fetchInto(ctx context.Context, auth RemoteAuthorization, base RemoteRepository, branch, storeDir, pack string) (domainvcs.Store, string, error) {
	logging.Trace(ctx, s.logger, "fetch", "repository", base.Owner+"/"+base.Name, "branch", branch)
	report, err := withToken(ctx, auth, func(token string) (domainvcs.FetchReport, error) {
		r, err := s.remoteOf(base.Owner, base.Name, token)
		if err != nil {
			return domainvcs.FetchReport{}, err
		}
		return r.Fetch(ctx, []string{branch}, nil, pack, s.transferLimits())
	})
	if err != nil {
		return nil, "", remoteFailure(ctx, auth, err)
	}
	head, ok := report.Heads[branch]
	if !ok {
		return nil, "", fmt.Errorf("remote branch %q: %w", branch, ErrBranchNotFound)
	}
	store, err := s.opener.Init(ctx, storeDir)
	if err != nil {
		return nil, "", err
	}
	if err := installFetched(store, pack, report, nil); err != nil {
		_ = store.Close()
		return nil, "", err
	}
	if err := store.CreateBranch(branch, head); err != nil {
		_ = store.Close()
		return nil, "", err
	}
	if err := store.SetRemoteRef(domainvcs.RemoteRefName(domainvcs.BaseRemote, branch), head); err != nil {
		_ = store.Close()
		return nil, "", err
	}
	return store, head, nil
}

// ImportRemoteScenario creates scenario ScenarioID from Branch of a GitHub
// repository, fetched into new private storage (see importScenario). A
// named publication repository must be the base or a fork in its network.
func (s *Service) ImportRemoteScenario(ctx context.Context, auth RemoteAuthorization, req RemoteImportRequest) (LinkResult, error) {
	if err := s.requireRemotes(); err != nil {
		return LinkResult{}, err
	}
	ctx, cancel := s.remoteContext(ctx, auth)
	defer cancel()
	return s.importScenario(ctx, req.ScenarioID, req.ScenarioPath, req.Branch, req.Replacement, func(ctx context.Context, staging *storage.ImportStaging) (domainvcs.Store, string, Binding, storage.RemoteState, error) {
		remote, err := s.verifyRemote(ctx, auth, req.Owner, req.Name, req.PublicationOwner, req.PublicationName)
		if err != nil {
			return nil, "", Binding{}, storage.RemoteState{}, err
		}
		pack, err := staging.PackPath()
		if err != nil {
			return nil, "", Binding{}, storage.RemoteState{}, err
		}
		store, head, err := s.fetchInto(ctx, auth, remote.Base, req.Branch, staging.RepositoryDir(), pack)
		if err != nil {
			return nil, "", Binding{}, storage.RemoteState{}, err
		}
		now := s.now()
		return store, head, Binding{Remote: remote}, storage.RemoteState{VerifiedAt: now, AttemptedAt: now}, nil
	}, func(err error) error { return remoteFailure(ctx, auth, err) })
}

// verifyRemote reads the base repository, and the publication repository
// when one is named, and returns the remote identity they make, refusing a
// publication outside the base's fork network.
func (s *Service) verifyRemote(ctx context.Context, auth RemoteAuthorization, owner, name, pubOwner, pubName string) (Remote, error) {
	base, err := s.lookupRepository(ctx, auth, owner, name)
	if err != nil {
		return Remote{}, err
	}
	remote := Remote{Provider: storage.RemoteProvider, Base: remoteIdentity(base)}
	if pubOwner == "" && pubName == "" {
		return remote, nil
	}
	pub, err := s.lookupRepository(ctx, auth, pubOwner, pubName)
	if err != nil {
		return Remote{}, err
	}
	if !domaingithub.CanPublishFor(base, pub) {
		return Remote{}, fmt.Errorf("%w: %s/%s is not %s/%s nor a fork of its network", ErrPublicationInvalid, pub.Owner, pub.Name, base.Owner, base.Name)
	}
	remote.Publication = remoteIdentity(pub)
	return remote, nil
}

// LinkRemoteScenario links existing scenario id to Branch of a GitHub
// repository at ScenarioPath (see link).
func (s *Service) LinkRemoteScenario(ctx context.Context, auth RemoteAuthorization, id, expectedRevision string, req RemoteLinkRequest) (LinkResult, error) {
	if err := s.requireRemotes(); err != nil {
		return LinkResult{}, err
	}
	ctx, cancel := s.remoteContext(ctx, auth)
	defer cancel()
	var remote Remote
	result, err := s.link(ctx, id, expectedRevision, req.ScenarioPath, req.Branch, func(ctx context.Context, staging *storage.LinkStaging) (domainvcs.Store, string, Binding, error) {
		var err error
		if remote, err = s.verifyRemote(ctx, auth, req.Owner, req.Name, "", ""); err != nil {
			return nil, "", Binding{}, err
		}
		store, head, err := s.fetchInto(ctx, auth, remote.Base, req.Branch, staging.RepositoryDir(), staging.PackPath())
		return store, head, Binding{Remote: remote}, err
	})
	if err != nil {
		return LinkResult{}, remoteFailure(ctx, auth, err)
	}
	return result, nil
}

// SetPublication sets the repository the selected branch is pushed to: the
// base or an existing fork in its network. It requires expectedBinding and
// no pending remote operation, and drops the previous publication's
// remote-tracking references.
func (s *Service) SetPublication(ctx context.Context, auth RemoteAuthorization, id, expectedBinding, owner, name string) (Binding, error) {
	if err := s.requireRemotes(); err != nil {
		return Binding{}, err
	}
	binding, err := s.readRemoteBinding(ctx, id)
	if err != nil {
		return Binding{}, err
	}
	rctx, cancel := s.remoteContext(ctx, auth)
	defer cancel()
	remote, err := s.verifyRemote(rctx, auth, binding.Remote.Base.Owner, binding.Remote.Base.Name, owner, name)
	if err != nil {
		return Binding{}, err
	}
	if remote.Base.ID != binding.Remote.Base.ID {
		return Binding{}, fmt.Errorf("%w: the base repository is no longer the one linked", ErrRemoteMoved)
	}
	var written Binding
	_, err = s.sources.Read(ctx, id, func() error {
		current, store, err := s.bound(ctx, id)
		if err != nil {
			return err
		}
		defer func() { _ = store.Close() }()
		if err := checkBinding(current, expectedBinding); err != nil {
			return err
		}
		if current.Remote.Base.ID != remote.Base.ID {
			return ErrBindingChanged
		}
		state, err := s.repo().ReadRemoteState(ctx, id, current.Instance, current.Remote)
		if err != nil {
			return err
		}
		// A push or pull request creation still to verify needs the
		// publication it was recorded against.
		switch {
		case state.Pending != nil:
			return ErrPushPending
		case state.PendingPullRequest != nil:
			return ErrPullRequestPending
		}
		if err := store.RemoveRemoteRefs(domainvcs.PublicationRemote); err != nil {
			return err
		}
		current.Remote.Publication = remote.Publication
		written, err = s.repo().WriteBinding(ctx, id, current)
		return err
	})
	if err != nil {
		return Binding{}, err
	}
	return written, nil
}

// readRemoteBinding reads scenario id's binding and requires a remote.
func (s *Service) readRemoteBinding(ctx context.Context, id string) (Binding, error) {
	var binding Binding
	_, err := s.sources.Read(ctx, id, func() error {
		b, store, err := s.bound(ctx, id)
		if err != nil {
			return err
		}
		_ = store.Close()
		binding = b
		return nil
	})
	if err != nil {
		return Binding{}, err
	}
	if !binding.Remote.IsSet() {
		return Binding{}, fmt.Errorf("scenario %q: %w", id, ErrNotRemote)
	}
	return binding, nil
}

// requirePublication refuses a binding without a remote (ErrNotRemote) or
// without a publication repository (ErrPublicationRequired).
func requirePublication(id string, b Binding) error {
	switch {
	case !b.Remote.IsSet():
		return fmt.Errorf("scenario %q: %w", id, ErrNotRemote)
	case !b.Remote.HasPublication():
		return ErrPublicationRequired
	}
	return nil
}
