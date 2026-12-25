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
	"strconv"
	"strings"
	"sync/atomic"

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

// PullRequest is a pull request as GitHub reported it, validated.
type PullRequest struct {
	Number int
	// Title is reduced to printable characters.
	Title string
	// HTMLURL is derived: https://github.com/<owner>/<name>/pull/<number>,
	// checked against the page the response names.
	HTMLURL string
	// HeadRepositoryID is the repository the proposed branch is in, 0 when that
	// repository was deleted.
	HeadRepositoryID int64
}

// PullRequestQuery selects the pull requests of one pair: head is
// "owner:branch", base a branch name of the queried repository.
type PullRequestQuery struct {
	Head string
	Base string
}

// NewPullRequest is a creation request, of branch Head to branch Base of one
// repository.
type NewPullRequest struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	Head  string `json:"head"`
	Base  string `json:"base"`
}

// OpenPullRequests lists the open pull requests of repository owner/name
// that q selects: GitHub allows one per pair of branches, so one page holds
// them all.
func (c *Client) OpenPullRequests(ctx context.Context, accessToken, owner, name string, q PullRequestQuery) ([]PullRequest, error) {
	if err := ValidateRepositoryName(owner, name); err != nil {
		return nil, err
	}
	params := url.Values{"state": {"open"}, "head": {q.Head}, "base": {q.Base}}
	body, err := c.restCall(ctx, accessToken, http.MethodGet, "https://"+apiHost+pullsPath(owner, name)+"?"+params.Encode(), nil, c.pullRequestMaxBytes, http.StatusOK)
	if err != nil {
		return nil, err
	}
	prs, err := decodePullRequests(body, owner, name)
	if err != nil {
		return nil, err
	}
	logging.Trace(ctx, nil, "listed open pull requests", "owner", owner, "name", name, "count", len(prs))
	return prs, nil
}

// pullsPath is the REST path of the pull requests of owner/name.
func pullsPath(owner, name string) string {
	return "/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(name) + "/pulls"
}

// decodePullRequests decodes and validates a listing of repository
// owner/name.
func decodePullRequests(body []byte, owner, name string) ([]PullRequest, error) {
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
func (c *Client) CreatePullRequest(ctx context.Context, accessToken, owner, name string, req NewPullRequest) (PullRequest, error) {
	if err := ValidateRepositoryName(owner, name); err != nil {
		return PullRequest{}, err
	}
	data, err := json.Marshal(req)
	if err != nil {
		return PullRequest{}, fmt.Errorf("github: encode pull request: %w", err)
	}
	body, err := c.restCall(ctx, accessToken, http.MethodPost, "https://"+apiHost+pullsPath(owner, name), data, c.pullRequestMaxBytes, http.StatusCreated)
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

// restCall sends one REST request and returns the body, up to maxBytes, of an
// answer with status want, mapping every other outcome to the client's errors. A
// request with a body is a write: a failure after it was written in full is
// ErrOutcomeUnknown rather than a certain one.
func (c *Client) restCall(ctx context.Context, accessToken, method, endpoint string, payload []byte, maxBytes int64, want int) ([]byte, error) {
	req, wrote, err := newRESTRequest(ctx, accessToken, method, endpoint, payload)
	if err != nil {
		return nil, err
	}
	resp, err := c.do(req)
	if err != nil {
		if wrote.Load() && !errors.Is(err, ErrInvalidResponse) {
			logging.FromContext(ctx, nil).DebugContext(ctx, "github write outcome unknown", "method", method, "path", req.URL.Path)
			return nil, fmt.Errorf("%w: %w", ErrOutcomeUnknown, err)
		}
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	return c.classifyREST(resp, want, payload != nil, maxBytes)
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

// classifyREST maps an answer to its body when its status is want,
// otherwise to the client's errors; write marks a request whose
// unexpected success or server error leaves the outcome unknown.
func (c *Client) classifyREST(resp *http.Response, want int, write bool, maxBytes int64) ([]byte, error) {
	if err := c.rateLimitError(resp); err != nil {
		return nil, err
	}
	switch {
	case resp.StatusCode == want:
		body, err := readBodyLimit(resp, maxBytes)
		if err != nil && write {
			// Created, but the answer could not be read: the resource may exist
			return nil, fmt.Errorf("%w: %w", ErrOutcomeUnknown, err)
		}
		return body, err
	case resp.StatusCode == http.StatusUnauthorized:
		return nil, ErrUnauthorized
	case resp.StatusCode == http.StatusNotFound:
		return nil, ErrNotFound
	case resp.StatusCode == http.StatusForbidden:
		return nil, ErrForbidden
	case resp.StatusCode == http.StatusUnprocessableEntity:
		return nil, c.validationError(resp, maxBytes)
	case resp.StatusCode >= http.StatusInternalServerError:
		if write {
			return nil, fmt.Errorf("%w: server error %d", ErrOutcomeUnknown, resp.StatusCode)
		}
		return nil, fmt.Errorf("%w: server error", ErrUnavailable)
	case write && resp.StatusCode/100 == 2:
		// Accepted in a way not asked for: what it did is unknown
		return nil, fmt.Errorf("%w: unexpected status %d", ErrOutcomeUnknown, resp.StatusCode)
	default:
		return nil, invalid("unexpected status " + strconv.Itoa(resp.StatusCode))
	}
}

// validationError reads GitHub's 422 answer into a ValidationError, its
// reasons kept within the configured bytes in all.
func (c *Client) validationError(resp *http.Response, maxBytes int64) error {
	out := &ValidationError{}
	body, err := readBodyLimit(resp, maxBytes)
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
	left := c.messageMaxBytes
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

// prJSON is the part of a pull request object Heracles reads.
type prJSON struct {
	Number  int    `json:"number"`
	Title   string `json:"title"`
	HTMLURL string `json:"html_url"`
	Head    struct {
		Repo *repoJSON `json:"repo"`
	} `json:"head"`
}

// pullRequest validates r as a pull request of repository owner/name.
func (r prJSON) pullRequest(owner, name string) (PullRequest, error) {
	page := profileBaseURL + owner + "/" + name + "/pull/" + strconv.Itoa(r.Number)
	if r.Number <= 0 || !strings.EqualFold(r.HTMLURL, page) {
		return PullRequest{}, invalid("pull request page address does not match its repository and number")
	}
	pr := PullRequest{Number: r.Number, Title: printableText(r.Title), HTMLURL: page}
	if r.Head.Repo != nil {
		head, err := r.Head.Repo.ref()
		if err != nil {
			return PullRequest{}, err
		}
		pr.HeadRepositoryID = head.ID
	}
	return pr, nil
}
