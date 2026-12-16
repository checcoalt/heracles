package vcs

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"heracles/backend/adapters/gitstore/gitstoretest"
	"heracles/backend/orchestration/sources"
)

func TestUpdateFromBaseRelations(t *testing.T) {
	ctx := context.Background()
	t.Run("fast-forward, then the same commit", func(t *testing.T) {
		r := newRemoteFixture(t)
		r.seed()
		r.importPlant("alpha")
		next := r.advance("owner", "trunk", "scenarios/plant/src", map[string]string{"scenario.yaml": "id: plant\nnodes: []\n", "files/run.py": "print('v2')\n"})
		st := r.fetch("alpha")
		if st.Remote.Base.Kind != RelationBehind {
			t.Fatalf("relation before the update = %+v", st.Remote.Base)
		}
		res, err := r.svc.UpdateFromBase(ctx, "alpha", UpdateRequest{ExpectedRevision: st.Revision, ExpectedBinding: st.Binding.State, ExpectedHead: st.Current.Hash, ExpectedTarget: st.Remote.BaseHead})
		if err != nil || res.Outcome != UpdateFastForwarded || !res.SourcesReplaced || res.Revision == st.Revision {
			t.Fatalf("UpdateFromBase = %+v, %v", res, err)
		}
		if data, _ := os.ReadFile(r.src("alpha", "files/run.py")); string(data) != "print('v2')\n" {
			t.Fatalf("sources after the update = %q", data)
		}
		after := r.status("alpha")
		if after.Current.Hash != next || after.Base.Hash != next || len(after.Changes) != 0 || after.Remote.Base.Kind != RelationSame {
			t.Fatalf("status after the update = %+v", after)
		}
		again, err := r.svc.UpdateFromBase(ctx, "alpha", UpdateRequest{ExpectedRevision: after.Revision, ExpectedBinding: after.Binding.State, ExpectedHead: next, ExpectedTarget: next})
		if err != nil || again.Outcome != UpdateUnchanged || again.SourcesReplaced || again.Revision != after.Revision {
			t.Fatalf("second UpdateFromBase = %+v, %v", again, err)
		}
	})
	t.Run("ahead: nothing rewound, the base advances", func(t *testing.T) {
		r := newRemoteFixture(t)
		r.seed()
		r.importPlant("alpha")
		r.workBranch("alpha", "work")
		local := r.commitEdit("alpha", "print('mine')\n")
		st := r.fetch("alpha")
		res, err := r.svc.UpdateFromBase(ctx, "alpha", UpdateRequest{ExpectedRevision: st.Revision, ExpectedBinding: st.Binding.State, ExpectedHead: local, ExpectedTarget: st.Remote.BaseHead})
		if err != nil || res.Outcome != UpdateAlreadyAhead || res.SourcesReplaced || res.BaseAdvanced {
			t.Fatalf("UpdateFromBase(ahead) = %+v, %v", res, err)
		}
		if r.status("alpha").Current.Hash != local {
			t.Fatal("the work branch was rewound")
		}
	})
	t.Run("diverged", func(t *testing.T) {
		r := newRemoteFixture(t)
		seed := r.seed()
		r.importPlant("alpha")
		r.workBranch("alpha", "work")
		local := r.commitEdit("alpha", "print('mine')\n")
		r.advance("owner", "trunk", "scenarios/other/src", map[string]string{"scenario.yaml": "id: other\nnodes: []\n# theirs\n"})
		st := r.fetch("alpha")
		before := dirDigest(t, filepath.Join(r.root, "alpha"))
		_, err := r.svc.UpdateFromBase(ctx, "alpha", UpdateRequest{ExpectedRevision: st.Revision, ExpectedBinding: st.Binding.State, ExpectedHead: local, ExpectedTarget: st.Remote.BaseHead})
		var div *DivergedError
		if !errors.As(err, &div) || !errors.Is(err, ErrDiverged) || div.MergeBase != seed || div.LocalOnly != 1 || div.RemoteOnly != 1 {
			t.Fatalf("UpdateFromBase(diverged) = %v (%+v)", err, div)
		}
		if dirDigest(t, filepath.Join(r.root, "alpha")) != before {
			t.Fatal("a refused update changed the scenario")
		}
	})
	t.Run("work branch fast-forwards and the base follows", func(t *testing.T) {
		r := newRemoteFixture(t)
		r.seed()
		r.importPlant("alpha")
		r.workBranch("alpha", "work")
		next := r.advance("owner", "trunk", "scenarios/other/src", map[string]string{"scenario.yaml": "id: other\nnodes: []\n# v2\n"})
		st := r.fetch("alpha")
		res, err := r.svc.UpdateFromBase(ctx, "alpha", UpdateRequest{ExpectedRevision: st.Revision, ExpectedBinding: st.Binding.State, ExpectedHead: st.Current.Hash, ExpectedTarget: next})
		if err != nil || res.Outcome != UpdateFastForwarded || !res.BaseAdvanced {
			t.Fatalf("UpdateFromBase(work) = %+v, %v", res, err)
		}
		after := r.status("alpha")
		if after.Current.Hash != next || after.Base.Hash != next || after.Binding.WorkBranch != "work" {
			t.Fatalf("status after = %+v", after)
		}
	})
}

func TestTwoInstancesUpdateIndependently(t *testing.T) {
	r := newRemoteFixture(t)
	seed := r.seed()
	r.importPlant("one")
	r.importPlant("two")
	next := r.advance("owner", "trunk", "scenarios/plant/src", map[string]string{"scenario.yaml": "id: plant\nnodes: []\n", "files/run.py": "v2\n"})
	st := r.fetch("one")
	if _, err := r.svc.UpdateFromBase(context.Background(), "one", UpdateRequest{ExpectedRevision: st.Revision, ExpectedBinding: st.Binding.State, ExpectedHead: seed, ExpectedTarget: next}); err != nil {
		t.Fatal(err)
	}
	two := r.status("two")
	if two.Current.Hash != seed || two.Remote.BaseHead != seed {
		t.Fatalf("the other instance moved: %+v", two)
	}
}

func TestFastForwardPreconditions(t *testing.T) {
	r := newRemoteFixture(t)
	r.seed()
	r.importPlant("alpha")
	next := r.advance("owner", "trunk", "scenarios/plant/src", map[string]string{"scenario.yaml": "id: plant\nnodes: []\n", "files/run.py": "v2\n"})
	st := r.fetch("alpha")
	ok := UpdateRequest{ExpectedRevision: st.Revision, ExpectedBinding: st.Binding.State, ExpectedHead: st.Current.Hash, ExpectedTarget: next}
	ctx := context.Background()
	before := dirDigest(t, filepath.Join(r.root, "alpha"))
	edit := func(e func(*UpdateRequest)) UpdateRequest {
		req := ok
		e(&req)
		return req
	}
	cases := []struct {
		name string
		req  UpdateRequest
		want error
	}{
		{"stale revision", edit(func(q *UpdateRequest) { q.ExpectedRevision = "stale" }), sources.ErrStaleRevision},
		{"binding changed", edit(func(q *UpdateRequest) { q.ExpectedBinding = "old" }), ErrBindingChanged},
		{"head changed", edit(func(q *UpdateRequest) { q.ExpectedHead = next }), ErrHeadChanged},
		{"target changed", edit(func(q *UpdateRequest) { q.ExpectedTarget = st.Current.Hash }), ErrTargetChanged},
	}
	for _, c := range cases {
		if _, err := r.svc.UpdateFromBase(ctx, "alpha", c.req); !errors.Is(err, c.want) {
			t.Fatalf("%s: %v, want %v", c.name, err, c.want)
		}
	}
	// The base branch itself is selected: a pull would apply its publication
	// copy, which needs a publication repository first.
	if _, err := r.svc.Pull(ctx, "alpha", ok); !errors.Is(err, ErrPublicationRequired) {
		t.Fatalf("Pull without a publication repository = %v", err)
	}
	r.running.running["alpha"] = true
	if _, err := r.svc.UpdateFromBase(ctx, "alpha", ok); !errors.Is(err, ErrDeployActive) {
		t.Fatalf("deployed = %v", err)
	}
	r.running.running["alpha"] = false
	if dirDigest(t, filepath.Join(r.root, "alpha")) != before {
		t.Fatal("a refused update changed the scenario")
	}
	// Dirty sources: refused, the edit kept.
	writeFile(t, r.src("alpha", "files/run.py"), "unsaved in git\n")
	dirty := r.status("alpha")
	req := ok
	req.ExpectedRevision = dirty.Revision
	if _, err := r.svc.UpdateFromBase(ctx, "alpha", req); !errors.Is(err, ErrDirtySources) {
		t.Fatalf("dirty = %v", err)
	}
	if data, _ := os.ReadFile(r.src("alpha", "files/run.py")); string(data) != "unsaved in git\n" {
		t.Fatal("the uncommitted edit was lost")
	}
	// A scenario without a remote, and a remote never fetched.
	writeFile(t, r.src("local", "scenario.yaml"), "id: local\nnodes: []\n")
	if _, err := r.svc.FetchRemote(ctx, r.auth, "local"); !errors.Is(err, ErrNotLinked) {
		t.Fatalf("fetch of an unlinked scenario = %v", err)
	}
}

func TestFastForwardToAScenarioThatDoesNotLoadChangesNothing(t *testing.T) {
	r := newRemoteFixture(t)
	r.seed()
	r.importPlant("alpha")
	next := r.advance("owner", "trunk", "scenarios/plant/src", map[string]string{"scenario.yaml": "id: plant\nnodes: [\n"})
	st := r.fetch("alpha")
	before := dirDigest(t, filepath.Join(r.root, "alpha", "src"))
	_, err := r.svc.UpdateFromBase(context.Background(), "alpha", UpdateRequest{ExpectedRevision: st.Revision, ExpectedBinding: st.Binding.State, ExpectedHead: st.Current.Hash, ExpectedTarget: next})
	if err == nil || !strings.Contains(err.Error(), "does not load") {
		t.Fatalf("UpdateFromBase = %v, want a load failure", err)
	}
	after := r.status("alpha")
	if after.Revision != st.Revision || after.Current.Hash != st.Current.Hash || dirDigest(t, filepath.Join(r.root, "alpha", "src")) != before {
		t.Fatal("a fast-forward to a scenario that does not load changed the scenario")
	}
}

func TestPullFastForwardsTheWorkBranchFromThePublication(t *testing.T) {
	ctx := context.Background()
	r := newRemoteFixture(t)
	seed := r.seed()
	r.importPlant("alpha")
	r.workBranch("alpha", "work")
	st := r.status("alpha")
	pull := func(target string) (UpdateResult, error) {
		st := r.status("alpha")
		return r.svc.Pull(ctx, "alpha", UpdateRequest{ExpectedRevision: st.Revision, ExpectedBinding: st.Binding.State, ExpectedHead: st.Current.Hash, ExpectedTarget: target})
	}
	// Without a publication repository, and before the work branch was ever
	// fetched from it, there is nothing to pull.
	if _, err := r.svc.Pull(ctx, "alpha", UpdateRequest{ExpectedRevision: st.Revision, ExpectedBinding: st.Binding.State, ExpectedHead: st.Current.Hash, ExpectedTarget: seed}); !errors.Is(err, ErrPublicationRequired) {
		t.Fatalf("Pull without a publication = %v", err)
	}
	r.publishTo("alpha", "owner", "repo")
	if _, err := pull(seed); !errors.Is(err, ErrRemoteNotFetched) {
		t.Fatalf("Pull before the work branch was fetched = %v", err)
	}
	// The work branch is published, then someone else adds a commit to it.
	mine := r.commitEdit("alpha", "print('mine')\n")
	st = r.status("alpha")
	if _, err := r.svc.Push(ctx, r.auth, "alpha", PushRequest{ExpectedBinding: st.Binding.State, ExpectedLocalHead: mine}); err != nil {
		t.Fatalf("Push: %v", err)
	}
	theirs := r.advance("owner", "work", "scenarios/plant/src", map[string]string{"scenario.yaml": "id: plant\nnodes: []\n", "files/run.py": "print('theirs')\n"})
	if rs := r.fetch("alpha").Remote; rs.PublicationHead != theirs || rs.Publication.Kind != RelationBehind {
		t.Fatalf("publication after the fetch = %+v", rs)
	}
	trunk := func() string {
		branches, err := r.svc.ListBranches(ctx, "alpha")
		if err != nil {
			t.Fatal(err)
		}
		for _, b := range branches.Branches {
			if b.Name == "trunk" {
				return b.Hash
			}
		}
		return ""
	}
	before := trunk()
	res, err := pull(theirs)
	if err != nil || res.Outcome != UpdateFastForwarded || !res.SourcesReplaced {
		t.Fatalf("Pull(behind) = %+v, %v", res, err)
	}
	if got := r.status("alpha"); got.Current.Hash != theirs || len(got.Changes) != 0 {
		t.Fatalf("work branch after the pull = %s with %d changes", got.Current.Hash, len(got.Changes))
	}
	if data, _ := os.ReadFile(r.src("alpha", "files/run.py")); string(data) != "print('theirs')\n" {
		t.Fatalf("sources after the pull = %q", data)
	}
	if trunk() != before {
		t.Fatal("a pull moved the local base branch")
	}
	// Same commit: nothing to do.
	if res, err := pull(theirs); err != nil || res.Outcome != UpdateUnchanged || res.SourcesReplaced {
		t.Fatalf("Pull(same) = %+v, %v", res, err)
	}
	// Ahead: never rewound.
	ahead := r.commitEdit("alpha", "print('ahead')\n")
	r.fetch("alpha")
	if res, err := pull(theirs); err != nil || res.Outcome != UpdateAlreadyAhead || res.SourcesReplaced || r.status("alpha").Current.Hash != ahead {
		t.Fatalf("Pull(ahead) = %+v, %v", res, err)
	}
	// Diverged: blocked, with both heads.
	other := r.advance("owner", "work", "scenarios/plant/src", map[string]string{"scenario.yaml": "id: plant\nnodes: []\n", "files/run.py": "print('other')\n"})
	r.fetch("alpha")
	_, err = pull(other)
	var div *DivergedError
	if !errors.As(err, &div) || div.MergeBase != theirs {
		t.Fatalf("Pull(diverged) = %v", err)
	}
	if r.status("alpha").Current.Hash != ahead {
		t.Fatal("a refused pull moved the work branch")
	}
}

func TestUpdateFromBaseMovesTheLocalBaseOnlyForward(t *testing.T) {
	ctx := context.Background()
	update := func(r *remoteFixture) (UpdateResult, error) {
		st := r.fetch("alpha")
		return r.svc.UpdateFromBase(ctx, "alpha", UpdateRequest{ExpectedRevision: st.Revision, ExpectedBinding: st.Binding.State, ExpectedHead: st.Current.Hash, ExpectedTarget: st.Remote.BaseHead})
	}
	branchHead := func(r *remoteFixture, name string) string {
		branches, err := r.svc.ListBranches(ctx, "alpha")
		if err != nil {
			t.Fatal(err)
		}
		for _, b := range branches.Branches {
			if b.Name == name {
				return b.Hash
			}
		}
		return ""
	}
	moveRemoteTrunk := func(r *remoteFixture, from, to string) {
		st := r.srv.Repo("owner", "repo")
		defer func() { _ = st.Close() }()
		if err := st.UpdateBranch("trunk", from, to); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("the work landed upstream: only the base advances", func(t *testing.T) {
		r := newRemoteFixture(t)
		seed := r.seed()
		r.importPlant("alpha")
		r.publishTo("alpha", "owner", "repo")
		r.workBranch("alpha", "work")
		mine := r.commitEdit("alpha", "print('mine')\n")
		st := r.status("alpha")
		if _, err := r.svc.Push(ctx, r.auth, "alpha", PushRequest{ExpectedBinding: st.Binding.State, ExpectedLocalHead: mine}); err != nil {
			t.Fatalf("Push: %v", err)
		}
		// Upstream fast-forwards trunk to the published work.
		moveRemoteTrunk(r, seed, mine)
		res, err := update(r)
		if err != nil || res.Outcome != UpdateUnchanged || !res.BaseAdvanced || res.SourcesReplaced {
			t.Fatalf("UpdateFromBase = %+v, %v; want the base advanced alone", res, err)
		}
		if branchHead(r, "trunk") != mine || r.status("alpha").Current.Hash != mine {
			t.Fatal("the local base did not reach the landed work")
		}
		// Further local work stays ahead: nothing moves.
		ahead := r.commitEdit("alpha", "print('ahead')\n")
		res, err = update(r)
		if err != nil || res.Outcome != UpdateAlreadyAhead || res.BaseAdvanced || r.status("alpha").Current.Hash != ahead {
			t.Fatalf("UpdateFromBase(ahead) = %+v, %v", res, err)
		}
	})

	t.Run("a rewritten remote base is refused with nothing moved", func(t *testing.T) {
		r := newRemoteFixture(t)
		seed := r.seed()
		r.importPlant("alpha")
		r.workBranch("alpha", "work")
		// The local base follows the remote to t1 while the work branch
		// stays at the seed.
		st := r.status("alpha")
		if _, err := r.svc.SwitchBranch(ctx, "alpha", st.Revision, st.Binding.State, "trunk"); err != nil {
			t.Fatalf("SwitchBranch(trunk): %v", err)
		}
		t1 := r.advance("owner", "trunk", "scenarios/other/src", map[string]string{"scenario.yaml": "id: other\nnodes: []\n# t1\n"})
		if res, err := update(r); err != nil || res.Outcome != UpdateFastForwarded {
			t.Fatalf("UpdateFromBase(trunk) = %+v, %v", res, err)
		}
		st = r.status("alpha")
		if _, err := r.svc.SwitchBranch(ctx, "alpha", st.Revision, st.Binding.State, "work"); err != nil {
			t.Fatalf("SwitchBranch(work): %v", err)
		}
		// Upstream rewrites trunk: a new commit on the seed, without t1.
		store := r.srv.Repo("owner", "repo")
		rewritten := gitstoretest.Commit(t, store, seed, "scenarios/other/src", map[string]string{"scenario.yaml": "id: other\nnodes: []\n# rewritten\n"}, "rewritten")
		_ = store.Close()
		moveRemoteTrunk(r, t1, rewritten)
		_, err := update(r)
		var div *DivergedError
		if !errors.As(err, &div) || div.Local != t1 || div.Remote != rewritten {
			t.Fatalf("UpdateFromBase over a rewritten base = %v", err)
		}
		if branchHead(r, "trunk") != t1 || r.status("alpha").Current.Hash != seed {
			t.Fatal("a refused update moved a branch")
		}
	})
}
