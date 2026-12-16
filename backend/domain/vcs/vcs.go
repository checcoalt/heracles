// Package vcs holds the Git store interfaces the adapter implements and the
// composition root injects, the types crossing them, and the pure
// version-control rules: branch names, repository paths, subtree
// portability, working-tree comparison and history relations.
package vcs

import (
	"context"
	"errors"
	"io"

	"heracles/backend/adapters/gitstore"
)

// Plain types shared with the Git adapter, re-exported so the layers above
// name them through the domain.
type (
	// Mode is a tree entry's Git mode.
	Mode = gitstore.Mode
	// IgnoreFile is a repository-relative .gitignore and its contents.
	IgnoreFile = gitstore.IgnoreFile
	// IgnoreMatcher evaluates repository .gitignore rules.
	IgnoreMatcher = gitstore.IgnoreMatcher
	// TreeEntry is one entry of a committed tree listing.
	TreeEntry = gitstore.TreeEntry
	// FileSpec names one blob to place in a tree being built.
	FileSpec = gitstore.FileSpec
	// Signature is a commit's author identity and time.
	Signature = gitstore.Signature
	// CommitInfo describes one commit.
	CommitInfo = gitstore.CommitInfo
	// Ref is a branch with the commit it points to.
	Ref = gitstore.Ref
	// Change is one path's difference between two trees.
	Change = gitstore.Change
	// ChangeKind classifies a Change.
	ChangeKind = gitstore.ChangeKind
	// Diff is a bounded tree comparison.
	Diff = gitstore.Diff
	// DiffOptions bounds a Diff's text.
	DiffOptions = gitstore.DiffOptions
	// ReplicationLimits bounds a replication.
	ReplicationLimits = gitstore.ReplicationLimits
	// ReplicationReport describes a completed replication.
	ReplicationReport = gitstore.ReplicationReport
	// SourceInfo describes a local source repository.
	SourceInfo = gitstore.SourceInfo
	// RefMove is one compare-and-set move of a local branch.
	RefMove = gitstore.RefMove
	// Relation is how two commits' histories differ.
	Relation = gitstore.Relation
	// TransferLimits bound one remote operation while it runs.
	TransferLimits = gitstore.TransferLimits
	// FetchReport is what a remote fetch downloaded.
	FetchReport = gitstore.FetchReport
	// RefUpdate is the one branch update a push sends.
	RefUpdate = gitstore.RefUpdate
	// PushRejectedError is a push the remote received and refused.
	PushRejectedError = gitstore.PushRejectedError
)

// Mode and change-kind values, re-exported from the adapter.
const (
	ModeRegular    = gitstore.ModeRegular
	ModeExecutable = gitstore.ModeExecutable
	ModeSymlink    = gitstore.ModeSymlink
	ModeSubmodule  = gitstore.ModeSubmodule

	ChangeAdded    = gitstore.ChangeAdded
	ChangeDeleted  = gitstore.ChangeDeleted
	ChangeModified = gitstore.ChangeModified
	ChangeRenamed  = gitstore.ChangeRenamed
)

// Store errors, re-exported from the adapter so callers match on domain
// names.
var (
	ErrNotRepository         = gitstore.ErrNotRepository
	ErrUnsupportedRepository = gitstore.ErrUnsupportedRepository
	ErrIncompleteHistory     = gitstore.ErrIncompleteHistory
	ErrRefNotFound           = gitstore.ErrRefNotFound
	ErrRefExists             = gitstore.ErrRefExists
	ErrRefChanged            = gitstore.ErrRefChanged
	ErrPathNotFound          = gitstore.ErrPathNotFound
	ErrLimitExceeded         = gitstore.ErrLimitExceeded

	ErrRemoteUnauthorized = gitstore.ErrRemoteUnauthorized
	ErrRemoteForbidden    = gitstore.ErrRemoteForbidden
	ErrRemoteNotFound     = gitstore.ErrRemoteNotFound
	ErrRemoteMoved        = gitstore.ErrRemoteMoved
	ErrRemoteUnavailable  = gitstore.ErrRemoteUnavailable
	ErrRemoteProtocol     = gitstore.ErrRemoteProtocol
	ErrRemoteChanged      = gitstore.ErrRemoteChanged
	ErrNotFastForward     = gitstore.ErrNotFastForward
	ErrOutcomeUnknown     = gitstore.ErrOutcomeUnknown
)

// Domain errors of the rules in this package.
var (
	// ErrInvalidBranchName is returned for a name git would refuse as a
	// branch reference.
	ErrInvalidBranchName = errors.New("invalid branch name")
	// ErrInvalidScenarioPath is returned for a repository path that cannot
	// hold a scenario.
	ErrInvalidScenarioPath = errors.New("invalid scenario path in repository")
	// ErrUnsupportedContent is returned for a subtree a scenario's src/
	// cannot carry.
	ErrUnsupportedContent = errors.New("unsupported content in scenario subtree")
	// ErrAuthorRequired is returned when neither the request nor the
	// configuration names a complete author.
	ErrAuthorRequired = errors.New("commit author name and email are required")
	// ErrInvalidAuthor is returned for an author name or email a commit
	// header cannot carry.
	ErrInvalidAuthor = errors.New("invalid commit author")
)

// Reader is the read-only view of a repository: enough to inspect a local
// source and to list what a commit holds.
type Reader interface {
	// Close releases the handle.
	Close() error
	// Branches lists local branches sorted by name.
	Branches() ([]Ref, error)
	// Branch returns the commit branch name points to (ErrRefNotFound).
	Branch(name string) (string, error)
	// Commit describes one commit.
	Commit(hash string) (CommitInfo, error)
	// Log lists up to limit commits reachable from hash, newest first.
	Log(hash string, limit int) ([]CommitInfo, error)
	// Contains reports whether commit hash is head or one of its ancestors.
	Contains(head, hash string) (bool, error)
	// TreeOf returns the root tree of a commit.
	TreeOf(hash string) (string, error)
	// ListTree lists the subtree at prefix of a commit (ErrPathNotFound).
	ListTree(hash, prefix string) ([]TreeEntry, error)
	// IgnoreFiles reads committed .gitignore files above prefix, within maxBytes.
	IgnoreFiles(hash, prefix string, maxBytes int64) ([]IgnoreFile, error)
	// OpenBlob opens a blob for streaming read and returns its size.
	OpenBlob(hash string) (io.ReadCloser, int64, error)
	// HasObject reports whether hash names an object.
	HasObject(hash string) (bool, error)
}

// Store is a scenario's private, writable Git storage.
type Store interface {
	Reader
	// WriteBlob streams size bytes of r into a blob and returns its id.
	WriteBlob(r io.Reader, size int64) (string, error)
	// ReplaceSubtree builds the root tree obtained from base by replacing
	// the subtree at prefix with files, preserving everything else.
	ReplaceSubtree(base, prefix string, files []FileSpec) (string, error)
	// WriteCommit records a commit and returns its id; no branch moves.
	WriteCommit(tree string, parents []string, author Signature, message string) (string, error)
	// CreateBranch points a new branch at a commit (ErrRefExists).
	CreateBranch(name, hash string) error
	// UpdateBranch moves a branch from oldHash to newHash only if it still
	// points at oldHash (ErrRefChanged).
	UpdateBranch(name, oldHash, newHash string) error
	// DiffTrees compares the subtrees at prefix of two root trees; ctx
	// cancels rename detection.
	DiffTrees(ctx context.Context, fromTree, toTree, prefix string, opts DiffOptions) (Diff, error)
	// RemoteRef returns what a remote-tracking reference ("base/main")
	// points to (ErrRefNotFound).
	RemoteRef(name string) (string, error)
	// SetRemoteRef records a remote branch's observed commit.
	SetRemoteRef(name, hash string) error
	// RemoveRemoteRefs drops the remote-tracking reference name and every
	// one under name/, never a sibling sharing its prefix.
	RemoveRemoteRefs(name string) error
	// Tips lists the commits of every branch and remote-tracking reference.
	Tips() ([]string, error)
	// RemoteRefs maps every remote-tracking reference ("base/main") to its
	// commit.
	RemoteRefs() (map[string]string, error)
	// ApplyRefMoves moves branches by idempotent compare-and-set.
	ApplyRefMoves(moves []RefMove) error
	// Relation compares two commits' histories over the whole graph.
	Relation(a, b string, limit int) (Relation, error)
	// Unique lists up to limit commits reachable from from and not from
	// exclude, reporting whether more remain.
	Unique(from, exclude string, limit int) ([]CommitInfo, bool, error)
	// Unpublished counts, up to limit, the commits of head no commit of
	// published reaches.
	Unpublished(head string, published []string, limit int) (int, bool, error)
	// InstallPack adds a downloaded packfile's objects.
	InstallPack(path string) error
	// VerifyComplete checks every object reachable from tips, stopping at
	// known commits, is present (ErrIncompleteHistory).
	VerifyComplete(tips, known []string) error
}

// Remote is one remote repository reached with one credential.
type Remote interface {
	// Branches lists the branches a fetch would see.
	Branches(ctx context.Context, limits TransferLimits) ([]Ref, error)
	// PushBranches lists the branches through the receive-pack
	// advertisement, which only a credential that may write receives.
	PushBranches(ctx context.Context, limits TransferLimits) ([]Ref, error)
	// Fetch downloads into the packfile dest what branches need beyond
	// haves, within limits.
	Fetch(ctx context.Context, branches, haves []string, dest string, limits TransferLimits) (FetchReport, error)
	// Push publishes update non-forced from store's objects; store must
	// come from the same Opener as the Remote.
	Push(ctx context.Context, store Store, update RefUpdate, limits TransferLimits) error
}

// StoreOpener opens a scenario's private store.
type StoreOpener interface {
	// Open opens the private bare store at path; the store traces on ctx's
	// logger.
	Open(ctx context.Context, path string) (Store, error)
}

// Opener is the adapter factory the composition root injects: it opens the
// private storage of a scenario, inspects a local source repository, and
// replicates a source's branches into a fresh private storage.
type Opener interface {
	StoreOpener
	// Inspect describes the local repository at path.
	Inspect(ctx context.Context, path string) (SourceInfo, error)
	// OpenSource opens the local repository at path read-only.
	OpenSource(ctx context.Context, path string) (Reader, error)
	// Replicate copies the given branches of the local repository at src,
	// with their complete history, into a new bare store at dest.
	Replicate(ctx context.Context, src, dest string, branches []string, limits ReplicationLimits) (ReplicationReport, error)
	// Init creates a new, empty private bare store at path.
	Init(ctx context.Context, path string) (Store, error)
	// Remote reaches the repository at url with token.
	Remote(url, token string) Remote
}

// ApplyRefMovesAt opens the private store at path through stores and
// applies moves by compare-and-set.
func ApplyRefMovesAt(ctx context.Context, stores StoreOpener, path string, moves []RefMove) error {
	store, err := stores.Open(ctx, path)
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()
	return store.ApplyRefMoves(moves)
}

// FilePatch fills a change's unified diff from the two contents (nil for an
// absent side), within maxFileBytes, without reading a store.
func FilePatch(c Change, from, to []byte, maxFileBytes int64) (Change, error) {
	return gitstore.FilePatch(c, from, to, maxFileBytes)
}

// HashBlob computes the id content of the given size would have as a blob.
func HashBlob(r io.Reader, size int64) (string, error) {
	return gitstore.HashBlob(r, size)
}

// HashTree computes the id of the root tree holding files, without storing
// anything.
func HashTree(files []FileSpec) (string, error) {
	return gitstore.HashTree(files)
}

// NewIgnoreMatcher evaluates repository .gitignore rules, with deeper files
// overriding their ancestors and excluded directories blocking descendants.
func NewIgnoreMatcher(files []IgnoreFile) IgnoreMatcher {
	return gitstore.NewIgnoreMatcher(files)
}
