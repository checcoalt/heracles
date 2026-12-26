package vcs

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"heracles/backend/adapters/gitstore"
	"heracles/backend/adapters/gitstore/gitstoretest"
	domaingithub "heracles/backend/domain/github"
	domainvcs "heracles/backend/domain/vcs"
)

// errAuthEnded is what a fake authorization reports once it ended.
var errAuthEnded = errors.New("the authorization ended")

// fakeAuth is a RemoteAuthorization the test ends at will.
type fakeAuth struct {
	ctx    context.Context
	cancel context.CancelFunc
	mu     sync.Mutex
	token  string
	// renew is the token a first 401 refreshes to; "" makes a 401 final.
	renew    string
	rejected int
}

func newAuth() *fakeAuth {
	ctx, cancel := context.WithCancel(context.Background())
	return &fakeAuth{ctx: ctx, cancel: cancel, token: gitstoretest.AccessValue}
}

// fakeLogin is the account every fake authorization acts as.
const fakeLogin = "octocat"

func (a *fakeAuth) Context() context.Context { return a.ctx }

func (a *fakeAuth) Login() string { return fakeLogin }

func (a *fakeAuth) Err() error {
	if a.ctx.Err() != nil {
		return errAuthEnded
	}
	return nil
}

func (a *fakeAuth) Token(context.Context) (string, error) {
	if err := a.Err(); err != nil {
		return "", err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.token, nil
}

func (a *fakeAuth) Rejected(context.Context) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.rejected++
	if a.renew == "" || a.rejected > 1 {
		return "", errAuthEnded
	}
	a.token = a.renew
	return a.token, nil
}

// pull is a pull request GitHub holds: its branches, and whether it was closed.
type pull struct {
	PullRequest
	head, base string
	closed     bool
}

// fakeGitHub serves repository metadata for the repositories of a
// gitstoretest server, their trees, and pull requests between their
// branches as GitHub's REST API would.
type fakeGitHub struct {
	srv   *gitstoretest.Server
	mu    sync.Mutex
	repos map[string]domaingithub.Repository
	fail  error
	calls int
	// pulls are the pull requests GitHub holds, oldest first.
	pulls []pull
	// creates counts creation requests; lists counts listings.
	creates, lists int
	// listErr fails listings.
	listErr error
	// createErr fails a creation before anything is made; lostAnswer makes
	// the pull request and then fails with it, as when the answer is lost.
	createErr  error
	lostAnswer error
	// onCreate and onList run, without the lock, at the start of each creation
	// and listing.
	onCreate, onList func()
	// requests are the creations received.
	requests []domaingithub.NewPullRequest
}

func (g *fakeGitHub) add(r domaingithub.Repository) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.repos[r.Owner+"/"+r.Name] = r
}

func (g *fakeGitHub) GetRepository(_ context.Context, token, owner, name string) (domaingithub.Repository, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.calls++
	if token != gitstoretest.AccessValue {
		return domaingithub.Repository{}, domaingithub.ErrUnauthorized
	}
	if g.fail != nil {
		return domaingithub.Repository{}, g.fail
	}
	if _, err := domaingithub.GitURL(owner, name); err != nil {
		return domaingithub.Repository{}, err
	}
	r, ok := g.repos[owner+"/"+name]
	if !ok {
		return domaingithub.Repository{}, domaingithub.ErrNotFound
	}
	return r, nil
}

func (g *fakeGitHub) GetTree(_ context.Context, token, owner, name, branch string) (domaingithub.Tree, error) {
	if token != gitstoretest.AccessValue {
		return domaingithub.Tree{}, domaingithub.ErrUnauthorized
	}
	st := g.srv.Repo(owner, name)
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
		out.Files = append(out.Files, e.Path)
	}
	return out, nil
}

func (g *fakeGitHub) OpenPullRequests(_ context.Context, token, owner, _ string, q domaingithub.PullRequestQuery) ([]PullRequest, error) {
	if hook := g.onList; hook != nil {
		hook()
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.lists++
	if token != gitstoretest.AccessValue {
		return nil, domaingithub.ErrUnauthorized
	}
	if g.listErr != nil {
		return nil, g.listErr
	}
	var out []PullRequest
	for _, p := range slices.Backward(g.pulls) {
		if !p.closed && p.base == q.Base && owner+":"+p.head == q.Head {
			out = append(out, p.PullRequest)
		}
	}
	return out, nil
}

func (g *fakeGitHub) CreatePullRequest(_ context.Context, token, owner, name string, req domaingithub.NewPullRequest) (PullRequest, error) {
	if hook := g.onCreate; hook != nil {
		hook()
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.creates++
	g.requests = append(g.requests, req)
	if token != gitstoretest.AccessValue {
		return PullRequest{}, domaingithub.ErrUnauthorized
	}
	if g.createErr != nil {
		return PullRequest{}, g.createErr
	}
	repo := g.repos[owner+"/"+name]
	head, headErr := g.branchHead(repo.RepositoryRef, req.Head)
	base, baseErr := g.branchHead(repo.RepositoryRef, req.Base)
	if headErr != nil || baseErr != nil {
		return PullRequest{}, &domaingithub.ValidationError{Messages: []string{"head or base: invalid"}}
	}
	for _, p := range g.pulls {
		if !p.closed && p.head == req.Head && p.base == req.Base && p.HeadRepositoryID == repo.ID {
			return PullRequest{}, &domaingithub.ValidationError{Messages: []string{"A pull request already exists for " + req.Head + "."}}
		}
	}
	if head == base {
		return PullRequest{}, &domaingithub.ValidationError{Messages: []string{"No commits between " + req.Base + " and " + req.Head}}
	}
	number := len(g.pulls) + 1
	pr := PullRequest{Number: number, Title: req.Title, HeadRepositoryID: repo.ID, HTMLURL: fmt.Sprintf("https://github.com/%s/%s/pull/%d", owner, name, number)}
	g.pulls = append(g.pulls, pull{PullRequest: pr, head: req.Head, base: req.Base})
	if g.lostAnswer != nil {
		return PullRequest{}, g.lostAnswer
	}
	return pr, nil
}

// branchHead reads branch's commit on repository r of the server.
func (g *fakeGitHub) branchHead(r domaingithub.RepositoryRef, branch string) (string, error) {
	st := g.srv.Repo(r.Owner, r.Name)
	defer func() { _ = st.Close() }()
	return st.Branch(branch)
}

// closePull closes pull request number.
func (g *fakeGitHub) closePull(number int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.pulls[number-1].closed = true
}

// remoteFixture is a fixture whose GitHub is a gitstoretest server and a
// fake repository reader.
type remoteFixture struct {
	*fixture
	srv  *gitstoretest.Server
	gh   *fakeGitHub
	auth *fakeAuth
}

// base is the repository's identity.
var base = domaingithub.Repository{RepositoryRef: domaingithub.RepositoryRef{ID: 100, Owner: "owner", Name: "repo"}, DefaultBranch: "trunk"}

// baseFiles is the base repository's first commit: two scenarios and
// content outside both.
var baseFiles = map[string]string{
	"README.md":                         "shared\n",
	"scenarios/plant/src/scenario.yaml": "nodes: []\n",
	"scenarios/plant/src/files/run.py":  "print('v1')\n",
	"scenarios/other/src/scenario.yaml": "nodes: []\n",
}

func newRemoteFixture(t *testing.T) *remoteFixture {
	t.Helper()
	f := newFixture(t)
	f.cfg.GitHub.RemoteOperationTimeout = 30 * time.Second
	srv := gitstoretest.New(t)
	gh := &fakeGitHub{srv: srv, repos: map[string]domaingithub.Repository{}}
	gh.add(base)
	f.svc.opener = gitOpener{srv: srv}
	f.svc.repos = gh
	return &remoteFixture{fixture: f, srv: srv, gh: gh, auth: newAuth()}
}

// TestTransferLimits checks each limit of a remote transfer comes from its key.
func TestTransferLimits(t *testing.T) {
	f := newFixture(t)
	f.cfg.VCS.TransferMaxBytes, f.cfg.VCS.TransferMaxObjects = 11, 22
	if got, want := f.svc.transferLimits(), (domainvcs.TransferLimits{MaxBytes: 11, MaxObjects: 22}); got != want {
		t.Fatalf("transferLimits = %+v, want %+v", got, want)
	}
}

func TestGitignoreRemoteUpdateAndPush(t *testing.T) {
	r := newRemoteFixture(t)
	r.seed()
	files := make(map[string]string, len(baseFiles)+1)
	for p, content := range baseFiles {
		files[p] = content
	}
	files[".gitignore"] = "*.log\ncache/\n"
	r.advance("trunk", "", files)
	r.importPlant("alpha")
	writeFile(t, r.src("alpha", "cache/local.txt"), "local only\n")
	writeFile(t, r.src("alpha", "files/output.log"), "private output\n")
	r.advance("trunk", "scenarios/plant/src", map[string]string{
		"scenario.yaml": "nodes: []\n", "files/run.py": "remote update\n",
	})
	st := r.fetch("alpha")
	if len(st.Changes) != 0 {
		t.Fatalf("ignored files make the scenario dirty: %+v", st.Changes)
	}
	if res, err := r.update("alpha", "trunk"); err != nil || !res.SourcesReplaced {
		t.Fatalf("UpdateBranch = %+v, %v", res, err)
	}
	if data, _ := os.ReadFile(r.src("alpha", "cache/local.txt")); string(data) != "local only\n" {
		t.Fatalf("update lost ignored content: %q", data)
	}
	head := r.commitEdit("alpha", "local edit\n")
	r.push(head)
	remote := r.srv.Repo("owner", "repo")
	defer func() { _ = remote.Close() }()
	if published, err := remote.Branch("trunk"); err != nil || published != head {
		t.Fatalf("published head = %q, %v", published, err)
	}
	entries, err := remote.ListTree(head, "scenarios/plant/src")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Path == "cache/local.txt" || e.Path == "files/output.log" {
			t.Fatalf("ignored file reached the remote: %q", e.Path)
		}
	}
}

// seed creates the base repository with baseFiles on trunk and returns the
// head.
func (r *remoteFixture) seed() string {
	r.t.Helper()
	st := r.srv.Repo("owner", "repo")
	defer func() { _ = st.Close() }()
	head := gitstoretest.Commit(r.t, st, "", "", baseFiles, "seed")
	if err := st.CreateBranch("trunk", head); err != nil {
		r.t.Fatal(err)
	}
	return head
}

// advance commits files under prefix on branch of owner/repo and returns the
// new head.
func (r *remoteFixture) advance(branch, prefix string, files map[string]string) string {
	r.t.Helper()
	st := r.srv.Repo("owner", "repo")
	defer func() { _ = st.Close() }()
	head, err := st.Branch(branch)
	if err != nil {
		r.t.Fatal(err)
	}
	next := gitstoretest.Commit(r.t, st, head, prefix, files, "advance "+prefix)
	if err := st.UpdateBranch(branch, head, next); err != nil {
		r.t.Fatal(err)
	}
	return next
}

// importPlant imports scenarios/plant from trunk as id.
func (r *remoteFixture) importPlant(id string) BindingResult {
	r.t.Helper()
	res, err := r.svc.ImportRemoteScenario(context.Background(), r.auth, RemoteImportRequest{Owner: "owner", Name: "repo", Branch: "trunk", ScenarioPath: "scenarios/plant", ScenarioID: id})
	if err != nil {
		r.t.Fatalf("ImportRemoteScenario(%s): %v", id, err)
	}
	return res
}

// commitEdit writes content to files/run.py of id and commits it on the
// selected work branch; it returns the new head.
func (r *remoteFixture) commitEdit(id, content string) string {
	r.t.Helper()
	writeFile(r.t, r.src(id, "files/run.py"), content)
	prep, err := r.prepare(id)
	if err != nil {
		r.t.Fatalf("prepare: %v", err)
	}
	res, err := r.svc.Commit(context.Background(), id, prep.ID, "edit")
	if err != nil {
		r.t.Fatalf("commit: %v", err)
	}
	return res.Hash
}

// fetch fetches id, fails the test on error, and returns the status after it.
func (r *remoteFixture) fetch(id string) Status {
	r.t.Helper()
	if err := r.svc.FetchRemote(context.Background(), r.auth, id); err != nil {
		r.t.Fatalf("FetchRemote(%s): %v", id, err)
	}
	return r.status(id)
}

// tryPush pushes id's selected branch, the user having reviewed commit head.
func (r *remoteFixture) tryPush(id, head string) error {
	r.t.Helper()
	return r.svc.Push(context.Background(), r.auth, id, r.status(id).Binding.State, head)
}

// push is tryPush for alpha, and fails the test on error.
func (r *remoteFixture) push(head string) {
	r.t.Helper()
	if err := r.tryPush("alpha", head); err != nil {
		r.t.Fatalf("Push: %v", err)
	}
}

// scenarioDirs lists the scenarios root, staging directories included.
func (r *remoteFixture) scenarioDirs() []string {
	entries, _ := os.ReadDir(r.root)
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	sort.Strings(out)
	return out
}

func TestRemoteTokenIsRenewedOnceAfterA401(t *testing.T) {
	r := newRemoteFixture(t)
	r.seed()
	r.auth.token, r.auth.renew = "expired", gitstoretest.AccessValue
	if _, err := r.svc.InspectRemoteRepository(context.Background(), r.auth, "owner", "repo"); err != nil {
		t.Fatalf("Inspect after one 401 = %v", err)
	}
	r.auth.token, r.auth.renew, r.auth.rejected = "expired", "", 0
	if _, err := r.svc.InspectRemoteRepository(context.Background(), r.auth, "owner", "repo"); !errors.Is(err, errAuthEnded) {
		t.Fatalf("Inspect after two 401s = %v", err)
	}
}

// TestAnEmptyRepositoryHasNoBranches checks a repository without commits is
// inspected as what it is, and an import from it names the branch.
func TestAnEmptyRepositoryHasNoBranches(t *testing.T) {
	r := newRemoteFixture(t)
	_ = r.srv.Repo("owner", "repo").Close()
	info, err := r.svc.InspectRemoteRepository(t.Context(), r.auth, "owner", "repo")
	if err != nil || info.Name != "repo" || len(info.Branches) != 0 {
		t.Fatalf("InspectRemoteRepository = %+v, %v", info, err)
	}
	_, err = r.svc.ImportRemoteScenario(t.Context(), r.auth, RemoteImportRequest{Owner: "owner", Name: "repo", Branch: "trunk", ScenarioPath: ".", ScenarioID: "alpha"})
	if !errors.Is(err, ErrBranchNotFound) {
		t.Fatalf("import from an empty repository = %v", err)
	}
}

func TestRemoteContentIsCheckedLikeLocalContent(t *testing.T) {
	ctx := context.Background()
	unsupported := map[string]map[string]string{
		"an LFS pointer":   {"scenario.yaml": "nodes: []\n", "files/model.bin": "version https://git-lfs.github.com/spec/v1\noid sha256:00\nsize 1\n"},
		"a case collision": {"scenario.yaml": "nodes: []\n", "files/Run.py": "a\n", "files/run.py": "b\n"},
	}
	for name, files := range unsupported {
		t.Run("import of "+name, func(t *testing.T) {
			r := newRemoteFixture(t)
			r.seed()
			r.advance("trunk", "scenarios/plant/src", files)
			_, err := r.svc.ImportRemoteScenario(ctx, r.auth, RemoteImportRequest{Owner: "owner", Name: "repo", Branch: "trunk", ScenarioPath: "scenarios/plant", ScenarioID: "alpha"})
			if !errors.Is(err, ErrUnsupportedContent) {
				t.Fatalf("import = %v, want ErrUnsupportedContent", err)
			}
			if dirs := r.scenarioDirs(); len(dirs) != 0 {
				t.Fatalf("a refused import left %v behind", dirs)
			}
		})
		t.Run("fast-forward to "+name, func(t *testing.T) {
			r := newRemoteFixture(t)
			r.seed()
			r.importPlant("alpha")
			r.advance("trunk", "scenarios/plant/src", files)
			st := r.fetch("alpha")
			before := dirDigest(t, filepath.Join(r.root, "alpha", "src"))
			if _, err := r.update("alpha", "trunk"); !errors.Is(err, ErrUnsupportedContent) {
				t.Fatalf("UpdateBranch = %v, want ErrUnsupportedContent", err)
			}
			after := r.status("alpha")
			if after.Revision != st.Revision || after.Current.Hash != st.Current.Hash || dirDigest(t, filepath.Join(r.root, "alpha", "src")) != before {
				t.Fatal("a refused fast-forward changed the scenario")
			}
		})
	}
}

// TestALinkInsideTheScenarioIsRefused checks an import, a link and a
// fast-forward of a scenario whose committed folder holds a link are refused by
// its name, and change nothing.
func TestALinkInsideTheScenarioIsRefused(t *testing.T) {
	ctx := context.Background()
	refused := func(t *testing.T, err error) {
		t.Helper()
		if !errors.Is(err, ErrUnsupportedContent) || !strings.Contains(err.Error(), `"files/lib" is a link`) || !strings.Contains(err.Error(), "only files and directories") {
			t.Fatalf("err = %v, want ErrUnsupportedContent naming the entry", err)
		}
	}
	const files = "scenarios/plant/src/files"
	t.Run("import", func(t *testing.T) {
		r := newRemoteFixture(t)
		r.seed()
		r.srv.AddLinks("owner", "repo", "trunk", files)
		_, err := r.svc.ImportRemoteScenario(ctx, r.auth, RemoteImportRequest{Owner: "owner", Name: "repo", Branch: "trunk", ScenarioPath: "scenarios/plant", ScenarioID: "alpha"})
		refused(t, err)
		if dirs := r.scenarioDirs(); len(dirs) != 0 {
			t.Fatalf("the refused import left %v", dirs)
		}
	})
	t.Run("link", func(t *testing.T) {
		r := newRemoteFixture(t)
		r.seed()
		r.importPlant("alpha")
		if err := r.svc.UnlinkScenario(ctx, "alpha", r.status("alpha").Revision); err != nil {
			t.Fatal(err)
		}
		r.srv.AddLinks("owner", "repo", "trunk", files)
		_, err := r.svc.LinkRemoteScenario(ctx, r.auth, "alpha", r.status("alpha").Revision, RemoteLinkRequest{Owner: "owner", Name: "repo", Branch: "trunk", ScenarioPath: "scenarios/plant"})
		refused(t, err)
	})
	t.Run("fast-forward", func(t *testing.T) {
		r := newRemoteFixture(t)
		r.seed()
		r.importPlant("alpha")
		r.srv.AddLinks("owner", "repo", "trunk", files)
		st := r.fetch("alpha")
		_, err := r.update("alpha", "trunk")
		refused(t, err)
		if after := r.status("alpha"); after.Revision != st.Revision || after.Current.Hash != st.Current.Hash {
			t.Fatal("the refused fast-forward changed the scenario")
		}
	})
}

func TestLinksAndSubmodulesOutsideTheScenarioArePreserved(t *testing.T) {
	r := newRemoteFixture(t)
	r.seed()
	r.srv.AddLinks("owner", "repo", "trunk", "")
	// The import fetches and verifies a history holding a gitlink whose
	// commit no repository here has, and a symbolic link.
	r.importPlant("alpha")
	r.workBranch("alpha", "work")
	r.push(r.commitEdit("alpha", "print('mine')\n"))
	store := r.srv.Repo("owner", "repo")
	defer func() { _ = store.Close() }()
	entries, err := store.ListTree(r.srv.Branch("owner", "repo", "work"), "")
	if err != nil {
		t.Fatal(err)
	}
	modes := map[string]gitstore.Mode{}
	for _, e := range entries {
		modes[e.Path] = e.Mode
	}
	if modes["lib"] != gitstore.ModeSubmodule || modes["link"] != gitstore.ModeSymlink || modes["scenarios/plant/src/files/run.py"] != gitstore.ModeRegular {
		t.Fatalf("published tree modes = %v", modes)
	}
	// A further fetch of a history with them works too.
	r.advance("trunk", "scenarios/other/src", map[string]string{"scenario.yaml": "nodes: []\n# v2\n"})
	r.fetch("alpha")
}
