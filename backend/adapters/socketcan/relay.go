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
	"slices"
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
// per member on the bus queues into the arbiter, one deliverer writes each
// completed frame to every receiving member and each controller event to its
// own member. It runs from NewRelay to Stop, and its members come and go with
// Join and Leave.
type Relay struct {
	// logger is the logger of the context NewRelay ran in.
	logger *slog.Logger

	// mu guards arb and seats, shared by every reader, the delivery goroutine,
	// Join and Leave.
	mu  sync.Mutex
	arb *arbiter
	// seats holds each member's place, nil for one off the bus. A change replaces
	// the slice, so the deliverer writes an event to the members it was decided for.
	seats []*seat
	// wake tells the delivery goroutine a frame was queued; capacity 1, so a
	// burst coalesces into one wakeup.
	wake chan struct{}
	// done, closed by Stop, ends the delivery goroutine.
	done     chan struct{}
	delivery sync.WaitGroup
	// tap, when set, is told every frame the bus carries.
	tap Tap
}

// seat is one member's stay on the bus: its connection, the goroutine that reads
// it, and the frames it lost, which only that goroutine counts.
type seat struct {
	conn   Conn
	reader sync.WaitGroup
	drops  uint64
}

// precisePause bounds the waits the relay sleeps in the kernel: an idle Go
// process wakes from a timer up to a millisecond late, several times a
// frame's length at 500 kbit/s.
const precisePause = 2 * time.Millisecond

// NewRelay starts a Relay for a bus of members seats, all of them empty,
// running at bitrate bits per second, where each member holds at most
// txQueueFrames frames waiting to transmit and a bus-off controller restarts
// after restart; tap, when not nil, is told every frame and controller event on
// the bus. Callers guarantee every argument is positive (config validation
// does). Stop must be called, once. The relay logs through ctx's logger.
func NewRelay(ctx context.Context, members, bitrate, txQueueFrames int, restart time.Duration, tap Tap) *Relay {
	logger := logging.FromContext(ctx, nil)
	logging.Trace(ctx, logger, "relay started", "members", members, "bitrate", bitrate, "tx_queue_frames", txQueueFrames, "restart", restart)
	r := &Relay{
		logger: logger,
		arb:    newArbiter(members, bitrate, txQueueFrames, restart),
		seats:  make([]*seat, members),
		wake:   make(chan struct{}, 1),
		done:   make(chan struct{}),
		tap:    tap,
	}
	r.delivery.Go(r.deliver)
	return r
}

// Join puts member, whose seat is empty, on the bus through conn, which the relay
// owns until Leave or Stop. The member hears the frames that start from now on.
func (r *Relay) Join(member int, conn Conn) {
	s := &seat{conn: conn}
	r.mu.Lock()
	r.sit(member, s)
	r.arb.join(member)
	r.mu.Unlock()
	s.reader.Go(func() { r.read(member, s) })
	r.trace("member joined", "member", member)
}

// Leave takes member off the bus with the frames it had to send, closes its
// connection and waits for its reader. It returns the close error; it does
// nothing for an empty seat.
func (r *Relay) Leave(member int) error {
	r.mu.Lock()
	s := r.seats[member]
	r.sit(member, nil)
	r.arb.leave(member)
	r.mu.Unlock()
	if s == nil {
		return nil
	}
	err := s.conn.Close()
	s.reader.Wait()
	r.trace("member left", "member", member, "dropped", s.drops, "failed", err != nil)
	return err
}

// sit gives member's place to s, in a new slice. The caller holds mu.
func (r *Relay) sit(member int, s *seat) {
	r.seats = slices.Clone(r.seats)
	r.seats[member] = s
}

// trace logs msg and args at TRACE through the relay's logger.
func (r *Relay) trace(msg string, args ...any) {
	logging.Trace(context.Background(), r.logger, msg, args...)
}

// read queues the frames of member from, seated at s, until its connection
// errors, which is the expected outcome once it left its seat. An interface its
// node takes down fails one read and carries frames again once up. A frame the
// bus cannot carry, one past a full transmit queue, or one written while the
// member is bus-off, is dropped as a controller would.
func (r *Relay) read(from int, s *seat) {
	for {
		frame, err := s.conn.ReadFrame()
		if errors.Is(err, unix.ENETDOWN) {
			r.logger.Debug("member interface down", "member", from)
			continue
		}
		if err != nil {
			r.mu.Lock()
			seated := r.seats[from] == s
			r.mu.Unlock()
			if seated {
				r.logger.Error("member connection failed, forwarding stopped", "member", from, "error", err)
			}
			return
		}

		r.mu.Lock()
		err = r.arb.enqueue(from, frame, time.Now())
		r.mu.Unlock()
		if err != nil {
			r.drop(from, s, err)
			continue
		}
		// Wake the deliverer without blocking
		select {
		case r.wake <- struct{}{}:
		default:
		}
	}
}

// drop counts a frame lost by member from, seated at s, and logs at powers of
// two, so a member flooding the bus cannot flood the host log.
func (r *Relay) drop(from int, s *seat, reason error) {
	s.drops++
	if n := s.drops; n&(n-1) == 0 {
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
		// Advance the bus and read when it next changes
		r.mu.Lock()
		events := r.arb.step(time.Now())
		next, pending := r.arb.nextEvent()
		sending := r.arb.current != nil
		seats := r.seats
		r.mu.Unlock()

		for _, ev := range events {
			r.broadcast(ev, seats)
		}

		// Sleep until the bus next changes, or a new frame is queued; the writes took time
		var tick <-chan time.Time
		if wait := time.Until(next); sending && wait < precisePause {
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
// recipients, seated at seats.
func (r *Relay) broadcast(ev busEvent, seats []*seat) {
	if r.tap != nil {
		for _, from := range ev.from {
			r.tap(ev.at, from, ev.frame)
		}
	}
	for _, j := range ev.to {
		if err := seats[j].conn.WriteFrame(ev.frame); err != nil {
			r.logger.Debug("frame not delivered", "member", j, "error", err)
		}
	}
}

// Stop ends delivery, then takes every member off the bus; queued frames are
// discarded. It returns the close errors, joined.
func (r *Relay) Stop() error {
	close(r.done)
	r.delivery.Wait()
	var errs []error
	for member := range r.seats {
		errs = append(errs, r.Leave(member))
	}
	err := errors.Join(errs...)
	r.trace("relay stopped", "failed", err != nil)
	return err
}
