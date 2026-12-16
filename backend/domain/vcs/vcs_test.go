package vcs

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"heracles/backend/adapters/gitstore"
)

// branchMax is the branch-name limit the tests validate against.
const branchMax = 200

// TestValidateBranchName checks git's branch rules, the refs/ prefix and
// the length limit, each refusal wrapping ErrInvalidBranchName.
func TestValidateBranchName(t *testing.T) {
	cases := []struct {
		name   string
		branch string
		valid  bool
	}{
		{"simple", "main", true},
		{"nested", "feature/water-plant", true},
		{"dots inside", "exp_2026.10", true},
		{"lower-case head", "head", true},
		{"at the length limit", strings.Repeat("n", branchMax), true},
		{"component ending in a dot", "a./b", true},
		{"empty", "", false},
		{"over the length limit", strings.Repeat("n", branchMax+1), false},
		{"lone at sign", "@", false},
		{"HEAD", "HEAD", false},
		{"leading dash", "-x", false},
		{"refs prefix", "refs/heads/x", false},
		{"leading slash", "/lead", false},
		{"trailing slash", "trail/", false},
		{"trailing dot", "end.", false},
		{"double slash", "a//b", false},
		{"double dot", "a..b", false},
		{"at-brace", "a@{b", false},
		{"space", "has space", false},
		{"tilde", "tilde~", false},
		{"caret", "caret^", false},
		{"colon", "colon:", false},
		{"question mark", "quest?", false},
		{"star", "star*", false},
		{"open bracket", "brack[", false},
		{"backslash", "back\\slash", false},
		{"control character", "ctrl\x01", false},
		{"DEL", "del\x7f", false},
		{"leading dot", ".hidden", false},
		{"component with a leading dot", "a/.b", false},
		{"lock suffix", "x.lock", false},
		{"component with a lock suffix", "a/b.lock/c", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateBranchName(tc.branch, branchMax)
			if tc.valid != (err == nil) || (err != nil && !errors.Is(err, ErrInvalidBranchName)) {
				t.Fatalf("ValidateBranchName(%q) = %v, want valid %v", tc.branch, err, tc.valid)
			}
		})
	}
}

// TestValidateScenarioPath checks the root and clean relative paths pass,
// and every refusal wraps ErrInvalidScenarioPath.
func TestValidateScenarioPath(t *testing.T) {
	cases := []struct {
		name  string
		path  string
		valid bool
	}{
		{"root", RootScenarioPath, true},
		{"nested", "scenarios/water-plant", true},
		{"one component", "lab", true},
		{"punctuation", "a/b/c-d_e.f", true},
		{"component at the length limit", strings.Repeat("c", maxComponentLen), true},
		{"empty is not the root", "", false},
		{"absolute", "/abs", false},
		{"trailing slash", "trail/", false},
		{"double slash", "a//b", false},
		{"leading dot segment", "./a", false},
		{"inner dot-dot", "a/../b", false},
		{"inner dot", "a/./b", false},
		{"dot slash", "./", false},
		{"dot-dot", "..", false},
		{"leading .git", ".git/x", false},
		{"trailing .git", "a/.git", false},
		{".git in upper case", "a/.GIT", false},
		{".git short name", "a/GIT~1", false},
		{"reserved device", "con/x", false},
		{"reserved device with extension", "a/nul.txt", false},
		{"trailing dot", "dot./x", false},
		{"trailing space", "space /x", false},
		{"colon", "bad:name", false},
		{"backslash", "x\\y", false},
		{"question mark", "q?", false},
		{"invalid UTF-8", "lab/\xfe", false},
		{"component over the length limit", strings.Repeat("c", maxComponentLen+1), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateScenarioPath(tc.path)
			if tc.valid != (err == nil) || (err != nil && !errors.Is(err, ErrInvalidScenarioPath)) {
				t.Fatalf("ValidateScenarioPath(%q) = %v, want valid %v", tc.path, err, tc.valid)
			}
		})
	}
}

// TestSrcPrefix checks the root and a nested scenario's src/ prefix.
func TestSrcPrefix(t *testing.T) {
	for scenarioPath, want := range map[string]string{RootScenarioPath: "src", "scenarios/plant": "scenarios/plant/src"} {
		if got := SrcPrefix(scenarioPath); got != want {
			t.Errorf("SrcPrefix(%q) = %q, want %q", scenarioPath, got, want)
		}
	}
}

// TestInScenario checks the root holds everything and a nested scenario
// only what lies under its own directory.
func TestInScenario(t *testing.T) {
	cases := []struct {
		name     string
		scenario string
		path     string
		want     bool
	}{
		{"root holds a top-level file", RootScenarioPath, "README.md", true},
		{"root holds another scenario", RootScenarioPath, "scenarios/other/src/scenario.yaml", true},
		{"own sources", "scenarios/plant", "scenarios/plant/src/scenario.yaml", true},
		{"own directory file", "scenarios/plant", "scenarios/plant/README.md", true},
		{"the directory itself", "scenarios/plant", "scenarios/plant", false},
		{"sibling sharing the prefix", "scenarios/plant", "scenarios/plant2/src/x", false},
		{"outside file", "scenarios/plant", "README.md", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := InScenario(tc.scenario, tc.path); got != tc.want {
				t.Fatalf("InScenario(%q, %q) = %v, want %v", tc.scenario, tc.path, got, tc.want)
			}
		})
	}
}

// limits is a small bound for the portability tests.
var limits = SubtreeLimits{MaxFiles: 10, MaxFileBytes: 100, MaxTotalBytes: 500, MaxPathBytes: 64}

// regular is a regular file entry of the given size.
func regular(path string, size int64) TreeEntry {
	return TreeEntry{Path: path, Mode: ModeRegular, Size: size}
}

// TestCheckPortabilityAccepts checks a portable tree, an empty one and one
// exactly at every limit pass.
func TestCheckPortabilityAccepts(t *testing.T) {
	// MaxFiles entries, one at MaxFileBytes with a MaxPathBytes path, MaxTotalBytes in all
	atLimits := []TreeEntry{regular(strings.Repeat("p", limits.MaxPathBytes), limits.MaxFileBytes)}
	for i := range limits.MaxFiles - 2 {
		atLimits = append(atLimits, regular("f"+strings.Repeat("x", i), 50))
	}
	atLimits = append(atLimits, regular("empty", 0))
	cases := map[string][]TreeEntry{
		"portable tree": {
			regular("scenario.yaml", 10),
			{Path: "files/run.sh", Mode: ModeExecutable, Size: 20},
			regular("files/plc/pid.py", 30),
			regular("files/plc/PID.md", 5),
		},
		"empty tree":       nil,
		"at every limit":   atLimits,
		"non-ASCII UTF-8":  {regular("files/caf\u00e9.txt", 1)},
		"same file prefix": {regular("files/a", 1), regular("files/ab", 1)},
	}
	for name, entries := range cases {
		t.Run(name, func(t *testing.T) {
			if err := CheckPortability(entries, limits); err != nil {
				t.Fatalf("CheckPortability = %v", err)
			}
		})
	}
}

// TestCheckPortabilityRefuses checks each refusal wraps
// ErrUnsupportedContent and names its reason, and only the configured
// bounds also wrap ErrLimitExceeded.
func TestCheckPortabilityRefuses(t *testing.T) {
	many := make([]TreeEntry, limits.MaxFiles+1)
	for i := range many {
		many[i] = regular("f"+strings.Repeat("x", i), 0)
	}
	nfc, nfd := "caf\u00e9.txt", "cafe\u0301.txt"
	cases := []struct {
		name    string
		entries []TreeEntry
		reason  string
		limit   bool
	}{
		{"too many files", many, "files exceed", true},
		{"file too large", []TreeEntry{regular("x", 101)}, "byte limit", true},
		{"total too large", []TreeEntry{regular("a", 100), regular("b", 100), regular("c", 100), regular("d", 100), regular("e", 100), regular("f", 1)}, "subtree exceeds", true},
		{"path too long", []TreeEntry{regular(strings.Repeat("a", limits.MaxPathBytes+1), 0)}, "longer than 64 bytes", true},
		{"symlink", []TreeEntry{{Path: "link", Mode: ModeSymlink}}, "symbolic link", false},
		{"submodule", []TreeEntry{{Path: "mod", Mode: ModeSubmodule}}, "submodule", false},
		{"unknown mode", []TreeEntry{{Path: "x", Mode: 0}}, "unsupported mode", false},
		{"case collision", []TreeEntry{regular("Files/a.py", 0), regular("files/A.py", 0)}, "differ only by case", false},
		{"normalization collision", []TreeEntry{regular(nfc, 0), regular(nfd, 0)}, "Unicode normalization", false},
		{"file then directory", []TreeEntry{regular("files/A", 0), regular("files/a/run.py", 0)}, "file and a directory", false},
		{"directory then file", []TreeEntry{regular("files/a/run.py", 0), regular("files/A", 0)}, "file and a directory", false},
		{"directory case", []TreeEntry{regular("Files/a.txt", 0), regular("files/b.txt", 0)}, "differ only by case", false},
		{"nested directory case", []TreeEntry{regular("files/plc/a.py", 0), regular("files/PLC/b.py", 0)}, "differ only by case", false},
		{"unclean path", []TreeEntry{regular("a/../b", 0)}, "clean slash path", false},
		{"leading dot-dot", []TreeEntry{regular("../b", 0)}, ". or .. components", false},
		{".git component", []TreeEntry{regular(".git/config", 0)}, ".git component", false},
		{".git in mixed case", []TreeEntry{regular("a/.Git/config", 0)}, ".git component", false},
		{".git short name", []TreeEntry{regular("GIT~1/config", 0)}, ".git component", false},
		{"reserved device name", []TreeEntry{regular("files/aux", 0)}, "reserved device name", false},
		{"trailing dot", []TreeEntry{regular("files/x.", 0)}, "ends with a dot", false},
		{"colon", []TreeEntry{regular("files/a:b", 0)}, "contains ':'", false},
		{"invalid UTF-8", []TreeEntry{regular("files/bad\xff.py", 0)}, "not valid UTF-8", false},
		{"absolute", []TreeEntry{regular("/etc/passwd", 0)}, "relative", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := CheckPortability(tc.entries, limits)
			if !errors.Is(err, ErrUnsupportedContent) || !strings.Contains(err.Error(), tc.reason) {
				t.Fatalf("err = %v, want ErrUnsupportedContent naming %q", err, tc.reason)
			}
			if got := errors.Is(err, ErrLimitExceeded); got != tc.limit {
				t.Fatalf("errors.Is(err, ErrLimitExceeded) = %v, want %v", got, tc.limit)
			}
		})
	}
}

// TestCheckPortabilityAgreesWithHashTree checks that every .git spelling
// the tree builder refuses is refused by the portability check first.
func TestCheckPortabilityAgreesWithHashTree(t *testing.T) {
	for _, p := range []string{"GIT~1/config", "git~1", "a/.git/x", ".GIT", ".git./x", ".git /x"} {
		entries := []TreeEntry{{Path: p, Mode: ModeRegular, Hash: emptyBlob}}
		if CheckPortability(entries, limits) != nil {
			continue
		}
		if _, err := HashTree(ToFileSpecs(entries)); err != nil {
			t.Errorf("%q passes CheckPortability but HashTree fails: %v", p, err)
		}
	}
}

// TestIsLFSPointer checks a pointer is recognised and ordinary content is
// not.
func TestIsLFSPointer(t *testing.T) {
	cases := map[string]struct {
		head []byte
		want bool
	}{
		"pointer":         {[]byte("version https://git-lfs.github.com/spec/v1\noid sha256:abc\n"), true},
		"ordinary source": {[]byte("print('hello')\n"), false},
		"empty":           {nil, false},
		"truncated":       {lfsPointerPrefix[:10], false},
	}
	for name, tc := range cases {
		if got := IsLFSPointer(tc.head); got != tc.want {
			t.Errorf("%s: IsLFSPointer = %v, want %v", name, got, tc.want)
		}
	}
	if len(lfsPointerPrefix) > LFSProbeBytes {
		t.Errorf("LFSProbeBytes %d is shorter than the pointer prefix", LFSProbeBytes)
	}
}

// TestScenarioPaths checks the root comes first, invalid and nested
// scenarios are left out, and the rest keep listing order.
func TestScenarioPaths(t *testing.T) {
	entries := []TreeEntry{
		{Path: "README.md"},
		{Path: "scenarios/a/src/scenario.yaml"},
		{Path: "scenarios/a/src/files/x.py"},
		{Path: "lab/b/src/scenario.yaml"},
		{Path: "src/scenario.yaml"},
		{Path: "src/files/run.py"},
		{Path: "bad:dir/src/scenario.yaml"},
	}
	cases := []struct {
		name    string
		entries []TreeEntry
		want    []string
	}{
		{"root first, invalid left out", entries, []string{".", "scenarios/a", "lab/b"}},
		{"no root", entries[1:4], []string{"scenarios/a", "lab/b"}},
		{"descriptor outside src ignored", []TreeEntry{{Path: "src/scenario.yaml"}, {Path: "docs/scenario.yaml"}}, []string{"."}},
		{"none", []TreeEntry{{Path: "README.md"}}, nil},
		{"nested in a scenario's src", []TreeEntry{{Path: "a/src/scenario.yaml"}, {Path: "a/src/b/src/scenario.yaml"}}, []string{"a"}},
		{"nested in the root's src", []TreeEntry{{Path: "src/scenario.yaml"}, {Path: "src/x/src/scenario.yaml"}}, []string{"."}},
		{"sibling outside src kept", []TreeEntry{{Path: "a/src/scenario.yaml"}, {Path: "a/b/src/scenario.yaml"}}, []string{"a", "a/b"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ScenarioPaths(tc.entries); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("ScenarioPaths = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestCompare checks added, modified (content or mode) and deleted paths,
// sorted by path and carrying both sides' details.
func TestCompare(t *testing.T) {
	committed := []TreeEntry{
		{Path: "same.txt", Mode: ModeRegular, Hash: "h1", Size: 1},
		{Path: "edited.txt", Mode: ModeRegular, Hash: "h2", Size: 2},
		{Path: "chmod.sh", Mode: ModeRegular, Hash: "h3", Size: 3},
		{Path: "gone.txt", Mode: ModeRegular, Hash: "h4", Size: 4},
	}
	working := []WorkingFile{
		{Path: "same.txt", Mode: ModeRegular, Hash: "h1", Size: 1},
		{Path: "edited.txt", Mode: ModeRegular, Hash: "h2b", Size: 5},
		{Path: "chmod.sh", Mode: ModeExecutable, Hash: "h3", Size: 3},
		{Path: "new.txt", Mode: ModeRegular, Hash: "h5", Size: 6},
	}
	want := []Change{
		{Path: "chmod.sh", Kind: ChangeModified, FromMode: ModeRegular, ToMode: ModeExecutable, FromHash: "h3", ToHash: "h3", FromSize: 3, ToSize: 3},
		{Path: "edited.txt", Kind: ChangeModified, FromMode: ModeRegular, ToMode: ModeRegular, FromHash: "h2", ToHash: "h2b", FromSize: 2, ToSize: 5},
		{Path: "gone.txt", Kind: ChangeDeleted, FromMode: ModeRegular, FromHash: "h4", FromSize: 4},
		{Path: "new.txt", Kind: ChangeAdded, ToMode: ModeRegular, ToHash: "h5", ToSize: 6},
	}
	if got := Compare(working, committed); !reflect.DeepEqual(got, want) {
		t.Fatalf("Compare = %+v\nwant %+v", got, want)
	}
	if got := Compare(working, working); len(got) != 0 {
		t.Fatalf("identical trees: Compare = %+v", got)
	}
	if got := Compare(nil, nil); len(got) != 0 {
		t.Fatalf("empty trees: Compare = %+v", got)
	}
}

// TestToFileSpecs checks each working file becomes a spec with its path,
// mode and hash, in order.
func TestToFileSpecs(t *testing.T) {
	working := []WorkingFile{{Path: "a", Mode: ModeRegular, Hash: "h1", Size: 9}, {Path: "b", Mode: ModeExecutable, Hash: "h2"}}
	want := []FileSpec{{Path: "a", Mode: ModeRegular, Hash: "h1"}, {Path: "b", Mode: ModeExecutable, Hash: "h2"}}
	if got := ToFileSpecs(working); !reflect.DeepEqual(got, want) {
		t.Fatalf("ToFileSpecs = %+v, want %+v", got, want)
	}
	if got := ToFileSpecs(nil); len(got) != 0 {
		t.Fatalf("ToFileSpecs(nil) = %+v", got)
	}
}

// TestResolveAuthor checks explicit, configured and missing authors, and
// that a value able to break the commit header is refused.
func TestResolveAuthor(t *testing.T) {
	configured := Author{Name: "Cfg", Email: "cfg@example.org"}
	cases := []struct {
		name                 string
		explicit, configured Author
		want                 Author
		err                  error
	}{
		{"explicit wins, trimmed", Author{Name: " Me ", Email: "me@example.org "}, configured, Author{Name: "Me", Email: "me@example.org"}, nil},
		{"explicit without configuration", Author{Name: "Me", Email: "me@example.org"}, Author{}, Author{Name: "Me", Email: "me@example.org"}, nil},
		{"configured when explicit is empty", Author{}, configured, configured, nil},
		{"blank explicit is empty", Author{Name: " ", Email: "\t"}, Author{Name: " Cfg ", Email: "cfg@example.org"}, configured, nil},
		{"explicit name only", Author{Name: "only name"}, configured, Author{}, ErrAuthorRequired},
		{"explicit email only", Author{Email: "me@example.org"}, configured, Author{}, ErrAuthorRequired},
		{"partial configured", Author{}, Author{Name: "x"}, Author{}, ErrAuthorRequired},
		{"nothing", Author{}, Author{}, Author{}, ErrAuthorRequired},
		{"newline in name", Author{Name: "Me\ncommitter Evil", Email: "me@example.org"}, configured, Author{}, ErrInvalidAuthor},
		{"bracket in email", Author{Name: "Me", Email: "me@example.org> x"}, configured, Author{}, ErrInvalidAuthor},
		{"bracket in name", Author{Name: "Me <x", Email: "me@example.org"}, configured, Author{}, ErrInvalidAuthor},
		{"control character in configured", Author{}, Author{Name: "Cfg\x00", Email: "cfg@example.org"}, Author{}, ErrInvalidAuthor},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ResolveAuthor(tc.explicit, tc.configured)
			if !errors.Is(err, tc.err) || got != tc.want {
				t.Fatalf("ResolveAuthor = %+v, %v; want %+v, %v", got, err, tc.want, tc.err)
			}
		})
	}
}

// emptyBlob is git's id of the empty blob.
const emptyBlob = "e69de29bb2d1d6434b8b29ae775ad8c2e48c5391"

// TestHashBlobMatchesGit checks blob ids against git hash-object, and that
// a reader shorter than the declared size is refused.
func TestHashBlobMatchesGit(t *testing.T) {
	for content, want := range map[string]string{"": emptyBlob, "hello\n": "ce013625030ba8dba906f756967f9e9ca394464a"} {
		if h, err := HashBlob(strings.NewReader(content), int64(len(content))); err != nil || h != want {
			t.Errorf("HashBlob(%q) = %q, %v; want %q", content, h, err, want)
		}
	}
	if _, err := HashBlob(strings.NewReader("short"), 10); err == nil {
		t.Error("HashBlob accepted a reader shorter than its size")
	}
}

// TestHashTreeMatchesGit checks the empty tree and a one-file tree against
// git mktree's ids, and that a dot-dot path is refused.
func TestHashTreeMatchesGit(t *testing.T) {
	if h, err := HashTree(nil); err != nil || h != gitstore.EmptyTreeHash {
		t.Fatalf("HashTree(nil) = %q, %v", h, err)
	}
	h, err := HashTree([]FileSpec{{Path: "a.txt", Mode: ModeRegular, Hash: emptyBlob}})
	if err != nil || h != "65a457425a679cbe9adf0d2741785d3ceabb44a7" {
		t.Fatalf("HashTree(a.txt) = %q, %v", h, err)
	}
	if _, err := HashTree([]FileSpec{{Path: "../a", Mode: ModeRegular, Hash: emptyBlob}}); err == nil {
		t.Fatal("HashTree accepted a dot-dot path")
	}
}

// TestNewIgnoreMatcher checks a committed rule ignores its pattern only.
func TestNewIgnoreMatcher(t *testing.T) {
	m := NewIgnoreMatcher([]IgnoreFile{{Path: ".gitignore", Content: []byte("*.log\n")}})
	if !m.Match("src/run.log", false) || m.Match("src/run.py", false) {
		t.Fatal("ignore rules not applied")
	}
}

// fakeStore records the moves applied and whether it was closed.
type fakeStore struct {
	Store
	moves  []RefMove
	err    error
	closed bool
}

// ApplyRefMoves records moves and returns the scripted error.
func (s *fakeStore) ApplyRefMoves(moves []RefMove) error { s.moves = moves; return s.err }

// Close records the close.
func (s *fakeStore) Close() error { s.closed = true; return nil }

// fakeStores opens store, or fails with err.
type fakeStores struct {
	store *fakeStore
	err   error
	path  string
	ctx   context.Context
}

// Open records ctx and path and returns the fake store.
func (o *fakeStores) Open(ctx context.Context, path string) (Store, error) {
	o.ctx, o.path = ctx, path
	if o.err != nil {
		return nil, o.err
	}
	return o.store, nil
}

// ctxMarker tags a test context so its identity can be checked.
type ctxMarker struct{}

// TestApplyRefMovesAt checks the store at path, opened with the caller's
// context, receives the moves and is closed whatever the outcome, and that
// open and move failures are returned.
func TestApplyRefMovesAt(t *testing.T) {
	moves := []RefMove{{Branch: "main", From: "a", To: "b"}}
	cases := []struct {
		name    string
		stores  *fakeStores
		wantErr error
	}{
		{"moves applied", &fakeStores{store: &fakeStore{}}, nil},
		{"move refused", &fakeStores{store: &fakeStore{err: ErrRefChanged}}, ErrRefChanged},
		{"open fails", &fakeStores{err: ErrNotRepository}, ErrNotRepository},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.WithValue(t.Context(), ctxMarker{}, tc.name)
			err := ApplyRefMovesAt(ctx, tc.stores, "/repo", moves)
			if !errors.Is(err, tc.wantErr) || tc.stores.path != "/repo" {
				t.Fatalf("ApplyRefMovesAt = %v at %q, want %v at /repo", err, tc.stores.path, tc.wantErr)
			}
			if tc.stores.ctx != ctx {
				t.Fatal("the store was not opened with the caller's context")
			}
			if s := tc.stores.store; s != nil && (!reflect.DeepEqual(s.moves, moves) || !s.closed) {
				t.Fatalf("store = %+v, want the moves applied and closed", s)
			}
		})
	}
}

// TestClassify checks every relation kind, capped counts included.
func TestClassify(t *testing.T) {
	cases := map[string]struct {
		r    Relation
		want RelationKind
	}{
		"same":            {Relation{}, RelationSame},
		"ahead":           {Relation{AOnly: 2}, RelationAhead},
		"behind":          {Relation{BOnly: 1}, RelationBehind},
		"diverged":        {Relation{AOnly: 1, BOnly: 3}, RelationDiverged},
		"diverged capped": {Relation{AOnly: 5, AOnlyCapped: true, BOnly: 5, BOnlyCapped: true}, RelationDiverged},
	}
	for name, tc := range cases {
		if got := Classify(tc.r); got != tc.want {
			t.Errorf("%s: Classify(%+v) = %v, want %v", name, tc.r, got, tc.want)
		}
	}
}

// TestRemoteRefName checks the remote-tracking name is remote/branch.
func TestRemoteRefName(t *testing.T) {
	for _, tc := range []struct{ remote, branch, want string }{
		{PublicationRemote, "feature/x", "publication/feature/x"},
		{BaseRemote, "main", "base/main"},
	} {
		if got := RemoteRefName(tc.remote, tc.branch); got != tc.want {
			t.Errorf("RemoteRefName(%q, %q) = %q, want %q", tc.remote, tc.branch, got, tc.want)
		}
	}
}

// TestRemoteFreshness checks every freshness value and the stale boundary.
func TestRemoteFreshness(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	const staleAfter = 15 * time.Minute
	cases := []struct {
		name     string
		verified time.Time
		failed   bool
		want     Freshness
	}{
		{"never verified", time.Time{}, false, FreshnessUnknown},
		{"never verified, attempt failed", time.Time{}, true, FreshnessUnverifiable},
		{"recent", now.Add(-time.Minute), false, FreshnessCurrent},
		{"exactly at the threshold", now.Add(-staleAfter), false, FreshnessCurrent},
		{"just past the threshold", now.Add(-staleAfter - time.Nanosecond), false, FreshnessStale},
		{"old", now.Add(-time.Hour), false, FreshnessStale},
		{"recent, last attempt failed", now.Add(-time.Minute), true, FreshnessUnverifiable},
	}
	for _, tc := range cases {
		if got := RemoteFreshness(tc.verified, tc.failed, now, staleAfter); got != tc.want {
			t.Errorf("%s: RemoteFreshness = %v, want %v", tc.name, got, tc.want)
		}
	}
}
