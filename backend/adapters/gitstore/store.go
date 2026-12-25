// Package gitstore is the backend's sole handle to Git object storage. It
// wraps go-git (github.com/go-git/go-git/v5) behind plain Go types -- hashes
// as hex strings, modes as a small enum, listings as flat slices -- so no
// go-git type ever leaves this package. Every operation runs in-process: no
// git binary, hook, filter, or transport helper is ever executed.
//
// A Store is a bare repository Heracles owns (a scenario's private history)
// or a source repository opened for reading; nothing in this
// package writes to a source. The store is not safe for concurrent writers;
// the caller serializes access.
package gitstore

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sort"
	"strings"
	"time"

	"heracles/backend/logging"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/format/objfile"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/storage"
	"github.com/go-git/go-git/v5/storage/filesystem"
)

// trace logs one Store operation at trace level on the logger the store was
// opened with. A token is never passed.
func (s *Store) trace(msg string, args ...any) {
	logging.Trace(context.Background(), s.log, msg, args...)
}

var (
	// ErrNotRepository is returned when a path holds no Git repository.
	ErrNotRepository = errors.New("not a git repository")
	// ErrUnsupportedRepository is returned for a repository layout this
	// package refuses: a shallow clone, a linked worktree (a .git file or a
	// commondir), an alternates file, a non-SHA-1 object format, or a
	// non-bare private store.
	ErrUnsupportedRepository = errors.New("unsupported git repository")
	// ErrIncompleteHistory is returned when an object a commit or tree
	// references is missing from the repository being read.
	ErrIncompleteHistory = errors.New("git history is incomplete")
	// ErrRefNotFound is returned when a named branch or remote-tracking
	// reference does not exist.
	ErrRefNotFound = errors.New("git branch not found")
	// ErrRefExists is returned when creating a branch whose name another one
	// has, or holds as a folder.
	ErrRefExists = errors.New("the branch name is taken")
	// ErrRefChanged is returned when a compare-and-set update finds the
	// branch no longer at the expected commit.
	ErrRefChanged = errors.New("git branch changed concurrently")
	// ErrPathNotFound is returned when a tree has no entry at a path.
	ErrPathNotFound = errors.New("path not found in tree")
	// ErrNotDirectory is returned when a file lies at a path, or on the way.
	ErrNotDirectory = errors.New("a file is in the place of a directory")
	// ErrObjectNotFound is returned when a hash names no object.
	ErrObjectNotFound = errors.New("git object not found")
	// ErrLimitExceeded is returned when an operation would exceed one of its
	// configured limits.
	ErrLimitExceeded = errors.New("git limit exceeded")
)

// Mode is the Git file mode of a tree entry, reduced to the kinds a scenario
// subtree can hold or must refuse.
type Mode uint8

// The tree entry modes Git records for non-directory entries.
const (
	// ModeRegular is a regular file (100644).
	ModeRegular Mode = iota + 1
	// ModeExecutable is a regular file with the executable bit (100755).
	ModeExecutable
	// ModeSymlink is a symbolic link (120000).
	ModeSymlink
	// ModeSubmodule is a gitlink to another repository (160000).
	ModeSubmodule
)

// String names the mode, for the errors that refuse one.
func (m Mode) String() string {
	switch m {
	case ModeRegular:
		return "file"
	case ModeExecutable:
		return "executable"
	case ModeSymlink:
		return "symlink"
	case ModeSubmodule:
		return "submodule"
	default:
		return "unknown"
	}
}

// TreeEntry is one non-directory entry of a tree listing.
type TreeEntry struct {
	// Path is slash-separated, relative to the listed prefix.
	Path string
	// Mode is the entry's Git mode.
	Mode Mode
	// Hash is the hex object id of the blob (or of the submodule commit).
	Hash string
	// Size is the blob's size in bytes; zero for a submodule.
	Size int64
}

// Signature identifies a commit's author or committer.
type Signature struct {
	// Name is the person's display name.
	Name string
	// Email is the person's address.
	Email string
	// When is the signature's time, with its zone.
	When time.Time
}

// CommitInfo describes one commit.
type CommitInfo struct {
	// Hash is the commit's hex id.
	Hash string
	// Parents are the parent commits' ids, first parent first.
	Parents []string
	// Author wrote the change.
	Author Signature
	// Message is the full commit message.
	Message string
	// Published is set by Log on a commit a published one reaches.
	Published bool
}

// Ref is a branch and the commit it points to.
type Ref struct {
	// Name is the branch's short name.
	Name string
	// Hash is the commit's hex id.
	Hash string
}

// EmptyTreeHash is the id of the tree with no entries.
const EmptyTreeHash = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"

// Store is one Git repository opened through go-git.
type Store struct {
	// repo is the go-git repository.
	repo *git.Repository
	// storage is repo's on-disk storage; WriteBlob writes its files directly.
	storage *filesystem.Storage
	// log is the logger of the opening context, for the methods that take
	// no context.
	log *slog.Logger
}

// Init creates a new bare repository at path, which must not exist yet. The
// store traces on ctx's logger for its whole life.
func Init(ctx context.Context, path string) (*Store, error) {
	repo, err := git.PlainInit(path, true)
	if err != nil {
		return nil, fmt.Errorf("init git store %q: %w", path, err)
	}
	logging.Trace(ctx, nil, "initialized git store", "path", path)
	return wrap(ctx, repo)
}

// Open opens the bare repository Heracles keeps at path. The store traces on
// ctx's logger for its whole life.
func Open(ctx context.Context, path string) (*Store, error) {
	repo, err := git.PlainOpen(path)
	if errors.Is(err, git.ErrRepositoryNotExists) {
		return nil, fmt.Errorf("%q: %w", path, ErrNotRepository)
	}
	if err != nil {
		return nil, fmt.Errorf("open git store %q: %w", path, err)
	}
	cfg, err := repo.Config()
	if err != nil {
		return nil, fmt.Errorf("read git store config %q: %w", path, err)
	}
	if !cfg.Core.IsBare {
		return nil, fmt.Errorf("%q is not bare: %w", path, ErrUnsupportedRepository)
	}
	logging.Trace(ctx, nil, "opened git store", "path", path)
	return wrap(ctx, repo)
}

// wrap builds a Store over repo, keeping its on-disk storage for streaming
// blob writes and ctx's logger for its traces.
func wrap(ctx context.Context, repo *git.Repository) (*Store, error) {
	storage, ok := repo.Storer.(*filesystem.Storage)
	if !ok {
		return nil, errors.New("git store is not filesystem-backed")
	}
	return &Store{repo: repo, storage: storage, log: logging.FromContext(ctx, nil)}, nil
}

// Close releases the open packfiles of the store.
func (s *Store) Close() error {
	return s.storage.Close()
}

// Branches lists every local branch, sorted by name.
func (s *Store) Branches() ([]Ref, error) {
	iter, err := s.repo.Branches()
	if err != nil {
		return nil, fmt.Errorf("list branches: %w", err)
	}
	defer iter.Close()
	var refs []Ref
	err = iter.ForEach(func(ref *plumbing.Reference) error {
		refs = append(refs, Ref{Name: ref.Name().Short(), Hash: ref.Hash().String()})
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("list branches: %w", err)
	}
	sort.Slice(refs, func(i, j int) bool { return refs[i].Name < refs[j].Name })
	s.trace("listed branches", "count", len(refs))
	return refs, nil
}

// Head returns the name of the branch HEAD points to, or "" when HEAD is
// detached or unset.
func (s *Store) Head() (string, error) {
	ref, err := s.repo.Storer.Reference(plumbing.HEAD)
	if errors.Is(err, plumbing.ErrReferenceNotFound) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read HEAD: %w", err)
	}
	if ref.Type() != plumbing.SymbolicReference || !ref.Target().IsBranch() {
		s.trace("read detached HEAD")
		return "", nil
	}
	s.trace("read HEAD", "branch", ref.Target().Short())
	return ref.Target().Short(), nil
}

// Branch returns the commit branch name points to.
func (s *Store) Branch(name string) (string, error) {
	ref, err := s.repo.Reference(plumbing.NewBranchReferenceName(name), false)
	if errors.Is(err, plumbing.ErrReferenceNotFound) {
		return "", fmt.Errorf("branch %q: %w", name, ErrRefNotFound)
	}
	if err != nil {
		return "", fmt.Errorf("read branch %q: %w", name, err)
	}
	s.trace("read branch", "branch", name, "commit", ref.Hash().String())
	return ref.Hash().String(), nil
}

// CreateBranch points a new branch at commit hash, which must exist. It
// never moves an existing branch, and refuses a name that is taken or clashes
// (ErrRefExists): Git stores branches as paths, so "feature" and "feature/x"
// cannot both exist.
func (s *Store) CreateBranch(name, hash string) error {
	refs, err := s.Branches()
	if err != nil {
		return err
	}
	for _, r := range refs {
		if r.Name == name || strings.HasPrefix(name, r.Name+"/") || strings.HasPrefix(r.Name, name+"/") {
			return fmt.Errorf("%w by branch %q", ErrRefExists, r.Name)
		}
	}
	h, err := s.commitHash(hash)
	if err != nil {
		return err
	}
	if err := s.repo.Storer.SetReference(plumbing.NewHashReference(plumbing.NewBranchReferenceName(name), h)); err != nil {
		return fmt.Errorf("create branch %q: %w", name, err)
	}
	s.trace("created branch", "branch", name, "commit", hash)
	return nil
}

// UpdateBranch moves branch name from oldHash to newHash, only if it still
// points at oldHash (ErrRefChanged otherwise). newHash must be an existing
// commit. It is the single way a branch advances.
func (s *Store) UpdateBranch(name, oldHash, newHash string) error {
	refName := plumbing.NewBranchReferenceName(name)
	// Refuse a missing branch first: go-git's CAS leaves an empty ref file behind
	if _, err := s.Branch(name); err != nil {
		return err
	}
	oldH, err := parseHash(oldHash)
	if err != nil {
		return err
	}
	newH, err := s.commitHash(newHash)
	if err != nil {
		return err
	}
	err = s.repo.Storer.CheckAndSetReference(plumbing.NewHashReference(refName, newH), plumbing.NewHashReference(refName, oldH))
	if errors.Is(err, storage.ErrReferenceHasChanged) {
		return fmt.Errorf("branch %q: %w", name, ErrRefChanged)
	}
	if err != nil {
		return fmt.Errorf("update branch %q: %w", name, err)
	}
	s.trace("moved branch", "branch", name, "from", oldHash, "to", newHash)
	return nil
}

// Commit describes the commit at hash.
func (s *Store) Commit(hash string) (CommitInfo, error) {
	c, err := s.commitObject(hash)
	if err != nil {
		return CommitInfo{}, err
	}
	s.trace("read commit", "commit", hash)
	return toCommitInfo(c), nil
}

// Contains reports whether commit hash is in the history of commit head:
// head itself, or one of its ancestors. The head is validated first: one
// that names no commit is an error (ErrObjectNotFound), even when hash is
// the same id. A hash that names no commit is simply not contained.
func (s *Store) Contains(head, hash string) (bool, error) {
	th, err := parseHash(hash)
	if err != nil {
		return false, err
	}
	tip, err := s.commitObject(head)
	if err != nil {
		return false, err
	}
	if tip.Hash == th {
		s.trace("checked containment", "head", head, "commit", hash, "contained", true)
		return true, nil
	}
	target, err := s.repo.CommitObject(th)
	if errors.Is(err, plumbing.ErrObjectNotFound) {
		s.trace("checked containment of an unknown commit", "head", head, "commit", hash)
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read commit %s: %w", hash, err)
	}
	contained, err := target.IsAncestor(tip)
	if err != nil {
		return false, walkError(head, err)
	}
	s.trace("checked containment", "head", head, "commit", hash, "contained", contained)
	return contained, nil
}

// Log returns up to limit commits reachable from hash, the newest first by
// commit time, marks those a commit of published reaches, and reports whether
// more remain.
func (s *Store) Log(hash string, published []string, limit int) ([]CommitInfo, bool, error) {
	h, err := parseHash(hash)
	if err != nil {
		return nil, false, err
	}
	known, err := s.reached(published)
	if err != nil {
		return nil, false, err
	}
	iter, err := s.repo.Log(&git.LogOptions{From: h, Order: git.LogOrderCommitterTime})
	if errors.Is(err, plumbing.ErrObjectNotFound) {
		return nil, false, fmt.Errorf("commit %s: %w", hash, ErrObjectNotFound)
	}
	if err != nil {
		return nil, false, fmt.Errorf("log from %s: %w", hash, err)
	}
	defer iter.Close()
	var out []CommitInfo
	more := false
	for !more {
		c, err := iter.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, false, walkError(hash, err)
		}
		if more = len(out) == limit; !more {
			info := toCommitInfo(c)
			info.Published = known[c.Hash]
			out = append(out, info)
		}
	}
	s.trace("read log", "commit", hash, "limit", limit, "count", len(out), "more", more)
	return out, more, nil
}

// TreeOf returns the root tree hash of commit hash.
func (s *Store) TreeOf(hash string) (string, error) {
	c, err := s.commitObject(hash)
	if err != nil {
		return "", err
	}
	s.trace("read commit tree", "commit", hash, "tree", c.TreeHash.String())
	return c.TreeHash.String(), nil
}

// WriteCommit records a commit of tree with the given parents, authored and
// committed by author, and returns its hash. The message is stored with a
// single trailing newline, as git itself writes it. The new commit is not
// referenced by any branch until UpdateBranch or CreateBranch names it.
func (s *Store) WriteCommit(tree string, parents []string, author Signature, message string) (string, error) {
	treeH, err := parseHash(tree)
	if err != nil {
		return "", err
	}
	if err := s.hasObject(plumbing.TreeObject, treeH); err != nil {
		return "", err
	}
	c := &object.Commit{
		Author:    object.Signature{Name: author.Name, Email: author.Email, When: author.When},
		Committer: object.Signature{Name: author.Name, Email: author.Email, When: author.When},
		Message:   strings.TrimRight(message, "\n") + "\n",
		TreeHash:  treeH,
	}
	for _, p := range parents {
		ph, err := s.commitHash(p)
		if err != nil {
			return "", err
		}
		c.ParentHashes = append(c.ParentHashes, ph)
	}
	obj := s.repo.Storer.NewEncodedObject()
	if err := c.Encode(obj); err != nil {
		return "", fmt.Errorf("encode commit: %w", err)
	}
	h, err := s.repo.Storer.SetEncodedObject(obj)
	if err != nil {
		return "", fmt.Errorf("write commit: %w", err)
	}
	s.trace("wrote commit", "commit", h.String(), "tree", tree, "parents", len(parents))
	return h.String(), nil
}

// OpenBlob opens the blob at hash for streaming read and returns its size.
func (s *Store) OpenBlob(hash string) (io.ReadCloser, int64, error) {
	h, err := parseHash(hash)
	if err != nil {
		return nil, 0, err
	}
	blob, err := s.repo.BlobObject(h)
	if errors.Is(err, plumbing.ErrObjectNotFound) {
		return nil, 0, fmt.Errorf("blob %s: %w", hash, ErrObjectNotFound)
	}
	if err != nil {
		return nil, 0, fmt.Errorf("read blob %s: %w", hash, err)
	}
	rc, err := blob.Reader()
	if err != nil {
		return nil, 0, fmt.Errorf("read blob %s: %w", hash, err)
	}
	s.trace("opened blob", "blob", hash, "size", blob.Size)
	return rc, blob.Size, nil
}

// WriteBlob streams exactly size bytes of r into a loose blob and returns
// its id; a reader of any other length is an error and leaves no object.
func (s *Store) WriteBlob(r io.Reader, size int64) (string, error) {
	fs := s.storage.Filesystem()
	tmp, err := fs.TempFile(fs.Join("objects", "pack"), "tmp_obj_")
	if err != nil {
		return "", fmt.Errorf("write blob: %w", err)
	}
	// Only a complete object is renamed into place; anything else is removed
	saved := false
	defer func() {
		if !saved {
			_ = tmp.Close()
			_ = fs.Remove(tmp.Name())
		}
	}()
	w := objfile.NewWriter(tmp)
	if err := w.WriteHeader(plumbing.BlobObject, size); err != nil {
		return "", fmt.Errorf("write blob: %w", err)
	}
	if err := copyExact(w, r, size); err != nil {
		return "", fmt.Errorf("write blob: %w", err)
	}
	if err := w.Close(); err != nil {
		return "", fmt.Errorf("write blob: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return "", fmt.Errorf("write blob: %w", err)
	}
	hex := w.Hash().String()
	if err := s.saveLoose(tmp.Name(), hex); err != nil {
		return "", fmt.Errorf("write blob: %w", err)
	}
	saved = true
	s.trace("wrote blob", "blob", hex, "size", size)
	return hex, nil
}

// saveLoose moves the finished object file tmp to its loose-object path,
// dropping it when the object is already stored.
func (s *Store) saveLoose(tmp, hex string) error {
	fs := s.storage.Filesystem()
	dest := fs.Join("objects", hex[:2], hex[2:])
	if _, err := fs.Lstat(dest); err == nil {
		return fs.Remove(tmp)
	}
	if err := fs.MkdirAll(fs.Join("objects", hex[:2]), 0o750); err != nil {
		return err
	}
	return fs.Rename(tmp, dest)
}

// copyExact copies exactly size bytes of r to w and fails when r is shorter
// or longer.
func copyExact(w io.Writer, r io.Reader, size int64) error {
	n, err := io.Copy(w, io.LimitReader(r, size))
	if err != nil {
		return err
	}
	if n != size {
		return fmt.Errorf("content is %d bytes, expected %d", n, size)
	}
	var extra [1]byte
	switch m, err := io.ReadFull(r, extra[:]); {
	case m > 0:
		return fmt.Errorf("content is longer than %d bytes", size)
	case errors.Is(err, io.EOF):
		return nil
	default:
		return err
	}
}

// HasObject reports whether hash names an object in the store.
func (s *Store) HasObject(hash string) (bool, error) {
	h, err := parseHash(hash)
	if err != nil {
		return false, err
	}
	err = s.repo.Storer.HasEncodedObject(h)
	if errors.Is(err, plumbing.ErrObjectNotFound) {
		s.trace("checked object", "object", hash, "present", false)
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("check object %s: %w", hash, err)
	}
	s.trace("checked object", "object", hash, "present", true)
	return true, nil
}

// commitHash parses hash and checks it names a commit in the store.
func (s *Store) commitHash(hash string) (plumbing.Hash, error) {
	h, err := parseHash(hash)
	if err != nil {
		return plumbing.ZeroHash, err
	}
	return h, s.hasObject(plumbing.CommitObject, h)
}

// hasObject fails with ErrObjectNotFound unless h names an object of type t.
func (s *Store) hasObject(t plumbing.ObjectType, h plumbing.Hash) error {
	if _, err := s.repo.Storer.EncodedObject(t, h); err != nil {
		if errors.Is(err, plumbing.ErrObjectNotFound) {
			return fmt.Errorf("%s %s: %w", t, h, ErrObjectNotFound)
		}
		return fmt.Errorf("read %s %s: %w", t, h, err)
	}
	return nil
}

// blobSize returns the size of blob h from its object header, without
// inflating its content.
func (s *Store) blobSize(h plumbing.Hash) (int64, error) {
	size, err := s.repo.Storer.EncodedObjectSize(h)
	if errors.Is(err, plumbing.ErrObjectNotFound) {
		return 0, fmt.Errorf("blob %s: %w", h, ErrObjectNotFound)
	}
	if err != nil {
		return 0, fmt.Errorf("read blob %s: %w", h, err)
	}
	return size, nil
}

// commitObject reads the commit at hash.
func (s *Store) commitObject(hash string) (*object.Commit, error) {
	h, err := parseHash(hash)
	if err != nil {
		return nil, err
	}
	c, err := s.repo.CommitObject(h)
	if errors.Is(err, plumbing.ErrObjectNotFound) {
		return nil, fmt.Errorf("commit %s: %w", hash, ErrObjectNotFound)
	}
	if err != nil {
		return nil, fmt.Errorf("read commit %s: %w", hash, err)
	}
	return c, nil
}

// treeObject reads the tree at hash.
func (s *Store) treeObject(hash string) (*object.Tree, error) {
	h, err := parseHash(hash)
	if err != nil {
		return nil, err
	}
	t, err := s.repo.TreeObject(h)
	if errors.Is(err, plumbing.ErrObjectNotFound) {
		return nil, fmt.Errorf("tree %s: %w", hash, ErrObjectNotFound)
	}
	if err != nil {
		return nil, fmt.Errorf("read tree %s: %w", hash, err)
	}
	return t, nil
}

// parseHash validates a hex object id.
func parseHash(hash string) (plumbing.Hash, error) {
	if !plumbing.IsHash(hash) {
		return plumbing.ZeroHash, fmt.Errorf("invalid git object id %q", hash)
	}
	return plumbing.NewHash(hash), nil
}

// toCommitInfo flattens a go-git commit. Git does not say how its text is
// encoded: bytes that are not UTF-8 are replaced.
func toCommitInfo(c *object.Commit) CommitInfo {
	parents := make([]string, len(c.ParentHashes))
	for i, p := range c.ParentHashes {
		parents[i] = p.String()
	}
	text := func(s string) string { return strings.ToValidUTF8(s, "\uFFFD") }
	return CommitInfo{
		Hash:    c.Hash.String(),
		Parents: parents,
		Author:  Signature{Name: text(c.Author.Name), Email: text(c.Author.Email), When: c.Author.When},
		Message: text(c.Message),
	}
}

// toMode reduces a go-git file mode to a Mode; directories and unknown
// modes yield zero.
func toMode(m filemode.FileMode) Mode {
	switch m {
	case filemode.Regular, filemode.Deprecated:
		return ModeRegular
	case filemode.Executable:
		return ModeExecutable
	case filemode.Symlink:
		return ModeSymlink
	case filemode.Submodule:
		return ModeSubmodule
	default:
		return 0
	}
}

// fromMode maps a Mode onto its go-git file mode; whether a tree may hold it
// is the caller's policy.
func fromMode(m Mode) (filemode.FileMode, error) {
	switch m {
	case ModeRegular:
		return filemode.Regular, nil
	case ModeExecutable:
		return filemode.Executable, nil
	case ModeSymlink:
		return filemode.Symlink, nil
	default:
		return filemode.Empty, fmt.Errorf("no tree mode for %s", m)
	}
}
