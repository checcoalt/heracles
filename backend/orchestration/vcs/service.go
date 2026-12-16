// Package vcs is the version-control service of scenarios: import and link
// from a local repository or GitHub, status, commits, branches, fetch,
// fast-forward, push, pull requests, guarded removal and recovery archives.
// Sources and private Git storage are read and written under the
// sources.Coordinator scenario lock, never held during a network call.
package vcs

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"heracles/backend/config"
	domaingithub "heracles/backend/domain/github"
	"heracles/backend/domain/scenario/storage"
	domainvcs "heracles/backend/domain/vcs"
	"heracles/backend/logging"
	"heracles/backend/orchestration/editing"
	"heracles/backend/orchestration/sources"
)

// Plain types shared with the layers above, named through this package.
type (
	// Binding is storage.Binding.
	Binding = storage.Binding
	// Signature is domainvcs.Signature.
	Signature = domainvcs.Signature
	// CommitInfo is domainvcs.CommitInfo.
	CommitInfo = domainvcs.CommitInfo
	// Change is domainvcs.Change.
	Change = domainvcs.Change
	// ChangeKind is domainvcs.ChangeKind.
	ChangeKind = domainvcs.ChangeKind
	// Mode is domainvcs.Mode.
	Mode = domainvcs.Mode
	// Ref is domainvcs.Ref.
	Ref = domainvcs.Ref
	// Author is domainvcs.Author.
	Author = domainvcs.Author
	// Remote is storage.Remote.
	Remote = storage.Remote
	// RemoteRepository is storage.RemoteRepository.
	RemoteRepository = storage.RemoteRepository
	// PendingPush is storage.PendingPush.
	PendingPush = storage.PendingPush
	// PendingPullRequest is storage.PendingPullRequest.
	PendingPullRequest = storage.PendingPullRequest
	// RecoveryBranch is storage.RecoveryBranch.
	RecoveryBranch = storage.RecoveryBranch
	// Freshness is domainvcs.Freshness.
	Freshness = domainvcs.Freshness
	// RelationKind is domainvcs.RelationKind.
	RelationKind = domainvcs.RelationKind
)

// Change kinds and modes, named through this package for the api layer.
const (
	ChangeAdded    = domainvcs.ChangeAdded
	ChangeDeleted  = domainvcs.ChangeDeleted
	ChangeModified = domainvcs.ChangeModified
	ChangeRenamed  = domainvcs.ChangeRenamed
	ModeRegular    = domainvcs.ModeRegular
	ModeExecutable = domainvcs.ModeExecutable
	ModeSymlink    = domainvcs.ModeSymlink
	ModeSubmodule  = domainvcs.ModeSubmodule

	FreshnessUnknown      = domainvcs.FreshnessUnknown
	FreshnessCurrent      = domainvcs.FreshnessCurrent
	FreshnessStale        = domainvcs.FreshnessStale
	FreshnessUnverifiable = domainvcs.FreshnessUnverifiable

	RelationSame     = domainvcs.RelationSame
	RelationAhead    = domainvcs.RelationAhead
	RelationBehind   = domainvcs.RelationBehind
	RelationDiverged = domainvcs.RelationDiverged
)

// RepositoryInfo describes a local repository the user may import from, or
// only the configured roots when no path was given.
type RepositoryInfo struct {
	// Roots are the configured local repository roots, absolute.
	Roots []string
	// Repositories are the repositories found directly under the roots,
	// as paths a request may name.
	Repositories []string
	// Path is the resolved repository path; "" when none was asked.
	Path string
	// Bare reports a bare layout.
	Bare bool
	// Head is the branch HEAD names.
	Head string
	// Branches are the local branches.
	Branches []Ref
}

// ImportRequest names what ImportScenario brings in.
type ImportRequest struct {
	RepositoryPath string
	Branch         string
	ScenarioPath   string
	ScenarioID     string
	// Replacement confirms the existing local instance before overwriting it.
	Replacement *ImportReplacement
}

// ImportReplacement confirms the source revision and removal report reviewed
// by the caller, for an import -- from a local repository or from GitHub --
// into an occupied local id. An absent confirmation always refuses an
// occupied id.
type ImportReplacement struct {
	ExpectedRevision string
	RemovalToken     string
	EditingSession   string
}

// LinkRequest names the repository a local scenario is linked to.
type LinkRequest struct {
	RepositoryPath string
	Branch         string
	ScenarioPath   string
}

// LinkResult is what a link or import produced.
type LinkResult struct {
	Revision string
	Binding  Binding
	// Recovery is the archive kept before replacing an existing scenario.
	Recovery string
	// Materialized are the type ids copied into src/nodes/ by the link.
	Materialized []string
}

// Status is a scenario's version-control state at one revision.
type Status struct {
	Revision string
	// Linked is false for a scenario without a binding; the other fields
	// are then zero.
	Linked  bool
	Binding Binding
	// Base is the base branch's head.
	Base CommitInfo
	// Current is the selected work branch's head, or Base when none is
	// selected.
	Current CommitInfo
	// Changes are the sources' differences from Current's tree.
	Changes []Change
	// Remote is the remote state; nil for a scenario without a remote.
	Remote *RemoteStatus
}

// BranchList is every local branch with the binding's roles.
type BranchList struct {
	Branches   []Ref
	BaseBranch string
	WorkBranch string
}

// BranchOrigin says where a new branch starts.
type BranchOrigin int

// The origins CreateBranch accepts.
const (
	// FromCurrent starts at the head of the selected branch (the work
	// branch, or the base when none is selected); the sources are kept.
	FromCurrent BranchOrigin = iota + 1
	// FromBase starts at the base branch's head; when that differs from
	// the current tree the sources are replaced.
	FromBase
)

// Valid reports whether o is one of the origins.
func (o BranchOrigin) Valid() bool {
	return o == FromCurrent || o == FromBase
}

// BranchResult is what a branch creation or switch produced.
type BranchResult struct {
	Revision string
	Binding  Binding
	// SourcesReplaced reports that src/ was replaced by the target tree.
	SourcesReplaced bool
}

// Preparation is a commit ready for confirmation: exactly the content it
// will record, with the diff that content shows against the branch.
type Preparation struct {
	ID         string
	ScenarioID string
	// Revision is the source revision after materialization; the commit
	// requires it to still be current.
	Revision string
	Binding  Binding
	// Branch is the work branch the commit goes to; ParentCommit its head.
	Branch       string
	ParentCommit string
	// Tree is the root tree the commit records.
	Tree         string
	Changes      []Change
	Patch        string
	Truncated    bool
	Materialized []string
	ExpiresAt    time.Time
}

// CommitResult is what Commit produced.
type CommitResult struct {
	Commit  CommitInfo
	Binding Binding
}

// VersionControl is the surface the api layer serves; Service implements
// it.
type VersionControl interface {
	RemoteVersionControl
	InspectRepository(ctx context.Context, path string) (RepositoryInfo, error)
	ListRepositoryScenarios(ctx context.Context, path, branch string) ([]string, error)
	ImportScenario(ctx context.Context, req ImportRequest) (LinkResult, error)
	LinkScenario(ctx context.Context, id, expectedRevision string, req LinkRequest) (LinkResult, error)
	Status(ctx context.Context, id string) (Status, error)
	DiffFile(ctx context.Context, id, path string) (FileDiff, error)
	ListBranches(ctx context.Context, id string) (BranchList, error)
	History(ctx context.Context, id, branch string, limit int) ([]CommitInfo, error)
	CreateBranch(ctx context.Context, id, expectedRevision, expectedBinding, name string, from BranchOrigin) (BranchResult, error)
	SwitchBranch(ctx context.Context, id, expectedRevision, expectedBinding, name string) (BranchResult, error)
	PrepareCommit(ctx context.Context, id, expectedRevision, expectedBinding string, includeSecrets bool) (Preparation, error)
	Commit(ctx context.Context, id, prepID, message string, author Author) (CommitResult, error)
	InspectRemoval(ctx context.Context, id, requester string) (RemovalReport, error)
	UnlinkScenario(ctx context.Context, id, expectedRevision, token, requester string) (UnlinkResult, error)
	ListRecoveries(ctx context.Context) (RecoveryList, error)
	RestoreRecovery(ctx context.Context, name, newID string) (LinkResult, error)
}

// Service implements VersionControl.
var _ VersionControl = (*Service)(nil)

// EditingSessions is the view of the editing sessions a removal needs
// (orchestration/editing): read under the scenario lock the caller holds.
type EditingSessions interface {
	Sessions(ctx context.Context, id, instance, requester string) ([]editing.Session, error)
}

// RunningChecker is the narrow view of the runtime registry.
type RunningChecker interface {
	IsRunning(id string) bool
}

// Service implements the version-control use cases.
type Service struct {
	cfg     *config.AppConfig
	logger  *slog.Logger
	running RunningChecker
	sources *sources.Coordinator
	opener  domainvcs.Opener
	// repos reads GitHub repositories; nil when the GitHub integration is
	// not ready, in which case no remote operation is ever granted.
	repos domaingithub.Repositories
	// editing reports the editing sessions open on a scenario, which a
	// removal must respect.
	editing EditingSessions
	now     func() time.Time

	// mu guards preparations, caches, relations, and publishing; it is never
	// held while a scenario lock is acquired.
	mu           sync.Mutex
	preparations map[string]*preparation
	caches       map[string]*storage.BlobCache
	// relations caches the latest history comparison of each kind per
	// scenario: a status read after every save must not walk the history.
	relations map[relationKey]cachedRelation
	// publishing marks the scenarios with a push, a pull request creation
	// or a verification in flight in this process; they exclude each other.
	publishing map[string]publishOp
}

// New builds a Service over the configuration, a logger, the runtime view,
// the source coordinator, the Git adapter opener, the GitHub repository
// reader (nil when the GitHub integration is not ready), and the editing
// sessions a removal respects.
func New(cfg *config.AppConfig, logger *slog.Logger, running RunningChecker, coord *sources.Coordinator, opener domainvcs.Opener, repos domaingithub.Repositories, editing EditingSessions) *Service {
	return &Service{
		cfg:          cfg,
		logger:       logging.WithComponent(logger, "orchestration/vcs"),
		running:      running,
		sources:      coord,
		opener:       opener,
		repos:        repos,
		editing:      editing,
		now:          time.Now,
		preparations: map[string]*preparation{},
		caches:       map[string]*storage.BlobCache{},
		relations:    map[relationKey]cachedRelation{},
		publishing:   map[string]publishOp{},
	}
}

// repo returns the process's single scenario repository.
func (s *Service) repo() *storage.Repository {
	return s.sources.Repo()
}

// subtreeLimits are the configured bounds of one scenario subtree.
func (s *Service) subtreeLimits() domainvcs.SubtreeLimits {
	v := s.cfg.VCS
	return domainvcs.SubtreeLimits{MaxFiles: v.SubtreeMaxFiles, MaxFileBytes: v.SubtreeMaxFileBytes, MaxTotalBytes: v.SubtreeMaxBytes, MaxPathBytes: v.SubtreeMaxPathBytes}
}

// validateBranch checks name as a branch name within the configured length.
func (s *Service) validateBranch(name string) error {
	return domainvcs.ValidateBranchName(name, s.cfg.VCS.BranchNameMaxBytes)
}

// diffOptions are the configured bounds of a rendered diff.
func (s *Service) diffOptions() domainvcs.DiffOptions {
	v := s.cfg.VCS
	return domainvcs.DiffOptions{MaxPatchBytes: v.DiffMaxBytes, MaxFileBytes: v.DiffMaxFileBytes}
}

// cache returns scenario id's blob cache, creating it.
func (s *Service) cache(id string) *storage.BlobCache {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.caches[id]
	if !ok {
		c = storage.NewBlobCache()
		s.caches[id] = c
	}
	return c
}

// openStore opens scenario id's private storage. The caller holds the
// scenario lock and closes the store.
func (s *Service) openStore(ctx context.Context, id string) (domainvcs.Store, error) {
	path, err := s.repo().GitRepositoryDir(ctx, id)
	if err != nil {
		return nil, err
	}
	store, err := s.opener.Open(ctx, path)
	if errors.Is(err, domainvcs.ErrNotRepository) {
		return nil, fmt.Errorf("scenario %q: %w", id, ErrNotLinked)
	}
	if err != nil {
		return nil, fmt.Errorf("scenario %q: open private storage: %w", id, err)
	}
	return store, nil
}

// srcPrefix is the repository path of a scenario's src/ tree.
func srcPrefix(b Binding) string {
	return domainvcs.SrcPrefix(b.Path)
}

// ignoreFilter reads ancestor rules from head and rules inside src/ from
// their working copies, including uncommitted edits and deletions. Only
// untracked entries can be ignored; tracked paths stay in every comparison.
func (s *Service) ignoreFilter(ctx context.Context, id string, store domainvcs.Reader, binding Binding, head string) (func(storage.SourceEntry) bool, error) {
	logging.Trace(ctx, s.logger, "ignore filter", "scenario_id", id, "head", head)
	prefix := srcPrefix(binding)
	v := s.cfg.VCS
	rules, err := store.IgnoreFiles(head, prefix, v.SubtreeMaxBytes)
	if err != nil {
		return nil, repositoryError(err)
	}
	committed, err := subtreeOrEmpty(store, head, prefix)
	if err != nil {
		return nil, err
	}
	tracked := make(map[string]bool, len(committed))
	for _, e := range committed {
		tracked[e.Path] = true
	}
	entries, err := s.repo().ScanSource(ctx, id)
	if err != nil {
		return nil, err
	}
	var total int64
	for _, rule := range rules {
		total += int64(len(rule.Content))
	}
	// Shallower rules decide whether a deeper .gitignore is itself ignored,
	// so the files are read level by level, one matcher per level.
	levels := gitignoreLevels(entries)
	matcher := domainvcs.NewIgnoreMatcher(rules)
	for _, level := range levels {
		for _, e := range level {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			name := path.Join(prefix, e.Path)
			if matcher.Match(path.Dir(name), true) {
				continue
			}
			data, err := s.readGitignore(ctx, id, e, v.SubtreeMaxFileBytes)
			if err != nil {
				return nil, err
			}
			total += int64(len(data))
			if int64(len(data)) > v.SubtreeMaxFileBytes || total > v.SubtreeMaxBytes {
				return nil, fmt.Errorf("repository ignore rules exceed the configured source limits: %w", ErrLimitExceeded)
			}
			rules = append(rules, domainvcs.IgnoreFile{Path: name, Content: data})
		}
		matcher = domainvcs.NewIgnoreMatcher(rules)
	}
	return func(e storage.SourceEntry) bool {
		return tracked[e.Path] || !matcher.Match(path.Join(prefix, e.Path), e.Kind == storage.EntryDir)
	}, nil
}

// workingFiles is the versioned view of src/: tracked files and new files
// admitted by the repository's .gitignore, filtered before reading content.
func (s *Service) workingFiles(ctx context.Context, id string, store domainvcs.Reader, binding Binding, head string, cache *storage.BlobCache) ([]domainvcs.WorkingFile, error) {
	include, err := s.ignoreFilter(ctx, id, store, binding, head)
	if err != nil {
		return nil, err
	}
	return s.repo().ListWorkingFilesIncluding(ctx, id, cache, include)
}

// checkNotRunning refuses an operation that replaces or binds the sources
// of a deployed scenario.
func (s *Service) checkNotRunning(id string) error {
	if s.running.IsRunning(id) {
		return fmt.Errorf("scenario %q: %w", id, ErrDeployActive)
	}
	return nil
}

// checkBinding compares the binding's state token with the one the caller
// acted on.
func checkBinding(b Binding, expected string) error {
	if expected == "" || b.State != expected {
		return ErrBindingChanged
	}
	return nil
}

// resolveRepositoryPath resolves a user-given local repository path against
// the configured roots: an absolute path must resolve (symlinks followed)
// inside a root; a relative path is looked up under each root in order.
// Nothing outside the roots is ever opened.
func (s *Service) resolveRepositoryPath(raw string) (string, error) {
	roots, err := s.resolvedRoots()
	if err != nil {
		return "", err
	}
	if len(roots) == 0 {
		return "", fmt.Errorf("%w: no vcs.local_repository_roots configured", ErrRepositoryRootDenied)
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("%w: a repository path is required", ErrRepositoryRootDenied)
	}
	candidates := []string{raw}
	if !filepath.IsAbs(raw) {
		if strings.Contains(raw, "..") {
			return "", fmt.Errorf("%w: %q", ErrRepositoryRootDenied, raw)
		}
		candidates = candidates[:0]
		for _, root := range roots {
			candidates = append(candidates, filepath.Join(root, raw))
		}
	}
	for _, candidate := range candidates {
		resolved, err := filepath.EvalSymlinks(candidate)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("resolve repository path %q: %w", raw, err)
		}
		for _, root := range roots {
			if resolved == root || strings.HasPrefix(resolved, root+string(os.PathSeparator)) {
				return resolved, nil
			}
		}
		return "", fmt.Errorf("%w: %q", ErrRepositoryRootDenied, raw)
	}
	return "", fmt.Errorf("repository %q: %w", raw, domainvcs.ErrNotRepository)
}

// resolvedRoots returns the configured roots that exist, absolute and with
// symlinks resolved.
func (s *Service) resolvedRoots() ([]string, error) {
	var roots []string
	for _, root := range s.cfg.VCS.LocalRepositoryRoots {
		abs, err := filepath.Abs(root)
		if err != nil {
			return nil, fmt.Errorf("resolve repository root %q: %w", root, err)
		}
		resolved, err := filepath.EvalSymlinks(abs)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("resolve repository root %q: %w", root, err)
		}
		roots = append(roots, resolved)
	}
	return roots, nil
}

// repositoriesUnder lists the repositories found directly under roots.
func (s *Service) repositoriesUnder(ctx context.Context, roots []string) []string {
	var out []string
	for _, root := range roots {
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			if _, err := s.opener.Inspect(ctx, filepath.Join(root, e.Name())); err == nil {
				out = append(out, filepath.Join(root, e.Name()))
			}
		}
	}
	sort.Strings(out)
	return out
}

// repositoryError maps an adapter refusal of a source repository.
func repositoryError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, domainvcs.ErrNotRepository), errors.Is(err, domainvcs.ErrUnsupportedRepository), errors.Is(err, domainvcs.ErrIncompleteHistory):
		return fmt.Errorf("%w: %w", ErrRepositoryUnsupported, err)
	case errors.Is(err, domainvcs.ErrLimitExceeded):
		return fmt.Errorf("%w: %w", ErrLimitExceeded, err)
	case errors.Is(err, domainvcs.ErrRefNotFound):
		return fmt.Errorf("%w: %w", ErrBranchNotFound, err)
	default:
		return err
	}
}

// contentError maps a subtree refusal caused by a configured limit to
// ErrLimitExceeded, leaving any other error as it is.
func contentError(err error) error {
	if errors.Is(err, domainvcs.ErrLimitExceeded) {
		return fmt.Errorf("%w: %w", ErrLimitExceeded, err)
	}
	return err
}

// randomID returns a random hex token.
func randomID() (string, error) {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("generate id: %w", err)
	}
	return hex.EncodeToString(raw), nil
}

// withTimeout bounds ctx by the configured operation timeout.
func (s *Service) withTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, s.cfg.VCS.OperationTimeout)
}

// checkPendingTypes refuses, before anything is written, a materialization
// whose types are no longer all among those the mutation's scope names,
// which were read before the lock.
func (s *Service) checkPendingTypes(ctx context.Context, id string, scoped []string) error {
	now, err := s.repo().PendingTypeIDs(ctx, id)
	if err != nil {
		return err
	}
	for _, typeID := range now {
		if !slices.Contains(scoped, typeID) {
			return fmt.Errorf("scenario %q: %w: node type %q became shared while the operation started", id, sources.ErrExternalChange, typeID)
		}
	}
	return nil
}

// gitignoreLevels groups the .gitignore files of entries by directory
// depth, shallowest first.
func gitignoreLevels(entries []storage.SourceEntry) [][]storage.SourceEntry {
	var levels [][]storage.SourceEntry
	for _, e := range entries {
		if e.Kind != storage.EntryFile || path.Base(e.Path) != ".gitignore" {
			continue
		}
		depth := strings.Count(e.Path, "/")
		for len(levels) <= depth {
			levels = append(levels, nil)
		}
		levels[depth] = append(levels[depth], e)
	}
	return levels
}

// readGitignore reads the working copy of .gitignore entry e, up to one
// byte past maxBytes, refusing one that changed since it was scanned.
func (s *Service) readGitignore(ctx context.Context, id string, e storage.SourceEntry, maxBytes int64) ([]byte, error) {
	f, stamp, err := s.repo().OpenWorkingFile(ctx, id, e.Path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	if stamp != e.Stamp {
		return nil, storage.ErrSourceUnstable
	}
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if err := storage.UnchangedFile(ctx, f, stamp); err != nil {
		return nil, err
	}
	return data, nil
}
