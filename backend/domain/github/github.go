// Package github is the domain's view of GitHub: the Provider and
// Repositories ports adapters/github implements, the types and errors that
// cross them, and the pure rules above them -- credential expiry, device-flow
// polling, pull-request pairing, fork-network publication and which failures
// leave an outcome unknown. It performs no I/O and keeps no state.
package github

import (
	"context"
	"errors"
	"strings"
	"time"

	"heracles/backend/adapters/github"
)

// Plain types shared with the GitHub adapter, re-exported so the layers
// above name them through the domain.
type (
	// DeviceAuthorization is a started device flow.
	DeviceAuthorization = github.DeviceAuthorization
	// Token is a user access token and its optional refresh token.
	Token = github.Token
	// User is the public identity a token belongs to.
	User = github.User
	// SlowDownError asks the device flow to poll less often.
	SlowDownError = github.SlowDownError
	// RateLimitError is a rate-limit response with the wait it asks for.
	RateLimitError = github.RateLimitError
	// OAuthError is an OAuth error code without a specific meaning here.
	OAuthError = github.OAuthError
	// Repository is what Heracles reads of a GitHub repository.
	Repository = github.Repository
	// RepositoryRef names a repository with its numeric id.
	RepositoryRef = github.RepositoryRef
	// Tree is a branch's recursive tree listing.
	Tree = github.Tree
	// TreeEntry is one path of a tree listing.
	TreeEntry = github.TreeEntry
	// PullRequest is a validated pull request.
	PullRequest = github.PullRequest
	// PullRequestRef is one side of a pull request.
	PullRequestRef = github.PullRequestRef
	// PullRequestQuery selects the pull requests of one head/base pair.
	PullRequestQuery = github.PullRequestQuery
	// PullRequestLimits bound the pull request calls.
	PullRequestLimits = github.PullRequestLimits
	// PullRequestList is one listing, possibly truncated.
	PullRequestList = github.PullRequestList
	// NewPullRequest is a creation request.
	NewPullRequest = github.NewPullRequest
	// ValidationError is GitHub's 422 refusal.
	ValidationError = github.ValidationError
)

// Protocol values re-exported from the adapter.
const (
	// VerificationURI is the only page a user is sent to.
	VerificationURI = github.VerificationURI
	// AuthorizationsURL is where a user revokes a GitHub App's authorization.
	AuthorizationsURL = github.AuthorizationsURL
	// DefaultPollInterval is the polling interval when none is known.
	DefaultPollInterval = github.DefaultPollInterval
)

// Provider errors, re-exported so callers match on domain names.
var (
	ErrAuthorizationPending = github.ErrAuthorizationPending
	ErrExpiredToken         = github.ErrExpiredToken
	ErrAccessDenied         = github.ErrAccessDenied
	ErrDeviceFlowDisabled   = github.ErrDeviceFlowDisabled
	ErrClientRejected       = github.ErrClientRejected
	ErrBadRefreshToken      = github.ErrBadRefreshToken
	ErrUnauthorized         = github.ErrUnauthorized
	ErrForbidden            = github.ErrForbidden
	ErrUnavailable          = github.ErrUnavailable
	ErrNotSent              = github.ErrNotSent
	ErrInvalidResponse      = github.ErrInvalidResponse

	ErrNotFound              = github.ErrNotFound
	ErrMoved                 = github.ErrMoved
	ErrInvalidRepositoryName = github.ErrInvalidRepositoryName
	ErrInvalidBranchName     = github.ErrInvalidBranchName
	ErrGitHostRefused        = github.ErrGitHostRefused
	ErrOutcomeUnknown        = github.ErrOutcomeUnknown
)

// Provider is the GitHub side of a device-flow authorization. Every method
// is one request: no method retries, follows a redirect, or keeps state.
type Provider interface {
	// RequestDeviceCode starts a device flow.
	RequestDeviceCode(ctx context.Context) (DeviceAuthorization, error)
	// PollAccessToken asks once whether the user completed the flow.
	PollAccessToken(ctx context.Context, deviceCode string) (Token, error)
	// RefreshAccessToken trades a refresh token for a new token pair; the
	// old pair stops working once GitHub processes the request.
	RefreshAccessToken(ctx context.Context, refreshToken string) (Token, error)
	// AuthenticatedUser returns the user an access token belongs to.
	AuthenticatedUser(ctx context.Context, accessToken string) (User, error)
}

// Repositories reads GitHub repositories with a user's access token. Every
// method is one request, like Provider's.
type Repositories interface {
	// GetRepository reads a repository's identity, fork network, state, and
	// the user's role permissions.
	GetRepository(ctx context.Context, accessToken, owner, name string) (Repository, error)
	// GetTree lists a branch's tree recursively, reading at most maxBytes.
	GetTree(ctx context.Context, accessToken, owner, name, branch string, maxBytes int64) (Tree, error)
	// ListPullRequests lists, in every state, the pull requests of
	// repository owner/name that q selects.
	ListPullRequests(ctx context.Context, accessToken, owner, name string, q PullRequestQuery, limits PullRequestLimits) (PullRequestList, error)
	// CreatePullRequest opens a pull request in repository owner/name; a
	// failure after the request reached GitHub is ErrOutcomeUnknown.
	CreatePullRequest(ctx context.Context, accessToken, owner, name string, req NewPullRequest, limits PullRequestLimits) (PullRequest, error)
}

// PullRequestHead names the head of a pull request from branch of head into
// base as GitHub expects it: the bare branch within one repository,
// "owner:branch" across repositories, plus headRepo when both share an owner.
func PullRequestHead(base, head RepositoryRef, branch string) (spec, headRepo string) {
	if head.ID == base.ID {
		return branch, ""
	}
	spec = head.Owner + ":" + branch
	if head.Owner == base.Owner {
		headRepo = head.Name
	}
	return spec, headRepo
}

// MatchesPullRequestPair reports whether pr joins exactly branch of head to
// baseBranch of base, comparing repositories by numeric id.
func MatchesPullRequestPair(pr PullRequest, base, head RepositoryRef, branch, baseBranch string) bool {
	return pr.Base.Repository != nil && pr.Base.Repository.ID == base.ID && pr.Base.Branch == baseBranch &&
		pr.Head.Repository != nil && pr.Head.Repository.ID == head.ID && pr.Head.Branch == branch
}

// ProtectedBranchRefusal reports whether reason, the text a Git server
// attached to a refused reference update, is GitHub's protected-branch
// refusal (branch protection or a ruleset).
func ProtectedBranchRefusal(reason string) bool {
	return strings.Contains(strings.ToLower(reason), "protected branch")
}

// ValidateRepositoryName checks an owner and repository name as GitHub
// accepts them; it fails with ErrInvalidRepositoryName.
func ValidateRepositoryName(owner, name string) error {
	return github.ValidateRepositoryName(owner, name)
}

// InstallationURL is the page where a repository owner installs the GitHub
// App named slug; empty when slug is empty.
func InstallationURL(slug string) string {
	return github.InstallationURL(slug)
}

// GitURL is the HTTPS Git URL of owner/name on github.com; it fails with
// ErrInvalidRepositoryName.
func GitURL(owner, name string) (string, error) {
	return github.GitURL(owner, name)
}

// networkRoot is the id of the repository at the root of r's fork network:
// r itself unless it is a fork.
func networkRoot(r Repository) int64 {
	if r.Fork && r.Source != nil {
		return r.Source.ID
	}
	return r.ID
}

// CanPublishFor reports whether publication may receive branches meant for
// base: it is base itself, or a fork in base's fork network.
func CanPublishFor(base, publication Repository) bool {
	if publication.ID == base.ID {
		return true
	}
	return publication.Fork && networkRoot(publication) == networkRoot(base)
}

// Credentials are a token pair with absolute expiries. A zero expiry means
// GitHub named none; an empty RefreshToken means the pair cannot be
// refreshed.
type Credentials struct {
	AccessToken      string
	RefreshToken     string
	AccessExpiresAt  time.Time
	RefreshExpiresAt time.Time
}

// NewCredentials converts a token received at now into credentials with
// absolute expiries.
func NewCredentials(now time.Time, t Token) Credentials {
	c := Credentials{AccessToken: t.AccessToken, RefreshToken: t.RefreshToken}
	if t.ExpiresIn > 0 {
		c.AccessExpiresAt = now.Add(t.ExpiresIn)
	}
	if t.RefreshToken != "" && t.RefreshTokenExpiresIn > 0 {
		c.RefreshExpiresAt = now.Add(t.RefreshTokenExpiresIn)
	}
	return c
}

// AccessExpired reports whether the access token's named expiry has passed.
func (c Credentials) AccessExpired(now time.Time) bool {
	return !c.AccessExpiresAt.IsZero() && !now.Before(c.AccessExpiresAt)
}

// NeedsRefresh reports whether the access token expires within margin of
// now. A token with no named expiry never needs a proactive refresh.
func (c Credentials) NeedsRefresh(now time.Time, margin time.Duration) bool {
	return !c.AccessExpiresAt.IsZero() && !now.Before(c.AccessExpiresAt.Add(-margin))
}

// CanRefresh reports whether a refresh token exists and its named expiry,
// if any, has not passed.
func (c Credentials) CanRefresh(now time.Time) bool {
	return c.RefreshToken != "" && (c.RefreshExpiresAt.IsZero() || now.Before(c.RefreshExpiresAt))
}

// NextPollInterval returns the device flow's polling interval after a
// slow_down: the current one plus the protocol's increment, or the interval
// GitHub named when that is longer.
func NextPollInterval(current time.Duration, slowDown *SlowDownError) time.Duration {
	next := current + github.SlowDownIncrement
	if slowDown != nil && slowDown.Interval > next {
		return slowDown.Interval
	}
	return next
}

// Transient reports whether err leaves a request's outcome unknown or
// temporarily refused: a network failure, timeout, server error, or rate
// limit. A transient error never means a credential is invalid.
func Transient(err error) bool {
	return errors.Is(err, ErrUnavailable) || errors.Is(err, github.ErrRateLimited)
}

// NotProcessed reports whether err proves GitHub did not process the
// request: a rate limit refused it, or it was never sent. Such a failure
// consumed nothing, a refresh token included.
func NotProcessed(err error) bool {
	return errors.Is(err, github.ErrRateLimited) || errors.Is(err, ErrNotSent)
}

// RetryWait is how long to wait after a transient err: the longer of
// atLeast and the wait a rate limit asks for.
func RetryWait(err error, atLeast time.Duration) time.Duration {
	var rl *RateLimitError
	if errors.As(err, &rl) && rl.RetryAfter > atLeast {
		return rl.RetryAfter
	}
	return atLeast
}
