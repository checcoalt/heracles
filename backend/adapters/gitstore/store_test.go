package gitstore

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"
)

// author is the signature every test commit carries.
var author = Signature{Name: "Test", Email: "test@example.org", When: time.Unix(1_700_000_000, 0).UTC()}

// TestRepositoryIgnoreMatcher checks gitignore precedence, anchoring,
// negation, directory-only rules and escapes.
func TestRepositoryIgnoreMatcher(t *testing.T) {
	if (IgnoreMatcher{}).Match("src/file", false) {
		t.Fatal("empty rules ignore a file")
	}
	m := NewIgnoreMatcher([]IgnoreFile{
		{Path: "src/files/.gitignore", Content: []byte("!keep.log\n/local.tmp\n")},
		{Path: ".gitignore", Content: []byte("# comment\n*.log\n__pycache__/\n/src/cache/**\n!/src/cache/keep.txt\nblocked/\n!blocked/keep.txt\n\\#literal\n\\!literal\n*.tmp\n")},
		{Path: "src/.gitignore", Content: []byte("!allowed.tmp\n/anchored.txt\n")},
	})
	for _, tc := range []struct {
		p         string
		dir, want bool
	}{
		{"src/files/output.log", false, true},
		{"src/files/keep.log", false, false},
		{"src/files/nested/keep.log", false, false},
		{"src/files/local.tmp", false, true},
		{"src/files/nested/local.tmp", false, true},
		{"src/allowed.tmp", false, false},
		{"src/anchored.txt", false, true},
		{"src/nested/anchored.txt", false, false},
		{"src/__pycache__/x.pyc", false, true},
		{"src/__pycache__", false, false},
		{"src/__pycache__", true, true},
		{"src/cache/drop.txt", false, true},
		{"src/cache/keep.txt", false, false},
		{"src/cache", true, false},
		{"src/cache/nested/drop.txt", false, true},
		{"src/blocked/keep.txt", false, true},
		{"src/#literal", false, true},
		{"src/!literal", false, true},
		{"src/files/run.py", false, false},
		{".", true, false},
	} {
		if got := m.Match(tc.p, tc.dir); got != tc.want {
			t.Errorf("Match(%q, dir=%v) = %v, want %v", tc.p, tc.dir, got, tc.want)
		}
	}
	trailing := NewIgnoreMatcher([]IgnoreFile{{Path: ".gitignore", Content: []byte("src/cache/**  \r\n!src/cache/keep.txt\r\nspace\\ \n")}})
	if trailing.Match("src/cache", true) || trailing.Match("src/cache/keep.txt", false) || !trailing.Match("src/cache/drop.txt", false) || !trailing.Match("src/space ", false) {
		t.Fatal("trailing spaces or CRLF changed ignore semantics")
	}
}

// TestIgnoreFilesOnlyLoadsAncestorsFromTheSelectedCommit checks that only the
// .gitignore files above the prefix are read, within the byte limit, never
// through a symlink.
func TestIgnoreFilesOnlyLoadsAncestorsFromTheSelectedCommit(t *testing.T) {
	s := newStore(t)
	head := commitFiles(t, s, "", "", map[string]string{
		".gitignore": "root\n", "scenarios/.gitignore": "parent\n", "scenarios/plant/.gitignore": "scenario\n",
		"scenarios/plant/src/.gitignore": "working owns this\n", "other/.gitignore": "unrelated\n",
	})
	files, err := s.IgnoreFiles(head, "scenarios/plant/src", 1024)
	if err != nil || len(files) != 3 || files[0].Path != ".gitignore" || files[2].Path != "scenarios/plant/.gitignore" {
		t.Fatalf("IgnoreFiles = %+v, %v", files, err)
	}
	root, err := s.IgnoreFiles(head, "src", 1024)
	if err != nil || len(root) != 1 {
		t.Fatalf("root rules = %+v, %v", root, err)
	}
	// The repository root has no ancestors: its own rules are the working tree's.
	if none, err := s.IgnoreFiles(head, "", 1024); err != nil || len(none) != 0 {
		t.Fatalf("rules above the root = %+v, %v", none, err)
	}
	if _, err := s.IgnoreFiles(head, "scenarios/plant/src", 1); !errors.Is(err, ErrLimitExceeded) {
		t.Fatalf("oversized rules = %v, want ErrLimitExceeded", err)
	}
	if _, err := s.IgnoreFiles("invalid", "src", 1024); err == nil {
		t.Fatal("invalid commit accepted")
	}
	tree, err := s.writeTree([]object.TreeEntry{{Name: ".gitignore", Mode: filemode.Symlink, Hash: plumbing.NewHash(blob(t, s, "outside"))}})
	if err != nil {
		t.Fatal(err)
	}
	symlinkHead, err := s.WriteCommit(tree, []string{head}, author, "symlink ignore")
	if err != nil {
		t.Fatal(err)
	}
	files, err = s.IgnoreFiles(symlinkHead, "src", 1024)
	if err != nil || len(files) != 0 {
		t.Fatalf("symlink ignore followed: %+v, %v", files, err)
	}
}

// newStore inits a bare store under t's temp dir.
func newStore(t *testing.T) *Store {
	t.Helper()
	s, _ := newStoreAt(t)
	return s
}

// newStoreAt inits a bare store under t's temp dir and returns its path too.
func newStoreAt(t *testing.T) (*Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "repo.git")
	s, err := Init(t.Context(), path)
	if err != nil {
		t.Fatalf("Init: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, path
}

// blob writes content as a blob and returns its hash.
func blob(t *testing.T, s *Store, content string) string {
	t.Helper()
	h, err := s.WriteBlob(strings.NewReader(content), int64(len(content)))
	if err != nil {
		t.Fatalf("WriteBlob: %v", err)
	}
	return h
}

// commitFiles records files under prefix on top of parent (or an empty tree)
// and returns the commit hash. Paths are relative to prefix.
func commitFiles(t *testing.T, s *Store, parent, prefix string, files map[string]string) string {
	t.Helper()
	specs := make([]FileSpec, 0, len(files))
	for p, content := range files {
		mode := ModeRegular
		if strings.HasSuffix(p, ".sh") {
			mode = ModeExecutable
		}
		specs = append(specs, FileSpec{Path: p, Mode: mode, Hash: blob(t, s, content)})
	}
	base := ""
	var parents []string
	if parent != "" {
		var err error
		if base, err = s.TreeOf(parent); err != nil {
			t.Fatalf("TreeOf: %v", err)
		}
		parents = []string{parent}
	}
	tree, err := s.ReplaceSubtree(base, prefix, specs)
	if err != nil {
		t.Fatalf("ReplaceSubtree: %v", err)
	}
	c, err := s.WriteCommit(tree, parents, author, "commit "+prefix)
	if err != nil {
		t.Fatalf("WriteCommit: %v", err)
	}
	return c
}

// listing flattens a ListTree result to "path:mode:content" strings.
func listing(t *testing.T, s *Store, commit, prefix string) []string {
	t.Helper()
	entries, err := s.ListTree(commit, prefix)
	if err != nil {
		t.Fatalf("ListTree(%q): %v", prefix, err)
	}
	out := make([]string, len(entries))
	for i, e := range entries {
		rc, size, err := s.OpenBlob(e.Hash)
		if err != nil {
			t.Fatalf("OpenBlob: %v", err)
		}
		data, _ := io.ReadAll(rc)
		_ = rc.Close()
		if size != e.Size || int64(len(data)) != size {
			t.Fatalf("%s: size %d, entry %d, read %d", e.Path, size, e.Size, len(data))
		}
		out[i] = e.Path + ":" + e.Mode.String() + ":" + string(data)
	}
	return out
}

// TestOpenRequiresBareRepository checks that Open refuses a missing path and
// a working tree, and opens a bare store.
func TestOpenRequiresBareRepository(t *testing.T) {
	if _, err := Open(t.Context(), filepath.Join(t.TempDir(), "missing")); !errors.Is(err, ErrNotRepository) {
		t.Fatalf("Open(t.Context(), missing) = %v, want ErrNotRepository", err)
	}
	wt := t.TempDir()
	if _, err := git.PlainInit(wt, false); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(t.Context(), wt); !errors.Is(err, ErrUnsupportedRepository) {
		t.Fatalf("Open(t.Context(), worktree) = %v, want ErrUnsupportedRepository", err)
	}
	_, path := newStoreAt(t)
	again, err := Open(t.Context(), path)
	if err != nil {
		t.Fatalf("Open(t.Context(), bare): %v", err)
	}
	_ = again.Close()
}

// looseObjects counts the files under the store's objects directory.
func looseObjects(t *testing.T, path string) int {
	t.Helper()
	n := 0
	err := filepath.WalkDir(filepath.Join(path, "objects"), func(_ string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			n++
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// TestBlobRoundTripAndHash writes, hashes and reads back a blob, and refuses
// readers of the wrong length.
func TestBlobRoundTripAndHash(t *testing.T) {
	s, path := newStoreAt(t)
	content := strings.Repeat("plant\n", 1000)
	h := blob(t, s, content)
	want, err := HashBlob(strings.NewReader(content), int64(len(content)))
	if err != nil || want != h {
		t.Fatalf("HashBlob = %q, %v; WriteBlob = %q", want, err, h)
	}
	if ok, err := s.HasObject(h); err != nil || !ok {
		t.Fatalf("HasObject = %v, %v", ok, err)
	}
	if ok, _ := s.HasObject(EmptyTreeHash); ok {
		t.Fatal("an unwritten object was reported present")
	}
	rc, size, err := s.OpenBlob(h)
	if err != nil || size != int64(len(content)) {
		t.Fatalf("OpenBlob = size %d, %v", size, err)
	}
	data, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(data) != content {
		t.Fatal("blob content differs")
	}
	// A reader of the wrong length is refused and leaves no object behind.
	before := looseObjects(t, path)
	for _, r := range []struct {
		content string
		size    int64
	}{{"short", 10}, {"too long", 3}} {
		if _, err := s.WriteBlob(strings.NewReader(r.content), r.size); err == nil {
			t.Fatalf("WriteBlob(%q, %d) accepted", r.content, r.size)
		}
		if _, err := HashBlob(strings.NewReader(r.content), r.size); err == nil {
			t.Fatalf("HashBlob(%q, %d) accepted", r.content, r.size)
		}
	}
	if after := looseObjects(t, path); after != before {
		t.Fatalf("a refused blob left files: %d before, %d after", before, after)
	}
	// Writing the same content twice keeps one object.
	if again := blob(t, s, content); again != h {
		t.Fatalf("rewrite = %s, want %s", again, h)
	}
	if _, _, err := s.OpenBlob(strings.Repeat("0", 40)); !errors.Is(err, ErrObjectNotFound) {
		t.Fatalf("OpenBlob(missing) = %v", err)
	}
	if _, _, err := s.OpenBlob("nope"); err == nil {
		t.Fatal("an invalid id was accepted")
	}
}

// TestReplaceSubtreePreservesOtherContent checks that replacing or removing
// one subtree keeps every other entry.
func TestReplaceSubtreePreservesOtherContent(t *testing.T) {
	s := newStore(t)
	first := commitFiles(t, s, "", "", map[string]string{
		"README.md":                     "repo\n",
		"other/thing.txt":               "keep\n",
		"scenarios/a/src/scenario.yaml": "id: a\n",
		"scenarios/a/src/files/run.sh":  "#!/bin/sh\n",
		"scenarios/a/src/files/x.py":    "x = 1\n",
	})
	got := listing(t, s, first, "scenarios/a/src")
	want := []string{"files/run.sh:executable:#!/bin/sh\n", "files/x.py:file:x = 1\n", "scenario.yaml:file:id: a\n"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("listing = %v", got)
	}
	// Replace the scenario subtree: one file edited, one removed, one added.
	second := commitFiles(t, s, first, "scenarios/a/src", map[string]string{
		"scenario.yaml":  "id: a\nname: A\n",
		"files/run.sh":   "#!/bin/sh\necho hi\n",
		"nodes/box.yaml": "runtime: image\n",
	})
	got = listing(t, s, second, "")
	want = []string{
		"README.md:file:repo\n",
		"other/thing.txt:file:keep\n",
		"scenarios/a/src/files/run.sh:executable:#!/bin/sh\necho hi\n",
		"scenarios/a/src/nodes/box.yaml:file:runtime: image\n",
		"scenarios/a/src/scenario.yaml:file:id: a\nname: A\n",
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("listing after replace = %v", got)
	}
	// Removing the subtree drops the now-empty ancestors but nothing else.
	base, _ := s.TreeOf(second)
	tree, err := s.ReplaceSubtree(base, "scenarios/a/src", nil)
	if err != nil {
		t.Fatalf("ReplaceSubtree(remove): %v", err)
	}
	third, _ := s.WriteCommit(tree, []string{second}, author, "remove")
	got = listing(t, s, third, "")
	if strings.Join(got, "|") != "README.md:file:repo\n|other/thing.txt:file:keep\n" {
		t.Fatalf("listing after removal = %v", got)
	}
	if _, err := s.ListTree(third, "scenarios"); !errors.Is(err, ErrPathNotFound) {
		t.Fatalf("ListTree(removed) = %v, want ErrPathNotFound", err)
	}
	// Whole-tree replacement and an empty root tree.
	whole, err := s.ReplaceSubtree(base, "", []FileSpec{{Path: "only.txt", Mode: ModeRegular, Hash: blob(t, s, "o")}})
	if err != nil {
		t.Fatalf("ReplaceSubtree(root): %v", err)
	}
	c, _ := s.WriteCommit(whole, nil, author, "whole")
	if got := listing(t, s, c, ""); strings.Join(got, "|") != "only.txt:file:o" {
		t.Fatalf("whole-tree listing = %v", got)
	}
	empty, err := s.ReplaceSubtree("", "", nil)
	if err != nil || empty != EmptyTreeHash {
		t.Fatalf("empty root tree = %q, %v", empty, err)
	}
}

// TestReplaceSubtreeSortsEntriesLikeGit checks that a directory sorts as if
// its name ended with a slash.
func TestReplaceSubtreeSortsEntriesLikeGit(t *testing.T) {
	s := newStore(t)
	// "a" (directory) must sort after "a.txt" and before "a0": git compares
	// directories as if their names ended in "/".
	c := commitFiles(t, s, "", "", map[string]string{"a.txt": "1", "a/b": "2", "a0": "3", "a-": "4"})
	h, _ := s.TreeOf(c)
	tree, err := s.repo.TreeObject(plumbing.NewHash(h))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range tree.Entries {
		names = append(names, e.Name)
	}
	if strings.Join(names, ",") != "a-,a.txt,a,a0" {
		t.Fatalf("entry order = %v", names)
	}
}

// TestReplaceSubtreeRejectsBadSpecs checks that unclean paths, collisions,
// unsupported modes, missing blobs and a file on the prefix are refused.
func TestReplaceSubtreeRejectsBadSpecs(t *testing.T) {
	s := newStore(t)
	h := blob(t, s, "x")
	cases := map[string][]FileSpec{
		"empty path":         {{Path: "", Mode: ModeRegular, Hash: h}},
		"absolute":           {{Path: "/a", Mode: ModeRegular, Hash: h}},
		"dot segment":        {{Path: "a/../b", Mode: ModeRegular, Hash: h}},
		"trailing slash":     {{Path: "a/", Mode: ModeRegular, Hash: h}},
		"file and dir":       {{Path: "a", Mode: ModeRegular, Hash: h}, {Path: "a/b", Mode: ModeRegular, Hash: h}},
		"dir then file":      {{Path: "a/b", Mode: ModeRegular, Hash: h}, {Path: "a", Mode: ModeRegular, Hash: h}},
		"symlink mode":       {{Path: "a", Mode: ModeSymlink, Hash: h}},
		"missing blob":       {{Path: "a", Mode: ModeRegular, Hash: strings.Repeat("1", 40)}},
		"invalid hash":       {{Path: "a", Mode: ModeRegular, Hash: "zz"}},
		"base is not a tree": nil,
	}
	for name, specs := range cases {
		base := ""
		if name == "base is not a tree" {
			base = h
			specs = []FileSpec{{Path: "a", Mode: ModeRegular, Hash: h}}
		}
		if _, err := s.ReplaceSubtree(base, "p", specs); err == nil {
			t.Fatalf("%s: accepted", name)
		}
	}
	// A prefix component that is a file cannot be descended into.
	c := commitFiles(t, s, "", "", map[string]string{"file": "f"})
	base, _ := s.TreeOf(c)
	if _, err := s.ReplaceSubtree(base, "file/sub", []FileSpec{{Path: "a", Mode: ModeRegular, Hash: h}}); err == nil {
		t.Fatal("descended into a file")
	}
	if _, err := s.ListTree(c, "file"); !errors.Is(err, ErrPathNotFound) {
		t.Fatalf("ListTree(file) = %v, want ErrPathNotFound", err)
	}
	// A file at the prefix itself is neither replaced nor deleted.
	if _, err := s.ReplaceSubtree(base, "file", []FileSpec{{Path: "a", Mode: ModeRegular, Hash: h}}); err == nil {
		t.Fatal("replaced a file with a subtree")
	}
	if _, err := s.ReplaceSubtree(base, "file", nil); err == nil {
		t.Fatal("deleted a file as if it were a subtree")
	}
	// No spelling of .git is ever written into a tree.
	for _, name := range []string{".git", ".GIT", ".Git", ".git.", "git~1", "GIT~1"} {
		if _, err := s.ReplaceSubtree("", "p", []FileSpec{{Path: name + "/config", Mode: ModeRegular, Hash: h}}); err == nil {
			t.Fatalf("%s: accepted", name)
		}
		if _, err := HashTree([]FileSpec{{Path: "a/" + name, Mode: ModeRegular, Hash: h}}); err == nil {
			t.Fatalf("HashTree(%s): accepted", name)
		}
	}
}

// TestReplaceSubtreeRefusesUncleanPrefixes checks that a prefix with an
// empty, dot or .git component is refused before any tree is written.
func TestReplaceSubtreeRefusesUncleanPrefixes(t *testing.T) {
	s := newStore(t)
	files := []FileSpec{{Path: "a", Mode: ModeRegular, Hash: blob(t, s, "x")}}
	for name, prefix := range map[string]string{
		"empty component": "a//b",
		"leading slash":   "/a",
		"trailing slash":  "a/",
		"dot":             ".",
		"dot dot":         "a/../b",
		"git directory":   ".git",
		"git in any case": "x/.GIT",
	} {
		t.Run(name, func(t *testing.T) {
			if tree, err := s.ReplaceSubtree("", prefix, files); err == nil {
				t.Fatalf("ReplaceSubtree(%q) = %s, want an error", prefix, tree)
			}
		})
	}
}

// TestHashTreeMatchesTheStoredTree checks that HashTree computes the id
// ReplaceSubtree stores, whatever the file order.
func TestHashTreeMatchesTheStoredTree(t *testing.T) {
	s := newStore(t)
	specs := []FileSpec{
		{Path: "scenario.yaml", Mode: ModeRegular, Hash: blob(t, s, "nodes: []")},
		{Path: "files/run.sh", Mode: ModeExecutable, Hash: blob(t, s, "#!/bin/sh")},
		{Path: "a.txt", Mode: ModeRegular, Hash: blob(t, s, "1")},
		{Path: "a/b", Mode: ModeRegular, Hash: blob(t, s, "2")},
	}
	stored, err := s.ReplaceSubtree("", "", specs)
	if err != nil {
		t.Fatalf("ReplaceSubtree: %v", err)
	}
	computed, err := HashTree(specs)
	if err != nil || computed != stored {
		t.Fatalf("HashTree = %q, %v; stored tree %q", computed, err, stored)
	}
	// The order files are given in does not matter.
	reversed := []FileSpec{specs[3], specs[2], specs[1], specs[0]}
	if again, err := HashTree(reversed); err != nil || again != stored {
		t.Fatalf("HashTree(reversed) = %q, %v; want %q", again, err, stored)
	}
	// A mode or a content change is a different tree.
	changed := append([]FileSpec{}, specs...)
	changed[1].Mode = ModeRegular
	if other, err := HashTree(changed); err != nil || other == stored {
		t.Fatalf("HashTree(mode change) = %q, %v: kept the tree id", other, err)
	}
	if empty, err := HashTree(nil); err != nil || empty != EmptyTreeHash {
		t.Fatalf("HashTree(nil) = %q, %v", empty, err)
	}
	// A symlink is hashed though a stored tree refuses it.
	link := []FileSpec{{Path: "l", Mode: ModeSymlink, Hash: blob(t, s, "target")}}
	if h, err := HashTree(link); err != nil || h == EmptyTreeHash {
		t.Fatalf("HashTree(symlink) = %q, %v", h, err)
	}
	for name, bad := range map[string][]FileSpec{
		"bad path":   {{Path: "a/../b", Mode: ModeRegular, Hash: specs[0].Hash}},
		"bad hash":   {{Path: "a", Mode: ModeRegular, Hash: "zz"}},
		"submodule":  {{Path: "a", Mode: ModeSubmodule, Hash: specs[0].Hash}},
		"collisions": {{Path: "a", Mode: ModeRegular, Hash: specs[0].Hash}, {Path: "a/b", Mode: ModeRegular, Hash: specs[0].Hash}},
	} {
		if _, err := HashTree(bad); err == nil {
			t.Fatalf("%s: accepted", name)
		}
	}
}

// TestBranchesCommitsAndLog checks branch creation and compare-and-set moves,
// HEAD, commit metadata and the log walk.
func TestBranchesCommitsAndLog(t *testing.T) {
	s := newStore(t)
	if _, err := s.Branches(); err != nil {
		t.Fatalf("Branches(empty): %v", err)
	}
	first := commitFiles(t, s, "", "", map[string]string{"a": "1"})
	if err := s.CreateBranch("main", first); err != nil {
		t.Fatalf("CreateBranch: %v", err)
	}
	if err := s.CreateBranch("main", first); !errors.Is(err, ErrRefExists) {
		t.Fatalf("CreateBranch(existing) = %v, want ErrRefExists", err)
	}
	if err := s.CreateBranch("ghost", strings.Repeat("a", 40)); !errors.Is(err, ErrObjectNotFound) {
		t.Fatalf("CreateBranch(missing commit) = %v", err)
	}
	if h, err := s.Branch("main"); err != nil || h != first {
		t.Fatalf("Branch = %q, %v", h, err)
	}
	if _, err := s.Branch("nope"); !errors.Is(err, ErrRefNotFound) {
		t.Fatalf("Branch(missing) = %v", err)
	}
	if err := s.setHead("main"); err != nil {
		t.Fatalf("setHead: %v", err)
	}
	if head, err := s.Head(); err != nil || head != "main" {
		t.Fatalf("Head = %q, %v", head, err)
	}
	// A detached or missing HEAD names no branch.
	if err := s.repo.Storer.SetReference(plumbing.NewHashReference(plumbing.HEAD, plumbing.NewHash(first))); err != nil {
		t.Fatal(err)
	}
	if head, err := s.Head(); err != nil || head != "" {
		t.Fatalf("Head(detached) = %q, %v", head, err)
	}
	if err := s.repo.Storer.RemoveReference(plumbing.HEAD); err != nil {
		t.Fatal(err)
	}
	if head, err := s.Head(); err != nil || head != "" {
		t.Fatalf("Head(missing) = %q, %v", head, err)
	}

	second := commitFiles(t, s, first, "", map[string]string{"a": "2"})
	if err := s.UpdateBranch("main", second, second); !errors.Is(err, ErrRefChanged) {
		t.Fatalf("UpdateBranch with a wrong old = %v, want ErrRefChanged", err)
	}
	if err := s.UpdateBranch("nope", first, second); !errors.Is(err, ErrRefNotFound) {
		t.Fatalf("UpdateBranch(missing) = %v, want ErrRefNotFound", err)
	}
	if err := s.UpdateBranch("main", first, second); err != nil {
		t.Fatalf("UpdateBranch: %v", err)
	}
	if h, _ := s.Branch("main"); h != second {
		t.Fatalf("branch after update = %s, want %s", h, second)
	}
	if err := s.CreateBranch("work", first); err != nil {
		t.Fatal(err)
	}
	refs, err := s.Branches()
	if err != nil || len(refs) != 2 || refs[0].Name != "main" || refs[1].Name != "work" || refs[1].Hash != first {
		t.Fatalf("Branches = %+v, %v", refs, err)
	}

	info, err := s.Commit(second)
	if err != nil || info.Hash != second || len(info.Parents) != 1 || info.Parents[0] != first || info.Message != "commit \n" {
		t.Fatalf("Commit = %+v, %v", info, err)
	}
	if info.Author.Name != author.Name || info.Author.Email != author.Email || !info.Author.When.Equal(author.When) || info.Committer.Email != author.Email {
		t.Fatalf("Commit author = %+v, want %+v", info.Author, author)
	}
	if _, err := s.Commit(strings.Repeat("b", 40)); !errors.Is(err, ErrObjectNotFound) {
		t.Fatalf("Commit(missing) = %v", err)
	}
	log, err := s.Log(second, 10)
	if err != nil || len(log) != 2 || log[0].Hash != second || log[1].Hash != first {
		t.Fatalf("Log = %+v, %v", log, err)
	}
	if log, _ := s.Log(second, 1); len(log) != 1 {
		t.Fatalf("Log(limit 1) = %d commits", len(log))
	}
	if _, err := s.Log(strings.Repeat("c", 40), 1); !errors.Is(err, ErrObjectNotFound) {
		t.Fatalf("Log(missing) = %v", err)
	}
	if _, err := s.WriteCommit(EmptyTreeHash, []string{first}, author, "no tree"); !errors.Is(err, ErrObjectNotFound) {
		t.Fatalf("WriteCommit(unwritten tree) = %v", err)
	}
	if _, err := s.WriteCommit(first, nil, author, "tree is a commit"); !errors.Is(err, ErrObjectNotFound) {
		t.Fatalf("WriteCommit(commit as tree) = %v", err)
	}
	tree, _ := s.TreeOf(first)
	if _, err := s.WriteCommit(tree, []string{strings.Repeat("d", 40)}, author, "bad parent"); !errors.Is(err, ErrObjectNotFound) {
		t.Fatalf("WriteCommit(missing parent) = %v", err)
	}
	if _, err := s.TreeOf("zz"); err == nil {
		t.Fatal("TreeOf accepted an invalid id")
	}
}

// TestContainsWalksBranchHistory checks containment along a branch, for a
// dangling commit and for unknown ids.
func TestContainsWalksBranchHistory(t *testing.T) {
	s := newStore(t)
	first := commitFiles(t, s, "", "", map[string]string{"a": "1"})
	second := commitFiles(t, s, first, "", map[string]string{"a": "2"})
	third := commitFiles(t, s, second, "", map[string]string{"a": "3"})
	// A commit written on first but never referenced: it exists, yet it is
	// in no history that leads to third.
	tree, _ := s.TreeOf(first)
	dangling, err := s.WriteCommit(tree, []string{first}, author, "never published")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		head, hash string
		want       bool
	}{
		{third, third, true},
		{third, second, true},
		{third, first, true},
		{first, third, false},
		{third, dangling, false},
		{third, strings.Repeat("e", 40), false},
	}
	for _, c := range cases {
		got, err := s.Contains(c.head, c.hash)
		if err != nil || got != c.want {
			t.Fatalf("Contains(%s, %s) = %v, %v; want %v", c.head[:7], c.hash[:7], got, err, c.want)
		}
	}
	if _, err := s.Contains(strings.Repeat("f", 40), first); !errors.Is(err, ErrObjectNotFound) {
		t.Fatalf("Contains(missing head) = %v, want ErrObjectNotFound", err)
	}
	// Equal ids do not skip the head's validation.
	if _, err := s.Contains(strings.Repeat("f", 40), strings.Repeat("f", 40)); !errors.Is(err, ErrObjectNotFound) {
		t.Fatalf("Contains(missing head, same id) = %v, want ErrObjectNotFound", err)
	}
	if _, err := s.Contains("zz", first); err == nil {
		t.Fatal("Contains accepted an invalid head id")
	}
}

// TestListTreeReportsSubmodulesAndSymlinks checks that a listing reports
// symlinks with their size and submodules with none.
func TestListTreeReportsSubmodulesAndSymlinks(t *testing.T) {
	s := newStore(t)
	link := blob(t, s, "target")
	entries := []object.TreeEntry{
		{Name: "link", Mode: filemode.Symlink, Hash: plumbing.NewHash(link)},
		{Name: "mod", Mode: filemode.Submodule, Hash: plumbing.NewHash(strings.Repeat("e", 40))},
	}
	tree, err := s.writeTree(entries)
	if err != nil {
		t.Fatal(err)
	}
	c, err := s.WriteCommit(tree, nil, author, "special")
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.ListTree(c, "")
	if err != nil {
		t.Fatalf("ListTree: %v", err)
	}
	if len(got) != 2 || got[0].Mode != ModeSymlink || got[0].Size != 6 || got[1].Mode != ModeSubmodule || got[1].Size != 0 {
		t.Fatalf("ListTree = %+v", got)
	}
	if ModeRegular.String() != "file" || Mode(0).String() != "unknown" {
		t.Fatal("unexpected mode names")
	}
}

// TestDiffTrees checks change kinds, sizes, the patch budget, binary and
// oversized files, and absent prefixes.
func TestDiffTrees(t *testing.T) {
	s := newStore(t)
	first := commitFiles(t, s, "", "s", map[string]string{
		"keep.txt": "same\n",
		"edit.txt": "line one\nline two\n",
		"gone.txt": "bye\n",
		"bin.dat":  "a\x00b",
		"big.txt":  strings.Repeat("x", 100),
		"tool.sh":  "#!/bin/sh\n",
	})
	second := commitFiles(t, s, first, "s", map[string]string{
		"keep.txt": "same\n",
		"edit.txt": "line one\nline 2\n",
		"new.txt":  "hello\n",
		"bin.dat":  "a\x00c",
		"big.txt":  strings.Repeat("y", 100),
		"tool.sh":  "#!/bin/sh\n",
	})
	from, _ := s.TreeOf(first)
	to, _ := s.TreeOf(second)
	d, err := s.DiffTrees(context.Background(), from, to, "s", DiffOptions{MaxPatchBytes: 1 << 20, MaxFileBytes: 50})
	if err != nil {
		t.Fatalf("DiffTrees: %v", err)
	}
	byPath := map[string]Change{}
	for _, c := range d.Changes {
		byPath[c.Path] = c
	}
	if len(d.Changes) != 5 {
		t.Fatalf("changes = %+v", d.Changes)
	}
	if c := byPath["edit.txt"]; c.Kind != ChangeModified || !c.Textual || c.FromSize != 18 || c.ToSize != 16 {
		t.Fatalf("edit.txt = %+v", c)
	}
	if c := byPath["gone.txt"]; c.Kind != ChangeDeleted || c.ToMode != 0 || c.FromMode != ModeRegular || !c.Textual {
		t.Fatalf("gone.txt = %+v", c)
	}
	if c := byPath["new.txt"]; c.Kind != ChangeAdded || c.FromMode != 0 || !c.Textual {
		t.Fatalf("new.txt = %+v", c)
	}
	if c := byPath["bin.dat"]; c.Kind != ChangeModified || c.Textual {
		t.Fatalf("bin.dat = %+v", c)
	}
	if c := byPath["big.txt"]; c.Textual {
		t.Fatalf("big.txt got a textual diff despite the size limit: %+v", c)
	}
	if !strings.Contains(d.Patch, "-line two") || !strings.Contains(d.Patch, "+line 2") || !strings.Contains(d.Patch, "+hello") || d.Truncated {
		t.Fatalf("patch = %q, truncated %v", d.Patch, d.Truncated)
	}
	// The patch budget truncates the text but never the summary.
	d, err = s.DiffTrees(context.Background(), from, to, "s", DiffOptions{MaxPatchBytes: 10, MaxFileBytes: 50})
	if err != nil || !d.Truncated || d.Patch != "" || len(d.Changes) != 5 {
		t.Fatalf("truncated diff = %+v, %v", d, err)
	}
	// A mode-only change is a modification.
	third := commitFiles(t, s, second, "s", map[string]string{
		"keep.txt": "same\n", "edit.txt": "line one\nline 2\n", "new.txt": "hello\n",
		"bin.dat": "a\x00c", "big.txt": strings.Repeat("y", 100), "tool": "#!/bin/sh\n",
	})
	third2, _ := s.TreeOf(third)
	d, err = s.DiffTrees(context.Background(), to, third2, "s", DiffOptions{MaxPatchBytes: 1 << 20, MaxFileBytes: 1 << 20})
	if err != nil || len(d.Changes) != 2 {
		t.Fatalf("mode diff = %+v, %v", d.Changes, err)
	}
	// Against an empty tree, and for an absent prefix, everything is added
	// or nothing differs.
	d, err = s.DiffTrees(context.Background(), "", to, "s", DiffOptions{MaxPatchBytes: 1 << 20, MaxFileBytes: 1 << 20})
	if err != nil || len(d.Changes) != 6 || d.Changes[0].Kind != ChangeAdded {
		t.Fatalf("diff from empty = %+v, %v", d.Changes, err)
	}
	d, err = s.DiffTrees(context.Background(), from, to, "missing", DiffOptions{MaxPatchBytes: 1, MaxFileBytes: 1})
	if err != nil || len(d.Changes) != 0 {
		t.Fatalf("diff of an absent prefix = %+v, %v", d, err)
	}
	if _, err := s.DiffTrees(context.Background(), "zz", to, "", DiffOptions{}); err == nil {
		t.Fatal("an invalid tree id was accepted")
	}
	if _, err := s.DiffTrees(context.Background(), strings.Repeat("f", 40), to, "", DiffOptions{}); !errors.Is(err, ErrObjectNotFound) {
		t.Fatalf("diff of a missing tree = %v", err)
	}
	if ChangeAdded.String() != "added" || ChangeKind(0).String() != "unknown" {
		t.Fatal("unexpected change kind names")
	}
}

// worktreeSource builds a non-bare repository with one commit on "main" and
// an uncommitted change in its working tree.
func worktreeSource(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	repo, err := git.PlainInitWithOptions(dir, &git.PlainInitOptions{InitOptions: git.InitOptions{DefaultBranch: plumbing.NewBranchReferenceName("main")}})
	if err != nil {
		t.Fatal(err)
	}
	wt, err := repo.Worktree()
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"README.md":                        "shared repo\n",
		"scenarios/demo/src/scenario.yaml": "id: demo\nnodes: []\n",
		"scenarios/demo/src/files/run.py":  "print('v1')\n",
	}
	for p, content := range files {
		full := filepath.Join(dir, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := wt.Add(p); err != nil {
			t.Fatal(err)
		}
	}
	sig := &object.Signature{Name: author.Name, Email: author.Email, When: author.When}
	commit, err := wt.Commit("initial", &git.CommitOptions{Author: sig, Committer: sig})
	if err != nil {
		t.Fatal(err)
	}
	// An uncommitted edit must never reach a replica.
	if err := os.WriteFile(filepath.Join(dir, "scenarios", "demo", "src", "files", "run.py"), []byte("print('dirty')\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir, commit.String()
}

// dirDigest fingerprints every file under root (path, mode, content).
func dirDigest(t *testing.T, root string) string {
	t.Helper()
	h := sha256.New()
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		info, err := d.Info()
		if err != nil {
			return err
		}
		_, _ = io.WriteString(h, rel+"\x00"+info.Mode().String()+"\x00")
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

// TestReplicateFromWorktreeCopiesCommittedStateOnly checks that a replica
// holds committed state only and leaves the source untouched.
func TestReplicateFromWorktreeCopiesCommittedStateOnly(t *testing.T) {
	src, head := worktreeSource(t)
	before := dirDigest(t, src)
	info, err := Inspect(t.Context(), src)
	if err != nil || info.Bare || info.Head != "main" || len(info.Branches) != 1 || info.Branches[0].Hash != head {
		t.Fatalf("Inspect = %+v, %v", info, err)
	}
	dest := filepath.Join(t.TempDir(), "private.git")
	report, err := Replicate(context.Background(), src, dest, []string{"main"}, ReplicationLimits{MaxObjects: 1000, MaxBytes: 1 << 20})
	if err != nil {
		t.Fatalf("Replicate: %v", err)
	}
	if len(report.Branches) != 1 || report.Branches[0].Hash != head || report.Objects == 0 || report.Bytes == 0 {
		t.Fatalf("report = %+v", report)
	}
	if dirDigest(t, src) != before {
		t.Fatal("the source repository changed")
	}
	// The replica stands on its own: remove the source and read everything.
	if err := os.RemoveAll(src); err != nil {
		t.Fatal(err)
	}
	s, err := Open(t.Context(), dest)
	if err != nil {
		t.Fatalf("Open(t.Context(), replica): %v", err)
	}
	defer func() { _ = s.Close() }()
	if h, err := s.Branch("main"); err != nil || h != head {
		t.Fatalf("replica main = %q, %v", h, err)
	}
	if hd, _ := s.Head(); hd != "main" {
		t.Fatalf("replica HEAD = %q", hd)
	}
	got := listing(t, s, head, "scenarios/demo/src")
	if strings.Join(got, "|") != "files/run.py:file:print('v1')\n|scenario.yaml:file:id: demo\nnodes: []\n" {
		t.Fatalf("replica listing = %v (the dirty working file must not appear)", got)
	}
	// Nothing of the source's configuration came along.
	for _, rel := range []string{"hooks/pre-commit", "config"} {
		data, _ := os.ReadFile(filepath.Join(dest, rel))
		if strings.Contains(string(data), "remote") || strings.Contains(string(data), "url") {
			t.Fatalf("%s carries source configuration: %q", rel, data)
		}
	}
}

// TestReplicateFromBareAndSharedHistory checks that only the selected
// branches are replicated and shared objects are copied once.
func TestReplicateFromBareAndSharedHistory(t *testing.T) {
	// A bare source with two branches sharing history.
	srcStore, src := newStoreAt(t)
	first := commitFiles(t, srcStore, "", "", map[string]string{"a": "1"})
	second := commitFiles(t, srcStore, first, "", map[string]string{"a": "2"})
	other := commitFiles(t, srcStore, first, "", map[string]string{"b": "3"})
	if err := srcStore.CreateBranch("main", second); err != nil {
		t.Fatal(err)
	}
	if err := srcStore.CreateBranch("feature", other); err != nil {
		t.Fatal(err)
	}
	if err := srcStore.CreateBranch("unused", first); err != nil {
		t.Fatal(err)
	}
	_ = srcStore.setHead("main")
	info, err := Inspect(t.Context(), src)
	if err != nil || !info.Bare || len(info.Branches) != 3 {
		t.Fatalf("Inspect(t.Context(), bare) = %+v, %v", info, err)
	}
	dest := filepath.Join(t.TempDir(), "r.git")
	report, err := Replicate(context.Background(), src, dest, []string{"main", "feature"}, ReplicationLimits{MaxObjects: 1000, MaxBytes: 1 << 20})
	if err != nil {
		t.Fatalf("Replicate: %v", err)
	}
	// 3 commits, 3 trees, 3 blobs: shared objects are copied once.
	if report.Objects != 9 {
		t.Fatalf("objects copied = %d, want 9", report.Objects)
	}
	s, err := Open(t.Context(), dest)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	refs, _ := s.Branches()
	if len(refs) != 2 || refs[0].Name != "feature" || refs[1].Name != "main" {
		t.Fatalf("replica branches = %+v (the unselected branch must not be copied)", refs)
	}
	if log, _ := s.Log(other, 10); len(log) != 2 {
		t.Fatalf("feature history = %d commits", len(log))
	}
}

// TestReplicateRefusesUnsupportedSources checks that every unsupported
// layout, a missing branch and an occupied destination are refused.
func TestReplicateRefusesUnsupportedSources(t *testing.T) {
	ctx := context.Background()
	limits := ReplicationLimits{MaxObjects: 1000, MaxBytes: 1 << 20}
	dest := func() string { return filepath.Join(t.TempDir(), "d.git") }

	if _, err := Replicate(ctx, filepath.Join(t.TempDir(), "missing"), dest(), []string{"main"}, limits); !errors.Is(err, ErrNotRepository) {
		t.Fatalf("missing source = %v", err)
	}
	if _, err := Replicate(ctx, t.TempDir(), dest(), []string{"main"}, limits); !errors.Is(err, ErrNotRepository) {
		t.Fatalf("plain directory = %v", err)
	}
	file := filepath.Join(t.TempDir(), "f")
	_ = os.WriteFile(file, []byte("x"), 0o600)
	if _, err := Replicate(ctx, file, dest(), []string{"main"}, limits); !errors.Is(err, ErrNotRepository) {
		t.Fatalf("regular file = %v", err)
	}
	if _, err := Replicate(ctx, t.TempDir(), dest(), nil, limits); err == nil {
		t.Fatal("no branches accepted")
	}

	// A .git file (linked worktree / submodule checkout).
	linked := t.TempDir()
	_ = os.WriteFile(filepath.Join(linked, ".git"), []byte("gitdir: /elsewhere\n"), 0o600)
	if _, err := Replicate(ctx, linked, dest(), []string{"main"}, limits); !errors.Is(err, ErrUnsupportedRepository) {
		t.Fatalf(".git file = %v", err)
	}

	for _, marker := range []string{"shallow", "objects/info/alternates", "commondir"} {
		src, _ := worktreeSource(t)
		p := filepath.Join(src, ".git", filepath.FromSlash(marker))
		_ = os.MkdirAll(filepath.Dir(p), 0o750)
		_ = os.WriteFile(p, []byte("x\n"), 0o600)
		if _, err := Replicate(ctx, src, dest(), []string{"main"}, limits); !errors.Is(err, ErrUnsupportedRepository) {
			t.Fatalf("%s = %v, want ErrUnsupportedRepository", marker, err)
		}
		if _, err := Inspect(t.Context(), src); !errors.Is(err, ErrUnsupportedRepository) {
			t.Fatalf("Inspect with %s = %v", marker, err)
		}
	}

	// A non-SHA-1 object format.
	src, _ := worktreeSource(t)
	cfgPath := filepath.Join(src, ".git", "config")
	_ = os.WriteFile(cfgPath, []byte("[core]\n\tbare = false\n\trepositoryformatversion = 1\n[extensions]\n\tobjectformat = sha256\n"), 0o600)
	if _, err := Replicate(ctx, src, dest(), []string{"main"}, limits); !errors.Is(err, ErrUnsupportedRepository) {
		t.Fatalf("sha256 = %v", err)
	}
	_ = os.WriteFile(cfgPath, []byte("[core]\n\tbare = false\n\trepositoryformatversion = 2\n"), 0o600)
	if _, err := Replicate(ctx, src, dest(), []string{"main"}, limits); !errors.Is(err, ErrUnsupportedRepository) {
		t.Fatalf("format version 2 = %v", err)
	}

	// A symlinked object store, or one symlinked object directory, reads
	// objects from outside the repository.
	for _, rel := range []string{"objects", "objects/pack"} {
		src, _ = worktreeSource(t)
		target := filepath.Join(src, ".git", filepath.FromSlash(rel))
		moved := filepath.Join(t.TempDir(), "elsewhere")
		if err := os.Rename(target, moved); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(moved, target); err != nil {
			t.Fatal(err)
		}
		if _, err := Replicate(ctx, src, dest(), []string{"main"}, limits); !errors.Is(err, ErrUnsupportedRepository) {
			t.Fatalf("symlinked %s = %v, want ErrUnsupportedRepository", rel, err)
		}
	}

	// A missing branch, and an occupied destination.
	src, _ = worktreeSource(t)
	if _, err := Replicate(ctx, src, dest(), []string{"nope"}, limits); !errors.Is(err, ErrRefNotFound) {
		t.Fatalf("missing branch = %v", err)
	}
	occupied := t.TempDir()
	if _, err := Replicate(ctx, src, occupied, []string{"main"}, limits); err == nil {
		t.Fatal("an existing destination was accepted")
	}
}

// TestReplicateLimitsCancellationAndIncompleteHistory checks that limits,
// cancellation and a missing object stop a replication and remove its
// destination.
func TestReplicateLimitsCancellationAndIncompleteHistory(t *testing.T) {
	src, _ := worktreeSource(t)
	dest := filepath.Join(t.TempDir(), "d.git")
	if _, err := Replicate(context.Background(), src, dest, []string{"main"}, ReplicationLimits{MaxObjects: 3, MaxBytes: 1 << 20}); !errors.Is(err, ErrLimitExceeded) {
		t.Fatalf("object limit = %v", err)
	}
	if _, err := os.Stat(dest); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("a failed replication left its destination behind")
	}
	if _, err := Replicate(context.Background(), src, dest, []string{"main"}, ReplicationLimits{MaxObjects: 1000, MaxBytes: 10}); !errors.Is(err, ErrLimitExceeded) {
		t.Fatalf("byte limit = %v", err)
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Replicate(cancelled, src, dest, []string{"main"}, ReplicationLimits{MaxObjects: 1000, MaxBytes: 1 << 20}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled = %v", err)
	}
	// Remove a loose blob from the source: its history is incomplete.
	objects := filepath.Join(src, ".git", "objects")
	var removed bool
	_ = filepath.WalkDir(objects, func(p string, d fs.DirEntry, err error) error {
		if err != nil || removed || d.IsDir() || len(filepath.Base(filepath.Dir(p))) != 2 {
			return err
		}
		h := filepath.Base(filepath.Dir(p)) + filepath.Base(p)
		obj, oerr := OpenSource(t.Context(), src)
		if oerr != nil {
			return oerr
		}
		defer func() { _ = obj.Close() }()
		if _, _, berr := obj.OpenBlob(h); berr == nil {
			removed = true
			return os.Remove(p)
		}
		return nil
	})
	if !removed {
		t.Fatal("no loose blob found to remove")
	}
	if _, err := Replicate(context.Background(), src, dest, []string{"main"}, ReplicationLimits{MaxObjects: 1000, MaxBytes: 1 << 20}); !errors.Is(err, ErrIncompleteHistory) {
		t.Fatalf("incomplete = %v", err)
	}
}

// TestOpenSourceListsCommittedTree checks that a source opened read-only
// lists its committed tree.
func TestOpenSourceListsCommittedTree(t *testing.T) {
	src, head := worktreeSource(t)
	s, err := OpenSource(t.Context(), src)
	if err != nil {
		t.Fatalf("OpenSource: %v", err)
	}
	defer func() { _ = s.Close() }()
	entries, err := s.ListTree(head, "")
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, e := range entries {
		paths = append(paths, e.Path)
	}
	sort.Strings(paths)
	if strings.Join(paths, ",") != "README.md,scenarios/demo/src/files/run.py,scenarios/demo/src/scenario.yaml" {
		t.Fatalf("paths = %v", paths)
	}
}

// TestDiffTreesDetectsRenamesOnlyWhenAsked checks that renames are paired
// only with detection on and a positive limit.
func TestDiffTreesDetectsRenamesOnlyWhenAsked(t *testing.T) {
	s := newStore(t)
	body := strings.Repeat("line of a scenario script\n", 20)
	c1 := commitFiles(t, s, "", "", map[string]string{"scenarios/a/src/run.py": body, "README.md": "r"})
	c2 := commitFiles(t, s, "", "", map[string]string{"scenarios/a/src/main.py": body + "one more line\n", "README.md": "r", "other/new.bin": "\x00\x01\x02"})
	t1, _ := s.TreeOf(c1)
	t2, _ := s.TreeOf(c2)
	plain, err := s.DiffTrees(context.Background(), t1, t2, "", DiffOptions{MaxPatchBytes: 1 << 20, MaxFileBytes: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	if len(plain.Changes) != 3 {
		t.Fatalf("without rename detection = %+v", plain.Changes)
	}
	renamed, err := s.DiffTrees(context.Background(), t1, t2, "", DiffOptions{MaxPatchBytes: 1 << 20, MaxFileBytes: 1 << 20, DetectRenames: true, RenameScore: 50, RenameLimit: 1000})
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, c := range renamed.Changes {
		kinds = append(kinds, c.Kind.String()+":"+c.FromPath+">"+c.Path)
	}
	want := []string{"added:>other/new.bin", "renamed:scenarios/a/src/run.py>scenarios/a/src/main.py"}
	if strings.Join(kinds, ",") != strings.Join(want, ",") {
		t.Fatalf("with rename detection = %v, want %v", kinds, want)
	}
	for _, c := range renamed.Changes {
		switch c.Path {
		case "other/new.bin":
			if c.Textual || c.Patch != "" {
				t.Fatalf("a binary file got a patch: %+v", c)
			}
		case "scenarios/a/src/main.py":
			if !c.Textual || !strings.Contains(c.Patch, "+one more line") || !strings.Contains(renamed.Patch, c.Patch) {
				t.Fatalf("the rename's own patch = %q", c.Patch)
			}
		}
	}
	// A zero limit leaves renames undetected, as the caller asked.
	off, err := s.DiffTrees(context.Background(), t1, t2, "", DiffOptions{MaxPatchBytes: 1 << 20, MaxFileBytes: 1 << 20, DetectRenames: true})
	if err != nil || len(off.Changes) != 3 {
		t.Fatalf("rename detection without a limit = %+v, %v", off.Changes, err)
	}
}

// TestChangeKindNames names every change kind.
func TestChangeKindNames(t *testing.T) {
	for k, want := range map[ChangeKind]string{ChangeAdded: "added", ChangeDeleted: "deleted", ChangeModified: "modified", ChangeRenamed: "renamed", 0: "unknown"} {
		if got := k.String(); got != want {
			t.Fatalf("%d.String() = %q, want %q", k, got, want)
		}
	}
}

// TestDiffTreesReportsTheContextsCancellation returns ctx's own error, not
// go-git's, so callers can match context.Canceled.
func TestDiffTreesReportsTheContextsCancellation(t *testing.T) {
	s := newStore(t)
	first := commitFiles(t, s, "", "s", map[string]string{"a.txt": "one\n"})
	second := commitFiles(t, s, first, "s", map[string]string{"a.txt": "two\n"})
	from, _ := s.TreeOf(first)
	to, _ := s.TreeOf(second)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.DiffTrees(ctx, from, to, "s", DiffOptions{MaxPatchBytes: 1 << 20, MaxFileBytes: 50}); !errors.Is(err, context.Canceled) {
		t.Fatalf("DiffTrees(cancelled) = %v, want context.Canceled", err)
	}
}
