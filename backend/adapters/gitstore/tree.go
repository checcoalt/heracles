package gitstore

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"sort"
	"strings"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"
)

// ListTree lists every non-directory entry under prefix in the root tree of
// commit hash, sorted by path, with paths relative to prefix. An empty
// prefix lists the whole tree. An absent prefix is ErrPathNotFound, one where a
// file lies ErrNotDirectory.
func (s *Store) ListTree(hash, prefix string) ([]TreeEntry, error) {
	tree, err := s.subtree(hash, prefix)
	if err != nil {
		return nil, err
	}
	if tree == nil {
		return nil, fmt.Errorf("%q in commit %s: %w", prefix, hash, ErrPathNotFound)
	}
	entries, err := s.listTree(tree)
	if err != nil {
		return nil, err
	}
	s.trace("listed tree", "commit", hash, "prefix", prefix, "entries", len(entries))
	return entries, nil
}

// listTree flattens tree recursively.
func (s *Store) listTree(tree *object.Tree) ([]TreeEntry, error) {
	walker := object.NewTreeWalker(tree, true, nil)
	defer walker.Close()
	var out []TreeEntry
	for {
		name, entry, err := walker.Next()
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			if errors.Is(err, plumbing.ErrObjectNotFound) {
				return nil, fmt.Errorf("tree %s: %w", tree.Hash, ErrIncompleteHistory)
			}
			return nil, fmt.Errorf("walk tree %s: %w", tree.Hash, err)
		}
		if entry.Mode == filemode.Dir {
			continue
		}
		mode := toMode(entry.Mode)
		if mode == 0 {
			return nil, fmt.Errorf("tree %s: entry %q has unsupported mode %o", tree.Hash, name, entry.Mode)
		}
		e := TreeEntry{Path: name, Mode: mode, Hash: entry.Hash.String()}
		if mode != ModeSubmodule {
			if e.Size, err = s.blobSize(entry.Hash); err != nil {
				return nil, err
			}
		}
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

// subtree returns the tree at prefix within commit hash's root tree, or nil
// when the prefix names nothing.
func (s *Store) subtree(hash, prefix string) (*object.Tree, error) {
	c, err := s.commitObject(hash)
	if err != nil {
		return nil, err
	}
	root, err := c.Tree()
	if err != nil {
		return nil, fmt.Errorf("read tree of %s: %w", hash, err)
	}
	return s.subtreeOf(root, prefix)
}

// subtreeOf descends from tree to prefix; nil when absent, ErrNotDirectory
// when a file lies on the way.
func (s *Store) subtreeOf(tree *object.Tree, prefix string) (*object.Tree, error) {
	if prefix == "" {
		return tree, nil
	}
	name, rest, _ := strings.Cut(prefix, "/")
	i := slices.IndexFunc(tree.Entries, func(e object.TreeEntry) bool { return e.Name == name })
	if i < 0 {
		return nil, nil
	}
	if tree.Entries[i].Mode != filemode.Dir {
		return nil, fmt.Errorf("%q: %w", name, ErrNotDirectory)
	}
	sub, err := s.treeObject(tree.Entries[i].Hash.String())
	if errors.Is(err, ErrObjectNotFound) {
		return nil, fmt.Errorf("%w: %w", ErrIncompleteHistory, err)
	}
	if err != nil {
		return nil, err
	}
	return s.subtreeOf(sub, rest)
}

// ReplaceSubtree builds and stores the tree obtained from base (a root tree
// hash, or "" for an empty tree) by replacing the subtree at prefix with
// files, every other entry of the repository preserved. An empty files
// removes the subtree; an empty prefix replaces the whole tree. Each file's
// blob must already be in the store; an unclean prefix, or a non-directory
// on it, is refused. It returns the new root tree hash.
func (s *Store) ReplaceSubtree(base, prefix string, files []TreeEntry) (string, error) {
	var comps []string
	if prefix != "" {
		var err error
		if comps, err = splitTreePath(prefix); err != nil {
			return "", err
		}
	}
	node, err := buildDirNode(files)
	if err != nil {
		return "", err
	}
	var sub plumbing.Hash
	if len(files) > 0 {
		if sub, err = s.writeDirNode(node); err != nil {
			return "", err
		}
	}
	var root *object.Tree
	if base != "" {
		if root, err = s.treeObject(base); err != nil {
			return "", err
		}
	}
	out := sub
	switch {
	case prefix == "" && sub.IsZero():
		h, err := s.writeTree(nil)
		if err != nil {
			return "", err
		}
		out = plumbing.NewHash(h)
	case prefix != "":
		if out, err = s.rebuild(root, comps, sub, true); err != nil {
			return "", err
		}
	}
	s.trace("replaced subtree", "base", base, "prefix", prefix, "files", len(files), "tree", out.String())
	return out.String(), nil
}

// rebuild returns tree with the entry at comps replaced by sub (removed when
// sub is zero). A non-root tree left without entries vanishes (zero hash),
// as git never records an empty directory; the root is always written.
func (s *Store) rebuild(tree *object.Tree, comps []string, sub plumbing.Hash, root bool) (plumbing.Hash, error) {
	var entries []object.TreeEntry
	if tree != nil {
		entries = append(entries, tree.Entries...)
	}
	name := comps[0]
	idx := -1
	for i := range entries {
		if entries[i].Name == name {
			idx = i
			break
		}
	}
	// Every prefix component, the last included, must be a directory if present
	if idx >= 0 && entries[idx].Mode != filemode.Dir {
		return plumbing.ZeroHash, fmt.Errorf("%q is not a directory", name)
	}
	var replacement plumbing.Hash
	if len(comps) == 1 {
		replacement = sub
	} else {
		var child *object.Tree
		if idx >= 0 {
			var err error
			if child, err = s.repo.TreeObject(entries[idx].Hash); err != nil {
				return plumbing.ZeroHash, fmt.Errorf("read tree %s: %w", entries[idx].Hash, err)
			}
		}
		var err error
		if replacement, err = s.rebuild(child, comps[1:], sub, false); err != nil {
			return plumbing.ZeroHash, err
		}
	}
	switch {
	case replacement.IsZero() && idx >= 0:
		entries = append(entries[:idx], entries[idx+1:]...)
	case replacement.IsZero():
	case idx >= 0:
		entries[idx] = object.TreeEntry{Name: name, Mode: filemode.Dir, Hash: replacement}
	default:
		entries = append(entries, object.TreeEntry{Name: name, Mode: filemode.Dir, Hash: replacement})
	}
	if len(entries) == 0 && !root {
		return plumbing.ZeroHash, nil
	}
	h, err := s.writeTree(entries)
	if err != nil {
		return plumbing.ZeroHash, err
	}
	return plumbing.NewHash(h), nil
}

// dirNode is a directory of a tree under construction.
type dirNode struct {
	files map[string]TreeEntry
	dirs  map[string]*dirNode
}

// buildDirNode arranges files into nested directories, refusing an unclean
// path, a .git component in any spelling, a duplicate, or a path used both as
// a file and as a directory.
func buildDirNode(files []TreeEntry) (*dirNode, error) {
	root := &dirNode{files: map[string]TreeEntry{}, dirs: map[string]*dirNode{}}
	for _, f := range files {
		comps, err := splitTreePath(f.Path)
		if err != nil {
			return nil, err
		}
		node := root
		for i, comp := range comps {
			last := i == len(comps)-1
			if _, isFile := node.files[comp]; isFile {
				return nil, fmt.Errorf("tree path %q collides with a file", f.Path)
			}
			if last {
				if _, isDir := node.dirs[comp]; isDir {
					return nil, fmt.Errorf("tree path %q collides with a directory", f.Path)
				}
				node.files[comp] = f
				break
			}
			child, ok := node.dirs[comp]
			if !ok {
				child = &dirNode{files: map[string]TreeEntry{}, dirs: map[string]*dirNode{}}
				node.dirs[comp] = child
			}
			node = child
		}
	}
	return root, nil
}

// splitTreePath splits a slash-separated tree path into its components,
// refusing an empty or unclean path and any spelling of .git.
func splitTreePath(p string) ([]string, error) {
	comps := strings.Split(p, "/")
	for _, comp := range comps {
		if comp == "" || comp == "." || comp == ".." || isGitDirName(comp) {
			return nil, fmt.Errorf("invalid tree path %q", p)
		}
	}
	return comps, nil
}

// isGitDirName reports whether a path component names .git on a
// case-insensitive or NTFS filesystem (.GIT, ".git.", git~1).
func isGitDirName(comp string) bool {
	return strings.EqualFold(strings.TrimRight(comp, ". "), ".git") || strings.EqualFold(comp, "git~1")
}

// writeDirNode stores node and its subdirectories as trees, deepest first.
// A stored tree holds only regular and executable files, each blob already
// in the store.
func (s *Store) writeDirNode(node *dirNode) (plumbing.Hash, error) {
	check := func(f TreeEntry, h plumbing.Hash) error {
		if f.Mode != ModeRegular && f.Mode != ModeExecutable {
			return fmt.Errorf("unsupported file mode %s in a built tree", f.Mode)
		}
		// The object's header is enough: the whole blob is never read
		_, err := s.blobSize(h)
		return err
	}
	return node.encode(check, func(entries []object.TreeEntry) (plumbing.Hash, error) {
		h, err := s.writeTree(entries)
		if err != nil {
			return plumbing.ZeroHash, err
		}
		return plumbing.NewHash(h), nil
	})
}

// encode turns node and its subdirectories into trees, deepest first: check
// vets each file and its blob id, and put receives each tree's entries and
// returns the tree's id.
func (node *dirNode) encode(check func(TreeEntry, plumbing.Hash) error, put func([]object.TreeEntry) (plumbing.Hash, error)) (plumbing.Hash, error) {
	entries := make([]object.TreeEntry, 0, len(node.files)+len(node.dirs))
	for name, f := range node.files {
		mode, err := fromMode(f.Mode)
		if err != nil {
			return plumbing.ZeroHash, fmt.Errorf("%s: %w", f.Path, err)
		}
		h, err := parseHash(f.Hash)
		if err != nil {
			return plumbing.ZeroHash, fmt.Errorf("%s: %w", f.Path, err)
		}
		if err := check(f, h); err != nil {
			return plumbing.ZeroHash, fmt.Errorf("%s: %w", f.Path, err)
		}
		entries = append(entries, object.TreeEntry{Name: name, Mode: mode, Hash: h})
	}
	for name, child := range node.dirs {
		h, err := child.encode(check, put)
		if err != nil {
			return plumbing.ZeroHash, err
		}
		entries = append(entries, object.TreeEntry{Name: name, Mode: filemode.Dir, Hash: h})
	}
	return put(entries)
}

// writeTree sorts entries as git requires and stores them as a tree.
func (s *Store) writeTree(entries []object.TreeEntry) (string, error) {
	obj, err := encodeTree(entries)
	if err != nil {
		return "", err
	}
	h, err := s.repo.Storer.SetEncodedObject(obj)
	if err != nil {
		return "", fmt.Errorf("write tree: %w", err)
	}
	return h.String(), nil
}

// encodeTree sorts entries as git requires and encodes them as a tree object.
func encodeTree(entries []object.TreeEntry) (*plumbing.MemoryObject, error) {
	sort.Sort(object.TreeEntrySorter(entries))
	obj := &plumbing.MemoryObject{}
	if err := (&object.Tree{Entries: entries}).Encode(obj); err != nil {
		return nil, fmt.Errorf("encode tree: %w", err)
	}
	return obj, nil
}
