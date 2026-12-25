package gitstore

import (
	"fmt"
	"io"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
)

// HashBlob returns the id exactly size bytes of r would have as a blob
// (WriteBlob's id), without storing anything; a reader of any other length is
// an error.
func HashBlob(r io.Reader, size int64) (string, error) {
	h := plumbing.NewHasher(plumbing.BlobObject, size)
	if err := copyExact(h, r, size); err != nil {
		return "", fmt.Errorf("hash blob: %w", err)
	}
	return h.Sum().String(), nil
}

// HashTree returns the root tree id ReplaceSubtree("", "", files) would
// produce, without storing anything; symlinks are allowed, and no files
// yields EmptyTreeHash.
func HashTree(files []TreeEntry) (string, error) {
	node, err := buildDirNode(files)
	if err != nil {
		return "", err
	}
	h, err := node.encode(func(TreeEntry, plumbing.Hash) error { return nil }, hashTreeEntries)
	if err != nil {
		return "", err
	}
	return h.String(), nil
}

// hashTreeEntries returns the id of the tree holding entries.
func hashTreeEntries(entries []object.TreeEntry) (plumbing.Hash, error) {
	obj, err := encodeTree(entries)
	if err != nil {
		return plumbing.ZeroHash, err
	}
	return obj.Hash(), nil
}
