//go:build integration

package nftables

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"os"
	"runtime"
	"testing"
	"time"

	"github.com/vishvananda/netlink"
	"github.com/vishvananda/netns"

	"heracles/backend/schema"
)

// The egress test's topology: a scenario bridge holding two nodes, and an
// outside namespace reached by routing, as a node's management network and
// the internet are on a real host.
const (
	egressScenario = "heracles-it-egress"
	egressBridge   = "br-heraclesit"
	grantedVeth    = "veth-itg"
	otherVeth      = "veth-ito"
	outsideVeth    = "veth-itx"
	outsideAddr    = "198.51.100.2"
	outsidePort    = 9099
)

var (
	grantedIP = netip.MustParseAddr("203.0.113.11")
	otherIP   = netip.MustParseAddr("203.0.113.13")
)

// TestEgressGrantForwardsTrafficIntegration routes real packets through the
// applied rules: a granted node reaches the outside, a node without egress
// does not, and a node forging the granted node's address is dropped at the
// bridge. It needs root in a disposable network namespace: run it in a
// privileged container, never in the host's own namespace.
func TestEgressGrantForwardsTrafficIntegration(t *testing.T) {
	c := integrationClient(t)
	buildEgressTopology(t)
	nodes := []NodeEgress{
		{IP: grantedIP, Veth: grantedVeth, Mode: schema.EgressInternet},
		{IP: otherIP, Mode: schema.EgressNone},
	}
	network := ScenarioNetwork{Subnet: netip.MustParsePrefix("203.0.113.0/24"), Bridge: egressBridge}
	if err := c.ApplyScenarioRules(context.Background(), egressScenario, network, nodes); err != nil {
		t.Fatalf("ApplyScenarioRules: %v", err)
	}
	t.Cleanup(func() { _ = c.Teardown(context.Background(), egressScenario) })

	received := listenUDP(t)
	// The owner of the grant reaches the outside
	sendUDP(t, "it-granted", grantedIP, "granted")
	if got := receive(received); got != "granted" {
		t.Fatalf("granted node: outside received %q, want its datagram", got)
	}
	// A node without egress falls through to the subnet drop
	sendUDP(t, "it-other", otherIP, "ungranted")
	if got := receive(received); got != "" {
		t.Fatalf("node without egress reached the outside with %q", got)
	}
	if !c.bridgeFilter {
		t.Log("kernel has no nftables bridge family: the anti-spoof check is skipped")
		return
	}
	// Forging the granted address does not borrow the grant
	sendUDP(t, "it-other", grantedIP, "spoofed")
	if got := receive(received); got != "" {
		t.Fatalf("spoofed source reached the outside with %q", got)
	}
}

// buildEgressTopology creates the bridge, the two node namespaces and the
// outside namespace, and enables forwarding; everything is removed on cleanup.
func buildEgressTopology(t *testing.T) {
	t.Helper()
	if err := os.WriteFile("/proc/sys/net/ipv4/ip_forward", []byte("1"), 0o644); err != nil {
		t.Fatalf("enable forwarding: %v", err)
	}
	br := &netlink.Bridge{LinkAttrs: netlink.LinkAttrs{Name: egressBridge}}
	_ = netlink.LinkDel(br)
	if err := netlink.LinkAdd(br); err != nil {
		t.Fatalf("add bridge: %v", err)
	}
	t.Cleanup(func() { _ = netlink.LinkDel(br) })
	mustAddr(t, br, "203.0.113.1/24")
	mustUp(t, br)

	attachNode(t, "it-granted", grantedVeth, br, "203.0.113.11/24", "203.0.113.1")
	attachNode(t, "it-other", otherVeth, br, "203.0.113.13/24", "203.0.113.1")
	// The forger also holds the granted address, so it can send from it
	inNetns(t, "it-other", func() {
		link, err := netlink.LinkByName("eth0")
		if err != nil {
			t.Fatalf("find eth0: %v", err)
		}
		mustAddr(t, link, "203.0.113.11/32")
	})
	attachNode(t, "it-outside", outsideVeth, nil, outsideAddr+"/24", "198.51.100.1")
	host, err := netlink.LinkByName(outsideVeth)
	if err != nil {
		t.Fatalf("find %s: %v", outsideVeth, err)
	}
	mustAddr(t, host, "198.51.100.1/24")
}

// attachNode creates namespace name with an eth0 holding addr and a default
// route via gw, its veth peer hostVeth enslaved to br (left unbridged when br
// is nil).
func attachNode(t *testing.T, name, hostVeth string, br *netlink.Bridge, addr, gw string) {
	t.Helper()
	createNamedNetns(t, name)
	ns, err := netns.GetFromName(name)
	if err != nil {
		t.Fatalf("open netns %s: %v", name, err)
	}
	defer func() { _ = ns.Close() }()
	veth := &netlink.Veth{LinkAttrs: netlink.LinkAttrs{Name: hostVeth}, PeerName: "eth0", PeerNamespace: netlink.NsFd(int(ns))}
	if err := netlink.LinkAdd(veth); err != nil {
		t.Fatalf("add veth %s: %v", hostVeth, err)
	}
	t.Cleanup(func() { _ = netlink.LinkDel(veth) })
	if br != nil {
		if err := netlink.LinkSetMaster(veth, br); err != nil {
			t.Fatalf("enslave %s: %v", hostVeth, err)
		}
	}
	mustUp(t, veth)
	inNetns(t, name, func() {
		link, err := netlink.LinkByName("eth0")
		if err != nil {
			t.Fatalf("find eth0 in %s: %v", name, err)
		}
		mustAddr(t, link, addr)
		mustUp(t, link)
		if err := netlink.RouteAdd(&netlink.Route{Gw: net.ParseIP(gw)}); err != nil {
			t.Fatalf("default route in %s: %v", name, err)
		}
	})
}

// createNamedNetns creates a fresh named network namespace, deleted on
// cleanup, without leaving the calling thread inside it.
func createNamedNetns(t *testing.T, name string) {
	t.Helper()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	orig, err := netns.Get()
	if err != nil {
		t.Fatalf("get current netns: %v", err)
	}
	defer func() { _ = netns.Set(orig); _ = orig.Close() }()
	_ = netns.DeleteNamed(name) // leftovers from an interrupted run
	h, err := netns.NewNamed(name)
	if err != nil {
		t.Fatalf("create netns %s: %v", name, err)
	}
	_ = h.Close()
	t.Cleanup(func() { _ = netns.DeleteNamed(name) })
}

// inNetns runs fn on a thread switched into namespace name, then switches back.
func inNetns(t *testing.T, name string, fn func()) {
	t.Helper()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	orig, err := netns.Get()
	if err != nil {
		t.Fatalf("get current netns: %v", err)
	}
	defer func() { _ = netns.Set(orig); _ = orig.Close() }()
	target, err := netns.GetFromName(name)
	if err != nil {
		t.Fatalf("open netns %s: %v", name, err)
	}
	defer func() { _ = target.Close() }()
	if err := netns.Set(target); err != nil {
		t.Fatalf("enter netns %s: %v", name, err)
	}
	fn()
}

// listenUDP opens the outside listener and returns the datagrams it reads.
func listenUDP(t *testing.T) <-chan string {
	t.Helper()
	var conn *net.UDPConn
	inNetns(t, "it-outside", func() {
		var err error
		conn, err = net.ListenUDP("udp4", &net.UDPAddr{IP: net.ParseIP(outsideAddr), Port: outsidePort})
		if err != nil {
			t.Fatalf("listen in it-outside: %v", err)
		}
	})
	t.Cleanup(func() { _ = conn.Close() })
	out := make(chan string, 8)
	go func() {
		buf := make([]byte, 64)
		for {
			n, _, err := conn.ReadFromUDP(buf)
			if errors.Is(err, net.ErrClosed) {
				return
			}
			if err == nil {
				out <- string(buf[:n])
			}
		}
	}()
	return out
}

// sendUDP sends payload to the outside listener from namespace name, with
// source address src.
func sendUDP(t *testing.T, name string, src netip.Addr, payload string) {
	t.Helper()
	inNetns(t, name, func() {
		conn, err := net.DialUDP("udp4", &net.UDPAddr{IP: src.AsSlice()}, &net.UDPAddr{IP: net.ParseIP(outsideAddr), Port: outsidePort})
		if err != nil {
			t.Fatalf("dial from %s: %v", name, err)
		}
		defer func() { _ = conn.Close() }()
		if _, err := conn.Write([]byte(payload)); err != nil {
			t.Fatalf("send from %s: %v", name, err)
		}
	})
}

// receive returns the next datagram the outside read, or "" after a second.
func receive(in <-chan string) string {
	select {
	case got := <-in:
		return got
	case <-time.After(time.Second):
		return ""
	}
}

// mustAddr adds addr to link.
func mustAddr(t *testing.T, link netlink.Link, addr string) {
	t.Helper()
	a, err := netlink.ParseAddr(addr)
	if err != nil {
		t.Fatalf("parse %s: %v", addr, err)
	}
	if err := netlink.AddrAdd(link, a); err != nil {
		t.Fatalf("add %s to %s: %v", addr, link.Attrs().Name, err)
	}
}

// mustUp brings link up.
func mustUp(t *testing.T, link netlink.Link) {
	t.Helper()
	if err := netlink.LinkSetUp(link); err != nil {
		t.Fatalf("set %s up: %v", link.Attrs().Name, err)
	}
}
