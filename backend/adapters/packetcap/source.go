package packetcap

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"sync/atomic"
	"syscall"
	"time"

	"heracles/backend/logging"

	"golang.org/x/sys/unix"
)

// socketSource is a Source over one bound packet socket; buf and oob are
// reused by every read, and logger is the one Open's context carried.
type socketSource struct {
	iface    string
	file     *os.File
	conn     syscall.RawConn
	buf, oob []byte
	closed   atomic.Bool
	dropped  atomic.Uint64
	logger   *slog.Logger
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
		iface:  iface,
		file:   file,
		conn:   conn,
		buf:    make([]byte, vlanHeadroom+SnapLen),
		oob:    make([]byte, oobLen),
		logger: logging.FromContext(ctx, nil),
	}, nil
}

// ReadPacket blocks for the next frame, riding out a link going down. It
// fails with os.ErrClosed once closed, or with the socket's error.
func (s *socketSource) ReadPacket() (Packet, error) {
	for {
		n, oobn, err := s.recv()
		if s.closed.Load() {
			return Packet{}, fmt.Errorf("packetcap: read %q: %w", s.iface, os.ErrClosed)
		}
		if err == nil {
			return decodeFrame(s.buf, n, s.oob[:oobn], time.Now())
		}
		if !transient(err) {
			return Packet{}, fmt.Errorf("packetcap: read %q: %w", s.iface, err)
		}
		s.logger.Debug("capture link went down, waiting for it", "iface", s.iface, "error", err)
	}
}

// recv waits for one datagram and reads it into buf after the headroom, with
// its control messages into oob. n is the frame's full length (MSG_TRUNC),
// which may exceed what fitted.
func (s *socketSource) recv() (n, oobn int, err error) {
	var recvErr error
	err = s.conn.Read(func(fd uintptr) bool {
		n, oobn, _, _, recvErr = unix.Recvmsg(int(fd), s.buf[vlanHeadroom:], s.oob, unix.MSG_TRUNC) //nolint:gosec // G115: fd is the socket's descriptor
		return recvErr != unix.EAGAIN
	})
	if err == nil {
		err = recvErr
	}
	return n, oobn, err
}

// Dropped returns the frames the kernel discarded, counted by Close.
func (s *socketSource) Dropped() uint64 { return s.dropped.Load() }

// Close counts the discarded frames, closes the socket and unblocks a pending
// ReadPacket.
func (s *socketSource) Close() error {
	// Before closed is set, so a reader that sees the end finds the count.
	// Reading the statistics resets them: a second Close adds nothing.
	_ = s.conn.Control(func(fd uintptr) {
		if st, err := unix.GetsockoptTpacketStats(int(fd), unix.SOL_PACKET, unix.PACKET_STATISTICS); err == nil { //nolint:gosec // G115: fd is the socket's descriptor
			s.dropped.Add(uint64(st.Drops))
		}
	})
	s.closed.Store(true)
	err := s.file.Close()
	logging.Trace(context.Background(), s.logger, "closed capture", "iface", s.iface, "dropped", s.Dropped(), "error", err)
	return err
}
