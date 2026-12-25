// Package sources serializes every access to a scenario's source tree --
// management reads and writes, deploy and export snapshots -- under a
// per-scenario lock, and hands out source revisions valid for one process
// (its epoch). A revision check and the write it guards share one critical
// section; a writer outside Heracles is detected by observing the tree
// before and after each operation (storage.Stamp fingerprints). Every
// observation is published to the scenario's watchers (Watch).
package sources

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"heracles/backend/domain/scenario/storage"
	"heracles/backend/domain/vcs"
	"heracles/backend/logging"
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
	// sources changed outside Heracles while it ran, or could not be read
	// after it: the caller must reload before writing again, so no revision
	// is returned.
	ErrExternalChange = errors.New("scenario sources changed outside Heracles during the write")
)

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

	// watchers are each scenario's source watchers; guarded by mu.
	watchers map[string]map[*Watcher]struct{}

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
// first removes what a previous run left half created or half purged, so it must
// run before anything of this process creates or purges a scenario.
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
// outside Heracles) after an fn that succeeded fails with ErrSourceUnstable.
// fn's own error is returned as it is, without comparing.
func (c *Coordinator) Read(ctx context.Context, id string, fn func() error) (string, error) {
	return c.read(ctx, id, "", checked(fn))
}

// checked returns fn as an operation on the state observed before it, refused
// when the sources hold what no source may (storage.SourceState.Check).
func checked(fn func() error) func(storage.SourceState) error {
	return func(st storage.SourceState) error {
		if err := st.Check(); err != nil {
			return err
		}
		return fn()
	}
}

// ReadState is Read for a caller that also needs the source state the
// returned revision digests (a listing dating the sources): fn receives it,
// so no second scan is paid for, and decides what a scenario that does not pass
// its Check, a damaged one included, is to it.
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
	return c.read(ctx, id, expected, checked(fn))
}

// Access runs fn under scenario id's lock, for a read that needs no revision
// and checks what it reads by itself (a download): the sources are recovered
// but not observed, so a change to any other file does not refuse it.
func (c *Coordinator) Access(ctx context.Context, id string, fn func() error) error {
	st, release, err := c.acquire(ctx, id, "read")
	if err != nil {
		return err
	}
	defer release()
	if err := c.recoverOnAccess(ctx, id, st); err != nil {
		return err
	}
	return fn()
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

// Hold runs fn, which reads or writes only what the scenario keeps beside its
// sources, under scenario id's lock. A source changed meanwhile outside
// Heracles does not concern fn, whose own outcome is the one returned; a
// damaged scenario (storage.SourceState.Damage) is refused.
func (c *Coordinator) Hold(ctx context.Context, id string, fn func() error) error {
	return c.hold(ctx, id, "", func(st storage.SourceState) error {
		if st.Damage != nil {
			return st.Damage
		}
		return fn()
	})
}

// HoldAt is Hold for a write its user confirmed at the revision expected
// (ErrRevisionRequired, ErrStaleRevision), which a damaged scenario takes too:
// an unlink, which takes the damaged area away.
func (c *Coordinator) HoldAt(ctx context.Context, id, expected string, fn func() error) error {
	if expected == "" {
		return ErrRevisionRequired
	}
	return c.hold(ctx, id, expected, func(storage.SourceState) error { return fn() })
}

// hold implements Hold and HoldAt; an empty expected accepts any revision. fn
// receives the state observed before it runs.
func (c *Coordinator) hold(ctx context.Context, id, expected string, fn func(storage.SourceState) error) error {
	st, before, release, err := c.begin(ctx, id, "hold", expected)
	if err != nil {
		return err
	}
	defer release()
	return c.run(ctx, id, st, func() error { return fn(before) })
}

// Mutate runs fn, a write to scenario id's sources, only if expected is the
// scenario's current revision, and returns the revision fn produced. The
// check and the write share one critical section, so two writers holding the
// same revision can never both succeed. scope lists what fn may change; a
// change outside it while fn ran leaves fn's write applied and fails with
// ErrExternalChange.
func (c *Coordinator) Mutate(ctx context.Context, id, expected string, scope Scope, fn func() error) (string, error) {
	if expected == "" {
		return "", ErrRevisionRequired
	}
	st, before, release, err := c.begin(ctx, id, "write", expected)
	if err != nil {
		return "", err
	}
	defer release()
	fnErr := c.run(ctx, id, st, func() error { return checked(fn)(before) })
	// Observed even when fn failed: what it left is published, and the write
	// of a caller that went away too.
	after, err := c.observe(context.WithoutCancel(ctx), id, st)
	switch {
	case fnErr != nil:
		return "", fnErr
	case err != nil:
		return "", fmt.Errorf("scenario %q: %w: %s", id, ErrExternalChange, err.Error())
	}
	// Refuse to vouch for changes the scope does not cover.
	if outside := scope.outside(before, after); len(outside) > 0 {
		return "", fmt.Errorf("scenario %q: %w: %s", id, ErrExternalChange, strings.Join(outside, ", "))
	}
	return after.Revision(c.epoch), nil
}

// Remove runs fn, which deletes scenario id, only if expected is its
// current revision, then ends the scenario's watchers. fn runs under the
// scenario's lock, so a check there that the scenario is not running cannot
// interleave with a deploy. A scenario that does not pass its Check, a damaged
// one included, is removed like any other.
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

// Create runs fn, which brings scenario id into existence and must itself refuse
// an id that already exists, under the scenario's lock.
func (c *Coordinator) Create(ctx context.Context, id string, fn func() error) error {
	st, release, err := c.acquire(ctx, id, "create")
	if err != nil {
		return err
	}
	defer release()
	if err := fn(); err != nil {
		return err
	}
	st.forget()
	return nil
}

// Snapshot creates a verified snapshot of scenario id's sources and hands it
// to fn under the scenario's lock, so fn can register its consumer before
// any other access proceeds. A change while the snapshot is taken fails with
// ErrSourceUnstable. If fn fails the snapshot is removed; otherwise fn's caller
// owns it and must Remove it. It returns the revision the snapshot was taken at.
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
// revision.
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
		snap.Remove(ctx)
		return "", err
	}
	return before.Revision(c.epoch), nil
}

// acquire locks scenario id for op, waiting no longer than ctx allows; a
// caller whose ctx ends never enters its critical section. The caller runs
// the returned release when done.
func (c *Coordinator) acquire(ctx context.Context, id, op string) (*state, func(), error) {
	st := c.stateOf(id)
	slow := c.warnIfSlow(ctx, id, op, st)
	defer slow.Stop()
	select {
	case st.lock <- struct{}{}:
	case <-ctx.Done():
		c.unref(id, st)
		return nil, nil, ctx.Err()
	}
	release := func() {
		c.setHolder(st, "", time.Time{})
		<-st.lock
		c.unref(id, st)
	}
	// A free lock and a done ctx are both ready: the choice is random.
	if err := ctx.Err(); err != nil {
		release()
		return nil, nil, err
	}
	c.setHolder(st, op, time.Now())
	logging.Trace(ctx, c.logger, "sources locked", "scenario_id", id, "op", op)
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

// warnIfSlow arms a WARN that op is still waiting for scenario id's lock st
// after slowWait, naming its holder. The caller stops the timer once the wait
// ends.
func (c *Coordinator) warnIfSlow(ctx context.Context, id, op string, st *state) *time.Timer {
	return time.AfterFunc(c.slowWait, func() {
		c.mu.Lock()
		holder, since := st.holder, st.since
		c.mu.Unlock()
		attrs := []any{"for", "scenario sources", "op", op, "waited", c.slowWait, "held_by", holder, "scenario_id", id}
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

// observe reads scenario id's current source state and publishes its revision
// to the scenario's watchers. On the first access of this process it recovers
// the scenario's local area; while a transaction is pending it replays it
// first. A failed recovery is the state's Damage. The caller holds the
// scenario's lock.
func (c *Coordinator) observe(ctx context.Context, id string, st *state) (storage.SourceState, error) {
	damage := c.recoverOnAccess(ctx, id, st)
	// Fingerprint src/ and the instance.
	entries, err := c.repo.ScanSource(ctx, id)
	if err != nil {
		return storage.SourceState{}, err
	}
	if st.instance == "" {
		if st.instance, err = c.repo.EnsureInstance(ctx, id); err != nil {
			return storage.SourceState{}, err
		}
	}
	observed := storage.SourceState{Instance: st.instance, Entries: entries, Damage: damage}
	c.publish(id, observed)
	return observed, nil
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
// reports storage.ErrHalfApplied its journals are replayed at once, still
// under the lock (never the first-access sweep: a snapshot may be in use), and
// for a caller that went away too, which completes what fn did. A failed replay
// is ErrRecoveryNeeded and leaves the scenario pending.
func (c *Coordinator) run(ctx context.Context, id string, st *state, fn func() error) error {
	err := fn()
	if !errors.Is(err, storage.ErrHalfApplied) {
		return err
	}
	st.pending = true
	if rerr := c.repo.RecoverTransactions(context.WithoutCancel(ctx), id, c.stores); rerr != nil {
		return fmt.Errorf("%w: %w", storage.ErrRecoveryNeeded, errors.Join(err, rerr))
	}
	st.pending = false
	logging.FromContext(ctx, c.logger).Warn("half-applied source transaction replayed", "scenario_id", id, "err", err)
	return nil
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

// forget drops what st caches about the scenario's identity, and marks it
// unobserved, after the scenario was removed or re-created. The caller holds
// the lock.
func (st *state) forget() {
	st.observed = false
	st.instance = ""
}
