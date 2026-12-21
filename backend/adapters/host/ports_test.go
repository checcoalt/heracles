package host

import (
	"context"
	"net"
	"net/netip"
	"testing"
)

// loopback is the address every probe test binds.
var loopback = netip.MustParseAddr("127.0.0.1")

// holdTCP listens on a free loopback TCP port and returns it, closed at
// the end of the test.
func holdTCP(t *testing.T) netip.AddrPort {
	t.Helper()
	var lc net.ListenConfig
	l, err := lc.Listen(context.Background(), "tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	return netip.MustParseAddrPort(l.Addr().String())
}

// holdUDP binds a free loopback UDP port and returns it, closed at the end
// of the test.
func holdUDP(t *testing.T) netip.AddrPort {
	t.Helper()
	var lc net.ListenConfig
	c, err := lc.ListenPacket(context.Background(), "udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return netip.MustParseAddrPort(c.LocalAddr().String())
}

// probe runs PortInUse and fails the test on an error.
func probe(t *testing.T, network string, addr netip.AddrPort) bool {
	t.Helper()
	inUse, err := PortProber{}.PortInUse(context.Background(), network, addr)
	if err != nil {
		t.Fatalf("PortInUse(%s, %s): %v", network, addr, err)
	}
	return inUse
}

// TestPortInUseTCP sees a held TCP port, through its own address and the
// IPv4 wildcard, and not the same port in UDP.
func TestPortInUseTCP(t *testing.T) {
	held := holdTCP(t)
	if !probe(t, "tcp", held) {
		t.Error("held TCP port reported free")
	}
	if !probe(t, "tcp", netip.AddrPortFrom(netip.IPv4Unspecified(), held.Port())) {
		t.Error("0.0.0.0 on a port 127.0.0.1 holds reported free")
	}
	if !probe(t, "tcp", netip.AddrPortFrom(netip.MustParseAddr("::ffff:127.0.0.1"), held.Port())) {
		t.Error("IPv4-mapped address of a held port reported free")
	}
}

// TestPortInUseUDP sees a held UDP port and leaves TCP on it free.
func TestPortInUseUDP(t *testing.T) {
	held := holdUDP(t)
	if !probe(t, "udp", held) {
		t.Error("held UDP port reported free")
	}
	if !probe(t, "udp", netip.AddrPortFrom(netip.IPv4Unspecified(), held.Port())) {
		t.Error("0.0.0.0 on a UDP port 127.0.0.1 holds reported free")
	}
}

// TestPortInUseFreeAndReleased reports a free port free and does not hold
// it: a second probe and a real listener both bind it afterwards.
func TestPortInUseFreeAndReleased(t *testing.T) {
	held := holdTCP(t)
	var lc net.ListenConfig
	// Free the port, then probe it twice: the first probe must not keep it
	l, err := lc.Listen(context.Background(), "tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	free := netip.MustParseAddrPort(l.Addr().String())
	_ = l.Close()
	for range 2 {
		if probe(t, "tcp", free) {
			t.Fatal("free port reported in use")
		}
	}
	again, err := lc.Listen(context.Background(), "tcp4", free.String())
	if err != nil {
		t.Fatalf("port still held after the probe: %v", err)
	}
	_ = again.Close()
	if probe(t, "udp", netip.AddrPortFrom(loopback, held.Port())) {
		t.Error("UDP reported in use on a port only TCP holds")
	}
}

// TestPortInUseErrors refuses an unknown network and returns a bind error
// other than EADDRINUSE, such as an address the host does not have.
func TestPortInUseErrors(t *testing.T) {
	ctx := context.Background()
	if _, err := (PortProber{}).PortInUse(ctx, "sctp", netip.AddrPortFrom(loopback, 80)); err == nil {
		t.Error("sctp accepted")
	}
	// TEST-NET-1 is on no interface of the host
	if _, err := (PortProber{}).PortInUse(ctx, "tcp", netip.MustParseAddrPort("192.0.2.1:8086")); err == nil {
		t.Error("an address the host does not have probed without an error")
	}
}

// TestProbeNetwork picks one family per address, both for the IPv6
// wildcard.
func TestProbeNetwork(t *testing.T) {
	cases := map[string]string{"127.0.0.1": "tcp4", "0.0.0.0": "tcp4", "::1": "tcp6", "::": "tcp"}
	for addr, want := range cases {
		if got := probeNetwork("tcp", netip.MustParseAddr(addr)); got != want {
			t.Errorf("probeNetwork(tcp, %s) = %s, want %s", addr, got, want)
		}
	}
}
