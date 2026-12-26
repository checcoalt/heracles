package socketcan

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"time"

	"golang.org/x/sys/unix"
)

// errQueueFull reports a frame dropped because its sender's transmit queue
// already holds as many frames as the bus allows.
var errQueueFull = errors.New("transmit queue full")

// errOffBus reports a frame dropped because its sender left the bus.
var errOffBus = errors.New("off the bus")

// errBusOff reports a frame dropped because its sender's controller is
// bus-off and not yet restarted: its application's write succeeds, as on a
// real interface whose carrier is down, but the frame never reaches the bus.
var errBusOff = errors.New("controller bus-off")

// pending is one frame waiting in its sender's transmit queue.
type pending struct {
	frame   [FrameSize]byte
	header  frameHeader
	key     uint32
	arrived time.Time
}

// busEvent is something the bus reports at a moment of bus time: a frame
// that completed, or an error or state change of one controller. It is
// tapped once under each member of from, and written to each member of to.
type busEvent struct {
	at    time.Time
	frame [FrameSize]byte
	// from lists a frame's senders (more than one when identical frames
	// collide), or the one member an error event concerns.
	from []int
	// to lists the members the frame is written to: the receivers of a
	// completed frame, the member itself for a state change, nobody for a
	// bus error, which is only recorded.
	to []int
}

// txError is one transmitter's error in an attempt: the protocol error it
// detected, and whether it adds errorPenalty to its transmit error count.
type txError struct {
	member         int
	kind, location byte
	ack            bool
	counted        bool
}

// attempt is one use of the bus, fully decided when it starts, since every
// contender's bits are known then; a member that leaves is taken out of it.
type attempt struct {
	end time.Time
	// sent lists the members whose (identical) frame completed, and frame is
	// that frame; sent is empty when error flags destroyed the frame, nobody
	// acknowledged it, or its senders left the bus.
	sent  []int
	frame [FrameSize]byte
	// transmitters lists every member that transmitted in the slot.
	transmitters []int
	// receivers lists the members that listened: they receive a completed
	// frame, or detect the error that destroyed it.
	receivers []int
	// destroyed reports error flags destroyed the frame for the receivers.
	destroyed bool
	failed    []txError
}

// arbiter is the pure decision core of one CAN bus: per-member transmit
// queues and controllers, arbitration, fault confinement, and when each
// attempt ends. The caller supplies the clock; not safe for concurrent use.
type arbiter struct {
	bitrate       int
	txQueueFrames int
	restart       time.Duration
	queues        [][]pending
	ctrl          []controller

	// busFreeAt is when the last finished attempt released the bus.
	busFreeAt time.Time
	// current is the attempt on the bus, or nil on an idle bus.
	current *attempt
}

// newArbiter returns an arbiter for a bus of members members, none of them on it yet,
// running at bitrate bits per second, each holding at most txQueueFrames frames waiting
// to transmit, whose bus-off controllers restart after restart. Callers
// guarantee every argument is positive.
func newArbiter(members, bitrate, txQueueFrames int, restart time.Duration) *arbiter {
	return &arbiter{
		bitrate:       bitrate,
		txQueueFrames: txQueueFrames,
		restart:       restart,
		queues:        make([][]pending, members),
		ctrl:          make([]controller, members),
	}
}

// join puts member on the bus with a fresh controller; it hears the attempts that start
// from now on.
func (a *arbiter) join(member int) {
	a.ctrl[member].online = true
}

// leave takes member off the bus with its queue and its controller's state. The attempt on
// the bus goes on without it and ends when it would have; a frame with no other sender is
// lost.
func (a *arbiter) leave(member int) {
	a.queues[member], a.ctrl[member] = nil, controller{}
	att := a.current
	if att == nil {
		return
	}
	// New slices, since sent and transmitters may share one
	att.sent = without(att.sent, member)
	att.transmitters = without(att.transmitters, member)
	att.receivers = without(att.receivers, member)
	att.failed = slices.DeleteFunc(att.failed, func(f txError) bool { return f.member == member })
}

// without returns a copy of members that lacks member.
func without(members []int, member int) []int {
	return slices.DeleteFunc(slices.Clone(members), func(m int) bool { return m == member })
}

// bitTime is how long n bits occupy the bus.
func (a *arbiter) bitTime(n int) time.Duration {
	return time.Duration(n) * time.Second / time.Duration(a.bitrate)
}

// enqueue queues frame, read from member from at now. It rejects a frame
// decodeFrame refuses, drops a frame of a member off the bus and one its bus-off
// controller cannot send, and, once the queue is full, drops the new frame.
func (a *arbiter) enqueue(from int, frame [FrameSize]byte, now time.Time) error {
	h, err := decodeFrame(frame)
	if err != nil {
		return err
	}
	c := &a.ctrl[from]
	if !c.online {
		return fmt.Errorf("member %d: %w", from, errOffBus)
	}
	if c.busOff && now.Before(c.restartAt) {
		return fmt.Errorf("member %d: %w", from, errBusOff)
	}
	if len(a.queues[from]) >= a.txQueueFrames {
		return fmt.Errorf("member %d: %w", from, errQueueFull)
	}
	a.queues[from] = append(a.queues[from], pending{frame: frame, header: h, key: h.arbitrationKey(), arrived: now})
	return nil
}

// step advances the bus to now and returns, in bus order, every event that
// happened by then.
func (a *arbiter) step(now time.Time) []busEvent {
	var out []busEvent
	for {
		// Finish the attempt on the bus if it has ended
		if a.current != nil {
			if a.current.end.After(now) {
				return out
			}
			out = append(out, a.finish()...)
			continue
		}

		// On an idle bus, a recovery due no later than the next slot comes first
		start, slotOK := a.slot()
		at, member, recOK := a.nextRecovery()
		if recOK && !at.After(now) && (!slotOK || !at.After(start)) {
			out = append(out, a.recover(member, at))
			continue
		}
		if !slotOK || start.After(now) {
			return out
		}
		a.begin(start)
	}
}

// nextEvent reports when the bus next changes on its own: the attempt on
// the bus ends, a suspended or recovered frame may start, or a bus-off
// controller recovers. ok is false when nothing is due.
func (a *arbiter) nextEvent() (at time.Time, ok bool) {
	if a.current != nil {
		return a.current.end, true
	}
	start, slotOK := a.slot()
	rec, _, recOK := a.nextRecovery()
	switch {
	case slotOK && recOK:
		return earlier(start, rec), true
	case slotOK:
		return start, true
	default:
		return rec, recOK
	}
}

// earlier returns the earlier of x and y.
func earlier(x, y time.Time) time.Time {
	if y.Before(x) {
		return y
	}
	return x
}

// later returns the later of x and y.
func later(x, y time.Time) time.Time {
	if y.After(x) {
		return y
	}
	return x
}

// ready reports when member i's queue head may contend: once it arrived and
// its controller may transmit. ok is false for an empty queue or a bus-off
// controller.
func (a *arbiter) ready(i int) (at time.Time, ok bool) {
	if len(a.queues[i]) == 0 || a.ctrl[i].busOff {
		return time.Time{}, false
	}
	return later(a.queues[i][0].arrived, a.ctrl[i].eligibleAt), true
}

// slot reports when the next arbitration starts: at the earliest ready
// head, or when the bus frees, whichever is later.
func (a *arbiter) slot() (start time.Time, ok bool) {
	for i := range a.queues {
		if at, ready := a.ready(i); ready && (!ok || at.Before(start)) {
			start, ok = at, true
		}
	}
	return later(start, a.busFreeAt), ok
}

// nextRecovery reports when the earliest restarted bus-off controller would
// have seen its recovery sequences if the bus stays idle. ok is false when
// no controller is bus-off.
func (a *arbiter) nextRecovery() (at time.Time, member int, ok bool) {
	for i := range a.ctrl {
		c := &a.ctrl[i]
		if !c.busOff {
			continue
		}
		from := later(c.countedUntil, a.busFreeAt)
		due := from.Add(a.bitTime((recoveryOccurrences - c.recovered) * recoveryRecessiveBits))
		if !ok || due.Before(at) {
			at, member, ok = due, i, true
		}
	}
	return at, member, ok
}

// recover returns member's controller to the error-active state at at, with
// both counters cleared, and reports the restart to its application.
func (a *arbiter) recover(member int, at time.Time) busEvent {
	c := &a.ctrl[member]
	*c = controller{online: true, reported: stateActive, eligibleAt: at}
	return busEvent{at: at, frame: c.restartFrame(), from: []int{member}, to: []int{member}}
}

// begin credits the idle bus to recovering controllers, then puts the
// lowest-key heads ready by start on the bus.
func (a *arbiter) begin(start time.Time) {
	idleSequence := a.bitTime(recoveryRecessiveBits)
	for i := range a.ctrl {
		c := &a.ctrl[i]
		if from := later(c.countedUntil, a.busFreeAt); c.busOff && start.After(from) {
			c.recovered += int(start.Sub(from) / idleSequence)
			c.countedUntil = start
		}
	}

	var contenders []int
	for i := range a.queues {
		if at, ok := a.ready(i); !ok || at.After(start) {
			continue
		}
		switch {
		case len(contenders) == 0 || a.queues[i][0].key < a.queues[contenders[0]][0].key:
			contenders = []int{i}
		case a.queues[i][0].key == a.queues[contenders[0]][0].key:
			contenders = append(contenders, i)
		}
	}
	a.current = a.resolve(contenders, start)
}

// resolve decides the attempt contenders, all sending the same arbitration
// key, make from start: at the first stuffed bit where they differ, each one
// sending recessive detects a bit error. An error-passive one drops out; an
// error-active one destroys the frame for everybody. Whoever is left sends
// one identical frame, completed if some other online member acknowledges it.
func (a *arbiter) resolve(contenders []int, start time.Time) *attempt {
	att := &attempt{transmitters: contenders}
	for i, c := range a.ctrl {
		if c.online && !c.busOff && !slices.Contains(contenders, i) {
			att.receivers = append(att.receivers, i)
		}
	}
	streams := make(map[int][]wireBit, len(contenders))
	for _, m := range contenders {
		streams[m] = stuff(a.queues[m][0].header.span())
	}

	alive := contenders
	for from := 0; len(alive) > 1; {
		p := divergence(streams, alive, from)
		if p < 0 {
			break
		}
		var survivors []int
		activeLoser := false
		for _, m := range alive {
			if bitAt(streams[m], p).value == 0 {
				survivors = append(survivors, m)
				continue
			}
			activeLoser = activeLoser || a.ctrl[m].errorActive()
			att.failed = append(att.failed, a.bitError(m, streams[m], p))
		}
		if activeLoser {
			att.destroyed = true
			att.end = start.Add(a.bitTime(a.errorWindow(att, streams, survivors, p)))
			return att
		}
		alive, from = survivors, p+1
	}

	head := a.queues[alive[0]][0]
	if len(att.receivers) == 0 {
		// Nobody acknowledges: the error flag starts after the ACK slot
		anyActive := slices.ContainsFunc(alive, func(m int) bool { return a.ctrl[m].errorActive() })
		for _, m := range alive {
			// An error-passive transmitter counts it only if another's active flag disturbs its passive one
			att.failed = append(att.failed, txError{member: m, kind: unix.CAN_ERR_PROT_TX, location: unix.CAN_ERR_PROT_LOC_ACK, ack: true, counted: anyActive})
		}
		ackErrorBits := len(streams[alive[0]]) + 2 + errorFlagBits + errorDelimiterBits + intermissionBits
		att.end = start.Add(a.bitTime(ackErrorBits))
		return att
	}
	att.sent, att.frame = alive, head.frame
	att.end = start.Add(a.bitTime(head.header.bits()))
	return att
}

// bitError is the error member detects at wire bit p of its stream: a
// recessive bit it sent read back dominant. A stuff bit is located in the
// field of the span bit it follows.
func (a *arbiter) bitError(member int, stream []wireBit, p int) txError {
	h := a.queues[member][0].header
	for bitAt(stream, p).index < 0 {
		p--
	}
	return txError{member: member, kind: unix.CAN_ERR_PROT_BIT1 | unix.CAN_ERR_PROT_TX, location: h.errorLocation(bitAt(stream, p).index), counted: true}
}

// divergence is the first wire bit index from from on where the streams of
// members differ, or -1 if they are identical.
func divergence(streams map[int][]wireBit, members []int, from int) int {
	n := 0
	for _, m := range members {
		n = max(n, len(streams[m]))
	}
	for p := from; p < n; p++ {
		first := bitAt(streams[members[0]], p).value
		for _, m := range members[1:] {
			if bitAt(streams[m], p).value != first {
				return p
			}
		}
	}
	return -1
}

// pastCRC is the span index bitAt gives a bit past the CRC sequence.
const pastCRC = math.MaxInt32

// bitAt is wire bit p of stream; past its end, where the CRC delimiter
// follows, a transmitter sends recessive.
func bitAt(stream []wireBit, p int) wireBit {
	if p < len(stream) {
		return stream[p]
	}
	return wireBit{value: 1, index: pastCRC}
}

// errorWindow plays, bit by bit, the error flags that follow an error-active
// bit error at wire bit p: each survivor detects a bit error at its next
// recessive bit, the receivers a stuff error at the sixth equal bit, and each
// error-active detector sends a flag. It records those errors in att and
// returns the attempt's length in bits, through the error delimiter and the
// intermission.
func (a *arbiter) errorWindow(att *attempt, streams map[int][]wireBit, survivors []int, p int) int {
	var flags []int // the first bit of every dominant error flag
	for _, f := range att.failed {
		if a.ctrl[f.member].errorActive() {
			flags = append(flags, p+1)
		}
	}
	dominantAt := func(t int) bool {
		return slices.ContainsFunc(flags, func(s int) bool { return s <= t && t < s+errorFlagBits })
	}

	// The receivers' run of equal bits ends at p with the dominant bit a survivor sent there
	run := 1
	for t := p - 1; t >= 0 && bitAt(streams[survivors[0]], t).value == 0; t-- {
		run++
	}

	sending := slices.Clone(survivors)
	rxFlag, last := -1, p
	for t := p + 1; len(sending) > 0 || rxFlag < 0 || t < slices.Max(flags)+errorFlagBits; t++ {
		bus := byte(1)
		if dominantAt(t) || slices.ContainsFunc(sending, func(m int) bool { return bitAt(streams[m], t).value == 0 }) {
			bus = 0
		}
		sending = slices.DeleteFunc(sending, func(m int) bool {
			if bus == 1 || bitAt(streams[m], t).value == 0 {
				return false
			}
			att.failed = append(att.failed, a.bitError(m, streams[m], t))
			if a.ctrl[m].errorActive() {
				flags = append(flags, t+1)
			}
			return true
		})
		if bus == 0 {
			run++
			last = t
		} else {
			run = 0
		}
		if rxFlag < 0 && run >= errorFlagBits {
			rxFlag = t + 1
			if slices.ContainsFunc(att.receivers, func(m int) bool { return a.ctrl[m].errorActive() }) {
				flags = append(flags, rxFlag)
			}
		}
	}

	return last + 1 + errorDelimiterBits + intermissionBits
}

// finish ends the attempt on the bus: it applies every counter change in
// the order the specification lists them, and returns the attempt's events
// stamped with its end: the completed frame, each transmitter's bus error,
// then each controller's state change, by member index.
func (a *arbiter) finish() []busEvent {
	att := a.current
	a.current = nil
	a.busFreeAt = att.end
	var out []busEvent

	// A restarted bus-off controller sees the attempt's recessive trailer as one recovery sequence
	for i := range a.ctrl {
		c := &a.ctrl[i]
		if c.busOff && !att.end.Before(c.restartAt) {
			c.recovered++
			c.countedUntil = att.end
		}
	}

	if len(att.sent) > 0 {
		for _, m := range att.sent {
			a.queues[m] = a.queues[m][1:]
			a.ctrl[m].transmitted()
		}
		for _, m := range att.receivers {
			a.ctrl[m].received()
		}
		out = append(out, busEvent{at: att.end, frame: att.frame, from: att.sent, to: att.receivers})
	}
	if att.destroyed {
		for _, m := range att.receivers {
			a.ctrl[m].rec++
		}
	}
	for _, f := range att.failed {
		c := &a.ctrl[f.member]
		if f.counted {
			c.transmitError()
		}
		out = append(out, busEvent{at: att.end, frame: c.busErrorFrame(f.kind, f.location, f.ack), from: []int{f.member}})
	}

	// An error-passive transmitter suspends its next transmission
	for _, m := range att.transmitters {
		if a.ctrl[m].state() == statePassive {
			a.ctrl[m].eligibleAt = att.end.Add(a.bitTime(suspendTransmissionBits))
		}
	}

	for i := range a.ctrl {
		c := &a.ctrl[i]
		if c.busOff && c.recovered >= recoveryOccurrences {
			out = append(out, a.recover(i, att.end))
			continue
		}
		s := c.state()
		if s == c.reported {
			continue
		}
		if s == stateBusOff {
			// A bus-off controller loses what it had queued, and restarts after restart
			a.queues[i] = nil
			c.restartAt = att.end.Add(a.restart)
			c.countedUntil, c.recovered = c.restartAt, 0
		}
		c.reported = s
		out = append(out, busEvent{at: att.end, frame: c.stateFrame(), from: []int{i}, to: []int{i}})
	}
	return out
}
