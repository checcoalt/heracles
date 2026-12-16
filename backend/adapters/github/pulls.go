package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"heracles/backend/logging"
)

// apiHost is the only host a REST request, and a pagination link it
// follows, may name.
const apiHost = "api.github.com"

// ErrOutcomeUnknown reports a write whose request reached GitHub but whose
// answer did not: the resource may or may not exist now.
var ErrOutcomeUnknown = errors.New("github: the outcome of the request is unknown")

// ValidationError is GitHub's 422 answer: the request was refused as
// invalid. It does not by itself say that a pull request already exists.
type ValidationError struct {
	// Messages are GitHub's short reasons, made printable and bounded.
	Messages []string
}

// Error implements error.
func (e *ValidationError) Error() string {
	if len(e.Messages) == 0 {
		return "github: validation failed"
	}
	return "github: validation failed: " + strings.Join(e.Messages, "; ")
}

// PullRequestRef is one side of a pull request: the repository (absent
// when a fork was deleted), the branch, and its commit.
type PullRequestRef struct {
	Repository *RepositoryRef
	Branch     string
	SHA        string
}

// PullRequest is a pull request as GitHub reported it, validated.
type PullRequest struct {
	Number int
	// State is "open" or "closed"; a merged pull request is closed with
	// Merged set.
	State  string
	Merged bool
	Draft  bool
	// Title is reduced to printable characters.
	Title string
	// HTMLURL is derived: https://github.com/<base owner>/<base name>/pull/<number>,
	// checked against the page the response names.
	HTMLURL   string
	Author    string
	Head      PullRequestRef
	Base      PullRequestRef
	CreatedAt time.Time
}

// PullRequestQuery selects the pull requests of one pair: head is
// "owner:branch", base a branch name of the queried repository.
type PullRequestQuery struct {
	Head string
	Base string
}

// PullRequestLimits bound the pull request calls: the page size (at most
// 100) and the pages a listing reads, each response's bytes, and the bytes
// of GitHub's refusal reasons kept in an error.
type PullRequestLimits struct {
	PageSize        int
	MaxPages        int
	MaxBytes        int64
	MaxMessageBytes int64
}

// maxPageSize is the largest page GitHub serves.
const maxPageSize = 100

// validateResponse checks the per-response limits a creation needs.
func (l PullRequestLimits) validateResponse() error {
	if l.MaxBytes <= 0 || l.MaxMessageBytes < 0 {
		return errors.New("github: invalid pull request limits")
	}
	return nil
}

// validateListing checks every limit a listing needs.
func (l PullRequestLimits) validateListing() error {
	if l.PageSize <= 0 || l.PageSize > maxPageSize || l.MaxPages <= 0 {
		return errors.New("github: invalid pull request listing limits")
	}
	return l.validateResponse()
}

// response is the per-response part of l.
func (l PullRequestLimits) response() responseLimits {
	return responseLimits{maxBytes: l.MaxBytes, maxMessageBytes: l.MaxMessageBytes}
}

// responseLimits bound what one REST response may make this client read
// and keep.
type responseLimits struct {
	maxBytes        int64
	maxMessageBytes int64
}

// PullRequestList is one listing; Truncated reports that MaxPages stopped
// it while GitHub announced more.
type PullRequestList struct {
	PullRequests []PullRequest
	Truncated    bool
}

// NewPullRequest is a creation request: Head is the branch, as
// "owner:branch" from another repository; HeadRepo names that repository
// when it has the base's owner, as GitHub then requires.
type NewPullRequest struct {
	Title    string
	Body     string
	Head     string
	HeadRepo string
	Base     string
}

// prCreateJSON is the body of a pull request creation.
type prCreateJSON struct {
	Title    string `json:"title"`
	Head     string `json:"head"`
	HeadRepo string `json:"head_repo,omitempty"`
	Base     string `json:"base"`
	Body     string `json:"body"`
}

// Patterns of the values accepted in pull request responses.
var (
	shaPattern = regexp.MustCompile(`^[0-9a-f]{40}$`)
	// linkNext extracts the next page of an RFC 8288 Link header.
	linkNext = regexp.MustCompile(`<([^>]+)>;\s*rel="next"`)
	// repositoryPullsPath is the id-based listing path GitHub's pagination
	// links use.
	repositoryPullsPath = regexp.MustCompile(`^/repositories/[0-9]+/pulls$`)
)

// ListPullRequests lists, in every state, the pull requests of repository
// owner/name that q selects, following GitHub's pagination within limits.
func (c *Client) ListPullRequests(ctx context.Context, accessToken, owner, name string, q PullRequestQuery, limits PullRequestLimits) (PullRequestList, error) {
	if err := ValidateRepositoryName(owner, name); err != nil {
		return PullRequestList{}, err
	}
	if err := limits.validateListing(); err != nil {
		return PullRequestList{}, err
	}
	listing := pullsPath(owner, name)
	next := firstPullsPage(listing, q, limits.PageSize)
	var out PullRequestList
	// Follow the pages GitHub announces, up to MaxPages
	for page := 0; next != ""; page++ {
		if page == limits.MaxPages {
			out.Truncated = true
			logging.FromContext(ctx, nil).DebugContext(ctx, "pull request listing truncated", "owner", owner, "name", name, "pages", page)
			break
		}
		body, header, err := c.restCall(ctx, accessToken, http.MethodGet, next, nil, limits.response(), http.StatusOK)
		if err != nil {
			return PullRequestList{}, err
		}
		prs, err := decodePullRequestPage(body, owner, name)
		if err != nil {
			return PullRequestList{}, err
		}
		out.PullRequests = append(out.PullRequests, prs...)
		if next, err = nextPage(header, listing); err != nil {
			return PullRequestList{}, err
		}
	}
	logging.Trace(ctx, nil, "listed pull requests", "owner", owner, "name", name, "count", len(out.PullRequests), "truncated", out.Truncated)
	return out, nil
}

// pullsPath is the REST path of the pull requests of owner/name.
func pullsPath(owner, name string) string {
	return "/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(name) + "/pulls"
}

// firstPullsPage is the URL of the first listing page at listing: every
// state, the pair q selects, pageSize entries per page.
func firstPullsPage(listing string, q PullRequestQuery, pageSize int) string {
	params := url.Values{}
	params.Set("state", "all")
	params.Set("head", q.Head)
	params.Set("base", q.Base)
	params.Set("per_page", strconv.Itoa(pageSize))
	return "https://" + apiHost + listing + "?" + params.Encode()
}

// decodePullRequestPage decodes and validates one listing page of
// repository owner/name.
func decodePullRequestPage(body []byte, owner, name string) ([]PullRequest, error) {
	var raw []prJSON
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, invalid("pull request listing is not JSON")
	}
	out := make([]PullRequest, 0, len(raw))
	for _, r := range raw {
		pr, err := r.pullRequest(owner, name)
		if err != nil {
			return nil, err
		}
		out = append(out, pr)
	}
	return out, nil
}

// CreatePullRequest opens a pull request in repository owner/name. It
// returns ErrOutcomeUnknown when the request was written but the answer is
// missing, a 5xx, or an unreadable 201; every other error is certain.
func (c *Client) CreatePullRequest(ctx context.Context, accessToken, owner, name string, req NewPullRequest, limits PullRequestLimits) (PullRequest, error) {
	if err := ValidateRepositoryName(owner, name); err != nil {
		return PullRequest{}, err
	}
	if err := limits.validateResponse(); err != nil {
		return PullRequest{}, err
	}
	data, err := json.Marshal(prCreateJSON{Title: req.Title, Head: req.Head, HeadRepo: req.HeadRepo, Base: req.Base, Body: req.Body})
	if err != nil {
		return PullRequest{}, fmt.Errorf("github: encode pull request: %w", err)
	}
	body, _, err := c.restCall(ctx, accessToken, http.MethodPost, "https://"+apiHost+pullsPath(owner, name), data, limits.response(), http.StatusCreated)
	if err != nil {
		return PullRequest{}, err
	}
	var r prJSON
	if err := json.Unmarshal(body, &r); err != nil {
		return PullRequest{}, fmt.Errorf("%w: %w", ErrOutcomeUnknown, invalid("pull request response is not JSON"))
	}
	pr, err := r.pullRequest(owner, name)
	if err != nil {
		return PullRequest{}, fmt.Errorf("%w: %w", ErrOutcomeUnknown, err)
	}
	logging.Trace(ctx, nil, "created pull request", "owner", owner, "name", name, "number", pr.Number)
	return pr, nil
}

// restCall sends one REST request and returns the body and headers of an
// answer with status want, mapping every other outcome to the client's
// errors. A request with a body is a write: a failure after it was written
// in full is ErrOutcomeUnknown rather than a certain one.
func (c *Client) restCall(ctx context.Context, accessToken, method, endpoint string, payload []byte, limits responseLimits, want int) ([]byte, http.Header, error) {
	req, wrote, err := newRESTRequest(ctx, accessToken, method, endpoint, payload)
	if err != nil {
		return nil, nil, err
	}
	resp, err := c.do(req)
	if err != nil {
		if wrote.Load() && !errors.Is(err, ErrInvalidResponse) {
			logging.FromContext(ctx, nil).DebugContext(ctx, "github write outcome unknown", "method", method, "path", req.URL.Path)
			return nil, nil, fmt.Errorf("%w: %w", ErrOutcomeUnknown, err)
		}
		return nil, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	return c.classifyREST(resp, want, payload != nil, limits)
}

// newRESTRequest builds an authenticated REST request; for a payload it
// also returns a flag set once the request was written in full.
func newRESTRequest(ctx context.Context, accessToken, method, endpoint string, payload []byte) (*http.Request, *atomic.Bool, error) {
	var body io.Reader = http.NoBody
	if payload != nil {
		body = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return nil, nil, invalid("request URL rejected")
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", apiVersion)
	req.Header.Set("User-Agent", userAgent)
	wrote := new(atomic.Bool)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
		req = req.WithContext(httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
			WroteRequest: func(info httptrace.WroteRequestInfo) {
				if info.Err == nil {
					wrote.Store(true)
				}
			},
		}))
	}
	return req, wrote, nil
}

// classifyREST maps an answer to its body and headers when its status is
// want, otherwise to the client's errors; write marks a request whose
// unexpected success or server error leaves the outcome unknown.
func (c *Client) classifyREST(resp *http.Response, want int, write bool, limits responseLimits) ([]byte, http.Header, error) {
	if err := c.rateLimitError(resp); err != nil {
		return nil, nil, err
	}
	switch {
	case resp.StatusCode == want:
		body, err := readBodyLimit(resp, limits.maxBytes)
		if err != nil && write {
			// Created, but the answer could not be read: the resource may exist
			return nil, nil, fmt.Errorf("%w: %w", ErrOutcomeUnknown, err)
		}
		return body, resp.Header, err
	case resp.StatusCode == http.StatusUnauthorized:
		return nil, nil, ErrUnauthorized
	case resp.StatusCode == http.StatusNotFound:
		return nil, nil, ErrNotFound
	case resp.StatusCode == http.StatusForbidden:
		return nil, nil, ErrForbidden
	case resp.StatusCode == http.StatusUnprocessableEntity:
		return nil, nil, validationError(resp, limits)
	case resp.StatusCode >= http.StatusInternalServerError:
		if write {
			return nil, nil, fmt.Errorf("%w: server error %d", ErrOutcomeUnknown, resp.StatusCode)
		}
		return nil, nil, fmt.Errorf("%w: server error", ErrUnavailable)
	case write && resp.StatusCode/100 == 2:
		// Accepted in a way not asked for: what it did is unknown
		return nil, nil, fmt.Errorf("%w: unexpected status %d", ErrOutcomeUnknown, resp.StatusCode)
	default:
		return nil, nil, invalid("unexpected status " + strconv.Itoa(resp.StatusCode))
	}
}

// validationError reads GitHub's 422 answer into a ValidationError, its
// reasons kept within limits.maxMessageBytes in all.
func validationError(resp *http.Response, limits responseLimits) error {
	out := &ValidationError{}
	body, err := readBodyLimit(resp, limits.maxBytes)
	if err != nil {
		return out
	}
	var r struct {
		Message string `json:"message"`
		Errors  []struct {
			Message string `json:"message"`
			Code    string `json:"code"`
		} `json:"errors"`
	}
	if json.Unmarshal(body, &r) != nil {
		return out
	}
	left := limits.maxMessageBytes
	add := func(s string) {
		s = printableMessage(s, left)
		if s == "" {
			return
		}
		out.Messages = append(out.Messages, s)
		left -= int64(len(s))
	}
	add(r.Message)
	// An item without a message is kept by its code
	for _, e := range r.Errors {
		if e.Message != "" {
			add(e.Message)
		} else {
			add(e.Code)
		}
	}
	return out
}

// printableMessage keeps the printable ASCII of s, trimmed, within limit
// bytes.
func printableMessage(s string, limit int64) string {
	b := make([]byte, 0, len(s))
	for i := 0; i < len(s) && int64(len(b)) < limit; i++ {
		if s[i] >= 0x20 && s[i] < 0x7f {
			b = append(b, s[i])
		}
	}
	return strings.TrimSpace(string(b))
}

// nextPage returns the next page a Link header announces, "" when none. A
// link must be HTTPS to apiHost on listing (or its id-based form, which
// GitHub's links use); anything else is an invalid response.
func nextPage(header http.Header, listing string) (string, error) {
	m := linkNext.FindStringSubmatch(header.Get("Link"))
	if m == nil {
		return "", nil
	}
	u, err := url.Parse(m[1])
	if err != nil {
		return "", invalid("pagination link malformed")
	}
	if u.Scheme != "https" || u.Host != apiHost || u.User != nil ||
		(!strings.EqualFold(u.EscapedPath(), listing) && !repositoryPullsPath.MatchString(u.EscapedPath())) {
		return "", invalid("pagination link outside the listing")
	}
	return u.String(), nil
}

// prJSON is the part of a pull request object Heracles reads.
type prJSON struct {
	Number    *int       `json:"number"`
	State     *string    `json:"state"`
	Draft     *bool      `json:"draft"`
	Title     *string    `json:"title"`
	HTMLURL   *string    `json:"html_url"`
	MergedAt  *string    `json:"merged_at"`
	CreatedAt *time.Time `json:"created_at"`
	User      *struct {
		Login *string `json:"login"`
	} `json:"user"`
	Head *prSideJSON `json:"head"`
	Base *prSideJSON `json:"base"`
}

// prSideJSON is one side of a pull request object.
type prSideJSON struct {
	Ref  *string   `json:"ref"`
	SHA  *string   `json:"sha"`
	Repo *repoJSON `json:"repo"`
}

// pullRequest validates r as a pull request of repository owner/name.
func (r prJSON) pullRequest(owner, name string) (PullRequest, error) {
	if r.Number == nil || *r.Number <= 0 || r.State == nil || (*r.State != "open" && *r.State != "closed") ||
		r.Title == nil || r.HTMLURL == nil || r.Head == nil || r.Base == nil {
		return PullRequest{}, invalid("pull request misses required fields")
	}
	head, err := r.Head.side(false)
	if err != nil {
		return PullRequest{}, err
	}
	base, err := r.Base.side(true)
	if err != nil {
		return PullRequest{}, err
	}
	if !strings.EqualFold(base.Repository.Owner, owner) || !strings.EqualFold(base.Repository.Name, name) {
		return PullRequest{}, invalid("pull request of another repository")
	}
	want := profileBaseURL + base.Repository.Owner + "/" + base.Repository.Name + "/pull/" + strconv.Itoa(*r.Number)
	if *r.HTMLURL != want {
		return PullRequest{}, invalid("pull request page address does not match its repository and number")
	}
	pr := PullRequest{
		Number:  *r.Number,
		State:   *r.State,
		Merged:  r.MergedAt != nil && *r.MergedAt != "",
		Draft:   r.Draft != nil && *r.Draft,
		Title:   printableText(*r.Title),
		HTMLURL: want,
		Head:    head,
		Base:    base,
	}
	if r.User != nil && r.User.Login != nil && loginPattern.MatchString(*r.User.Login) {
		pr.Author = *r.User.Login
	}
	if r.CreatedAt != nil {
		pr.CreatedAt = *r.CreatedAt
	}
	return pr, nil
}

// side validates one side; a base always names its repository, a head may
// not (its fork was deleted).
func (s prSideJSON) side(requireRepo bool) (PullRequestRef, error) {
	if s.Ref == nil || !validBranchName(*s.Ref) || s.SHA == nil || !shaPattern.MatchString(*s.SHA) {
		return PullRequestRef{}, invalid("pull request side misses its branch or commit")
	}
	out := PullRequestRef{Branch: *s.Ref, SHA: *s.SHA}
	if s.Repo == nil {
		if requireRepo {
			return PullRequestRef{}, invalid("pull request base has no repository")
		}
		return out, nil
	}
	ref, err := s.Repo.ref()
	if err != nil {
		return PullRequestRef{}, err
	}
	out.Repository = &ref
	return out, nil
}
