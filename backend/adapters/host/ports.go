package host

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"

	"heracles/backend/logging"

	"golang.org/x/sys/unix"
)

// PortProber tells whether a host port is free by binding it and closing it
// at once. It sees the ports of the network namespace the process runs in:
// the host's when the binary runs with --network host.
type PortProber struct{}

// PortInUse reports whether network ("tcp" or "udp") port addr is held by a
// socket on this host: true when the kernel refuses to bind it
// (EADDRINUSE). The probe holds the port only for the bind itself. Any
// other failure, such as an address the host does not have or a privileged
// port without the capability, is returned as an error.
func (PortProber) PortInUse(ctx context.Context, network string, addr netip.AddrPort) (bool, error) {
	if network != "tcp" && network != "udp" {
		return false, fmt.Errorf("probe port %s: network %q must be tcp or udp", addr, network)
	}
	// An IPv4-mapped address binds as the IPv4 address it maps
	addr = netip.AddrPortFrom(addr.Addr().Unmap(), addr.Port())
	sock, err := bindPort(ctx, probeNetwork(network, addr.Addr()), addr.String())
	if errors.Is(err, unix.EADDRINUSE) {
		logging.Trace(ctx, nil, "host port in use", "network", network, "addr", addr)
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("probe port %s/%s: %w", addr, network, err)
	}
	if err := sock.Close(); err != nil {
		return false, fmt.Errorf("probe port %s/%s: close: %w", addr, network, err)
	}
	logging.Trace(ctx, nil, "host port free", "network", network, "addr", addr)
	return false, nil
}

// probeNetwork picks the Go network that binds addr as Docker does: one
// family for a specific or IPv4 wildcard address, both families for the
// IPv6 wildcard (a dual-stack socket).
func probeNetwork(network string, addr netip.Addr) string {
	switch {
	case addr.Is4():
		return network + "4"
	case addr.IsUnspecified():
		return network
	default:
		return network + "6"
	}
}

// bindPort binds network address text, a TCP listener or a UDP socket.
func bindPort(ctx context.Context, network, address string) (io.Closer, error) {
	var lc net.ListenConfig
	if network[:3] == "tcp" {
		return lc.Listen(ctx, network, address)
	}
	return lc.ListenPacket(ctx, network, address)
}
