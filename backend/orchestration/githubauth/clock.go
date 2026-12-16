package githubauth

import "time"

// Clock is the service's time source: the current time, the timers workers
// wait on, and the callbacks that expire sessions. Tests inject a clock
// they advance by hand.
type Clock interface {
	// Now returns the current time.
	Now() time.Time
	// NewTimer returns a timer whose channel receives once d has elapsed.
	NewTimer(d time.Duration) Timer
	// AfterFunc calls f in its own goroutine once d has elapsed.
	AfterFunc(d time.Duration, f func()) Timer
}

// Timer is a pending wait of a Clock.
type Timer interface {
	// C is the channel a NewTimer timer fires on; nil for AfterFunc.
	C() <-chan time.Time
	// Stop prevents the timer from firing; it reports whether it was
	// active.
	Stop() bool
	// Reset re-arms the timer to fire after d; it reports whether it was
	// active.
	Reset(d time.Duration) bool
}

// SystemClock is the real Clock.
type SystemClock struct{}

// Now implements Clock.
func (SystemClock) Now() time.Time { return time.Now() }

// NewTimer implements Clock.
func (SystemClock) NewTimer(d time.Duration) Timer { return systemTimer{time.NewTimer(d)} }

// AfterFunc implements Clock.
func (SystemClock) AfterFunc(d time.Duration, f func()) Timer {
	return systemTimer{time.AfterFunc(d, f)}
}

// systemTimer adapts a *time.Timer to Timer.
type systemTimer struct{ t *time.Timer }

// C implements Timer.
func (s systemTimer) C() <-chan time.Time { return s.t.C }

// Stop implements Timer.
func (s systemTimer) Stop() bool { return s.t.Stop() }

// Reset implements Timer.
func (s systemTimer) Reset(d time.Duration) bool { return s.t.Reset(d) }
