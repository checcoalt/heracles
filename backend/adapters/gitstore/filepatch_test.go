package gitstore

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// change is a's change from one content to another; nil is an absent side.
func change(from, to []byte) Change {
	c := Change{Path: "a", Kind: ChangeModified, FromSize: int64(len(from)), ToSize: int64(len(to))}
	if from != nil {
		c.FromMode, c.FromHash = ModeRegular, strings.Repeat("1", 40)
	}
	if to != nil {
		c.ToMode, c.ToHash = ModeRegular, strings.Repeat("2", 40)
	}
	return c
}

// TestFilePatch checks the patch of an edited, a new, a deleted, an empty and a
// Latin-1 file, and the reason given for each that has none.
func TestFilePatch(t *testing.T) {
	limits := PatchLimits{MaxFileBytes: 50, MaxPatchBytes: 200, Timeout: time.Second}
	link := change([]byte("x\n"), []byte("target"))
	link.ToMode = ModeSymlink
	noTime := limits
	noTime.Timeout = 0
	for name, tc := range map[string]struct {
		c        Change
		from, to string
		limits   PatchLimits
		want     []string
		noPatch  string
	}{
		"edited":           {change([]byte("one\ntwo\n"), []byte("one\n2\n")), "one\ntwo\n", "one\n2\n", limits, []string{"--- a/a", "+++ b/a", " one\n", "-two\n", "+2\n"}, ""},
		"new":              {change(nil, []byte("hello\n")), "", "hello\n", limits, []string{"new file mode 100644", "+hello\n"}, ""},
		"new and empty":    {change(nil, []byte{}), "", "", limits, []string{"new file mode 100644"}, ""},
		"deleted":          {change([]byte("bye\n"), nil), "bye\n", "", limits, []string{"deleted file mode 100644", "-bye\n"}, ""},
		"Latin-1":          {change([]byte("citt\xe0\n"), []byte("la citt\xe0\n")), "citt\xe0\n", "la citt\xe0\n", limits, []string{"+la citt\uFFFD\n"}, ""},
		"binary":           {change([]byte("a\x00b"), []byte("a\x00c")), "a\x00b", "a\x00c", limits, nil, PatchBinary},
		"a link":           {link, "x\n", "target", limits, nil, PatchBinary},
		"a file too large": {change([]byte(strings.Repeat("x", 51)), []byte("y")), "", "", limits, nil, PatchTooLarge},
		"a patch too large": {change([]byte(strings.Repeat("x\n", 25)), []byte(strings.Repeat("y\n", 25))),
			strings.Repeat("x\n", 25), strings.Repeat("y\n", 25), PatchLimits{MaxFileBytes: 50, MaxPatchBytes: 60, Timeout: time.Second}, nil, PatchTooLarge},
		"no time left": {change([]byte("1"), []byte("2")), "1", "2", noTime, nil, PatchTooLarge},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := FilePatch(tc.c, []byte(tc.from), []byte(tc.to), tc.limits)
			if err != nil {
				t.Fatal(err)
			}
			if got.NoPatch != tc.noPatch || (got.Patch == "") != (tc.want == nil) || !utf8.ValidString(got.Patch) {
				t.Fatalf("patch %q, no patch %q; want %q", got.Patch, got.NoPatch, tc.noPatch)
			}
			for _, want := range tc.want {
				if !strings.Contains(got.Patch, want) {
					t.Errorf("patch lacks %q:\n%s", want, got.Patch)
				}
			}
		})
	}
}
