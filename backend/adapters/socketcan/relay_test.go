package socketcan

import (
	"errors"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/sys/unix"
)

// fakeConn is an in-memory Conn: ReadFrame drains in, WriteFrame appends to
// out, Close closes in so a pending ReadFrame unblocks with an error.
type fakeConn struct {
	in  chan [FrameSize]byte
	out chan [FrameSize]byte
}

// newFakeConn returns a fakeConn with buffers for testQueueFrames frames.
func newFakeConn() *fakeConn {
	return &fakeConn{in: make(chan [FrameSize]byte, testQueueFrames), out: make(chan [FrameSize]byte, testQueueFrames)}
}

// testQueueFrames bounds every test relay's transmit queues, and sizes the
// fake connections' buffers so a test can preload a full queue.
const testQueueFrames = 16

// errFakeConnClosed is what a closed fakeConn's ReadFrame returns.
var errFakeConnClosed = errors.New("fake conn closed")

// ReadFrame returns the next frame sent on in, or an error once in is closed.
func (f *fakeConn) ReadFrame() ([FrameSize]byte, error) {
	frame, ok := <-f.in
	if !ok {
		return frame, errFakeConnClosed
	}
	return frame, nil
}

// WriteFrame records frame on out.
func (f *fakeConn) WriteFrame(frame [FrameSize]byte) error {
	f.out <- frame
	return nil
}

// Close closes in, unblocking a pending ReadFrame.
func (f *fakeConn) Close() error {
	close(f.in)
	return nil
}

// startRelay starts a relay with a member on the bus for each of conns. They join last to
// first, so a frame the first one already holds finds the others listening.
func startRelay(t *testing.T, conns []Conn, bitrate, txQueueFrames int, restart time.Duration, tap Tap) *Relay {
	t.Helper()
	r := NewRelay(t.Context(), len(conns), bitrate, txQueueFrames, restart, tap)
	for i, c := range slices.Backward(conns) {
		r.Join(i, c)
	}
	return r
}

// TestRelayForwardsToOtherMembersNotSender checks the core broadcast
// semantics: a frame read from one member reaches every other member and
// never loops back to the sender.
func TestRelayForwardsToOtherMembersNotSender(t *testing.T) {
	a, b, c := newFakeConn(), newFakeConn(), newFakeConn()
	r := startRelay(t, []Conn{a, b, c}, testBitrate, testQueueFrames, testRestart, nil)
	defer func() { _ = r.Stop() }()

	frame := rawFrame(0x42, 1, 0xab)
	a.in <- frame

	for _, dst := range []*fakeConn{b, c} {
		select {
		case got := <-dst.out:
			if got != frame {
				t.Fatalf("forwarded frame = %v, want %v", got, frame)
			}
		case <-time.After(time.Second):
			t.Fatal("timed out waiting for frame to be forwarded")
		}
	}

	select {
	case <-a.out:
		t.Fatal("sender must not receive its own frame")
	case <-time.After(50 * time.Millisecond):
	}
}

// receive reads one frame from dst, failing the test after a second.
func receive(t *testing.T, dst *fakeConn) [FrameSize]byte {
	t.Helper()
	select {
	case got := <-dst.out:
		return got
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for a relayed frame")
	}
	return [FrameSize]byte{}
}

// TestRelayDeliversByPriority checks frames queued while the bus is busy
// reach a receiver in arbitration order, not in the order members sent
// them. The bus is slow enough (about 10ms a frame) that every preloaded
// frame is queued before the first one finishes; that first frame, whichever
// reader got it onto the idle bus, is excluded from the ordering check.
func TestRelayDeliversByPriority(t *testing.T) {
	low, high, rx := newFakeConn(), newFakeConn(), newFakeConn()
	for i := 0; i < 3; i++ {
		low.in <- rawFrame(0x100, 0)
		high.in <- rawFrame(0x001, 0)
	}
	r := startRelay(t, []Conn{low, high, rx}, 5_000, testQueueFrames, testRestart, nil)
	defer func() { _ = r.Stop() }()

	first, _ := decodeFrame(receive(t, rx))
	var rest []uint32
	for i := 0; i < 5; i++ {
		h, err := decodeFrame(receive(t, rx))
		if err != nil {
			t.Fatalf("decode: %v", err)
		}
		rest = append(rest, h.id)
	}
	highLeft, lowLeft := 3, 3
	if first.id == 0x001 {
		highLeft--
	} else {
		lowLeft--
	}
	var want []uint32
	for i := 0; i < highLeft; i++ {
		want = append(want, 0x001)
	}
	for i := 0; i < lowLeft; i++ {
		want = append(want, 0x100)
	}
	if !slices.Equal(rest, want) {
		t.Fatalf("after %#x, delivery order = %#x, want %#x", first.id, rest, want)
	}
}

// TestRelayHoldsFrameForItsBusTime checks a frame is not delivered before
// its transmission could have finished at the bus's bitrate.
func TestRelayHoldsFrameForItsBusTime(t *testing.T) {
	const bitrate = 10_000
	a, b := newFakeConn(), newFakeConn()
	frame := rawFrame(0x123, 8, 1, 2, 3, 4, 5, 6, 7, 8)
	h, err := decodeFrame(frame)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	want := frameTime(h, bitrate)

	r := startRelay(t, []Conn{a, b}, bitrate, testQueueFrames, testRestart, nil)
	defer func() { _ = r.Stop() }()

	sent := time.Now()
	a.in <- frame
	receive(t, b)
	if elapsed := time.Since(sent); elapsed < want {
		t.Fatalf("frame delivered after %s, before its %s bus time", elapsed, want)
	}
}

// TestRelayDropsErrorFrames checks an error frame a member sends never
// reaches the bus, while the member's next ordinary frame still does.
func TestRelayDropsErrorFrames(t *testing.T) {
	a, b := newFakeConn(), newFakeConn()
	r := startRelay(t, []Conn{a, b}, testBitrate, testQueueFrames, testRestart, nil)
	defer func() { _ = r.Stop() }()

	a.in <- rawFrame(unix.CAN_ERR_FLAG, 8)
	a.in <- rawFrame(0x7, 0)
	h, err := decodeFrame(receive(t, b))
	if err != nil || h.id != 0x7 {
		t.Fatalf("first relayed frame = %+v, %v, want id 0x7", h, err)
	}
}

// TestRelayStopClosesConnsAndWaits checks that Stop closes every connection
// and does not return until every forwarding goroutine has exited.
func TestRelayStopClosesConnsAndWaits(t *testing.T) {
	a, b := newFakeConn(), newFakeConn()
	r := startRelay(t, []Conn{a, b}, testBitrate, testQueueFrames, testRestart, nil)

	if err := r.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}

	for _, c := range []*fakeConn{a, b} {
		select {
		case _, ok := <-c.in:
			if ok {
				t.Fatal("conn should be closed")
			}
		default:
			t.Fatal("conn should be closed and drained")
		}
	}
}

// TestRelayTapsEveryCarriedFrame checks the tap is told each frame that
// crosses the bus, with its sender's index and the frame unchanged.
func TestRelayTapsEveryCarriedFrame(t *testing.T) {
	type tapped struct {
		from  int
		frame [FrameSize]byte
	}
	got := make(chan tapped, 2)
	a, b := newFakeConn(), newFakeConn()
	r := startRelay(t, []Conn{a, b}, testBitrate, testQueueFrames, testRestart, func(_ time.Time, from int, frame [FrameSize]byte) {
		got <- tapped{from, frame}
	})
	defer func() { _ = r.Stop() }()

	frame := rawFrame(0x7, 2, 0xcd)
	b.in <- frame
	select {
	case tp := <-got:
		if tp.from != 1 || tp.frame != frame {
			t.Fatalf("tapped %+v, want sender 1 and the frame", tp)
		}
	case <-time.After(time.Second):
		t.Fatal("the tap was never told the frame")
	}
	<-a.out
}

// failingConn is a Conn whose ReadFrame, WriteFrame and Close fail as
// configured; a ReadFrame that does not fail blocks until Close.
type failingConn struct {
	readErr, writeErr, closeErr error
	closed                      chan struct{}
	closes                      atomic.Int32
}

// newFailingConn returns a failingConn with the given errors.
func newFailingConn(readErr, writeErr, closeErr error) *failingConn {
	return &failingConn{readErr: readErr, writeErr: writeErr, closeErr: closeErr, closed: make(chan struct{})}
}

// ReadFrame fails at once with readErr, or blocks until Close.
func (f *failingConn) ReadFrame() ([FrameSize]byte, error) {
	if f.readErr != nil {
		return [FrameSize]byte{}, f.readErr
	}
	<-f.closed
	return [FrameSize]byte{}, errFakeConnClosed
}

// WriteFrame returns writeErr.
func (f *failingConn) WriteFrame([FrameSize]byte) error { return f.writeErr }

// Close unblocks ReadFrame once and returns closeErr.
func (f *failingConn) Close() error {
	if f.closes.Add(1) == 1 {
		close(f.closed)
	}
	return f.closeErr
}

// TestRelayMemberReadFailureKeepsOthers checks a member whose connection
// fails mid-run stops alone: the others keep forwarding and Stop returns.
func TestRelayMemberReadFailureKeepsOthers(t *testing.T) {
	broken := newFailingConn(errors.New("read failed"), nil, nil)
	a, b := newFakeConn(), newFakeConn()
	r := startRelay(t, []Conn{broken, a, b}, testBitrate, testQueueFrames, testRestart, nil)

	frame := rawFrame(0x10, 0)
	a.in <- frame
	if got := receive(t, b); got != frame {
		t.Fatalf("forwarded %v, want %v", got, frame)
	}
	if err := r.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
}

// TestRelayCarriesAMembersFramesAfterADownAndUp checks a read that fails
// because the member's interface went down does not end the member's reader.
func TestRelayCarriesAMembersFramesAfterADownAndUp(t *testing.T) {
	a, b := &downOnceConn{fakeConn: newFakeConn()}, newFakeConn()
	r := startRelay(t, []Conn{a, b}, testBitrate, testQueueFrames, testRestart, nil)
	defer func() { _ = r.Stop() }()

	frame := rawFrame(0x10, 0)
	a.in <- frame
	if got := receive(t, b); got != frame {
		t.Fatalf("forwarded %v, want %v", got, frame)
	}
}

// downOnceConn is a fakeConn whose first read fails as on an interface
// taken down.
type downOnceConn struct {
	*fakeConn
	failed bool
}

// ReadFrame fails once with ENETDOWN, then reads as fakeConn does.
func (d *downOnceConn) ReadFrame() ([FrameSize]byte, error) {
	if !d.failed {
		d.failed = true
		return [FrameSize]byte{}, &os.PathError{Op: "read", Path: "can:vcan0", Err: unix.ENETDOWN}
	}
	return d.fakeConn.ReadFrame()
}

// TestRelayStopReturnsCloseErrors checks Stop reports a close error yet still
// closes every other connection.
func TestRelayStopReturnsCloseErrors(t *testing.T) {
	want := errors.New("close failed")
	first := newFailingConn(nil, nil, want)
	second := newFailingConn(nil, nil, errors.New("later"))
	other := newFakeConn()
	r := startRelay(t, []Conn{first, second, other}, testBitrate, testQueueFrames, testRestart, nil)

	if err := r.Stop(); !errors.Is(err, want) {
		t.Fatalf("Stop = %v, want %v", err, want)
	}
	if second.closes.Load() != 1 {
		t.Fatal("second connection was not closed")
	}
	if _, ok := <-other.in; ok {
		t.Fatal("other connection was not closed")
	}
}

// TestRelayMemberLeavesAndJoins checks the other members go on through the connections they
// have while one leaves and joins again through a new one, that the member that left is
// closed and sent nothing more, and that leaving twice does nothing.
func TestRelayMemberLeavesAndJoins(t *testing.T) {
	a, b, c := newFakeConn(), newFakeConn(), newFakeConn()
	r := startRelay(t, []Conn{a, b, c}, testBitrate, testQueueFrames, testRestart, nil)
	defer func() { _ = r.Stop() }()
	exchange := func(id uint32, listening ...*fakeConn) {
		t.Helper()
		frame := rawFrame(id, 0)
		a.in <- frame
		for _, l := range listening {
			if got := receive(t, l); got != frame {
				t.Fatalf("received %v, want %v", got, frame)
			}
		}
	}
	exchange(0x1, b, c)
	for range 2 {
		if err := r.Leave(2); err != nil {
			t.Fatalf("Leave: %v", err)
		}
	}
	if _, open := <-c.in; open {
		t.Fatal("the connection of the member that left is open")
	}
	exchange(0x2, b)
	if len(c.out) != 0 {
		t.Fatal("the member that left was sent a frame")
	}
	back := newFakeConn()
	r.Join(2, back)
	exchange(0x3, b, back)
	back.in <- rawFrame(0x4, 0)
	if h, err := decodeFrame(receive(t, a)); err != nil || h.id != 0x4 {
		t.Fatalf("a received %+v, %v from the member that is back", h, err)
	}
}

// TestRelayLeaveReturnsTheCloseError checks a failed close is returned and the member is off
// the bus all the same.
func TestRelayLeaveReturnsTheCloseError(t *testing.T) {
	want := errors.New("close failed")
	r := startRelay(t, []Conn{newFailingConn(nil, nil, want)}, testBitrate, testQueueFrames, testRestart, nil)
	if err := r.Leave(0); !errors.Is(err, want) {
		t.Fatalf("Leave = %v, want %v", err, want)
	}
	if err := r.Stop(); err != nil {
		t.Fatalf("Stop after the member left: %v", err)
	}
}

// TestRelayMembersComeAndGoUnderLoad checks members that leave and join all the time, two of
// them together, take no frame from the ones that stay, which see them once and in order.
func TestRelayMembersComeAndGoUnderLoad(t *testing.T) {
	const frames = 500
	a, b := &fakeConn{in: make(chan [FrameSize]byte, frames), out: make(chan [FrameSize]byte, 1<<16)}, &fakeConn{in: make(chan [FrameSize]byte), out: make(chan [FrameSize]byte, frames)}
	r := NewRelay(t.Context(), 4, testBitrate, frames, testRestart, nil)
	defer func() { _ = r.Stop() }()
	r.Join(1, b)
	r.Join(0, a)
	stop := make(chan struct{})
	var churn sync.WaitGroup
	for _, m := range []int{2, 3} {
		churn.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
				}
				c := &fakeConn{in: make(chan [FrameSize]byte, 1), out: make(chan [FrameSize]byte, 1<<16)}
				c.in <- rawFrame(0x700, 0)
				r.Join(m, c)
				time.Sleep(100 * time.Microsecond)
				_ = r.Leave(m)
			}
		})
	}
	for i := range frames {
		a.in <- rawFrame(uint32(i), 0)
	}
	for want := uint32(0); want < frames; {
		h, err := decodeFrame(receive(t, b))
		if err != nil {
			t.Fatal(err)
		}
		if h.id == 0x700 {
			continue
		}
		if h.id != want {
			t.Fatalf("b received frame %d, want %d", h.id, want)
		}
		want++
	}
	close(stop)
	churn.Wait()
}

// TestRelayWriteFailureIsolated checks a member whose writes fail does not
// stop delivery to the others.
func TestRelayWriteFailureIsolated(t *testing.T) {
	a, c := newFakeConn(), newFakeConn()
	deaf := newFailingConn(nil, errors.New("write failed"), nil)
	r := startRelay(t, []Conn{a, deaf, c}, testBitrate, testQueueFrames, testRestart, nil)
	defer func() { _ = r.Stop() }()

	frame := rawFrame(0x2, 0)
	a.in <- frame
	if got := receive(t, c); got != frame {
		t.Fatalf("forwarded %v, want %v", got, frame)
	}
}

// TestRelayTapReportsBusTime checks the tap is stamped with each frame's
// transmission end: two frames queued back to back on a slow bus end exactly
// one frame time apart, whatever the delivery goroutine's lateness.
func TestRelayTapReportsBusTime(t *testing.T) {
	const bitrate = 10_000
	frame := rawFrame(0x7, 0)
	h, err := decodeFrame(frame)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	ats := make(chan time.Time, 2)
	a, b := newFakeConn(), newFakeConn()
	a.in <- frame
	a.in <- frame
	r := startRelay(t, []Conn{a, b}, bitrate, testQueueFrames, testRestart, func(at time.Time, _ int, _ [FrameSize]byte) {
		ats <- at
	})
	defer func() { _ = r.Stop() }()

	first, second := <-ats, <-ats
	if gap := second.Sub(first); gap != frameTime(h, bitrate) {
		t.Fatalf("tap times %s apart, want exactly %s", gap, frameTime(h, bitrate))
	}
}

// slowConn is a fakeConn whose writes each take delay.
type slowConn struct {
	*fakeConn
	delay time.Duration
}

// WriteFrame records frame on out after delay.
func (s slowConn) WriteFrame(frame [FrameSize]byte) error {
	time.Sleep(s.delay)
	return s.fakeConn.WriteFrame(frame)
}

// TestRelaySlowWriteDoesNotDelayTheNextFrame checks the time a member takes to receive a
// frame does not add to the wait for the next one, which ends on the bus meanwhile.
func TestRelaySlowWriteDoesNotDelayTheNextFrame(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const (
			bitrate = 200 // a frame lasts about 250ms
			delay   = 200 * time.Millisecond
		)
		late := make(chan time.Duration, 2)
		a, b := newFakeConn(), slowConn{fakeConn: newFakeConn(), delay: delay}
		a.in <- rawFrame(0x7, 0)
		a.in <- rawFrame(0x7, 0)
		r := startRelay(t, []Conn{a, b}, bitrate, testQueueFrames, testRestart, func(at time.Time, _ int, _ [FrameSize]byte) {
			late <- time.Since(at)
		})
		defer func() { _ = r.Stop() }()

		<-late
		if got := <-late; got != 0 {
			t.Fatalf("second frame delivered %s after its end, want no trace of the %s write before it", got, delay)
		}
	})
}

// TestRelayDropsPastAFullQueue checks a member that outpaces the bus loses
// the frames past its queue, while the queued ones still arrive.
func TestRelayDropsPastAFullQueue(t *testing.T) {
	a, b := newFakeConn(), newFakeConn()
	for i := 0; i < 4; i++ {
		a.in <- rawFrame(0x5, 0)
	}
	r := startRelay(t, []Conn{a, b}, 1_000, 1, testRestart, nil)
	receive(t, b)
	sender := r.seats[0]
	if err := r.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if sender.drops == 0 {
		t.Fatal("no frame was dropped past a one-frame queue")
	}
}

// drain collects every frame written to c until stop is closed, then the
// frames still buffered, and returns them on the result channel.
func drain(c *fakeConn, stop <-chan struct{}) <-chan [][FrameSize]byte {
	result := make(chan [][FrameSize]byte, 1)
	go func() {
		var got [][FrameSize]byte
		for {
			select {
			case f := <-c.out:
				got = append(got, f)
			case <-stop:
				for len(c.out) > 0 {
					got = append(got, <-c.out)
				}
				result <- got
				return
			}
		}
	}()
	return result
}

// TestRelayBusOffAttack drives the bus-off attack through a relay: each
// round the receiver (2) puts a long frame on a slow bus, and the attacker
// (0) and the victim (1) queue their same-key frames behind it, so they
// contend in the same slot. Rounds go on until the victim is bus-off, so a
// round a loaded host schedules too late to collide only costs time. The
// victim's application is told its state changes and finally
// CAN_ERR_BUSOFF; nothing else ever sees an error frame; once bus-off, the
// victim's frames are dropped, and the tap records every bus error under
// its member.
func TestRelayBusOffAttack(t *testing.T) {
	// Slow enough that the preceding frame (about 26ms) leaves a wide margin
	// for both contenders to queue behind it
	const bitrate = 5_000
	attacker, victim, receiver := newFakeConn(), newFakeConn(), newFakeConn()
	var tapped atomic.Int32
	busOff := make(chan struct{})
	var once sync.Once
	r := startRelay(t, []Conn{attacker, victim, receiver}, bitrate, testQueueFrames, time.Minute, func(_ time.Time, from int, frame [FrameSize]byte) {
		if from != 1 || !isErrorFrame(frame) {
			return
		}
		if errID(frame)&unix.CAN_ERR_PROT != 0 {
			tapped.Add(1)
		}
		if errID(frame)&^unix.CAN_ERR_CNT == unix.CAN_ERR_BUSOFF {
			once.Do(func() { close(busOff) })
		}
	})
	stop := make(chan struct{})
	outs := []<-chan [][FrameSize]byte{drain(attacker, stop), drain(victim, stop), drain(receiver, stop)}

	preceding := rawFrame(0x001, 8, 1, 2, 3, 4, 5, 6, 7, 8)
	deadline := time.After(time.Minute)
	for attacking := true; attacking; {
		receiver.in <- preceding
		time.Sleep(time.Millisecond)
		attacker.in <- attackFrame
		victim.in <- victimFrame
		// Long enough for one round's collisions to play out
		select {
		case <-busOff:
			attacking = false
		case <-time.After(120 * time.Millisecond):
		case <-deadline:
			t.Fatal("the victim never went bus-off")
		}
	}
	// Once the relay has read it, a bus-off victim's frame is dropped before
	// its reader can see the connection closed.
	victim.in <- victimFrame
	for len(victim.in) > 0 {
		time.Sleep(time.Millisecond)
	}
	seat := r.seats[1]
	if err := r.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	close(stop)

	got := [][][FrameSize]byte{<-outs[0], <-outs[1], <-outs[2]}
	var victimStates []uint32
	for _, f := range got[1] {
		if isErrorFrame(f) {
			victimStates = append(victimStates, errID(f)&^unix.CAN_ERR_CNT)
		}
	}
	if len(victimStates) == 0 || victimStates[len(victimStates)-1] != unix.CAN_ERR_BUSOFF {
		t.Fatalf("victim error frames = %#x, want them to end with CAN_ERR_BUSOFF", victimStates)
	}
	for _, f := range got[2] {
		if isErrorFrame(f) {
			t.Fatalf("the receiver was written an error frame: %x", f)
		}
	}
	if seat.drops == 0 {
		t.Fatal("the bus-off victim's frame was not dropped")
	}
	if n := tapped.Load(); n < 30 {
		t.Fatalf("tap recorded %d victim bus errors, want the whole attack", n)
	}
}
