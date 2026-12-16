package github

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

const repoJSONBody = `{"id": 11, "name": "scenarios", "owner": {"login": "alice"}, "private": true,
 "archived": false, "disabled": false, "default_branch": "trunk", "fork": true,
 "html_url": "https://github.com/alice/scenarios",
 "permissions": {"admin": false, "push": true, "pull": true},
 "parent": {"id": 7, "name": "scenarios", "owner": {"login": "lab"}},
 "source": {"id": 5, "name": "scenarios-root", "owner": {"login": "org"}}}`

// TestGetRepositoryReadsIdentityNetworkAndPermissions covers: get repository reads identity network and permissions.
func TestGetRepositoryReadsIdentityNetworkAndPermissions(t *testing.T) {
	cl, ft := newTestClient(t, http.StatusOK, repoJSONBody)
	repo, err := cl.GetRepository(context.Background(), testAccessToken, "alice", "scenarios")
	if err != nil {
		t.Fatalf("GetRepository: %v", err)
	}
	if repo.ID != 11 || repo.Owner != "alice" || repo.DefaultBranch != "trunk" || !repo.Fork || !repo.Private || !repo.CanPush || !repo.CanPull {
		t.Fatalf("repository = %+v", repo)
	}
	if repo.Parent == nil || repo.Parent.ID != 7 || repo.Source == nil || repo.Source.Owner != "org" {
		t.Fatalf("network = %+v / %+v", repo.Parent, repo.Source)
	}
	reqs := ft.seen()
	if len(reqs) != 1 || reqs[0].url != "https://api.github.com/repos/alice/scenarios" {
		t.Fatalf("requests = %+v", reqs)
	}
	if got := reqs[0].header.Get("Authorization"); got != "Bearer "+testAccessToken {
		t.Fatalf("Authorization = %q", got)
	}
	if strings.Contains(reqs[0].url, testAccessToken) {
		t.Fatal("token in URL")
	}
}

// TestGetRepositoryRefusals covers: get repository refusals.
func TestGetRepositoryRefusals(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name   string
		status int
		body   string
		header []string
		want   error
	}{
		{"not found", http.StatusNotFound, `{}`, nil, ErrNotFound},
		{"unauthorized", http.StatusUnauthorized, `{}`, nil, ErrUnauthorized},
		{"forbidden", http.StatusForbidden, `{}`, nil, ErrForbidden},
		{"rate limited", http.StatusForbidden, `{}`, []string{"X-RateLimit-Remaining", "0", "X-RateLimit-Reset", "1700000060"}, ErrRateLimited},
		{"server error", http.StatusBadGateway, ``, nil, ErrUnavailable},
		{"moved", http.StatusMovedPermanently, ``, []string{"Location", "https://api.github.com/repositories/11"}, ErrMoved},
		{"not json", http.StatusOK, `<html>`, nil, ErrInvalidResponse},
		{"missing identity", http.StatusOK, `{"name": "x"}`, nil, ErrInvalidResponse},
		{"missing branch", http.StatusOK, `{"id": 1, "name": "x", "owner": {"login": "a"}, "fork": false, "private": false}`, nil, ErrInvalidResponse},
		{"fork without parent", http.StatusOK, `{"id": 1, "name": "x", "owner": {"login": "a"}, "fork": true, "private": false, "default_branch": "main"}`, nil, ErrInvalidResponse},
		{"control in branch", http.StatusOK, `{"id": 1, "name": "x", "owner": {"login": "a"}, "fork": false, "private": false, "default_branch": "a\u0007"}`, nil, ErrInvalidResponse},
		{"malformed identity", http.StatusOK, `{"id": 1, "name": "x", "owner": {"login": "a b"}, "fork": false, "private": false, "default_branch": "main"}`, nil, ErrInvalidResponse},
		{"bad parent", http.StatusOK, `{"id": 1, "name": "x", "owner": {"login": "a"}, "fork": true, "private": false, "default_branch": "main", "parent": {"id": 0}}`, nil, ErrInvalidResponse},
		{"bad source", http.StatusOK, `{"id": 1, "name": "x", "owner": {"login": "a"}, "fork": true, "private": false, "default_branch": "main", "parent": {"id": 2, "name": "x", "owner": {"login": "b"}}, "source": {"id": 0}}`, nil, ErrInvalidResponse},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cl, _ := newTestClient(t, c.status, c.body, c.header...)
			_, err := cl.GetRepository(ctx, testAccessToken, "alice", "scenarios")
			if !errors.Is(err, c.want) {
				t.Fatalf("err = %v, want %v", err, c.want)
			}
			assertNoSecrets(t, err)
		})
	}
	cl, ft := newTestClient(t, http.StatusOK, repoJSONBody)
	for _, bad := range [][2]string{{"", "x"}, {"a", ""}, {"-a", "x"}, {"a", ".."}, {"a", "x.git"}, {"a", "x/y"}, {"a/b", "x"}} {
		if _, err := cl.GetRepository(ctx, testAccessToken, bad[0], bad[1]); !errors.Is(err, ErrInvalidRepositoryName) {
			t.Fatalf("GetRepository(%q) = %v", bad, err)
		}
	}
	if n := len(ft.seen()); n != 0 {
		t.Fatalf("%d requests sent for invalid names", n)
	}
}

// TestGetTreeListsRecursivelyWithinItsOwnLimit covers: get tree lists recursively within its own limit.
func TestGetTreeListsRecursivelyWithinItsOwnLimit(t *testing.T) {
	body := `{"sha": "0123456789abcdef0123456789abcdef01234567", "truncated": false, "tree": [
	 {"path": "scenarios/a/src/scenario.yaml", "type": "blob"},
	 {"path": "scenarios/a/src", "type": "tree"}]}`
	cl, ft := newTestClient(t, http.StatusOK, body)
	tree, err := cl.GetTree(context.Background(), testAccessToken, "alice", "scenarios", "feature/x", 1<<20)
	if err != nil || len(tree.Entries) != 2 || tree.Entries[0].Type != "blob" || tree.Truncated {
		t.Fatalf("GetTree = %+v, %v", tree, err)
	}
	if got := ft.seen()[0].url; got != "https://api.github.com/repos/alice/scenarios/git/trees/feature%2Fx?recursive=1" {
		t.Fatalf("tree URL = %q", got)
	}
	// The listing has its own byte limit, separate from the client's.
	if _, err := cl.GetTree(context.Background(), testAccessToken, "alice", "scenarios", "main", 16); !errors.Is(err, ErrInvalidResponse) {
		t.Fatalf("GetTree over its limit = %v", err)
	}
	for _, bad := range []string{"", "a..b", "a\x00b", "a\x7fb", "\xff", strings.Repeat("b", 256)} {
		if _, err := cl.GetTree(context.Background(), testAccessToken, "alice", "scenarios", bad, 1<<20); !errors.Is(err, ErrInvalidBranchName) {
			t.Fatalf("GetTree(%q) = %v", bad, err)
		}
	}
	// Any branch Git accepts reaches GitHub, escaped as one path segment
	cl, ft = newTestClient(t, http.StatusOK, body)
	if _, err := cl.GetTree(context.Background(), testAccessToken, "alice", "scenarios", "fix+v2@é", 1<<20); err != nil {
		t.Fatalf("GetTree(fix+v2@é) = %v", err)
	}
	if got := ft.seen()[0].url; got != "https://api.github.com/repos/alice/scenarios/git/trees/fix+v2@%C3%A9?recursive=1" {
		t.Fatalf("tree URL = %q", got)
	}
	if _, err := cl.GetTree(context.Background(), testAccessToken, "x/y", "scenarios", "main", 1<<20); !errors.Is(err, ErrInvalidRepositoryName) {
		t.Fatalf("GetTree with an invalid owner = %v", err)
	}
	if _, err := cl.GetTree(context.Background(), testAccessToken, "alice", "scenarios", "main", 0); err == nil {
		t.Fatal("GetTree with a zero limit accepted")
	}
	for _, malformed := range []string{`{"tree": [{"path": "x"}]}`, `{"tree": [{"type": "blob"}]}`, `nope`} {
		cl, _ := newTestClient(t, http.StatusOK, malformed)
		if _, err := cl.GetTree(context.Background(), testAccessToken, "alice", "scenarios", "main", 1<<20); !errors.Is(err, ErrInvalidResponse) {
			t.Fatalf("GetTree(%q) = %v", malformed, err)
		}
	}
}

// TestGitURLIsBuiltFromTheConstantHost covers: git URL is built from the constant host.
func TestGitURLIsBuiltFromTheConstantHost(t *testing.T) {
	got, err := GitURL("alice", "scenarios.v2")
	if err != nil || got != "https://github.com/alice/scenarios.v2.git" {
		t.Fatalf("GitURL = %q, %v", got, err)
	}
	if _, err := GitURL("alice", "../x"); !errors.Is(err, ErrInvalidRepositoryName) {
		t.Fatalf("GitURL(traversal) = %v", err)
	}
}

// TestInstallationURL covers: installation URL.
func TestInstallationURL(t *testing.T) {
	if got := InstallationURL("heracles-example"); got != "https://github.com/apps/heracles-example/installations/new" {
		t.Fatalf("InstallationURL = %q", got)
	}
	if got := InstallationURL(""); got != "" {
		t.Fatalf("InstallationURL(empty) = %q, want empty", got)
	}
}

// TestGitHTTPClientOnlyReachesGitHubOverHTTPS covers: git HTTP client only reaches GitHub over HTTPS.
func TestGitHTTPClientOnlyReachesGitHubOverHTTPS(t *testing.T) {
	var sent atomic.Int32
	base := roundTrip(func(r *http.Request) (*http.Response, error) {
		sent.Add(1)
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
	})
	client := NewGitHTTPClient(GitClientOptions{Transport: base})
	for _, target := range []string{
		"http://github.com/alice/x.git/info/refs",
		"https://api.github.com/alice/x.git/info/refs",
		"https://github.com.evil.example/alice/x.git/info/refs",
		"https://user:pass@github.com/alice/x.git/info/refs",
	} {
		req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, target, http.NoBody)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Basic secret")
		if resp, err := client.Do(req); !errors.Is(err, ErrGitHostRefused) {
			if resp != nil {
				_ = resp.Body.Close()
			}
			t.Fatalf("Do(%s) = %v, want ErrGitHostRefused", target, err)
		}
	}
	if sent.Load() != 0 {
		t.Fatalf("%d refused requests reached the transport", sent.Load())
	}
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, "https://github.com/alice/x.git/info/refs", http.NoBody)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("Do(github.com) = %v", err)
	}
	_ = resp.Body.Close()
	if sent.Load() != 1 {
		t.Fatalf("the GitHub request was not sent")
	}
	// A redirect is never followed, even to GitHub itself.
	redirecting := NewGitHTTPClient(GitClientOptions{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		h := http.Header{"Location": {"https://github.com/other/x.git/info/refs"}}
		return &http.Response{StatusCode: http.StatusMovedPermanently, Header: h, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
	})})
	req, _ = http.NewRequestWithContext(context.Background(), http.MethodGet, "https://github.com/alice/x.git/info/refs", http.NoBody)
	if resp, err := redirecting.Do(req); !errors.Is(err, ErrMoved) {
		if resp != nil {
			_ = resp.Body.Close()
		}
		t.Fatalf("redirect = %v, want ErrMoved", err)
	}
	// The production transport is built when none is injected.
	if c := NewGitHTTPClient(GitClientOptions{}); c.Transport == nil {
		t.Fatal("no transport")
	}
}

// roundTrip adapts a function to http.RoundTripper.
type roundTrip func(*http.Request) (*http.Response, error)

// RoundTrip records or answers req as the test configured.
func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// TestGetRepositoryAcceptsAnyGitBranch keeps a default branch Git accepts
// beyond plain ASCII.
func TestGetRepositoryAcceptsAnyGitBranch(t *testing.T) {
	body := strings.Replace(repoJSONBody, `"default_branch": "trunk"`, `"default_branch": "release+v2@é"`, 1)
	cl, _ := newTestClient(t, http.StatusOK, body)
	if repo, err := cl.GetRepository(context.Background(), testAccessToken, "alice", "scenarios"); err != nil || repo.DefaultBranch != "release+v2@é" {
		t.Fatalf("repository = %+v, %v", repo, err)
	}
}

// TestValidateRepositoryNameBoundaries pins the owner and name length and
// suffix rules.
func TestValidateRepositoryNameBoundaries(t *testing.T) {
	ok := [][2]string{{strings.Repeat("a", 39), "x"}, {"a", strings.Repeat("n", 100)}, {"a", ".x"}, {"a-b", "x_y.z"}}
	bad := [][2]string{{strings.Repeat("a", 40), "x"}, {"a", strings.Repeat("n", 101)}, {"a", "."}, {"a", "x.GIT"}, {"a--b", "x"}, {"a-", "x"}}
	for _, c := range ok {
		if err := ValidateRepositoryName(c[0], c[1]); err != nil {
			t.Fatalf("ValidateRepositoryName(%q) = %v", c, err)
		}
	}
	for _, c := range bad {
		if err := ValidateRepositoryName(c[0], c[1]); !errors.Is(err, ErrInvalidRepositoryName) {
			t.Fatalf("ValidateRepositoryName(%q) = %v", c, err)
		}
	}
}
