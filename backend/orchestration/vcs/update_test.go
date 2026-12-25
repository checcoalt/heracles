package vcs

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"heracles/backend/orchestration/sources"
)

// update fast-forwards id's selected branch to source at the state shown now.
func (r *remoteFixture) update(id, source string) (UpdateResult, error) {
	r.t.Helper()
	st := r.status(id)
	return r.svc.UpdateBranch(context.Background(), id, st.Revision, st.Binding.State, source)
}

// plantV2 is a second version of the plant's sources.
var plantV2 = map[string]string{"scenario.yaml": "id: plant\nnodes: []\n", "files/run.py": "print('v2')\n"}

func TestUpdateFromTheBaseBranch(t *testing.T) {
	t.Run("the base branch itself, then again", func(t *testing.T) {
		r := newRemoteFixture(t)
		r.seed()
		r.importPlant("alpha")
		next := r.advance("trunk", "scenarios/plant/src", plantV2)
		before := r.fetch("alpha")
		if *before.Remote.Base != (Comparison{RemoteOnly: 1}) {
			t.Fatalf("comparison before the update = %+v", before.Remote.Base)
		}
		res, err := r.update("alpha", "trunk")
		if err != nil || !res.SourcesReplaced || res.Revision == before.Revision {
			t.Fatalf("UpdateBranch = %+v, %v", res, err)
		}
		if data, _ := os.ReadFile(r.src("alpha", "files/run.py")); string(data) != "print('v2')\n" {
			t.Fatalf("sources after the update = %q", data)
		}
		after := r.status("alpha")
		if after.Current.Hash != next || len(after.Changes) != 0 || *after.Remote.Base != (Comparison{}) || after.Binding.State == before.Binding.State {
			t.Fatalf("status after the update = %+v", after)
		}
		if again, err := r.update("alpha", "trunk"); err != nil || again.SourcesReplaced || again.Revision != after.Revision {
			t.Fatalf("second UpdateBranch = %+v, %v", again, err)
		}
	})
	t.Run("a work branch moves alone", func(t *testing.T) {
		r := newRemoteFixture(t)
		seed := r.seed()
		r.importPlant("alpha")
		r.workBranch("alpha", "work")
		next := r.advance("trunk", "scenarios/other/src", map[string]string{"scenario.yaml": "id: other\nnodes: []\n# v2\n"})
		r.fetch("alpha")
		if res, err := r.update("alpha", "trunk"); err != nil || !res.SourcesReplaced {
			t.Fatalf("UpdateBranch = %+v, %v", res, err)
		}
		if b := r.branches("alpha"); b["work"] != next || b["trunk"] != seed {
			t.Fatalf("branches after the update = %v", b)
		}
	})
	t.Run("commits the base lacks are never rewound", func(t *testing.T) {
		r, local := pushFixture(t)
		if res, err := r.update("alpha", "trunk"); err != nil || res.SourcesReplaced || r.status("alpha").Current.Hash != local {
			t.Fatalf("UpdateBranch(ahead) = %+v, %v", res, err)
		}
	})
}

func TestUpdateFromTheBranchsCopyOnGitHub(t *testing.T) {
	r, local := pushFixture(t)
	if _, err := r.update("alpha", "work"); !errors.Is(err, ErrRemoteNotFetched) {
		t.Fatalf("update from a branch GitHub does not have = %v", err)
	}
	r.push(local)
	theirs := r.advance("work", "scenarios/plant/src", plantV2)
	r.fetch("alpha")
	if res, err := r.update("alpha", "work"); err != nil || !res.SourcesReplaced {
		t.Fatalf("UpdateBranch(behind) = %+v, %v", res, err)
	}
	if st := r.status("alpha"); st.Current.Hash != theirs || len(st.Changes) != 0 {
		t.Fatalf("work branch after the update = %s with %d changes", st.Current.Hash, len(st.Changes))
	}
	if data, _ := os.ReadFile(r.src("alpha", "files/run.py")); string(data) != "print('v2')\n" {
		t.Fatalf("sources after the update = %q", data)
	}
	// Diverged: refused as that also with changes to commit, which would not
	// help, and nothing moves.
	mine := r.commitEdit("alpha", "print('mine again')\n")
	r.advance("work", "docs", map[string]string{"n.md": "x\n"})
	r.fetch("alpha")
	writeFile(t, r.src("alpha", "files/run.py"), "draft\n")
	if _, err := r.update("alpha", "work"); !errors.Is(err, ErrDiverged) || !strings.Contains(err.Error(), "1 commits only here, 1 only on GitHub") {
		t.Fatalf("UpdateBranch(diverged) = %v", err)
	}
	if r.status("alpha").Current.Hash != mine {
		t.Fatal("a refused update moved the work branch")
	}
}

func TestTwoInstancesUpdateIndependently(t *testing.T) {
	r := newRemoteFixture(t)
	seed := r.seed()
	r.importPlant("one")
	r.importPlant("two")
	r.advance("trunk", "scenarios/plant/src", plantV2)
	r.fetch("one")
	if _, err := r.update("one", "trunk"); err != nil {
		t.Fatal(err)
	}
	if two := r.status("two"); two.Current.Hash != seed || *two.Remote.Base != (Comparison{}) {
		t.Fatalf("the other instance moved: %+v", two)
	}
}

func TestUpdatePreconditions(t *testing.T) {
	ctx := context.Background()
	r := newRemoteFixture(t)
	r.seed()
	r.importPlant("alpha")
	r.advance("trunk", "scenarios/plant/src", plantV2)
	st := r.fetch("alpha")
	before := dirDigest(t, filepath.Join(r.root, "alpha"))
	for _, c := range []struct {
		name, revision, binding, source string
		want                            error
	}{
		{"stale revision", "stale", st.Binding.State, "trunk", sources.ErrStaleRevision},
		{"binding changed", st.Revision, "old", "trunk", ErrBindingChanged},
		{"no source", st.Revision, st.Binding.State, "", ErrInvalidBranchName},
		{"a source never seen", st.Revision, st.Binding.State, "nope", ErrRemoteNotFetched},
	} {
		if _, err := r.svc.UpdateBranch(ctx, "alpha", c.revision, c.binding, c.source); !errors.Is(err, c.want) {
			t.Fatalf("%s: %v, want %v", c.name, err, c.want)
		}
	}
	r.running.running["alpha"] = true
	if _, err := r.update("alpha", "trunk"); !errors.Is(err, ErrDeployActive) {
		t.Fatalf("deployed = %v", err)
	}
	r.running.running["alpha"] = false
	if dirDigest(t, filepath.Join(r.root, "alpha")) != before {
		t.Fatal("a refused update changed the scenario")
	}
	// Dirty sources: refused, the edit kept.
	writeFile(t, r.src("alpha", "files/run.py"), "unsaved in git\n")
	if _, err := r.update("alpha", "trunk"); !errors.Is(err, ErrDirtySources) {
		t.Fatalf("dirty = %v", err)
	}
	if data, _ := os.ReadFile(r.src("alpha", "files/run.py")); string(data) != "unsaved in git\n" {
		t.Fatal("the uncommitted edit was lost")
	}
}

func TestUpdateToAScenarioThatDoesNotLoadChangesNothing(t *testing.T) {
	r := newRemoteFixture(t)
	r.seed()
	r.importPlant("alpha")
	r.advance("trunk", "scenarios/plant/src", map[string]string{"scenario.yaml": "id: plant\nnodes: [\n"})
	st := r.fetch("alpha")
	before := dirDigest(t, filepath.Join(r.root, "alpha", "src"))
	if _, err := r.update("alpha", "trunk"); err == nil || !strings.Contains(err.Error(), "does not load") {
		t.Fatalf("UpdateBranch = %v, want a load failure", err)
	}
	after := r.status("alpha")
	if after.Revision != st.Revision || after.Current.Hash != st.Current.Hash || dirDigest(t, filepath.Join(r.root, "alpha", "src")) != before {
		t.Fatal("an update to a scenario that does not load changed the scenario")
	}
}
