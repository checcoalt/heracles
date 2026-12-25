package gitstore

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"heracles/backend/logging"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"
)

// ReplicationLimits bounds a replication.
type ReplicationLimits struct {
	// MaxObjects is the most objects (commits, trees, blobs) copied.
	MaxObjects int64
	// MaxBytes is the most bytes of object content copied.
	MaxBytes int64
}

// SourceInfo describes a local source repository.
type SourceInfo struct {
	// Head is the branch HEAD points to; "" when detached, or when that branch
	// has no commit.
	Head string
	// Branches are the local branches, sorted by name.
	Branches []Ref
}

// Inspect describes the local repository at path without copying anything.
// It applies the same layout checks as Replicate, so a repository it
// describes is one Replicate accepts.
func Inspect(ctx context.Context, path string) (SourceInfo, error) {
	src, err := openSource(ctx, path)
	if err != nil {
		return SourceInfo{}, err
	}
	defer func() { _ = src.Close() }()
	branches, err := src.Branches()
	if err != nil {
		return SourceInfo{}, err
	}
	head, err := src.Head()
	if err != nil {
		return SourceInfo{}, err
	}
	if !slices.ContainsFunc(branches, func(r Ref) bool { return r.Name == head }) {
		head = ""
	}
	logging.Trace(ctx, nil, "inspected source repository", "path", path, "head", head, "branches", len(branches))
	return SourceInfo{Head: head, Branches: branches}, nil
}

// ListPaths lists the path of every file committed on branch of the local
// repository at path. It reads trees only, so a repository that lacks a file's
// content is listed too; Replicate refuses it.
func ListPaths(ctx context.Context, path, branch string) ([]string, error) {
	src, err := openSource(ctx, path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = src.Close() }()
	head, err := src.Branch(branch)
	if err != nil {
		return nil, err
	}
	root, err := src.subtree(head, "")
	if err != nil {
		return nil, err
	}
	walker := object.NewTreeWalker(root, true, nil)
	defer walker.Close()
	var paths []string
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		name, entry, err := walker.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, walkError(head, err)
		}
		if entry.Mode != filemode.Dir {
			paths = append(paths, name)
		}
	}
	logging.Trace(ctx, nil, "listed source paths", "path", path, "branch", branch, "paths", len(paths))
	return paths, nil
}

// openSource locates and opens a local repository, refusing layouts whose
// objects could come from somewhere else or be incomplete: a .git file or a
// commondir (linked worktrees), an alternates file, a symlinked object or
// reference store, and a shallow clone. go-git refuses the extensions it does
// not know, an object format among them. Only the repository directory is
// opened: a working tree's files are never read.
func openSource(ctx context.Context, path string) (*Store, error) {
	gitDir, err := locateGitDir(path)
	if err != nil {
		return nil, err
	}
	if err := refuseForeignObjects(path, gitDir); err != nil {
		return nil, err
	}
	repo, err := git.PlainOpen(gitDir)
	if errors.Is(err, git.ErrRepositoryNotExists) {
		return nil, fmt.Errorf("%q: %w", path, ErrNotRepository)
	}
	if err != nil {
		return nil, fmt.Errorf("%q: %w: %w", path, ErrUnsupportedRepository, err)
	}
	if err := refuseUnsupportedVersion(path, repo); err != nil {
		return nil, err
	}
	store, err := wrap(ctx, repo)
	if err != nil {
		return nil, err
	}
	logging.Trace(ctx, nil, "opened source repository", "path", path)
	return store, nil
}

// refuseUnsupportedVersion refuses a repository format version above 1, which
// go-git does not check.
func refuseUnsupportedVersion(path string, repo *git.Repository) error {
	cfg, err := repo.Config()
	if err != nil {
		return fmt.Errorf("%q: %w: %w", path, ErrUnsupportedRepository, err)
	}
	if v := cfg.Raw.Section("core").Option("repositoryformatversion"); v != "" && v != "0" && v != "1" {
		return fmt.Errorf("%q has repository format version %s: %w", path, v, ErrUnsupportedRepository)
	}
	return nil
}

// refuseForeignObjects refuses the entries that would make a repository read
// objects or references from elsewhere: a commondir, an alternates or shallow
// file, and a symlink anywhere in its object or reference store.
func refuseForeignObjects(path, gitDir string) error {
	for _, rel := range []string{"commondir", filepath.Join("objects", "info", "alternates"), "shallow"} {
		if _, err := os.Lstat(filepath.Join(gitDir, rel)); err == nil {
			return fmt.Errorf("%q has a %s file: %w", path, rel, ErrUnsupportedRepository)
		} else if !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("inspect %q: %w", path, err)
		}
	}
	for _, rel := range []string{"HEAD", "packed-refs", "objects", "refs"} {
		err := filepath.WalkDir(filepath.Join(gitDir, rel), func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.Type()&fs.ModeSymlink != 0 {
				return fmt.Errorf("%q has a symlink at %s: %w", path, p, ErrUnsupportedRepository)
			}
			return nil
		})
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			if errors.Is(err, ErrUnsupportedRepository) {
				return err
			}
			return fmt.Errorf("inspect %q: %w", path, err)
		}
	}
	return nil
}

// locateGitDir finds the repository directory behind path: path/.git for a
// working tree, path itself for a bare layout (HEAD, objects/, refs/).
func locateGitDir(path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", fmt.Errorf("%q: %w", path, ErrNotRepository)
		}
		return "", fmt.Errorf("inspect %q: %w", path, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%q: %w", path, ErrNotRepository)
	}
	dotGit := filepath.Join(path, git.GitDirName)
	switch dotInfo, err := os.Lstat(dotGit); {
	case err == nil && dotInfo.IsDir():
		return dotGit, nil
	case err == nil:
		return "", fmt.Errorf("%q has a .git entry that is not a directory (a linked worktree or submodule checkout): %w", path, ErrUnsupportedRepository)
	case !errors.Is(err, fs.ErrNotExist):
		return "", fmt.Errorf("inspect %q: %w", path, err)
	}
	if isBareLayout(path) {
		return path, nil
	}
	return "", fmt.Errorf("%q: %w", path, ErrNotRepository)
}

// isBareLayout reports whether dir has the entries every bare repository
// has, none of them a symlink.
func isBareLayout(dir string) bool {
	head, err := os.Lstat(filepath.Join(dir, "HEAD"))
	if err != nil || !head.Mode().IsRegular() {
		return false
	}
	for _, sub := range []string{"objects", "refs"} {
		info, err := os.Lstat(filepath.Join(dir, sub))
		if err != nil || !info.IsDir() {
			return false
		}
	}
	return true
}

// Replicate copies branch of the local repository at src, with its complete
// history, into a new bare repository at dest, and returns the branch's head.
// dest must not exist and is removed again on failure. It stops with
// ErrLimitExceeded as soon as limits would be exceeded, and with ctx's error
// when the context ends.
func Replicate(ctx context.Context, src, dest, branch string, limits ReplicationLimits) (string, error) {
	source, err := openSource(ctx, src)
	if err != nil {
		return "", err
	}
	defer func() { _ = source.Close() }()
	head, err := source.Branch(branch)
	if err != nil {
		return "", err
	}
	if err := requireAbsent(dest); err != nil {
		return "", err
	}
	target, err := Init(ctx, dest)
	if err != nil {
		return "", err
	}
	ok := false
	defer func() {
		_ = target.Close()
		if !ok {
			_ = os.RemoveAll(dest)
		}
	}()

	// Copy objects first, so the branch never names a partial history
	c := &copier{ctx: ctx, src: source, dest: target, limits: limits, copied: map[plumbing.Hash]bool{}}
	tip := plumbing.NewHash(head)
	if err := c.copyHistory(tip); err != nil {
		return "", err
	}
	if err := target.repo.Storer.SetReference(plumbing.NewHashReference(plumbing.NewBranchReferenceName(branch), tip)); err != nil {
		return "", fmt.Errorf("replicate: set branch %q: %w", branch, err)
	}
	ok = true
	logging.Trace(ctx, nil, "replicated repository", "src", src, "dest", dest, "branch", branch, "objects", c.objects, "bytes", c.bytes)
	return head, nil
}

// requireAbsent fails unless nothing exists at dest, so a replica never
// merges into an existing directory.
func requireAbsent(dest string) error {
	_, err := os.Lstat(dest)
	switch {
	case err == nil:
		return fmt.Errorf("replicate: destination %q already exists", dest)
	case !errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("replicate: %w", err)
	}
	return nil
}

// copier copies reachable objects from one store to another within limits.
type copier struct {
	// ctx stops the copy when it ends.
	ctx context.Context
	// src is read, dest written.
	src  *Store
	dest *Store
	// limits bound objects and bytes copied.
	limits ReplicationLimits
	// copied holds every object already in dest.
	copied map[plumbing.Hash]bool
	// objects and bytes count what was copied so far.
	objects int64
	bytes   int64
}

// copyHistory copies every commit reachable from head, each with its complete
// tree.
func (c *copier) copyHistory(head plumbing.Hash) error {
	commit, err := c.src.repo.CommitObject(head)
	if err != nil {
		return c.sourceError(head, err)
	}
	iter := object.NewCommitPreorderIter(commit, nil, nil)
	defer iter.Close()
	return iter.ForEach(func(cm *object.Commit) error {
		if err := c.ctx.Err(); err != nil {
			return err
		}
		if err := c.copyTree(cm.TreeHash); err != nil {
			return err
		}
		return c.copyObject(cm.Hash)
	})
}

// copyTree copies tree h and everything below it, children first, so a tree
// present in the destination always has its contents too.
func (c *copier) copyTree(h plumbing.Hash) error {
	if c.copied[h] {
		return nil
	}
	tree, err := object.GetTree(c.src.repo.Storer, h)
	if err != nil {
		return c.sourceError(h, err)
	}
	for _, e := range tree.Entries {
		if err := c.ctx.Err(); err != nil {
			return err
		}
		switch e.Mode {
		case filemode.Dir:
			if err := c.copyTree(e.Hash); err != nil {
				return err
			}
		case filemode.Submodule:
			// A gitlink names a commit of another repository; there is no
			// object to copy.
		default:
			if err := c.copyObject(e.Hash); err != nil {
				return err
			}
		}
	}
	return c.copyObject(h)
}

// copyObject copies one object unless already copied, charging it to the
// limits first.
func (c *copier) copyObject(h plumbing.Hash) error {
	if c.copied[h] {
		return nil
	}
	// Charge the object from its header before inflating it
	size, err := c.src.repo.Storer.EncodedObjectSize(h)
	if err != nil {
		return c.sourceError(h, err)
	}
	if c.objects+1 > c.limits.MaxObjects {
		return fmt.Errorf("replicate: more than %d objects: %w", c.limits.MaxObjects, ErrLimitExceeded)
	}
	if c.bytes+size > c.limits.MaxBytes {
		return fmt.Errorf("replicate: more than %d bytes: %w", c.limits.MaxBytes, ErrLimitExceeded)
	}
	obj, err := c.src.repo.Storer.EncodedObject(plumbing.AnyObject, h)
	if err != nil {
		return c.sourceError(h, err)
	}
	if _, err := c.dest.repo.Storer.SetEncodedObject(obj); err != nil {
		return fmt.Errorf("replicate: write object %s: %w", h, err)
	}
	c.objects++
	c.bytes += size
	c.copied[h] = true
	return nil
}

// sourceError maps a failed source read: a missing object means the
// history is incomplete.
func (c *copier) sourceError(h plumbing.Hash, err error) error {
	if errors.Is(err, plumbing.ErrObjectNotFound) {
		return fmt.Errorf("replicate: object %s is missing from the source: %w", h, ErrIncompleteHistory)
	}
	return fmt.Errorf("replicate: read object %s: %w", h, err)
}
