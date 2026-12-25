package vcs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"

	"heracles/backend/domain/scenario/storage"
	domainvcs "heracles/backend/domain/vcs"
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

// RemovalReport is what deleting, replacing or unlinking a scenario takes away
// from it, and the token that confirms exactly this state to an unlink.
type RemovalReport struct {
	Revision string
	// Linked is false for a scenario without Git storage.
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
	// Token confirms this state to UnlinkScenario; empty when Linked is false.
	Token string
}

// InspectRemoval reports what deleting or unlinking scenario id would put at
// risk -- uncommitted changes, unpublished commits per branch, the remote
// state and pending remote operations -- with the token that confirms exactly
// this state.
func (s *Service) InspectRemoval(ctx context.Context, id string) (RemovalReport, error) {
	var r RemovalReport
	// Whatever src/ holds, since any scenario can be deleted
	rev, err := s.sources.ReadState(ctx, id, func(storage.SourceState) error {
		binding, err := s.readBinding(ctx, id)
		if errors.Is(err, ErrNotLinked) {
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
		working, err := s.repo().ListWorkingFiles(ctx, id, s.cache(id))
		if err != nil {
			return err
		}
		if r.Uncommitted, err = s.uncommitted(ctx, id, store, binding, current.Hash, s.cache(id)); err != nil {
			return err
		}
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
		r.Token, err = s.removalTokenOf(ctx, id, binding, store, working)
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

// removalTokenOf hashes everything a removal summary shows: the sources'
// content, the binding state, every branch and remote-tracking reference,
// and the remote state. The caller holds the lock.
func (s *Service) removalTokenOf(ctx context.Context, id string, binding Binding, store domainvcs.Store, working []domainvcs.WorkingFile) (string, error) {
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
	return hex.EncodeToString(h.Sum(nil)), nil
}

// GuardRemoval runs remove, which takes scenario id or its Git storage away,
// unless the scenario is deployed (ErrDeployActive) or is sending a push or a
// pull request (ErrRemoteOperationPending), then drops what the service keeps
// of it in memory. It reads nothing of the scenario, so a damaged one can be
// removed. The caller holds the scenario lock.
func (s *Service) GuardRemoval(id string, remove func() error) error {
	if err := s.checkNotRunning(id); err != nil {
		return err
	}
	if s.isPublishing(id) {
		return ErrRemoteOperationPending
	}
	if err := remove(); err != nil {
		return err
	}
	s.forget(id)
	return nil
}

// checkRemovalToken refuses an unlink of scenario id, linked by binding, unless
// token is the current InspectRemoval's. The caller holds the scenario lock.
func (s *Service) checkRemovalToken(ctx context.Context, id string, binding Binding, token string) error {
	if token == "" {
		return fmt.Errorf("scenario %q: %w", id, ErrHistoryLossUnacknowledged)
	}
	store, err := s.openStore(ctx, id)
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()
	working, err := s.repo().ListWorkingFiles(ctx, id, s.cache(id))
	if err != nil {
		return err
	}
	current, err := s.removalTokenOf(ctx, id, binding, store, working)
	if err != nil {
		return err
	}
	if current != token {
		return ErrRemovalStale
	}
	return nil
}

// UnlinkScenario removes scenario id's Git storage for good, keeps its
// sources and returns their revision. Nothing on GitHub is touched.
func (s *Service) UnlinkScenario(ctx context.Context, id, expectedRevision, token string) (string, error) {
	ctx, cancel := s.withTimeout(ctx)
	defer cancel()
	if err := s.checkNotRunning(id); err != nil {
		return "", err
	}
	return s.sources.ReadAt(ctx, id, expectedRevision, func() error {
		binding, err := s.readBinding(ctx, id)
		if err != nil {
			return err
		}
		if err := s.checkRemovalToken(ctx, id, binding, token); err != nil {
			return err
		}
		return s.GuardRemoval(id, func() error { return s.repo().RemoveGitArea(ctx, id) })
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
