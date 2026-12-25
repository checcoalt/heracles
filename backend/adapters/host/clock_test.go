package host

import (
	"testing"

	"golang.org/x/sys/unix"
)

// TestClockSynchronized matches the kernel's own adjtimex state, read
// directly, without privileges.
func TestClockSynchronized(t *testing.T) {
	state, err := unix.Adjtimex(&unix.Timex{})
	if err != nil {
		t.Skipf("adjtimex unavailable: %v", err)
	}
	got, err := New().ClockSynchronized(t.Context())
	if err != nil || got != (state != unix.TIME_ERROR) {
		t.Fatalf("ClockSynchronized() = %v, %v; want %v (adjtimex state %d)", got, err, state != unix.TIME_ERROR, state)
	}
}
