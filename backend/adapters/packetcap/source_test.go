package packetcap

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"heracles/backend/logging"

	"golang.org/x/sys/unix"
)

// datagramSource returns a source over one end of a non-blocking datagram
// socket pair, which stands in for a packet socket without privileges, and
// the descriptor of the other end; both close when the test ends.
func datagramSource(ctx context.Context, t *testing.T) (src *socketSource, peer int) {
	t.Helper()
	fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_DGRAM|unix.SOCK_NONBLOCK|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatalf("socketpair: %v", err)
	}
	t.Cleanup(func() { _ = unix.Close(fds[1]) })
	src, err = newSocketSource(ctx, fds[0], "test0")
	if err != nil {
		t.Fatalf("newSocketSource: %v", err)
	}
	t.Cleanup(func() { _ = src.Close() })
	return src, fds[1]
}

// TestReadPacketReturnsTheDatagram reads what the peer wrote, timestamped
// with the read time since the socket reports no kernel timestamp.
func TestReadPacketReturnsTheDatagram(t *testing.T) {
	src, peer := datagramSource(context.Background(), t)
	frame := []byte{1, 1, 1, 1, 1, 1, 2, 2, 2, 2, 2, 2, 0x88, 0xb5, 0xaa}
	if _, err := unix.Write(peer, frame); err != nil {
		t.Fatalf("write: %v", err)
	}
	before := time.Now()
	p, err := src.ReadPacket()
	after := time.Now()
	if err != nil {
		t.Fatalf("ReadPacket: %v", err)
	}
	if !bytes.Equal(p.Data, frame) || p.Length != len(frame) || p.Timestamp.Before(before) || p.Timestamp.After(after) {
		t.Fatalf("ReadPacket = data %x len %d at %v; want %x len %d within the read", p.Data, p.Length, p.Timestamp, frame, len(frame))
	}
}

// TestCloseUnblocksPendingRead fails a blocked ReadPacket, and every later
// one, with os.ErrClosed.
func TestCloseUnblocksPendingRead(t *testing.T) {
	src, _ := datagramSource(context.Background(), t)
	done := make(chan error, 1)
	go func() { _, err := src.ReadPacket(); done <- err }()
	time.Sleep(20 * time.Millisecond)
	if err := src.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, os.ErrClosed) {
			t.Fatalf("pending ReadPacket = %v, want os.ErrClosed", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not unblock ReadPacket")
	}
	if _, err := src.ReadPacket(); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("ReadPacket after Close = %v, want os.ErrClosed", err)
	}
}

// TestReadPacketEndsOnSocketError reports a read error that is not transient
// as the capture ending on its own, not as a close.
func TestReadPacketEndsOnSocketError(t *testing.T) {
	// recvmsg on a pipe fails with ENOTSOCK at once
	var fds [2]int
	if err := unix.Pipe2(fds[:], unix.O_NONBLOCK|unix.O_CLOEXEC); err != nil {
		t.Fatalf("pipe: %v", err)
	}
	t.Cleanup(func() { _ = unix.Close(fds[1]) })
	src, err := newSocketSource(context.Background(), fds[0], "test0")
	if err != nil {
		t.Fatalf("newSocketSource: %v", err)
	}
	t.Cleanup(func() { _ = src.Close() })
	_, err = src.ReadPacket()
	if !errors.Is(err, unix.ENOTSOCK) || errors.Is(err, os.ErrClosed) || !strings.Contains(err.Error(), "test0") {
		t.Fatalf("ReadPacket = %v, want ENOTSOCK naming the interface", err)
	}
}

// TestNewSocketSourceRejectsInvalidDescriptor fails on a negative descriptor.
func TestNewSocketSourceRejectsInvalidDescriptor(t *testing.T) {
	if src, err := newSocketSource(context.Background(), -1, "test0"); err == nil {
		t.Fatalf("newSocketSource(-1) = %+v, want an error", src)
	}
}

// TestCloseTracesThroughContextLogger logs the close at TRACE on the logger
// the opening context carried.
func TestCloseTracesThroughContextLogger(t *testing.T) {
	var out bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: logging.LevelTrace}))
	src, _ := datagramSource(logging.IntoContext(context.Background(), logger), t)
	if err := src.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if got := out.String(); !strings.Contains(got, "closed capture") || !strings.Contains(got, "iface=test0") {
		t.Fatalf("log = %q, want a closed capture line for test0", got)
	}
}

// udpSource returns a source over a UDP socket on loopback, which stands in for a packet
// socket without privileges and, unlike a socket pair, has the kernel's timestamps, and
// a function that sends it n datagrams.
func udpSource(t *testing.T) (*socketSource, func(n int)) {
	t.Helper()
	fd, err := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM|unix.SOCK_NONBLOCK|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	loopback := &unix.SockaddrInet4{Addr: [4]byte{127, 0, 0, 1}}
	if err := errors.Join(unix.SetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_TIMESTAMPNS, 1), unix.Bind(fd, loopback)); err != nil {
		t.Fatal(err)
	}
	addr, err := unix.Getsockname(fd)
	if err != nil {
		t.Fatal(err)
	}
	src, err := newSocketSource(t.Context(), fd, "test0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = src.Close() })
	peer, err := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = unix.Close(peer) })
	return src, func(n int) {
		t.Helper()
		for range n {
			if err := unix.Sendto(peer, []byte("frame"), 0, addr); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// readAll reads src to its end and returns how many frames it gave.
func readAll(t *testing.T, src *socketSource) int {
	t.Helper()
	for n := 0; ; n++ {
		if _, err := src.ReadPacket(); errors.Is(err, os.ErrClosed) {
			return n
		} else if err != nil {
			t.Fatalf("ReadPacket = %v", err)
		}
	}
}

// TestStopGivesWhatWasReceived checks the frames queued when a capture stops are still
// read, none counted as dropped, and those that come after are not part of it.
func TestStopGivesWhatWasReceived(t *testing.T) {
	src, send := udpSource(t)
	send(50)
	for range 10 {
		if _, err := src.ReadPacket(); err != nil {
			t.Fatal(err)
		}
	}
	src.Stop()
	src.Stop()
	send(5)
	if got := readAll(t, src); got != 40 || src.Dropped() != 0 {
		t.Fatalf("read %d after the stop, dropped %d; want the 40 queued and none", got, src.Dropped())
	}
}

// TestStopCountsWhatIsNotReadInTime checks the frames still queued past the limit are
// counted as dropped, not left out in silence.
func TestStopCountsWhatIsNotReadInTime(t *testing.T) {
	src, send := udpSource(t)
	src.drainLimit = 0
	send(20)
	src.Stop()
	if got := readAll(t, src); got != 0 || src.Dropped() != 20 {
		t.Fatalf("read %d, dropped %d; want the 20 queued counted", got, src.Dropped())
	}
}

// TestStopUnblocksPendingRead checks a read that waits when the capture stops ends with
// os.ErrClosed.
func TestStopUnblocksPendingRead(t *testing.T) {
	src, _ := udpSource(t)
	done := make(chan error, 1)
	go func() { _, err := src.ReadPacket(); done <- err }()
	time.Sleep(20 * time.Millisecond)
	src.Stop()
	select {
	case err := <-done:
		if !errors.Is(err, os.ErrClosed) {
			t.Fatalf("pending ReadPacket = %v, want os.ErrClosed", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Stop did not unblock ReadPacket")
	}
}
