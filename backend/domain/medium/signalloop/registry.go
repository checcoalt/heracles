package signalloop

import (
	"slices"
	"sync"
)

// registry maps signal IDs to their slots, the lookup the front routes every
// read and write through. It is safe for concurrent use.
type registry struct {
	mu    sync.RWMutex
	slots map[string]*slot
}

// newRegistry returns an empty registry.
func newRegistry() *registry {
	return &registry{slots: make(map[string]*slot)}
}

// add registers signal id with a new, zero slot and returns it. Adding an ID
// again replaces its slot.
func (r *registry) add(id string) *slot {
	s := &slot{}
	r.mu.Lock()
	r.slots[id] = s
	r.mu.Unlock()
	return s
}

// lookup returns the slot of signal id, and whether it is registered.
func (r *registry) lookup(id string) (*slot, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	s, ok := r.slots[id]
	return s, ok
}

// ids returns every registered signal ID, sorted.
func (r *registry) ids() []string {
	r.mu.RLock()
	ids := make([]string, 0, len(r.slots))
	for id := range r.slots {
		ids = append(ids, id)
	}
	r.mu.RUnlock()
	slices.Sort(ids)
	return ids
}
