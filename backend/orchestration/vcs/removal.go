package vcs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"

	"heracles/backend/domain/scenario/storage"
	domainvcs "heracles/backend/domain/vcs"
)

// RemovalBranch is a local branch as a removal summary shows it.
type RemovalBranch struct {
	Name string
	// Unpublished counts the branch's commits no remote-tracking reference
	// reaches: neither GitHub nor the repository it was linked to holds them.
	Unpublished int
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
	// StorageDamaged reports a linked scenario whose binding or repository is
	// missing or cannot be read: nothing is known of its branches, and it can
	// only be unlinked.
	StorageDamaged bool
	// RemotePending reports a push or a pull request being sent now: the
	// removal is refused until it ends.
	RemotePending bool
	// Token confirms this state to a delete or a replacement; empty when
	// Linked is false.
	Token string
}

// InspectRemoval reports what deleting or unlinking scenario id would put at
// risk -- uncommitted changes, unpublished commits per branch and a pending
// remote operation -- with the token that confirms exactly this state.
func (s *Service) InspectRemoval(ctx context.Context, id string) (RemovalReport, error) {
	var r RemovalReport
	// Whatever src/ holds, since any scenario can be deleted
	rev, err := s.sources.ReadState(ctx, id, func(storage.SourceState) error {
		err := s.inspectLinked(ctx, id, &r)
		if errors.Is(err, ErrNotLinked) {
			return nil
		}
		if errors.Is(err, ErrRepositoryMissing) || errors.Is(err, ErrRecoveryNeeded) {
			r = RemovalReport{Linked: true, StorageDamaged: true, RemotePending: s.isPublishing(id)}
			return nil
		}
		return err
	})
	if err != nil {
		return RemovalReport{}, err
	}
	r.Revision = rev
	return r, nil
}

// inspectLinked fills r for scenario id, ErrNotLinked when it has no Git
// storage. The caller holds the scenario lock.
func (s *Service) inspectLinked(ctx context.Context, id string, r *RemovalReport) error {
	binding, store, err := s.bound(ctx, id)
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()
	r.Linked, r.RemotePending = true, s.isPublishing(id)
	head, err := store.Branch(binding.SelectedBranch())
	if err != nil {
		return err
	}
	working, err := s.repo().ListWorkingFiles(ctx, id, s.cache(id))
	if err != nil {
		return err
	}
	if r.Uncommitted, err = s.uncommitted(ctx, id, store, binding, head); err != nil {
		return err
	}
	if r.Branches, err = removalBranches(store); err != nil {
		return err
	}
	// Computed from what this very section read: the summary and the token
	// describe the same state.
	r.Token, err = s.removalTokenOf(ctx, id, binding, store, working)
	return err
}

// removalBranches lists the local branches with their unpublished commits.
func removalBranches(store domainvcs.Store) ([]RemovalBranch, error) {
	refs, err := store.Branches()
	if err != nil {
		return nil, err
	}
	remote, err := store.RemoteRefs()
	if err != nil {
		return nil, err
	}
	heads := make([]string, len(refs))
	for i, ref := range refs {
		heads[i] = ref.Hash
	}
	counts, err := store.Unpublished(heads, slices.Collect(maps.Values(remote)))
	if err != nil {
		return nil, err
	}
	out := make([]RemovalBranch, len(refs))
	for i, ref := range refs {
		out[i] = RemovalBranch{Name: ref.Name, Unpublished: counts[i]}
	}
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

// GuardRemoval checks that scenario id may be removed: a linked one needs
// the current InspectRemoval token and no remote operation in flight, any
// other needs nothing. The caller holds the scenario lock.
func (s *Service) GuardRemoval(ctx context.Context, id, token string) error {
	binding, err := s.readBinding(ctx, id)
	if errors.Is(err, ErrNotLinked) {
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
	if s.isPublishing(id) {
		return ErrRemoteOperationPending
	}
	// The storage these records belong to is about to go.
	s.forget(id)
	return nil
}

// UnlinkScenario takes scenario id's Git storage away at expectedRevision and
// keeps its sources; the scenario as it was, still linked, is in the trash
// (storage.Unlink). It is allowed while the scenario is deployed, and when its
// storage does not open. Nothing on GitHub is touched.
func (s *Service) UnlinkScenario(ctx context.Context, id, expectedRevision string) error {
	return s.sources.HoldAt(ctx, id, expectedRevision, func() error {
		if s.isPublishing(id) {
			return ErrRemoteOperationPending
		}
		if err := s.repo().Unlink(ctx, id); err != nil {
			return err
		}
		s.forget(id)
		return nil
	})
}

// forget drops every in-memory record of scenario id: its blob cache,
// preparation, history and cached remote comparisons.
func (s *Service) forget(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.caches, id)
	delete(s.preparations, id)
	delete(s.histories, id)
	for key := range s.relations {
		if key.id == id {
			delete(s.relations, key)
		}
	}
}
