//go:build integration

package socketcan

import (
	"errors"
	"fmt"
	"math"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/vishvananda/netns"
	"golang.org/x/sys/unix"
)

// busBitrate is the bus these tests run at: the high-speed CAN standard,
// and the default config.toml ships.
const busBitrate = 500_000

// busRestart is the bus-off restart delay these tests run with, the default
// config.toml ships.
const busRestart = 100 * time.Millisecond

// floodInterval paces a flooding sender well above the bus's capacity (an
// 8-byte frame takes about 230us at busBitrate), so its transmit queue stays
// full without overrunning the relay socket's receive buffer.
const floodInterval = 50 * time.Microsecond

// floodSleep is how long a flooding sender yields between bursts. The host's
// real sleep granularity can be far coarser than floodInterval (about 1ms
// on WSL2), so the sender does not rely on it: each burst catches up on
// every frame due since it started.
const floodSleep = 100 * time.Microsecond

// member is one bus member's namespace, with the relay's connection to it
// and an application socket standing in for the node's own software.
type member struct {
	ns   string
	path string
	app  int
}

// setUpBus creates n namespaces, each with a vcan0 opened by both the relay
// and an application socket, and starts a relay over them. Every resource is
// released on test cleanup, failure included.
func setUpBus(t *testing.T, n int) []member {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("socketcan integration test needs root")
	}
	c := &Client{}
	members := make([]member, n)
	conns := make([]Conn, n)
	for i := range members {
		name := fmt.Sprintf("heracles-it-canbus-%d", i)
		members[i] = member{ns: name, path: filepath.Join("/run/netns", name)}
		createNamedNetns(t, name)
		if err := c.CreateInterface(t.Context(), members[i].path, "vcan0"); err != nil {
			t.Skipf("create vcan interface (is the vcan module loaded?): %v", err)
		}
		conn, err := c.OpenSocket(t.Context(), members[i].path, "vcan0")
		if err != nil {
			t.Fatalf("OpenSocket(%s): %v", name, err)
		}
		// Released here if a later member fails; the relay's Stop owns it after
		t.Cleanup(func() { _ = conn.Close() })
		conns[i] = conn
		members[i].app = openAppSocket(t, name, "vcan0")
	}
	r := NewRelay(t.Context(), conns, busBitrate, 64, busRestart, nil)
	t.Cleanup(func() { _ = r.Stop() })
	return members
}

// createNamedNetns creates a fresh named network namespace, deleted on
// cleanup, without leaving the calling thread inside it.
func createNamedNetns(t *testing.T, name string) {
	t.Helper()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	orig, err := netns.Get()
	if err != nil {
		t.Fatalf("get current netns: %v", err)
	}
	defer func() { _ = netns.Set(orig); _ = orig.Close() }()

	_ = netns.DeleteNamed(name) // leftovers from an interrupted run
	h, err := netns.NewNamed(name)
	if err != nil {
		t.Fatalf("create netns %s: %v", name, err)
	}
	_ = h.Close()
	t.Cleanup(func() { _ = netns.DeleteNamed(name) })
}

// openAppSocket opens a raw CAN socket bound to iface inside namespace name,
// with kernel receive timestamps enabled and a receive timeout so a read
// never hangs the test. It is closed on cleanup.
func openAppSocket(t *testing.T, name, iface string) int {
	t.Helper()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	orig, err := netns.Get()
	if err != nil {
		t.Fatalf("get current netns: %v", err)
	}
	defer func() { _ = netns.Set(orig); _ = orig.Close() }()
	target, err := netns.GetFromName(name)
	if err != nil {
		t.Fatalf("open netns %s: %v", name, err)
	}
	defer func() { _ = target.Close() }()
	if err := netns.Set(target); err != nil {
		t.Fatalf("enter netns %s: %v", name, err)
	}

	link, err := net.InterfaceByName(iface)
	if err != nil {
		t.Fatalf("find %s in %s: %v", iface, name, err)
	}
	fd, err := unix.Socket(unix.AF_CAN, unix.SOCK_RAW, unix.CAN_RAW)
	if err != nil {
		t.Fatalf("open CAN socket: %v", err)
	}
	t.Cleanup(func() { _ = unix.Close(fd) })
	if err := unix.Bind(fd, &unix.SockaddrCAN{Ifindex: link.Index}); err != nil {
		t.Fatalf("bind CAN socket: %v", err)
	}
	if err := unix.SetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_TIMESTAMPNS, 1); err != nil {
		t.Fatalf("enable SO_TIMESTAMPNS: %v", err)
	}
	tv := unix.NsecToTimeval((2 * time.Second).Nanoseconds())
	if err := unix.SetsockoptTimeval(fd, unix.SOL_SOCKET, unix.SO_RCVTIMEO, &tv); err != nil {
		t.Fatalf("set SO_RCVTIMEO: %v", err)
	}
	return fd
}

// flood writes frame to fd at one frame per floodInterval on average until
// stop is closed, catching up after every sleep that overran.
func flood(fd int, frame [FrameSize]byte, stop <-chan struct{}) {
	start := time.Now()
	sent := 0
	for {
		select {
		case <-stop:
			return
		default:
		}
		for due := int(time.Since(start) / floodInterval); sent < due; sent++ {
			_, _ = unix.Write(fd, frame[:])
		}
		time.Sleep(floodSleep)
	}
}

// received is one frame an application socket read, with the kernel's
// receive timestamp.
type received struct {
	id uint32
	at time.Time
}

// receiveFrames reads n frames from fd, each with its SO_TIMESTAMPNS kernel
// timestamp, failing the test if the bus goes silent.
func receiveFrames(t *testing.T, fd, n int) []received {
	t.Helper()
	out := make([]received, 0, n)
	buf := make([]byte, FrameSize)
	oob := make([]byte, unix.CmsgSpace(int(unsafe.Sizeof(unix.Timespec{}))))
	for len(out) < n {
		nr, oobn, _, _, err := unix.Recvmsg(fd, buf, oob, 0)
		if errors.Is(err, unix.EINTR) {
			// The Go runtime's preemption signal interrupts a blocking
			// syscall; the frame is still waiting.
			continue
		}
		if err != nil {
			t.Fatalf("recvmsg after %d frames: %v", len(out), err)
		}
		if nr != FrameSize {
			t.Fatalf("recvmsg read %d bytes, want %d", nr, FrameSize)
		}
		at, ok := kernelTimestamp(oob[:oobn])
		if !ok {
			t.Fatal("frame arrived without an SO_TIMESTAMPNS timestamp")
		}
		h, err := decodeFrame([FrameSize]byte(buf))
		if err != nil {
			t.Fatalf("decode received frame: %v", err)
		}
		out = append(out, received{id: h.id, at: at})
	}
	return out
}

// kernelTimestamp extracts the SCM_TIMESTAMPNS control message from oob.
func kernelTimestamp(oob []byte) (time.Time, bool) {
	msgs, err := unix.ParseSocketControlMessage(oob)
	if err != nil {
		return time.Time{}, false
	}
	for _, m := range msgs {
		if m.Header.Level == unix.SOL_SOCKET && m.Header.Type == unix.SO_TIMESTAMPNS && len(m.Data) >= int(unsafe.Sizeof(unix.Timespec{})) {
			ts := (*unix.Timespec)(unsafe.Pointer(&m.Data[0]))
			return time.Unix(ts.Unix()), true
		}
	}
	return time.Time{}, false
}

// warmup is how many initial frames every measurement discards, while the
// flooding sender's queue fills and the bus reaches saturation.
const warmup = 200

// TestRelayAfterInterfaceDownAndUpOnRealVcan checks a node that takes its
// interface down and up again reaches the bus, and is reached, as before.
func TestRelayAfterInterfaceDownAndUpOnRealVcan(t *testing.T) {
	members := setUpBus(t, 2)
	h, err := netlinkHandleAt(members[0].path)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	link, err := h.LinkByName("vcan0")
	if err != nil {
		t.Fatal(err)
	}
	if err := h.LinkSetDown(link); err != nil {
		t.Fatal(err)
	}
	if err := h.LinkSetUp(link); err != nil {
		t.Fatal(err)
	}
	// The application's own socket reports the down once, too
	_, _ = unix.GetsockoptInt(members[0].app, unix.SOL_SOCKET, unix.SO_ERROR)
	for i, frame := range [][FrameSize]byte{rawFrame(0x123, 1, 7), rawFrame(0x124, 1, 8)} {
		if _, err := unix.Write(members[i].app, frame[:]); err != nil {
			t.Fatalf("send from member %d: %v", i, err)
		}
		if got := receiveFrames(t, members[1-i].app, 1); got[0].id != 0x123+uint32(i) {
			t.Fatalf("member %d received %#x", 1-i, got[0].id)
		}
	}
}

// TestRelayPriorityOnRealVcan checks two members flooding at once over a
// real vcan relay: the dominant id holds the bus, and the other member's
// frames reach the receiver only when the dominant queue momentarily runs
// dry.
func TestRelayPriorityOnRealVcan(t *testing.T) {
	members := setUpBus(t, 3)
	stop := make(chan struct{})
	defer close(stop)
	go flood(members[0].app, rawFrame(0x000, 8, 1, 2, 3, 4, 5, 6, 7, 8), stop)
	go flood(members[1].app, rawFrame(0x100, 8, 1, 2, 3, 4, 5, 6, 7, 8), stop)

	frames := receiveFrames(t, members[2].app, warmup+2000)[warmup:]
	low := 0
	for _, f := range frames {
		if f.id == 0x100 {
			low++
		}
	}
	share := float64(low) / float64(len(frames))
	report := priorityReport(len(frames), low)
	t.Log("\n" + report)
	writeReport(t, "can-priority.md", report)
	if share > 0.05 {
		t.Fatalf("0x100 won %.1f%% of a saturated bus against 0x000, want at most 5%%", 100*share)
	}
}

// priorityReport renders the share of a saturated bus each flooding id
// obtained as Markdown.
func priorityReport(n, low int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# CAN relay priority\n\n")
	fmt.Fprintf(&b, "%s", hostLine())
	fmt.Fprintf(&b, "- Bus: %d bit/s, 8-byte frames, two members flooding 0x000 and 0x100, %d frames measured\n\n", busBitrate, n)
	fmt.Fprintf(&b, "| Identifier | Frames | Share |\n| :--- | ---: | ---: |\n")
	fmt.Fprintf(&b, "| 0x000 | %d | %.2f%% |\n", n-low, 100*float64(n-low)/float64(n))
	fmt.Fprintf(&b, "| 0x100 | %d | %.2f%% |\n", low, 100*float64(low)/float64(n))
	return b.String()
}

// hostLine names the kernel and CPU count a measurement ran on, and whether
// the kernel is WSL's, whose timing is not real-time.
func hostLine() string {
	var uts unix.Utsname
	_ = unix.Uname(&uts)
	release := unix.ByteSliceToString(uts.Release[:])
	return fmt.Sprintf("- Host: kernel %s, %d CPUs, WSL: %v\n", release, runtime.NumCPU(), strings.Contains(strings.ToLower(release), "microsoft"))
}

// TestRelayThroughputAndJitterOnRealVcan saturates a real vcan relay from
// one member and measures, at another, how each frame's kernel arrival time
// deviates from the bus's ideal cadence. Under saturation that cadence is
// exactly one frame time, so every deviation is substrate noise, not the
// sender's. Throughput must match the bitrate and must not drift; jitter
// depends on the host, so it is reported (test log and
// target/can-jitter.md) rather than asserted.
func TestRelayThroughputAndJitterOnRealVcan(t *testing.T) {
	members := setUpBus(t, 2)
	frame := rawFrame(0x123, 8, 0xde, 0xad, 0xbe, 0xef, 0x01, 0x02, 0x03, 0x04)
	h, err := decodeFrame(frame)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	ideal := frameTime(h, busBitrate)
	// Two seconds of saturated bus after warmup.
	n := int(2 * time.Second / ideal)

	stop := make(chan struct{})
	defer close(stop)
	go flood(members[0].app, frame, stop)
	frames := receiveFrames(t, members[1].app, warmup+n)[warmup:]

	deviations := make([]time.Duration, 0, len(frames)-1)
	for i := 1; i < len(frames); i++ {
		deviations = append(deviations, frames[i].at.Sub(frames[i-1].at)-ideal)
	}
	slices.Sort(deviations)

	throughputErr := func(window time.Duration) float64 {
		// Worst relative error of frames counted per window, over every
		// whole window in the run.
		worst := 0.0
		start := frames[0].at
		for end := start.Add(window); !end.After(frames[len(frames)-1].at); start, end = end, end.Add(window) {
			count := 0
			for _, f := range frames {
				if !f.at.Before(start) && f.at.Before(end) {
					count++
				}
			}
			want := float64(window) / float64(ideal)
			worst = math.Max(worst, math.Abs(float64(count)-want)/want)
		}
		return 100 * worst
	}
	cumulativeErr := func(k int) float64 {
		// Relative error of the time the first k frames took, against k
		// ideal frame times.
		got := frames[k].at.Sub(frames[0].at)
		want := time.Duration(k) * ideal
		return 100 * (float64(got) - float64(want)) / float64(want)
	}

	half, full := cumulativeErr(len(frames)/2), cumulativeErr(len(frames)-1)
	report := jitterReport(ideal, len(frames), deviations, throughputErr, half, full)
	t.Log("\n" + report)
	writeReport(t, "can-jitter.md", report)

	if math.Abs(full) > 2 {
		t.Fatalf("throughput over the run is off by %.2f%%, want within 2%%", full)
	}
	if math.Abs(half) > 2 {
		t.Fatalf("throughput over the first half is off by %.2f%%, want within 2%%", half)
	}
}

// jitterReport renders the measurement as Markdown.
func jitterReport(ideal time.Duration, n int, deviations []time.Duration, throughputErr func(time.Duration) float64, half, full float64) string {
	pct := func(p float64) time.Duration {
		return deviations[int(math.Min(float64(len(deviations)-1), p*float64(len(deviations))))]
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# CAN relay jitter\n\n")
	fmt.Fprintf(&b, "%s", hostLine())
	fmt.Fprintf(&b, "- Bus: %d bit/s, 8-byte frames, ideal frame time %s, %d frames measured\n\n", busBitrate, ideal, n)
	fmt.Fprintf(&b, "| Inter-arrival deviation | Value |\n| :--- | ---: |\n")
	for _, p := range []struct {
		name string
		q    float64
	}{{"p50", 0.50}, {"p99", 0.99}, {"p99.9", 0.999}} {
		fmt.Fprintf(&b, "| %s | %s |\n", p.name, pct(p.q))
	}
	fmt.Fprintf(&b, "| max | %s |\n| min | %s |\n\n", deviations[len(deviations)-1], deviations[0])
	fmt.Fprintf(&b, "| Throughput error | Value |\n| :--- | ---: |\n")
	for _, w := range []time.Duration{10 * time.Millisecond, 100 * time.Millisecond, time.Second} {
		fmt.Fprintf(&b, "| worst %s window | %.2f%% |\n", w, throughputErr(w))
	}
	fmt.Fprintf(&b, "| cumulative, first half | %.3f%% |\n| cumulative, whole run | %.3f%% |\n", half, full)
	return b.String()
}

// writeReport saves report as name under the repository's gitignored target/.
func writeReport(t *testing.T, name, report string) {
	t.Helper()
	dir := filepath.Join("..", "..", "..", "target")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Logf("create %s: %v (report only in the test log)", dir, err)
		return
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(report), 0o644); err != nil {
		t.Logf("write %s: %v (report only in the test log)", path, err)
	}
}

// readErrorFrames reads every frame fd receives until stop is closed and
// sends each error frame's class bits on the returned channel.
func readErrorFrames(fd int, stop <-chan struct{}) <-chan uint32 {
	out := make(chan uint32, 256)
	go func() {
		buf := make([]byte, FrameSize)
		for {
			select {
			case <-stop:
				return
			default:
			}
			n, err := unix.Read(fd, buf)
			if err != nil || n != FrameSize {
				continue // the receive timeout, or the Go runtime's preemption signal
			}
			if f := [FrameSize]byte(buf); isErrorFrame(f) {
				out <- errID(f) &^ unix.CAN_ERR_CNT
			}
		}
	}()
	return out
}

// TestRelayBusOffAttackOnRealVcan runs the bus-off attack of Cho and Shin
// over real vcan interfaces: each round the receiver (2) queues frames of a
// higher priority, and the attacker (0) and the victim (1) write their
// same-key frames behind them, so both contend in the same slot. A victim
// socket that set CAN_RAW_ERR_FILTER is told CAN_ERR_BUSOFF, then
// CAN_ERR_RESTARTED once the controller restarts and recovers; the
// victim's plain application socket and the receiver's are shielded from
// every error frame, as on real hardware.
func TestRelayBusOffAttackOnRealVcan(t *testing.T) {
	members := setUpBus(t, 3)
	errFD := openAppSocket(t, members[1].ns, "vcan0")
	if err := unix.SetsockoptInt(errFD, unix.SOL_CAN_RAW, unix.CAN_RAW_ERR_FILTER, unix.CAN_ERR_MASK); err != nil {
		t.Fatalf("set CAN_RAW_ERR_FILTER: %v", err)
	}
	stop := make(chan struct{})
	defer close(stop)
	victimErrors := readErrorFrames(errFD, stop)
	plainVictim := readErrorFrames(members[1].app, stop)
	plainReceiver := readErrorFrames(members[2].app, stop)

	preceding := rawFrame(0x001, 8, 1, 2, 3, 4, 5, 6, 7, 8)
	attack := rawFrame(0x100, 1, 0x00)
	victim := rawFrame(0x100, 1, 0xff)
	busOff := false
	for round := 0; round < 500 && !busOff; round++ {
		// Four preceding frames hold the bus for about 1ms while both attack frames queue
		for i := 0; i < 4; i++ {
			_, _ = unix.Write(members[2].app, preceding[:])
		}
		_, _ = unix.Write(members[0].app, attack[:])
		_, _ = unix.Write(members[1].app, victim[:])
		deadline := time.After(10 * time.Millisecond)
	drain:
		for {
			select {
			case class := <-victimErrors:
				busOff = busOff || class == unix.CAN_ERR_BUSOFF
			case <-deadline:
				break drain
			}
		}
	}
	if !busOff {
		t.Fatal("the victim never reported CAN_ERR_BUSOFF")
	}

	timeout := time.After(busRestart + time.Second)
	for restarted := false; !restarted; {
		select {
		case class := <-victimErrors:
			restarted = class == unix.CAN_ERR_RESTARTED
		case <-timeout:
			t.Fatal("the victim never reported CAN_ERR_RESTARTED")
		}
	}
	select {
	case class := <-plainVictim:
		t.Fatalf("the victim's plain socket received error frame %#x", class)
	case class := <-plainReceiver:
		t.Fatalf("the receiver received error frame %#x", class)
	default:
	}
}
