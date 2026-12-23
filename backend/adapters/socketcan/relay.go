// Package socketcan drives Linux's AF_CAN sockets: it creates vcan interfaces
// inside node network namespaces and relays raw CAN frames between them as a
// shared bus with a finite bitrate, identifier arbitration and frame-level
// fault confinement, reporting each controller's errors as SocketCAN error
// frames.
package socketcan

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"heracles/backend/logging"
)

// Conn is one bus member's raw CAN connection. The real implementation is
// Client.OpenSocket; tests substitute a fake.
type Conn interface {
	// ReadFrame blocks until a frame arrives and returns it, or returns an
	// error once the connection is closed.
	ReadFrame() ([FrameSize]byte, error)
	// WriteFrame sends a frame. The relay calls it from its single delivery
	// goroutine only, concurrently with ReadFrame on the same connection.
	WriteFrame(frame [FrameSize]byte) error
	// Close unblocks any pending ReadFrame and releases the connection.
	Close() error
}

// Tap is told every frame that finishes crossing a bus: the bus time its
// transmission ended, the sender's member index, and the frame as written;
// and every controller error and state change, as the SocketCAN error frame
// (CAN_ERR_FLAG set) under the member it concerns. It runs on the relay's
// delivery goroutine, so it must not block.
type Tap func(at time.Time, from int, frame [FrameSize]byte)

// Relay carries frames between a bus's members as a shared wire: one reader
// per member queues into the arbiter, one deliverer writes each completed
// frame to every receiving member and each controller event to its own
// member. It runs from NewRelay to Stop.
type Relay struct {
	conns []Conn
	// logger is the logger of the context NewRelay ran in, used by the
	// relay's goroutines and by Stop.
	logger *slog.Logger

	// arbMu guards arb, shared by every reader and the delivery goroutine.
	arbMu sync.Mutex
	arb   *arbiter
	// wake tells the delivery goroutine a frame was queued; capacity 1, so a
	// burst coalesces into one wakeup.
	wake chan struct{}
	// done, closed by Stop before the connections, stops the delivery
	// goroutine and marks a read error as the expected shutdown.
	done chan struct{}
	// tap, when set, is told every frame the bus carries.
	tap Tap
	// drops counts each member's dropped frames; only that member's reader
	// writes its slot, and Stop reads them after every reader exited.
	drops []uint64

	stop sync.Once
	wg   sync.WaitGroup
}

// precisePause bounds the waits the relay sleeps in the kernel: an idle Go
// process wakes from a timer up to a millisecond late, several times a
// frame's length at 500 kbit/s.
const precisePause = 2 * time.Millisecond

// NewRelay starts a Relay over conns, one per bus member, for a bus running
// at bitrate bits per second where each member holds at most txQueueFrames
// frames waiting to transmit and a bus-off controller restarts after
// restart; tap, when not nil, is told every frame and controller event on
// the bus. Callers guarantee every argument is positive (config validation
// does). The relay owns conns until Stop, which must be called, and logs
// through ctx's logger.
func NewRelay(ctx context.Context, conns []Conn, bitrate, txQueueFrames int, restart time.Duration, tap Tap) *Relay {
	logger := logging.FromContext(ctx, nil)
	logging.Trace(ctx, logger, "relay started", "members", len(conns), "bitrate", bitrate, "tx_queue_frames", txQueueFrames, "restart", restart)
	r := &Relay{
		conns:  conns,
		logger: logger,
		arb:    newArbiter(len(conns), bitrate, txQueueFrames, restart),
		wake:   make(chan struct{}, 1),
		done:   make(chan struct{}),
		tap:    tap,
		drops:  make([]uint64, len(conns)),
	}
	for i := range conns {
		r.wg.Go(func() { r.read(i) })
	}
	r.wg.Go(r.deliver)
	return r
}

// trace logs msg and args at TRACE through the relay's logger.
func (r *Relay) trace(msg string, args ...any) {
	logging.Trace(context.Background(), r.logger, msg, args...)
}

// read queues frames from member from until its connection errors, which is
// the expected outcome once Stop closes it. An interface its node takes down
// fails one read and carries frames again once up. A frame the bus cannot carry,
// one past a full transmit queue, or one written while the member is
// bus-off, is dropped as a controller would.
func (r *Relay) read(from int) {
	for {
		frame, err := r.conns[from].ReadFrame()
		if errors.Is(err, unix.ENETDOWN) {
			r.logger.Debug("member interface down", "member", from)
			continue
		}
		if err != nil {
			select {
			case <-r.done:
				r.trace("forwarding stopped", "member", from)
			default:
				r.logger.Error("member connection failed, forwarding stopped", "member", from, "error", err)
			}
			return
		}

		r.arbMu.Lock()
		err = r.arb.enqueue(from, frame, time.Now())
		r.arbMu.Unlock()
		if err != nil {
			r.drop(from, err)
			continue
		}
		// Wake the deliverer without blocking
		select {
		case r.wake <- struct{}{}:
		default:
		}
	}
}

// drop counts a frame member from lost and logs at powers of two, so a
// member flooding the bus cannot flood the host log.
func (r *Relay) drop(from int, reason error) {
	r.drops[from]++
	if n := r.drops[from]; n&(n-1) == 0 {
		r.logger.Debug("frames dropped", "member", from, "dropped", n, "reason", reason)
	}
}

// deliver advances the arbiter whenever a frame is queued or the bus next
// changes on its own, writing every event to its members. A failed write to
// one member does not stop the others.
func (r *Relay) deliver() {
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		// Advance the bus to now and read when it next changes
		r.arbMu.Lock()
		now := time.Now()
		events := r.arb.step(now)
		next, pending := r.arb.nextEvent()
		sending := r.arb.current != nil
		r.arbMu.Unlock()

		for _, ev := range events {
			r.broadcast(ev)
		}

		// Sleep until the bus next changes, or a new frame is queued
		var tick <-chan time.Time
		if wait := next.Sub(now); sending && wait < precisePause {
			// Nothing changes before the frame on the bus ends
			pause := unix.NsecToTimespec(wait.Nanoseconds())
			_ = unix.Nanosleep(&pause, nil) // cut short, the next round waits again
			timer.Reset(0)
			tick = timer.C
		} else if pending {
			timer.Reset(wait)
			tick = timer.C
		}
		select {
		case <-r.done:
			return
		case <-r.wake:
		case <-tick:
		}
	}
}

// broadcast taps ev under each of its members and writes it to each of its
// recipients.
func (r *Relay) broadcast(ev busEvent) {
	if r.tap != nil {
		for _, from := range ev.from {
			r.tap(ev.at, from, ev.frame)
		}
	}
	for _, j := range ev.to {
		if err := r.conns[j].WriteFrame(ev.frame); err != nil {
			r.logger.Debug("frame not delivered", "member", j, "error", err)
		}
	}
}

// Stop ends delivery, closes every connection and waits for all goroutines;
// queued frames are discarded. It returns the first close error; a second
// call does nothing.
func (r *Relay) Stop() error {
	var first error
	r.stop.Do(func() { first = r.shutdown() })
	return first
}

// shutdown is Stop's one run.
func (r *Relay) shutdown() error {
	close(r.done)

	var first error
	for _, c := range r.conns {
		if err := c.Close(); err != nil && first == nil {
			first = err
		}
	}
	r.wg.Wait()

	var dropped uint64
	for _, n := range r.drops {
		dropped += n
	}
	r.trace("relay stopped", "members", len(r.conns), "dropped", dropped, "failed", first != nil)
	return first
}
