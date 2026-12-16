package vcs

import (
	"context"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"heracles/backend/adapters/gitstore"
	"heracles/backend/domain/scenario/scenariotest"
	"heracles/backend/orchestration/sources"
	"heracles/backend/schema"
)

func TestPrepareAndCommitRecordExactContent(t *testing.T) {
	f := newFixture(t)
	path, _ := f.bareSource("lab.git", repoFiles)
	f.importPlant("plant", path)
	ctx := context.Background()

	f.workBranch("plant", "feature")
	// The first preparation materializes the referenced shared type, which
	// is itself a change to record.
	first, err := f.prepare("plant")
	if err != nil || strings.Join(first.Materialized, ",") != "box" || len(first.Changes) != 1 || first.Changes[0].Path != "nodes/box.yaml" {
		t.Fatalf("first preparation = %+v, %v", first, err)
	}
	if data, _ := os.ReadFile(f.src("plant", "nodes/box.yaml")); !strings.Contains(string(data), "shared:latest") {
		t.Fatalf("type not materialized: %q", data)
	}
	typeCommit, err := f.svc.Commit(ctx, "plant", first.ID, "Materialize box", author)
	if err != nil {
		t.Fatalf("commit the materialized type: %v", err)
	}
	head := typeCommit.Commit.Hash
	if _, err := f.prepare("plant"); !errors.Is(err, ErrNothingToCommit) {
		t.Fatalf("prepare with clean sources = %v", err)
	}

	// Edit: modify, add, delete, chmod, binary.
	writeFile(t, f.src("plant", "files/run.py"), "print('v2')\n")
	writeFile(t, f.src("plant", "files/new.txt"), "new\n")
	if err := os.Remove(f.src("plant", "files/data.bin")); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(f.src("plant", "files/tool.sh"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeFile(t, f.src("plant", "files/image.bin"), "\x00\xff\x00")
	st := f.status("plant")
	if len(st.Changes) != 5 {
		t.Fatalf("status changes = %+v", st.Changes)
	}

	prep, err := f.prepare("plant")
	if err != nil {
		t.Fatalf("PrepareCommit: %v", err)
	}
	if prep.Branch != "feature" || prep.ParentCommit != head || len(prep.Materialized) != 0 || prep.Revision != st.Revision {
		t.Fatalf("preparation = %+v", prep)
	}
	kinds := map[string]string{}
	for _, c := range prep.Changes {
		kinds[c.Path] = c.Kind.String()
	}
	want := map[string]string{"files/run.py": "modified", "files/new.txt": "added", "files/data.bin": "deleted", "files/tool.sh": "modified", "files/image.bin": "added"}
	if len(kinds) != len(want) {
		t.Fatalf("changes = %v", kinds)
	}
	for p, k := range want {
		if kinds[p] != k {
			t.Fatalf("change %s = %q, want %q (all: %v)", p, kinds[p], k, kinds)
		}
	}
	if !strings.Contains(prep.Patch, "-print('v1')") || !strings.Contains(prep.Patch, "+print('v2')") || prep.Truncated {
		t.Fatalf("patch = %q", prep.Patch)
	}
	if f.status("plant").Revision != prep.Revision {
		t.Fatal("status revision differs from the prepared one")
	}

	// Refusals before the commit.
	if _, err := f.svc.Commit(ctx, "plant", prep.ID, "  ", author); !errors.Is(err, ErrMessageRequired) {
		t.Fatalf("empty message = %v", err)
	}
	if _, err := f.svc.Commit(ctx, "plant", prep.ID, "msg", Author{}); !errors.Is(err, ErrAuthorRequired) {
		t.Fatalf("no author = %v", err)
	}
	if _, err := f.svc.Commit(ctx, "plant", "unknown", "msg", author); !errors.Is(err, ErrPreparationExpired) {
		t.Fatalf("unknown preparation = %v", err)
	}

	// Commit, also while deployed: a commit records saved content only.
	f.running.running["plant"] = true
	res, err := f.svc.Commit(ctx, "plant", prep.ID, "Edit the plant", author)
	f.running.running["plant"] = false
	if err != nil {
		t.Fatalf("Commit: %v", err)
	}
	if res.Commit.Message != "Edit the plant\n" || res.Commit.Author.Name != "Tester" || len(res.Commit.Parents) != 1 || res.Commit.Parents[0] != head {
		t.Fatalf("commit = %+v", res.Commit)
	}
	// A retry returns the same commit instead of recording another.
	again, err := f.svc.Commit(ctx, "plant", prep.ID, "Edit the plant", author)
	if err != nil || again.Commit.Hash != res.Commit.Hash {
		t.Fatalf("retry = %+v, %v", again, err)
	}
	after := f.status("plant")
	if after.Current.Hash != res.Commit.Hash || after.Base.Hash == head || len(after.Changes) != 0 || after.Revision != prep.Revision {
		t.Fatalf("status after commit = %+v", after)
	}
	log, _ := f.svc.History(ctx, "plant", "feature", 10)
	if len(log) != 3 || log[0].Hash != res.Commit.Hash || log[1].Hash != head || log[2].Hash != after.Base.Hash {
		t.Fatalf("history = %+v", log)
	}
	// Content outside the scenario is preserved and the recorded bytes are
	// the working files' bytes.
	store, err := gitstore.Open(t.Context(), filepath.Join(f.root, "plant", ".heracles", "git", "repository.git"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	entries, err := store.ListTree(res.Commit.Hash, "")
	if err != nil {
		t.Fatal(err)
	}
	paths := map[string]gitstore.TreeEntry{}
	for _, e := range entries {
		paths[e.Path] = e
	}
	if _, ok := paths["README.md"]; !ok {
		t.Fatal("content outside the scenario was dropped")
	}
	if _, ok := paths["other/notes.txt"]; !ok {
		t.Fatal("other directories were dropped")
	}
	if e := paths["scenarios/plant/src/files/tool.sh"]; e.Mode != gitstore.ModeRegular {
		t.Fatalf("mode change not recorded: %+v", e)
	}
	rc, _, err := store.OpenBlob(paths["scenarios/plant/src/files/run.py"].Hash)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(data) != "print('v2')\n" {
		t.Fatalf("recorded content = %q", data)
	}
	// The sources were not rewritten by the commit.
	if data, _ := os.ReadFile(f.src("plant", "files/run.py")); string(data) != "print('v2')\n" {
		t.Fatalf("commit rewrote the sources: %q", data)
	}
}

func TestCommitPreconditions(t *testing.T) {
	f := newFixture(t)
	path, _ := f.bareSource("lab.git", repoFiles)
	f.importPlant("plant", path)
	f.workBranch("plant", "feature")
	ctx := context.Background()
	head := f.commitTypes("plant")

	// Sources edited after the preparation: the revision is stale, and the
	// preparation is dropped.
	writeFile(t, f.src("plant", "files/run.py"), "print('v2')\n")
	prep, err := f.prepare("plant")
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, f.src("plant", "files/run.py"), "print('v3 after prepare')\n")
	if _, err := f.svc.Commit(ctx, "plant", prep.ID, "msg", author); !errors.Is(err, sources.ErrStaleRevision) {
		t.Fatalf("commit after an edit = %v, want ErrStaleRevision", err)
	}
	if _, err := f.svc.Commit(ctx, "plant", prep.ID, "msg", author); !errors.Is(err, ErrPreparationExpired) {
		t.Fatalf("a preparation refused for a stale revision must be dropped: %v", err)
	}
	if st := f.status("plant"); st.Current.Hash != head {
		t.Fatal("a refused commit advanced the branch")
	}

	// An in-place rewrite that keeps size and mtime slips past the revision
	// but not past the content comparison the commit makes.
	writeFile(t, f.src("plant", "files/run.py"), "print('v2')\n")
	prep, err = f.prepare("plant")
	if err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(f.src("plant", "files/run.py"))
	if err := os.WriteFile(f.src("plant", "files/run.py"), []byte("print('vX')\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(f.src("plant", "files/run.py"), info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Commit(ctx, "plant", prep.ID, "msg", author); !errors.Is(err, ErrPreparationStale) {
		t.Fatalf("commit after an in-place rewrite = %v, want ErrPreparationStale", err)
	}

	// Two preparations on the same head: the second loses once the first
	// commits. Preparations are capped per scenario.
	writeFile(t, f.src("plant", "files/run.py"), "print('v2')\n")
	first, err := f.prepare("plant")
	if err != nil {
		t.Fatal(err)
	}
	second, err := f.prepare("plant")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.prepare("plant"); !errors.Is(err, ErrTooManyPreparations) {
		t.Fatalf("third preparation = %v, want ErrTooManyPreparations", err)
	}
	if _, err := f.svc.Commit(ctx, "plant", first.ID, "first", author); err != nil {
		t.Fatalf("first commit: %v", err)
	}
	if _, err := f.svc.Commit(ctx, "plant", second.ID, "second", author); !errors.Is(err, ErrHeadChanged) {
		t.Fatalf("second commit on the moved head = %v, want ErrHeadChanged", err)
	}
	// A preparation of another scenario, and an expired one.
	f.importPlant("plant2", path)
	f.workBranch("plant2", "feature")
	f.commitTypes("plant2")
	writeFile(t, f.src("plant2", "files/run.py"), "print('v2')\n")
	other, err := f.prepare("plant2")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Commit(ctx, "plant", other.ID, "msg", author); !errors.Is(err, ErrPreparationExpired) {
		t.Fatalf("preparation of another scenario = %v", err)
	}
	f.clock = f.clock.Add(2 * time.Hour)
	if _, err := f.svc.Commit(ctx, "plant2", other.ID, "msg", author); !errors.Is(err, ErrPreparationExpired) {
		t.Fatalf("expired preparation = %v", err)
	}
	// The configured author is the fallback.
	f.cfg.VCS.AuthorName, f.cfg.VCS.AuthorEmail = "Cfg", "cfg@example.org"
	p, err := f.prepare("plant2")
	if err != nil {
		t.Fatal(err)
	}
	res, err := f.svc.Commit(ctx, "plant2", p.ID, "configured author", Author{})
	if err != nil || res.Commit.Author.Email != "cfg@example.org" {
		t.Fatalf("commit with the configured author = %+v, %v", res, err)
	}
	// A binding change between preparation and commit is refused.
	writeFile(t, f.src("plant2", "files/run.py"), "print('v4')\n")
	p, err = f.prepare("plant2")
	if err != nil {
		t.Fatal(err)
	}
	st := f.status("plant2")
	if _, err := f.svc.CreateBranch(ctx, "plant2", st.Revision, st.Binding.State, "side", FromCurrent); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Commit(ctx, "plant2", p.ID, "msg", author); !errors.Is(err, ErrBindingChanged) {
		t.Fatalf("commit after a branch switch = %v, want ErrBindingChanged", err)
	}
	// A stale binding token is refused by the preparation too.
	if _, err := f.svc.PrepareCommit(ctx, "plant2", f.status("plant2").Revision, st.Binding.State, false); !errors.Is(err, ErrBindingChanged) {
		t.Fatalf("prepare with an old binding = %v", err)
	}
	if _, err := f.svc.PrepareCommit(ctx, "plant2", "", st.Binding.State, false); !errors.Is(err, sources.ErrRevisionRequired) {
		t.Fatalf("prepare without a revision = %v", err)
	}
}

func TestDraftNotDeployReadyIsCommittable(t *testing.T) {
	f := newFixture(t)
	path, _ := f.bareSource("lab.git", repoFiles)
	f.importPlant("plant", path)
	f.workBranch("plant", "feature")
	// A plant with no sensors or actuators fails deploy readiness but is a
	// valid draft.
	scenariotest.WriteTypes(t, f.src("plant", "nodes"))
	writeFile(t, f.src("plant", "scenario.yaml"), "id: plant\nnodes:\n  - name: tank\n    type: fixture_plant\n    runtime: plant\n    plant: {script: files/run.py, step: 10ms}\n")
	prep, err := f.prepare("plant")
	if err != nil {
		t.Fatalf("prepare a draft: %v", err)
	}
	if _, err := f.svc.Commit(context.Background(), "plant", prep.ID, "draft", author); err != nil {
		t.Fatalf("commit a draft: %v", err)
	}
}

func TestCommitOutcomeSurvivesFailuresAfterTheBranchMoved(t *testing.T) {
	f := newFixture(t)
	path, _ := f.bareSource("lab.git", repoFiles)
	f.importPlant("plant", path)
	f.workBranch("plant", "feature")
	head := f.commitTypes("plant")
	ctx := context.Background()
	hooks := f.hook()
	writeFile(t, f.src("plant", "files/run.py"), "print('v2')\n")
	prep, err := f.prepare("plant")
	if err != nil {
		t.Fatal(err)
	}
	// An external write lands right after the branch moved, so the
	// coordinated read fails afterwards: the commit is on the branch and
	// is the outcome reported, once, with a retry returning the same.
	hooks.afterUpdateBranch = func() {
		hooks.afterUpdateBranch = nil
		writeFile(t, f.src("plant", "files/run.py"), "print('external edit')\n")
	}
	res, err := f.svc.Commit(ctx, "plant", prep.ID, "edit", author)
	if err != nil || len(res.Commit.Parents) != 1 || res.Commit.Parents[0] != head {
		t.Fatalf("Commit = %+v, %v", res, err)
	}
	again, err := f.svc.Commit(ctx, "plant", prep.ID, "edit", author)
	if err != nil || again.Commit.Hash != res.Commit.Hash {
		t.Fatalf("retry = %+v, %v", again, err)
	}
	st := f.status("plant")
	if st.Current.Hash != res.Commit.Hash || len(st.Changes) != 1 || st.Changes[0].Path != "files/run.py" {
		t.Fatalf("status = %+v", st)
	}
	if log, _ := f.svc.History(ctx, "plant", "feature", 10); len(log) != 3 {
		t.Fatalf("history has %d commits, want 3", len(log))
	}

	// The note of a recorded commit is lost (a crash between moving the
	// branch and noting it would lose it): the retry recognizes the branch
	// head as this preparation's commit, with and without the sources
	// having moved on since.
	writeFile(t, f.src("plant", "files/run.py"), "print('v3')\n")
	prep, err = f.prepare("plant")
	if err != nil {
		t.Fatal(err)
	}
	res, err = f.svc.Commit(ctx, "plant", prep.ID, "v3", author)
	if err != nil {
		t.Fatal(err)
	}
	forget := func() {
		f.svc.mu.Lock()
		f.svc.preparations[prep.ID].committed = nil
		f.svc.mu.Unlock()
	}
	forget()
	again, err = f.svc.Commit(ctx, "plant", prep.ID, "v3", author)
	if err != nil || again.Commit.Hash != res.Commit.Hash {
		t.Fatalf("retry with a lost note = %+v, %v", again, err)
	}
	forget()
	writeFile(t, f.src("plant", "files/new.txt"), "later\n")
	again, err = f.svc.Commit(ctx, "plant", prep.ID, "v3", author)
	if err != nil || again.Commit.Hash != res.Commit.Hash {
		t.Fatalf("retry with a lost note and a stale revision = %+v, %v", again, err)
	}
	if log, _ := f.svc.History(ctx, "plant", "feature", 10); len(log) != 4 {
		t.Fatalf("history has %d commits, want 4", len(log))
	}
	// A retry with other wording after the note was lost still returns that
	// very commit: the identity is the commit the attempt wrote, not its
	// message.
	forget()
	if again, err := f.svc.Commit(ctx, "plant", prep.ID, "another message", author); err != nil || again.Commit.Hash != res.Commit.Hash {
		t.Fatalf("retry with other wording = %+v, %v", again, err)
	}
}

func TestPreparationSlotsAreReservedAtomically(t *testing.T) {
	f := newFixture(t)
	path, _ := f.bareSource("lab.git", repoFiles)
	f.importPlant("plant", path)
	f.workBranch("plant", "feature")
	f.commitTypes("plant")
	ctx := context.Background()
	writeFile(t, f.src("plant", "files/run.py"), "print('v2')\n")
	st := f.status("plant")
	const requests = 6
	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		ok, full int
		others   []error
	)
	for i := 0; i < requests; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := f.svc.PrepareCommit(ctx, "plant", st.Revision, st.Binding.State, false)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				ok++
			case errors.Is(err, ErrTooManyPreparations):
				full++
			default:
				others = append(others, err)
			}
		}()
	}
	wg.Wait()
	if ok != f.cfg.VCS.PreparationMax || full != requests-ok || len(others) != 0 {
		t.Fatalf("%d concurrent preparations: %d built, %d refused as too many, other errors %v (max %d)", requests, ok, full, others, f.cfg.VCS.PreparationMax)
	}
	live := 0
	f.svc.mu.Lock()
	for _, p := range f.svc.preparations {
		if p.committed == nil {
			live++
		}
	}
	f.svc.mu.Unlock()
	if live != f.cfg.VCS.PreparationMax {
		t.Fatalf("%d live preparations indexed, want %d", live, f.cfg.VCS.PreparationMax)
	}

	// A preparation that is not built -- nothing to commit, or a cancelled
	// request -- holds no slot afterwards.
	f.importPlant("plant2", path)
	f.workBranch("plant2", "feature")
	f.commitTypes("plant2")
	if _, err := f.prepare("plant2"); !errors.Is(err, ErrNothingToCommit) {
		t.Fatalf("prepare with clean sources = %v", err)
	}
	writeFile(t, f.src("plant2", "files/run.py"), "print('v2')\n")
	st2 := f.status("plant2")
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := f.svc.PrepareCommit(cancelled, "plant2", st2.Revision, st2.Binding.State, false); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled preparation = %v", err)
	}
	for i := 0; i < f.cfg.VCS.PreparationMax; i++ {
		if _, err := f.svc.PrepareCommit(ctx, "plant2", st2.Revision, st2.Binding.State, false); err != nil {
			t.Fatalf("preparation %d after released slots: %v", i+1, err)
		}
	}
	if _, err := f.prepare("plant2"); !errors.Is(err, ErrTooManyPreparations) {
		t.Fatalf("preparation over the maximum = %v", err)
	}
}

func TestCommitRetryRecognizesOnlyItsOwnCommit(t *testing.T) {
	f := newFixture(t)
	path, _ := f.bareSource("lab.git", repoFiles)
	f.importPlant("plant", path)
	f.workBranch("plant", "feature")
	typesHead := f.commitTypes("plant")
	ctx := context.Background()
	alice := Author{Name: "Alice", Email: "alice@example.org"}
	bob := Author{Name: "Bob", Email: "bob@example.org"}
	// Two preparations of the same content: Alice commits hers; Bob's
	// confirmation of his, with the same message, is a conflict -- never
	// Alice's commit handed to him as his own.
	writeFile(t, f.src("plant", "files/run.py"), "print('v2')\n")
	a, err := f.prepare("plant")
	if err != nil {
		t.Fatal(err)
	}
	b, err := f.prepare("plant")
	if err != nil {
		t.Fatal(err)
	}
	resA, err := f.svc.Commit(ctx, "plant", a.ID, "same message", alice)
	if err != nil || resA.Commit.Author.Name != "Alice" || resA.Commit.Parents[0] != typesHead {
		t.Fatalf("Alice's commit = %+v, %v", resA, err)
	}
	if _, err := f.svc.Commit(ctx, "plant", b.ID, "same message", bob); !errors.Is(err, ErrHeadChanged) {
		t.Fatalf("Bob's commit of the same content = %v, want ErrHeadChanged", err)
	}
	if log, _ := f.svc.History(ctx, "plant", "feature", 10); len(log) != 3 || log[0].Hash != resA.Commit.Hash {
		t.Fatalf("history = %+v", log)
	}

	// An attempt whose branch update moved the branch to C1 but reported an
	// error (an outcome the caller cannot tell). Before the retry, another
	// tab edits the sources and publishes C2 on top of C1. The retry, at a
	// stale revision, recognizes C1 behind C2 as the commit it wrote:
	// returns it, records no second one, leaves the head on C2; a retry
	// with other wording returns the same.
	writeFile(t, f.src("plant", "files/run.py"), "print('v3')\n")
	prep, err := f.prepare("plant")
	if err != nil {
		t.Fatal(err)
	}
	hooks := f.hook()
	unknown := errors.New("ref store: outcome unknown")
	hooks.failAfterUpdateBranch = func() error {
		hooks.failAfterUpdateBranch = nil
		return unknown
	}
	if _, err := f.svc.Commit(ctx, "plant", prep.ID, "v3", alice); !errors.Is(err, unknown) {
		t.Fatalf("commit with an uncertain outcome = %v", err)
	}
	c1 := f.status("plant").Current.Hash
	if c1 == resA.Commit.Hash {
		t.Fatal("the uncertain attempt did not move the branch")
	}
	writeFile(t, f.src("plant", "files/run.py"), "print('bob on top')\n")
	bprep, err := f.prepare("plant")
	if err != nil {
		t.Fatal(err)
	}
	resB, err := f.svc.Commit(ctx, "plant", bprep.ID, "on top of the lost one", bob)
	if err != nil || resB.Commit.Parents[0] != c1 {
		t.Fatalf("Bob's commit on top = %+v, %v", resB, err)
	}
	res, err := f.svc.Commit(ctx, "plant", prep.ID, "v3", alice)
	if err != nil || res.Commit.Hash != c1 || res.Commit.Parents[0] != resA.Commit.Hash || res.Commit.Message != "v3\n" {
		t.Fatalf("retry after an uncertain outcome with the branch moved on = %+v, %v (want %s)", res, err, c1)
	}
	if again, err := f.svc.Commit(ctx, "plant", prep.ID, "other wording", alice); err != nil || again.Commit.Hash != c1 {
		t.Fatalf("second retry = %+v, %v", again, err)
	}
	if st := f.status("plant"); st.Current.Hash != resB.Commit.Hash {
		t.Fatalf("the retry moved the head: %s, want %s", st.Current.Hash, resB.Commit.Hash)
	}
	if log, _ := f.svc.History(ctx, "plant", "feature", 10); len(log) != 5 || log[0].Hash != resB.Commit.Hash || log[1].Hash != c1 {
		t.Fatalf("history after the retries = %d commits (want 5: initial, types, Alice, C1, C2)", len(log))
	}

	// An attempt whose branch update failed before moving the branch: its
	// commit object lingers unreferenced and is not taken for a published
	// one -- the retry publishes anew, once.
	writeFile(t, f.src("plant", "files/run.py"), "print('v4')\n")
	prep, err = f.prepare("plant")
	if err != nil {
		t.Fatal(err)
	}
	hooks.failBeforeUpdateBranch = func() error {
		hooks.failBeforeUpdateBranch = nil
		return unknown
	}
	if _, err := f.svc.Commit(ctx, "plant", prep.ID, "v4", alice); !errors.Is(err, unknown) {
		t.Fatalf("commit failing before the update = %v", err)
	}
	if st := f.status("plant"); st.Current.Hash != resB.Commit.Hash {
		t.Fatal("a failed update moved the branch")
	}
	res, err = f.svc.Commit(ctx, "plant", prep.ID, "v4", alice)
	if err != nil || res.Commit.Parents[0] != resB.Commit.Hash || res.Commit.Message != "v4\n" {
		t.Fatalf("retry after a failed update = %+v, %v", res, err)
	}
	if log, _ := f.svc.History(ctx, "plant", "feature", 10); len(log) != 6 || log[0].Hash != res.Commit.Hash {
		t.Fatalf("history after the republished attempt = %d commits (want 6)", len(log))
	}
}

// TestCommitRecordsNoClearSecretUnlessAsked checks a commit records the
// placeholder for a secret its working copy holds in clear, and the value
// only when the preparation asks for it; both commits go through.
func TestCommitRecordsNoClearSecretUnlessAsked(t *testing.T) {
	f := newFixture(t)
	files := maps.Clone(repoFiles)
	files["scenarios/plant/src/scenario.yaml"] = "id: plant\nnodes:\n  - {name: a, type: box, env: [\"TOKEN=t0k\"]}\n"
	path, _ := f.bareSource("lab.git", files)
	f.importPlant("plant", path)
	f.workBranch("plant", "feature")
	ctx := context.Background()

	sealed, err := f.prepare("plant")
	if err != nil {
		t.Fatalf("PrepareCommit: %v", err)
	}
	if !addsLine(sealed.Patch, "TOKEN="+schema.RedactedSecret) || addsLine(sealed.Patch, "t0k") {
		t.Fatalf("patch without secrets = %q, want the placeholder added and no value", sealed.Patch)
	}
	if _, err := f.svc.Commit(ctx, "plant", sealed.ID, "Seal", author); err != nil {
		t.Fatalf("Commit: %v", err)
	}

	writeFile(t, f.src("plant", "files/run.py"), "print('v2')\n")
	st := f.status("plant")
	withSecrets, err := f.svc.PrepareCommit(ctx, "plant", st.Revision, st.Binding.State, true)
	if err != nil {
		t.Fatalf("PrepareCommit with secrets: %v", err)
	}
	if !addsLine(withSecrets.Patch, "TOKEN=t0k") {
		t.Fatalf("patch with secrets = %q, want the value added", withSecrets.Patch)
	}
	if _, err := f.svc.Commit(ctx, "plant", withSecrets.ID, "With secrets", author); err != nil {
		t.Fatalf("Commit with secrets: %v", err)
	}
}

// addsLine reports whether patch adds a line containing s.
func addsLine(patch, s string) bool {
	for line := range strings.SplitSeq(patch, "\n") {
		if strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++") && strings.Contains(line, s) {
			return true
		}
	}
	return false
}
