package vcs

import (
	"context"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"heracles/backend/adapters/gitstore"
	domainvcs "heracles/backend/domain/vcs"
	"heracles/backend/orchestration/sources"
	"heracles/backend/schema"
)

func TestPrepareAndCommitRecordExactContent(t *testing.T) {
	f := newFixture(t)
	path, _ := f.bareSource("lab.git", repoFiles)
	f.importPlant("plant", path)
	ctx := context.Background()

	f.workBranch("plant", "feature")
	head := f.commitNote()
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
	if prep.Branch != "feature" || prep.ID == "" {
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
	if patch := patchOf(prep, "files/run.py"); !strings.Contains(patch, "-print('v1')") || !strings.Contains(patch, "+print('v2')") {
		t.Fatalf("patch = %q", patch)
	}

	// Refusals before the commit.
	if _, err := f.svc.Commit(ctx, "plant", prep.ID, "  "); !errors.Is(err, ErrMessageRequired) {
		t.Fatalf("empty message = %v", err)
	}
	f.running.email = ""
	if _, err := f.svc.Commit(ctx, "plant", prep.ID, "msg"); !errors.Is(err, ErrAuthorRequired) {
		t.Fatalf("no author = %v", err)
	}
	f.running.email = "tester@example.org"
	if _, err := f.svc.Commit(ctx, "plant", "unknown", "msg"); !errors.Is(err, ErrPreparationExpired) {
		t.Fatalf("unknown preparation = %v", err)
	}

	// Commit, also while deployed: a commit records saved content only.
	f.running.running["plant"] = true
	res, err := f.svc.Commit(ctx, "plant", prep.ID, "Edit the plant")
	f.running.running["plant"] = false
	if err != nil {
		t.Fatalf("Commit: %v", err)
	}
	if res.Message != "Edit the plant\n" || res.Author.Name != "Tester" || len(res.Parents) != 1 || res.Parents[0] != head {
		t.Fatalf("commit = %+v", res)
	}
	// A retry returns the same commit instead of recording another.
	again, err := f.svc.Commit(ctx, "plant", prep.ID, "Edit the plant")
	if err != nil || again.Hash != res.Hash {
		t.Fatalf("retry = %+v, %v", again, err)
	}
	after := f.status("plant")
	if after.Current.Hash != res.Hash || after.Base.Hash == head || len(after.Changes) != 0 || after.Revision != st.Revision {
		t.Fatalf("status after commit = %+v", after)
	}
	log := after.History
	if len(log) != 3 || log[0].Hash != res.Hash || log[1].Hash != head || log[2].Hash != after.Base.Hash {
		t.Fatalf("history = %+v", log)
	}
	// Content outside the scenario is preserved and the recorded bytes are
	// the working files' bytes.
	store, err := gitstore.Open(t.Context(), filepath.Join(f.root, "plant", ".heracles", "git", "repository.git"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	entries, err := store.ListTree(res.Hash, "")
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

// TestCommitRecordsWhatWasReviewed checks a file edited after the review stays
// an uncommitted change, and the commit holds the reviewed content.
func TestCommitRecordsWhatWasReviewed(t *testing.T) {
	f := newFixture(t)
	path, _ := f.bareSource("lab.git", repoFiles)
	f.importPlant("plant", path)
	writeFile(t, f.src("plant", "files/run.py"), "print('reviewed')\n")
	prep, err := f.prepare("plant")
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, f.src("plant", "files/run.py"), "print('edited later')\n")
	if _, err := f.svc.Commit(t.Context(), "plant", prep.ID, "msg"); err != nil {
		t.Fatalf("Commit after an edit = %v", err)
	}
	change, err := f.svc.DiffFile(t.Context(), "plant", "files/run.py")
	if err != nil || change == nil || !strings.Contains(change.Patch, "-print('reviewed')") || !strings.Contains(change.Patch, "+print('edited later')") {
		t.Fatalf("change after the commit = %+v, %v", change, err)
	}
}

func TestCommitPreconditions(t *testing.T) {
	f := newFixture(t)
	path, _ := f.bareSource("lab.git", repoFiles)
	f.importPlant("plant", path)
	f.workBranch("plant", "feature")
	ctx := context.Background()
	// A branch that moved since the review is refused, and stays where it is.
	writeFile(t, f.src("plant", "files/run.py"), "print('v2')\n")
	prep, err := f.prepare("plant")
	if err != nil {
		t.Fatal(err)
	}
	store := f.openStore("plant")
	head := f.branches("plant")["feature"]
	tree, err := store.TreeOf(head)
	if err != nil {
		t.Fatal(err)
	}
	other, err := store.WriteCommit(tree, []string{head}, domainvcs.Signature{Name: "x", Email: "x@example.org", When: f.clock}, "elsewhere")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateBranch("feature", head, other); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Commit(ctx, "plant", prep.ID, "msg"); !errors.Is(err, ErrHeadChanged) {
		t.Fatalf("commit on the moved head = %v, want ErrHeadChanged", err)
	}
	if got := f.branches("plant")["feature"]; got != other {
		t.Fatal("a refused commit moved the branch")
	}
	// A preparation of another scenario, and an expired one.
	f.importPlant("plant2", path)
	writeFile(t, f.src("plant2", "files/run.py"), "print('v2')\n")
	prep, err = f.prepare("plant2")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Commit(ctx, "plant", prep.ID, "msg"); !errors.Is(err, ErrPreparationExpired) {
		t.Fatalf("preparation of another scenario = %v", err)
	}
	f.clock = f.clock.Add(2 * time.Hour)
	if _, err := f.svc.Commit(ctx, "plant2", prep.ID, "msg"); !errors.Is(err, ErrPreparationExpired) {
		t.Fatalf("expired preparation = %v", err)
	}
	// A binding change between preparation and commit is refused.
	if prep, err = f.prepare("plant2"); err != nil {
		t.Fatal(err)
	}
	st := f.status("plant2")
	if _, err := f.svc.CreateBranch(ctx, "plant2", st.Binding.State, "side"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Commit(ctx, "plant2", prep.ID, "msg"); !errors.Is(err, ErrBindingChanged) {
		t.Fatalf("commit after a new branch = %v, want ErrBindingChanged", err)
	}
	// A stale binding token is refused by the preparation too.
	if _, err := f.svc.PrepareCommit(ctx, "plant2", f.status("plant2").Revision, st.Binding.State, false); !errors.Is(err, ErrBindingChanged) {
		t.Fatalf("prepare with an old binding = %v", err)
	}
	if _, err := f.svc.PrepareCommit(ctx, "plant2", "", st.Binding.State, false); !errors.Is(err, sources.ErrRevisionRequired) {
		t.Fatalf("prepare without a revision = %v", err)
	}
	if _, err := f.svc.PrepareCommit(ctx, "plant2", "stale", st.Binding.State, false); !errors.Is(err, sources.ErrStaleRevision) {
		t.Fatalf("prepare at a stale revision = %v", err)
	}
	long := strings.Repeat("m", f.cfg.VCS.CommitMessageMaxBytes+1)
	if _, err := f.svc.Commit(ctx, "plant2", prep.ID, long); !errors.Is(err, ErrLimitExceeded) {
		t.Fatalf("commit with a long message = %v", err)
	}
}

// TestAReviewLeavesOutOnlyThePatchesThatDoNotFit checks a file over the limits
// says so and hides no other one, and that the commit goes through.
func TestAReviewLeavesOutOnlyThePatchesThatDoNotFit(t *testing.T) {
	f := newFixture(t)
	path, _ := f.bareSource("lab.git", repoFiles)
	f.importPlant("plant", path)
	f.cfg.VCS.DiffTimeout = time.Minute
	f.cfg.VCS.DiffMaxBytes = 400
	f.cfg.VCS.DiffMaxFileBytes = 1000
	writeFile(t, f.src("plant", "files/a-long.txt"), strings.Repeat("a line of text\n", 60))
	writeFile(t, f.src("plant", "files/b-huge.txt"), strings.Repeat("a line of text\n", 100))
	writeFile(t, f.src("plant", "files/data.bin"), "\x00\x09")
	writeFile(t, f.src("plant", "files/run.py"), "print('v2')\n")
	prep, err := f.prepare("plant")
	if err != nil {
		t.Fatal(err)
	}
	reasons := map[string]string{}
	for _, c := range prep.Changes {
		reasons[c.Path] = c.NoPatch
	}
	want := map[string]string{"files/a-long.txt": domainvcs.PatchTooLarge, "files/b-huge.txt": domainvcs.PatchTooLarge, "files/data.bin": domainvcs.PatchBinary, "files/run.py": ""}
	if !maps.Equal(reasons, want) {
		t.Fatalf("reasons = %v, want %v", reasons, want)
	}
	if _, err := f.svc.Commit(t.Context(), "plant", prep.ID, "msg"); err != nil {
		t.Fatalf("Commit = %v", err)
	}
}

func TestDraftNotDeployReadyIsCommittable(t *testing.T) {
	f := newFixture(t)
	path, _ := f.bareSource("lab.git", repoFiles)
	f.importPlant("plant", path)
	f.workBranch("plant", "feature")
	// A plant with no sensors or actuators fails deploy readiness but is a
	// valid draft.
	f.src("plant", "nodes")
	writeFile(t, f.src("plant", "scenario.yaml"), "id: plant\nnodes:\n  - name: tank\n    runtime: plant\n    plant: {script: files/run.py, step: 10ms}\n")
	prep, err := f.prepare("plant")
	if err != nil {
		t.Fatalf("prepare a draft: %v", err)
	}
	if _, err := f.svc.Commit(context.Background(), "plant", prep.ID, "draft"); err != nil {
		t.Fatalf("commit a draft: %v", err)
	}
}

func TestCommitOutcomeSurvivesFailuresAfterTheBranchMoved(t *testing.T) {
	f := newFixture(t)
	path, _ := f.bareSource("lab.git", repoFiles)
	f.importPlant("plant", path)
	f.workBranch("plant", "feature")
	head := f.commitNote()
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
	res, err := f.svc.Commit(ctx, "plant", prep.ID, "edit")
	if err != nil || len(res.Parents) != 1 || res.Parents[0] != head {
		t.Fatalf("Commit = %+v, %v", res, err)
	}
	again, err := f.svc.Commit(ctx, "plant", prep.ID, "edit")
	if err != nil || again.Hash != res.Hash {
		t.Fatalf("retry = %+v, %v", again, err)
	}
	st := f.status("plant")
	if st.Current.Hash != res.Hash || len(st.Changes) != 1 || st.Changes[0].Path != "files/run.py" {
		t.Fatalf("status = %+v", st)
	}
	if log := st.History; len(log) != 3 {
		t.Fatalf("history has %d commits, want 3", len(log))
	}
}

func TestCommitRetryRecognizesOnlyItsOwnCommit(t *testing.T) {
	f := newFixture(t)
	path, _ := f.bareSource("lab.git", repoFiles)
	f.importPlant("plant", path)
	f.workBranch("plant", "feature")
	f.commitNote()
	ctx := context.Background()

	// An attempt whose branch update moved the branch but reported an error.
	// The retry finds a head it did not prepare for and is a conflict: the
	// commit is in the history once, for the client to see.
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
	if _, err := f.svc.Commit(ctx, "plant", prep.ID, "v3"); !errors.Is(err, unknown) {
		t.Fatalf("commit with an uncertain outcome = %v", err)
	}
	if _, err := f.svc.Commit(ctx, "plant", prep.ID, "v3"); !errors.Is(err, ErrHeadChanged) {
		t.Fatalf("retry after an uncertain outcome = %v, want ErrHeadChanged", err)
	}
	st := f.status("plant")
	if log := st.History; len(st.Changes) != 0 || len(log) != 3 || log[0].Message != "v3\n" {
		t.Fatalf("after the retry: changes %+v, history %+v", st.Changes, log)
	}
	c1 := st.Current.Hash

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
	if _, err := f.svc.Commit(ctx, "plant", prep.ID, "v4"); !errors.Is(err, unknown) {
		t.Fatalf("commit failing before the update = %v", err)
	}
	if st := f.status("plant"); st.Current.Hash != c1 {
		t.Fatal("a failed update moved the branch")
	}
	res, err := f.svc.Commit(ctx, "plant", prep.ID, "v4")
	if err != nil || res.Parents[0] != c1 || res.Message != "v4\n" {
		t.Fatalf("retry after a failed update = %+v, %v", res, err)
	}
	if log := f.status("plant").History; len(log) != 4 || log[0].Hash != res.Hash {
		t.Fatalf("history after the republished attempt = %d commits (want 4)", len(log))
	}
}

// patchOf is the patch of path in prep.
func patchOf(prep Preparation, path string) string {
	for _, c := range prep.Changes {
		if c.Path == path {
			return c.Patch
		}
	}
	return ""
}

// TestCommitRecordsNoClearSecretUnlessAsked checks a commit records the
// placeholder for a secret its working copy holds in clear, and the value
// only when the preparation asks for it; both commits go through.
func TestCommitRecordsNoClearSecretUnlessAsked(t *testing.T) {
	f := newFixture(t)
	files := maps.Clone(repoFiles)
	files["scenarios/plant/src/scenario.yaml"] = "id: plant\nnodes:\n  - {name: a, image: box:1, env: [\"TOKEN=t0k\"]}\n"
	path, _ := f.bareSource("lab.git", files)
	f.importPlant("plant", path)
	f.workBranch("plant", "feature")
	ctx := context.Background()

	sealed, err := f.prepare("plant")
	if err != nil {
		t.Fatalf("PrepareCommit: %v", err)
	}
	if patch := patchOf(sealed, "scenario.yaml"); !addsLine(patch, "TOKEN="+schema.RedactedSecret) || addsLine(patch, "t0k") {
		t.Fatalf("patch without secrets = %q, want the placeholder added and no value", patch)
	}
	if _, err := f.svc.Commit(ctx, "plant", sealed.ID, "Seal"); err != nil {
		t.Fatalf("Commit: %v", err)
	}

	writeFile(t, f.src("plant", "files/run.py"), "print('v2')\n")
	st := f.status("plant")
	withSecrets, err := f.svc.PrepareCommit(ctx, "plant", st.Revision, st.Binding.State, true)
	if err != nil {
		t.Fatalf("PrepareCommit with secrets: %v", err)
	}
	if patch := patchOf(withSecrets, "scenario.yaml"); !addsLine(patch, "TOKEN=t0k") {
		t.Fatalf("patch with secrets = %q, want the value added", patch)
	}
	if _, err := f.svc.Commit(ctx, "plant", withSecrets.ID, "With secrets"); err != nil {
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
