package socketcan

import (
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// testBitrate is fast enough that frame times stay small, and a round
// number so expected times are easy to read: one bit is one microsecond.
const testBitrate = 1_000_000

// t0 anchors every arbiter test's virtual timeline.
var t0 = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

// testRestart is how long a test bus's bus-off controllers wait before
// restarting.
const testRestart = 100 * time.Millisecond

// busOf returns a testBitrate bus with all its members on it.
func busOf(members, txQueueFrames int, restart time.Duration) *arbiter {
	a := newArbiter(members, testBitrate, txQueueFrames, restart)
	for i := range members {
		a.join(i)
	}
	return a
}

// duration is how long the empty standard data frame with canID occupies a
// testBitrate bus.
func duration(t *testing.T, canID uint32) time.Duration {
	t.Helper()
	return frameTime(header(t, canID, 0), testBitrate)
}

// mustEnqueue enqueues an empty standard data frame, failing on error.
func mustEnqueue(t *testing.T, a *arbiter, member int, canID uint32, at time.Time) {
	t.Helper()
	if err := a.enqueue(member, rawFrame(canID, 0), at); err != nil {
		t.Fatalf("enqueue(member %d, %#x): %v", member, canID, err)
	}
}

// ids returns each event's CAN id, in order, failing on an error frame.
func ids(t *testing.T, ds []busEvent) []uint32 {
	t.Helper()
	out := make([]uint32, len(ds))
	for i, d := range ds {
		h, err := decodeFrame(d.frame)
		if err != nil {
			t.Fatalf("delivery %d: %v", i, err)
		}
		out[i] = h.id
	}
	return out
}

// TestArbiterIdleBusStartsAtArrival checks a frame reaching an idle bus
// transmits at once and is delivered exactly one frame time later, not
// before.
func TestArbiterIdleBusStartsAtArrival(t *testing.T) {
	a := busOf(2, 4, testRestart)
	if _, ok := a.nextEvent(); ok {
		t.Fatal("nextEvent on an idle bus reported an event")
	}
	mustEnqueue(t, a, 0, 0x123, t0)
	d := duration(t, 0x123)

	if got := a.step(t0); len(got) != 0 {
		t.Fatalf("step at arrival delivered %d frames, want 0", len(got))
	}
	if at, ok := a.nextEvent(); !ok || !at.Equal(t0.Add(d)) {
		t.Fatalf("nextEvent = %s, %v, want %s, true", at, ok, t0.Add(d))
	}
	if got := a.step(t0.Add(d - time.Nanosecond)); len(got) != 0 {
		t.Fatal("frame delivered before its transmission ended")
	}
	got := a.step(t0.Add(d))
	if len(got) != 1 || !slices.Equal(got[0].from, []int{0}) || !slices.Equal(got[0].to, []int{1}) {
		t.Fatalf("step at end = %+v, want one delivery from member 0 to member 1", got)
	}
	if _, ok := a.nextEvent(); ok {
		t.Fatal("nextEvent after the last delivery reported an event")
	}
}

// TestArbiterPriorityWhenBusFrees checks frames queued while the bus is busy
// contend when it frees up, the lowest id winning regardless of which member
// or arrival order.
func TestArbiterPriorityWhenBusFrees(t *testing.T) {
	a := busOf(3, 4, testRestart)
	mustEnqueue(t, a, 0, 0x300, t0)
	mustEnqueue(t, a, 1, 0x200, t0.Add(time.Microsecond))
	mustEnqueue(t, a, 2, 0x050, t0.Add(2*time.Microsecond))

	got := ids(t, a.step(t0.Add(time.Second)))
	if want := []uint32{0x300, 0x050, 0x200}; !slices.Equal(got, want) {
		t.Fatalf("delivery order = %#x, want %#x", got, want)
	}
}

// TestArbiterFirstComeOnIdleBus checks a high id reaching an idle bus first
// holds it: a lower id arriving a nanosecond later cannot preempt a frame
// already transmitting.
func TestArbiterFirstComeOnIdleBus(t *testing.T) {
	a := busOf(2, 4, testRestart)
	mustEnqueue(t, a, 0, 0x7ff, t0)
	mustEnqueue(t, a, 1, 0x000, t0.Add(time.Nanosecond))

	got := ids(t, a.step(t0.Add(time.Second)))
	if want := []uint32{0x7ff, 0x000}; !slices.Equal(got, want) {
		t.Fatalf("delivery order = %#x, want %#x", got, want)
	}
}

// TestArbiterSimultaneousArrival checks frames reaching an idle bus at the
// same instant arbitrate, and two identical frames on the same key pass
// arbitration together and cross the bus as one frame from both senders,
// reaching only the third member.
func TestArbiterSimultaneousArrival(t *testing.T) {
	a := busOf(3, 4, testRestart)
	mustEnqueue(t, a, 0, 0x100, t0)
	mustEnqueue(t, a, 1, 0x010, t0)
	mustEnqueue(t, a, 2, 0x010, t0)

	ds := a.step(t0.Add(time.Second))
	if len(ds) != 2 || !slices.Equal(ds[0].from, []int{1, 2}) || !slices.Equal(ds[0].to, []int{0}) || !slices.Equal(ds[1].from, []int{0}) {
		t.Fatalf("events = %+v, want 0x010 from members 1 and 2 to member 0, then 0x100 from member 0", ds)
	}
	if !ds[0].at.Equal(t0.Add(duration(t, 0x010))) {
		t.Fatalf("identical frames ended at %s, want one frame time", ds[0].at)
	}
}

// TestArbiterFloodStarvesLowerPriority checks a member flooding a dominant
// id keeps the bus until its queue drains, while a lower-priority member's
// frame waits and retransmits rather than being lost.
func TestArbiterFloodStarvesLowerPriority(t *testing.T) {
	a := busOf(2, 8, testRestart)
	mustEnqueue(t, a, 1, 0x100, t0)
	for i := 0; i < 5; i++ {
		mustEnqueue(t, a, 0, 0x000, t0)
	}

	got := ids(t, a.step(t0.Add(time.Second)))
	if want := []uint32{0x000, 0x000, 0x000, 0x000, 0x000, 0x100}; !slices.Equal(got, want) {
		t.Fatalf("delivery order = %#x, want %#x", got, want)
	}
}

// TestArbiterSlotWaitsForArrival checks a frame arriving after the bus went
// idle starts at its own arrival, not at the moment the bus freed up, even
// when step is only called long afterwards.
func TestArbiterSlotWaitsForArrival(t *testing.T) {
	a := busOf(2, 4, testRestart)
	d := duration(t, 0x123)
	mustEnqueue(t, a, 0, 0x123, t0)
	if got := a.step(t0.Add(d)); len(got) != 1 {
		t.Fatalf("first frame: %d deliveries, want 1", len(got))
	}

	arrival := t0.Add(10 * d)
	mustEnqueue(t, a, 1, 0x123, arrival)
	if got := a.step(arrival.Add(d / 2)); len(got) != 0 {
		t.Fatalf("second frame delivered early: %+v", got)
	}
	if at, _ := a.nextEvent(); !at.Equal(arrival.Add(d)) {
		t.Fatalf("second frame ends at %s, want %s", at, arrival.Add(d))
	}
}

// TestArbiterLateStepDoesNotDrift checks a single late step delivers every
// frame that finished in the meantime, and leaves the timeline exactly
// where stepping at every frame boundary would: jitter, never drift.
func TestArbiterLateStepDoesNotDrift(t *testing.T) {
	const n = 10
	d := duration(t, 0x123)

	late := busOf(2, n, testRestart)
	punctual := busOf(2, n, testRestart)
	for i := 0; i < n; i++ {
		mustEnqueue(t, late, 0, 0x123, t0)
		mustEnqueue(t, punctual, 0, 0x123, t0)
	}

	for i := 1; i <= n; i++ {
		if got := punctual.step(t0.Add(time.Duration(i) * d)); len(got) != 1 {
			t.Fatalf("punctual step %d: %d deliveries, want 1", i, len(got))
		}
	}
	if got := late.step(t0.Add(n * d)); len(got) != n {
		t.Fatalf("late step: %d deliveries, want %d", len(got), n)
	}

	// Both buses freed at the same instant: a frame queued right after
	// ends at the same time on each.
	next := t0.Add(n*d - time.Nanosecond)
	mustEnqueue(t, late, 0, 0x123, next)
	mustEnqueue(t, punctual, 0, 0x123, next)
	late.step(t0.Add(n * d))
	punctual.step(t0.Add(n * d))
	lateEnd, _ := late.nextEvent()
	punctualEnd, _ := punctual.nextEvent()
	if !lateEnd.Equal(punctualEnd) || !lateEnd.Equal(t0.Add((n+1)*d)) {
		t.Fatalf("next frame ends at %s (late) and %s (punctual), want both %s", lateEnd, punctualEnd, t0.Add((n+1)*d))
	}
}

// TestArbiterQueueFull checks the frame past a member's queue capacity is
// dropped, while other members' queues are unaffected.
func TestArbiterQueueFull(t *testing.T) {
	a := busOf(2, 2, testRestart)
	mustEnqueue(t, a, 0, 0x1, t0)
	mustEnqueue(t, a, 0, 0x2, t0)
	if err := a.enqueue(0, rawFrame(0x3, 0), t0); !errors.Is(err, errQueueFull) {
		t.Fatalf("third frame: err = %v, want errQueueFull", err)
	}
	mustEnqueue(t, a, 1, 0x4, t0)
}

// TestArbiterRejectsUndecodableFrames checks an error frame and an
// over-length frame never reach a queue.
func TestArbiterRejectsUndecodableFrames(t *testing.T) {
	a := busOf(1, 4, testRestart)
	if err := a.enqueue(0, rawFrame(unix.CAN_ERR_FLAG, 0), t0); !errors.Is(err, errErrorFrame) {
		t.Fatalf("error frame: err = %v, want errErrorFrame", err)
	}
	if err := a.enqueue(0, rawFrame(0x1, maxDataLen+1), t0); err == nil {
		t.Fatal("enqueue accepted an over-length frame")
	}
	if got := a.step(t0.Add(time.Second)); len(got) != 0 {
		t.Fatalf("rejected frames were delivered: %+v", got)
	}
}

// TestArbiterArrivalAtBusFreeContends checks a frame arriving exactly when
// the bus frees contends for that slot and wins on priority.
func TestArbiterArrivalAtBusFreeContends(t *testing.T) {
	a := busOf(3, 4, testRestart)
	d := duration(t, 0x300)
	mustEnqueue(t, a, 0, 0x300, t0)
	mustEnqueue(t, a, 1, 0x200, t0.Add(time.Microsecond))
	mustEnqueue(t, a, 2, 0x100, t0.Add(d))

	got := ids(t, a.step(t0.Add(time.Second)))
	if want := []uint32{0x300, 0x100, 0x200}; !slices.Equal(got, want) {
		t.Fatalf("delivery order = %#x, want %#x", got, want)
	}
}

// TestArbiterTransmissionEnds checks step reports each frame's end time.
func TestArbiterTransmissionEnds(t *testing.T) {
	a := busOf(2, 4, testRestart)
	d := duration(t, 0x123)
	mustEnqueue(t, a, 0, 0x123, t0)
	mustEnqueue(t, a, 0, 0x123, t0)
	got := a.step(t0.Add(time.Second))
	if len(got) != 2 || !got[0].at.Equal(t0.Add(d)) || !got[1].at.Equal(t0.Add(2*d)) {
		t.Fatalf("transmissions = %+v, want ends at %s and %s", got, t0.Add(d), t0.Add(2*d))
	}
}

// TestArbiterMemberJoins checks a member off the bus can neither send nor acknowledge, and
// that once on it, it receives from the next frame on, not the one on the bus.
func TestArbiterMemberJoins(t *testing.T) {
	a := newArbiter(3, testBitrate, 4, testRestart)
	a.join(0)
	a.join(1)
	if err := a.enqueue(2, rawFrame(0x1, 0), t0); !errors.Is(err, errOffBus) {
		t.Fatalf("frame of a member off the bus: err = %v, want errOffBus", err)
	}
	mustEnqueue(t, a, 0, 0x100, t0)
	mustEnqueue(t, a, 0, 0x101, t0)
	a.step(t0)
	a.join(2)
	mustEnqueue(t, a, 2, 0x200, t0)
	got := a.step(t0.Add(time.Second))
	if len(got) != 3 || !slices.Equal(got[0].to, []int{1}) || !slices.Equal(got[1].to, []int{1, 2}) || !slices.Equal(got[2].from, []int{2}) {
		t.Fatalf("events = %+v, want 2 to receive the second frame alone, then to send", got)
	}
}

// TestArbiterMemberLeaves checks a member that leaves takes its queue with it and is no part
// of the frame on the bus, whatever it did in it, while the others' frames keep their order
// and their times; and that back on the bus it starts afresh.
func TestArbiterMemberLeaves(t *testing.T) {
	d := duration(t, 0x100)
	cases := []struct {
		name  string
		queue func(a *arbiter)
		leave []int
		want  []busEvent
	}{
		{"receiver", func(a *arbiter) { mustEnqueue(t, a, 0, 0x100, t0) }, []int{1},
			[]busEvent{{at: t0.Add(d), frame: rawFrame(0x100, 0), from: []int{0}, to: []int{2}}}},
		{"every receiver", func(a *arbiter) { mustEnqueue(t, a, 0, 0x100, t0) }, []int{1, 2},
			[]busEvent{{at: t0.Add(d), frame: rawFrame(0x100, 0), from: []int{0}, to: []int{}}}},
		{"the only sender", func(a *arbiter) { mustEnqueue(t, a, 1, 0x100, t0) }, []int{1}, nil},
		{"one of two senders of one frame", func(a *arbiter) { mustEnqueue(t, a, 0, 0x100, t0); mustEnqueue(t, a, 1, 0x100, t0) }, []int{0},
			[]busEvent{{at: t0.Add(d), frame: rawFrame(0x100, 0), from: []int{1}, to: []int{2}}}},
		{"waiting for the bus", func(a *arbiter) { mustEnqueue(t, a, 0, 0x100, t0); mustEnqueue(t, a, 1, 0x001, t0.Add(1)) }, []int{1},
			[]busEvent{{at: t0.Add(d), frame: rawFrame(0x100, 0), from: []int{0}, to: []int{2}}}},
		{"everybody", func(a *arbiter) { mustEnqueue(t, a, 0, 0x100, t0) }, []int{0, 1, 2}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := busOf(3, 4, testRestart)
			tc.queue(a)
			a.step(t0.Add(1))
			for _, m := range tc.leave {
				a.leave(m)
				a.join(m)
				a.leave(m)
			}
			got := a.step(t0.Add(time.Second))
			if len(got) != len(tc.want) || len(got) > 0 && !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("events = %+v, want %+v", got, tc.want)
			}
			if at, due := a.nextEvent(); due {
				t.Fatalf("the bus still has something at %s", at)
			}
		})
	}
}

// TestArbiterFrameAfterACutOne checks the frame that waits behind one whose sender left
// starts when that one would have ended.
func TestArbiterFrameAfterACutOne(t *testing.T) {
	a := busOf(3, 4, testRestart)
	mustEnqueue(t, a, 0, 0x100, t0)
	mustEnqueue(t, a, 1, 0x100, t0.Add(1))
	a.step(t0.Add(1))
	a.leave(0)
	got := a.step(t0.Add(time.Second))
	if d := duration(t, 0x100); len(got) != 1 || !slices.Equal(got[0].from, []int{1}) || !got[0].at.Equal(t0.Add(2*d)) {
		t.Fatalf("events = %+v, want member 1's frame alone, ending at %s", got, t0.Add(2*d))
	}
}

// TestArbiterLeavingClearsTheController checks a bus-off member that leaves in the middle of
// a collision is no longer recovered nor charged with it, and joins error-active.
func TestArbiterLeavingClearsTheController(t *testing.T) {
	a := busOf(3, 4, testRestart)
	a.ctrl[0] = controller{online: true, busOff: true, tec: 300, reported: stateBusOff, restartAt: t0.Add(testRestart)}
	a.ctrl[1].tec = busOffLimit - errorPenalty
	if err := a.enqueue(1, rawFrame(0x100, 1, 0xff), t0); err != nil {
		t.Fatal(err)
	}
	if err := a.enqueue(2, rawFrame(0x100, 1, 0x00), t0); err != nil {
		t.Fatal(err)
	}
	a.step(t0)
	for _, m := range []int{0, 1} {
		a.leave(m)
		a.join(m)
		if a.ctrl[m] != (controller{online: true}) {
			t.Fatalf("member %d joined with %+v, want a fresh controller", m, a.ctrl[m])
		}
	}
	for _, ev := range a.step(t0.Add(time.Second)) {
		if slices.Equal(ev.from, []int{0}) || slices.Equal(ev.from, []int{1}) {
			t.Fatalf("event %+v of a member that left, want none", ev)
		}
	}
}
