package vcs

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"heracles/backend/adapters/gitstore"
	"heracles/backend/adapters/gitstore/gitstoretest"
	"heracles/backend/config"
	domaingithub "heracles/backend/domain/github"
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
	pulls []domaingithub.PullRequest
	// creates counts creation requests; lists counts listings.
	creates, lists int
	// listErr fails listings.
	listErr error
	// createErr fails a creation before anything is made; lostAnswer makes
	// the pull request and then fails with it, as when the answer is lost.
	createErr  error
	lostAnswer error
	// answer alters the pull request a creation answers with (the one kept
	// is unchanged).
	answer func(*domaingithub.PullRequest)
	// onCreate runs, without the lock, at the start of each creation.
	onCreate func()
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
	r, ok := g.repos[owner+"/"+name]
	if !ok {
		return domaingithub.Repository{}, domaingithub.ErrNotFound
	}
	return r, nil
}

func (g *fakeGitHub) GetTree(_ context.Context, token, owner, name, branch string, _ int64) (domaingithub.Tree, error) {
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
		out.Entries = append(out.Entries, domaingithub.TreeEntry{Path: e.Path, Type: "blob"})
	}
	return out, nil
}

func (g *fakeGitHub) OpenPullRequests(_ context.Context, token, owner, name string, q domaingithub.PullRequestQuery, _ domaingithub.PullRequestLimits) ([]domaingithub.PullRequest, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.lists++
	if token != gitstoretest.AccessValue {
		return nil, domaingithub.ErrUnauthorized
	}
	if g.listErr != nil {
		return nil, g.listErr
	}
	var out []domaingithub.PullRequest
	for i := len(g.pulls) - 1; i >= 0; i-- {
		pr := g.pulls[i]
		if pr.State == "open" && pr.Base.Repository.Owner == owner && pr.Base.Repository.Name == name && pr.Base.Branch == q.Base &&
			pr.Head.Repository.Owner+":"+pr.Head.Branch == q.Head {
			out = append(out, pr)
		}
	}
	return out, nil
}

// headRepository resolves a creation's head the way GitHub does: the base
// itself, the base owner's repository headRepo, or spec owner's fork of
// the base.
func (g *fakeGitHub) headRepository(base domaingithub.Repository, spec, headRepo string) (domaingithub.RepositoryRef, string, bool) {
	owner, branch, cross := strings.Cut(spec, ":")
	if !cross {
		return base.RepositoryRef, spec, true
	}
	for _, r := range g.repos {
		switch {
		case headRepo != "" && r.Owner == base.Owner && r.Name == headRepo:
			return r.RepositoryRef, branch, true
		case headRepo == "" && r.Owner == owner && r.Parent != nil && r.Parent.ID == base.ID:
			return r.RepositoryRef, branch, true
		}
	}
	return domaingithub.RepositoryRef{}, "", false
}

func (g *fakeGitHub) CreatePullRequest(_ context.Context, token, owner, name string, req domaingithub.NewPullRequest, _ domaingithub.PullRequestLimits) (domaingithub.PullRequest, error) {
	if hook := g.onCreate; hook != nil {
		hook()
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.creates++
	g.requests = append(g.requests, req)
	if token != gitstoretest.AccessValue {
		return domaingithub.PullRequest{}, domaingithub.ErrUnauthorized
	}
	if g.createErr != nil {
		return domaingithub.PullRequest{}, g.createErr
	}
	baseRepo, ok := g.repos[owner+"/"+name]
	if !ok {
		return domaingithub.PullRequest{}, domaingithub.ErrNotFound
	}
	headRef, branch, ok := g.headRepository(baseRepo, req.Head, req.HeadRepo)
	if !ok {
		return domaingithub.PullRequest{}, &domaingithub.ValidationError{Messages: []string{"head: invalid"}}
	}
	headSHA, err := g.branchHead(headRef, branch)
	if err != nil {
		return domaingithub.PullRequest{}, &domaingithub.ValidationError{Messages: []string{"head: invalid"}}
	}
	baseSHA, err := g.branchHead(baseRepo.RepositoryRef, req.Base)
	if err != nil {
		return domaingithub.PullRequest{}, &domaingithub.ValidationError{Messages: []string{"base: invalid"}}
	}
	for _, pr := range g.pulls {
		if pr.State == "open" && domaingithub.MatchesPullRequestPair(pr, baseRepo.RepositoryRef, headRef, branch, req.Base) {
			return domaingithub.PullRequest{}, &domaingithub.ValidationError{Messages: []string{"A pull request already exists for " + req.Head + "."}}
		}
	}
	if headSHA == baseSHA {
		return domaingithub.PullRequest{}, &domaingithub.ValidationError{Messages: []string{"No commits between " + req.Base + " and " + req.Head}}
	}
	number := len(g.pulls) + 1
	baseRef, headCopy := baseRepo.RepositoryRef, headRef
	pr := domaingithub.PullRequest{
		Number: number, State: "open", Title: req.Title, Author: fakeLogin,
		HTMLURL:   fmt.Sprintf("https://github.com/%s/%s/pull/%d", owner, name, number),
		Head:      domaingithub.PullRequestRef{Repository: &headCopy, Branch: branch, SHA: headSHA},
		Base:      domaingithub.PullRequestRef{Repository: &baseRef, Branch: req.Base, SHA: baseSHA},
		CreatedAt: time.Unix(1_700_000_000+int64(number), 0).UTC(),
	}
	g.pulls = append(g.pulls, pr)
	if g.lostAnswer != nil {
		return domaingithub.PullRequest{}, g.lostAnswer
	}
	if g.answer != nil {
		g.answer(&pr)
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
	g.pulls[number-1].State = "closed"
}

// remoteFixture is a fixture whose GitHub is a gitstoretest server and a
// fake repository reader.
type remoteFixture struct {
	*fixture
	srv  *gitstoretest.Server
	gh   *fakeGitHub
	auth *fakeAuth
}

// base is the base repository's identity.
var base = domaingithub.Repository{RepositoryRef: domaingithub.RepositoryRef{ID: 100, Owner: "owner", Name: "repo"}, DefaultBranch: "trunk", CanPull: true, CanPush: true}

// fork is a fork of base.
var fork = domaingithub.Repository{RepositoryRef: domaingithub.RepositoryRef{ID: 200, Owner: "me", Name: "repo"}, DefaultBranch: "trunk", Fork: true,
	Parent: &domaingithub.RepositoryRef{ID: 100, Owner: "owner", Name: "repo"}, Source: &domaingithub.RepositoryRef{ID: 100, Owner: "owner", Name: "repo"}}

// baseFiles is the base repository's first commit: two scenarios and
// content outside both.
var baseFiles = map[string]string{
	"README.md":                         "shared\n",
	"scenarios/plant/src/scenario.yaml": "id: plant\nnodes: []\n",
	"scenarios/plant/src/files/run.py":  "print('v1')\n",
	"scenarios/other/src/scenario.yaml": "id: other\nnodes: []\n",
}

func newRemoteFixture(t *testing.T) *remoteFixture {
	t.Helper()
	f := newFixture(t)
	f.cfg.GitHub = config.GitHub{
		FetchMaxBytes: 64 << 20, FetchMaxObjects: 10_000, ObjectMaxBytes: 16 << 20, PushMaxBytes: 64 << 20,
		ListingMaxBytes: 1 << 20, RemoteOperationTimeout: 30 * time.Second, RemoteStaleAfter: 15 * time.Minute,
		RemoteMessageMaxBytes: 512, PullRequestResponseMaxBytes: 1 << 20,
		PullRequestMaxFiles: 100, PullRequestTitleMaxBytes: 256, PullRequestBodyMaxBytes: 4096,
	}
	srv := gitstoretest.New(t)
	gh := &fakeGitHub{srv: srv, repos: map[string]domaingithub.Repository{}}
	gh.add(base)
	f.svc.opener = gitOpener{srv: srv}
	f.svc.repos = gh
	return &remoteFixture{fixture: f, srv: srv, gh: gh, auth: newAuth()}
}

func TestGitignoreRemoteUpdateAndPush(t *testing.T) {
	r := newRemoteFixture(t)
	r.seed()
	files := make(map[string]string, len(baseFiles)+1)
	for p, content := range baseFiles {
		files[p] = content
	}
	files[".gitignore"] = "*.log\ncache/\n"
	r.advance("owner", "trunk", "", files)
	r.importPlant("alpha")
	writeFile(t, r.src("alpha", "cache/local.txt"), "local only\n")
	writeFile(t, r.src("alpha", "files/output.log"), "private output\n")
	next := r.advance("owner", "trunk", "scenarios/plant/src", map[string]string{
		"scenario.yaml": "id: plant\nnodes: []\n", "files/run.py": "remote update\n",
	})
	st := r.fetch("alpha")
	if len(st.Changes) != 0 {
		t.Fatalf("ignored files make the scenario dirty: %+v", st.Changes)
	}
	res, err := r.svc.UpdateFromBase(context.Background(), "alpha", UpdateRequest{ExpectedRevision: st.Revision, ExpectedBinding: st.Binding.State, ExpectedHead: st.Current.Hash, ExpectedTarget: next})
	if err != nil || !res.SourcesReplaced {
		t.Fatalf("UpdateFromBase = %+v, %v", res, err)
	}
	if data, _ := os.ReadFile(r.src("alpha", "cache/local.txt")); string(data) != "local only\n" {
		t.Fatalf("update lost ignored content: %q", data)
	}
	r.publishTo("alpha", "owner", "repo")
	head := r.commitEdit("alpha", "local edit\n")
	st = r.status("alpha")
	if _, err := r.svc.Push(context.Background(), r.auth, "alpha", PushRequest{ExpectedBinding: st.Binding.State, ExpectedLocalHead: head, ExpectedRemoteHead: next}); err != nil {
		t.Fatalf("Push: %v", err)
	}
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

// advance commits files under prefix on owner/repo's branch and returns the
// new head.
func (r *remoteFixture) advance(owner, branch, prefix string, files map[string]string) string {
	r.t.Helper()
	st := r.srv.Repo(owner, "repo")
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
func (r *remoteFixture) importPlant(id string) LinkResult {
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
	res, err := r.svc.Commit(context.Background(), id, prep.ID, "edit", author)
	if err != nil {
		r.t.Fatalf("commit: %v", err)
	}
	return res.Commit.Hash
}

// fetch fetches id and fails the test on error.
func (r *remoteFixture) fetch(id string) Status {
	r.t.Helper()
	st, err := r.svc.FetchRemote(context.Background(), r.auth, id)
	if err != nil {
		r.t.Fatalf("FetchRemote(%s): %v", id, err)
	}
	return st
}

// publishTo sets owner/name as id's publication repository.
func (r *remoteFixture) publishTo(id, owner, name string) {
	r.t.Helper()
	st := r.status(id)
	if _, err := r.svc.SetPublication(context.Background(), r.auth, id, st.Binding.State, owner, name); err != nil {
		r.t.Fatalf("SetPublication: %v", err)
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

func TestRemoteOperationsNeedTheIntegration(t *testing.T) {
	f := newFixture(t)
	auth := newAuth()
	ctx := context.Background()
	if _, err := f.svc.InspectRemoteRepository(ctx, auth, "o", "r"); !errors.Is(err, ErrRemoteUnavailable) {
		t.Fatalf("Inspect without GitHub = %v", err)
	}
	if _, err := f.svc.FetchRemote(ctx, auth, "x"); !errors.Is(err, ErrRemoteUnavailable) {
		t.Fatalf("Fetch without GitHub = %v", err)
	}
	if _, err := f.svc.Push(ctx, auth, "x", PushRequest{}); !errors.Is(err, ErrRemoteUnavailable) {
		t.Fatalf("Push without GitHub = %v", err)
	}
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

func TestRemoteContentIsCheckedLikeLocalContent(t *testing.T) {
	ctx := context.Background()
	unsupported := map[string]map[string]string{
		"an LFS pointer":   {"scenario.yaml": "id: plant\nnodes: []\n", "files/model.bin": "version https://git-lfs.github.com/spec/v1\noid sha256:00\nsize 1\n"},
		"a case collision": {"scenario.yaml": "id: plant\nnodes: []\n", "files/Run.py": "a\n", "files/run.py": "b\n"},
	}
	for name, files := range unsupported {
		t.Run("import of "+name, func(t *testing.T) {
			r := newRemoteFixture(t)
			r.seed()
			r.advance("owner", "trunk", "scenarios/plant/src", files)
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
			next := r.advance("owner", "trunk", "scenarios/plant/src", files)
			st := r.fetch("alpha")
			before := dirDigest(t, filepath.Join(r.root, "alpha", "src"))
			_, err := r.svc.UpdateFromBase(ctx, "alpha", UpdateRequest{ExpectedRevision: st.Revision, ExpectedBinding: st.Binding.State, ExpectedHead: st.Current.Hash, ExpectedTarget: next})
			if !errors.Is(err, ErrUnsupportedContent) {
				t.Fatalf("UpdateFromBase = %v, want ErrUnsupportedContent", err)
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
		if _, err := r.svc.UnlinkScenario(ctx, "alpha", r.status("alpha").Revision, r.inspect("alpha").Token); err != nil {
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
		next := r.srv.AddLinks("owner", "repo", "trunk", files)
		st := r.fetch("alpha")
		_, err := r.svc.UpdateFromBase(ctx, "alpha", UpdateRequest{ExpectedRevision: st.Revision, ExpectedBinding: st.Binding.State, ExpectedHead: st.Current.Hash, ExpectedTarget: next})
		refused(t, err)
		if after := r.status("alpha"); after.Revision != st.Revision || after.Current.Hash != st.Current.Hash {
			t.Fatal("the refused fast-forward changed the scenario")
		}
	})
}

func TestLinksAndSubmodulesOutsideTheScenarioArePreserved(t *testing.T) {
	ctx := context.Background()
	r := newRemoteFixture(t)
	r.seed()
	r.srv.AddLinks("owner", "repo", "trunk", "")
	// The import fetches and verifies a history holding a gitlink whose
	// commit no repository here has, and a symbolic link.
	r.importPlant("alpha")
	r.publishTo("alpha", "owner", "repo")
	r.workBranch("alpha", "work")
	local := r.commitEdit("alpha", "print('mine')\n")
	st := r.status("alpha")
	if _, err := r.svc.Push(ctx, r.auth, "alpha", PushRequest{ExpectedBinding: st.Binding.State, ExpectedLocalHead: local}); err != nil {
		t.Fatalf("Push of a tree with a gitlink and a symlink: %v", err)
	}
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
	r.advance("owner", "trunk", "scenarios/other/src", map[string]string{"scenario.yaml": "id: other\nnodes: []\n# v2\n"})
	r.fetch("alpha")
}

func TestCreatingFromTheBaseUnderATakenNameChangesNothing(t *testing.T) {
	r := newRemoteFixture(t)
	r.seed()
	r.importPlant("alpha")
	r.workBranch("alpha", "work")
	mine := r.commitEdit("alpha", "print('mine')\n")
	// "other" selects the work commit; "work" also points at it, away from
	// the base head.
	r.workBranch("alpha", "other")
	st := r.status("alpha")
	before := dirDigest(t, filepath.Join(r.root, "alpha", "src"))
	_, err := r.svc.CreateBranch(context.Background(), "alpha", st.Revision, st.Binding.State, "work", FromBase)
	if !errors.Is(err, ErrBranchExists) {
		t.Fatalf("CreateBranch(work, from base) = %v, want ErrBranchExists", err)
	}
	after := r.status("alpha")
	if after.Revision != st.Revision || after.Binding.WorkBranch != "other" || after.Current.Hash != mine || dirDigest(t, filepath.Join(r.root, "alpha", "src")) != before {
		t.Fatalf("a refused creation changed the scenario: %+v", after)
	}
	branches, err := r.svc.ListBranches(context.Background(), "alpha")
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range branches.Branches {
		if b.Name == "work" && b.Hash != mine {
			t.Fatalf("work moved to %s", b.Hash)
		}
	}
}
