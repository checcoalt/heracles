package packetcap

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"heracles/backend/logging"

	"golang.org/x/sys/unix"
)

// drainLimit is how long after the stop the frames still queued are read; the rest are
// counted as dropped, so a slow reader does not hold the network of a node.
const drainLimit = 2 * time.Second

// socketSource is a Source over one bound packet socket; buf and oob are
// reused by every read, and logger is the one Open's context carried.
type socketSource struct {
	iface    string
	file     *os.File
	conn     syscall.RawConn
	buf, oob []byte
	stopping sync.Once
	// stopped is when Stop was called, nil before.
	stopped atomic.Pointer[time.Time]
	// drainLimit is the constant, but for a test.
	drainLimit time.Duration
	closed     atomic.Bool
	dropped    atomic.Uint64
	logger     *slog.Logger
}

// newSocketSource wraps the non-blocking descriptor fd as the source of
// iface. The runtime poller then parks reads, so Close unblocks them. It
// fails, closing fd, when fd is not a valid descriptor.
func newSocketSource(ctx context.Context, fd int, iface string) (*socketSource, error) {
	file := os.NewFile(uintptr(fd), "packet:"+iface) //nolint:gosec // G115: NewFile rejects a negative descriptor
	conn, err := file.SyscallConn()
	if err != nil {
		_ = file.Close()
		return nil, err
	}
	return &socketSource{
		iface:      iface,
		file:       file,
		conn:       conn,
		buf:        make([]byte, vlanHeadroom+SnapLen),
		oob:        make([]byte, oobLen),
		drainLimit: drainLimit,
		logger:     logging.FromContext(ctx, nil),
	}, nil
}

// ReadPacket blocks for the next frame. It fails with os.ErrClosed once closed, or stopped
// with nothing left from before the stop, or with the socket's error; no interface going
// down or away is one.
func (s *socketSource) ReadPacket() (Packet, error) {
	ended := fmt.Errorf("packetcap: read %q: %w", s.iface, os.ErrClosed)
	for {
		stopped := s.stopped.Load()
		n, oobn, err := s.recv(stopped != nil)
		switch {
		case s.closed.Load(), stopped != nil && errors.Is(err, unix.EAGAIN):
			return Packet{}, ended
		case errors.Is(err, os.ErrDeadlineExceeded):
			// Stop woke the read: what is queued remains
			continue
		case err != nil:
			return Packet{}, fmt.Errorf("packetcap: read %q: %w", s.iface, err)
		}
		p, err := decodeFrame(s.buf, n, s.oob[:oobn], time.Now())
		if stopped == nil || err != nil {
			return p, err
		}
		if time.Since(*stopped) < s.drainLimit {
			return p, nil
		}
		s.dropped.Add(1)
	}
}

// recv reads one datagram into buf after the headroom, with its control messages into
// oob: it waits for one, or, for a source that is stopped, takes one already there or
// fails with EAGAIN. n is the frame's full length (MSG_TRUNC), which may exceed what
// fitted.
func (s *socketSource) recv(stopped bool) (n, oobn int, err error) {
	var recvErr error
	receive := func(fd uintptr) bool {
		for recvErr = unix.EINTR; recvErr == unix.EINTR; { //nolint:errorlint // Recvmsg returns a bare errno
			n, oobn, _, _, recvErr = unix.Recvmsg(int(fd), s.buf[vlanHeadroom:], s.oob, unix.MSG_TRUNC) //nolint:gosec // G115: fd is the socket's descriptor
		}
		return recvErr != unix.EAGAIN
	}
	if stopped {
		err = s.conn.Control(func(fd uintptr) { receive(fd) })
	} else {
		err = s.conn.Read(receive)
	}
	if err == nil {
		err = recvErr
	}
	return n, oobn, err
}

// Dropped returns the frames the kernel discarded until the stop, and those left when
// the time to read them was over.
func (s *socketSource) Dropped() uint64 { return s.dropped.Load() }

// Stop ends the capture at this moment: the socket takes no more frames, those it holds
// are left to read, and those the kernel discarded so far are counted. It wakes a pending
// ReadPacket. A second Stop does nothing.
func (s *socketSource) Stop() {
	s.stopping.Do(func() {
		_ = s.conn.Control(func(fd uintptr) {
			// A frame's timestamp does not tell what came before: one the kernel did
			// not stamp has the time it is read at
			_ = attachFilter(int(fd), nothingFilter())                                                                //nolint:gosec // G115: fd is the socket's descriptor
			if st, err := unix.GetsockoptTpacketStats(int(fd), unix.SOL_PACKET, unix.PACKET_STATISTICS); err == nil { //nolint:gosec // G115: fd is the socket's descriptor
				s.dropped.Add(uint64(st.Drops))
			}
		})
		now := time.Now()
		s.stopped.Store(&now)
		// A descriptor the poller does not take has no read to wake
		_ = s.file.SetReadDeadline(now)
	})
}

// Close stops the capture, closes the socket and unblocks a pending ReadPacket.
func (s *socketSource) Close() error {
	s.Stop()
	s.closed.Store(true)
	err := s.file.Close()
	logging.Trace(context.Background(), s.logger, "closed capture", "iface", s.iface, "dropped", s.Dropped(), "error", err)
	return err
}
