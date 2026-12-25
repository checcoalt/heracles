package sources

import (
	"context"
	"fmt"
	"io/fs"

	"heracles/backend/domain/scenario/storage"
)

// ErrScenarioRemoved ends a watcher whose scenario was deleted.
var ErrScenarioRemoved = fmt.Errorf("scenario was removed: %w", fs.ErrNotExist)

// Watcher follows one scenario's source revisions; Watch builds it, Next
// reads it, Close releases it. Only the latest revision waits for Next, so a
// slow reader never blocks a writer and never misses it.
type Watcher struct {
	c    *Coordinator
	id   string
	wake chan struct{}

	// pending and removed are guarded by c.mu: the revision observed last,
	// and whether the scenario was deleted.
	pending string
	removed bool

	// sent is the last revision Next returned; owned by Next's caller.
	sent string
}

// Watch starts watching scenario id's sources, whose current revision is the
// first Next returns. It fails like Read.
func (c *Coordinator) Watch(ctx context.Context, id string) (*Watcher, error) {
	w := &Watcher{c: c, id: id, wake: make(chan struct{}, 1)}
	c.mu.Lock()
	if c.watchers[id] == nil {
		c.watchers[id] = map[*Watcher]struct{}{}
	}
	c.watchers[id][w] = struct{}{}
	c.mu.Unlock()
	// The read observes the sources, which tells w their revision.
	if _, err := c.Read(ctx, id, func() error { return nil }); err != nil {
		w.Close()
		return nil, err
	}
	return w, nil
}

// Close stops w; a second call does nothing.
func (w *Watcher) Close() {
	w.c.mu.Lock()
	defer w.c.mu.Unlock()
	delete(w.c.watchers[w.id], w)
	if len(w.c.watchers[w.id]) == 0 {
		delete(w.c.watchers, w.id)
	}
}

// Next waits until the scenario's revision is not the one it returned last
// and returns it. It fails with ErrScenarioRemoved once the scenario is
// deleted, and with ctx's error once ctx ends.
func (w *Watcher) Next(ctx context.Context) (string, error) {
	for {
		w.c.mu.Lock()
		revision, removed := w.pending, w.removed
		w.c.mu.Unlock()
		if removed {
			return "", fmt.Errorf("scenario %q: %w", w.id, ErrScenarioRemoved)
		}
		if revision != w.sent {
			w.sent = revision
			return revision, nil
		}
		select {
		case <-w.wake:
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
}

// signal wakes w's Next without blocking; the caller holds c.mu.
func (w *Watcher) signal() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

// publish tells scenario id's watchers the revision of the sources just
// observed. The caller holds the scenario's lock, so revisions are published
// in the order they happened.
func (c *Coordinator) publish(id string, observed storage.SourceState) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.watchers[id]) == 0 {
		return
	}
	revision := observed.Revision(c.epoch)
	for w := range c.watchers[id] {
		w.pending = revision
		w.signal()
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
	delete(c.watchers, id)
}
