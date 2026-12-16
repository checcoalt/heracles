package vcs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"sort"
	"time"

	"heracles/backend/domain/scenario/storage"
	domainvcs "heracles/backend/domain/vcs"
	"heracles/backend/orchestration/editing"
)

// RemovalBranch is a local branch as a removal summary shows it.
type RemovalBranch struct {
	Name string
	Head string
	// Unpublished counts, capped, the branch's commits no remote-tracking
	// reference reaches (the base head, for a local-repository link).
	Unpublished int
	Capped      bool
	Selected    bool
	Base        bool
}

// RemovalReport is what deleting or unlinking scenario id would put at
// risk, and the token that confirms exactly this state.
type RemovalReport struct {
	Revision string
	// Linked is false for a scenario without Git storage: its removal needs
	// no token and keeps no recovery.
	Linked      bool
	Uncommitted []Change
	Branches    []RemovalBranch
	// Remote is what this installation last knew of the remote, nil for a
	// scenario linked to a local repository. An unknown or stale remote
	// state does not prove that anything is published.
	Remote *RemoteStatus
	// RemotePending reports a push or pull request creation still to be
	// verified: the removal is refused until it is.
	RemotePending bool
	// RecoveryDir is where the recovery archive would be written; empty
	// when none is configured, which refuses the removal.
	RecoveryDir string
	// Token confirms this state to DeleteScenario or UnlinkScenario; present
	// for every scenario, linked or not, since it covers the editing
	// sessions too.
	Token string
	// Sessions are the editing sessions open on the scenario, the caller's
	// own marked as requester (editing.Session.Blocks says which refuse).
	Sessions []editing.Session
}

// UnlinkResult is an unlink's outcome.
type UnlinkResult struct {
	Revision string
	// Recovery names the archive written before the Git storage went.
	Recovery string
}

// RecoveryList is the recovery archives of vcs.recovery_dir.
type RecoveryList struct {
	// Configured is false when no vcs.recovery_dir is set: nothing can be
	// listed, and a linked scenario cannot be removed.
	Configured bool
	Recoveries []RecoveryInfo
}

// RecoveryInfo describes a recovery archive.
type RecoveryInfo struct {
	Name      string
	Size      int64
	Scenario  string
	Reason    string
	CreatedAt time.Time
	Revision  string
	Branches  []RecoveryBranch
	// Damaged reports an archive whose manifest cannot be read.
	Damaged bool
}

// InspectRemoval reports what deleting or unlinking scenario id would put at
// risk -- editing sessions, uncommitted changes, unpublished commits per
// branch, the remote state and pending remote operations -- with the token
// that confirms exactly this state.
func (s *Service) InspectRemoval(ctx context.Context, id, requester string) (RemovalReport, error) {
	var r RemovalReport
	rev, err := s.sources.Read(ctx, id, func() error {
		repo := s.repo()
		instance, err := repo.EnsureInstance(ctx, id)
		if err != nil {
			return err
		}
		if r.Sessions, err = s.editing.Sessions(ctx, id, instance, requester); err != nil {
			return err
		}
		binding, err := repo.ReadBinding(ctx, id, instance)
		if errors.Is(err, ErrNotLinked) {
			r.Token = unlinkedRemovalToken(instance, r.Sessions)
			return nil
		}
		if err != nil {
			return err
		}
		store, err := s.openStore(ctx, id)
		if err != nil {
			return err
		}
		defer func() { _ = store.Close() }()
		r.Linked, r.RecoveryDir = true, s.cfg.VCS.RecoveryDir
		_, current, err := heads(store, binding)
		if err != nil {
			return err
		}
		committed, err := subtreeOrEmpty(store, current.Hash, srcPrefix(binding))
		if err != nil {
			return err
		}
		working, err := repo.ListWorkingFiles(ctx, id, s.cache(id))
		if err != nil {
			return err
		}
		versioned, err := s.workingFiles(ctx, id, store, binding, current.Hash, s.cache(id))
		if err != nil {
			return err
		}
		r.Uncommitted = domainvcs.Compare(versioned, committed)
		if r.Branches, err = s.removalBranches(store, binding); err != nil {
			return err
		}
		if binding.Remote.IsSet() {
			if r.Remote, err = s.remoteStatus(ctx, id, binding, store, current); err != nil {
				return err
			}
			r.RemotePending = r.Remote.Pending != nil || r.Remote.PendingPullRequest != nil
		}
		// Computed from what this very section read: the summary and the
		// token describe the same state.
		r.Token, err = s.removalTokenOf(ctx, id, binding, store, working, r.Sessions)
		return err
	})
	if err != nil {
		return RemovalReport{}, err
	}
	r.Revision = rev
	return r, nil
}

// removalBranches lists the local branches with their unpublished commits:
// those no remote-tracking reference reaches, nor, for a scenario without a
// remote, the base branch's head.
func (s *Service) removalBranches(store domainvcs.Store, b Binding) ([]RemovalBranch, error) {
	refs, err := store.Branches()
	if err != nil {
		return nil, repositoryError(err)
	}
	remote, err := store.RemoteRefs()
	if err != nil {
		return nil, err
	}
	published := make([]string, 0, len(remote)+1)
	for _, h := range remote {
		published = append(published, h)
	}
	// A local-repository link has no tracking reference: its base stands
	// for the source repository.
	if !b.Remote.IsSet() {
		if baseHead, err := store.Branch(b.BaseBranch); err == nil {
			published = append(published, baseHead)
		}
	}
	limit := s.cfg.VCS.HistoryPageSize
	out := make([]RemovalBranch, 0, len(refs))
	for _, ref := range refs {
		n, capped, err := store.Unpublished(ref.Hash, published, limit)
		if err != nil {
			return nil, err
		}
		out = append(out, RemovalBranch{Name: ref.Name, Head: ref.Hash, Unpublished: n, Capped: capped,
			Selected: ref.Name == b.SelectedBranch(), Base: ref.Name == b.BaseBranch})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// unlinkedRemovalToken is the token of a scenario without Git storage: its
// instance and its editing sessions, which are all a removal of it can put
// at risk.
func unlinkedRemovalToken(instance string, sessions []editing.Session) string {
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "instance %s\n", instance)
	writeSessions(h, sessions)
	return hex.EncodeToString(h.Sum(nil))
}

// writeSessions feeds the editing sessions' identities and generations into
// a token: a session opened, closed, released, or reporting again gives
// another token.
func writeSessions(h io.Writer, sessions []editing.Session) {
	ids := make([]string, 0, len(sessions))
	byID := make(map[string]uint64, len(sessions))
	for _, cur := range sessions {
		ids = append(ids, cur.ID)
		byID[cur.ID] = cur.Generation
	}
	sort.Strings(ids)
	for _, id := range ids {
		_, _ = fmt.Fprintf(h, "session %s %d\n", id, byID[id])
	}
}

// removalTokenOf hashes everything a removal summary shows: the sources'
// content, the binding state, every branch and remote-tracking reference,
// the remote state and the editing sessions. The caller holds the lock.
func (s *Service) removalTokenOf(ctx context.Context, id string, binding Binding, store domainvcs.Store, working []domainvcs.WorkingFile, sessions []editing.Session) (string, error) {
	branches, err := store.Branches()
	if err != nil {
		return "", repositoryError(err)
	}
	remote, err := store.RemoteRefs()
	if err != nil {
		return "", err
	}
	state, err := s.repo().ReadRemoteState(ctx, id, binding.Instance, binding.Remote)
	if err != nil {
		return "", err
	}
	// A hash's Write never fails.
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "binding %s\n", binding.State)
	files := append([]domainvcs.WorkingFile(nil), working...)
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	for _, f := range files {
		_, _ = fmt.Fprintf(h, "file %s %s %d\n", f.Path, f.Hash, f.Mode)
	}
	for _, b := range branches {
		_, _ = fmt.Fprintf(h, "branch %s %s\n", b.Name, b.Hash)
	}
	names := make([]string, 0, len(remote))
	for name := range remote {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		_, _ = fmt.Fprintf(h, "remote %s %s\n", name, remote[name])
	}
	encoded, err := json.Marshal(state)
	if err != nil {
		return "", err
	}
	_, _ = fmt.Fprintf(h, "state %s\n", encoded)
	writeSessions(h, sessions)
	return hex.EncodeToString(h.Sum(nil)), nil
}

// GuardRemoval checks that scenario id may be removed at revision rev and
// returns the name of the recovery archive it wrote, "" for an unlinked
// scenario. No other editing session may hold it; a linked scenario needs
// the current InspectRemoval token, no pending remote operation, and a
// verified archive in vcs.recovery_dir. The caller holds the scenario lock.
func (s *Service) GuardRemoval(ctx context.Context, id, rev, token, requester, reason string) (string, error) {
	repo := s.repo()
	instance, err := repo.EnsureInstance(ctx, id)
	if err != nil {
		return "", err
	}
	sessions, err := s.editing.Sessions(ctx, id, instance, requester)
	if err != nil {
		return "", err
	}
	if err := editing.RefuseRemoval(sessions); err != nil {
		return "", fmt.Errorf("scenario %q: %w", id, err)
	}
	binding, err := repo.ReadBinding(ctx, id, instance)
	if errors.Is(err, ErrNotLinked) {
		if token != "" && token != unlinkedRemovalToken(instance, sessions) {
			return "", ErrRemovalStale
		}
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if token == "" {
		return "", fmt.Errorf("scenario %q: %w", id, ErrHistoryLossUnacknowledged)
	}
	store, err := s.openStore(ctx, id)
	if err != nil {
		return "", err
	}
	working, err := repo.ListWorkingFiles(ctx, id, s.cache(id))
	if err != nil {
		_ = store.Close()
		return "", err
	}
	current, err := s.removalTokenOf(ctx, id, binding, store, working, sessions)
	if err != nil {
		_ = store.Close()
		return "", err
	}
	branches, err := store.Branches()
	_ = store.Close()
	if err != nil {
		return "", repositoryError(err)
	}
	if current != token {
		return "", ErrRemovalStale
	}
	state, err := repo.ReadRemoteState(ctx, id, binding.Instance, binding.Remote)
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	publishing := s.publishing[id] != 0
	s.mu.Unlock()
	if state.Pending != nil || state.PendingPullRequest != nil || publishing {
		return "", ErrRemoteOperationPending
	}
	dir := s.cfg.VCS.RecoveryDir
	if dir == "" {
		return "", fmt.Errorf("%w: vcs.recovery_dir is not configured", ErrRecoveryFailed)
	}
	info := storage.RecoveryInfo{Reason: reason, Revision: rev}
	for _, b := range branches {
		info.Branches = append(info.Branches, storage.RecoveryBranch{Name: b.Name, Head: b.Hash})
	}
	path, err := repo.WriteRecovery(ctx, id, dir, info, s.now())
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrRecoveryFailed, err)
	}
	// The storage these records belong to is about to go.
	s.forget(id)
	return filepath.Base(path), nil
}

// UnlinkScenario removes scenario id's Git storage and keeps its sources,
// after GuardRemoval wrote a recovery archive. Nothing on GitHub is touched.
func (s *Service) UnlinkScenario(ctx context.Context, id, expectedRevision, token, requester string) (UnlinkResult, error) {
	ctx, cancel := s.withTimeout(ctx)
	defer cancel()
	if err := s.checkNotRunning(id); err != nil {
		return UnlinkResult{}, err
	}
	var out UnlinkResult
	rev, err := s.sources.ReadAt(ctx, id, expectedRevision, func() error {
		if err := s.checkNotRunning(id); err != nil {
			return err
		}
		instance, err := s.repo().EnsureInstance(ctx, id)
		if err != nil {
			return err
		}
		if _, err := s.repo().ReadBinding(ctx, id, instance); err != nil {
			return err
		}
		if out.Recovery, err = s.GuardRemoval(ctx, id, expectedRevision, token, requester, storage.RecoveryForUnlink); err != nil {
			return err
		}
		return s.repo().RemoveGitArea(ctx, id)
	})
	if err != nil {
		return UnlinkResult{}, err
	}
	s.forget(id)
	out.Revision = rev
	return out, nil
}

// forget drops every in-memory record of scenario id: its blob cache,
// preparations and cached remote comparisons.
func (s *Service) forget(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.caches, id)
	for key, p := range s.preparations {
		if p.summary.ScenarioID == id {
			delete(s.preparations, key)
		}
	}
	for key := range s.relations {
		if key.id == id {
			delete(s.relations, key)
		}
	}
}

// dropCache drops scenario id's blob cache after its sources were replaced.
func (s *Service) dropCache(id string) {
	s.mu.Lock()
	delete(s.caches, id)
	s.mu.Unlock()
}

// ListRecoveries lists the recovery archives of vcs.recovery_dir, newest
// first.
func (s *Service) ListRecoveries(ctx context.Context) (RecoveryList, error) {
	if err := ctx.Err(); err != nil {
		return RecoveryList{}, err
	}
	dir := s.cfg.VCS.RecoveryDir
	if dir == "" {
		return RecoveryList{}, nil
	}
	list, err := storage.ListRecoveries(ctx, dir)
	if err != nil {
		return RecoveryList{}, err
	}
	out := RecoveryList{Configured: true, Recoveries: make([]RecoveryInfo, 0, len(list))}
	for _, r := range list {
		m := r.Manifest
		out.Recoveries = append(out.Recoveries, RecoveryInfo{Name: r.Name, Size: r.Size, Scenario: m.Scenario, Reason: m.Reason, CreatedAt: m.CreatedAt,
			Revision: m.Revision, Branches: m.Branches, Damaged: r.Damaged})
	}
	return out, nil
}

// RestoreRecovery restores recovery archive name as the new scenario newID,
// with a new instance identity, verifying every entry while unpacking. It
// works offline.
func (s *Service) RestoreRecovery(ctx context.Context, name, newID string) (LinkResult, error) {
	if err := ctx.Err(); err != nil {
		return LinkResult{}, err
	}
	repo := s.repo()
	path, err := storage.RecoveryPath(ctx, s.cfg.VCS.RecoveryDir, name)
	if err != nil {
		return LinkResult{}, err
	}
	ctx, cancel := s.withTimeout(ctx)
	defer cancel()
	staging, err := repo.NewImportStaging(ctx, newID, false)
	if err != nil {
		return LinkResult{}, err
	}
	defer staging.Discard()
	binding, state, _, err := staging.ExtractRecovery(ctx, path)
	if err != nil {
		return LinkResult{}, err
	}
	if err := ctx.Err(); err != nil {
		return LinkResult{}, err
	}
	rev, err := s.sources.Create(ctx, newID, func() error {
		return staging.Publish(ctx, repo, newID, binding, state)
	})
	if err != nil {
		return LinkResult{}, err
	}
	instance, err := repo.EnsureInstance(ctx, newID)
	if err != nil {
		return LinkResult{}, err
	}
	written, err := repo.ReadBinding(ctx, newID, instance)
	if err != nil {
		return LinkResult{}, err
	}
	return LinkResult{Revision: rev, Binding: written}, nil
}
