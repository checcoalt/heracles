package host

import (
	"context"
	"fmt"

	"heracles/backend/logging"

	"golang.org/x/sys/unix"
)

// ClockSynchronized reports whether the kernel considers the system clock
// synchronized to a time source (adjtimex(2) not in TIME_ERROR); it only
// reads, never adjusts.
func (p *Probe) ClockSynchronized(ctx context.Context) (bool, error) {
	state, err := unix.Adjtimex(&unix.Timex{})
	if err != nil {
		return false, fmt.Errorf("adjtimex: %w", err)
	}
	logging.Trace(ctx, nil, "read clock state", "state", state)
	return state != unix.TIME_ERROR, nil
}
