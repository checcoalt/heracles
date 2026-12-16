package socketcan

import (
	"encoding/binary"
	"errors"
	"slices"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// errID is an error frame's class bits, without CAN_ERR_FLAG.
func errID(f [FrameSize]byte) uint32 {
	return binary.NativeEndian.Uint32(f[0:4]) &^ unix.CAN_ERR_FLAG
}

// isErrorFrame reports whether f carries CAN_ERR_FLAG.
func isErrorFrame(f [FrameSize]byte) bool {
	return binary.NativeEndian.Uint32(f[0:4])&unix.CAN_ERR_FLAG != 0
}

// busErrors returns the transmit error count each bus-error record of
// member carries, in order.
func busErrors(events []busEvent, member int) []int {
	var out []int
	for _, ev := range events {
		if slices.Equal(ev.from, []int{member}) && isErrorFrame(ev.frame) && errID(ev.frame)&unix.CAN_ERR_PROT != 0 {
			out = append(out, int(ev.frame[8+6]))
		}
	}
	return out
}

// stateChanges returns, in order, the state each state-change event written
// to member reports: data[1] of a CAN_ERR_CRTL frame, or the class bits of
// any other.
func stateChanges(events []busEvent, member int) []uint32 {
	var out []uint32
	for _, ev := range events {
		if !slices.Equal(ev.to, []int{member}) || !isErrorFrame(ev.frame) {
			continue
		}
		if id := errID(ev.frame); id&unix.CAN_ERR_CRTL != 0 {
			out = append(out, uint32(ev.frame[8+1]))
		} else {
			out = append(out, id&^unix.CAN_ERR_CNT)
		}
	}
	return out
}

// TestCounterState checks the warning and passive thresholds.
func TestCounterState(t *testing.T) {
	cases := []struct {
		count int
		want  errState
	}{{0, stateActive}, {95, stateActive}, {96, stateWarning}, {127, stateWarning}, {128, statePassive}, {300, statePassive}}
	for _, tc := range cases {
		if got := counterState(tc.count); got != tc.want {
			t.Fatalf("counterState(%d) = %d, want %d", tc.count, got, tc.want)
		}
	}
}

// TestControllerCounters checks every counter rule a controller applies
// itself: a success never goes below zero, a reception above the passive
// limit lands on receiveRecoveryCount, and the transmit error that crosses
// busOffLimit makes it bus-off.
func TestControllerCounters(t *testing.T) {
	c := controller{}
	c.transmitted()
	c.received()
	if c.tec != 0 || c.rec != 0 {
		t.Fatalf("counters after successes at zero = %d, %d, want 0, 0", c.tec, c.rec)
	}

	c.rec = 140
	c.received()
	if c.rec != receiveRecoveryCount {
		t.Fatalf("rec after a reception from 140 = %d, want %d", c.rec, receiveRecoveryCount)
	}
	c.received()
	if c.rec != receiveRecoveryCount-1 {
		t.Fatalf("rec after a reception from %d = %d, want one less", receiveRecoveryCount, c.rec)
	}

	c.tec = 247
	c.transmitError()
	if c.busOff || c.state() != statePassive {
		t.Fatalf("tec 255: busOff = %v, state %d, want error-passive", c.busOff, c.state())
	}
	c.transmitError()
	if !c.busOff || c.state() != stateBusOff || c.errorActive() {
		t.Fatalf("tec %d: busOff = %v, want bus-off", c.tec, c.busOff)
	}
}

// TestControllerErrorFrames checks the SocketCAN error frames a controller
// reports: the class, data[1] for each state as can_change_state sets it,
// the counters in data[6] and data[7] capped at a byte, and a bus error's
// type, location and ACK class.
func TestControllerErrorFrames(t *testing.T) {
	cases := []struct {
		name     string
		c        controller
		class    uint32
		crtlBits byte
	}{
		{"active", controller{tec: 3}, unix.CAN_ERR_CRTL, unix.CAN_ERR_CRTL_ACTIVE},
		{"transmit warning", controller{tec: 100}, unix.CAN_ERR_CRTL, unix.CAN_ERR_CRTL_TX_WARNING},
		{"receive passive", controller{tec: 100, rec: 130}, unix.CAN_ERR_CRTL, unix.CAN_ERR_CRTL_RX_PASSIVE},
		{"both passive", controller{tec: 128, rec: 128}, unix.CAN_ERR_CRTL, unix.CAN_ERR_CRTL_TX_PASSIVE | unix.CAN_ERR_CRTL_RX_PASSIVE},
		{"bus-off", controller{tec: 300, busOff: true}, unix.CAN_ERR_BUSOFF, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := tc.c.stateFrame()
			if !isErrorFrame(f) || errID(f) != tc.class|unix.CAN_ERR_CNT || f[4] != unix.CAN_ERR_DLC {
				t.Fatalf("frame id %#x dlc %d, want class %#x with CAN_ERR_CNT and dlc 8", errID(f), f[4], tc.class)
			}
			if f[8+1] != tc.crtlBits {
				t.Fatalf("data[1] = %#x, want %#x", f[8+1], tc.crtlBits)
			}
			if f[8+6] != byte(min(tc.c.tec, 255)) || f[8+7] != byte(tc.c.rec) {
				t.Fatalf("counters = %d, %d, want %d, %d", f[8+6], f[8+7], min(tc.c.tec, 255), tc.c.rec)
			}
		})
	}

	c := controller{tec: 8}
	if f := c.restartFrame(); errID(f) != unix.CAN_ERR_RESTARTED|unix.CAN_ERR_CNT {
		t.Fatalf("restart frame class = %#x", errID(f))
	}
	f := c.busErrorFrame(unix.CAN_ERR_PROT_TX, unix.CAN_ERR_PROT_LOC_ACK, true)
	if errID(f) != unix.CAN_ERR_PROT|unix.CAN_ERR_BUSERROR|unix.CAN_ERR_ACK|unix.CAN_ERR_CNT || f[8+2] != unix.CAN_ERR_PROT_TX || f[8+3] != unix.CAN_ERR_PROT_LOC_ACK {
		t.Fatalf("ACK bus error = %#x data %x", errID(f), f[8:])
	}
	if f := c.busErrorFrame(unix.CAN_ERR_PROT_BIT1, unix.CAN_ERR_PROT_LOC_DATA, false); errID(f)&unix.CAN_ERR_ACK != 0 {
		t.Fatalf("bit error carries CAN_ERR_ACK: %#x", errID(f))
	}
}

// attackID is the identifier both frames of a same-key collision use.
const attackID = 0x100

// victimFrame and attackFrame share attackID and length; the first data bit
// is recessive in the victim's and dominant in the attacker's, so the
// victim reads back a bit error there.
var (
	victimFrame = rawFrame(attackID, 1, 0xff)
	attackFrame = rawFrame(attackID, 1, 0x00)
)

// TestArbiterCollisionDestroysFrame checks one same-key collision between
// error-active members, bit for bit. The frames' first 21 wire bits are
// equal (19 span bits and 2 stuff bits); at bit 21 the victim reads a
// dominant bit as recessive and flags bits 22-27. The attacker sent 5
// dominant bits from bit 21, so its stuff bit at 26 reads dominant: its
// flag covers 27-32. The receiver sees the sixth dominant bit at 26 (the
// last DLC bit, at 20, is recessive) and flags 27-32 too. The bus frees
// after bit 32, the 8-bit delimiter and the 3-bit intermission: 44 bits.
func TestArbiterCollisionDestroysFrame(t *testing.T) {
	a := newArbiter(3, testBitrate, 4, testRestart)
	for m, f := range map[int][FrameSize]byte{0: attackFrame, 1: victimFrame} {
		if err := a.enqueue(m, f, t0); err != nil {
			t.Fatal(err)
		}
	}
	got := a.step(t0.Add(44*time.Microsecond - time.Nanosecond))
	if len(got) != 0 {
		t.Fatalf("events before the bus frees: %+v", got)
	}
	got = a.step(t0.Add(44 * time.Microsecond))
	if len(got) != 2 {
		t.Fatalf("events = %+v, want two bus errors", got)
	}
	victim, attacker := got[0], got[1]
	if !slices.Equal(victim.from, []int{1}) || victim.frame[8+2] != unix.CAN_ERR_PROT_BIT1|unix.CAN_ERR_PROT_TX || victim.frame[8+3] != unix.CAN_ERR_PROT_LOC_DATA || len(victim.to) != 0 {
		t.Fatalf("first event = %+v, want the victim's recessive bit error in the data field, recorded only", victim)
	}
	if !slices.Equal(attacker.from, []int{0}) || attacker.frame[8+3] != unix.CAN_ERR_PROT_LOC_DATA {
		t.Fatalf("second event = %+v, want the attacker's bit error", attacker)
	}
	if a.ctrl[0].tec != 8 || a.ctrl[1].tec != 8 || a.ctrl[2].rec != 1 {
		t.Fatalf("counters = tec %d, %d, rec %d, want 8, 8, 1", a.ctrl[0].tec, a.ctrl[1].tec, a.ctrl[2].rec)
	}
	if len(a.queues[0]) != 1 || len(a.queues[1]) != 1 {
		t.Fatal("a destroyed frame left its sender's queue")
	}
}

// TestArbiterChoShinBusOff reproduces the bus-off attack of Cho and Shin
// (CCS 2016) on a three-member bus: an attacker (0) sends attackFrame in the
// same slot as each victim (1) frame, and a receiver (2) acknowledges.
//
// Phase 1: both are error-active, so each collision destroys both frames
// and both retransmit at once: 16 back-to-back collisions take both
// transmit error counts to 128, error-passive. The 17th collision finds the
// victim error-passive: its passive flag does not disturb the attacker,
// whose frame completes (127), while the victim pays 8 (136) and
// retransmits alone after suspending (135). Phase 2: each periodic victim
// frame costs it 8 and its retransmission gives 1 back, so the 18th attack
// takes it from 254 to 262, past 255: bus-off.
func TestArbiterChoShinBusOff(t *testing.T) {
	const period = 10 * time.Millisecond
	a := newArbiter(3, testBitrate, 4, time.Second)
	attack := func(at time.Time) []busEvent {
		t.Helper()
		if err := a.enqueue(0, attackFrame, at); err != nil {
			t.Fatal(err)
		}
		if err := a.enqueue(1, victimFrame, at); err != nil {
			t.Fatal(err)
		}
		return a.step(at.Add(period / 2))
	}

	events := attack(t0)
	want := []int{8, 16, 24, 32, 40, 48, 56, 64, 72, 80, 88, 96, 104, 112, 120, 128}
	if got := busErrors(events, 0); !slices.Equal(got, want) {
		t.Fatalf("attacker phase 1 trajectory = %v, want %v", got, want)
	}
	if got := busErrors(events, 1); !slices.Equal(got, append(slices.Clone(want), 136)) {
		t.Fatalf("victim phase 1 trajectory = %v, want %v then 136", got, want)
	}
	if a.ctrl[0].tec != 127 || a.ctrl[1].tec != 135 || a.ctrl[2].rec != 14 {
		t.Fatalf("after phase 1: tec %d, %d, rec %d, want 127, 135, 14", a.ctrl[0].tec, a.ctrl[1].tec, a.ctrl[2].rec)
	}
	if i := slices.IndexFunc(events, func(ev busEvent) bool { return !isErrorFrame(ev.frame) }); i < 0 || events[i].frame != attackFrame || !slices.Equal(events[i].to, []int{2}) {
		t.Fatal("the 17th collision did not deliver the attacker's frame to the receiver alone")
	}

	var victimTEC []int
	rounds := 0
	for !a.ctrl[1].busOff {
		rounds++
		events = append(events, attack(t0.Add(time.Duration(rounds)*period))...)
		victimTEC = append(victimTEC, a.ctrl[1].tec)
	}
	if rounds != 18 {
		t.Fatalf("victim bus-off after %d phase-2 attacks, want 18 (trajectory %v)", rounds, victimTEC)
	}
	if victimTEC[0] != 142 || victimTEC[16] != 254 || victimTEC[17] != 262 {
		t.Fatalf("phase 2 trajectory = %v, want 142, 149, ... 254, then 262", victimTEC)
	}
	if got, want := stateChanges(events, 1), []uint32{unix.CAN_ERR_CRTL_TX_WARNING, unix.CAN_ERR_CRTL_TX_PASSIVE, unix.CAN_ERR_BUSOFF}; !slices.Equal(got, want) {
		t.Fatalf("victim state changes = %#x, want %#x", got, want)
	}
	if len(a.queues[1]) != 0 {
		t.Fatal("bus-off kept the victim's queued frames")
	}
	if err := a.enqueue(1, victimFrame, t0.Add(19*period)); !errors.Is(err, errBusOff) {
		t.Fatalf("enqueue while bus-off: err = %v, want errBusOff", err)
	}
}

// TestArbiterPassiveLoserThenActiveCollision checks a three-way collision
// resolves in turns: the error-passive member drops out at the first
// difference without disturbing the others, and the next difference between
// the two error-active members destroys the frame for all.
func TestArbiterPassiveLoserThenActiveCollision(t *testing.T) {
	a := newArbiter(4, testBitrate, 4, testRestart)
	a.ctrl[0].tec, a.ctrl[0].reported = 200, statePassive
	frames := [][FrameSize]byte{rawFrame(attackID, 1, 0xff), rawFrame(attackID, 1, 0x0f), rawFrame(attackID, 1, 0x00)}
	for m, f := range frames {
		if err := a.enqueue(m, f, t0); err != nil {
			t.Fatal(err)
		}
	}
	a.step(t0)
	for _, ev := range a.step(a.current.end) {
		if !isErrorFrame(ev.frame) {
			t.Fatalf("a frame completed: %+v", ev)
		}
	}
	if a.ctrl[0].tec != 208 || a.ctrl[1].tec != 8 || a.ctrl[2].tec != 8 || a.ctrl[3].rec != 1 {
		t.Fatalf("counters = tec %d, %d, %d, rec %d, want 208, 8, 8, 1", a.ctrl[0].tec, a.ctrl[1].tec, a.ctrl[2].tec, a.ctrl[3].rec)
	}
}

// TestArbiterAckError checks a member alone on the bus: nobody acknowledges,
// so each attempt ends with an error flag after the ACK slot and the frame
// retransmits. Its count climbs by 8 to error-passive and stays at 128,
// since an error-passive transmitter does not count an ACK error its
// passive flag met undisturbed: no bus-off.
func TestArbiterAckError(t *testing.T) {
	a := newArbiter(1, testBitrate, 4, testRestart)
	mustEnqueue(t, a, 0, 0x123, t0)
	h := header(t, 0x123, 0)
	ackError := a.bitTime(len(stuff(h.span())) + 2 + errorFlagBits + errorDelimiterBits + intermissionBits)

	first := a.step(t0.Add(ackError))
	if len(first) != 1 || first[0].frame[8+3] != unix.CAN_ERR_PROT_LOC_ACK || errID(first[0].frame)&unix.CAN_ERR_ACK == 0 {
		t.Fatalf("first attempt = %+v, want one ACK error at %s", first, ackError)
	}
	events := a.step(t0.Add(time.Second))
	if got := busErrors(append(first, events...), 0); len(got) < 20 || got[15] != 128 || got[len(got)-1] != 128 {
		t.Fatalf("ACK error trajectory = %v, want 8 up to 128, then 128", got)
	}
	if a.ctrl[0].busOff || len(a.queues[0]) != 1 {
		t.Fatal("a lone member went bus-off or lost its frame")
	}
	if got := stateChanges(events, 0); !slices.Equal(got, []uint32{unix.CAN_ERR_CRTL_TX_WARNING, unix.CAN_ERR_CRTL_TX_PASSIVE}) {
		t.Fatalf("state changes = %#x, want warning then passive", got)
	}
}

// TestArbiterAckErrorDisturbedPassiveCounts checks an error-passive member
// sending the same frame as an error-active one, with nobody else online:
// the active one's flag disturbs the passive flag, so both count the ACK
// error.
func TestArbiterAckErrorDisturbedPassiveCounts(t *testing.T) {
	a := newArbiter(2, testBitrate, 4, testRestart)
	a.ctrl[0].tec, a.ctrl[0].reported = 130, statePassive
	mustEnqueue(t, a, 0, 0x123, t0)
	mustEnqueue(t, a, 1, 0x123, t0)
	a.step(t0)
	a.step(a.current.end)
	if a.ctrl[0].tec != 138 || a.ctrl[1].tec != 8 {
		t.Fatalf("tec = %d, %d, want 138, 8", a.ctrl[0].tec, a.ctrl[1].tec)
	}
}

// TestArbiterSuspendTransmission checks an error-passive member waits 8 bit
// times after its own frame: another member's frame arriving in that window
// takes the bus first, despite a lower priority.
func TestArbiterSuspendTransmission(t *testing.T) {
	a := newArbiter(2, testBitrate, 4, testRestart)
	a.ctrl[0].tec, a.ctrl[0].reported = 200, statePassive
	d := duration(t, 0x001)
	mustEnqueue(t, a, 0, 0x001, t0)
	mustEnqueue(t, a, 0, 0x001, t0)
	mustEnqueue(t, a, 1, 0x7ff, t0.Add(d+time.Microsecond))

	if got := ids(t, a.step(t0.Add(time.Second))); !slices.Equal(got, []uint32{0x001, 0x7ff, 0x001}) {
		t.Fatalf("delivery order = %#x, want 0x001, 0x7ff, 0x001", got)
	}
}

// TestArbiterSuspendedSlotIsAnEvent checks nextEvent reports when a
// suspended frame may start, so the relay wakes for it.
func TestArbiterSuspendedSlotIsAnEvent(t *testing.T) {
	a := newArbiter(2, testBitrate, 4, testRestart)
	a.ctrl[0].tec, a.ctrl[0].reported = 200, statePassive
	d := duration(t, 0x001)
	mustEnqueue(t, a, 0, 0x001, t0)
	mustEnqueue(t, a, 0, 0x001, t0)
	a.step(t0.Add(d))
	if at, ok := a.nextEvent(); !ok || !at.Equal(t0.Add(d+8*time.Microsecond)) {
		t.Fatalf("nextEvent = %s, %v, want the end of suspend transmission", at, ok)
	}
}

// busOff puts member 0's controller into bus-off as finish would at at.
func busOff(a *arbiter, at time.Time) {
	c := &a.ctrl[0]
	c.tec, c.busOff, c.reported = 256, true, stateBusOff
	c.restartAt = at.Add(a.restart)
	c.countedUntil = c.restartAt
}

// TestArbiterBusOffRecoversOnIdleBus checks a bus-off member restarts after
// the configured delay, then rejoins after 128 sequences of 11 recessive
// bits on an idle bus, told by CAN_ERR_RESTARTED; a frame queued after the
// restart waits for the recovery, one queued before it is dropped.
func TestArbiterBusOffRecoversOnIdleBus(t *testing.T) {
	a := newArbiter(2, testBitrate, 4, testRestart)
	busOff(a, t0)
	restart := t0.Add(testRestart)
	recovered := restart.Add(128 * 11 * time.Microsecond)

	if err := a.enqueue(0, rawFrame(0x5, 0), restart.Add(-time.Nanosecond)); !errors.Is(err, errBusOff) {
		t.Fatalf("enqueue before restart: err = %v, want errBusOff", err)
	}
	mustEnqueue(t, a, 0, 0x5, restart)
	if at, ok := a.nextEvent(); !ok || !at.Equal(recovered) {
		t.Fatalf("nextEvent = %s, %v, want recovery at %s", at, ok, recovered)
	}
	if got := a.step(recovered.Add(-time.Nanosecond)); len(got) != 0 {
		t.Fatalf("events before recovery: %+v", got)
	}
	got := a.step(recovered)
	if len(got) != 1 || !slices.Equal(got[0].to, []int{0}) || errID(got[0].frame) != unix.CAN_ERR_RESTARTED|unix.CAN_ERR_CNT {
		t.Fatalf("events at recovery = %+v, want CAN_ERR_RESTARTED to member 0", got)
	}
	if a.ctrl[0].state() != stateActive || a.ctrl[0].tec != 0 {
		t.Fatalf("after recovery: state %d, tec %d, want active with 0", a.ctrl[0].state(), a.ctrl[0].tec)
	}
	if ids(t, a.step(recovered.Add(time.Second)))[0] != 0x5 {
		t.Fatal("the frame queued during recovery was not sent")
	}
}

// TestArbiterBusOffRecoveryCountsFrames checks every attempt on a busy bus
// counts as one recovery sequence, and idle time counts in whole sequences
// of 11 bits; a bus-off member receives none of those frames.
func TestArbiterBusOffRecoveryCountsFrames(t *testing.T) {
	a := newArbiter(3, testBitrate, 130, testRestart)
	busOff(a, t0.Add(-testRestart))
	d := duration(t, 0x7)
	for i := 0; i < 127; i++ {
		mustEnqueue(t, a, 1, 0x7, t0)
	}
	got := a.step(t0.Add(127 * d))
	if len(got) != 127 || slices.Contains(got[0].to, 0) {
		t.Fatalf("got %d events to %v, want 127 frames to member 2 only", len(got), got[0].to)
	}
	if a.ctrl[0].recovered != 127 {
		t.Fatalf("recovered = %d after 127 frames, want 127", a.ctrl[0].recovered)
	}

	// The 128th sequence is 11 idle bits, which come before a frame queued 12 bits later
	next := t0.Add(127*d + 12*time.Microsecond)
	mustEnqueue(t, a, 1, 0x7, next)
	got = a.step(next)
	if want := t0.Add(127*d + 11*time.Microsecond); len(got) != 1 || errID(got[0].frame) != unix.CAN_ERR_RESTARTED|unix.CAN_ERR_CNT || !got[0].at.Equal(want) {
		t.Fatalf("events = %+v, want the recovery at %s", got, want)
	}
}

// TestArbiterRecoveryAtAttemptEnd checks a recovery completed by an
// attempt's trailer is reported when that attempt ends.
func TestArbiterRecoveryAtAttemptEnd(t *testing.T) {
	a := newArbiter(3, testBitrate, 4, testRestart)
	busOff(a, t0.Add(-testRestart))
	a.ctrl[0].recovered = recoveryOccurrences - 1
	a.ctrl[0].countedUntil = t0
	mustEnqueue(t, a, 1, 0x7, t0)
	got := a.step(t0.Add(time.Second))
	if len(got) != 2 || !isErrorFrame(got[1].frame) || a.ctrl[0].busOff {
		t.Fatalf("events = %+v, want the frame then the recovery", got)
	}
}

// TestArbiterIdleTimeCreditsRecovery checks a frame starting on a bus that
// stayed idle after a restart credits the bus-off member with every whole
// 11-bit sequence of that idle time, a partial one dropped, before the
// frame's own trailer adds one more.
func TestArbiterIdleTimeCreditsRecovery(t *testing.T) {
	a := newArbiter(3, testBitrate, 4, testRestart)
	busOff(a, t0.Add(-testRestart))
	start := t0.Add((5*recoveryRecessiveBits + 3) * time.Microsecond)
	mustEnqueue(t, a, 1, 0x7, start)
	if got := a.step(start.Add(duration(t, 0x7))); len(got) != 1 {
		t.Fatalf("events = %+v, want the frame alone", got)
	}
	if a.ctrl[0].recovered != 6 {
		t.Fatalf("recovered = %d, want 5 idle sequences plus the frame's trailer", a.ctrl[0].recovered)
	}
}

// TestArbiterNextEventEarlierOfSlotAndRecovery checks nextEvent reports the
// earlier of a pending slot and a due bus-off recovery.
func TestArbiterNextEventEarlierOfSlotAndRecovery(t *testing.T) {
	recovery := t0.Add(recoveryOccurrences * recoveryRecessiveBits * time.Microsecond)
	cases := []struct {
		name    string
		arrival time.Time
		want    time.Time
	}{
		{"slot first", t0.Add(time.Microsecond), t0.Add(time.Microsecond)},
		{"recovery first", recovery.Add(time.Microsecond), recovery},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := newArbiter(2, testBitrate, 4, testRestart)
			busOff(a, t0.Add(-testRestart))
			mustEnqueue(t, a, 1, 0x7, tc.arrival)
			if at, ok := a.nextEvent(); !ok || !at.Equal(tc.want) {
				t.Fatalf("nextEvent = %s, %v, want %s, true", at, ok, tc.want)
			}
		})
	}
}

// TestBitAtPastStreamIsRecessive checks a transmitter sends recessive past
// its CRC sequence, located past the CRC.
func TestBitAtPastStreamIsRecessive(t *testing.T) {
	stream := stuff([]byte{0, 1})
	if got := bitAt(stream, 1); got != (wireBit{value: 1, index: 1}) {
		t.Fatalf("bitAt(1) = %+v, want the span's second bit", got)
	}
	if got := bitAt(stream, len(stream)); got != (wireBit{value: 1, index: pastCRC}) {
		t.Fatalf("bitAt past the end = %+v, want recessive past the CRC", got)
	}
}
