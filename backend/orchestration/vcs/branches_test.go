package vcs

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"heracles/backend/adapters/gitstore"
	"heracles/backend/domain/scenario/storage"
)

// TestCreateBranchRefusesANameThatClashesWithAFolder checks a branch cannot
// be named under another one or above it, which Git's storage cannot hold, and
// that the refusal leaves the scenario usable.
func TestCreateBranchRefusesANameThatClashesWithAFolder(t *testing.T) {
	for existing, clash := range map[string]string{"feature": "feature/x", "team/valve": "team"} {
		t.Run(clash, func(t *testing.T) {
			f := newFixture(t)
			path, _ := f.bareSource("lab.git", repoFiles)
			f.importPlant("plant", path)
			st := f.workBranch("plant", existing)
			_, err := f.svc.CreateBranch(t.Context(), "plant", st.Binding.State, clash)
			if !errors.Is(err, ErrBranchExists) || !strings.Contains(err.Error(), existing) {
				t.Fatalf("CreateBranch = %v, want ErrBranchExists naming %q", err, existing)
			}
			if after := f.status("plant"); after.Revision != st.Revision || after.Binding != st.Binding {
				t.Fatalf("the refusal changed the scenario: %+v", after)
			}
		})
	}
}

func TestCreateBranchAndSwitch(t *testing.T) {
	f := newFixture(t)
	path, head := f.bareSource("lab.git", repoFiles)
	f.importPlant("plant", path)
	ctx := context.Background()
	f.workBranch("plant", "from-base")
	st := f.workBranch("plant", "feature")
	if st.Binding.WorkBranch != "feature" || st.Current.Hash != head {
		t.Fatalf("after creating from current = %+v", st)
	}
	// Names are validated as references, existing names refused, old
	// binding tokens refused.
	for _, name := range []string{"bad name", "a..b", ".hidden"} {
		if _, err := f.svc.CreateBranch(ctx, "plant", st.Binding.State, name); !errors.Is(err, ErrInvalidBranchName) {
			t.Fatalf("%q = %v", name, err)
		}
	}
	if _, err := f.svc.CreateBranch(ctx, "plant", st.Binding.State, "feature"); !errors.Is(err, ErrBranchExists) {
		t.Fatalf("existing branch = %v", err)
	}
	for _, token := range []string{"stale-token", ""} {
		if _, err := f.svc.CreateBranch(ctx, "plant", token, "x"); !errors.Is(err, ErrBindingChanged) {
			t.Fatalf("binding %q = %v", token, err)
		}
	}

	// Commit on feature so it diverges from base.
	writeFile(t, f.src("plant", "files/run.py"), "print('feature')\n")
	committed := f.commitAll(false)
	// Local edits are kept, also while the scenario is deployed.
	writeFile(t, f.src("plant", "files/run.py"), "print('dirty')\n")
	f.running.running["plant"] = true
	binding, err := f.svc.CreateBranch(ctx, "plant", f.status("plant").Binding.State, "from-head")
	f.running.running["plant"] = false
	if err != nil || binding.WorkBranch != "from-head" || binding != f.status("plant").Binding {
		t.Fatalf("create from head = %+v, %v", binding, err)
	}
	if data, _ := os.ReadFile(f.src("plant", "files/run.py")); string(data) != "print('dirty')\n" {
		t.Fatal("creating from the current head touched the sources")
	}
	// Clean the sources, back to the branch's content; a deployed scenario does
	// not switch.
	writeFile(t, f.src("plant", "files/run.py"), "print('feature')\n")
	after := f.status("plant")
	f.running.running["plant"] = true
	if _, err := f.svc.SwitchBranch(ctx, "plant", after.Revision, after.Binding.State, "from-base"); !errors.Is(err, ErrDeployActive) {
		t.Fatalf("switch while deployed = %v", err)
	}
	f.running.running["plant"] = false
	res, err := f.svc.SwitchBranch(ctx, "plant", after.Revision, after.Binding.State, "from-base")
	if err != nil || res.Binding.WorkBranch != "from-base" || res.Revision == after.Revision {
		t.Fatalf("switch to from-base = %+v, %v", res, err)
	}
	if data, _ := os.ReadFile(f.src("plant", "files/run.py")); string(data) != "print('v1')\n" {
		t.Fatalf("sources not replaced by the base tree: %q", data)
	}
	after = f.status("plant")
	if after.Current.Hash != head || len(after.Changes) != 0 || after.Revision != res.Revision {
		t.Fatalf("status after the switch = %+v", after)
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
	if st := f.status("plant"); st.Current.Hash != committed.Hash {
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
	if err != nil || res.Binding.WorkBranch != "" {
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
	f.commitNote()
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
