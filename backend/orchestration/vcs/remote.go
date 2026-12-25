package vcs

import (
	"context"
	"errors"
	"fmt"
	"strings"

	domaingithub "heracles/backend/domain/github"
	"heracles/backend/domain/scenario/storage"
	domainvcs "heracles/backend/domain/vcs"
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
	ImportRemoteScenario(ctx context.Context, auth RemoteAuthorization, req RemoteImportRequest) (BindingResult, error)
	LinkRemoteScenario(ctx context.Context, auth RemoteAuthorization, id, expectedRevision string, req RemoteLinkRequest) (BindingResult, error)
	FetchRemote(ctx context.Context, auth RemoteAuthorization, id string) error
	Push(ctx context.Context, auth RemoteAuthorization, id, expectedBinding, expectedHead string) error
	UpdateBranch(ctx context.Context, id, expectedRevision, expectedBinding, source string) (UpdateResult, error)
	PreviewPullRequest(ctx context.Context, auth RemoteAuthorization, id string) (PullRequestPreview, error)
	CreatePullRequest(ctx context.Context, auth RemoteAuthorization, id string, req PullRequestRequest) (PullRequestResult, error)
}

// RemoteRepositoryInfo is what InspectRemoteRepository reads of a GitHub
// repository.
type RemoteRepositoryInfo struct {
	// Owner and Name are spelled as GitHub does.
	Owner, Name   string
	DefaultBranch string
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
	// Replacement confirms the existing local instance, which goes to the trash.
	Replacement *ImportReplacement
}

// RemoteLinkRequest names the GitHub repository a local scenario is linked
// to.
type RemoteLinkRequest struct {
	Owner, Name  string
	Branch       string
	ScenarioPath string
}

// onGitHub runs call, the part of a remote operation that reaches GitHub, within
// the configured timeout and no longer than the authorization, and maps its
// failure (remoteFailure).
func (s *Service) onGitHub(ctx context.Context, auth RemoteAuthorization, call func(ctx context.Context) error) error {
	callCtx, cancel := context.WithTimeout(ctx, s.cfg.GitHub.RemoteOperationTimeout)
	defer cancel()
	defer context.AfterFunc(auth.Context(), cancel)()
	return remoteFailure(ctx, auth, call(callCtx))
}

// transferLimits are the configured bounds of one remote transfer.
func (s *Service) transferLimits() domainvcs.TransferLimits {
	g := s.cfg.GitHub
	return domainvcs.TransferLimits{MaxBytes: g.FetchMaxBytes, MaxPushBytes: g.PushMaxBytes, MaxObjects: g.FetchMaxObjects, MaxObjectBytes: g.ObjectMaxBytes, MaxMessageBytes: g.RemoteMessageMaxBytes}
}

// withGit runs call on the Git endpoint of repo, with the authorization's token
// (withToken).
func withGit[T any](ctx context.Context, s *Service, auth RemoteAuthorization, repo RemoteRepository, call func(domainvcs.Remote) (T, error)) (T, error) {
	return withToken(ctx, auth, func(token string) (T, error) {
		url, err := domaingithub.GitURL(repo.Owner, repo.Name)
		if err != nil {
			var zero T
			return zero, err
		}
		return call(s.opener.Remote(url, token))
	})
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
	if v, err = call(token); unauthorized(err) {
		// The refreshed token was refused too: the authorization is spent.
		_, err = auth.Rejected(ctx)
	}
	return v, err
}

// unauthorized reports a 401 from either GitHub client.
func unauthorized(err error) bool {
	return errors.Is(err, domainvcs.ErrRemoteUnauthorized) || errors.Is(err, domaingithub.ErrUnauthorized)
}

// remoteFailure maps the error of an operation called with ctx onto this
// package's errors. An ended authorization reports why it ended; the caller's
// own cancellation stays.
func remoteFailure(ctx context.Context, auth RemoteAuthorization, err error) error {
	var rl *domaingithub.RateLimitError
	var rejected *domainvcs.PushRejectedError
	var refused *domaingithub.ValidationError
	switch {
	case err == nil:
		return nil
	case errors.Is(err, ErrPushUncertain):
		// Checked first: what was sent stays uncertain whatever ended the call
		// afterwards, the authorization included.
		return err
	case errors.Is(err, domaingithub.ErrOutcomeUnknown):
		return fmt.Errorf("%w: %w", ErrPullRequestUncertain, err)
	case auth.Err() != nil:
		return auth.Err()
	case ctx.Err() == nil && (errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)):
		return fmt.Errorf("%w: the operation timed out", ErrRemoteUnavailable)
	case errors.As(err, &refused):
		return fmt.Errorf("%w: %s", ErrPullRequestRejected, strings.Join(refused.Messages, "; "))
	case errors.As(err, &rl):
		return fmt.Errorf("%w; retry after %s", ErrRemoteRateLimited, rl.RetryAfter)
	case errors.As(err, &rejected):
		if domaingithub.ProtectedBranchRefusal(rejected.Reason) {
			return fmt.Errorf("%w: %s", ErrBranchProtected, rejected.Reason)
		}
		return fmt.Errorf("%w: %s", ErrPushRejected, rejected.Reason)
	case errors.Is(err, domaingithub.ErrInvalidRepositoryName):
		return fmt.Errorf("%w: %w", ErrInvalidRemoteName, err)
	case errors.Is(err, domaingithub.ErrNotFound), errors.Is(err, domainvcs.ErrRemoteNotFound):
		return ErrRemoteNotFound
	case errors.Is(err, domaingithub.ErrForbidden), errors.Is(err, domainvcs.ErrRemoteForbidden):
		return ErrRemoteAccessDenied
	case errors.Is(err, domaingithub.ErrMoved), errors.Is(err, domainvcs.ErrRemoteMoved):
		return ErrRemoteMoved
	case errors.Is(err, domaingithub.ErrUnavailable), errors.Is(err, domaingithub.ErrInvalidResponse),
		errors.Is(err, domainvcs.ErrRemoteUnavailable), errors.Is(err, domainvcs.ErrRemoteProtocol), errors.Is(err, domaingithub.ErrGitHostRefused):
		return fmt.Errorf("%w: %w", ErrRemoteUnavailable, err)
	default:
		return err
	}
}

// lookupRepository reads owner/name from GitHub under auth.
func (s *Service) lookupRepository(ctx context.Context, auth RemoteAuthorization, owner, name string) (domaingithub.Repository, error) {
	return withToken(ctx, auth, func(token string) (domaingithub.Repository, error) {
		return s.repos.GetRepository(ctx, token, owner, name)
	})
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

// InspectRemoteRepository reads a GitHub repository's default branch and
// branches, none for an empty one.
func (s *Service) InspectRemoteRepository(ctx context.Context, auth RemoteAuthorization, owner, name string) (RemoteRepositoryInfo, error) {
	var info RemoteRepositoryInfo
	err := s.onGitHub(ctx, auth, func(ctx context.Context) error {
		repo, err := s.lookupRepository(ctx, auth, owner, name)
		if err != nil {
			return err
		}
		info = RemoteRepositoryInfo{Owner: repo.Owner, Name: repo.Name, DefaultBranch: repo.DefaultBranch}
		info.Branches, err = withGit(ctx, s, auth, RemoteRepository(repo.RepositoryRef), func(r domainvcs.Remote) ([]Ref, error) {
			return r.Branches(ctx, s.transferLimits())
		})
		return err
	})
	return info, err
}

// ListRemoteScenarios lists the scenarios committed on branch of a GitHub
// repository, from the branch's tree listing; nothing is downloaded.
func (s *Service) ListRemoteScenarios(ctx context.Context, auth RemoteAuthorization, owner, name, branch string) (RemoteScenarioList, error) {
	if err := s.validateBranch(branch); err != nil {
		return RemoteScenarioList{}, err
	}
	var tree domaingithub.Tree
	err := s.onGitHub(ctx, auth, func(ctx context.Context) error {
		var err error
		tree, err = withToken(ctx, auth, func(token string) (domaingithub.Tree, error) {
			return s.repos.GetTree(ctx, token, owner, name, branch)
		})
		return err
	})
	return RemoteScenarioList{Paths: domainvcs.ScenarioPaths(tree.Files), Truncated: tree.Truncated}, err
}

// remoteHistory downloads branch of the GitHub repository owner/name, whose head
// becomes its remote-tracking reference.
func (s *Service) remoteHistory(auth RemoteAuthorization, owner, name, branch string) historySource {
	return func(ctx context.Context, area storage.GitArea) (history, error) {
		repo, err := s.lookupRepository(ctx, auth, owner, name)
		if err != nil {
			return history{}, err
		}
		remote := RemoteRepository(repo.RepositoryRef)
		report, err := s.download(ctx, auth, remote, branch, []string{branch}, nil, area.PackPath())
		if err != nil {
			return history{}, err
		}
		store, err := s.opener.Init(ctx, area.RepositoryDir())
		if err != nil {
			return history{}, err
		}
		head := report.Heads[branch]
		if err = installFetched(store, area.PackPath(), report, nil); err == nil {
			err = store.CreateBranch(branch, head)
		}
		if err == nil {
			err = store.SetRemoteRef(domainvcs.RemoteRefName(branch), head)
		}
		if err != nil {
			return history{}, errors.Join(err, store.Close())
		}
		return history{store: store, head: head, remote: remote}, nil
	}
}

// ImportRemoteScenario creates scenario ScenarioID from Branch of a GitHub
// repository, fetched into new private storage, or with Replacement replaces the
// existing one (see importScenario).
func (s *Service) ImportRemoteScenario(ctx context.Context, auth RemoteAuthorization, req RemoteImportRequest) (BindingResult, error) {
	var result BindingResult
	err := s.onGitHub(ctx, auth, func(ctx context.Context) error {
		var err error
		result, err = s.importScenario(ctx, req.ScenarioID, req.ScenarioPath, req.Branch, req.Replacement, s.remoteHistory(auth, req.Owner, req.Name, req.Branch))
		return err
	})
	return result, err
}

// LinkRemoteScenario links existing scenario id to Branch of a GitHub
// repository at ScenarioPath (see link).
func (s *Service) LinkRemoteScenario(ctx context.Context, auth RemoteAuthorization, id, expectedRevision string, req RemoteLinkRequest) (BindingResult, error) {
	var result BindingResult
	err := s.onGitHub(ctx, auth, func(ctx context.Context) error {
		var err error
		result, err = s.link(ctx, id, expectedRevision, req.ScenarioPath, req.Branch, s.remoteHistory(auth, req.Owner, req.Name, req.Branch))
		return err
	})
	return result, err
}
