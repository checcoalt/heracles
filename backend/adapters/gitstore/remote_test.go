package gitstore_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httptrace"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"heracles/backend/adapters/gitstore"
	"heracles/backend/adapters/gitstore/gitstoretest"
)

// generous are limits no test history comes close to.
var generous = gitstore.TransferLimits{MaxBytes: 64 << 20, MaxPushBytes: 64 << 20, MaxObjects: 10_000, MaxObjectBytes: 16 << 20, MaxMessageBytes: 512}

// localStore inits a bare store under t's temp dir.
func localStore(t *testing.T) *gitstore.Store {
	t.Helper()
	s, _ := localStoreAt(t)
	return s
}

// localStoreAt inits a bare store under t's temp dir and returns its path too.
func localStoreAt(t *testing.T) (*gitstore.Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "local.git")
	s, err := gitstore.Init(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, path
}

// remoteRepo is owner/repo on srv, with branch at a commit of files.
func remoteRepo(t *testing.T, srv *gitstoretest.Server, branch string, files map[string]string) string {
	t.Helper()
	st := srv.Repo("owner", "repo")
	defer func() { _ = st.Close() }()
	head := gitstoretest.Commit(t, st, "", "scenarios/a/src", files, "initial")
	if err := st.CreateBranch(branch, head); err != nil {
		t.Fatal(err)
	}
	return head
}

// fetchInto fetches branches from srv into dest and installs the pack.
func fetchInto(t *testing.T, srv *gitstoretest.Server, dest *gitstore.Store, branches []string) gitstore.FetchReport {
	t.Helper()
	haves, err := dest.Tips()
	if err != nil {
		t.Fatal(err)
	}
	pack := filepath.Join(t.TempDir(), "incoming.pack")
	report, err := gitstore.NewRemote(srv.Client(), srv.URL("owner", "repo"), gitstoretest.AccessValue).Fetch(context.Background(), branches, haves, pack, generous)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if report.Pack {
		if err := dest.InstallPack(pack); err != nil {
			t.Fatalf("InstallPack: %v", err)
		}
	}
	var tips []string
	for _, h := range report.Heads {
		tips = append(tips, h)
	}
	if err := dest.VerifyComplete(tips, haves); err != nil {
		t.Fatalf("VerifyComplete: %v", err)
	}
	return report
}

// remote is a client of owner/repo on srv with token.
func remote(srv *gitstoretest.Server, token string) *gitstore.Remote {
	return gitstore.NewRemote(srv.Client(), srv.URL("owner", "repo"), token)
}

// TestFetchFullHistoryAndOnlyWhatIsMissing checks that a fetch brings
// complete history and, on a second fetch, only what the store lacks.
func TestFetchFullHistoryAndOnlyWhatIsMissing(t *testing.T) {
	srv := gitstoretest.New(t)
	c1 := remoteRepo(t, srv, "trunk", map[string]string{"scenario.yaml": "a1"})
	st := srv.Repo("owner", "repo")
	c2 := gitstoretest.Commit(t, st, c1, "scenarios/b/src", map[string]string{"scenario.yaml": "b1"}, "b")
	if err := st.UpdateBranch("trunk", c1, c2); err != nil {
		t.Fatal(err)
	}
	_ = st.Close()
	local := localStore(t)
	report := fetchInto(t, srv, local, []string{"trunk", "absent"})
	if report.Heads["trunk"] != c2 || len(report.Heads) != 1 || !report.Pack {
		t.Fatalf("report = %+v", report)
	}
	// The whole history arrived: the first commit's tree is readable.
	if entries, err := local.ListTree(c1, "scenarios/a/src"); err != nil || len(entries) != 1 {
		t.Fatalf("history listing = %v, %v", entries, err)
	}
	if err := local.SetRemoteRef("origin/trunk", c2); err != nil {
		t.Fatal(err)
	}
	if again := fetchInto(t, srv, local, []string{"trunk"}); again.Pack {
		t.Fatalf("a fetch with nothing new downloaded a pack: %+v", again)
	}
	st = srv.Repo("owner", "repo")
	c3 := gitstoretest.Commit(t, st, c2, "scenarios/a/src", map[string]string{"scenario.yaml": "a2"}, "a2")
	if err := st.UpdateBranch("trunk", c2, c3); err != nil {
		t.Fatal(err)
	}
	_ = st.Close()
	if third := fetchInto(t, srv, local, []string{"trunk"}); !third.Pack || third.Heads["trunk"] != c3 {
		t.Fatalf("incremental fetch = %+v", third)
	}
	for _, p := range srv.Paths() {
		if strings.Contains(p, gitstoretest.AccessValue) {
			t.Fatalf("token in request path %q", p)
		}
	}
}

// TestFetchWithSideband checks that a fetch demultiplexes a side-band-64k
// answer.
func TestFetchWithSideband(t *testing.T) {
	srv := gitstoretest.New(t)
	srv.SetSideband(true)
	head := remoteRepo(t, srv, "main", map[string]string{"scenario.yaml": "x"})
	if report := fetchInto(t, srv, localStore(t), []string{"main"}); report.Heads["main"] != head {
		t.Fatalf("heads = %v", report.Heads)
	}
}

// TestBranches checks the listing, none for an empty repository, and the errors
// of a bad token, a missing repository and a failing server.
func TestBranches(t *testing.T) {
	srv := gitstoretest.New(t)
	head := remoteRepo(t, srv, "main", map[string]string{"scenario.yaml": "x"})
	st := srv.Repo("owner", "repo")
	if err := st.CreateBranch("feature/x", head); err != nil {
		t.Fatal(err)
	}
	_ = st.Close()
	ctx := context.Background()
	refs, err := remote(srv, gitstoretest.AccessValue).Branches(ctx, generous)
	if err != nil || len(refs) != 2 || refs[0].Name != "feature/x" || refs[1].Hash != head {
		t.Fatalf("Branches = %v, %v", refs, err)
	}
	if _, err := remote(srv, "wrong").Branches(ctx, generous); !errors.Is(err, gitstore.ErrRemoteUnauthorized) {
		t.Fatalf("Branches(bad token) = %v, want ErrRemoteUnauthorized", err)
	}
	missing := gitstore.NewRemote(srv.Client(), srv.URL("owner", "other"), gitstoretest.AccessValue)
	if _, err := missing.Branches(ctx, generous); !errors.Is(err, gitstore.ErrRemoteNotFound) {
		t.Fatalf("Branches(missing repo) = %v, want ErrRemoteNotFound", err)
	}
	_ = srv.Repo("owner", "empty").Close()
	empty := gitstore.NewRemote(srv.Client(), srv.URL("owner", "empty"), gitstoretest.AccessValue)
	if refs, err := empty.Branches(ctx, generous); err != nil || len(refs) != 0 {
		t.Fatalf("Branches(empty repo) = %v, %v", refs, err)
	}
	if report, err := empty.Fetch(ctx, []string{"main"}, nil, filepath.Join(t.TempDir(), "p"), generous); err != nil || report.Pack || len(report.Heads) != 0 {
		t.Fatalf("Fetch(empty repo) = %+v, %v", report, err)
	}
	srv.FailRequests(1)
	if _, err := remote(srv, gitstoretest.AccessValue).Fetch(ctx, []string{"main"}, nil, filepath.Join(t.TempDir(), "p"), generous); !errors.Is(err, gitstore.ErrRemoteUnavailable) {
		t.Fatalf("Fetch(503) = %v, want ErrRemoteUnavailable", err)
	}
}

// TestRedirectsAreRefusedAndTheTokenNeverFollows checks that a redirect fails
// with ErrRemoteMoved and no request reaches its target.
func TestRedirectsAreRefusedAndTheTokenNeverFollows(t *testing.T) {
	srv := gitstoretest.New(t)
	remoteRepo(t, srv, "main", map[string]string{"scenario.yaml": "x"})
	srv.SetRedirect(true)
	var elsewhere atomic.Int32
	client := srv.Client()
	base := client.Transport
	host := strings.TrimPrefix(srv.BaseURL(), "http://")
	client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != host {
			elsewhere.Add(1)
		}
		return base.RoundTrip(r)
	})
	r := gitstore.NewRemote(client, srv.URL("owner", "repo"), gitstoretest.AccessValue)
	if _, err := r.Branches(context.Background(), generous); !errors.Is(err, gitstore.ErrRemoteMoved) {
		t.Fatalf("Branches(redirect) = %v, want ErrRemoteMoved", err)
	}
	if elsewhere.Load() != 0 {
		t.Fatalf("%d requests followed the redirect", elsewhere.Load())
	}
}

// TestAFetchThatCannotWriteHereIsNotTheRemotesFailure checks a packfile that
// cannot be created keeps its own error.
func TestAFetchThatCannotWriteHereIsNotTheRemotesFailure(t *testing.T) {
	srv := gitstoretest.New(t)
	remoteRepo(t, srv, "main", map[string]string{"scenario.yaml": "x"})
	_, err := remote(srv, gitstoretest.AccessValue).Fetch(context.Background(), []string{"main"}, nil, filepath.Join(t.TempDir(), "gone", "p"), generous)
	if !errors.Is(err, os.ErrNotExist) || errors.Is(err, gitstore.ErrRemoteUnavailable) {
		t.Fatalf("Fetch into a missing folder = %v", err)
	}
}

// roundTripFunc adapts a function to http.RoundTripper.
type roundTripFunc func(*http.Request) (*http.Response, error)

// RoundTrip implements http.RoundTripper.
func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// TestFetchLimitsApplyWhileTheTransferRuns checks that object-count, byte and
// object-size limits stop a fetch while it arrives and leave no pack behind.
func TestFetchLimitsApplyWhileTheTransferRuns(t *testing.T) {
	srv := gitstoretest.New(t)
	remoteRepo(t, srv, "main", map[string]string{"scenario.yaml": "x"})
	ctx := context.Background()
	dest := filepath.Join(t.TempDir(), "p.pack")
	// Declared object count over the limit: refused from the header.
	if _, err := remote(srv, gitstoretest.AccessValue).Fetch(ctx, []string{"main"}, nil, dest, gitstore.TransferLimits{MaxBytes: 1 << 20, MaxObjects: 1, MaxObjectBytes: 1 << 20}); !errors.Is(err, gitstore.ErrLimitExceeded) {
		t.Fatalf("Fetch(object count) = %v, want ErrLimitExceeded", err)
	}
	if _, err := os.Stat(dest); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a refused pack left %s behind: %v", dest, err)
	}
	// A remote that never stops sending: the byte budget stops the download
	// long before the server is done, and the server sees its writes fail.
	srv.SetEndless(true)
	_, err := remote(srv, gitstoretest.AccessValue).Fetch(ctx, []string{"main"}, nil, dest, gitstore.TransferLimits{MaxBytes: 1 << 20, MaxObjects: 10, MaxObjectBytes: 4 << 30})
	if !errors.Is(err, gitstore.ErrLimitExceeded) {
		t.Fatalf("Fetch(endless) = %v, want ErrLimitExceeded", err)
	}
	select {
	case serr := <-srv.EndlessDone():
		if serr == nil || strings.Contains(serr.Error(), "read to its end") {
			t.Fatalf("server finished sending: %v", serr)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the server never noticed the client stopped reading")
	}
	// The client read at most its 1 MiB budget; what the server managed to
	// write beyond it sat in loopback socket buffers, a few MiB at most.
	if written := srv.EndlessWritten(); written > 16<<20 {
		t.Fatalf("server wrote %d bytes before the client stopped", written)
	}
	if _, err := os.Stat(dest); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the interrupted pack left %s behind: %v", dest, err)
	}
	// One object declared over the per-object limit: refused at its header.
	_, err = remote(srv, gitstoretest.AccessValue).Fetch(ctx, []string{"main"}, nil, dest, gitstore.TransferLimits{MaxBytes: 64 << 20, MaxObjects: 10, MaxObjectBytes: 1 << 20})
	if !errors.Is(err, gitstore.ErrLimitExceeded) {
		t.Fatalf("Fetch(object size) = %v, want ErrLimitExceeded", err)
	}
	if _, err := os.Stat(dest); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the refused pack left %s behind: %v", dest, err)
	}
	// The server must see its writes fail once the client hangs up
	if serr := <-srv.EndlessDone(); serr == nil || strings.Contains(serr.Error(), "read to its end") {
		t.Fatalf("server finished sending: %v", serr)
	}
}

// TestInstallPackRefusesWhatIsNotAPackfile checks that a missing file and a
// file that is not a packfile both fail to install.
func TestInstallPackRefusesWhatIsNotAPackfile(t *testing.T) {
	st := localStore(t)
	garbage := filepath.Join(t.TempDir(), "garbage.pack")
	if err := os.WriteFile(garbage, []byte("not a pack"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, path := range map[string]string{"missing": filepath.Join(t.TempDir(), "none.pack"), "garbage": garbage} {
		t.Run(name, func(t *testing.T) {
			if err := st.InstallPack(path); err == nil {
				t.Fatalf("InstallPack(%s) accepted", name)
			}
		})
	}
}

// TestVerifyCompleteFindsMissingObjects checks that a missing commit, tree or
// blob is ErrIncompleteHistory.
func TestVerifyCompleteFindsMissingObjects(t *testing.T) {
	s, path := localStoreAt(t)
	c1 := gitstoretest.Commit(t, s, "", "s/src", map[string]string{"scenario.yaml": "x"}, "one")
	if err := s.VerifyComplete([]string{c1}, nil); err != nil {
		t.Fatalf("VerifyComplete(complete) = %v", err)
	}
	entries, err := s.ListTree(c1, "s/src")
	if err != nil {
		t.Fatal(err)
	}
	h := entries[0].Hash
	if err := os.Remove(filepath.Join(path, "objects", h[:2], h[2:])); err != nil {
		t.Fatal(err)
	}
	reopened, err := gitstore.Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopened.Close() }()
	if err := reopened.VerifyComplete([]string{c1}, nil); !errors.Is(err, gitstore.ErrIncompleteHistory) {
		t.Fatalf("VerifyComplete(missing blob) = %v, want ErrIncompleteHistory", err)
	}
	if err := reopened.VerifyComplete([]string{c1}, []string{c1}); err != nil {
		t.Fatalf("VerifyComplete(known) = %v", err)
	}
}

// pushSetup is a remote with main at base and a local store that fetched it
// and committed one more commit on top.
func pushSetup(t *testing.T) (*gitstoretest.Server, *gitstore.Store, string, string) {
	t.Helper()
	srv := gitstoretest.New(t)
	base := remoteRepo(t, srv, "main", map[string]string{"scenario.yaml": "a1"})
	local := localStore(t)
	fetchInto(t, srv, local, []string{"main"})
	if err := local.CreateBranch("main", base); err != nil {
		t.Fatal(err)
	}
	next := gitstoretest.Commit(t, local, base, "scenarios/a/src", map[string]string{"scenario.yaml": "a2"}, "next")
	return srv, local, base, next
}

// TestPushFastForwardNewBranchAndNoDeletes checks a fast-forward push, the push
// of a new branch and of a commit already there, and that a non-fast-forward or
// a deletion is refused.
func TestPushFastForwardNewBranchAndNoDeletes(t *testing.T) {
	srv, local, base, next := pushSetup(t)
	ctx := context.Background()
	if err := remote(srv, gitstoretest.AccessValue).Push(ctx, local, "main", next, generous); err != nil {
		t.Fatalf("Push: %v", err)
	}
	if h := srv.Branch("owner", "repo", "main"); h != next {
		t.Fatalf("remote main = %s, want %s", h, next)
	}
	if err := remote(srv, gitstoretest.AccessValue).Push(ctx, local, "work", next, generous); err != nil {
		t.Fatalf("Push(new branch): %v", err)
	}
	if h := srv.Branch("owner", "repo", "work"); h != next {
		t.Fatalf("remote work = %s", h)
	}
	side := gitstoretest.Commit(t, local, base, "scenarios/a/src", map[string]string{"scenario.yaml": "side"}, "side")
	for name, commit := range map[string]string{"diverged": side, "behind": base} {
		if err := remote(srv, gitstoretest.AccessValue).Push(ctx, local, "main", commit, generous); !errors.Is(err, gitstore.ErrRemoteAhead) {
			t.Fatalf("Push(%s) = %v, want ErrRemoteAhead", name, err)
		}
	}
	if err := remote(srv, gitstoretest.AccessValue).Push(ctx, local, "main", "", generous); err == nil {
		t.Fatal("Push without a commit was accepted: it would delete the branch")
	}
	// What is there already is a success, with nothing sent.
	sent := srv.Pushes.Load()
	if err := remote(srv, gitstoretest.AccessValue).Push(ctx, local, "main", next, generous); err != nil || srv.Pushes.Load() != sent {
		t.Fatalf("Push(same commit) = %v after %d more pushes", err, srv.Pushes.Load()-sent)
	}
	if h := srv.Branch("owner", "repo", "main"); h != next {
		t.Fatalf("remote main moved to %s", h)
	}
}

// TestPushOfANewBranchSendsOnlyWhatTheRemoteLacks checks that a new branch's
// pack leaves out what the remote's branches already hold.
func TestPushOfANewBranchSendsOnlyWhatTheRemoteLacks(t *testing.T) {
	// The shared history carries a large, poorly compressible file: a new
	// branch on top of it must not send that file again.
	srv := gitstoretest.New(t)
	raw := make([]byte, 256<<10)
	if _, err := rand.Read(raw); err != nil {
		t.Fatal(err)
	}
	base := remoteRepo(t, srv, "main", map[string]string{"scenario.yaml": "a1", "files/model.bin": hex.EncodeToString(raw)})
	local := localStore(t)
	fetchInto(t, srv, local, []string{"main"})
	next := gitstoretest.Commit(t, local, base, "scenarios/a/src", map[string]string{"scenario.yaml": "a2"}, "next")
	if err := remote(srv, gitstoretest.AccessValue).Push(context.Background(), local, "work", next, generous); err != nil {
		t.Fatalf("Push(new branch): %v", err)
	}
	if h := srv.Branch("owner", "repo", "work"); h != next {
		t.Fatalf("remote work = %s, want %s", h, next)
	}
	if n := srv.PushedBytes.Load(); n == 0 || n > 16<<10 {
		t.Fatalf("the new branch sent %d packfile bytes: the shared history was sent again", n)
	}
}

// TestPushRefusalsAreCertain checks that every refusal before or by the
// remote leaves the remote branch where it was.
func TestPushRefusalsAreCertain(t *testing.T) {
	ctx := context.Background()
	t.Run("remote has a commit never fetched", func(t *testing.T) {
		srv, local, base, next := pushSetup(t)
		st := srv.Repo("owner", "repo")
		other := gitstoretest.Commit(t, st, base, "scenarios/b/src", map[string]string{"scenario.yaml": "b"}, "other")
		if err := st.UpdateBranch("main", base, other); err != nil {
			t.Fatal(err)
		}
		_ = st.Close()
		if err := remote(srv, gitstoretest.AccessValue).Push(ctx, local, "main", next, generous); !errors.Is(err, gitstore.ErrRemoteAhead) {
			t.Fatalf("Push = %v, want ErrRemoteAhead", err)
		}
		if h := srv.Branch("owner", "repo", "main"); h != other {
			t.Fatalf("someone else's commit was overwritten: main = %s", h)
		}
		if srv.Pushes.Load() != 0 {
			t.Fatal("a push request was sent after the advertisement showed the remote moved")
		}
	})
	t.Run("remote moved during the push", func(t *testing.T) {
		srv, local, base, next := pushSetup(t)
		var other string
		srv.BeforeApply(func() {
			st := srv.Repo("owner", "repo")
			defer func() { _ = st.Close() }()
			other = gitstoretest.Commit(t, st, base, "scenarios/b/src", map[string]string{"scenario.yaml": "b"}, "other")
			if err := st.UpdateBranch("main", base, other); err != nil {
				t.Error(err)
			}
		})
		err := remote(srv, gitstoretest.AccessValue).Push(ctx, local, "main", next, generous)
		var rejected *gitstore.PushRejectedError
		if !errors.As(err, &rejected) || errors.Is(err, gitstore.ErrOutcomeUnknown) {
			t.Fatalf("Push = %v, want a certain rejection", err)
		}
		if h := srv.Branch("owner", "repo", "main"); h != other {
			t.Fatalf("the concurrent commit was overwritten: main = %s", h)
		}
	})
	t.Run("server refuses", func(t *testing.T) {
		srv, local, _, next := pushSetup(t)
		srv.RejectWith("protected branch hook declined\x07")
		err := remote(srv, gitstoretest.AccessValue).Push(ctx, local, "main", next, generous)
		var rejected *gitstore.PushRejectedError
		if !errors.As(err, &rejected) || rejected.Reason != "protected branch hook declined" {
			t.Fatalf("Push = %v, want the server's reason, printable", err)
		}
	})
	t.Run("read only", func(t *testing.T) {
		srv, local, _, next := pushSetup(t)
		srv.SetReadOnly(true)
		if err := remote(srv, gitstoretest.AccessValue).Push(ctx, local, "main", next, generous); !errors.Is(err, gitstore.ErrRemoteForbidden) {
			t.Fatalf("Push = %v, want ErrRemoteForbidden", err)
		}
	})
	t.Run("pack over the limit", func(t *testing.T) {
		srv, local, base, next := pushSetup(t)
		err := remote(srv, gitstoretest.AccessValue).Push(ctx, local, "main", next, gitstore.TransferLimits{MaxBytes: 1 << 20, MaxPushBytes: 16, MaxMessageBytes: 512})
		if !errors.Is(err, gitstore.ErrLimitExceeded) {
			t.Fatalf("Push = %v, want ErrLimitExceeded", err)
		}
		if h := srv.Branch("owner", "repo", "main"); h != base {
			t.Fatalf("main moved to %s", h)
		}
	})
}

// TestPushTimeoutAfterTheRequestIsUncertain checks that a push cut after its
// request was written is ErrOutcomeUnknown.
func TestPushTimeoutAfterTheRequestIsUncertain(t *testing.T) {
	for _, applied := range []bool{true, false} {
		name := "not applied"
		if applied {
			name = "applied"
		}
		t.Run(name, func(t *testing.T) {
			srv, local, base, next := pushSetup(t)
			// Cancel from the server once the request is in, never on a timer
			// that a loaded machine could fire before the request is written.
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if applied {
				srv.HangAfterApply(true)
				srv.AfterApply(cancel)
			} else {
				held := make(chan struct{})
				defer close(held)
				srv.BeforeApply(func() { cancel(); <-held })
			}
			err := remote(srv, gitstoretest.AccessValue).Push(ctx, local, "main", next, generous)
			if !errors.Is(err, gitstore.ErrOutcomeUnknown) {
				t.Fatalf("Push = %v, want ErrOutcomeUnknown", err)
			}
			want := base
			if applied {
				want = next
			}
			if h := srv.Branch("owner", "repo", "main"); h != want {
				t.Fatalf("remote main = %s, want %s", h, want)
			}
		})
	}
}

// TestPushAnsweredWithoutAReportIsUncertain checks that a push answered
// without the requested report is ErrOutcomeUnknown.
func TestPushAnsweredWithoutAReportIsUncertain(t *testing.T) {
	srv, local, _, next := pushSetup(t)
	srv.SetSilentReport(true)
	err := remote(srv, gitstoretest.AccessValue).Push(context.Background(), local, "main", next, generous)
	if !errors.Is(err, gitstore.ErrOutcomeUnknown) {
		t.Fatalf("Push answered without a report = %v, want ErrOutcomeUnknown", err)
	}
}

// TestPushFailureBeforeTheRequestIsCertain checks that a push failing before
// its request was written is not ErrOutcomeUnknown.
func TestPushFailureBeforeTheRequestIsCertain(t *testing.T) {
	srv, local, _, next := pushSetup(t)
	base0 := srv.Client().Transport
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodPost {
			return nil, errors.New("dial tcp: connection refused")
		}
		return base0.RoundTrip(r)
	})}
	err := gitstore.NewRemote(client, srv.URL("owner", "repo"), gitstoretest.AccessValue).Push(context.Background(), local, "main", next, generous)
	if !errors.Is(err, gitstore.ErrRemoteUnavailable) || errors.Is(err, gitstore.ErrOutcomeUnknown) {
		t.Fatalf("Push = %v, want a certain ErrRemoteUnavailable", err)
	}
	// The same failure once the request was written in full is uncertain.
	client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodPost {
			_, _ = io.Copy(io.Discard, r.Body)
			if trace := httptrace.ContextClientTrace(r.Context()); trace != nil && trace.WroteRequest != nil {
				trace.WroteRequest(httptrace.WroteRequestInfo{})
			}
			return nil, errors.New("read tcp: connection reset by peer")
		}
		return base0.RoundTrip(r)
	})}
	err = gitstore.NewRemote(client, srv.URL("owner", "repo"), gitstoretest.AccessValue).Push(context.Background(), local, "main", next, generous)
	if !errors.Is(err, gitstore.ErrOutcomeUnknown) {
		t.Fatalf("Push = %v, want ErrOutcomeUnknown", err)
	}
}

// TestErrorsNeverCarryTheToken checks that remote errors never quote the
// token and that it travels only as Basic auth.
func TestErrorsNeverCarryTheToken(t *testing.T) {
	srv, local, _, next := pushSetup(t)
	srv.RejectWith("refused")
	ctx := context.Background()
	_, err1 := gitstore.NewRemote(srv.Client(), srv.URL("owner", "none"), gitstoretest.AccessValue).Branches(ctx, generous)
	err2 := remote(srv, gitstoretest.AccessValue).Push(ctx, local, "main", next, generous)
	for _, err := range []error{err1, err2} {
		if err == nil || strings.Contains(err.Error(), gitstoretest.AccessValue) {
			t.Fatalf("error %v carries the token or is nil", err)
		}
	}
	for _, a := range srv.Auths() {
		if !strings.HasPrefix(a, "Basic ") {
			t.Fatalf("credential sent as %q, not as Basic auth", a)
		}
	}
}
