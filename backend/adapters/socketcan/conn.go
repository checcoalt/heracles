package socketcan

import (
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

// socketConn is a Conn backed by a bound CAN_RAW socket held as a pollable
// *os.File.
type socketConn struct {
	f *os.File
}

// newSocketConn takes ownership of fd, makes it non-blocking and wraps it in
// a pollable *os.File so Close unparks a pending ReadFrame. It errors if fd
// cannot be made non-blocking; fd stays open then.
func newSocketConn(fd int, name string) (Conn, error) {
	if err := unix.SetNonblock(fd, true); err != nil {
		return nil, fmt.Errorf("set %s non-blocking: %w", name, err)
	}
	return &socketConn{f: os.NewFile(uintptr(fd), name)}, nil
}

// ReadFrame reads one struct can_frame; it errors on a short read or once
// the connection is closed.
func (s *socketConn) ReadFrame() ([FrameSize]byte, error) {
	var frame [FrameSize]byte
	n, err := s.f.Read(frame[:])
	if err != nil {
		return frame, err
	}
	if n != FrameSize {
		return frame, fmt.Errorf("short read: %d bytes, want %d", n, FrameSize)
	}
	return frame, nil
}

// WriteFrame writes one struct can_frame; it errors once the connection is
// closed. os.File.Write already reports a short write as an error.
func (s *socketConn) WriteFrame(frame [FrameSize]byte) error {
	_, err := s.f.Write(frame[:])
	return err
}

// Close releases the socket, unparking any ReadFrame waiting on it.
func (s *socketConn) Close() error {
	return s.f.Close()
}
