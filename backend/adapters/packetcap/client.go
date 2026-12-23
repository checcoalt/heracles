package packetcap

import (
	"context"
	"fmt"
	"net"

	"heracles/backend/adapters/internal/nsthread"
	"heracles/backend/logging"

	"golang.org/x/sys/unix"
)

// Client opens captures. It is stateless; the zero value is ready to use.
type Client struct{}

// Open captures iface inside the network namespace at netnsPath: every frame,
// or only those it receives when inbound is set. The socket stays bound to
// that namespace, and the source logs through the logger ctx carries. It
// fails if the namespace or interface is missing or the socket cannot be set
// up.
func (Client) Open(ctx context.Context, netnsPath, iface string, inbound bool) (Source, error) {
	fd, err := openSocketIn(ctx, netnsPath, iface, inbound)
	if err != nil {
		return nil, fmt.Errorf("packetcap: capture %q in %q: %w", iface, netnsPath, err)
	}
	src, err := newSocketSource(ctx, fd, iface)
	if err != nil {
		return nil, fmt.Errorf("packetcap: capture %q in %q: %w", iface, netnsPath, err)
	}
	logging.Trace(ctx, nil, "opened capture", "netns", netnsPath, "iface", iface, "inbound", inbound)
	return src, nil
}

// openSocketIn opens the capture socket of iface from inside the namespace at
// netnsPath and returns its descriptor. A socket opened before a failed
// namespace restore is closed.
func openSocketIn(ctx context.Context, netnsPath, iface string, inbound bool) (int, error) {
	fd := -1
	err := nsthread.In(ctx, netnsPath, func() error {
		var err error
		fd, err = openSocket(iface, inbound)
		return err
	})
	if err != nil {
		if fd >= 0 {
			_ = unix.Close(fd)
		}
		return -1, err
	}
	return fd, nil
}

// openSocket opens a non-blocking AF_PACKET socket on iface in the calling
// thread's namespace. It is created with protocol 0, which queues nothing, so
// the inbound filter is in place before the bind starts delivery.
func openSocket(iface string, inbound bool) (int, error) {
	ifi, err := net.InterfaceByName(iface)
	if err != nil {
		return -1, err
	}
	fd, err := unix.Socket(unix.AF_PACKET, unix.SOCK_RAW|unix.SOCK_NONBLOCK|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return -1, fmt.Errorf("open packet socket: %w", err)
	}
	if err := configure(fd, inbound); err != nil {
		_ = unix.Close(fd)
		return -1, err
	}
	if err := unix.Bind(fd, &unix.SockaddrLinklayer{Protocol: htons(unix.ETH_P_ALL), Ifindex: ifi.Index}); err != nil {
		_ = unix.Close(fd)
		return -1, fmt.Errorf("bind packet socket: %w", err)
	}
	return fd, nil
}

// configure enlarges the receive buffer, asks for the auxdata carrying a
// stripped VLAN tag and for nanosecond timestamps, and attaches the inbound
// filter when requested.
func configure(fd int, inbound bool) error {
	// Past net.core.rmem_max only CAP_NET_ADMIN may go; without it, up to there
	if unix.SetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_RCVBUFFORCE, recvBuffer) != nil {
		if err := unix.SetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_RCVBUF, recvBuffer); err != nil {
			return fmt.Errorf("set the receive buffer: %w", err)
		}
	}
	if err := unix.SetsockoptInt(fd, unix.SOL_PACKET, unix.PACKET_AUXDATA, 1); err != nil {
		return fmt.Errorf("enable PACKET_AUXDATA: %w", err)
	}
	if err := unix.SetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_TIMESTAMPNS, 1); err != nil {
		return fmt.Errorf("enable SO_TIMESTAMPNS: %w", err)
	}
	if !inbound {
		return nil
	}
	filter := inboundFilter()
	prog := unix.SockFprog{Len: uint16(len(filter)), Filter: &filter[0]} //nolint:gosec // G115: the filter has four instructions
	if err := unix.SetsockoptSockFprog(fd, unix.SOL_SOCKET, unix.SO_ATTACH_FILTER, &prog); err != nil {
		return fmt.Errorf("attach inbound filter: %w", err)
	}
	return nil
}
