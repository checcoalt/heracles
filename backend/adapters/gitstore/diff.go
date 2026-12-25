package gitstore

import (
	"context"
	"fmt"

	"heracles/backend/logging"

	"github.com/go-git/go-git/v5/plumbing/object"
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
	default:
		return "unknown"
	}
}

// Change is one path's difference between two trees.
type Change struct {
	// Path is slash-separated, relative to the compared directory.
	Path string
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
	// Patch is the path's unified diff, once FilePatch filled it.
	Patch string
	// NoPatch is why FilePatch left Patch empty: PatchBinary or
	// PatchTooLarge.
	NoPatch string
}

// The reasons a Change has no Patch.
const (
	// PatchBinary is a side that is not text.
	PatchBinary = "binary"
	// PatchTooLarge is a file, or a patch, over the limits, or one that
	// takes too long to compute.
	PatchTooLarge = "too-large"
)

// ChangedFiles counts the paths that differ between two root trees.
func (s *Store) ChangedFiles(ctx context.Context, fromTree, toTree string) (int, error) {
	from, err := s.treeObject(fromTree)
	if err != nil {
		return 0, err
	}
	to, err := s.treeObject(toTree)
	if err != nil {
		return 0, err
	}
	changes, err := object.DiffTreeContext(ctx, from, to)
	// go-git reports cancellation with its own error; callers match ctx's
	if cerr := ctx.Err(); cerr != nil {
		return 0, fmt.Errorf("diff trees: %w", cerr)
	}
	if err != nil {
		return 0, fmt.Errorf("diff trees: %w", err)
	}
	logging.Trace(ctx, s.log, "diffed trees", "from", fromTree, "to", toTree, "changes", len(changes))
	return len(changes), nil
}
