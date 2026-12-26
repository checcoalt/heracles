// Package registry tracks the scenarios currently running, keyed by id.
package registry

import (
	"context"
	"maps"
	"slices"
	"sync"

	"heracles/backend/orchestration/events"
	"heracles/backend/orchestration/session"
)

// RunningScenario is a live scenario: its session, the bus its events are on, the
// cancel that stops it with a cause, and a channel its owner closes once it has
// left the registry.
type RunningScenario struct {
	Session *session.Session
	Events  *events.EventBus
	Cancel  context.CancelCauseFunc
	Done    chan struct{}
}

// Registry tracks the scenarios currently running, keyed by id.
type Registry struct {
	mu  sync.Mutex
	run map[string]*RunningScenario
}

// New returns an empty registry.
func New() *Registry {
	return &Registry{run: make(map[string]*RunningScenario)}
}

// Add registers rs under id, reporting false and keeping the current entry if
// id is already running. rs must not be nil.
func (r *Registry) Add(id string, rs *RunningScenario) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.run[id]; ok {
		return false
	}
	r.run[id] = rs
	return true
}

// Get returns id's running scenario, or nil if id is not running.
func (r *Registry) Get(id string) *RunningScenario {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.run[id]
}

// IsRunning reports whether id is currently registered as running.
func (r *Registry) IsRunning(id string) bool {
	return r.Get(id) != nil
}

// Remove deletes id's entry; it is a no-op for an id that is not running.
func (r *Registry) Remove(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.run, id)
}

// Entries returns the running scenarios in one snapshot, sorted by id; nil
// when none is.
func (r *Registry) Entries() []*RunningScenario {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []*RunningScenario
	for _, id := range slices.Sorted(maps.Keys(r.run)) {
		out = append(out, r.run[id])
	}
	return out
}
