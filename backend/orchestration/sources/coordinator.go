// Package sources serializes every access to a scenario's source tree --
// management reads and writes, deploy and export snapshots -- under a
// per-scenario lock, and hands out source revisions valid for one process
// (its epoch). A revision check and the write it guards share one critical
// section; a writer outside Heracles is detected by observing the tree
// before and after each operation (storage.Stamp fingerprints). Every write
// is also published to the scenario's watchers (Watch).
package sources

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"heracles/backend/domain/scenario/storage"
	"heracles/backend/domain/vcs"
	"heracles/backend/logging"

	"golang.org/x/sync/semaphore"
)

var (
	// ErrRevisionRequired is returned when a mutation of an existing scenario
	// names no expected revision.
	ErrRevisionRequired = errors.New("an expected source revision is required")
	// ErrStaleRevision is returned when the expected revision is not the
	// scenario's current one: its sources changed since the caller read them,
	// or the backend restarted. Nothing was written.
	ErrStaleRevision = errors.New("scenario sources changed since the given revision")
	// ErrSourceUnstable is returned when the sources changed while an
	// operation was observing them; nothing inconsistent was returned.
	ErrSourceUnstable = storage.ErrSourceUnstable
	// ErrExternalChange is returned when a mutation was applied but other
	// sources changed outside Heracles while it ran: the caller must reload
	// before writing again, so no revision is returned.
	ErrExternalChange = errors.New("scenario sources changed outside Heracles during the write")
)

// catalogWeight is the full weight of the catalog semaphore: a scenario
// operation takes one unit, a library write all of them.
const catalogWeight = 1 << 30

// catalogWrite names a node-type library write in slow-wait warnings.
const catalogWrite = "node-type library write"

// descriptorPath is the descriptor's src/-relative path.
const descriptorPath = "scenario.yaml"

// Coordinator serializes source access per scenario and issues revisions.
// Build exactly one per process, in the composition root, and share it
// between the management surface and the orchestrator.
type Coordinator struct {
	repo *storage.Repository
	// epoch is the random process identity mixed into every revision.
	epoch string
	// stores opens a scenario's private store when recovery replays
	// journaled branch moves.
	stores vcs.StoreOpener

	mu     sync.Mutex
	states map[string]*state

	// catalog guards the shared node-type library: every scenario operation
	// holds one unit, a library write holds all of them; every wait honors ctx.
	catalog *semaphore.Weighted
	// catalogWriter names the library write holding the whole catalog, ""
	// when none does; guarded by mu.
	catalogWriter string

	// watchers are each scenario's source watchers and watcherCount their
	// total; guarded by mu.
	watchers     map[string]map[*Watcher]struct{}
	watcherCount int

	// logger is the fallback when ctx carries none; slowWait is how long a
	// lock wait lasts before it is reported.
	logger   *slog.Logger
	slowWait time.Duration
}

// state is one scenario's coordination record. Its fields other than lock,
// holder, since and refs are guarded by lock. A record leaves the map only
// when no operation holds or waits for it (refs is zero), so two goroutines
// can never hold different locks for the same scenario; one that was
// observed, or has a pending replay, stays until the scenario is removed.
type state struct {
	lock chan struct{}

	// recovered records that RecoverLocal ran for this scenario in this
	// process.
	recovered bool
	// observed records a successful observation since the scenario was last
	// removed or re-created: its record, and recovered with it, is kept.
	observed bool
	// pending records a journaled transaction left half-way whose replay has
	// not succeeded yet: every access replays it first.
	pending bool
	// instance is the scenario's instance identity once read; empty until
	// then and after the scenario is removed or re-created.
	instance string
	// descriptor and typeIDs cache the type ids the descriptor references,
	// valid while the descriptor entry keeps this fingerprint.
	descriptor storage.SourceEntry
	typeIDs    []string

	// holder names the operation holding lock and since when; guarded by
	// the Coordinator's mu, so a waiter can read them.
	holder string
	since  time.Time
	// refs counts the operations holding or waiting for lock; guarded by mu.
	refs int
}

// New builds a Coordinator over repo, with stores for the branch moves a
// recovery replays, logging on logger when ctx carries no logger, and
// warning whenever an operation waits longer than slowWait for a lock. It
// first removes the Create and Import staging directories a previous run
// left behind, so it must run before any Create or Import of this process.
func New(ctx context.Context, repo *storage.Repository, stores vcs.StoreOpener, logger *slog.Logger, slowWait time.Duration) (*Coordinator, error) {
	if err := repo.RecoverStaging(ctx); err != nil {
		return nil, err
	}
	return &Coordinator{
		repo:     repo,
		epoch:    rand.Text(),
		stores:   stores,
		states:   map[string]*state{},
		watchers: map[string]map[*Watcher]struct{}{},
		catalog:  semaphore.NewWeighted(catalogWeight),
		logger:   logging.WithComponent(logger, "orchestration/sources"),
		slowWait: slowWait,
	}, nil
}

// Repo returns the process's single scenario repository.
func (c *Coordinator) Repo() *storage.Repository {
	return c.repo
}

// Read runs fn, a read of scenario id's sources, so that what fn read
// belongs to exactly the returned revision: the source state is observed
// before and after fn under the scenario's lock, and a difference (a writer
// outside Heracles) fails with ErrSourceUnstable instead of returning a mix.
func (c *Coordinator) Read(ctx context.Context, id string, fn func() error) (string, error) {
	return c.read(ctx, id, "", func(storage.SourceState) error { return fn() })
}

// ReadState is Read for a caller that also needs the source state the
// returned revision digests (a listing dating the sources): fn receives it,
// so no second scan is paid for.
func (c *Coordinator) ReadState(ctx context.Context, id string, fn func(storage.SourceState) error) (string, error) {
	return c.read(ctx, id, "", fn)
}

// ReadAt is Read for a caller that must act on exactly the revision its user
// saw (a build): it refuses with ErrStaleRevision, before fn runs, when
// expected is no longer current, and with ErrRevisionRequired when it is
// empty.
func (c *Coordinator) ReadAt(ctx context.Context, id, expected string, fn func() error) (string, error) {
	if expected == "" {
		return "", ErrRevisionRequired
	}
	return c.read(ctx, id, expected, func(storage.SourceState) error { return fn() })
}

// read implements Read, ReadState and ReadAt; an empty expected accepts any
// revision. fn receives the state observed before it runs.
func (c *Coordinator) read(ctx context.Context, id, expected string, fn func(storage.SourceState) error) (string, error) {
	st, before, release, err := c.begin(ctx, id, "read", expected)
	if err != nil {
		return "", err
	}
	defer release()
	if err := c.run(ctx, id, st, func() error { return fn(before) }); err != nil {
		return "", err
	}
	if err := c.unchanged(ctx, id, st, before); err != nil {
		return "", err
	}
	return before.Revision(c.epoch), nil
}

// Mutate runs fn, a write to scenario id's sources, only if expected is the
// scenario's current revision, and returns the revision fn produced. The
// check and the write share one critical section, so two writers holding the
// same revision can never both succeed. scope lists what fn may change; a
// change outside it while fn ran leaves fn's write applied and fails with
// ErrExternalChange. Every change, even one a failed fn left, is published
// to the scenario's watchers.
func (c *Coordinator) Mutate(ctx context.Context, id, expected string, scope Scope, fn func() error) (string, error) {
	if expected == "" {
		return "", ErrRevisionRequired
	}
	st, before, release, err := c.begin(ctx, id, "write", expected)
	if err != nil {
		return "", err
	}
	defer release()
	if err := c.run(ctx, id, st, fn); err != nil {
		c.publishAfterFailure(ctx, id, st, before)
		return "", err
	}
	// Refuse to vouch for changes the scope does not cover.
	after, err := c.observe(ctx, id, st)
	if err != nil {
		return "", err
	}
	c.publish(id, before, after)
	if outside := scope.outside(before, after); len(outside) > 0 {
		return "", fmt.Errorf("scenario %q: %w: %s", id, ErrExternalChange, strings.Join(outside, ", "))
	}
	return after.Revision(c.epoch), nil
}

// Remove runs fn, which deletes scenario id, only if expected is its
// current revision, then ends the scenario's watchers. fn runs under the
// scenario's lock, so a check there that the scenario is not running cannot
// interleave with a deploy.
func (c *Coordinator) Remove(ctx context.Context, id, expected string, fn func() error) error {
	if expected == "" {
		return ErrRevisionRequired
	}
	st, _, release, err := c.begin(ctx, id, "remove", expected)
	if err != nil {
		return err
	}
	defer release()
	if err := c.run(ctx, id, st, fn); err != nil {
		return err
	}
	st.forget()
	c.removeWatchers(id)
	return nil
}

// Create runs fn, which brings scenario id into existence (scaffold or
// import) and must itself refuse an id that already exists, under the
// scenario's lock, and returns the new scenario's revision.
func (c *Coordinator) Create(ctx context.Context, id string, fn func() error) (string, error) {
	st, release, err := c.acquire(ctx, id, "create")
	if err != nil {
		return "", err
	}
	defer release()
	if err := c.run(ctx, id, st, fn); err != nil {
		return "", err
	}
	st.forget()
	after, err := c.observe(ctx, id, st)
	if err != nil {
		return "", err
	}
	st.observed = true
	return after.Revision(c.epoch), nil
}

// Snapshot creates a verified snapshot of scenario id's sources and hands it
// to fn under the scenario's lock, so fn can register its consumer before
// any other access proceeds. A change while the snapshot is taken fails with
// ErrSourceUnstable. If fn fails the snapshot is removed; otherwise fn owns
// it and must Remove it. It returns the revision the snapshot was taken at.
func (c *Coordinator) Snapshot(ctx context.Context, id string, fn func(*storage.Snapshot) error) (string, error) {
	return c.snapshot(ctx, id, "", fn)
}

// SnapshotAt is Snapshot for a consumer that must run exactly the revision
// its user saw (a deploy): it refuses with ErrStaleRevision, before any
// snapshot is taken, when expected is no longer current, and with
// ErrRevisionRequired when it is empty.
func (c *Coordinator) SnapshotAt(ctx context.Context, id, expected string, fn func(*storage.Snapshot) error) (string, error) {
	if expected == "" {
		return "", ErrRevisionRequired
	}
	return c.snapshot(ctx, id, expected, fn)
}

// snapshot implements Snapshot and SnapshotAt; an empty expected accepts any
// revision. A failed removal of the refused snapshot is joined to the error.
func (c *Coordinator) snapshot(ctx context.Context, id, expected string, fn func(*storage.Snapshot) error) (string, error) {
	st, before, release, err := c.begin(ctx, id, "snapshot", expected)
	if err != nil {
		return "", err
	}
	defer release()
	snap, err := c.repo.CreateSnapshot(ctx, id, before)
	if err != nil {
		return "", err
	}
	// Hand the snapshot over only if nothing changed while it was taken.
	err = c.unchanged(ctx, id, st, before)
	if err == nil {
		err = fn(snap)
	}
	if err != nil {
		return "", errors.Join(err, snap.Remove(ctx))
	}
	return before.Revision(c.epoch), nil
}

// UpdateCatalog runs fn, a write to the shared node-type library, while no
// coordinated scenario operation is in progress, waiting no longer than ctx
// allows for them to finish; a write whose ctx ends while it waits never
// runs fn. The revision of every scenario resolving against the written type
// changes as a result, so every source watcher re-reads its revision.
func (c *Coordinator) UpdateCatalog(ctx context.Context, fn func() error) error {
	slow := c.warnIfSlow(ctx, "every scenario operation to end", "", catalogWrite, func() (string, time.Time) { return "scenario operations", time.Time{} })
	err := c.catalog.Acquire(ctx, catalogWeight)
	slow.Stop()
	if err != nil {
		return err
	}
	c.setCatalogWriter(catalogWrite)
	defer func() {
		c.setCatalogWriter("")
		c.catalog.Release(catalogWeight)
		c.recheckWatchers()
	}()
	return fn()
}

// setCatalogWriter records the library write holding the catalog, "" for
// none.
func (c *Coordinator) setCatalogWriter(name string) {
	c.mu.Lock()
	c.catalogWriter = name
	c.mu.Unlock()
}

// acquire locks scenario id for op, then takes a shared unit of the catalog,
// waiting no longer than ctx allows; a caller whose ctx ends releases what it
// holds and never enters its critical section (the semaphore never grants a
// done ctx). The caller runs the returned release when done.
func (c *Coordinator) acquire(ctx context.Context, id, op string) (*state, func(), error) {
	st := c.stateOf(id)
	// Lock order: scenario, then catalog (shared). A library write takes only
	// the catalog, so the two orders can never cross.
	slow := c.warnIfSlow(ctx, "scenario sources", id, op, func() (string, time.Time) { return st.holder, st.since })
	select {
	case st.lock <- struct{}{}:
		slow.Stop()
	case <-ctx.Done():
		slow.Stop()
		c.unref(id, st)
		return nil, nil, ctx.Err()
	}
	// Take a shared unit of the catalog, giving the scenario lock back on
	// failure.
	slow = c.warnIfSlow(ctx, "node-type library", id, op, func() (string, time.Time) { return c.catalogWriter, time.Time{} })
	err := c.catalog.Acquire(ctx, 1)
	slow.Stop()
	if err != nil {
		<-st.lock
		c.unref(id, st)
		return nil, nil, err
	}
	c.setHolder(st, op, time.Now())
	logging.Trace(ctx, c.logger, "sources locked", "scenario_id", id, "op", op)
	release := func() {
		c.setHolder(st, "", time.Time{})
		c.catalog.Release(1)
		<-st.lock
		c.unref(id, st)
	}
	return st, release, nil
}

// stateOf returns scenario id's coordination record, creating it on first
// use, and counts the caller as one of its users until unref.
func (c *Coordinator) stateOf(id string) *state {
	c.mu.Lock()
	defer c.mu.Unlock()
	st, ok := c.states[id]
	if !ok {
		st = &state{lock: make(chan struct{}, 1)}
		c.states[id] = st
	}
	st.refs++
	return st
}

// unref ends one use of scenario id's record, after its lock was given
// back, and drops the record once nothing uses it unless it was observed or
// has a pending replay. The last user's writes happen before this read: each
// user's unref takes mu after them.
func (c *Coordinator) unref(id string, st *state) {
	c.mu.Lock()
	defer c.mu.Unlock()
	st.refs--
	if st.refs == 0 && !st.observed && !st.pending {
		delete(c.states, id)
	}
}

// setHolder records which operation holds st's lock and since when.
func (c *Coordinator) setHolder(st *state, op string, since time.Time) {
	c.mu.Lock()
	st.holder, st.since = op, since
	c.mu.Unlock()
}

// warnIfSlow arms a WARN that op (on scenario id, when not empty) is still
// waiting for what after slowWait, naming the holder that held reports
// (read under mu). The caller stops the timer once the wait ends.
func (c *Coordinator) warnIfSlow(ctx context.Context, what, id, op string, held func() (string, time.Time)) *time.Timer {
	return time.AfterFunc(c.slowWait, func() {
		c.mu.Lock()
		holder, since := held()
		c.mu.Unlock()
		attrs := []any{"for", what, "op", op, "waited", c.slowWait, "held_by", holder}
		if id != "" {
			attrs = append(attrs, "scenario_id", id)
		}
		if !since.IsZero() {
			attrs = append(attrs, "held_for", time.Since(since).Round(time.Millisecond))
		}
		logging.FromContext(ctx, c.logger).Warn("still waiting", attrs...)
	})
}

// begin locks scenario id for op, observes its sources and refuses them
// unless their revision is expected (any, when expected is empty). The
// caller runs release when done.
func (c *Coordinator) begin(ctx context.Context, id, op, expected string) (*state, storage.SourceState, func(), error) {
	st, release, err := c.acquire(ctx, id, op)
	if err != nil {
		return nil, storage.SourceState{}, nil, err
	}
	before, err := c.observe(ctx, id, st)
	st.observed = st.observed || err == nil
	if err == nil && expected != "" && before.Revision(c.epoch) != expected {
		err = fmt.Errorf("scenario %q: %w", id, ErrStaleRevision)
	}
	if err != nil {
		release()
		return nil, storage.SourceState{}, nil, err
	}
	return st, before, release, nil
}

// observe reads scenario id's current source state. On the first access of
// this process it recovers the scenario's local area; while a transaction is
// pending it replays it first. The caller holds the scenario's lock.
func (c *Coordinator) observe(ctx context.Context, id string, st *state) (storage.SourceState, error) {
	if err := c.recoverOnAccess(ctx, id, st); err != nil {
		return storage.SourceState{}, err
	}
	// Fingerprint src/, the instance and the shared types the descriptor
	// references.
	entries, err := c.repo.ScanSource(ctx, id)
	if err != nil {
		return storage.SourceState{}, err
	}
	if st.instance == "" {
		if st.instance, err = c.repo.EnsureInstance(ctx, id); err != nil {
			return storage.SourceState{}, err
		}
	}
	deps, err := c.repo.TypeDependencies(ctx, id, c.referencedTypes(ctx, id, st, entries))
	if err != nil {
		return storage.SourceState{}, err
	}
	return storage.SourceState{Instance: st.instance, Entries: entries, Dependencies: deps}, nil
}

// recoverOnAccess runs the first-access sweep of scenario id's local area
// once per process, and replays a pending transaction until that succeeds.
func (c *Coordinator) recoverOnAccess(ctx context.Context, id string, st *state) error {
	if !st.recovered {
		if err := c.repo.RecoverLocal(ctx, id, c.stores); err != nil {
			return err
		}
		st.recovered, st.pending = true, false
	}
	if st.pending {
		logging.FromContext(ctx, c.logger).Debug("replaying a pending source transaction", "scenario_id", id)
		if err := c.repo.RecoverTransactions(ctx, id, c.stores); err != nil {
			return err
		}
		st.pending = false
	}
	return nil
}

// run executes fn, an operation's body, under scenario id's lock. When fn
// reports storage.ErrRecoveryNeeded its journals are replayed at once, still
// under the lock (never the first-access sweep: a snapshot may be in use).
// A failed replay is joined to fn's error and leaves the scenario pending.
func (c *Coordinator) run(ctx context.Context, id string, st *state, fn func() error) error {
	err := fn()
	if !errors.Is(err, storage.ErrRecoveryNeeded) {
		return err
	}
	st.pending = true
	if rerr := c.repo.RecoverTransactions(ctx, id, c.stores); rerr != nil {
		return errors.Join(err, fmt.Errorf("recovery failed: %w", rerr))
	}
	st.pending = false
	logging.FromContext(ctx, c.logger).Warn("half-applied source transaction replayed", "scenario_id", id, "err", err)
	return err
}

// unchanged observes scenario id again and fails with ErrSourceUnstable,
// naming what changed, when its sources differ from before.
func (c *Coordinator) unchanged(ctx context.Context, id string, st *state, before storage.SourceState) error {
	after, err := c.observe(ctx, id, st)
	if err != nil {
		return err
	}
	if changes := before.Changes(after); len(changes) > 0 {
		return fmt.Errorf("scenario %q: %w: %s", id, ErrSourceUnstable, strings.Join(changes, ", "))
	}
	return nil
}

// referencedTypes returns the type ids the descriptor references,
// re-reading the descriptor only when its fingerprint changed. A descriptor
// that does not decode references no types: the descriptor's own
// fingerprint still covers any change.
func (c *Coordinator) referencedTypes(ctx context.Context, id string, st *state, entries []storage.SourceEntry) []string {
	// Reuse the cached ids while the descriptor's fingerprint is unchanged.
	i := slices.IndexFunc(entries, func(e storage.SourceEntry) bool { return e.Path == descriptorPath })
	if i >= 0 && st.descriptor == entries[i] {
		return st.typeIDs
	}
	ids, err := c.repo.DescriptorTypes(ctx, id)
	if err != nil {
		logging.FromContext(ctx, c.logger).Debug("descriptor not decoded, tracking no shared types", "scenario_id", id, "err", err)
	}
	st.descriptor = storage.SourceEntry{}
	if i >= 0 {
		st.descriptor = entries[i]
	}
	st.typeIDs = ids
	return ids
}

// forget drops what st caches about the scenario's identity and descriptor,
// and marks it unobserved, after the scenario was removed or re-created. The
// caller holds the lock.
func (st *state) forget() {
	st.observed = false
	st.instance = ""
	st.descriptor = storage.SourceEntry{}
	st.typeIDs = nil
}
