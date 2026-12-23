package sources

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"

	"heracles/backend/domain/scenario/storage"
)

// Watcher bounds: a scenario's open editors plus an agent or two, and the
// whole backend's. A watcher costs one goroutine of its caller and a record.
const (
	maxScenarioWatchers = 16
	maxWatchers         = 256
)

// filesDir is the src/-relative directory of a scenario's files.
const filesDir = "files"

var (
	// ErrTooManyWatchers is returned when a scenario, or the backend, already
	// has its maximum number of source watchers.
	ErrTooManyWatchers = errors.New("too many watchers of scenario sources")
	// ErrScenarioRemoved ends a watcher whose scenario was deleted.
	ErrScenarioRemoved = fmt.Errorf("scenario was removed: %w", fs.ErrNotExist)
)

// Part is a set of the areas of a scenario's sources a change touched.
type Part uint8

// The areas of a scenario's sources.
const (
	// PartDescriptor is scenario.yaml: the topology or the metadata.
	PartDescriptor Part = 1 << iota
	// PartFiles is src/files/.
	PartFiles
	// PartNodeTypes is src/nodes/, or a shared node type the scenario uses.
	PartNodeTypes
	// PartOther is anything else under src/, or the scenario's identity.
	PartOther
)

// Change is one step of a watched scenario's sources: the revision after
// it and the areas changed since the previous Change, none in the first.
type Change struct {
	Revision string
	Parts    Part
}

// Watcher follows one scenario's source revisions; Watch builds it, Next
// reads it, Close releases it. Changes coalesce until Next takes them, so a
// slow reader never blocks a writer and never misses the latest revision.
type Watcher struct {
	c    *Coordinator
	id   string
	wake chan struct{}

	// pending, recheck and removed are guarded by c.mu: the changes published
	// since the last Next, whether a node-type library write may have changed
	// the revision, and whether the scenario was deleted.
	pending Change
	recheck bool
	removed bool

	// sent is the last revision Next returned; owned by Next's caller.
	sent string
}

// Watch starts watching scenario id's sources and returns the watcher with
// its first Change, the current revision. The watcher is registered under
// the scenario's lock, so every later write is reported. It fails with
// ErrTooManyWatchers past the bounds, and like Read otherwise.
func (c *Coordinator) Watch(ctx context.Context, id string) (*Watcher, Change, error) {
	w := &Watcher{c: c, id: id, wake: make(chan struct{}, 1)}
	rev, err := c.read(ctx, id, "", func(storage.SourceState) error { return c.register(w) })
	if err != nil {
		w.Close()
		return nil, Change{}, err
	}
	w.sent = rev
	return w, Change{Revision: rev}, nil
}

// register adds w to its scenario's watchers within the bounds.
func (c *Coordinator) register(w *Watcher) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.watcherCount >= maxWatchers || len(c.watchers[w.id]) >= maxScenarioWatchers {
		return fmt.Errorf("scenario %q: %w (%d per scenario, %d in all)", w.id, ErrTooManyWatchers, maxScenarioWatchers, maxWatchers)
	}
	if c.watchers[w.id] == nil {
		c.watchers[w.id] = map[*Watcher]struct{}{}
	}
	c.watchers[w.id][w] = struct{}{}
	c.watcherCount++
	return nil
}

// Close stops w; a second call, or one on an unregistered watcher, does
// nothing.
func (w *Watcher) Close() {
	w.c.mu.Lock()
	defer w.c.mu.Unlock()
	set := w.c.watchers[w.id]
	if _, ok := set[w]; !ok {
		return
	}
	delete(set, w)
	w.c.watcherCount--
	if len(set) == 0 {
		delete(w.c.watchers, w.id)
	}
}

// Next waits for the scenario's next change and returns it, merged with
// every change published since the previous call. It fails with
// ErrScenarioRemoved once the scenario is deleted, ctx's error once ctx
// ends, and like Read when a node-type library write makes it re-read the
// revision.
func (w *Watcher) Next(ctx context.Context) (Change, error) {
	for {
		change, recheck, err := w.take()
		if err != nil {
			return Change{}, err
		}
		if recheck {
			// A library write does not know which scenarios use the type. The
			// revision covers every write up to this read, so take their parts too
			rev, err := w.c.Read(ctx, w.id, func() error {
				later, _, err := w.take()
				change.Parts |= later.Parts
				return err
			})
			if err != nil {
				return Change{}, err
			}
			if rev != w.sent {
				change = Change{Revision: rev, Parts: change.Parts | PartNodeTypes}
			}
		}
		if change.Revision != "" && change.Revision != w.sent {
			w.sent = change.Revision
			return change, nil
		}
		select {
		case <-w.wake:
		case <-ctx.Done():
			return Change{}, ctx.Err()
		}
	}
}

// take returns and clears what was published for w since the last call.
func (w *Watcher) take() (Change, bool, error) {
	w.c.mu.Lock()
	defer w.c.mu.Unlock()
	if w.removed {
		return Change{}, false, fmt.Errorf("scenario %q: %w", w.id, ErrScenarioRemoved)
	}
	change, recheck := w.pending, w.recheck
	w.pending, w.recheck = Change{}, false
	return change, recheck, nil
}

// signal wakes w's Next without blocking; the caller holds c.mu.
func (w *Watcher) signal() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

// watched reports whether scenario id has a watcher.
func (c *Coordinator) watched(id string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.watchers[id]) > 0
}

// publish reports the change from before to after to scenario id's
// watchers; nothing when the sources are unchanged. The caller holds the
// scenario's lock, so changes are published in the order they happened.
func (c *Coordinator) publish(id string, before, after storage.SourceState) {
	changes := before.Changes(after)
	if len(changes) == 0 {
		return
	}
	change := Change{Revision: after.Revision(c.epoch), Parts: partsOf(changes)}
	c.mu.Lock()
	defer c.mu.Unlock()
	for w := range c.watchers[id] {
		w.pending = Change{Revision: change.Revision, Parts: w.pending.Parts | change.Parts}
		w.signal()
	}
}

// publishAfterFailure reports what a failed write to scenario id changed
// anyway (a step applied before the failure, a replayed journal). It
// observes the sources only when someone watches, and ignores a failure to.
func (c *Coordinator) publishAfterFailure(ctx context.Context, id string, st *state, before storage.SourceState) {
	if !c.watched(id) {
		return
	}
	if after, err := c.observe(context.WithoutCancel(ctx), id, st); err == nil {
		c.publish(id, before, after)
	}
}

// removeWatchers ends every watcher of scenario id, which was deleted.
func (c *Coordinator) removeWatchers(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for w := range c.watchers[id] {
		w.removed = true
		w.signal()
	}
	c.watcherCount -= len(c.watchers[id])
	delete(c.watchers, id)
}

// recheckWatchers makes every watcher re-read its revision, after a
// node-type library write that may have changed it.
func (c *Coordinator) recheckWatchers() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, set := range c.watchers {
		for w := range set {
			w.recheck = true
			w.signal()
		}
	}
}

// partsOf maps storage.SourceState.Changes entries to the areas they lie
// in.
func partsOf(changes []string) Part {
	var parts Part
	for _, change := range changes {
		parts |= partOf(change)
	}
	return parts
}

// partOf maps one Changes entry to its area.
func partOf(change string) Part {
	switch {
	case change == descriptorPath:
		return PartDescriptor
	case change == filesDir || strings.HasPrefix(change, filesDir+"/"):
		return PartFiles
	case change == nodesDir || strings.HasPrefix(change, nodesDir+"/"),
		strings.HasPrefix(change, storage.DependencyChangePrefix):
		return PartNodeTypes
	default:
		return PartOther
	}
}
