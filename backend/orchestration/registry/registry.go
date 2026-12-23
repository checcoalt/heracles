// Package registry tracks the scenarios currently running, keyed by id.
package registry

import (
	"context"
	"maps"
	"slices"
	"sync"

	"heracles/backend/orchestration/observer"
)

// RunningScenario is a live scenario: its session, the observer run it is
// recorded in (nil when it is not), the cancel that stops it with a cause, and a channel its owner closes once the run has returned.
type RunningScenario[S any] struct {
	Session S
	Run     *observer.Run
	Cancel  context.CancelCauseFunc
	Done    chan struct{}
}

// Registry tracks the scenarios currently running, keyed by id.
type Registry[S any] struct {
	mu  sync.Mutex
	run map[string]*RunningScenario[S]
}

// New returns an empty registry.
func New[S any]() *Registry[S] {
	return &Registry[S]{run: make(map[string]*RunningScenario[S])}
}

// Add registers rs under id, reporting false and keeping the current entry if
// id is already running. rs must not be nil.
func (r *Registry[S]) Add(id string, rs *RunningScenario[S]) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.run[id]; ok {
		return false
	}
	r.run[id] = rs
	return true
}

// Get returns id's running scenario, or nil if id is not running.
func (r *Registry[S]) Get(id string) *RunningScenario[S] {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.run[id]
}

// IsRunning reports whether id is currently registered as running.
func (r *Registry[S]) IsRunning(id string) bool {
	return r.Get(id) != nil
}

// Remove deletes id's entry; it is a no-op for an id that is not running.
func (r *Registry[S]) Remove(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.run, id)
}

// Entries returns the running scenarios in one snapshot, sorted by id; nil
// when none is.
func (r *Registry[S]) Entries() []*RunningScenario[S] {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []*RunningScenario[S]
	for _, id := range slices.Sorted(maps.Keys(r.run)) {
		out = append(out, r.run[id])
	}
	return out
}
