package gitstore

import (
	"context"
	"io"
	"strings"
	"testing"
	"unicode/utf8"
)

// TestFilePatchMatchesDiffTrees renders each change of a tree diff again
// from the two contents alone: the text must be the tree diff's, and the
// same changes must stay without a text.
func TestFilePatchMatchesDiffTrees(t *testing.T) {
	s := newStore(t)
	first := commitFiles(t, s, "", "s", map[string]string{
		"edit.txt": "line one\nline two\n", "latin.txt": "citt\xe0\n", "gone.txt": "bye\n", "bin.dat": "a\x00b",
		"big.txt": strings.Repeat("x", 100),
	})
	second := commitFiles(t, s, first, "s", map[string]string{
		"edit.txt": "line one\nline 2\n", "latin.txt": "la citt\xe0\n", "new.txt": "hello\n", "bin.dat": "a\x00c",
		"big.txt": strings.Repeat("y", 100),
	})
	from, _ := s.TreeOf(first)
	to, _ := s.TreeOf(second)
	opts := DiffOptions{MaxPatchBytes: 1 << 20, MaxFileBytes: 50}
	d, err := s.DiffTrees(context.Background(), from, to, "s", opts)
	if err != nil {
		t.Fatalf("DiffTrees: %v", err)
	}
	if !utf8.ValidString(d.Patch) || !strings.Contains(d.Patch, "+la citt\uFFFD") {
		t.Errorf("patch of a Latin-1 file = %q", d.Patch)
	}
	for _, want := range d.Changes {
		bare := want
		bare.Textual, bare.Patch = false, ""
		got, err := FilePatch(bare, readBlob(t, s, want.FromHash), readBlob(t, s, want.ToHash), opts.MaxFileBytes)
		if err != nil {
			t.Fatalf("FilePatch(%s): %v", want.Path, err)
		}
		if got.Textual != want.Textual || got.Patch != want.Patch {
			t.Errorf("%s: got textual %v %q, want %v %q", want.Path, got.Textual, got.Patch, want.Textual, want.Patch)
		}
	}
}

// readBlob reads a blob's content; nil for an absent side.
func readBlob(t *testing.T, s *Store, hash string) []byte {
	t.Helper()
	if hash == "" {
		return nil
	}
	r, _, err := s.OpenBlob(hash)
	if err != nil {
		t.Fatalf("OpenBlob: %v", err)
	}
	defer func() { _ = r.Close() }()
	b, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("read blob: %v", err)
	}
	return b
}
