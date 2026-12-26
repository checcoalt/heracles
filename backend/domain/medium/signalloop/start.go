package signalloop

import (
	"context"
	"fmt"
	"time"

	"golang.org/x/sys/unix"

	"heracles/backend/logging"
)

// Start is the instant every node-runner node takes its first step at, from
// which each steps on its own grid Start + k*step.
type Start struct {
	// Monotonic is the instant on CLOCK_MONOTONIC, which the containers share
	// with the host.
	Monotonic time.Duration
	// Wall is the wall-clock time Monotonic falls at, read together with it.
	Wall time.Time
}

// StartNodes waits until every node in nodes has asked the front for the
// start (WAIT_START) or has exited, or until timeout passes, then sets the start instant
// margin from now. It returns the instant and the nodes that had not asked.
// The instant is set once: a later call returns the one already set. It fails
// only when ctx ends first or the clock cannot be read.
func (m *Manager) StartNodes(ctx context.Context, nodes []string, margin, timeout time.Duration) (Start, []string, error) {
	missing, err := m.front.awaitNodes(ctx, nodes, timeout)
	if err != nil {
		return Start{}, nil, err
	}
	start, err := m.setStart(margin)
	if err != nil {
		return Start{}, nil, err
	}
	logging.Trace(ctx, nil, "signal start set", "nodes", len(nodes), "missing", missing,
		"monotonic", start.Monotonic, "wall", start.Wall)
	return start, missing, nil
}

// NodeExited tells that node's container has stopped, so StartNodes waits for it no
// longer. Started again, it gets the instant already set.
func (m *Manager) NodeExited(node string) {
	m.front.register(node)
}

// setStart sets the start instant margin from now, once, and returns the
// instant in force.
func (m *Manager) setStart(margin time.Duration) (Start, error) {
	now, err := MonotonicNow()
	if err != nil {
		return Start{}, err
	}
	wall := time.Now()
	return m.front.setStart(Start{Monotonic: now + margin, Wall: wall.Add(margin)}), nil
}

// MonotonicNow reads CLOCK_MONOTONIC, whose value Go's time package does not
// expose. The start instant and the session's signal samples both read it
// here, so they compare exactly.
func MonotonicNow() (time.Duration, error) {
	var ts unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_MONOTONIC, &ts); err != nil {
		return 0, fmt.Errorf("read CLOCK_MONOTONIC: %w", err)
	}
	return time.Duration(ts.Nano()), nil
}

// awaitNodes waits until every node in nodes has asked for the start or has
// exited, or timeout passes, and returns those that have not; it fails only when ctx
// ends first.
func (f *front) awaitNodes(ctx context.Context, nodes []string, timeout time.Duration) ([]string, error) {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		missing := f.missing(nodes)
		if len(missing) == 0 {
			return nil, nil
		}
		select {
		case <-f.arrived:
		case <-timer.C:
			return f.missing(nodes), nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// missing returns the nodes of nodes that neither asked for the start nor exited.
func (f *front) missing(nodes []string) []string {
	f.waitMu.Lock()
	defer f.waitMu.Unlock()
	var out []string
	for _, n := range nodes {
		if _, ok := f.waiting[n]; !ok {
			out = append(out, n)
		}
	}
	return out
}

// setStart sets the start instant once, releasing every pending WAIT_START,
// and returns the instant in force.
func (f *front) setStart(start Start) Start {
	f.startOnce.Do(func() {
		f.start = start
		close(f.started)
	})
	return f.start
}
