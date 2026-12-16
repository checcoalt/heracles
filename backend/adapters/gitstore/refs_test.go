package gitstore

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// TestRemoteRefsAreSeparateFromBranches checks that remote-tracking
// references live apart from local branches and are set, read and removed by
// name.
func TestRemoteRefsAreSeparateFromBranches(t *testing.T) {
	s := newStore(t)
	c1 := commitFiles(t, s, "", "s/src", map[string]string{"a": "1"})
	c2 := commitFiles(t, s, c1, "s/src", map[string]string{"a": "2"})
	if _, err := s.RemoteRef("base/main"); !errors.Is(err, ErrRefNotFound) {
		t.Fatalf("RemoteRef(absent) = %v, want ErrRefNotFound", err)
	}
	for name, hash := range map[string]string{"base/main": c1, "publication/work": c2, "publication/work-old": c1, "publication/other": c1} {
		if err := s.SetRemoteRef(name, hash); err != nil {
			t.Fatalf("SetRemoteRef(%s): %v", name, err)
		}
	}
	if h, err := s.RemoteRef("publication/work"); err != nil || h != c2 {
		t.Fatalf("RemoteRef = %s, %v", h, err)
	}
	branches, err := s.Branches()
	if err != nil || len(branches) != 0 {
		t.Fatalf("Branches = %v, %v: remote-tracking references are not branches", branches, err)
	}
	tips, err := s.Tips()
	if err != nil || len(tips) != 2 {
		t.Fatalf("Tips = %v, %v", tips, err)
	}
	// One branch goes, never a sibling that merely shares its prefix.
	if err := s.RemoveRemoteRefs("publication/work"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RemoteRef("publication/work"); !errors.Is(err, ErrRefNotFound) {
		t.Fatalf("publication/work survived its removal: %v", err)
	}
	if h, err := s.RemoteRef("publication/work-old"); err != nil || h != c1 {
		t.Fatalf("publication/work-old = %s, %v after removing publication/work", h, err)
	}
	if err := s.SetRemoteRef("publication/work", c2); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveRemoteRefs("publication"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RemoteRef("publication/work-old"); !errors.Is(err, ErrRefNotFound) {
		t.Fatalf("publication/work-old survived removing the remote: %v", err)
	}
	if _, err := s.RemoteRef("publication/work"); !errors.Is(err, ErrRefNotFound) {
		t.Fatalf("publication/work survived: %v", err)
	}
	if h, _ := s.RemoteRef("base/main"); h != c1 {
		t.Fatalf("base/main = %s after removing publication/", h)
	}
	for _, bad := range []string{"", "/x", "x/", "a/../b", "a//b"} {
		if err := s.SetRemoteRef(bad, c1); err == nil {
			t.Fatalf("SetRemoteRef(%q) accepted", bad)
		}
	}
	for _, bad := range []string{"", "publication/", "a/../b"} {
		if err := s.RemoveRemoteRefs(bad); err == nil {
			t.Fatalf("RemoveRemoteRefs(%q) accepted", bad)
		}
	}
	if err := s.SetRemoteRef("base/x", "0123456789012345678901234567890123456789"); !errors.Is(err, ErrObjectNotFound) {
		t.Fatalf("SetRemoteRef(missing commit) = %v", err)
	}
}

// TestApplyRefMovesIsIdempotentCompareAndSet checks that a replayed move is
// accepted, a missing branch is created, and a branch elsewhere stops the
// moves with ErrRefChanged.
func TestApplyRefMovesIsIdempotentCompareAndSet(t *testing.T) {
	s, path := newStoreAt(t)
	c1 := commitFiles(t, s, "", "s/src", map[string]string{"a": "1"})
	c2 := commitFiles(t, s, c1, "s/src", map[string]string{"a": "2"})
	c3 := commitFiles(t, s, c2, "s/src", map[string]string{"a": "3"})
	for _, b := range []string{"work", "base"} {
		if err := s.CreateBranch(b, c1); err != nil {
			t.Fatal(err)
		}
	}
	moves := []RefMove{{Branch: "work", From: c1, To: c2}, {Branch: "base", From: c1, To: c2}}
	if err := s.ApplyRefMoves(moves); err != nil {
		t.Fatalf("ApplyRefMoves: %v", err)
	}
	// A replay of the same moves converges.
	reopened, err := Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopened.Close() }()
	if err := reopened.ApplyRefMoves(moves); err != nil {
		t.Fatalf("ApplyRefMoves(replay): %v", err)
	}
	for _, b := range []string{"work", "base"} {
		if h, _ := s.Branch(b); h != c2 {
			t.Fatalf("%s = %s, want %s", b, h, c2)
		}
	}
	// A branch moved elsewhere meanwhile is never overwritten.
	if err := s.UpdateBranch("work", c2, c3); err != nil {
		t.Fatal(err)
	}
	err = s.ApplyRefMoves([]RefMove{{Branch: "work", From: c1, To: c2}})
	if !errors.Is(err, ErrRefChanged) {
		t.Fatalf("ApplyRefMoves(changed) = %v, want ErrRefChanged", err)
	}
	if h, _ := s.Branch("work"); h != c3 {
		t.Fatalf("work = %s, want %s", h, c3)
	}
	if err := s.ApplyRefMoves([]RefMove{{Branch: "absent", From: c1, To: c2}}); !errors.Is(err, ErrRefNotFound) {
		t.Fatalf("ApplyRefMoves(absent) = %v", err)
	}
	// An empty From creates the branch, idempotently, and never overwrites
	// one created elsewhere meanwhile.
	create := []RefMove{{Branch: "fresh", To: c2}}
	for range 2 {
		if err := s.ApplyRefMoves(create); err != nil {
			t.Fatalf("ApplyRefMoves(create) = %v", err)
		}
	}
	if h, _ := s.Branch("fresh"); h != c2 {
		t.Fatalf("fresh = %s, want %s", h, c2)
	}
	if err := s.ApplyRefMoves([]RefMove{{Branch: "fresh", To: c3}}); !errors.Is(err, ErrRefChanged) {
		t.Fatalf("ApplyRefMoves(create over another) = %v, want ErrRefChanged", err)
	}
}

// TestRelationOverTheWholeGraph checks the one-sided counts, their caps and
// the merge base of two histories.
func TestRelationOverTheWholeGraph(t *testing.T) {
	s := newStore(t)
	root := commitFiles(t, s, "", "a/src", map[string]string{"f": "0"})
	left1 := commitFiles(t, s, root, "a/src", map[string]string{"f": "l1"})
	left2 := commitFiles(t, s, left1, "other/src", map[string]string{"f": "l2"})
	right := commitFiles(t, s, root, "a/src", map[string]string{"f": "r"})
	cases := []struct {
		name         string
		a, b         string
		aOnly, bOnly int
		base         string
	}{
		{"same", left1, left1, 0, 0, left1},
		{"a ahead", left2, root, 2, 0, root},
		{"a behind", root, left2, 0, 2, root},
		{"diverged", left2, right, 2, 1, root},
	}
	for _, c := range cases {
		rel, err := s.Relation(c.a, c.b, 10)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if rel.AOnly != c.aOnly || rel.BOnly != c.bOnly || rel.MergeBase != c.base {
			t.Fatalf("%s: relation = %+v, want %d/%d base %s", c.name, rel, c.aOnly, c.bOnly, c.base)
		}
	}
	capped, err := s.Relation(left2, root, 1)
	if err != nil || capped.AOnly != 1 || !capped.AOnlyCapped {
		t.Fatalf("capped relation = %+v, %v", capped, err)
	}
	// Two unrelated roots share no base.
	other := commitFiles(t, s, "", "b/src", map[string]string{"g": "x"})
	rel, err := s.Relation(other, root, 10)
	if err != nil || rel.MergeBase != "" || rel.AOnly != 1 || rel.BOnly != 1 {
		t.Fatalf("unrelated relation = %+v, %v", rel, err)
	}
	if _, err := s.Relation("0123456789012345678901234567890123456789", root, 10); !errors.Is(err, ErrObjectNotFound) {
		t.Fatalf("Relation(missing) = %v", err)
	}
}

// TestUniqueListsWhatOnlyOneSideReaches checks that Unique lists the commits
// only one side reaches, within its limit.
func TestUniqueListsWhatOnlyOneSideReaches(t *testing.T) {
	s := newStore(t)
	root := commitFiles(t, s, "", "a/src", map[string]string{"f": "0"})
	c1 := commitFiles(t, s, root, "a/src", map[string]string{"f": "1"})
	c2 := commitFiles(t, s, c1, "a/src", map[string]string{"f": "2"})
	got, more, err := s.Unique(c2, root, 10)
	if err != nil || more || len(got) != 2 || got[0].Hash != c2 || got[1].Hash != c1 {
		t.Fatalf("Unique = %+v, %v, %v", got, more, err)
	}
	got, more, err = s.Unique(c2, "", 1)
	if err != nil || !more || len(got) != 1 {
		t.Fatalf("Unique capped = %+v, %v, %v", got, more, err)
	}
	if got, _, err := s.Unique(root, c2, 10); err != nil || len(got) != 0 {
		t.Fatalf("Unique of an ancestor = %+v, %v", got, err)
	}
	if _, _, err := s.Unique(c2, "0123456789012345678901234567890123456789", 10); !errors.Is(err, ErrObjectNotFound) {
		t.Fatalf("Unique(missing exclude) = %v", err)
	}
}

// TestUnpublishedCountsWhatNoKnownCopyReaches checks that Unpublished counts
// the commits no published history reaches.
func TestUnpublishedCountsWhatNoKnownCopyReaches(t *testing.T) {
	s := newStore(t)
	c1 := commitFiles(t, s, "", "s/src", map[string]string{"a": "1"})
	c2 := commitFiles(t, s, c1, "s/src", map[string]string{"a": "2"})
	c3 := commitFiles(t, s, c2, "s/src", map[string]string{"a": "3"})
	side := commitFiles(t, s, c1, "s/src", map[string]string{"b": "1"})
	for _, tc := range []struct {
		name      string
		published []string
		want      int
		capped    bool
	}{
		{"nothing known", nil, 3, false},
		{"one copy", []string{c2}, 1, false},
		{"several copies", []string{side, c3}, 0, false},
		{"an unrelated copy", []string{side}, 2, false},
	} {
		n, capped, err := s.Unpublished(c3, tc.published, 10)
		if err != nil || n != tc.want || capped != tc.capped {
			t.Fatalf("%s: Unpublished = %d, %v, %v; want %d", tc.name, n, capped, err, tc.want)
		}
	}
	if n, capped, err := s.Unpublished(c3, nil, 2); err != nil || n != 2 || !capped {
		t.Fatalf("capped Unpublished = %d, %v, %v", n, capped, err)
	}
	if _, _, err := s.Unpublished(c3, []string{"0123456789012345678901234567890123456789"}, 10); !errors.Is(err, ErrObjectNotFound) {
		t.Fatalf("Unpublished with a missing copy = %v", err)
	}
	// Criss-cross histories have two best common ancestors.
	x1 := commitFiles(t, s, c1, "s/src", map[string]string{"x": "1"})
	y1 := commitFiles(t, s, c1, "s/src", map[string]string{"y": "1"})
	tx, err := s.TreeOf(x1)
	if err != nil {
		t.Fatal(err)
	}
	mx, err := s.WriteCommit(tx, []string{x1, y1}, author, "merge x")
	if err != nil {
		t.Fatal(err)
	}
	my, err := s.WriteCommit(tx, []string{y1, x1}, author, "merge y")
	if err != nil {
		t.Fatal(err)
	}
	if rel, err := s.Relation(mx, my, 10); err != nil || rel.MergeBases != 2 {
		t.Fatalf("Relation of criss-cross merges = %+v, %v; want two merge bases", rel, err)
	}
	if rel, err := s.Relation(c3, side, 10); err != nil || rel.MergeBases != 1 || rel.MergeBase != c1 {
		t.Fatalf("Relation = %+v, %v", rel, err)
	}
}

// TestRemoteRefsMapsEveryTrackingRef maps tracking references only, and
// refuses malformed names.
func TestRemoteRefsMapsEveryTrackingRef(t *testing.T) {
	s := newStore(t)
	if refs, err := s.RemoteRefs(); err != nil || len(refs) != 0 {
		t.Fatalf("RemoteRefs(empty) = %v, %v", refs, err)
	}
	c1 := commitFiles(t, s, "", "s/src", map[string]string{"a": "1"})
	c2 := commitFiles(t, s, c1, "s/src", map[string]string{"a": "2"})
	_ = s.SetRemoteRef("base/main", c1)
	_ = s.SetRemoteRef("publication/work", c2)
	_ = s.CreateBranch("main", c2)
	refs, err := s.RemoteRefs()
	if err != nil || len(refs) != 2 || refs["base/main"] != c1 || refs["publication/work"] != c2 {
		t.Fatalf("RemoteRefs = %v, %v", refs, err)
	}
	for _, bad := range []string{"", "/base", "base/", "a//b", "a/../b"} {
		if err := s.RemoveRemoteRefs(bad); err == nil {
			t.Fatalf("RemoveRemoteRefs(%q) accepted", bad)
		}
		if err := s.SetRemoteRef(bad, c1); err == nil {
			t.Fatalf("SetRemoteRef(%q) accepted", bad)
		}
	}
}

// TestHistoryWalksReportMissingCommits reports ErrIncompleteHistory when a
// parent commit is gone.
func TestHistoryWalksReportMissingCommits(t *testing.T) {
	s, path := newStoreAt(t)
	c1 := commitFiles(t, s, "", "", map[string]string{"a": "1"})
	c2 := commitFiles(t, s, c1, "", map[string]string{"a": "2"})
	if err := os.Remove(filepath.Join(path, "objects", c1[:2], c1[2:])); err != nil {
		t.Fatal(err)
	}
	s, err := Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if _, err := s.Relation(c2, c2, 10); !errors.Is(err, ErrIncompleteHistory) {
		t.Fatalf("Relation = %v, want ErrIncompleteHistory", err)
	}
	if _, _, err := s.Unpublished(c2, []string{c2}, 10); !errors.Is(err, ErrIncompleteHistory) {
		t.Fatalf("Unpublished = %v, want ErrIncompleteHistory", err)
	}
	if _, _, err := s.Unique(c2, "", 10); !errors.Is(err, ErrIncompleteHistory) {
		t.Fatalf("Unique = %v, want ErrIncompleteHistory", err)
	}
	if _, err := s.Log(c2, 10); !errors.Is(err, ErrIncompleteHistory) {
		t.Fatalf("Log = %v, want ErrIncompleteHistory", err)
	}
	other := commitFiles(t, s, "", "", map[string]string{"b": "3"})
	if _, err := s.Contains(c2, other); !errors.Is(err, ErrIncompleteHistory) {
		t.Fatalf("Contains = %v, want ErrIncompleteHistory", err)
	}
}
