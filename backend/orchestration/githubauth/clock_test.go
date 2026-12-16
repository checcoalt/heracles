package githubauth_test

import (
	"testing"
	"time"

	"heracles/backend/orchestration/githubauth"
)

// TestSystemClockTimers checks that the real clock's timers fire, stop and
// re-arm like time.Timer, and that an AfterFunc timer has no channel.
func TestSystemClockTimers(t *testing.T) {
	c := githubauth.SystemClock{}
	before := c.Now()
	fired := c.NewTimer(time.Millisecond)
	if at := <-fired.C(); at.Before(before) {
		t.Fatalf("timer fired at %v, before it was armed at %v", at, before)
	}
	ran := make(chan struct{})
	fn := c.AfterFunc(time.Millisecond, func() { close(ran) })
	<-ran
	if fn.C() != nil {
		t.Fatal("an AfterFunc timer has a channel")
	}
	pending := c.NewTimer(time.Hour)
	if !pending.Stop() {
		t.Fatal("Stop of a pending timer reported inactive")
	}
	if pending.Reset(time.Millisecond) {
		t.Fatal("Reset of a stopped timer reported active")
	}
	<-pending.C()
}
