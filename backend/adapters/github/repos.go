package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"heracles/backend/logging"
)

// Repository endpoints and Git hosting, protocol constants like the rest:
// owner and name are validated and path-escaped, never taken as a URL.
const (
	reposURL = "https://api.github.com/repos/"
	// gitHost is the only host a Git request carrying a credential may
	// reach, always over HTTPS.
	gitHost = "github.com"
	// gitBaseURL prefixes "<owner>/<name>.git" to form a repository's Git
	// URL.
	gitBaseURL = "https://" + gitHost + "/"
	// maxBranchNameBytes bounds a branch name, as Git's ref names are
	// bounded by the filesystem's 255-byte component limit.
	maxBranchNameBytes = 255
)

// Errors of the repository calls, besides the ones every call can report.
var (
	// ErrNotFound is an HTTP 404: the repository does not exist, or it is
	// private and the token cannot see it (GitHub answers both alike).
	ErrNotFound = errors.New("github: not found or not accessible")
	// ErrInvalidRepositoryName is an owner or repository name GitHub would
	// not accept; nothing is requested.
	ErrInvalidRepositoryName = errors.New("github: invalid owner or repository name")
	// ErrInvalidBranchName is a branch name that cannot be a Git branch;
	// nothing is requested.
	ErrInvalidBranchName = errors.New("github: invalid branch name")
	// ErrGitHostRefused is a Git request to anything but HTTPS on gitHost,
	// refused before it leaves the process.
	ErrGitHostRefused = errors.New("github: Git requests may only go to https://github.com")
)

// RepositoryRef names a repository with its stable numeric id.
type RepositoryRef struct {
	ID    int64
	Owner string
	Name  string
}

// Repository is what Heracles reads of a repository: identity, its fork
// network, its state, and the authenticated user's role permissions on it.
type Repository struct {
	RepositoryRef
	Private       bool
	Archived      bool
	Disabled      bool
	DefaultBranch string
	Fork          bool
	// Parent is the repository a fork was made from; Source the root of its
	// fork network. Both nil for a repository that is not a fork.
	Parent *RepositoryRef
	Source *RepositoryRef
	// CanPull and CanPush are the user's role permissions.
	CanPull bool
	CanPush bool
	// HTMLURL is the repository page, kept only when on github.com.
	HTMLURL string
}

// TreeEntry is one path of a recursive tree listing.
type TreeEntry struct {
	Path string
	// Type is the entry type as GitHub reports it (blob, tree, commit).
	Type string
}

// Tree is a branch's recursive tree listing.
type Tree struct {
	Entries []TreeEntry
	// Truncated reports that GitHub cut the listing at its own limits.
	Truncated bool
}

// repoNamePattern is a repository name: letters, digits, dots, hyphens,
// and underscores, at most 100 characters.
var repoNamePattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)

// ValidateRepositoryName checks owner and name as GitHub accepts them.
func ValidateRepositoryName(owner, name string) error {
	if !loginPattern.MatchString(owner) || !repoNamePattern.MatchString(name) || name == "." || name == ".." || strings.HasSuffix(strings.ToLower(name), ".git") {
		return fmt.Errorf("%q/%q: %w", owner, name, ErrInvalidRepositoryName)
	}
	return nil
}

// validBranchName reports whether name can be a Git branch name sent in a
// URL path: non-empty, bounded, valid UTF-8, no control character, no "..".
// Git's finer rules are the domain's (domain/vcs.ValidateBranchName).
func validBranchName(name string) bool {
	if name == "" || len(name) > maxBranchNameBytes || !utf8.ValidString(name) || strings.Contains(name, "..") {
		return false
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

// GitURL is the HTTPS Git URL of repository owner/name.
func GitURL(owner, name string) (string, error) {
	if err := ValidateRepositoryName(owner, name); err != nil {
		return "", err
	}
	return gitBaseURL + owner + "/" + name + ".git", nil
}

// GitClientOptions configure the HTTP client of Git requests.
type GitClientOptions struct {
	// ResponseHeaderTimeout bounds the wait for a response's headers; the
	// transfer itself is bounded by the caller's context.
	ResponseHeaderTimeout time.Duration
	// UseEnvironmentProxy routes requests through the environment's
	// HTTPS_PROXY, with TLS end to end to GitHub.
	UseEnvironmentProxy bool
	// Transport replaces the production transport (tests only); the host
	// guard still wraps it.
	Transport http.RoundTripper
}

// NewGitHTTPClient returns the client Git operations against GitHub use:
// TLS 1.2 minimum with standard verification, no redirect followed, and a
// guard that refuses, before anything is sent, every request that is not
// HTTPS to github.com.
func NewGitHTTPClient(opts GitClientOptions) *http.Client {
	base := opts.Transport
	if base == nil {
		t := newTransport(opts.UseEnvironmentProxy)
		t.ResponseHeaderTimeout = opts.ResponseHeaderTimeout
		base = t
	}
	return &http.Client{
		Transport:     &gitHostGuard{base: base},
		CheckRedirect: func(*http.Request, []*http.Request) error { return ErrMoved },
	}
}

// gitHostGuard lets only HTTPS requests to gitHost through.
type gitHostGuard struct {
	base http.RoundTripper
}

// RoundTrip refuses every request that is not HTTPS to gitHost without
// userinfo, and forwards the others to the base transport.
func (g *gitHostGuard) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Scheme != "https" || req.URL.Host != gitHost || req.URL.User != nil {
		if req.Body != nil {
			_ = req.Body.Close()
		}
		logging.FromContext(req.Context(), nil).DebugContext(req.Context(), "git request refused", "scheme", req.URL.Scheme, "host", req.URL.Hostname())
		return nil, ErrGitHostRefused
	}
	return g.base.RoundTrip(req)
}

// GetRepository reads repository owner/name with accessToken.
func (c *Client) GetRepository(ctx context.Context, accessToken, owner, name string) (Repository, error) {
	if err := ValidateRepositoryName(owner, name); err != nil {
		return Repository{}, err
	}
	body, err := c.restGet(ctx, accessToken, reposURL+url.PathEscape(owner)+"/"+url.PathEscape(name), c.maxBytes)
	if err != nil {
		return Repository{}, err
	}
	repo, err := parseRepository(body)
	logging.Trace(ctx, nil, "read repository", "owner", owner, "name", name, "id", repo.ID, "fork", repo.Fork, "error", err)
	return repo, err
}

// parseRepository decodes and validates a repository object.
func parseRepository(body []byte) (Repository, error) {
	var r struct {
		repoJSON
		Private       *bool     `json:"private"`
		Archived      *bool     `json:"archived"`
		Disabled      *bool     `json:"disabled"`
		DefaultBranch *string   `json:"default_branch"`
		Fork          *bool     `json:"fork"`
		Parent        *repoJSON `json:"parent"`
		Source        *repoJSON `json:"source"`
		HTMLURL       *string   `json:"html_url"`
		Permissions   *struct {
			Pull bool `json:"pull"`
			Push bool `json:"push"`
		} `json:"permissions"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return Repository{}, invalid("repository response is not JSON")
	}
	ref, err := r.ref()
	if err != nil {
		return Repository{}, err
	}
	if r.DefaultBranch == nil || !validBranchName(*r.DefaultBranch) || r.Fork == nil || r.Private == nil {
		return Repository{}, invalid("repository response misses required fields")
	}
	out := Repository{RepositoryRef: ref, Private: *r.Private, DefaultBranch: *r.DefaultBranch, Fork: *r.Fork}
	out.Archived = r.Archived != nil && *r.Archived
	out.Disabled = r.Disabled != nil && *r.Disabled
	if r.HTMLURL != nil && strings.HasPrefix(*r.HTMLURL, profileBaseURL) {
		out.HTMLURL = *r.HTMLURL
	}
	if r.Permissions != nil {
		out.CanPull, out.CanPush = r.Permissions.Pull, r.Permissions.Push
	}
	if out.Parent, err = optionalRef(r.Parent); err != nil {
		return Repository{}, err
	}
	if out.Source, err = optionalRef(r.Source); err != nil {
		return Repository{}, err
	}
	if out.Fork && (out.Parent == nil || out.Source == nil) {
		return Repository{}, invalid("fork without parent or source")
	}
	return out, nil
}

// optionalRef converts an identity that may be absent; nil stays nil.
func optionalRef(r *repoJSON) (*RepositoryRef, error) {
	if r == nil {
		return nil, nil
	}
	ref, err := r.ref()
	if err != nil {
		return nil, err
	}
	return &ref, nil
}

// repoJSON is the identity part of a repository object.
type repoJSON struct {
	ID    *int64  `json:"id"`
	Name  *string `json:"name"`
	Owner *struct {
		Login *string `json:"login"`
	} `json:"owner"`
}

// ref validates and converts an identity.
func (r repoJSON) ref() (RepositoryRef, error) {
	if r.ID == nil || *r.ID <= 0 || r.Name == nil || r.Owner == nil || r.Owner.Login == nil {
		return RepositoryRef{}, invalid("repository identity missing")
	}
	if err := ValidateRepositoryName(*r.Owner.Login, *r.Name); err != nil {
		return RepositoryRef{}, invalid("repository identity malformed")
	}
	return RepositoryRef{ID: *r.ID, Owner: *r.Owner.Login, Name: *r.Name}, nil
}

// GetTree lists, recursively, the tree branch points to in repository
// owner/name, reading at most maxBytes of the response.
func (c *Client) GetTree(ctx context.Context, accessToken, owner, name, branch string, maxBytes int64) (Tree, error) {
	if err := ValidateRepositoryName(owner, name); err != nil {
		return Tree{}, err
	}
	if !validBranchName(branch) {
		return Tree{}, fmt.Errorf("branch %q: %w", branch, ErrInvalidBranchName)
	}
	if maxBytes <= 0 {
		return Tree{}, errors.New("github: tree response limit must be positive")
	}
	body, err := c.restGet(ctx, accessToken, treeEndpoint(owner, name, branch), maxBytes)
	if err != nil {
		return Tree{}, err
	}
	tree, err := parseTree(body)
	logging.Trace(ctx, nil, "listed tree", "owner", owner, "name", name, "branch", branch, "entries", len(tree.Entries), "truncated", tree.Truncated, "error", err)
	return tree, err
}

// treeEndpoint is the recursive tree listing URL of branch in owner/name;
// the branch is one escaped path segment, as GitHub's tree_sha parameter.
func treeEndpoint(owner, name, branch string) string {
	return reposURL + url.PathEscape(owner) + "/" + url.PathEscape(name) + "/git/trees/" + url.PathEscape(branch) + "?recursive=1"
}

// parseTree decodes and validates a recursive tree listing.
func parseTree(body []byte) (Tree, error) {
	var r struct {
		Truncated bool `json:"truncated"`
		Tree      []struct {
			Path *string `json:"path"`
			Type *string `json:"type"`
		} `json:"tree"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return Tree{}, invalid("tree response is not JSON")
	}
	out := Tree{Truncated: r.Truncated, Entries: make([]TreeEntry, 0, len(r.Tree))}
	for _, e := range r.Tree {
		if e.Path == nil || e.Type == nil {
			return Tree{}, invalid("tree entry missing path or type")
		}
		out.Entries = append(out.Entries, TreeEntry{Path: *e.Path, Type: *e.Type})
	}
	return out, nil
}

// restGet sends an authenticated REST GET and returns the body of a 200,
// read up to maxBytes; every other answer becomes a typed error.
func (c *Client) restGet(ctx context.Context, accessToken, endpoint string, maxBytes int64) ([]byte, error) {
	body, _, err := c.restCall(ctx, accessToken, http.MethodGet, endpoint, nil, responseLimits{maxBytes: maxBytes}, http.StatusOK)
	return body, err
}
