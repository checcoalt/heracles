package vcs

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"heracles/backend/adapters/gitstore"
	"heracles/backend/adapters/gitstore/gitstoretest"
	"heracles/backend/config"
	"heracles/backend/domain/scenario/storage"
	domainvcs "heracles/backend/domain/vcs"
	"heracles/backend/logging"
	"heracles/backend/orchestration/editing"
	"heracles/backend/orchestration/sources"
)

// gitOpener adapts the gitstore package to the domain's Opener, the way the
// composition root does in production. srv, when set, stands for GitHub:
// remote URLs on https://github.com are sent to it instead.
type gitOpener struct {
	srv *gitstoretest.Server
	// onFetch, when set, runs as a fetch starts.
	onFetch func()
}

func (gitOpener) Init(ctx context.Context, path string) (domainvcs.Store, error) {
	s, err := gitstore.Init(ctx, path)
	if err != nil {
		return nil, err
	}
	return s, nil
}

func (o gitOpener) Remote(url, token string) domainvcs.Remote {
	client := http.DefaultClient
	if o.srv != nil {
		url = strings.Replace(url, "https://github.com", o.srv.BaseURL(), 1)
		client = o.srv.Client()
	}
	return testRemote{r: gitstore.NewRemote(client, url, token), onFetch: o.onFetch}
}

// testRemote is the composition root's gitRemote, unwrapping a hooked store.
type testRemote struct {
	r       *gitstore.Remote
	onFetch func()
}

func (t testRemote) Branches(ctx context.Context, l domainvcs.TransferLimits) ([]domainvcs.Ref, error) {
	return t.r.Branches(ctx, l)
}

func (t testRemote) PushBranches(ctx context.Context, l domainvcs.TransferLimits) ([]domainvcs.Ref, error) {
	return t.r.PushBranches(ctx, l)
}

func (t testRemote) Fetch(ctx context.Context, branches, haves []string, dest string, l domainvcs.TransferLimits) (domainvcs.FetchReport, error) {
	if t.onFetch != nil {
		t.onFetch()
	}
	return t.r.Fetch(ctx, branches, haves, dest, l)
}

func (t testRemote) Push(ctx context.Context, store domainvcs.Store, u domainvcs.RefUpdate, l domainvcs.TransferLimits) error {
	if h, ok := store.(*hookedStore); ok {
		store = h.Store
	}
	return t.r.Push(ctx, store.(*gitstore.Store), u, l)
}

func (gitOpener) Open(ctx context.Context, path string) (domainvcs.Store, error) {
	s, err := gitstore.Open(ctx, path)
	if err != nil {
		return nil, err
	}
	return s, nil
}

func (gitOpener) Inspect(ctx context.Context, path string) (domainvcs.SourceInfo, error) {
	return gitstore.Inspect(ctx, path)
}

func (gitOpener) OpenSource(ctx context.Context, path string) (domainvcs.Reader, error) {
	s, err := gitstore.OpenSource(ctx, path)
	if err != nil {
		return nil, err
	}
	return s, nil
}

func (gitOpener) Replicate(ctx context.Context, src, dest, branch string, limits domainvcs.ReplicationLimits) (string, error) {
	return gitstore.Replicate(ctx, src, dest, branch, limits)
}

// fakeRunning is a settable runtime registry view.
type fakeRunning struct{ running map[string]bool }

func (f *fakeRunning) IsRunning(id string) bool { return f.running[id] }

// hookedOpener wraps the real opener so a test can act at chosen points of
// an operation: when a branch is resolved, when a blob is opened for
// staging, right after a branch moved, or before a replication starts.
type hookedOpener struct {
	domainvcs.Opener
	onBranch               func(name string)
	onOpenBlob             func()
	onWriteBlob            func()
	afterUpdateBranch      func()
	failBeforeUpdateBranch func() error
	failAfterUpdateBranch  func() error
	beforeReplicate        func()
	afterReplicate         func()
	failVerifyComplete     func() error
}

func (o *hookedOpener) Open(ctx context.Context, path string) (domainvcs.Store, error) {
	store, err := o.Opener.Open(ctx, path)
	if err != nil {
		return nil, err
	}
	return &hookedStore{Store: store, hooks: o}, nil
}

func (o *hookedOpener) Replicate(ctx context.Context, src, dest, branch string, limits domainvcs.ReplicationLimits) (string, error) {
	if o.beforeReplicate != nil {
		o.beforeReplicate()
	}
	head, err := o.Opener.Replicate(ctx, src, dest, branch, limits)
	if err == nil && o.afterReplicate != nil {
		o.afterReplicate()
	}
	return head, err
}

// hookedStore is the store side of hookedOpener.
type hookedStore struct {
	domainvcs.Store
	hooks *hookedOpener
}

func (h *hookedStore) Branch(name string) (string, error) {
	if h.hooks.onBranch != nil {
		h.hooks.onBranch(name)
	}
	return h.Store.Branch(name)
}

func (h *hookedStore) VerifyComplete(tips, known []string) error {
	if h.hooks.failVerifyComplete != nil {
		if err := h.hooks.failVerifyComplete(); err != nil {
			return err
		}
	}
	return h.Store.VerifyComplete(tips, known)
}

func (h *hookedStore) OpenBlob(hash string) (io.ReadCloser, int64, error) {
	if h.hooks.onOpenBlob != nil {
		h.hooks.onOpenBlob()
	}
	return h.Store.OpenBlob(hash)
}

func (h *hookedStore) WriteBlob(r io.Reader, size int64) (string, error) {
	if h.hooks.onWriteBlob != nil {
		h.hooks.onWriteBlob()
	}
	return h.Store.WriteBlob(r, size)
}

// UpdateBranch runs the hooks around the real update: one that fails before
// it (the branch does not move), one that acts on the moved branch, and one
// that makes the call report an error although the branch moved; the two
// failures are outcomes the caller cannot tell apart.
func (h *hookedStore) UpdateBranch(name, oldHash, newHash string) error {
	if h.hooks.failBeforeUpdateBranch != nil {
		return h.hooks.failBeforeUpdateBranch()
	}
	err := h.Store.UpdateBranch(name, oldHash, newHash)
	if err != nil {
		return err
	}
	if h.hooks.afterUpdateBranch != nil {
		h.hooks.afterUpdateBranch()
	}
	if h.hooks.failAfterUpdateBranch != nil {
		return h.hooks.failAfterUpdateBranch()
	}
	return nil
}

// fixture is one backend's worth of state for the service: scenario root,
// shared types, an allowed repository root, and the service itself.
type fixture struct {
	t       *testing.T
	root    string
	shared  string
	repos   string
	cfg     *config.AppConfig
	svc     *Service
	repo    *storage.Repository
	coord   *sources.Coordinator
	running *fakeRunning
	clock   time.Time
	// editing records the editing sessions a removal respects.
	editing *editing.Service
}

// author is the explicit author tests commit with.
var author = Author{Name: "Tester", Email: "tester@example.org"}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{t: t, root: t.TempDir(), shared: t.TempDir(), repos: t.TempDir(), running: &fakeRunning{running: map[string]bool{}}}
	f.cfg = &config.AppConfig{
		Paths: config.Paths{ScenariosDir: f.root, NodeTypesDir: f.shared, CustomNodeTypesDir: t.TempDir()},
		VCS: config.VCS{
			LocalRepositoryRoots:  []string{f.repos},
			ImportMaxBytes:        1 << 30,
			ImportMaxObjects:      100000,
			SubtreeMaxFiles:       500,
			SubtreeMaxFileBytes:   1 << 20,
			SubtreeMaxBytes:       1 << 24,
			SubtreeMaxPathBytes:   1024,
			BranchNameMaxBytes:    200,
			DiffMaxBytes:          1 << 20,
			DiffMaxFileBytes:      1 << 20,
			OperationTimeout:      30 * time.Second,
			PreparationTTL:        time.Hour,
			PreparationMax:        2,
			CommitMessageMaxBytes: 4096,
			HistoryPageSize:       10,
		},
	}
	writeFile(t, filepath.Join(f.shared, "box.yaml"), "runtime: image\nimage: {ref: shared:latest}\n")
	f.repo = storage.NewRepository(f.root, f.shared, f.cfg.Paths.CustomNodeTypesDir)
	coord, err := sources.New(t.Context(), f.repo, gitOpener{}, slog.New(slog.DiscardHandler), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	f.coord = coord
	f.clock = time.Unix(1_700_000_000, 0)
	f.editing = editing.New(f.cfg, coord, func() time.Time { return f.clock })
	f.svc = New(f.cfg, discardLogger, f.running, coord, gitOpener{}, nil, f.editing)
	f.svc.now = func() time.Time { return f.clock }
	return f
}

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// bareSource creates a bare repository under the allowed root holding files
// on branch main (and HEAD pointing there) and returns its path and head
// commit.
func (f *fixture) bareSource(name string, files map[string]string) (string, string) {
	const branch = "main"
	f.t.Helper()
	path := filepath.Join(f.repos, name)
	s, err := gitstore.Init(f.t.Context(), path)
	if err != nil {
		f.t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	head := commitTo(f.t, s, "", "", files, "initial")
	if err := s.CreateBranch(branch, head); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "HEAD"), []byte("ref: refs/heads/"+branch+"\n"), 0o600); err != nil {
		f.t.Fatal(err)
	}
	return path, head
}

// commitTo records files (whole-tree when prefix is "") on top of parent in
// s and returns the new commit.
func commitTo(t *testing.T, s *gitstore.Store, parent, prefix string, files map[string]string, message string) string {
	t.Helper()
	specs := make([]gitstore.FileSpec, 0, len(files))
	for p, content := range files {
		h, err := s.WriteBlob(strings.NewReader(content), int64(len(content)))
		if err != nil {
			t.Fatal(err)
		}
		mode := gitstore.ModeRegular
		if strings.HasSuffix(p, ".sh") {
			mode = gitstore.ModeExecutable
		}
		specs = append(specs, gitstore.FileSpec{Path: p, Mode: mode, Hash: h})
	}
	base := ""
	var parents []string
	if parent != "" {
		var err error
		if base, err = s.TreeOf(parent); err != nil {
			t.Fatal(err)
		}
		parents = []string{parent}
	}
	tree, err := s.ReplaceSubtree(base, prefix, specs)
	if err != nil {
		t.Fatal(err)
	}
	c, err := s.WriteCommit(tree, parents, gitstore.Signature{Name: "Src", Email: "src@example.org", When: time.Unix(1_600_000_000, 0)}, message)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// repoFiles is the content of the shared test repository: one scenario
// referencing a shared type, plus content outside it.
var repoFiles = map[string]string{
	"README.md":                          "shared scenarios\n",
	"other/notes.txt":                    "untouched\n",
	"scenarios/plant/src/scenario.yaml":  "id: plant\nnodes:\n  - {name: a, type: box}\n",
	"scenarios/plant/src/files/run.py":   "print('v1')\n",
	"scenarios/plant/src/files/tool.sh":  "#!/bin/sh\n",
	"scenarios/plant/src/files/data.bin": "\x00\x01\x02",
}

// importPlant imports the shared repository's scenario as id and returns
// the result.
func (f *fixture) importPlant(id, repoPath string) LinkResult {
	f.t.Helper()
	res, err := f.svc.ImportScenario(context.Background(), ImportRequest{RepositoryPath: repoPath, Branch: "main", ScenarioPath: "scenarios/plant", ScenarioID: id})
	if err != nil {
		f.t.Fatalf("ImportScenario(%s): %v", id, err)
	}
	return res
}

// status is Status that fails the test on error.
func (f *fixture) status(id string) Status {
	f.t.Helper()
	st, err := f.svc.Status(context.Background(), id)
	if err != nil {
		f.t.Fatalf("Status(%s): %v", id, err)
	}
	return st
}

// hook installs hooks on the service's opener and returns them for the
// test to arm.
func (f *fixture) hook() *hookedOpener {
	h := &hookedOpener{Opener: gitOpener{}}
	f.svc.opener = h
	return h
}

// transactions lists scenario id's pending transaction directories.
func (f *fixture) transactions(id string) []string {
	entries, _ := os.ReadDir(filepath.Join(f.root, id, ".heracles", "git", "transactions"))
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// src returns the absolute path of a src/-relative file of scenario id.
func (f *fixture) src(id, rel string) string {
	return filepath.Join(f.root, id, "src", filepath.FromSlash(rel))
}

// workBranch creates a work branch from the current head and returns the
// status afterwards.
func (f *fixture) workBranch(id, name string) Status {
	f.t.Helper()
	st := f.status(id)
	if _, err := f.svc.CreateBranch(context.Background(), id, st.Revision, st.Binding.State, name, FromCurrent); err != nil {
		f.t.Fatalf("CreateBranch(%s): %v", name, err)
	}
	return f.status(id)
}

// prepare is PrepareCommit at the current status.
func (f *fixture) prepare(id string) (Preparation, error) {
	st := f.status(id)
	return f.svc.PrepareCommit(context.Background(), id, st.Revision, st.Binding.State, false)
}

// commitTypes prepares and commits the materialization of the referenced
// shared types on the work branch, so later preparations see only the
// test's own edits, and returns the new head.
func (f *fixture) commitTypes(id string) string {
	f.t.Helper()
	prep, err := f.prepare(id)
	if err != nil {
		f.t.Fatalf("prepare types of %s: %v", id, err)
	}
	res, err := f.svc.Commit(context.Background(), id, prep.ID, "Materialize types", author)
	if err != nil {
		f.t.Fatalf("commit types of %s: %v", id, err)
	}
	return res.Commit.Hash
}

// dirDigest fingerprints every file under root.
func dirDigest(t *testing.T, root string) string {
	t.Helper()
	h := sha256.New()
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		_, _ = io.WriteString(h, rel)
		if d.Type().IsRegular() {
			data, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			_, _ = h.Write(data)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(h.Sum(nil))
}

func TestUnlinkedScenarioOperations(t *testing.T) {
	f := newFixture(t)
	writeFile(t, f.src("local", "scenario.yaml"), "id: local\nnodes: []\n")
	ctx := context.Background()
	st := f.status("local")
	if st.Linked {
		t.Fatal("unlinked scenario reports linked")
	}
	if _, err := f.svc.ListBranches(ctx, "local"); !errors.Is(err, ErrNotLinked) {
		t.Fatalf("ListBranches = %v", err)
	}
	if _, err := f.svc.History(ctx, "local", "", 0); !errors.Is(err, ErrNotLinked) {
		t.Fatalf("History = %v", err)
	}
	if _, err := f.svc.PrepareCommit(ctx, "local", st.Revision, "x", false); !errors.Is(err, ErrNotLinked) {
		t.Fatalf("PrepareCommit = %v", err)
	}
	if _, err := f.svc.CreateBranch(ctx, "local", st.Revision, "x", "b", FromCurrent); !errors.Is(err, ErrNotLinked) {
		t.Fatalf("CreateBranch = %v", err)
	}
	if _, err := f.svc.SwitchBranch(ctx, "local", st.Revision, "x", "b"); !errors.Is(err, ErrNotLinked) {
		t.Fatalf("SwitchBranch = %v", err)
	}
	if _, err := f.svc.Status(ctx, "ghost"); err == nil {
		t.Fatal("status of a missing scenario succeeded")
	}
}

func TestRecoveryRunsBeforeFirstAccess(t *testing.T) {
	f := newFixture(t)
	path, _ := f.bareSource("lab.git", repoFiles)
	f.importPlant("plant", path)
	// A new process: a fresh coordinator over the same root completes a source
	// replacement interrupted with src/ moved aside, before the first status read.
	coord, err := sources.New(t.Context(), f.repo, gitOpener{}, slog.New(slog.DiscardHandler), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	svc := New(f.cfg, discardLogger, f.running, coord, gitOpener{}, nil, editing.New(f.cfg, coord, time.Now))
	gitDir := filepath.Join(f.root, "plant", ".heracles", "git")
	binding, err := os.ReadFile(filepath.Join(gitDir, "binding.json"))
	if err != nil {
		t.Fatal(err)
	}
	txDir := filepath.Join(gitDir, "transactions", "replace-sources-crash")
	writeFile(t, filepath.Join(txDir, "journal.json"), `{"format":1,"op":"replace-sources","state":"publishing","binding":`+string(binding)+`}`)
	if err := os.Rename(f.src("plant", ""), filepath.Join(txDir, "src.old")); err != nil {
		t.Fatal(err)
	}
	if err := os.CopyFS(filepath.Join(txDir, "src"), os.DirFS(filepath.Join(txDir, "src.old"))); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(txDir, "src", "nodes", "box.yaml"), "runtime: image\nimage: {ref: recovered:latest}\n")
	st, err := svc.Status(context.Background(), "plant")
	if err != nil {
		t.Fatalf("Status after crash: %v", err)
	}
	if data, _ := os.ReadFile(f.src("plant", "nodes/box.yaml")); !strings.Contains(string(data), "recovered:latest") {
		t.Fatalf("journal not replayed before the read: %q", data)
	}
	if len(st.Changes) != 1 || st.Changes[0].Path != "nodes/box.yaml" {
		t.Fatalf("status after replay = %+v", st.Changes)
	}
	if _, err := os.Stat(txDir); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("replayed transaction kept")
	}
	// Preparations of the previous run are gone.
	if _, err := svc.Commit(context.Background(), "plant", "old", "msg", author); !errors.Is(err, ErrPreparationExpired) {
		t.Fatalf("old preparation = %v", err)
	}
}

func TestOperationsStopWhenOutOfTime(t *testing.T) {
	f := newFixture(t)
	path, _ := f.bareSource("lab.git", repoFiles)
	f.importPlant("plant", path)
	f.workBranch("plant", "feature")
	f.commitTypes("plant")
	ctx := context.Background()
	writeFile(t, f.src("plant", "files/run.py"), "print('v2')\n")
	// With no time at all, a preparation is refused before it builds
	// anything and holds no slot.
	f.cfg.VCS.OperationTimeout = 0
	st := f.status("plant")
	if _, err := f.svc.PrepareCommit(ctx, "plant", st.Revision, st.Binding.State, false); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("prepare with no time = %v", err)
	}
	f.cfg.VCS.OperationTimeout = 30 * time.Second
	prep, err := f.prepare("plant")
	if err != nil {
		t.Fatal(err)
	}
	// A commit whose request is cancelled keeps its preparation: running
	// out of time is not a definitive refusal.
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := f.svc.Commit(cancelled, "plant", prep.ID, "msg", author); !errors.Is(err, context.Canceled) {
		t.Fatalf("commit with a cancelled context = %v", err)
	}
	res, err := f.svc.Commit(ctx, "plant", prep.ID, "msg", author)
	if err != nil {
		t.Fatalf("commit after a cancelled attempt: %v", err)
	}
	// A switch cancelled while it stages the target -- here as the last
	// blob is read, so the staging completes and the check before
	// publication is what stops it: nothing outside the transaction
	// changes and the transaction is dropped.
	hooks := f.hook()
	switchCtx, cancelSwitch := context.WithCancel(ctx)
	defer cancelSwitch()
	opened := 0
	hooks.onOpenBlob = func() {
		opened++
		if opened == 4 {
			cancelSwitch()
		}
	}
	st = f.status("plant")
	before := dirDigest(t, f.src("plant", ""))
	if _, err := f.svc.SwitchBranch(switchCtx, "plant", st.Revision, st.Binding.State, "main"); !errors.Is(err, context.Canceled) {
		t.Fatalf("switch cancelled while staging = %v", err)
	}
	if opened != 4 {
		t.Fatalf("the base tree staged %d blobs, want 4", opened)
	}
	if dirDigest(t, f.src("plant", "")) != before {
		t.Fatal("a cancelled switch changed src/")
	}
	after := f.status("plant")
	if after.Binding.State != st.Binding.State || after.Binding.WorkBranch != "feature" || after.Current.Hash != res.Commit.Hash {
		t.Fatalf("a cancelled switch changed the binding: %+v", after.Binding)
	}
	if left := f.transactions("plant"); len(left) != 0 {
		t.Fatalf("a cancelled switch left transactions: %v", left)
	}
}

func TestCancellationBeforePublication(t *testing.T) {
	f := newFixture(t)
	path, _ := f.bareSource("lab.git", repoFiles)
	hooks := f.hook()
	// An import cancelled as the last blob of the subtree is staged: the
	// staging completes, yet no scenario is published and nothing is left.
	importCtx, cancelImport := context.WithCancel(context.Background())
	defer cancelImport()
	opened := 0
	hooks.onOpenBlob = func() {
		opened++
		if opened == 4 {
			cancelImport()
		}
	}
	_, err := f.svc.ImportScenario(importCtx, ImportRequest{RepositoryPath: path, Branch: "main", ScenarioPath: "scenarios/plant", ScenarioID: "plant"})
	if !errors.Is(err, context.Canceled) || opened != 4 {
		t.Fatalf("import cancelled at the last blob = %v (opened %d)", err, opened)
	}
	if ids, _ := f.repo.IDs(t.Context()); len(ids) != 0 {
		t.Fatalf("a cancelled import published a scenario: %v", ids)
	}
	if entries, _ := os.ReadDir(f.root); len(entries) != 0 {
		t.Fatalf("a cancelled import left %d entries in the root", len(entries))
	}
	hooks.onOpenBlob = nil

	// A preparation cancelled as its last blob is written: no preparation
	// exists afterwards, no manifest, and the slot is free.
	f.importPlant("plant", path)
	f.workBranch("plant", "feature")
	f.commitTypes("plant")
	writeFile(t, f.src("plant", "files/run.py"), "print('v2')\n")
	st := f.status("plant")
	prepCtx, cancelPrep := context.WithCancel(context.Background())
	defer cancelPrep()
	written := 0
	hooks.onWriteBlob = func() {
		written++
		if written == 5 {
			cancelPrep()
		}
	}
	_, err = f.svc.PrepareCommit(prepCtx, "plant", st.Revision, st.Binding.State, false)
	if !errors.Is(err, context.Canceled) || written != 5 {
		t.Fatalf("preparation cancelled at the last blob = %v (written %d)", err, written)
	}
	hooks.onWriteBlob = nil
	live := 0
	f.svc.mu.Lock()
	for _, p := range f.svc.preparations {
		if p.committed == nil {
			live++
		}
	}
	f.svc.mu.Unlock()
	if live != 0 {
		t.Fatalf("%d live preparations after a cancelled one", live)
	}
	if _, err := f.svc.PrepareCommit(context.Background(), "plant", st.Revision, st.Binding.State, false); err != nil {
		t.Fatalf("preparation after the cancelled one: %v", err)
	}

	// A link cancelled once its replica is complete publishes nothing and
	// leaves no staging.
	writeFile(t, f.src("local", "scenario.yaml"), "id: local\nnodes: []\n")
	lst := f.status("local")
	linkCtx, cancelLink := context.WithCancel(context.Background())
	defer cancelLink()
	hooks.afterReplicate = func() {
		hooks.afterReplicate = nil
		cancelLink()
	}
	if _, err := f.svc.LinkScenario(linkCtx, "local", lst.Revision, LinkRequest{RepositoryPath: path, Branch: "main", ScenarioPath: "scenarios/local"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("link cancelled after its replica = %v", err)
	}
	if f.status("local").Linked {
		t.Fatal("a cancelled link published a binding")
	}
	entries, _ := os.ReadDir(filepath.Join(f.root, "local", ".heracles"))
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "git") {
			t.Fatalf("a cancelled link left %s", e.Name())
		}
	}
}

// discardLogger drops every record.
var discardLogger = slog.New(slog.DiscardHandler)

// TestWarningsGoToTheContextLoggerElseTheServiceOne checks that a problem
// the service only logs reaches the logger its context carries, and the
// service's own logger, tagged with its component, otherwise.
func TestWarningsGoToTheContextLoggerElseTheServiceOne(t *testing.T) {
	f := newFixture(t)
	var own, carried bytes.Buffer
	svc := New(f.cfg, slog.New(slog.NewJSONHandler(&own, nil)), f.running, f.coord, gitOpener{}, nil, f.editing)
	cause := errors.New("network down")
	ctx := logging.IntoContext(t.Context(), slog.New(slog.NewJSONHandler(&carried, nil)))
	if err := svc.recordFetchFailure(ctx, "missing", Binding{}, cause); !errors.Is(err, cause) {
		t.Fatalf("recordFetchFailure = %v, want the fetch's own error", err)
	}
	if !strings.Contains(carried.String(), `"msg":"could not record a failed fetch"`) || own.Len() != 0 {
		t.Fatalf("with a context logger: carried %q, own %q", carried.String(), own.String())
	}
	if err := svc.recordFetchFailure(t.Context(), "missing", Binding{}, cause); !errors.Is(err, cause) {
		t.Fatalf("recordFetchFailure = %v, want the fetch's own error", err)
	}
	if out := own.String(); !strings.Contains(out, `"component":"orchestration/vcs"`) || !strings.Contains(out, `"failure":"failed"`) {
		t.Fatalf("service logger output = %q", out)
	}
}
