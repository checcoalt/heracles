package vcs

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"heracles/backend/adapters/gitstore"
	"heracles/backend/domain/scenario/storage"
)

// TestCreateBranchRefusesANameThatClashesWithAFolder checks a branch cannot
// be named under another one or above it, which Git's storage cannot hold,
// from either origin, and that the refusal leaves the scenario usable.
func TestCreateBranchRefusesANameThatClashesWithAFolder(t *testing.T) {
	for existing, clash := range map[string]string{"feature": "feature/x", "team/valve": "team"} {
		t.Run(clash, func(t *testing.T) {
			f := newFixture(t)
			path, _ := f.bareSource("lab.git", repoFiles)
			f.importPlant("plant", path)
			ctx := t.Context()
			f.workBranch("plant", existing)
			// Away from the base, so that a branch from it replaces the sources.
			writeFile(t, f.src("plant", "files/run.py"), "print('mine')\n")
			prep, err := f.prepare("plant")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.svc.Commit(ctx, "plant", prep.ID, "work", author); err != nil {
				t.Fatal(err)
			}
			for _, from := range []BranchOrigin{FromCurrent, FromBase} {
				st := f.status("plant")
				_, err := f.svc.CreateBranch(ctx, "plant", st.Revision, st.Binding.State, clash, from)
				if !errors.Is(err, ErrBranchExists) || !strings.Contains(err.Error(), existing) {
					t.Fatalf("origin %v: %v, want ErrBranchExists naming %q", from, err, existing)
				}
				if after := f.status("plant"); after.Revision != st.Revision || after.Binding.WorkBranch != existing {
					t.Fatalf("origin %v: the refusal changed the scenario: %+v", from, after)
				}
			}
		})
	}
}

func TestCreateBranchFromBaseAndSwitch(t *testing.T) {
	f := newFixture(t)
	path, head := f.bareSource("lab.git", repoFiles)
	f.importPlant("plant", path)
	ctx := context.Background()
	st := f.workBranch("plant", "feature")
	if st.Binding.WorkBranch != "feature" || st.Current.Hash != head {
		t.Fatalf("after creating from current = %+v", st)
	}
	// Names are validated as references, existing names refused, old
	// binding tokens refused.
	for _, name := range []string{"bad name", "a..b", ".hidden"} {
		if _, err := f.svc.CreateBranch(ctx, "plant", st.Revision, st.Binding.State, name, FromCurrent); !errors.Is(err, ErrInvalidBranchName) {
			t.Fatalf("%q = %v", name, err)
		}
	}
	if _, err := f.svc.CreateBranch(ctx, "plant", st.Revision, st.Binding.State, "feature", FromCurrent); !errors.Is(err, ErrBranchExists) {
		t.Fatalf("existing branch = %v", err)
	}
	if _, err := f.svc.CreateBranch(ctx, "plant", st.Revision, "stale-token", "x", FromCurrent); !errors.Is(err, ErrBindingChanged) {
		t.Fatalf("stale binding = %v", err)
	}
	if _, err := f.svc.CreateBranch(ctx, "plant", st.Revision, st.Binding.State, "x", BranchOrigin(0)); err == nil {
		t.Fatal("missing origin accepted")
	}

	// Commit on feature so it diverges from base.
	writeFile(t, f.src("plant", "files/run.py"), "print('feature')\n")
	prep, err := f.prepare("plant")
	if err != nil {
		t.Fatal(err)
	}
	committed, err := f.svc.Commit(ctx, "plant", prep.ID, "feature work", author)
	if err != nil {
		t.Fatal(err)
	}
	// From the current head, local edits are kept.
	writeFile(t, f.src("plant", "files/run.py"), "print('dirty')\n")
	st = f.status("plant")
	res, err := f.svc.CreateBranch(ctx, "plant", st.Revision, st.Binding.State, "from-head", FromCurrent)
	if err != nil || res.SourcesReplaced || res.Binding.WorkBranch != "from-head" {
		t.Fatalf("create from head = %+v, %v", res, err)
	}
	if data, _ := os.ReadFile(f.src("plant", "files/run.py")); string(data) != "print('dirty')\n" {
		t.Fatal("creating from the current head touched the sources")
	}
	// From the base with dirty sources: refused; nothing changes.
	st = f.status("plant")
	if _, err := f.svc.CreateBranch(ctx, "plant", st.Revision, st.Binding.State, "from-base", FromBase); !errors.Is(err, ErrDirtySources) {
		t.Fatalf("create from base with dirty sources = %v", err)
	}
	if list, _ := f.svc.ListBranches(ctx, "plant"); len(list.Branches) != 3 {
		t.Fatalf("a refused creation left a branch: %+v", list)
	}
	// Clean the sources (back to the branch's content), then it works and
	// replaces src/ with the base tree.
	writeFile(t, f.src("plant", "files/run.py"), "print('feature')\n")
	st = f.status("plant")
	if len(st.Changes) != 0 {
		t.Fatalf("expected clean sources, got %+v", st.Changes)
	}
	f.running.running["plant"] = true
	if _, err := f.svc.CreateBranch(ctx, "plant", st.Revision, st.Binding.State, "from-base", FromBase); !errors.Is(err, ErrDeployActive) {
		t.Fatalf("replacement while deployed = %v", err)
	}
	f.running.running["plant"] = false
	res, err = f.svc.CreateBranch(ctx, "plant", st.Revision, st.Binding.State, "from-base", FromBase)
	if err != nil || !res.SourcesReplaced || res.Binding.WorkBranch != "from-base" || res.Revision == st.Revision {
		t.Fatalf("create from base = %+v, %v", res, err)
	}
	if data, _ := os.ReadFile(f.src("plant", "files/run.py")); string(data) != "print('v1')\n" {
		t.Fatalf("sources not replaced by the base tree: %q", data)
	}
	if _, err := os.Stat(f.src("plant", "nodes/box.yaml")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("the base tree has no local type copy, yet one survived")
	}
	after := f.status("plant")
	if after.Current.Hash != head || len(after.Changes) != 0 || after.Revision != res.Revision {
		t.Fatalf("status after replacement = %+v", after)
	}

	// Switch back to feature, then to base, then to a branch with the same
	// tree: every switch writes a new binding state.
	res, err = f.svc.SwitchBranch(ctx, "plant", after.Revision, after.Binding.State, "feature")
	if err != nil || res.Binding.WorkBranch != "feature" {
		t.Fatalf("switch to feature = %+v, %v", res, err)
	}
	if data, _ := os.ReadFile(f.src("plant", "files/run.py")); string(data) != "print('feature')\n" {
		t.Fatalf("switch did not install the branch tree: %q", data)
	}
	if st := f.status("plant"); st.Current.Hash != committed.Commit.Hash {
		t.Fatalf("status after switch = %+v", st)
	}
	prev := res.Binding.State
	res, err = f.svc.SwitchBranch(ctx, "plant", res.Revision, prev, "main")
	if err != nil || res.Binding.WorkBranch != "" || res.Binding.State == prev {
		t.Fatalf("switch to base = %+v, %v", res, err)
	}
	prev = res.Binding.State
	res, err = f.svc.SwitchBranch(ctx, "plant", res.Revision, prev, "from-base")
	if err != nil || res.Binding.WorkBranch != "from-base" || res.Binding.State == prev {
		t.Fatalf("switch between identical trees = %+v, %v (the binding state must change)", res, err)
	}
	// The old token is refused afterwards, so is an unknown branch, and a
	// branch without the scenario leaves src/ as it is.
	if _, err := f.svc.SwitchBranch(ctx, "plant", res.Revision, prev, "feature"); !errors.Is(err, ErrBindingChanged) {
		t.Fatalf("switch with an old token = %v", err)
	}
	if _, err := f.svc.SwitchBranch(ctx, "plant", res.Revision, res.Binding.State, "ghost"); !errors.Is(err, ErrBranchNotFound) {
		t.Fatalf("switch to a missing branch = %v", err)
	}
	store, err := gitstore.Open(t.Context(), filepath.Join(f.root, "plant", ".heracles", "git", "repository.git"))
	if err != nil {
		t.Fatal(err)
	}
	empty := commitTo(t, store, head, "scenarios/plant", nil, "remove the scenario")
	if err := store.CreateBranch("noscenario", empty); err != nil {
		t.Fatal(err)
	}
	_ = store.Close()
	before := dirDigest(t, f.src("plant", ""))
	if _, err := f.svc.SwitchBranch(ctx, "plant", res.Revision, res.Binding.State, "noscenario"); !errors.Is(err, ErrScenarioNotInTarget) {
		t.Fatalf("switch to a branch without the scenario = %v", err)
	}
	if dirDigest(t, f.src("plant", "")) != before {
		t.Fatal("a refused switch changed src/")
	}
	if st := f.status("plant"); st.Binding.WorkBranch != "from-base" {
		t.Fatalf("a refused switch changed the binding: %+v", st.Binding)
	}
	// A branch with the scenario at the path but with dirty local sources.
	writeFile(t, f.src("plant", "files/run.py"), "print('dirty again')\n")
	st = f.status("plant")
	if _, err := f.svc.SwitchBranch(ctx, "plant", st.Revision, st.Binding.State, "feature"); !errors.Is(err, ErrDirtySources) {
		t.Fatalf("switch with dirty sources = %v", err)
	}
	// History of a named branch and an invalid one.
	if log, err := f.svc.History(ctx, "plant", "feature", 1); err != nil || len(log) != 1 {
		t.Fatalf("history(feature, 1) = %+v, %v", log, err)
	}
	if _, err := f.svc.History(ctx, "plant", "bad name", 1); !errors.Is(err, ErrInvalidBranchName) {
		t.Fatalf("history of an invalid branch = %v", err)
	}
}

func TestSwitchResolvesTheTargetUnderTheScenarioLock(t *testing.T) {
	f := newFixture(t)
	path, _ := f.bareSource("lab.git", repoFiles)
	f.importPlant("plant", path)
	st := f.workBranch("plant", "feature")
	hooks := f.hook()
	// Every resolution of the target branch must happen while the scenario
	// lock is held: a coordinated read attempted from inside it has to wait
	// until it runs out of time.
	resolved := 0
	hooks.onBranch = func(name string) {
		if name != "main" {
			return
		}
		resolved++
		probe, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()
		if _, err := f.coord.Read(probe, "plant", func() error { return nil }); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("the target branch was resolved outside the scenario lock (probe read = %v)", err)
		}
	}
	res, err := f.svc.SwitchBranch(context.Background(), "plant", st.Revision, st.Binding.State, "main")
	if err != nil || res.Binding.WorkBranch != "" || !res.SourcesReplaced {
		t.Fatalf("SwitchBranch = %+v, %v", res, err)
	}
	if resolved == 0 {
		t.Fatal("the target branch was never resolved")
	}
}

func TestFailedSwitchIsRecoveredBeforeAnyAccess(t *testing.T) {
	f := newFixture(t)
	path, head := f.bareSource("lab.git", repoFiles)
	f.importPlant("plant", path)
	f.workBranch("plant", "feature")
	f.commitTypes("plant")
	ctx := context.Background()
	st := f.status("plant")
	// An export in progress reads its snapshot outside the lock; neither
	// the failed switch nor the recovery it triggers may remove it.
	var kept *storage.Snapshot
	if _, err := f.coord.Snapshot(ctx, "plant", func(s *storage.Snapshot) error {
		kept = s
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = kept.Remove(t.Context()) }()
	hooks := f.hook()
	bindingPath := filepath.Join(f.root, "plant", ".heracles", "git", "binding.json")
	// The binding becomes unwritable after the switch read it and before
	// it publishes: the sources are swapped, the binding write fails.
	hooks.onOpenBlob = func() {
		hooks.onOpenBlob = nil
		if err := os.Remove(bindingPath); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(bindingPath, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	_, err := f.svc.SwitchBranch(ctx, "plant", st.Revision, st.Binding.State, "main")
	if !errors.Is(err, ErrRecoveryNeeded) {
		t.Fatalf("SwitchBranch with an unwritable binding = %v, want ErrRecoveryNeeded", err)
	}
	// Until recovery completes, the scenario is refused rather than served
	// with the new sources under the old binding.
	if _, err := f.svc.Status(ctx, "plant"); err == nil {
		t.Fatal("status served a scenario whose replacement is half-applied")
	}
	if _, err := f.svc.ListBranches(ctx, "plant"); err == nil {
		t.Fatal("branches served a scenario whose replacement is half-applied")
	}
	if left := f.transactions("plant"); len(left) != 1 {
		t.Fatalf("transactions while blocked = %v, want the pending replacement", left)
	}
	// The obstacle gone, the next access completes the replacement first.
	if err := os.Remove(bindingPath); err != nil {
		t.Fatal(err)
	}
	after := f.status("plant")
	if after.Binding.WorkBranch != "" || after.Binding.State == st.Binding.State || after.Current.Hash != head || len(after.Changes) != 0 {
		t.Fatalf("status after recovery = %+v", after)
	}
	if data, _ := os.ReadFile(f.src("plant", "files/run.py")); string(data) != "print('v1')\n" {
		t.Fatalf("sources after recovery = %q", data)
	}
	if left := f.transactions("plant"); len(left) != 0 {
		t.Fatalf("recovered replacement left transactions: %v", left)
	}
	if data, err := os.ReadFile(filepath.Join(kept.SrcDir(), "files", "run.py")); err != nil || string(data) != "print('v1')\n" {
		t.Fatalf("the export's snapshot was touched by the recovery: %q, %v", data, err)
	}
}
