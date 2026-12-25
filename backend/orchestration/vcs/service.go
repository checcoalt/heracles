// Package vcs is the version-control service of scenarios: import and link
// from a local repository or GitHub, status, commits, branches, fetch,
// fast-forward, push, pull requests, and guarded removal.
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
	"strings"
	"sync"
	"time"

	"heracles/backend/config"
	domaingithub "heracles/backend/domain/github"
	"heracles/backend/domain/scenario/storage"
	domainvcs "heracles/backend/domain/vcs"
	"heracles/backend/logging"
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
	// SourceInfo is domainvcs.SourceInfo.
	SourceInfo = domainvcs.SourceInfo
	// Remote is storage.Remote.
	Remote = storage.Remote
	// RemoteRepository is storage.RemoteRepository.
	RemoteRepository = storage.RemoteRepository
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
// what the configured roots hold when no path was given.
type RepositoryInfo struct {
	// Roots are the configured local repository roots, absolute.
	Roots []string
	// Repositories are the roots that are repositories and those found
	// directly under them, as paths a request may name.
	Repositories []string
	// Path is the resolved repository path; "" when none was asked.
	Path string
	SourceInfo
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

// ImportReplacement confirms the source revision reviewed by the caller, for an
// import -- from a local repository or from GitHub -- into an occupied local id.
// An absent confirmation always refuses an occupied id.
type ImportReplacement struct {
	ExpectedRevision string
}

// LinkRequest names the repository a local scenario is linked to.
type LinkRequest struct {
	RepositoryPath string
	Branch         string
	ScenarioPath   string
}

// BindingResult is the binding an operation wrote, and the revision after it.
type BindingResult struct {
	Revision string
	Binding  Binding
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
	// Branches are the local branches, by name.
	Branches []Branch
	// History lists the selected branch's newest commits; HistoryMore reports
	// older ones.
	History     []CommitInfo
	HistoryMore bool
	// Remote is the remote state; nil for a scenario without a remote.
	Remote *RemoteStatus
}

// Branch is a local branch.
type Branch struct {
	Name string
	// OnGitHub reports that GitHub had it when it was last fetched or pushed.
	OnGitHub bool
}

// VersionControl is the surface the api layer serves; Service implements
// it.
type VersionControl interface {
	RemoteVersionControl
	InspectRepository(ctx context.Context, path string) (RepositoryInfo, error)
	ListRepositoryScenarios(ctx context.Context, path, branch string) ([]string, error)
	ImportScenario(ctx context.Context, req ImportRequest) (BindingResult, error)
	LinkScenario(ctx context.Context, id, expectedRevision string, req LinkRequest) (BindingResult, error)
	Status(ctx context.Context, id string) (Status, error)
	DiffFile(ctx context.Context, id, path string) (*Change, error)
	CreateBranch(ctx context.Context, id, expectedBinding, name string) (Binding, error)
	SwitchBranch(ctx context.Context, id, expectedRevision, expectedBinding, name string) (BindingResult, error)
	PrepareCommit(ctx context.Context, id, expectedRevision, expectedBinding string, includeSecrets bool) (Preparation, error)
	Commit(ctx context.Context, id, prepID, message string) (CommitInfo, error)
	InspectRemoval(ctx context.Context, id string) (RemovalReport, error)
	UnlinkScenario(ctx context.Context, id, expectedRevision string) error
}

// Service implements VersionControl.
var _ VersionControl = (*Service)(nil)

// Runtime is the narrow view of the orchestrator.
type Runtime interface {
	// IsRunning reports whether scenario id is deployed.
	IsRunning(id string) bool
	// ClearLeftovers removes what the last run of scenario id left on the host.
	ClearLeftovers(ctx context.Context, id string) error
	// CommitAuthor is the commit author the configuration names, as last
	// saved; "" for what it does not.
	CommitAuthor() (name, email string)
}

// Service implements the version-control use cases.
type Service struct {
	cfg     *config.AppConfig
	logger  *slog.Logger
	runtime Runtime
	sources *sources.Coordinator
	opener  domainvcs.Opener
	// repos reads GitHub repositories; nil when the GitHub integration is
	// not ready, in which case no remote operation is ever granted.
	repos domaingithub.Repositories
	now   func() time.Time

	// mu guards the maps below, by scenario id; it is never held while a
	// scenario lock is acquired.
	mu sync.Mutex
	// preparations holds each scenario's latest one.
	preparations map[string]*preparation
	caches       map[string]*storage.BlobCache
	// histories caches the last history read.
	histories map[string]cachedHistory
	// relations caches the latest history comparison of each kind per
	// scenario: a status read after every save must not walk the history.
	relations map[relationKey]cachedRelation
	// publishing marks the scenarios with a push or a pull request creation
	// in flight; the two exclude each other.
	publishing map[string]bool
}

// New builds a Service over the configuration, a logger, the runtime view,
// the source coordinator, the Git adapter opener and the GitHub repository
// reader (nil when the GitHub integration is not ready).
func New(cfg *config.AppConfig, logger *slog.Logger, runtime Runtime, coord *sources.Coordinator, opener domainvcs.Opener, repos domaingithub.Repositories) *Service {
	return &Service{
		cfg:          cfg,
		logger:       logging.WithComponent(logger, "orchestration/vcs"),
		runtime:      runtime,
		sources:      coord,
		opener:       opener,
		repos:        repos,
		now:          time.Now,
		preparations: map[string]*preparation{},
		caches:       map[string]*storage.BlobCache{},
		histories:    map[string]cachedHistory{},
		relations:    map[relationKey]cachedRelation{},
		publishing:   map[string]bool{},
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

// patchLimits are the configured bounds of a rendered diff.
func (s *Service) patchLimits() domainvcs.PatchLimits {
	v := s.cfg.VCS
	return domainvcs.PatchLimits{MaxPatchBytes: v.DiffMaxBytes, MaxFileBytes: v.DiffMaxFileBytes, Timeout: v.DiffTimeout}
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
		return nil, fmt.Errorf("scenario %q: %w", id, ErrRepositoryMissing)
	}
	if err != nil {
		return nil, fmt.Errorf("scenario %q: open private storage: %w: %w", id, ErrRecoveryNeeded, err)
	}
	return store, nil
}

// ignoreFilter reads ancestor rules from head and rules inside src/ from
// their working copies, including uncommitted edits and deletions. Only
// untracked entries can be ignored; the committed ones, those head holds, stay
// in every comparison.
func (s *Service) ignoreFilter(ctx context.Context, id string, store domainvcs.Store, binding Binding, head string, committed []domainvcs.TreeEntry) (func(storage.SourceEntry) bool, error) {
	logging.Trace(ctx, s.logger, "ignore filter", "scenario_id", id, "head", head)
	prefix := domainvcs.SrcPrefix(binding.Path)
	v := s.cfg.VCS
	rules, err := store.IgnoreFiles(head, prefix, v.SubtreeMaxBytes)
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
		return tracked[e.Path] || !matcher.Match(path.Join(prefix, e.Path), e.Stamp.Mode.IsDir())
	}, nil
}

// checkNotRunning refuses an operation that replaces the sources of a deployed
// scenario.
func (s *Service) checkNotRunning(id string) error {
	if s.runtime.IsRunning(id) {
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

// resolveRepositoryPath resolves a user-given local repository path: an
// absolute one that, symlinks followed, lies in a configured root. Nothing
// outside the roots is ever opened.
func (s *Service) resolveRepositoryPath(path string) (string, error) {
	roots, err := s.resolvedRoots()
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("%w: %q is not an absolute path", ErrRepositoryRootDenied, path)
	}
	resolved, err := filepath.EvalSymlinks(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("repository %q: %w", path, domainvcs.ErrNotRepository)
	}
	if err != nil {
		return "", fmt.Errorf("resolve repository path %q: %w", path, err)
	}
	for _, root := range roots {
		if rel, err := filepath.Rel(root, resolved); err == nil && filepath.IsLocal(rel) {
			return resolved, nil
		}
	}
	return "", fmt.Errorf("%w: %q", ErrRepositoryRootDenied, path)
}

// resolvedRoots returns the configured roots that exist, absolute, with
// symlinks resolved, each once.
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
		if !slices.Contains(roots, resolved) {
			roots = append(roots, resolved)
		}
	}
	return roots, nil
}

// repositoriesUnder lists, sorted, the repositories an import accepts among
// roots and the directories directly under them.
func (s *Service) repositoriesUnder(ctx context.Context, roots []string) ([]string, error) {
	candidates := slices.Clone(roots)
	for _, root := range roots {
		entries, err := os.ReadDir(root)
		if err != nil {
			return nil, fmt.Errorf("read repository root: %w", err)
		}
		for _, e := range entries {
			if e.IsDir() {
				candidates = append(candidates, filepath.Join(root, e.Name()))
			}
		}
	}
	slices.Sort(candidates)
	var out []string
	for _, path := range slices.Compact(candidates) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		_, err := s.opener.Inspect(ctx, path)
		switch {
		case err == nil:
			out = append(out, path)
		case !errors.Is(err, domainvcs.ErrNotRepository) && !errors.Is(err, domainvcs.ErrUnsupportedRepository):
			return nil, err
		}
	}
	return out, nil
}

// repositoryError maps an adapter refusal of a source repository.
func repositoryError(err error) error {
	if errors.Is(err, domainvcs.ErrNotRepository) || errors.Is(err, domainvcs.ErrUnsupportedRepository) || errors.Is(err, domainvcs.ErrIncompleteHistory) {
		return fmt.Errorf("%w: %w", ErrRepositoryUnsupported, err)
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

// gitignoreLevels groups the .gitignore files of entries by directory
// depth, shallowest first.
func gitignoreLevels(entries []storage.SourceEntry) [][]storage.SourceEntry {
	var levels [][]storage.SourceEntry
	for _, e := range entries {
		if !e.Stamp.Mode.IsRegular() || path.Base(e.Path) != ".gitignore" {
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
