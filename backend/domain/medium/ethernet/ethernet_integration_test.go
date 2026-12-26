//go:build integration

package ethernet

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"heracles/backend/adapters/netlink"
	"heracles/backend/adapters/packetcap"
	"heracles/backend/schema"

	nl "github.com/vishvananda/netlink"
	"github.com/vishvananda/netns"
	"golang.org/x/sys/unix"
)

// TestConditioningLifecycleIntegration wires an addressed, conditioned link
// through the real netlink client, changes it while it runs, and tears it
// down: the kernel holds the address, netem and tap after Attach, the new
// direction after Condition, and nothing after Teardown. Needs root.
func TestConditioningLifecycleIntegration(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("netlink integration test needs root")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	orig, err := netns.Get()
	if err != nil {
		t.Fatalf("get current netns: %v", err)
	}
	defer func() { _ = netns.Set(orig); _ = orig.Close() }()

	// Two fresh namespaces standing in for two nodes
	netnsByNode := map[string]string{}
	for _, n := range []string{"rtu", "scada"} {
		name := "heracles-eth-" + n
		_ = netns.DeleteNamed(name)
		ns, err := netns.NewNamed(name)
		if err != nil {
			t.Fatalf("create netns %s: %v", name, err)
		}
		_ = ns.Close()
		defer func() { _ = netns.DeleteNamed(name) }()
		netnsByNode[n] = filepath.Join("/run/netns", name)
	}
	if err := netns.Set(orig); err != nil {
		t.Fatalf("restore netns: %v", err)
	}

	// rtu's uplink delayed as authored, scada's direction clean
	link := schema.Link{
		A:    schema.Endpoint{Node: "rtu", Iface: "eth1"},
		B:    schema.Endpoint{Node: "scada", Iface: "eth1"},
		AToB: schema.Conditioning{Delay: 300 * time.Millisecond},
	}
	nodes := []schema.Node{
		{Name: "rtu", Interfaces: []schema.Interface{{Name: "eth1", Address: "10.99.0.1/24"}}},
		{Name: "scada", Interfaces: []schema.Interface{{Name: "eth1", Address: "10.99.0.2/24"}}},
	}
	m := NewManager(netlink.New(500), []schema.Link{link}, nodes, nil, func(context.Context, schema.Link, map[string]string) {})
	if err := faultErr(m.Attach(t.Context(), netnsByNode, discard)); err != nil {
		t.Fatalf("Attach: %v", err)
	}
	defer func() { _ = m.Teardown(context.WithoutCancel(t.Context())) }()
	assertAddress(t, netnsByNode["rtu"], "eth1", "10.99.0.1/24")
	assertNetem(t, netnsByNode["rtu"], "eth1", true)
	assertNetem(t, netnsByNode["scada"], "eth1", false)

	// From scada's side: its outbound lossy, its inbound (rtu's uplink) clean
	if _, err := m.Condition(t.Context(), link.B, &schema.Conditioning{LossPercent: 10}, &schema.Conditioning{}, at(netnsByNode)); err != nil {
		t.Fatalf("Condition: %v", err)
	}
	assertNetem(t, netnsByNode["rtu"], "eth1", false)
	assertNetem(t, netnsByNode["scada"], "eth1", true)

	// Teardown leaves neither the link nor a tap
	if err := m.Teardown(t.Context()); err != nil {
		t.Fatalf("Teardown: %v", err)
	}
	for node, path := range netnsByNode {
		if names := linkNames(t, path); len(names) != 1 {
			t.Errorf("%s after teardown has %v, want only lo", node, names)
		}
	}
}

// TestCaptureThroughChangesIntegration sends numbered datagrams over a captured cable
// while its conditioning goes through every kind of change, and finds each one in the
// sender's capture once, in order: those the netem drops too. Needs root.
func TestCaptureThroughChangesIntegration(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("netlink integration test needs root")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	orig, err := netns.Get()
	if err != nil {
		t.Fatalf("get current netns: %v", err)
	}
	defer func() { _ = netns.Set(orig); _ = orig.Close() }()

	netnsByNode := map[string]string{}
	var conn net.PacketConn
	for _, n := range []string{"rtu", "scada"} {
		name := "heracles-cap-" + n
		_ = netns.DeleteNamed(name)
		ns, err := netns.NewNamed(name)
		if err != nil {
			t.Fatalf("create netns %s: %v", name, err)
		}
		_ = ns.Close()
		defer func() { _ = netns.DeleteNamed(name) }()
		netnsByNode[n] = filepath.Join("/run/netns", name)
		if n == "rtu" {
			// A socket stays in the namespace it was made in
			if conn, err = (&net.ListenConfig{}).ListenPacket(t.Context(), "udp4", ":0"); err != nil {
				t.Fatalf("open the sender: %v", err)
			}
			defer func() { _ = conn.Close() }()
		}
	}
	if err := netns.Set(orig); err != nil {
		t.Fatalf("restore netns: %v", err)
	}

	link := schema.Link{A: schema.Endpoint{Node: "rtu", Iface: "eth1"}, B: schema.Endpoint{Node: "scada", Iface: "eth1"}}
	nodes := []schema.Node{
		{Name: "rtu", Interfaces: []schema.Interface{{Name: "eth1", Address: "10.98.0.1/24"}}},
		{Name: "scada", Interfaces: []schema.Interface{{Name: "eth1", Address: "10.98.0.2/24"}}},
	}
	m := NewManager(netlink.New(10000), []schema.Link{link}, nodes, nil, func(context.Context, schema.Link, map[string]string) {})
	if err := faultErr(m.Attach(t.Context(), netnsByNode, discard)); err != nil {
		t.Fatalf("Attach: %v", err)
	}
	defer func() { _ = m.Teardown(context.WithoutCancel(t.Context())) }()
	src, err := packetcap.Client{}.Open(t.Context(), netnsByNode["rtu"], "eth1", netlink.TapName("eth1"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = src.Close() }()

	// Broadcast, so no datagram waits for an ARP answer the netem may drop
	const sent = 20000
	dst := &net.UDPAddr{IP: net.IPv4(10, 98, 0, 255), Port: 9}
	raw, err := conn.(*net.UDPConn).SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	if err := raw.Control(func(fd uintptr) { _ = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_BROADCAST, 1) }); err != nil {
		t.Fatal(err)
	}
	sending := make(chan error, 1)
	go func() {
		payload := []byte("heracles0000")
		for i := range sent {
			binary.BigEndian.PutUint32(payload[8:], uint32(i))
			if _, err := conn.WriteTo(payload, dst); err != nil {
				sending <- err
				return
			}
			time.Sleep(20 * time.Microsecond)
		}
		sending <- nil
	}()

	// The changes go on until the last datagram is seen
	seen := make(chan error, 1)
	go func() {
		for want := uint32(0); want < sent; {
			p, err := src.ReadPacket()
			if err != nil {
				seen <- err
				return
			}
			at := bytes.Index(p.Data, []byte("heracles"))
			if at < 0 {
				continue
			}
			if got := binary.BigEndian.Uint32(p.Data[at+8:]); got != want {
				seen <- fmt.Errorf("captured datagram %d where %d was due", got, want)
				return
			}
			want++
		}
		seen <- nil
	}()
	values := []schema.Conditioning{
		{LossPercent: 100}, {}, {Delay: 50 * time.Millisecond}, {Delay: 5 * time.Millisecond, Jitter: time.Millisecond},
		{RateBitsPerSec: 1_000_000}, {CorruptPercent: 50}, {},
	}
	changes := 0
	for ; ; changes++ {
		select {
		case err := <-seen:
			if err != nil {
				t.Fatalf("after %d changes: %v", changes, err)
			}
			if err := <-sending; err != nil {
				t.Fatalf("send: %v", err)
			}
			if changes < len(values) {
				t.Fatalf("only %d changes were made while sending", changes)
			}
			t.Logf("%d datagrams captured through %d changes", sent, changes)
			return
		default:
		}
		if _, err := m.Condition(t.Context(), link.A, &values[changes%len(values)], nil, at(netnsByNode)); err != nil {
			t.Fatalf("Condition: %v", err)
		}
	}
}

// TestInterfaceOutlivesItsCableIntegration takes a real interface through its
// life: the cable's end, unplugged when the neighbour's namespace dies, the
// cable's end again, with its address throughout and carrier only while
// cabled. An interface no link plugs into is there all along. Needs root.
func TestInterfaceOutlivesItsCableIntegration(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("netlink integration test needs root")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	orig, err := netns.Get()
	if err != nil {
		t.Fatalf("get current netns: %v", err)
	}
	defer func() { _ = netns.Set(orig); _ = orig.Close() }()
	fresh := func(node string) string {
		name := "heracles-life-" + node
		_ = netns.DeleteNamed(name)
		ns, err := netns.NewNamed(name)
		if err != nil {
			t.Fatalf("create netns %s: %v", name, err)
		}
		_ = ns.Close()
		if err := netns.Set(orig); err != nil {
			t.Fatalf("restore netns: %v", err)
		}
		return filepath.Join("/run/netns", name)
	}
	ns := map[string]string{"rtu": fresh("rtu"), "scada": fresh("scada")}
	defer func() { _ = netns.DeleteNamed("heracles-life-rtu"); _ = netns.DeleteNamed("heracles-life-scada") }()

	nodes := []schema.Node{
		{Name: "rtu", Interfaces: []schema.Interface{{Name: "eth1", Address: "10.99.0.1/24"}, {Name: "eth2", Address: "10.98.0.1/24"}}},
		{Name: "scada", Interfaces: []schema.Interface{{Name: "eth1", Address: "10.99.0.2/24"}}},
	}
	link := schema.Link{A: schema.Endpoint{Node: "rtu", Iface: "eth1"}, B: schema.Endpoint{Node: "scada", Iface: "eth1"}}
	m := NewManager(netlink.New(500), []schema.Link{link}, nodes, nil, func(context.Context, schema.Link, map[string]string) {})
	check := func(step string, cabled bool) {
		t.Helper()
		assertAddress(t, ns["rtu"], "eth1", "10.99.0.1/24")
		assertAddress(t, ns["rtu"], "eth2", "10.98.0.1/24")
		if got := hasCarrier(t, ns["rtu"], "eth1"); got != cabled {
			t.Fatalf("%s: rtu eth1 carrier = %v, want %v", step, got, cabled)
		}
		if hasCarrier(t, ns["rtu"], "eth2") {
			t.Fatalf("%s: rtu eth2 has a carrier with no cable", step)
		}
	}

	if err := faultErr(m.Attach(t.Context(), ns, discard)); err != nil {
		t.Fatalf("Attach: %v", err)
	}
	defer func() { _ = m.Teardown(context.WithoutCancel(t.Context())) }()
	check("attach", true)

	// scada's container dies, taking its namespace and the veth pair with it
	if err := netns.DeleteNamed("heracles-life-scada"); err != nil {
		t.Fatal(err)
	}
	if err := faultErr(m.DetachNode(t.Context(), "scada", map[string]string{"rtu": ns["rtu"]})); err != nil {
		t.Fatalf("DetachNode: %v", err)
	}
	check("detach", false)

	ns["scada"] = fresh("scada")
	if err := faultErr(m.Attach(t.Context(), ns, discard)); err != nil {
		t.Fatalf("second Attach: %v", err)
	}
	check("reattach", true)
	assertAddress(t, ns["scada"], "eth1", "10.99.0.2/24")

	if err := m.Teardown(t.Context()); err != nil {
		t.Fatalf("Teardown: %v", err)
	}
	for node, path := range ns {
		if names := linkNames(t, path); len(names) != 1 {
			t.Errorf("%s after teardown has %v, want only lo", node, names)
		}
	}
}

// hasCarrier reports whether iface inside the namespace at nsPath sees a
// carrier.
func hasCarrier(t *testing.T, nsPath, iface string) bool {
	t.Helper()
	link, err := handleIn(t, nsPath).LinkByName(iface)
	if err != nil {
		t.Fatalf("%s in %s: %v", iface, nsPath, err)
	}
	return link.Attrs().RawFlags&unix.IFF_LOWER_UP != 0
}

// assertNetem checks whether iface inside the namespace at nsPath, which has its tap, is
// under a root netem that imposes something.
func assertNetem(t *testing.T, nsPath, iface string, want bool) {
	t.Helper()
	h := handleIn(t, nsPath)
	link, err := h.LinkByName(iface)
	if err != nil {
		t.Fatalf("%s in %s: %v", iface, nsPath, err)
	}
	if _, err := h.LinkByName(netlink.TapName(iface)); err != nil {
		t.Fatalf("tap of %s in %s: %v", iface, nsPath, err)
	}
	qdiscs, err := h.QdiscList(link)
	if err != nil {
		t.Fatalf("list qdiscs: %v", err)
	}
	imposes := slices.ContainsFunc(qdiscs, func(q nl.Qdisc) bool {
		n, ok := q.(*nl.Netem)
		return ok && (n.Latency > 0 || n.Loss > 0)
	})
	if imposes != want {
		t.Fatalf("%s in %s: conditioned %v, want %v", iface, nsPath, imposes, want)
	}
}

// assertAddress checks iface inside the namespace at nsPath carries cidr.
func assertAddress(t *testing.T, nsPath, iface, cidr string) {
	t.Helper()
	h := handleIn(t, nsPath)
	link, err := h.LinkByName(iface)
	if err != nil {
		t.Fatalf("%s in %s: %v", iface, nsPath, err)
	}
	addrs, err := h.AddrList(link, nl.FAMILY_V4)
	if err != nil {
		t.Fatalf("list addresses: %v", err)
	}
	for _, a := range addrs {
		if a.IPNet.String() == cidr {
			return
		}
	}
	t.Fatalf("%s in %s has %v, want %s", iface, nsPath, addrs, cidr)
}

// linkNames lists the interfaces inside the namespace at nsPath.
func linkNames(t *testing.T, nsPath string) []string {
	t.Helper()
	links, err := handleIn(t, nsPath).LinkList()
	if err != nil {
		t.Fatalf("list links: %v", err)
	}
	var names []string
	for _, l := range links {
		names = append(names, l.Attrs().Name)
	}
	return names
}

// handleIn opens a netlink handle inside the namespace at nsPath, closed
// when the test ends.
func handleIn(t *testing.T, nsPath string) *nl.Handle {
	t.Helper()
	ns, err := netns.GetFromPath(nsPath)
	if err != nil {
		t.Fatalf("open netns %s: %v", nsPath, err)
	}
	defer func() { _ = ns.Close() }()
	h, err := nl.NewHandleAt(ns)
	if err != nil {
		t.Fatalf("handle in %s: %v", nsPath, err)
	}
	t.Cleanup(h.Close)
	return h
}
