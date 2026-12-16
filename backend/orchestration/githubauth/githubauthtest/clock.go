// Package githubauthtest holds deterministic test doubles for the GitHub
// authorization service: a Clock advanced by hand, which also tells a test
// when a worker is waiting on it, and a Provider whose every call is
// scripted by the test.
package githubauthtest

import (
	"context"
	"sync"
	"time"

	"heracles/backend/orchestration/githubauth"
)

// Clock is a githubauth.Clock that only moves when Advance is called.
// Channel timers fire by a non-blocking send; AfterFunc callbacks run
// synchronously inside Advance, outside the clock's lock.
type Clock struct {
	mu      sync.Mutex
	now     time.Time
	timers  map[*timer]struct{}
	changed chan struct{}
}

// timer is one pending wait of a Clock.
type timer struct {
	clock *Clock
	when  time.Time
	c     chan time.Time
	f     func()
}

// NewClock returns a Clock reading start.
func NewClock(start time.Time) *Clock {
	return &Clock{now: start, timers: map[*timer]struct{}{}, changed: make(chan struct{})}
}

// Now implements githubauth.Clock.
func (c *Clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

// NewTimer implements githubauth.Clock.
func (c *Clock) NewTimer(d time.Duration) githubauth.Timer {
	return c.add(d, make(chan time.Time, 1), nil)
}

// AfterFunc implements githubauth.Clock.
func (c *Clock) AfterFunc(d time.Duration, f func()) githubauth.Timer {
	return c.add(d, nil, f)
}

// add arms a timer and wakes WaitForTimers.
func (c *Clock) add(d time.Duration, ch chan time.Time, f func()) *timer {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := &timer{clock: c, when: c.now.Add(d), c: ch, f: f}
	c.timers[t] = struct{}{}
	c.notifyLocked()
	return t
}

// notifyLocked wakes every WaitForTimers. The caller holds c.mu.
func (c *Clock) notifyLocked() {
	close(c.changed)
	c.changed = make(chan struct{})
}

// C implements githubauth.Timer.
func (t *timer) C() <-chan time.Time { return t.c }

// Stop implements githubauth.Timer.
func (t *timer) Stop() bool {
	t.clock.mu.Lock()
	defer t.clock.mu.Unlock()
	_, active := t.clock.timers[t]
	delete(t.clock.timers, t)
	t.clock.notifyLocked()
	return active
}

// Reset implements githubauth.Timer.
func (t *timer) Reset(d time.Duration) bool {
	t.clock.mu.Lock()
	defer t.clock.mu.Unlock()
	_, active := t.clock.timers[t]
	t.when = t.clock.now.Add(d)
	t.clock.timers[t] = struct{}{}
	t.clock.notifyLocked()
	return active
}

// Advance moves the clock forward by d, firing every timer that falls due,
// in deadline order, with the clock reading each one's deadline as it
// fires.
func (c *Clock) Advance(d time.Duration) {
	c.mu.Lock()
	target := c.now.Add(d)
	for {
		due := c.dueLocked(target)
		if due == nil {
			break
		}
		delete(c.timers, due)
		c.now = due.when
		c.notifyLocked()
		if due.c != nil {
			select {
			case due.c <- c.now:
			default:
			}
			continue
		}
		c.mu.Unlock()
		due.f()
		c.mu.Lock()
	}
	if target.After(c.now) {
		c.now = target
	}
	c.mu.Unlock()
}

// dueLocked returns the earliest timer due by target, or nil. The caller
// holds c.mu.
func (c *Clock) dueLocked(target time.Time) *timer {
	var due *timer
	for t := range c.timers {
		if !t.when.After(target) && (due == nil || t.when.Before(due.when)) {
			due = t
		}
	}
	return due
}

// Waiters is the number of channel timers pending: the workers currently
// waiting on the clock.
func (c *Clock) Waiters() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.waitersLocked()
}

// waitersLocked counts pending channel timers. The caller holds c.mu.
func (c *Clock) waitersLocked() int {
	n := 0
	for t := range c.timers {
		if t.c != nil {
			n++
		}
	}
	return n
}

// WaitForWaiters blocks until at least n workers wait on the clock, or ctx
// ends; it reports whether the count was reached. Tests use it to advance
// time only once a worker is known to be waiting, instead of sleeping.
func (c *Clock) WaitForWaiters(ctx context.Context, n int) bool {
	for {
		c.mu.Lock()
		if c.waitersLocked() >= n {
			c.mu.Unlock()
			return true
		}
		changed := c.changed
		c.mu.Unlock()
		select {
		case <-changed:
		case <-ctx.Done():
			return false
		}
	}
}
