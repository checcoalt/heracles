//go:build integration

package packetcap

import (
	"bytes"
	"context"
	"errors"
	"net"
	"os"
	"testing"
	"time"

	nl "github.com/vishvananda/netlink"
	"golang.org/x/sys/unix"
)

// requireRoot skips a test that needs setns and a packet socket.
func requireRoot(t *testing.T) {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("capturing needs root (setns and a packet socket)")
	}
}

// openCapture opens a capture and closes it when the test ends.
func openCapture(t *testing.T, iface string, inbound bool) Source {
	t.Helper()
	src, err := Client{}.Open(context.Background(), "/proc/self/ns/net", iface, inbound)
	if err != nil {
		t.Fatalf("Open %s: %v", iface, err)
	}
	t.Cleanup(func() { _ = src.Close() })
	return src
}

// waitFor reads src until match accepts a frame, failing after timeout.
func waitFor(t *testing.T, src Source, timeout time.Duration, match func(Packet) bool) {
	t.Helper()
	found := make(chan bool, 1)
	go func() {
		for {
			p, err := src.ReadPacket()
			if err != nil {
				found <- false
				return
			}
			if match(p) {
				found <- true
				return
			}
		}
	}()
	select {
	case ok := <-found:
		if !ok {
			t.Fatal("the capture ended before the frame was seen")
		}
	case <-time.After(timeout):
		t.Fatal("the frame never appeared in the capture")
	}
}

// sendUDP sends payload to a loopback socket of its own count times.
func sendUDP(t *testing.T, payload []byte, count int) {
	t.Helper()
	var lc net.ListenConfig
	pc, err := lc.ListenPacket(context.Background(), "udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = pc.Close() }()
	for range count {
		if _, err := pc.WriteTo(payload, pc.LocalAddr()); err != nil {
			t.Fatal(err)
		}
	}
}

// TestCaptureLoopback captures lo through /proc/self/ns/net, finds a UDP
// probe sent to itself, and checks Close unblocks a pending read with
// os.ErrClosed. Needs root.
func TestCaptureLoopback(t *testing.T) {
	requireRoot(t)
	src := openCapture(t, "lo", false)
	if got := len(src.(*socketSource).buf); got != vlanHeadroom+SnapLen {
		t.Fatalf("read buffer holds %d bytes, want headroom plus SnapLen", got)
	}
	payload := []byte("heracles-packetcap-probe")
	sendUDP(t, payload, 1)
	waitFor(t, src, 5*time.Second, func(p Packet) bool {
		return bytes.Contains(p.Data, payload) && p.Length >= len(p.Data) && !p.Timestamp.IsZero()
	})

	done := make(chan error, 1)
	go func() { _, err := src.ReadPacket(); done <- err }()
	if err := src.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, os.ErrClosed) {
			t.Fatalf("ReadPacket after Close = %v, want os.ErrClosed", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not unblock ReadPacket")
	}
}

// TestDroppedCountsUnreadFrames overflows an unread capture and finds the
// loss counted once by Close, while a capture read in time reports none. It
// also checks the buffer exceeds the kernel's default. Needs root.
func TestDroppedCountsUnreadFrames(t *testing.T) {
	requireRoot(t)
	src := openCapture(t, "lo", false)
	var size int
	if err := src.(*socketSource).conn.Control(func(fd uintptr) {
		size, _ = unix.GetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_RCVBUF)
	}); err != nil {
		t.Fatal(err)
	}
	if size < recvBuffer {
		t.Errorf("receive buffer = %d bytes, want at least %d", size, recvBuffer)
	}
	// Each probe crosses loopback twice: more than the buffer holds
	payload := make([]byte, 60000)
	sendUDP(t, payload, size/len(payload)+1)
	for range 2 {
		_ = src.Close()
	}
	if src.Dropped() == 0 {
		t.Error("Dropped = 0 after overflowing the buffer")
	}

	quiet := openCapture(t, "lo", false)
	sendUDP(t, []byte("one"), 1)
	_ = quiet.Close()
	if got := quiet.Dropped(); got != 0 {
		t.Errorf("Dropped = %d on a capture that lost nothing", got)
	}
}

// TestStopLosesNoQueuedFrame checks a capture stopped with frames waiting in its socket
// gives them all. Needs root.
func TestStopLosesNoQueuedFrame(t *testing.T) {
	requireRoot(t)
	src := openCapture(t, "lo", true)
	payload := []byte("heracles-packetcap-queued")
	const probes = 500
	sendUDP(t, payload, probes)
	src.Stop()
	got := 0
	for {
		p, err := src.ReadPacket()
		if err != nil {
			break
		}
		if bytes.Contains(p.Data, payload) {
			got++
		}
	}
	if got != probes || src.Dropped() != 0 {
		t.Fatalf("read %d of %d frames, dropped %d", got, probes, src.Dropped())
	}
}

// TestOpenErrors reports a missing namespace path and a missing interface.
// Needs root.
func TestOpenErrors(t *testing.T) {
	requireRoot(t)
	if src, err := (Client{}).Open(context.Background(), "/proc/0/ns/net", "lo", false); err == nil {
		_ = src.Close()
		t.Fatal("Open succeeded on a missing namespace")
	}
	if src, err := (Client{}).Open(context.Background(), "/proc/self/ns/net", "nope0", false); err == nil {
		_ = src.Close()
		t.Fatal("Open succeeded on a missing interface")
	}
}

// TestCaptureInboundOnly checks the inbound filter on loopback, where every
// datagram crosses the interface twice: an inbound capture sees each probe
// once, a full one twice. Needs root.
func TestCaptureInboundOnly(t *testing.T) {
	requireRoot(t)
	all := openCapture(t, "lo", false)
	in := openCapture(t, "lo", true)

	payload := []byte("heracles-packetcap-inbound")
	const probes = 5
	// count reads src until it has seen want probes or the deadline passes
	count := func(src Source, want int, out chan<- int) {
		n := 0
		for n < want {
			p, err := src.ReadPacket()
			if err != nil {
				break
			}
			if bytes.Contains(p.Data, payload) {
				n++
			}
		}
		out <- n
	}
	allN, inN := make(chan int, 1), make(chan int, 1)
	go count(all, 2*probes, allN)
	go count(in, probes+1, inN)
	sendUDP(t, payload, probes)

	select {
	case got := <-allN:
		if got != 2*probes {
			t.Errorf("full capture saw %d probes, want %d (each out and in)", got, 2*probes)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("full capture did not see every probe")
	}
	// The full capture has seen every crossing, so the inbound one has too
	time.Sleep(100 * time.Millisecond)
	_ = in.Close()
	if got := <-inN; got != probes {
		t.Errorf("inbound capture saw %d probes, want %d", got, probes)
	}
}

// vethPair creates a veth pair whose first end carries VLAN 100 as a
// sub-interface, all up, and deletes it when the test ends.
func vethPair(t *testing.T) (vlan, peer string) {
	t.Helper()
	veth := &nl.Veth{LinkAttrs: nl.LinkAttrs{Name: "pcap0"}, PeerName: "pcap1"}
	if err := nl.LinkAdd(veth); err != nil {
		t.Fatalf("add veth: %v", err)
	}
	t.Cleanup(func() { _ = nl.LinkDel(veth) })
	parent, err := nl.LinkByName("pcap0")
	if err != nil {
		t.Fatal(err)
	}
	sub := &nl.Vlan{LinkAttrs: nl.LinkAttrs{Name: "pcap0.100", ParentIndex: parent.Attrs().Index}, VlanId: 100}
	if err := nl.LinkAdd(sub); err != nil {
		t.Fatalf("add vlan: %v", err)
	}
	for _, name := range []string{"pcap0", "pcap1", "pcap0.100"} {
		if err := nl.LinkSetUp(&nl.Device{LinkAttrs: nl.LinkAttrs{Name: name}}); err != nil {
			t.Fatalf("up %s: %v", name, err)
		}
	}
	return "pcap0.100", "pcap1"
}

// sendRaw writes one raw Ethernet frame carrying payload on iface.
func sendRaw(t *testing.T, iface string, payload []byte) {
	t.Helper()
	ifi, err := net.InterfaceByName(iface)
	if err != nil {
		t.Fatal(err)
	}
	fd, err := unix.Socket(unix.AF_PACKET, unix.SOCK_RAW, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = unix.Close(fd) }()
	frame := append([]byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0x02, 0, 0, 0, 0, 1, 0x88, 0xb5}, payload...)
	if err := unix.Sendto(fd, frame, 0, &unix.SockaddrLinklayer{Ifindex: ifi.Index, Halen: 6}); err != nil {
		t.Fatalf("send on %s: %v", iface, err)
	}
}

// TestCaptureKeepsVlanTag sends a frame through a VLAN sub-interface and
// finds its 802.1Q tag in the frame captured on the peer, re-inserted after
// the kernel stripped it. Needs root.
func TestCaptureKeepsVlanTag(t *testing.T) {
	requireRoot(t)
	vlan, peer := vethPair(t)
	src := openCapture(t, peer, false)
	payload := []byte("heracles-packetcap-vlan")
	sendRaw(t, vlan, payload)
	waitFor(t, src, 5*time.Second, func(p Packet) bool {
		return bytes.Contains(p.Data, payload) && len(p.Data) >= 16 &&
			p.Data[12] == 0x81 && p.Data[13] == 0x00 && p.Data[14]&0x0f == 0 && p.Data[15] == 100
	})
}

// TestCaptureSurvivesLinkDown takes the captured interface down and up and
// still sees a frame sent afterwards. Needs root.
func TestCaptureSurvivesLinkDown(t *testing.T) {
	requireRoot(t)
	_, peer := vethPair(t)
	src := openCapture(t, peer, false)
	link, err := nl.LinkByName(peer)
	if err != nil {
		t.Fatal(err)
	}
	if err := nl.LinkSetDown(link); err != nil {
		t.Fatal(err)
	}
	if err := nl.LinkSetUp(link); err != nil {
		t.Fatal(err)
	}
	payload := []byte("heracles-packetcap-after-down")
	time.Sleep(200 * time.Millisecond)
	sendRaw(t, "pcap0", payload)
	waitFor(t, src, 5*time.Second, func(p Packet) bool { return bytes.Contains(p.Data, payload) })
}
