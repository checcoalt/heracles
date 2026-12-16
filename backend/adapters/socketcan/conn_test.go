package socketcan

import (
	"errors"
	"os"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// TestSocketConnCloseUnblocksReadFrame checks the contract relay teardown
// rests on: Close interrupts a ReadFrame already waiting on a real socket.
func TestSocketConnCloseUnblocksReadFrame(t *testing.T) {
	fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_DGRAM, 0)
	if err != nil {
		t.Fatalf("socketpair: %v", err)
	}
	defer func() { _ = unix.Close(fds[1]) }()

	conn, err := newSocketConn(fds[0], "test:can0")
	if err != nil {
		_ = unix.Close(fds[0])
		t.Fatalf("newSocketConn: %v", err)
	}

	readReturned := make(chan error, 1)
	go func() {
		_, err := conn.ReadFrame()
		readReturned <- err
	}()

	// Let the read park before closing, so this exercises interruption of an
	// in-flight read rather than a read that starts already closed.
	time.Sleep(100 * time.Millisecond)
	if err := conn.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	select {
	case err := <-readReturned:
		if err == nil {
			t.Fatal("ReadFrame returned no error after Close")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("ReadFrame still blocked after Close: Relay.Stop would hang forever")
	}
}

// TestSocketConnRoundTrip checks the real Conn moves a whole frame across the
// socket in one read, and that a short frame is reported rather than silently
// accepted.
func TestSocketConnRoundTrip(t *testing.T) {
	fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_DGRAM, 0)
	if err != nil {
		t.Fatalf("socketpair: %v", err)
	}
	defer func() { _ = unix.Close(fds[1]) }()
	conn, err := newSocketConn(fds[0], "test:can0")
	if err != nil {
		_ = unix.Close(fds[0])
		t.Fatalf("newSocketConn: %v", err)
	}
	defer func() { _ = conn.Close() }()

	var frame [FrameSize]byte
	frame[0] = 0x7f
	frame[FrameSize-1] = 0x01
	if _, err := unix.Write(fds[1], frame[:]); err != nil {
		t.Fatalf("write: %v", err)
	}
	got, err := conn.ReadFrame()
	if err != nil {
		t.Fatalf("ReadFrame: %v", err)
	}
	if got != frame {
		t.Fatalf("ReadFrame = %v, want %v", got, frame)
	}

	// A datagram shorter than a CAN frame must be reported, not padded.
	if _, err := unix.Write(fds[1], []byte{0x01, 0x02}); err != nil {
		t.Fatalf("short write: %v", err)
	}
	if _, err := conn.ReadFrame(); err == nil {
		t.Fatal("ReadFrame accepted a short frame")
	}
}

// TestNewSocketConnRejectsBadDescriptor reports a descriptor that cannot be
// made non-blocking.
func TestNewSocketConnRejectsBadDescriptor(t *testing.T) {
	if _, err := newSocketConn(-1, "test:bad"); err == nil {
		t.Fatal("newSocketConn accepted descriptor -1")
	}
}

// TestSocketConnWriteAfterClose reports a write on a closed connection.
func TestSocketConnWriteAfterClose(t *testing.T) {
	conn, peer := socketPair(t)
	defer func() { _ = peer.Close() }()
	_ = conn.Close()
	if err := conn.WriteFrame([FrameSize]byte{}); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("WriteFrame after Close = %v, want os.ErrClosed", err)
	}
}

// socketPair returns two connected socketConns over a datagram socket pair.
func socketPair(t *testing.T) (Conn, Conn) {
	t.Helper()
	fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_DGRAM, 0)
	if err != nil {
		t.Fatalf("socketpair: %v", err)
	}
	a, err := newSocketConn(fds[0], "test:a")
	if err != nil {
		t.Fatalf("newSocketConn: %v", err)
	}
	b, err := newSocketConn(fds[1], "test:b")
	if err != nil {
		t.Fatalf("newSocketConn: %v", err)
	}
	return a, b
}

// TestRelayOverSocketPairs runs a relay over real socketConns: a frame an
// application writes on one member's socket reaches the other member's
// application, and Stop returns with reads parked on real sockets.
func TestRelayOverSocketPairs(t *testing.T) {
	relayA, appA := socketPair(t)
	relayB, appB := socketPair(t)
	defer func() { _ = appA.Close(); _ = appB.Close() }()

	r := NewRelay(t.Context(), []Conn{relayA, relayB}, testBitrate, testQueueFrames, testRestart, nil)
	r.Start()

	frame := rawFrame(0x321, 2, 0xbe, 0xef)
	if err := appA.WriteFrame(frame); err != nil {
		t.Fatalf("WriteFrame: %v", err)
	}
	got := make(chan [FrameSize]byte, 1)
	go func() {
		f, err := appB.ReadFrame()
		if err == nil {
			got <- f
		}
	}()
	select {
	case f := <-got:
		if f != frame {
			t.Fatalf("relayed %v, want %v", f, frame)
		}
	case <-time.After(time.Second):
		t.Fatal("frame did not cross the relay")
	}
	if err := r.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
}
