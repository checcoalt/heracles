package medium

import (
	"context"
	"slices"
	"sync"
)

// Resource is one host resource a Manager acquired. Release undoes exactly
// that resource; Tag selects it for ReleaseMatching, and is nil when the
// resource is only ever released with the whole ledger.
type Resource struct {
	Tag     any
	Release func(ctx context.Context) error
}

// Ledger records a Manager's Resources in acquisition order and releases them
// in reverse, best-effort: every release is attempted and the first error is
// returned. Releases run with the caller's context values but never its
// cancellation, so a cancelled caller still frees the host. The zero value is
// ready; a Ledger is safe for concurrent use.
type Ledger struct {
	mu        sync.Mutex
	resources []Resource
}

// Add records r as the most recently acquired resource. It panics when r has
// no Release, so the mistake shows at acquisition rather than at teardown.
func (l *Ledger) Add(r Resource) {
	if r.Release == nil {
		panic("medium: Ledger.Add of a Resource without Release")
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.resources = append(l.resources, r)
}

// Holds reports whether a resource whose Tag satisfies match is tracked.
func (l *Ledger) Holds(match func(tag any) bool) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.ContainsFunc(l.resources, func(r Resource) bool { return match(r.Tag) })
}

// ReleaseAll releases every resource in reverse acquisition order and empties
// the ledger, returning the first error. A resource whose release fails is
// forgotten, so a second ReleaseAll is a no-op.
func (l *Ledger) ReleaseAll(ctx context.Context) error {
	l.mu.Lock()
	resources := l.resources
	l.resources = nil
	l.mu.Unlock()

	ctx = context.WithoutCancel(ctx)
	var first error
	for _, r := range slices.Backward(resources) {
		if err := r.Release(ctx); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// ReleaseMatching releases, in reverse acquisition order, every resource whose
// Tag satisfies match, returning the first error. The other resources, and
// the matching ones whose release failed, stay tracked in order, so a later
// call retries the failures.
func (l *Ledger) ReleaseMatching(ctx context.Context, match func(tag any) bool) error {
	ctx = context.WithoutCancel(ctx)
	l.mu.Lock()
	defer l.mu.Unlock()

	// Walk newest first, keeping what is not released
	var first error
	kept := make([]Resource, 0, len(l.resources))
	for _, r := range slices.Backward(l.resources) {
		if match(r.Tag) {
			err := r.Release(ctx)
			if err == nil {
				continue
			}
			if first == nil {
				first = err
			}
		}
		kept = append(kept, r)
	}
	slices.Reverse(kept)
	l.resources = kept
	return first
}
