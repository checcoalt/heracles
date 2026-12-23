package github

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

// prLimits are generous limits for the tests.
var prLimits = PullRequestLimits{MaxBytes: 1 << 20, MaxMessageBytes: 200}

// prBody renders one pull request object of base lab/plant, head branch work.
func prBody(number int, state, headOwner string, headID int64, headSHA string) string {
	headRepo := "null"
	if headOwner != "" {
		headRepo = fmt.Sprintf(`{"id": %d, "name": "plant", "owner": {"login": %q}}`, headID, headOwner)
	}
	return fmt.Sprintf(`{"number": %d, "state": %q, "draft": false, "title": "Tune the PID — ünïcode",
 "html_url": "https://github.com/lab/plant/pull/%d", "created_at": "2026-10-06T10:00:00Z",
 "user": {"login": "ada"},
 "head": {"ref": %q, "sha": %q, "repo": %s},
 "base": {"ref": "trunk", "sha": "%s", "repo": {"id": 7, "name": "plant", "owner": {"login": "lab"}}}}`,
		number, state, number, "work", headSHA, headRepo, strings.Repeat("b", 40))
}

// TestOpenPullRequestsAsksForTheOpenOnesOfThePair checks the one request
// sent and the pull requests read, one of a deleted fork included.
func TestOpenPullRequestsAsksForTheOpenOnesOfThePair(t *testing.T) {
	sha := strings.Repeat("a", 40)
	cl, ft := newTestClient(t, http.StatusOK, "["+prBody(3, "open", "me", 9, sha)+","+prBody(1, "open", "", 0, sha)+"]")
	prs, err := cl.OpenPullRequests(context.Background(), testAccessToken, "lab", "plant", PullRequestQuery{Head: "me:work", Base: "trunk"}, prLimits)
	if err != nil || len(prs) != 2 {
		t.Fatalf("OpenPullRequests = %+v, %v", prs, err)
	}
	if pr := prs[0]; pr.Number != 3 || pr.State != "open" || pr.HTMLURL != "https://github.com/lab/plant/pull/3" ||
		pr.Author != "ada" || pr.Head.Repository == nil || pr.Head.Repository.ID != 9 || pr.Head.Branch != "work" ||
		pr.Head.SHA != sha || pr.Base.Repository.ID != 7 || pr.Base.Branch != "trunk" || pr.Title != "Tune the PID \u2014 \u00fcn\u00efcode" {
		t.Fatalf("pull request = %+v", pr)
	}
	if prs[1].Head.Repository != nil {
		t.Fatalf("a pull request whose fork was deleted names a head repository: %+v", prs[1])
	}
	reqs := ft.seen()
	if len(reqs) != 1 {
		t.Fatalf("requests = %+v", reqs)
	}
	q, err := url.Parse(reqs[0].url)
	if err != nil || q.Host != apiHost || q.Path != "/repos/lab/plant/pulls" || q.Query().Get("state") != "open" ||
		q.Query().Get("head") != "me:work" || q.Query().Get("base") != "trunk" {
		t.Fatalf("request = %s", reqs[0].url)
	}
	if _, err := cl.OpenPullRequests(context.Background(), testAccessToken, "lab", "x/y", PullRequestQuery{}, prLimits); !errors.Is(err, ErrInvalidRepositoryName) {
		t.Fatalf("invalid repository = %v", err)
	}
}

// TestPullRequestResponsesAreValidated covers: pull request responses are validated.
func TestPullRequestResponsesAreValidated(t *testing.T) {
	sha := strings.Repeat("a", 40)
	good := prBody(4, "open", "me", 9, sha)
	cases := map[string]string{
		"page of another number":   strings.Replace(good, "/pull/4", "/pull/5", 1),
		"page of another repo":     strings.Replace(good, "github.com/lab/plant", "github.com/evil/plant", 1),
		"page off GitHub":          strings.Replace(good, "https://github.com/lab", "https://evil.example/lab", 1),
		"base of another repo":     strings.Replace(good, `"owner": {"login": "lab"}`, `"owner": {"login": "else"}`, 1),
		"short head commit":        strings.Replace(good, sha, "abc", 1),
		"unknown state":            strings.Replace(good, `"state": "open"`, `"state": "merged"`, 1),
		"no number":                strings.Replace(good, `"number": 4,`, ``, 1),
		"base without repository":  strings.Replace(good, `"repo": {"id": 7, "name": "plant", "owner": {"login": "lab"}}`, `"repo": null`, 1),
		"repository without an id": strings.Replace(good, `{"id": 9,`, `{"id": 0,`, 1),
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			cl, _ := newTestClient(t, http.StatusOK, "["+body+"]")
			if _, err := cl.OpenPullRequests(context.Background(), testAccessToken, "lab", "plant", PullRequestQuery{Head: "me:work", Base: "trunk"}, prLimits); !errors.Is(err, ErrInvalidResponse) {
				t.Fatalf("err = %v, want ErrInvalidResponse", err)
			}
		})
	}
	cl, _ := newTestClient(t, http.StatusOK, "{")
	if _, err := cl.OpenPullRequests(context.Background(), testAccessToken, "lab", "plant", PullRequestQuery{}, prLimits); !errors.Is(err, ErrInvalidResponse) {
		t.Fatalf("not JSON = %v", err)
	}
}

// TestCreatePullRequestSendsThePairAndReadsTheAnswer covers: create pull request sends the pair and reads the answer.
func TestCreatePullRequestSendsThePairAndReadsTheAnswer(t *testing.T) {
	sha := strings.Repeat("a", 40)
	cl, ft := newTestClient(t, http.StatusCreated, prBody(8, "open", "me", 9, sha))
	pr, err := cl.CreatePullRequest(context.Background(), testAccessToken, "lab", "plant", NewPullRequest{Title: "T", Body: "B", Head: "me:work", HeadRepo: "plant", Base: "trunk"}, prLimits)
	if err != nil || pr.Number != 8 || pr.Head.SHA != sha {
		t.Fatalf("CreatePullRequest = %+v, %v", pr, err)
	}
	reqs := ft.seen()
	if len(reqs) != 1 || reqs[0].method != http.MethodPost || reqs[0].url != "https://api.github.com/repos/lab/plant/pulls" || reqs[0].header.Get("Content-Type") != "application/json" {
		t.Fatalf("request = %+v", reqs)
	}
	var sent map[string]string
	if err := json.Unmarshal([]byte(reqs[0].body), &sent); err != nil {
		t.Fatal(err)
	}
	if sent["title"] != "T" || sent["body"] != "B" || sent["head"] != "me:work" || sent["head_repo"] != "plant" || sent["base"] != "trunk" {
		t.Fatalf("payload = %v", sent)
	}
	cl, ft = newTestClient(t, http.StatusCreated, prBody(9, "open", "lab", 7, sha))
	if _, err := cl.CreatePullRequest(context.Background(), testAccessToken, "lab", "plant", NewPullRequest{Title: "T", Head: "work", Base: "trunk"}, prLimits); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(ft.seen()[0].body, "head_repo") {
		t.Fatal("head_repo sent for a same-repository pull request")
	}
}

// TestCreatePullRequestRefusals covers: create pull request refusals.
func TestCreatePullRequestRefusals(t *testing.T) {
	long := strings.Repeat("x", 500)
	cases := []struct {
		name   string
		status int
		body   string
		header []string
		check  func(error) bool
	}{
		{"validation", http.StatusUnprocessableEntity, `{"message": "Validation Failed", "errors": [{"message": "A pull request already exists for me:work."}, {"code": "custom"}]}`, nil, func(err error) bool {
			var v *ValidationError
			return errors.As(err, &v) && len(v.Messages) == 3 && v.Messages[1] == "A pull request already exists for me:work." && !errors.Is(err, ErrOutcomeUnknown)
		}},
		{"validation bounded, later reasons dropped", http.StatusUnprocessableEntity, `{"message": "` + long + `", "errors": [{"message": "dropped"}]}`, nil, func(err error) bool {
			var v *ValidationError
			return errors.As(err, &v) && len(v.Messages) == 1 && len(v.Messages[0]) == 200
		}},
		{"validation not JSON", http.StatusUnprocessableEntity, `<html>`, nil, func(err error) bool {
			var v *ValidationError
			return errors.As(err, &v) && len(v.Messages) == 0 && v.Error() == "github: validation failed"
		}},
		{"forbidden", http.StatusForbidden, `{}`, nil, func(err error) bool { return errors.Is(err, ErrForbidden) }},
		{"rate limited", http.StatusTooManyRequests, `{}`, []string{"Retry-After", "30"}, func(err error) bool {
			var rl *RateLimitError
			return errors.As(err, &rl) && rl.RetryAfter == 30*time.Second
		}},
		{"not found", http.StatusNotFound, `{}`, nil, func(err error) bool { return errors.Is(err, ErrNotFound) }},
		{"unauthorized", http.StatusUnauthorized, `{}`, nil, func(err error) bool { return errors.Is(err, ErrUnauthorized) }},
		{"server error after sending", http.StatusBadGateway, ``, nil, func(err error) bool { return errors.Is(err, ErrOutcomeUnknown) }},
		{"redirect", http.StatusTemporaryRedirect, ``, []string{"Location", "https://api.github.com/x"}, func(err error) bool {
			return errors.Is(err, ErrMoved) && !errors.Is(err, ErrOutcomeUnknown)
		}},
		{"created, answer unreadable", http.StatusCreated, strings.Repeat("z", 2<<20), nil, func(err error) bool { return errors.Is(err, ErrOutcomeUnknown) }},
		{"created, answer invalid", http.StatusCreated, `{"number": 1}`, nil, func(err error) bool {
			return errors.Is(err, ErrOutcomeUnknown) && errors.Is(err, ErrInvalidResponse)
		}},
		{"created, answer not JSON", http.StatusCreated, `<html>`, nil, func(err error) bool { return errors.Is(err, ErrOutcomeUnknown) }},
		{"accepted, not created", http.StatusAccepted, ``, nil, func(err error) bool { return errors.Is(err, ErrOutcomeUnknown) }},
		{"unexpected status", http.StatusTeapot, ``, nil, func(err error) bool {
			return errors.Is(err, ErrInvalidResponse) && !errors.Is(err, ErrOutcomeUnknown)
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cl, _ := newTestClient(t, c.status, c.body, c.header...)
			_, err := cl.CreatePullRequest(context.Background(), testAccessToken, "lab", "plant", NewPullRequest{Title: "T", Head: "me:work", Base: "trunk"}, prLimits)
			if !c.check(err) {
				t.Fatalf("err = %v", err)
			}
			assertNoSecrets(t, err)
		})
	}
	cl, ft := newTestClient(t, http.StatusCreated, "{}")
	if _, err := cl.CreatePullRequest(context.Background(), testAccessToken, "-lab", "plant", NewPullRequest{}, prLimits); !errors.Is(err, ErrInvalidRepositoryName) {
		t.Fatalf("invalid repository = %v", err)
	}
	if _, err := cl.CreatePullRequest(context.Background(), testAccessToken, "lab", "plant", NewPullRequest{}, PullRequestLimits{}); err == nil {
		t.Fatal("zero limits accepted")
	}
	if n := len(ft.seen()); n != 0 {
		t.Fatalf("%d requests sent for refused calls", n)
	}
	// A 422 larger than the response limit keeps no reason
	small := prLimits
	small.MaxBytes = 8
	cl, _ = newTestClient(t, http.StatusUnprocessableEntity, `{"message": "Validation Failed"}`)
	var v *ValidationError
	if _, err := cl.CreatePullRequest(context.Background(), testAccessToken, "lab", "plant", NewPullRequest{Title: "T", Head: "me:work", Base: "trunk"}, small); !errors.As(err, &v) || len(v.Messages) != 0 {
		t.Fatalf("oversized 422 = %v", err)
	}
}

// TestPullRequestTitleIsPrintable drops control and bidi characters from a
// title.
func TestPullRequestTitleIsPrintable(t *testing.T) {
	body := strings.Replace(prBody(4, "open", "me", 9, strings.Repeat("a", 40)), "Tune the PID", `Tune\u202e the\u0007 PID`, 1)
	cl, _ := newTestClient(t, http.StatusOK, "["+body+"]")
	list, err := cl.OpenPullRequests(context.Background(), testAccessToken, "lab", "plant", PullRequestQuery{}, prLimits)
	if err != nil || list[0].Title != "Tune the PID — ünïcode" {
		t.Fatalf("listing = %+v, %v", list, err)
	}
}

// TestCreatePullRequestSeparatesCertainFromUncertainFailures covers: create pull request separates certain from uncertain failures.
func TestCreatePullRequestSeparatesCertainFromUncertainFailures(t *testing.T) {
	// Never connected: certain, and said to be not sent.
	refused := newPipeClient(t, func() (net.Conn, error) { return nil, errors.New("dial tcp: connection refused") })
	_, err := refused.CreatePullRequest(context.Background(), testAccessToken, "lab", "plant", NewPullRequest{Title: "T", Head: "me:work", Base: "trunk"}, prLimits)
	if !errors.Is(err, ErrNotSent) || errors.Is(err, ErrOutcomeUnknown) {
		t.Fatalf("refused connection = %v, want a certain failure", err)
	}
	// GitHub read the whole request, then nothing came back before the
	// deadline: the pull request may exist.
	received := make(chan string, 1)
	hang := newPipeClient(t, func() (net.Conn, error) {
		client, server := net.Pipe()
		go func() {
			defer func() { _ = server.Close() }()
			reader := bufio.NewReader(server)
			req, err := http.ReadRequest(reader)
			if err != nil {
				received <- ""
				return
			}
			body, _ := io.ReadAll(req.Body)
			received <- string(body)
			// Never answer: wait until the client gives up and closes
			_, _ = io.Copy(io.Discard, reader)
		}()
		return client, nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	_, err = hang.CreatePullRequest(ctx, testAccessToken, "lab", "plant", NewPullRequest{Title: "T", Head: "me:work", Base: "trunk"}, prLimits)
	if !errors.Is(err, ErrOutcomeUnknown) {
		t.Fatalf("timeout after sending = %v, want ErrOutcomeUnknown", err)
	}
	if body := <-received; !strings.Contains(body, `"head":"me:work"`) {
		t.Fatalf("the server did not receive the request: %q", body)
	}
	assertNoSecrets(t, err)
}
