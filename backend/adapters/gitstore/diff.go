package gitstore

import (
	"bytes"
	"context"
	"fmt"
	"sort"
	"strings"

	"heracles/backend/logging"

	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/utils/merkletrie"
)

// ChangeKind classifies one path's change between two trees.
type ChangeKind uint8

// The change kinds a tree diff reports.
const (
	// ChangeAdded is a path present only in the new tree.
	ChangeAdded ChangeKind = iota + 1
	// ChangeDeleted is a path present only in the old tree.
	ChangeDeleted
	// ChangeModified is a path whose content or mode differs.
	ChangeModified
	// ChangeRenamed is a path moved, possibly with edits, as rename
	// detection paired a deletion with an addition.
	ChangeRenamed
)

// String names the kind the way a change summary shows it.
func (k ChangeKind) String() string {
	switch k {
	case ChangeAdded:
		return "added"
	case ChangeDeleted:
		return "deleted"
	case ChangeModified:
		return "modified"
	case ChangeRenamed:
		return "renamed"
	default:
		return "unknown"
	}
}

// Change is one path's difference between two trees.
type Change struct {
	// Path is slash-separated, relative to the compared prefix; for a
	// rename, the new path.
	Path string
	// FromPath is a rename's old path; empty otherwise.
	FromPath string
	// Kind classifies the change.
	Kind ChangeKind
	// FromMode and ToMode are zero on the side the path is absent from.
	FromMode Mode
	ToMode   Mode
	// FromSize and ToSize are the blob sizes on each side.
	FromSize int64
	ToSize   int64
	// FromHash and ToHash are the blob ids on each side, empty where absent.
	FromHash string
	ToHash   string
	// Textual reports that Patch holds a unified diff for this path. It is
	// false for binary content, for a file over the size limit, for a
	// symlink or submodule, and for every change after the patch budget
	// ran out.
	Textual bool
	// Patch is this path's part of Diff.Patch, empty when not Textual.
	Patch string
}

// DiffOptions bounds the textual part of a diff.
type DiffOptions struct {
	// MaxPatchBytes caps the unified diff text as a whole; the summary is
	// always complete.
	MaxPatchBytes int64
	// MaxFileBytes is the largest blob that gets a textual diff.
	MaxFileBytes int64
	// DetectRenames pairs deletions with similar additions, as git does.
	DetectRenames bool
	// RenameScore is the minimum similarity, in percent, of a rename.
	RenameScore uint
	// RenameLimit bounds the files compared; zero disables rename detection.
	RenameLimit uint
}

// Diff is the outcome of DiffTrees.
type Diff struct {
	// Changes lists every differing path, sorted.
	Changes []Change
	// Patch is the unified diff of the textual changes, in Changes order.
	Patch string
	// Truncated reports that MaxPatchBytes stopped the patch before every
	// textual change was rendered.
	Truncated bool
}

// DiffTrees compares the subtrees at prefix of two root trees ("" for an
// empty tree) and renders a bounded unified diff; renames are detected only
// when opts asks for it. ctx cancels rename detection.
func (s *Store) DiffTrees(ctx context.Context, fromTree, toTree, prefix string, opts DiffOptions) (Diff, error) {
	from, err := s.rootSubtree(fromTree, prefix)
	if err != nil {
		return Diff{}, err
	}
	to, err := s.rootSubtree(toTree, prefix)
	if err != nil {
		return Diff{}, err
	}
	changes, err := object.DiffTreeWithOptions(ctx, from, to, treeDiffOptions(opts))
	// go-git reports cancellation with its own error; callers match ctx's
	if cerr := ctx.Err(); cerr != nil {
		return Diff{}, fmt.Errorf("diff trees: %w", cerr)
	}
	if err != nil {
		return Diff{}, fmt.Errorf("diff trees: %w", err)
	}
	sort.Slice(changes, func(i, j int) bool { return changeName(changes[i]) < changeName(changes[j]) })
	out, err := s.summarize(changes, opts)
	if err != nil {
		return Diff{}, err
	}
	if out.Truncated {
		logging.FromContext(ctx, s.log).Debug("diff patch truncated", "from", fromTree, "to", toTree, "max_patch_bytes", opts.MaxPatchBytes)
	}
	logging.Trace(ctx, s.log, "diffed trees", "from", fromTree, "to", toTree, "prefix", prefix, "changes", len(out.Changes), "truncated", out.Truncated)
	return out, nil
}

// summarize describes every change and renders the textual ones into one
// patch until opts.MaxPatchBytes runs out; later changes get no patch.
func (s *Store) summarize(changes object.Changes, opts DiffOptions) (Diff, error) {
	out := Diff{}
	var patch bytes.Buffer
	for _, ch := range changes {
		c, err := s.describeChange(ch)
		if err != nil {
			return Diff{}, err
		}
		if !out.Truncated && textCandidate(c, opts.MaxFileBytes) {
			text, binary, err := renderPatch(ch)
			if err != nil {
				return Diff{}, err
			}
			switch {
			case binary:
			case int64(patch.Len()+len(text)) > opts.MaxPatchBytes:
				out.Truncated = true
			default:
				patch.WriteString(text)
				c.Textual, c.Patch = true, text
			}
		}
		out.Changes = append(out.Changes, c)
	}
	out.Patch = patch.String()
	return out, nil
}

// treeDiffOptions maps opts onto go-git's, renames only when asked and bounded.
func treeDiffOptions(opts DiffOptions) *object.DiffTreeOptions {
	if opts.DetectRenames && opts.RenameLimit > 0 {
		return &object.DiffTreeOptions{DetectRenames: true, RenameScore: opts.RenameScore, RenameLimit: opts.RenameLimit}
	}
	return &object.DiffTreeOptions{}
}

// rootSubtree returns the tree at prefix of root tree hash, nil for an
// empty root or an absent prefix.
func (s *Store) rootSubtree(hash, prefix string) (*object.Tree, error) {
	if hash == "" {
		return nil, nil
	}
	root, err := s.treeObject(hash)
	if err != nil {
		return nil, err
	}
	return subtreeOf(root, prefix)
}

// changeName is the path a change is sorted and reported under: the new
// path when there is one, so a rename sorts where it now lives.
func changeName(ch *object.Change) string {
	if ch.To.Name != "" {
		return ch.To.Name
	}
	return ch.From.Name
}

// describeChange summarizes one go-git change.
func (s *Store) describeChange(ch *object.Change) (Change, error) {
	action, err := ch.Action()
	if err != nil {
		return Change{}, fmt.Errorf("diff trees: %w", err)
	}
	c := Change{Path: changeName(ch)}
	switch {
	case action == merkletrie.Insert:
		c.Kind = ChangeAdded
	case action == merkletrie.Delete:
		c.Kind = ChangeDeleted
	case ch.From.Name != ch.To.Name:
		c.Kind, c.FromPath = ChangeRenamed, ch.From.Name
	default:
		c.Kind = ChangeModified
	}
	if ch.From.Name != "" {
		c.FromMode = toMode(ch.From.TreeEntry.Mode)
		c.FromHash = ch.From.TreeEntry.Hash.String()
		if c.FromSize, err = s.entrySize(ch.From.TreeEntry); err != nil {
			return Change{}, err
		}
	}
	if ch.To.Name != "" {
		c.ToMode = toMode(ch.To.TreeEntry.Mode)
		c.ToHash = ch.To.TreeEntry.Hash.String()
		if c.ToSize, err = s.entrySize(ch.To.TreeEntry); err != nil {
			return Change{}, err
		}
	}
	return c, nil
}

// entrySize is the blob size behind a tree entry; zero for a submodule.
func (s *Store) entrySize(e object.TreeEntry) (int64, error) {
	if e.Mode == filemode.Submodule {
		return 0, nil
	}
	return s.blobSize(e.Hash)
}

// textCandidate reports whether a change may get a textual diff: both sides
// are regular files within the size limit.
func textCandidate(c Change, maxFileBytes int64) bool {
	regular := func(m Mode) bool { return m == 0 || m == ModeRegular || m == ModeExecutable }
	if !regular(c.FromMode) || !regular(c.ToMode) {
		return false
	}
	return c.FromSize <= maxFileBytes && c.ToSize <= maxFileBytes
}

// patchText is a rendered patch with bytes that are not UTF-8 replaced: it is
// shown, never applied.
func patchText(buf bytes.Buffer) string {
	return strings.ToValidUTF8(buf.String(), "\uFFFD")
}

// renderPatch renders one change as unified diff text, or reports that
// go-git classified either side as binary.
func renderPatch(ch *object.Change) (string, bool, error) {
	p, err := ch.Patch()
	if err != nil {
		return "", false, fmt.Errorf("render diff of %q: %w", changeName(ch), err)
	}
	for _, fp := range p.FilePatches() {
		if fp.IsBinary() {
			return "", true, nil
		}
	}
	var buf bytes.Buffer
	if err := p.Encode(&buf); err != nil {
		return "", false, fmt.Errorf("render diff of %q: %w", changeName(ch), err)
	}
	return patchText(buf), false, nil
}
