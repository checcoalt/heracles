package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"heracles/backend/adapters/github"
	"heracles/backend/adapters/gitstore"
	"heracles/backend/adapters/gitstore/gitstoretest"
	"heracles/backend/api"
	"heracles/backend/config"
	domaingithub "heracles/backend/domain/github"
	domainvcs "heracles/backend/domain/vcs"
	"heracles/backend/orchestration/githubauth"
	"heracles/backend/orchestration/githubauth/githubauthtest"
	heraclesv1 "heracles/proto/gen/heracles/v1"
	"heracles/proto/gen/heracles/v1/heraclesv1connect"

	"connectrpc.com/connect"
)

// toTestServer is the transport beneath the production Git client
// (github.NewGitHTTPClient, whose guard and redirect refusal run first): it
// sends what would go to https://github.com to a gitstoretest server.
type toTestServer struct {
	base http.RoundTripper
	host string
}

// RoundTrip sends a request for https://github.com to the test server.
func (t toTestServer) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Scheme != "https" || r.URL.Host != "github.com" {
		return nil, errors.New("request outside GitHub: " + r.URL.String())
	}
	out := r.Clone(r.Context())
	out.URL.Scheme, out.URL.Host, out.Host = "http", t.host, t.host
	resp, err := t.base.RoundTrip(out)
	if resp != nil {
		// The response belongs to the request the caller sent: go-git reads
		// it to detect a redirect, and none happened.
		resp.Request = r
	}
	return resp, err
}

// testRepos serves the base repository's metadata and trees from srv.
type testRepos struct{ srv *gitstoretest.Server }

// GetRepository describes owner/repo to the test token, refusing others.
func (r testRepos) GetRepository(_ context.Context, token, owner, name string) (domaingithub.Repository, error) {
	if token != gitstoretest.AccessValue {
		return domaingithub.Repository{}, domaingithub.ErrUnauthorized
	}
	if owner != "owner" || name != "repo" {
		return domaingithub.Repository{}, domaingithub.ErrNotFound
	}
	return domaingithub.Repository{RepositoryRef: domaingithub.RepositoryRef{ID: 100, Owner: owner, Name: name}, DefaultBranch: "trunk", CanPull: true, CanPush: true}, nil
}

// GetTree lists a branch's files from the test server.
func (r testRepos) GetTree(_ context.Context, token, owner, name, branch string, _ int64) (domaingithub.Tree, error) {
	if token != gitstoretest.AccessValue {
		return domaingithub.Tree{}, domaingithub.ErrUnauthorized
	}
	st := r.srv.Repo(owner, name)
	defer func() { _ = st.Close() }()
	head, err := st.Branch(branch)
	if err != nil {
		return domaingithub.Tree{}, domaingithub.ErrNotFound
	}
	entries, err := st.ListTree(head, "")
	if err != nil {
		return domaingithub.Tree{}, err
	}
	var out domaingithub.Tree
	for _, e := range entries {
		out.Entries = append(out.Entries, domaingithub.TreeEntry{Path: e.Path, Type: "blob"})
	}
	return out, nil
}

// ListPullRequests lists no pull request: the binary's tests reach
// GitHub's pull requests only through the vcs package's own fakes.
func (r testRepos) ListPullRequests(context.Context, string, string, string, domaingithub.PullRequestQuery, domaingithub.PullRequestLimits) (domaingithub.PullRequestList, error) {
	return domaingithub.PullRequestList{}, nil
}

// CreatePullRequest refuses: see ListPullRequests.
func (r testRepos) CreatePullRequest(context.Context, string, string, string, domaingithub.NewPullRequest, domaingithub.PullRequestLimits) (domaingithub.PullRequest, error) {
	return domaingithub.PullRequest{}, domaingithub.ErrForbidden
}

// pageTransport plays a same-origin page: it sets the Origin header.
type pageTransport struct {
	origin string
	// bodies, when set, receives every response body.
	bodies *syncLog
}

// RoundTrip sends r with the page's Origin, recording the response body.
func (p pageTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r.Header.Set("Origin", p.origin)
	resp, err := http.DefaultTransport.RoundTrip(r)
	if err != nil || p.bodies == nil {
		return resp, err
	}
	data, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		return nil, err
	}
	_, _ = p.bodies.Write(data)
	resp.Body = io.NopCloser(bytes.NewReader(data))
	return resp, nil
}

// syncLog is a goroutine-safe log sink.
type syncLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

// Write appends p.
func (l *syncLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

// String returns everything written.
func (l *syncLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

// TestRemoteFlowThroughTheServedHandler drives the whole remote flow --
// device flow, import from GitHub, branch, commit, publication, preview,
// push, fetch, update from the base -- through the exact handler chain the
// binary serves (exposure policy, session cookie, CSRF), in-process: GitHub
// is a gitstoretest server reached through the real Git adapter and the
// composition root's opener, and a fake repository reader. It is an API
// integration test, not an end-to-end test of the binary.
func TestRemoteFlowThroughTheServedHandler(t *testing.T) {
	srv := gitstoretest.New(t)
	repo := srv.Repo("owner", "repo")
	seed := gitstoretest.Commit(t, repo, "", "", map[string]string{
		"scenarios/plant/src/scenario.yaml": "id: plant\nnodes: []\n",
		"scenarios/plant/src/files/run.py":  "print('v1')\n",
		"scenarios/other/src/scenario.yaml": "id: other\nnodes: []\n",
	}, "seed")
	if err := repo.CreateBranch("trunk", seed); err != nil {
		t.Fatal(err)
	}
	_ = repo.Close()

	web := httptest.NewUnstartedServer(nil)
	addr := web.Listener.Addr().String()
	origin := "http://" + addr
	cfg := githubConfig()
	cfg.API.Address, cfg.API.AllowedOrigins = addr, []string{origin}
	cfg.Paths.ScenariosDir, cfg.Paths.NodeTypesDir, cfg.Paths.CustomNodeTypesDir = t.TempDir(), t.TempDir(), t.TempDir()
	cfg.VCS = config.VCS{ImportMaxBytes: 1 << 30, ImportMaxObjects: 100_000, SubtreeMaxFiles: 500, SubtreeMaxFileBytes: 1 << 20, SubtreeMaxBytes: 1 << 24, SubtreeMaxPathBytes: 1024, BranchNameMaxBytes: 200,
		DiffMaxBytes: 1 << 20, DiffMaxFileBytes: 1 << 20, OperationTimeout: 30 * time.Second, PreparationTTL: time.Hour, PreparationMax: 2, CommitMessageMaxBytes: 4096, HistoryPageSize: 10}
	cfg.VCS.RecoveryDir = t.TempDir()
	logs := &syncLog{}
	logger := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	provider := githubauthtest.NewProvider()
	provider.OnPoll(func(context.Context, string) (githubauthtest.Token, error) {
		return githubauthtest.Token{AccessToken: gitstoretest.AccessValue, ExpiresIn: 8 * time.Hour}, nil
	})
	clock := githubauthtest.NewClock(time.Now())
	githubAuth := githubauth.New(githubauth.SettingsFrom(cfg), provider, clock, logger)
	t.Cleanup(func() { _ = githubAuth.Shutdown(context.Background()) })
	origins, hosts := cfg.API.AllowedOriginSet()
	opener := gitOpener{http: github.NewGitHTTPClient(github.GitClientOptions{
		Transport: toTestServer{base: srv.Client().Transport, host: strings.TrimPrefix(srv.BaseURL(), "http://")},
	})}
	web.Config.Handler = buildServerHandler(t, cfg, githubAuth, api.NewOriginPolicy(origins, hosts, logger), opener, testRepos{srv: srv})
	web.Start()
	t.Cleanup(web.Close)

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	responses := &syncLog{}
	client := &http.Client{Jar: jar, Transport: pageTransport{origin: origin, bodies: responses}}
	gh := heraclesv1connect.NewGitHubServiceClient(client, origin)
	vc := heraclesv1connect.NewVersionControlServiceClient(client, origin)
	ctx := context.Background()
	opened, err := gh.GetSession(ctx, connect.NewRequest(&heraclesv1.GetSessionRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	csrf := opened.Msg.GetCsrfToken()
	withCSRF := func(header http.Header) { header.Set(api.CSRFHeader, csrf) }
	startReq := connect.NewRequest(&heraclesv1.StartAuthorizationRequest{})
	withCSRF(startReq.Header())
	started, err := gh.StartAuthorization(ctx, startReq)
	if err != nil {
		t.Fatal(err)
	}
	csrf = started.Msg.GetCsrfToken()
	waitCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if !clock.WaitForWaiters(waitCtx, 1) {
		t.Fatal("no polling")
	}
	clock.Advance(5 * time.Second)
	for {
		changed := githubAuth.Changed()
		s, err := gh.GetSession(ctx, connect.NewRequest(&heraclesv1.GetSessionRequest{}))
		if err == nil && s.Msg.GetSession().GetStatus() == heraclesv1.GitHubAuthStatus_GIT_HUB_AUTH_STATUS_AUTHORIZED {
			break
		}
		select {
		case <-changed:
		case <-waitCtx.Done():
			t.Fatal("never authorized")
		}
	}

	importReq := connect.NewRequest(&heraclesv1.ImportRemoteScenarioRequest{Owner: "owner", Name: "repo", Branch: "trunk", ScenarioPath: "scenarios/plant", ScenarioId: "plant", PublicationOwner: "owner", PublicationName: "repo"})
	withCSRF(importReq.Header())
	if _, err := vc.ImportRemoteScenario(ctx, importReq); err != nil {
		t.Fatalf("ImportRemoteScenario: %v", err)
	}
	status := func() *heraclesv1.VersionControlStatus {
		t.Helper()
		st, err := vc.GetStatus(ctx, connect.NewRequest(&heraclesv1.GetStatusRequest{ScenarioId: "plant"}))
		if err != nil {
			t.Fatalf("GetStatus: %v", err)
		}
		return st.Msg
	}
	st := status()
	if st.GetRemote().GetFreshness() != heraclesv1.RemoteFreshness_REMOTE_FRESHNESS_CURRENT || st.GetRemote().GetBaseHead() != seed || st.GetBinding().GetRemote().GetPublication().GetId() != 100 {
		t.Fatalf("status after import = %+v", st)
	}
	if _, err := vc.CreateBranch(ctx, connect.NewRequest(&heraclesv1.CreateBranchRequest{ScenarioId: "plant", ExpectedRevision: st.GetRevision(), ExpectedBinding: st.GetBinding().GetState(), Name: "work", Origin: heraclesv1.BranchOrigin_BRANCH_ORIGIN_CURRENT})); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg.Paths.ScenariosDir, "plant", "src", "files", "run.py"), []byte("print('v2')\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	st = status()
	prep, err := vc.PrepareCommit(ctx, connect.NewRequest(&heraclesv1.PrepareCommitRequest{ScenarioId: "plant", ExpectedRevision: st.GetRevision(), ExpectedBinding: st.GetBinding().GetState()}))
	if err != nil {
		t.Fatal(err)
	}
	committed, err := vc.Commit(ctx, connect.NewRequest(&heraclesv1.CommitRequest{ScenarioId: "plant", PreparationId: prep.Msg.GetPreparationId(), Message: "v2", AuthorName: "Tester", AuthorEmail: "tester@example.org"}))
	if err != nil {
		t.Fatal(err)
	}
	local := committed.Msg.GetCommit().GetHash()
	preview, err := vc.PreviewPush(ctx, connect.NewRequest(&heraclesv1.PreviewPushRequest{ScenarioId: "plant"}))
	if err != nil || preview.Msg.GetBlocked() != heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_UNSPECIFIED || len(preview.Msg.GetCommits()) != 1 || preview.Msg.GetLocalHead() != local {
		t.Fatalf("PreviewPush = %+v, %v", preview, err)
	}
	st = status()
	pushReq := connect.NewRequest(&heraclesv1.PushRequest{ScenarioId: "plant", ExpectedBinding: st.GetBinding().GetState(), ExpectedLocalHead: local, ExpectedRemoteHead: preview.Msg.GetRemoteHead()})
	if _, err := vc.Push(ctx, pushReq); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("Push without CSRF = %v", err)
	}
	withCSRF(pushReq.Header())
	pushed, err := vc.Push(ctx, pushReq)
	if err != nil || pushed.Msg.GetOutcome() != heraclesv1.PushOutcome_PUSH_OUTCOME_PUBLISHED {
		t.Fatalf("Push = %+v, %v", pushed, err)
	}
	if srv.Branch("owner", "repo", "work") != local {
		t.Fatal("the push did not reach the remote")
	}
	// The base moves on outside the scenario; fetch, then update.
	upstream := srv.Repo("owner", "repo")
	next := gitstoretest.Commit(t, upstream, seed, "scenarios/other/src", map[string]string{"scenario.yaml": "id: other\nnodes: []\n# v2\n"}, "upstream")
	if err := upstream.UpdateBranch("trunk", seed, next); err != nil {
		t.Fatal(err)
	}
	_ = upstream.Close()
	fetchReq := connect.NewRequest(&heraclesv1.FetchRemoteRequest{ScenarioId: "plant"})
	withCSRF(fetchReq.Header())
	fetched, err := vc.FetchRemote(ctx, fetchReq)
	if err != nil || fetched.Msg.GetRemote().GetBaseHead() != next || fetched.Msg.GetRemote().GetBase().GetKind() != heraclesv1.RelationKind_RELATION_KIND_DIVERGED {
		t.Fatalf("FetchRemote = %+v, %v", fetched, err)
	}
	update, err := vc.UpdateFromBase(ctx, connect.NewRequest(&heraclesv1.UpdateFromBaseRequest{ScenarioId: "plant", ExpectedRevision: fetched.Msg.GetRevision(), ExpectedBinding: fetched.Msg.GetBinding().GetState(), ExpectedHead: local, ExpectedTarget: next}))
	if connect.CodeOf(err) != connect.CodeFailedPrecondition || update != nil {
		t.Fatalf("UpdateFromBase over a diverged work branch = %+v, %v", update, err)
	}
	// Re-importing into the occupied local id requires the state the user
	// reviewed; it replaces the complete instance after keeping its recovery.
	beforeReplacement := status()
	if _, err := vc.ImportRemoteScenario(ctx, importReq); connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Fatalf("unconfirmed replacement = %v", err)
	}
	report, err := vc.InspectRemoval(ctx, connect.NewRequest(&heraclesv1.InspectRemovalRequest{ScenarioId: "plant"}))
	if err != nil {
		t.Fatal(err)
	}
	importReq.Msg.Replacement = &heraclesv1.ImportReplacement{ExpectedRevision: report.Msg.GetRevision(), RemovalToken: report.Msg.GetToken()}
	replaced, err := vc.ImportRemoteScenario(ctx, importReq)
	if err != nil || replaced.Msg.GetRecovery() == "" {
		t.Fatalf("confirmed replacement = %+v, %v", replaced, err)
	}
	if current := status(); current.GetCurrent().GetHash() != next || current.GetBinding().GetWorkBranch() != "" || current.GetBinding().GetState() == beforeReplacement.GetBinding().GetState() {
		t.Fatalf("status after replacement = %+v", current)
	}
	// The token reached GitHub only: no log line, no response, and no file
	// of any scenario -- binding, remote state, Git storage and its config
	// included -- carries it.
	if strings.Contains(logs.String(), gitstoretest.AccessValue) {
		t.Fatal("a log line carries the token")
	}
	if strings.Contains(responses.String(), gitstoretest.AccessValue) {
		t.Fatal("a response carries the token")
	}
	files := 0
	err = filepath.WalkDir(cfg.Paths.ScenariosDir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		files++
		data, err := os.ReadFile(filepath.Clean(p))
		if err != nil {
			return err
		}
		if bytes.Contains(data, []byte(gitstoretest.AccessValue)) {
			t.Errorf("%s carries the token", p)
		}
		return nil
	})
	if err != nil || files == 0 {
		t.Fatalf("walk the scenarios: %d files, %v", files, err)
	}
}

// TestGitRemoteRefusesAForeignStore checks a push from a store the opener
// did not open is refused, and that the opener's remote and Init pass the
// adapter's results and errors through.
func TestGitRemoteRefusesAForeignStore(t *testing.T) {
	r := gitOpener{http: http.DefaultClient}.Remote("https://github.com/o/r.git", "t")
	if err := r.Push(context.Background(), struct{ domainvcs.Store }{}, domainvcs.RefUpdate{}, domainvcs.TransferLimits{}); !errors.Is(err, errForeignStore) {
		t.Fatalf("Push from a foreign store = %v", err)
	}
	s, err := gitOpener{}.Init(t.Context(), filepath.Join(t.TempDir(), "x.git"))
	if err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	if _, err := (gitOpener{}).Init(t.Context(), filepath.Join("/proc", "nope", "x.git")); err == nil {
		t.Fatal("Init in an impossible place succeeded")
	}
	// The opener's remote delegates to the adapter: an unreachable host
	// reports the adapter's error, not a panic.
	unreachable := gitOpener{http: &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) { return nil, io.ErrUnexpectedEOF })}}.Remote("https://github.com/o/r.git", "t")
	limits := domainvcs.TransferLimits{MaxBytes: 1 << 20, MaxObjects: 10, MaxObjectBytes: 1 << 20, MaxMessageBytes: 512}
	if _, err := unreachable.Branches(context.Background(), limits); !errors.Is(err, gitstore.ErrRemoteUnavailable) {
		t.Fatalf("Branches = %v", err)
	}
	if _, err := unreachable.PushBranches(context.Background(), limits); !errors.Is(err, gitstore.ErrRemoteUnavailable) {
		t.Fatalf("PushBranches = %v", err)
	}
	if _, err := unreachable.Fetch(context.Background(), []string{"main"}, nil, filepath.Join(t.TempDir(), "p"), limits); !errors.Is(err, gitstore.ErrRemoteUnavailable) {
		t.Fatalf("Fetch = %v", err)
	}
}

// roundTrip adapts a function to http.RoundTripper.
type roundTrip func(*http.Request) (*http.Response, error)

// RoundTrip calls f.
func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// TestGitOpenerReadsALocalSource checks Inspect, OpenSource and Replicate
// reach the adapter: a bare source's branch is described, read and copied,
// and a directory that is no repository is refused by all three.
func TestGitOpenerReadsALocalSource(t *testing.T) {
	src := filepath.Join(t.TempDir(), "src.git")
	store, err := gitOpener{}.Init(t.Context(), src)
	if err != nil {
		t.Fatal(err)
	}
	gs, ok := store.(*gitstore.Store)
	if !ok {
		t.Fatalf("Init returned %T, want the adapter's store", store)
	}
	head := gitstoretest.Commit(t, gs, "", "", map[string]string{"scenario.yaml": "id: demo\n"}, "seed")
	if err := gs.CreateBranch("main", head); err != nil {
		t.Fatal(err)
	}
	_ = store.Close()

	opener := gitOpener{}
	if info, err := opener.Inspect(t.Context(), src); err != nil || len(info.Branches) != 1 {
		t.Fatalf("Inspect = %+v, %v; want one branch", info, err)
	}
	reader, err := opener.OpenSource(t.Context(), src)
	if err != nil {
		t.Fatalf("OpenSource = %v", err)
	}
	if got, err := reader.Branch("main"); err != nil || got != head {
		t.Fatalf("Branch(main) = %q, %v; want %q", got, err, head)
	}
	_ = reader.Close()
	limits := domainvcs.ReplicationLimits{MaxObjects: 100, MaxBytes: 1 << 20}
	if report, err := opener.Replicate(t.Context(), src, filepath.Join(t.TempDir(), "copy.git"), []string{"main"}, limits); err != nil || report.Objects == 0 {
		t.Fatalf("Replicate = %+v, %v; want the branch's objects copied", report, err)
	}

	empty := t.TempDir()
	if _, err := opener.Inspect(t.Context(), empty); err == nil {
		t.Error("Inspect accepted a directory that is no repository")
	}
	if _, err := opener.OpenSource(t.Context(), empty); err == nil {
		t.Error("OpenSource accepted a directory that is no repository")
	}
	if _, err := opener.Open(t.Context(), empty); err == nil {
		t.Error("Open accepted a directory that is no repository")
	}
	if _, err := opener.Replicate(t.Context(), empty, filepath.Join(t.TempDir(), "x.git"), []string{"main"}, limits); err == nil {
		t.Error("Replicate accepted a directory that is no repository")
	}
}
