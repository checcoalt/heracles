package gitstore

import (
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// commitAt records an empty commit on parents, hour hours after the first.
func commitAt(t *testing.T, s *Store, hour int, message string, parents ...string) string {
	t.Helper()
	tree, err := s.writeTree(nil)
	if err != nil {
		t.Fatal(err)
	}
	sig := author
	sig.When = author.When.Add(time.Duration(hour) * time.Hour)
	c, err := s.WriteCommit(tree, parents, sig, message)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// TestLogListsTheNewestFirst checks the commits a merge brings are listed by
// their time, not after the whole history of the first parent, and that those a
// published commit reaches are marked wherever they are.
func TestLogListsTheNewestFirst(t *testing.T) {
	s := newStore(t)
	root := commitAt(t, s, 0, "root")
	main := commitAt(t, s, 1, "main", root)
	side := commitAt(t, s, 2, "side", root)
	merge := commitAt(t, s, 3, "merge", main, side)
	log, _, err := s.Log(merge, []string{side}, 10)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range log {
		got = append(got, strings.TrimSpace(c.Message))
		if c.Published != (c.Hash == side || c.Hash == root) {
			t.Errorf("%s published = %v", strings.TrimSpace(c.Message), c.Published)
		}
	}
	if want := "merge side main root"; strings.Join(got, " ") != want {
		t.Fatalf("log = %v, want %s", got, want)
	}
}

// TestACommitsTextIsUTF8 checks a commit written in another encoding is
// described with text the API can send.
func TestACommitsTextIsUTF8(t *testing.T) {
	s := newStore(t)
	tree, err := s.writeTree(nil)
	if err != nil {
		t.Fatal(err)
	}
	hash, err := s.WriteCommit(tree, nil, Signature{Name: "Ren\xe9", Email: "ren\xe9@example.org", When: author.When}, "caf\xe9")
	if err != nil {
		t.Fatal(err)
	}
	c, err := s.Commit(hash)
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{c.Author.Name, c.Author.Email, c.Message} {
		if !utf8.ValidString(text) || !strings.Contains(text, "\uFFFD") {
			t.Errorf("%q is not the text with its other bytes replaced", text)
		}
	}
}

// numbers is n lines, one number each, counted from first.
func numbers(first, n int) []byte {
	var b strings.Builder
	for i := range n {
		fmt.Fprintln(&b, first+i)
	}
	return []byte(b.String())
}

// TestFilePatchOfARewrittenFileIsBounded checks two large files with no line
// in common are not compared to the end, which takes over 40 s.
func TestFilePatchOfARewrittenFileIsBounded(t *testing.T) {
	from, to := numbers(1_000_000, 90_000), numbers(2_000_000, 90_000)
	c := Change{Path: "data.csv", Kind: ChangeModified, FromMode: ModeRegular, ToMode: ModeRegular, FromSize: int64(len(from)), ToSize: int64(len(to))}
	start := time.Now()
	if _, err := FilePatch(c, from, to, PatchLimits{MaxFileBytes: 1 << 20, MaxPatchBytes: 1 << 20, Timeout: 100 * time.Millisecond}); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > 15*time.Second {
		t.Fatalf("the diff took %s", took)
	}
}

// TestInspectNamesOnlyAHeadThatExists checks a HEAD on a branch without
// commits, as in a repository pushed under another name, is no head.
func TestInspectNamesOnlyAHeadThatExists(t *testing.T) {
	s, path := newStoreAt(t)
	if err := s.CreateBranch("main", commitAt(t, s, 0, "root")); err != nil {
		t.Fatal(err)
	}
	info, err := Inspect(t.Context(), path)
	if err != nil || info.Head != "" || len(info.Branches) != 1 {
		t.Fatalf("Inspect = %+v, %v; want main and no head", info, err)
	}
}
