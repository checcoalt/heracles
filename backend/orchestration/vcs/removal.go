package vcs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"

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
	// no token.
	Linked      bool
	Uncommitted []Change
	Branches    []RemovalBranch
	// Remote is what this installation last knew of the remote, nil for a
	// scenario linked to a local repository. An unknown or stale remote
	// state does not prove that anything is published.
	Remote *RemoteStatus
	// RemotePending reports a push or a pull request being sent now: the
	// removal is refused until it ends.
	RemotePending bool
	// Token confirms this state to DeleteScenario or UnlinkScenario; present
	// for every scenario, linked or not, since it covers the editing
	// sessions too.
	Token string
	// Sessions are the editing sessions open on the scenario, the caller's
	// own marked as requester (editing.Session.Blocks says which refuse).
	Sessions []editing.Session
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
		r.Linked = true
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
			r.RemotePending = s.isPublishing(id)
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

// GuardRemoval checks that scenario id may be removed: no other editing
// session holds it, and a linked scenario has the current InspectRemoval
// token and no remote operation in flight. The caller holds the scenario
// lock.
func (s *Service) GuardRemoval(ctx context.Context, id, token, requester string) error {
	repo := s.repo()
	instance, err := repo.EnsureInstance(ctx, id)
	if err != nil {
		return err
	}
	sessions, err := s.editing.Sessions(ctx, id, instance, requester)
	if err != nil {
		return err
	}
	if err := editing.RefuseRemoval(sessions); err != nil {
		return fmt.Errorf("scenario %q: %w", id, err)
	}
	binding, err := repo.ReadBinding(ctx, id, instance)
	if errors.Is(err, ErrNotLinked) {
		if token != "" && token != unlinkedRemovalToken(instance, sessions) {
			return ErrRemovalStale
		}
		return nil
	}
	if err != nil {
		return err
	}
	if token == "" {
		return fmt.Errorf("scenario %q: %w", id, ErrHistoryLossUnacknowledged)
	}
	store, err := s.openStore(ctx, id)
	if err != nil {
		return err
	}
	working, err := repo.ListWorkingFiles(ctx, id, s.cache(id))
	if err != nil {
		_ = store.Close()
		return err
	}
	current, err := s.removalTokenOf(ctx, id, binding, store, working, sessions)
	if err != nil {
		_ = store.Close()
		return err
	}
	_ = store.Close()
	if current != token {
		return ErrRemovalStale
	}
	if s.isPublishing(id) {
		return ErrRemoteOperationPending
	}
	// The storage these records belong to is about to go.
	s.forget(id)
	return nil
}

// UnlinkScenario removes scenario id's Git storage for good, keeps its
// sources and returns their revision. Nothing on GitHub is touched.
func (s *Service) UnlinkScenario(ctx context.Context, id, expectedRevision, token, requester string) (string, error) {
	ctx, cancel := s.withTimeout(ctx)
	defer cancel()
	if err := s.checkNotRunning(id); err != nil {
		return "", err
	}
	return s.sources.ReadAt(ctx, id, expectedRevision, func() error {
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
		if err := s.GuardRemoval(ctx, id, token, requester); err != nil {
			return err
		}
		return s.repo().RemoveGitArea(ctx, id)
	})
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
