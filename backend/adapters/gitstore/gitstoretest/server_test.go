package gitstoretest_test

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"heracles/backend/adapters/gitstore"
	"heracles/backend/adapters/gitstore/gitstoretest"
)

var limits = gitstore.TransferLimits{MaxBytes: 64 << 20, MaxObjects: 10_000, MaxObjectBytes: 16 << 20, MaxMessageBytes: 512}

// seeded is a server with owner/repo holding branch main at a commit of
// one regular and one executable file; it returns the commit.
func seeded(t *testing.T) (*gitstoretest.Server, string) {
	t.Helper()
	srv := gitstoretest.New(t)
	st := srv.Repo("owner", "repo")
	defer func() { _ = st.Close() }()
	head := gitstoretest.Commit(t, st, "", "", map[string]string{"a.txt": "a", "run.sh": "#!/bin/sh"}, "root")
	if err := st.CreateBranch("main", head); err != nil {
		t.Fatal(err)
	}
	return srv, head
}

// local is an empty bare store under t's temp dir.
func local(t *testing.T) *gitstore.Store {
	t.Helper()
	st, err := gitstore.Init(t.Context(), filepath.Join(t.TempDir(), "local.git"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

// remote is a client of owner/repo on srv with the accepted token.
func remote(srv *gitstoretest.Server) *gitstore.Remote {
	return gitstore.NewRemote(srv.Client(), srv.URL("owner", "repo"), gitstoretest.AccessValue)
}

// get sends a GET to path on srv, with the token when auth is set.
func get(t *testing.T, srv *gitstoretest.Server, method, path string, auth bool) int {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), method, srv.BaseURL()+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if auth {
		req.SetBasicAuth("x-access-token", gitstoretest.AccessValue)
	}
	client := srv.Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

// TestServerAnswersLikeGitHubAtTheBoundary checks authentication, routing,
// read-only, failing and redirect answers.
func TestServerAnswersLikeGitHubAtTheBoundary(t *testing.T) {
	srv, _ := seeded(t)
	refs := "/owner/repo.git/info/refs?service=git-upload-pack"
	cases := []struct {
		name   string
		method string
		path   string
		auth   bool
		want   int
	}{
		{"no credential", http.MethodGet, refs, false, http.StatusUnauthorized},
		{"advertisement", http.MethodGet, refs, true, http.StatusOK},
		{"not a repository path", http.MethodGet, "/owner/repo/info/refs", true, http.StatusNotFound},
		{"unknown repository", http.MethodGet, "/owner/other.git/info/refs?service=git-upload-pack", true, http.StatusNotFound},
		{"unknown endpoint", http.MethodDelete, "/owner/repo.git/info/refs", true, http.StatusNotFound},
	}
	for _, tc := range cases {
		if got := get(t, srv, tc.method, tc.path, tc.auth); got != tc.want {
			t.Errorf("%s: status %d, want %d", tc.name, got, tc.want)
		}
	}
	if got := srv.Paths(); len(got) != len(cases) || got[0] != "/owner/repo.git/info/refs" {
		t.Errorf("Paths = %v", got)
	}
	if got := srv.Auths(); got[0] != "" || !strings.HasPrefix(got[1], "Basic ") {
		t.Errorf("Auths = %v", got)
	}

	srv.SetReadOnly(true)
	if got := get(t, srv, http.MethodGet, "/owner/repo.git/info/refs?service=git-receive-pack", true); got != http.StatusForbidden {
		t.Errorf("read-only receive-pack advertisement: %d", got)
	}
	srv.SetReadOnly(false)
	srv.FailRequests(1)
	if got := get(t, srv, http.MethodGet, refs, true); got != http.StatusServiceUnavailable {
		t.Errorf("failing request: %d", got)
	}
	if got := get(t, srv, http.MethodGet, refs, true); got != http.StatusOK {
		t.Errorf("after the failures: %d", got)
	}
	srv.SetRedirect(true)
	if got := get(t, srv, http.MethodGet, refs, false); got != http.StatusMovedPermanently {
		t.Errorf("redirect: %d", got)
	}
}

// TestServerServesFullHistoryWithAndWithoutSideband checks that a fetch gets
// complete history with and without side band.
func TestServerServesFullHistoryWithAndWithoutSideband(t *testing.T) {
	for _, sideband := range []bool{false, true} {
		srv, head := seeded(t)
		srv.SetSideband(sideband)
		pack := filepath.Join(t.TempDir(), "in.pack")
		report, err := remote(srv).Fetch(context.Background(), []string{"main"}, nil, pack, limits)
		if err != nil {
			t.Fatalf("sideband %v: %v", sideband, err)
		}
		if report.Heads["main"] != head || !report.Pack {
			t.Fatalf("sideband %v: report %+v", sideband, report)
		}
		dest := local(t)
		if err := dest.InstallPack(pack); err != nil {
			t.Fatal(err)
		}
		if err := dest.VerifyComplete([]string{head}, nil); err != nil {
			t.Errorf("sideband %v: %v", sideband, err)
		}
	}
	if got := gitstoretest.New(t).Branch("owner", "absent", "main"); got != "" {
		t.Errorf("Branch of an empty repository = %q", got)
	}
}

// pushable returns a local store holding head plus a child commit.
func pushable(t *testing.T, srv *gitstoretest.Server, head string) (*gitstore.Store, string) {
	t.Helper()
	dest := local(t)
	pack := filepath.Join(t.TempDir(), "in.pack")
	if _, err := remote(srv).Fetch(context.Background(), []string{"main"}, nil, pack, limits); err != nil {
		t.Fatal(err)
	}
	if err := dest.InstallPack(pack); err != nil {
		t.Fatal(err)
	}
	return dest, gitstoretest.Commit(t, dest, head, "", map[string]string{"b.txt": "b"}, "child")
}

// TestServerAppliesPushesWithCompareAndSet checks refusals, the server's own
// compare-and-set and an accepted push.
func TestServerAppliesPushesWithCompareAndSet(t *testing.T) {
	srv, head := seeded(t)
	dest, next := pushable(t, srv, head)
	update := gitstore.RefUpdate{Branch: "main", Old: head, New: next}

	srv.RejectWith("protected branch")
	var refused *gitstore.PushRejectedError
	if err := remote(srv).Push(context.Background(), dest, update, limits); !errors.As(err, &refused) || refused.Reason != "protected branch" {
		t.Fatalf("rejected push: %v", err)
	}
	srv.RejectWith("")

	// The branch moves after the advertisement: the server's own CAS refuses.
	srv.BeforeApply(func() {
		st := srv.Repo("owner", "repo")
		defer func() { _ = st.Close() }()
		other := gitstoretest.Commit(t, st, head, "", map[string]string{"c.txt": "c"}, "elsewhere")
		if err := st.UpdateBranch("main", head, other); err != nil {
			t.Error(err)
		}
	})
	if err := remote(srv).Push(context.Background(), dest, update, limits); !errors.As(err, &refused) || refused.Reason != "failed to lock" {
		t.Fatalf("moved during the push: %v", err)
	}
	srv.BeforeApply(nil)

	srv2, head2 := seeded(t)
	dest2, next2 := pushable(t, srv2, head2)
	if err := remote(srv2).Push(context.Background(), dest2, gitstore.RefUpdate{Branch: "main", Old: head2, New: next2}, limits); err != nil {
		t.Fatal(err)
	}
	if got := srv2.Branch("owner", "repo", "main"); got != next2 {
		t.Errorf("main = %s, want %s", got, next2)
	}
	if srv2.Pushes.Load() != 1 {
		t.Errorf("Pushes = %d", srv2.Pushes.Load())
	}
}

// TestServerHangsBeforeOrAfterApplying checks that a hang before the apply
// leaves the branch and a hang after it moves the branch, both uncertain to
// the client.
func TestServerHangsBeforeOrAfterApplying(t *testing.T) {
	for _, after := range []bool{false, true} {
		srv, head := seeded(t)
		dest, next := pushable(t, srv, head)
		// Cancel once the server holds the request, never on a timer
		ctx, cancel := context.WithCancel(context.Background())
		if after {
			srv.HangAfterApply(true)
			srv.AfterApply(cancel)
		} else {
			srv.HangBeforeApply(true)
			srv.BeforeApply(cancel)
		}
		err := remote(srv).Push(ctx, dest, gitstore.RefUpdate{Branch: "main", Old: head, New: next}, limits)
		cancel()
		if !errors.Is(err, gitstore.ErrOutcomeUnknown) {
			t.Fatalf("after %v: %v", after, err)
		}
		want := head
		if after {
			want = next
		}
		if got := srv.Branch("owner", "repo", "main"); got != want {
			t.Errorf("after %v: main = %s, want %s", after, got, want)
		}
	}
}

// TestServerAfterApplyRunsOnceTheReferenceMoved pins the hook's place: it
// runs with the branch already at the pushed commit, before the client
// hears anything, so what it ends is ended between the apply and the
// answer -- the order a test of an uncertain push relies on.
func TestServerAfterApplyRunsOnceTheReferenceMoved(t *testing.T) {
	srv, head := seeded(t)
	dest, next := pushable(t, srv, head)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	observed := make(chan string, 1)
	srv.HangAfterApply(true)
	srv.AfterApply(func() {
		observed <- srv.Branch("owner", "repo", "main")
		cancel()
	})
	err := remote(srv).Push(ctx, dest, gitstore.RefUpdate{Branch: "main", Old: head, New: next}, limits)
	if !errors.Is(err, gitstore.ErrOutcomeUnknown) {
		t.Fatalf("Push cut after the apply = %v, want ErrOutcomeUnknown", err)
	}
	select {
	case got := <-observed:
		if got != next {
			t.Fatalf("AfterApply saw main = %s, want %s", got, next)
		}
	default:
		t.Fatal("AfterApply did not run before the push returned")
	}
	if got := srv.Branch("owner", "repo", "main"); got != next {
		t.Fatalf("main = %s, want %s", got, next)
	}
}

// TestServerEndlessPackStopsWhenTheClientDoes checks that the endless pack's
// writer stops once the client stops reading.
func TestServerEndlessPackStopsWhenTheClientDoes(t *testing.T) {
	srv, _ := seeded(t)
	srv.SetEndless(true)
	small := gitstore.TransferLimits{MaxBytes: 1 << 20, MaxObjects: 10, MaxObjectBytes: 1 << 30}
	if _, err := remote(srv).Fetch(context.Background(), []string{"main"}, nil, filepath.Join(t.TempDir(), "in.pack"), small); err == nil {
		t.Fatal("an endless pack was accepted")
	}
	select {
	case err := <-srv.EndlessDone():
		if err == nil {
			t.Error("the writer ended without an error")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the endless writer never stopped")
	}
	if n := srv.EndlessWritten(); n == 0 || n > 64<<20 {
		t.Errorf("EndlessWritten = %d", n)
	}
}

// TestServerSilentReportAppliesThePushWithoutAnswering checks that a push
// answered without its report is applied on the server and uncertain to the
// client.
func TestServerSilentReportAppliesThePushWithoutAnswering(t *testing.T) {
	srv, head := seeded(t)
	dest, next := pushable(t, srv, head)
	srv.SetSilentReport(true)
	err := remote(srv).Push(context.Background(), dest, gitstore.RefUpdate{Branch: "main", Old: head, New: next}, limits)
	if !errors.Is(err, gitstore.ErrOutcomeUnknown) {
		t.Fatalf("Push without a report = %v, want ErrOutcomeUnknown", err)
	}
	if got := srv.Branch("owner", "repo", "main"); got != next {
		t.Fatalf("main = %s, want %s", got, next)
	}
}

// TestServerDeleteBranchRemovesItFromTheAdvertisement checks that a deleted
// branch reads as absent and is no longer advertised.
func TestServerDeleteBranchRemovesItFromTheAdvertisement(t *testing.T) {
	srv, head := seeded(t)
	st := srv.Repo("owner", "repo")
	if err := st.CreateBranch("work", head); err != nil {
		t.Fatal(err)
	}
	_ = st.Close()
	srv.DeleteBranch("owner", "repo", "main")
	if got := srv.Branch("owner", "repo", "main"); got != "" {
		t.Fatalf("deleted branch = %q, want absent", got)
	}
	refs, err := remote(srv).Branches(context.Background(), limits)
	if err != nil || len(refs) != 1 || refs[0].Name != "work" {
		t.Fatalf("Branches after the delete = %+v, %v", refs, err)
	}
}

// TestServerAddLinksCommitsASymlinkAndAGitlink checks that AddLinks moves
// the branch to a child commit holding a symlink and a submodule beside the
// existing files.
func TestServerAddLinksCommitsASymlinkAndAGitlink(t *testing.T) {
	srv, head := seeded(t)
	linked := srv.AddLinks("owner", "repo", "main", "")
	if got := srv.Branch("owner", "repo", "main"); got != linked {
		t.Fatalf("main = %s, want %s", got, linked)
	}
	st := srv.Repo("owner", "repo")
	defer func() { _ = st.Close() }()
	info, err := st.Commit(linked)
	if err != nil || len(info.Parents) != 1 || info.Parents[0] != head {
		t.Fatalf("Commit = %+v, %v", info, err)
	}
	entries, err := st.ListTree(linked, "")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range entries {
		got = append(got, e.Path+":"+e.Mode.String())
	}
	want := "a.txt:file,lib:submodule,link:symlink,run.sh:executable"
	if strings.Join(got, ",") != want {
		t.Fatalf("tree = %v, want %s", got, want)
	}
}
