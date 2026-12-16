package gitstore

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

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

// ReplicationReport describes a completed replication.
type ReplicationReport struct {
	// Branches are the replicated branches with their commits.
	Branches []Ref
	// Objects and Bytes count what was copied.
	Objects int64
	Bytes   int64
}

// SourceInfo describes a local source repository.
type SourceInfo struct {
	// Bare reports a bare layout; false for a working tree with a .git
	// directory, whose working files are never read.
	Bare bool
	// Head is the branch HEAD points to, or "" when detached.
	Head string
	// Branches are the local branches, sorted by name.
	Branches []Ref
}

// Inspect describes the local repository at path without copying anything.
// It applies the same layout checks as Replicate, so a repository it
// describes is one Replicate accepts.
func Inspect(ctx context.Context, path string) (SourceInfo, error) {
	src, bare, err := openSource(ctx, path)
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
	logging.Trace(ctx, nil, "inspected source repository", "path", path, "bare", bare, "head", head, "branches", len(branches))
	return SourceInfo{Bare: bare, Head: head, Branches: branches}, nil
}

// OpenSource opens the local repository at path read-only, after the same
// layout checks Replicate applies, so its committed trees can be listed. The
// store traces on ctx's logger for its whole life.
func OpenSource(ctx context.Context, path string) (*Store, error) {
	src, _, err := openSource(ctx, path)
	return src, err
}

// openSource locates and opens a local repository, refusing layouts whose
// objects could come from somewhere else or be incomplete: a .git file or a
// commondir (linked worktrees), an alternates file, a symlinked object or
// reference store, a shallow clone, and a non-SHA-1 object format. Only the
// repository directory is opened: a working tree's files are never read.
func openSource(ctx context.Context, path string) (*Store, bool, error) {
	gitDir, bare, err := locateGitDir(path)
	if err != nil {
		return nil, false, err
	}
	if err := refuseForeignObjects(path, gitDir); err != nil {
		return nil, false, err
	}
	repo, err := git.PlainOpenWithOptions(gitDir, &git.PlainOpenOptions{})
	if errors.Is(err, git.ErrRepositoryNotExists) {
		return nil, false, fmt.Errorf("%q: %w", path, ErrNotRepository)
	}
	if err != nil {
		return nil, false, fmt.Errorf("%q: %w: %w", path, ErrUnsupportedRepository, err)
	}
	if err := refuseUnsupportedFormat(path, repo); err != nil {
		return nil, false, err
	}
	store, err := wrap(ctx, repo)
	if err != nil {
		return nil, false, err
	}
	logging.Trace(ctx, nil, "opened source repository", "path", path, "bare", bare)
	return store, bare, nil
}

// refuseUnsupportedFormat refuses a repository format version above 1 and an
// object format other than SHA-1, which go-git's typed config ignores.
func refuseUnsupportedFormat(path string, repo *git.Repository) error {
	cfg, err := repo.Config()
	if err != nil {
		return fmt.Errorf("%q: %w: %w", path, ErrUnsupportedRepository, err)
	}
	if v := cfg.Raw.Section("core").Option("repositoryformatversion"); v != "" && v != "0" && v != "1" {
		return fmt.Errorf("%q has repository format version %s: %w", path, v, ErrUnsupportedRepository)
	}
	if of := cfg.Raw.Section("extensions").Option("objectformat"); of != "" && of != "sha1" {
		return fmt.Errorf("%q uses object format %q: %w", path, of, ErrUnsupportedRepository)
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
func locateGitDir(path string) (string, bool, error) {
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", false, fmt.Errorf("%q: %w", path, ErrNotRepository)
		}
		return "", false, fmt.Errorf("inspect %q: %w", path, err)
	}
	if !info.IsDir() {
		return "", false, fmt.Errorf("%q: %w", path, ErrNotRepository)
	}
	dotGit := filepath.Join(path, git.GitDirName)
	switch dotInfo, err := os.Lstat(dotGit); {
	case err == nil && dotInfo.IsDir():
		return dotGit, false, nil
	case err == nil:
		return "", false, fmt.Errorf("%q has a .git entry that is not a directory (a linked worktree or submodule checkout): %w", path, ErrUnsupportedRepository)
	case !errors.Is(err, fs.ErrNotExist):
		return "", false, fmt.Errorf("inspect %q: %w", path, err)
	}
	if isBareLayout(path) {
		return path, true, nil
	}
	return "", false, fmt.Errorf("%q: %w", path, ErrNotRepository)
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

// Replicate copies branches of the local repository at src, with their
// complete history, into a new bare repository at dest, which must not exist
// and is removed again on failure. It stops with ErrLimitExceeded as soon as
// limits would be exceeded, and with ctx's error when the context ends.
func Replicate(ctx context.Context, src, dest string, branches []string, limits ReplicationLimits) (ReplicationReport, error) {
	if len(branches) == 0 {
		return ReplicationReport{}, errors.New("replicate: at least one branch is required")
	}
	source, _, err := openSource(ctx, src)
	if err != nil {
		return ReplicationReport{}, err
	}
	defer func() { _ = source.Close() }()
	heads, err := resolveBranches(source, branches)
	if err != nil {
		return ReplicationReport{}, err
	}
	if err := requireAbsent(dest); err != nil {
		return ReplicationReport{}, err
	}
	target, err := Init(ctx, dest)
	if err != nil {
		return ReplicationReport{}, err
	}
	ok := false
	defer func() {
		_ = target.Close()
		if !ok {
			_ = os.RemoveAll(dest)
		}
	}()

	// Copy objects first, so no branch ever names a partial history
	c := &copier{ctx: ctx, src: source, dest: target, limits: limits, copied: map[plumbing.Hash]bool{}}
	seen := map[plumbing.Hash]bool{}
	for _, head := range heads {
		if err := c.copyHistory(plumbing.NewHash(head.Hash), seen); err != nil {
			return ReplicationReport{}, err
		}
	}
	if err := target.pointBranches(heads); err != nil {
		return ReplicationReport{}, err
	}
	ok = true
	logging.Trace(ctx, nil, "replicated repository", "src", src, "dest", dest, "branches", len(heads), "objects", c.objects, "bytes", c.bytes)
	return ReplicationReport{Branches: heads, Objects: c.objects, Bytes: c.bytes}, nil
}

// resolveBranches reads the commit of every branch in source.
func resolveBranches(source *Store, branches []string) ([]Ref, error) {
	heads := make([]Ref, 0, len(branches))
	for _, b := range branches {
		h, err := source.Branch(b)
		if err != nil {
			return nil, err
		}
		heads = append(heads, Ref{Name: b, Hash: h})
	}
	return heads, nil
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

// pointBranches sets every branch of heads, then HEAD to the first one.
func (s *Store) pointBranches(heads []Ref) error {
	for _, head := range heads {
		ref := plumbing.NewHashReference(plumbing.NewBranchReferenceName(head.Name), plumbing.NewHash(head.Hash))
		if err := s.repo.Storer.SetReference(ref); err != nil {
			return fmt.Errorf("replicate: set branch %q: %w", head.Name, err)
		}
	}
	return s.setHead(heads[0].Name)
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

// copyHistory copies every commit reachable from head not yet in seen,
// each with its complete tree.
func (c *copier) copyHistory(head plumbing.Hash, seen map[plumbing.Hash]bool) error {
	commit, err := c.src.repo.CommitObject(head)
	if err != nil {
		return c.sourceError(head, err)
	}
	iter := object.NewCommitPreorderIter(commit, seen, nil)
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
