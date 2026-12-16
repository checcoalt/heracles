package socketcan

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"

	"heracles/backend/adapters/internal/nsthread"
	"heracles/backend/logging"

	nl "github.com/vishvananda/netlink"
	"github.com/vishvananda/netns"
	"golang.org/x/sys/unix"
)

// Client drives vcan interfaces and raw CAN sockets through netlink and
// AF_CAN. It is stateless; the zero value is ready to use.
type Client struct{}

// CreateInterface creates a vcan interface named iface, already up, inside
// the network namespace at netnsPath. It errors if the namespace cannot be
// opened or the link cannot be added.
func (c *Client) CreateInterface(ctx context.Context, netnsPath, iface string) error {
	err := createInterface(netnsPath, iface)
	logging.Trace(ctx, nil, "create vcan interface", "iface", iface, "netns", netnsPath, "failed", err != nil)
	return err
}

// createInterface adds the vcan link with its up flag in one netlink call,
// so a failure never leaves a half-configured interface behind.
func createInterface(netnsPath, iface string) error {
	h, err := netlinkHandleAt(netnsPath)
	if err != nil {
		return err
	}
	defer h.Close()

	la := nl.NewLinkAttrs()
	la.Name = iface
	la.Flags = net.FlagUp
	if err := h.LinkAdd(&nl.GenericLink{LinkAttrs: la, LinkType: "vcan"}); err != nil {
		return fmt.Errorf("create vcan interface %q: %w", iface, err)
	}
	return nil
}

// RemoveInterface deletes the vcan interface named iface inside the network
// namespace at netnsPath. A missing namespace or interface is not an error.
func (c *Client) RemoveInterface(ctx context.Context, netnsPath, iface string) error {
	err := removeInterface(netnsPath, iface)
	logging.Trace(ctx, nil, "remove vcan interface", "iface", iface, "netns", netnsPath, "failed", err != nil)
	return err
}

// removeInterface looks iface up in netnsPath and deletes it.
func removeInterface(netnsPath, iface string) error {
	h, err := netlinkHandleAt(netnsPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	defer h.Close()

	link, err := h.LinkByName(iface)
	if err != nil {
		var missing nl.LinkNotFoundError
		if errors.As(err, &missing) {
			return nil
		}
		return fmt.Errorf("find %q in %q: %w", iface, netnsPath, err)
	}
	if err := h.LinkDel(link); err != nil {
		return fmt.Errorf("delete vcan interface %q: %w", iface, err)
	}
	return nil
}

// netlinkHandleAt opens a netlink handle inside the namespace at netnsPath;
// the caller closes it.
func netlinkHandleAt(netnsPath string) (*nl.Handle, error) {
	ns, err := netns.GetFromPath(netnsPath)
	if err != nil {
		return nil, fmt.Errorf("open netns %q: %w", netnsPath, err)
	}
	defer func() { _ = ns.Close() }()
	h, err := nl.NewHandleAt(ns)
	if err != nil {
		return nil, fmt.Errorf("open netlink handle in %q: %w", netnsPath, err)
	}
	return h, nil
}

// OpenSocket opens a CAN_RAW socket bound to iface inside netnsPath; the
// socket stays in that namespace after the call returns. It errors if the
// namespace or interface is missing or the bind fails.
func (c *Client) OpenSocket(ctx context.Context, netnsPath, iface string) (Conn, error) {
	conn, err := openSocket(ctx, netnsPath, iface)
	logging.Trace(ctx, nil, "open CAN socket", "iface", iface, "netns", netnsPath, "failed", err != nil)
	return conn, err
}

// openSocket creates and binds the socket from a thread inside netnsPath,
// then wraps it in a Conn.
func openSocket(ctx context.Context, netnsPath, iface string) (Conn, error) {
	fd := -1
	err := nsthread.In(ctx, netnsPath, func() error {
		var err error
		fd, err = openBoundCANSocket(iface)
		return err
	})
	if err != nil {
		// A failed switch back can follow a successful open
		if fd >= 0 {
			_ = unix.Close(fd)
		}
		return nil, err
	}
	conn, err := newSocketConn(fd, "can:"+iface)
	if err != nil {
		_ = unix.Close(fd)
		return nil, err
	}
	return conn, nil
}

// openBoundCANSocket opens a CAN_RAW socket bound to iface in the calling
// thread's namespace and returns its descriptor, or -1 on error.
func openBoundCANSocket(iface string) (int, error) {
	link, err := net.InterfaceByName(iface)
	if err != nil {
		return -1, fmt.Errorf("find interface %q: %w", iface, err)
	}
	fd, err := unix.Socket(unix.AF_CAN, unix.SOCK_RAW, unix.CAN_RAW)
	if err != nil {
		return -1, fmt.Errorf("open CAN socket: %w", err)
	}
	if err := unix.Bind(fd, &unix.SockaddrCAN{Ifindex: link.Index}); err != nil {
		_ = unix.Close(fd)
		return -1, fmt.Errorf("bind CAN socket to %q: %w", iface, err)
	}
	return fd, nil
}
