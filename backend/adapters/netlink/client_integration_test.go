//go:build integration

package netlink

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	nl "github.com/vishvananda/netlink"
	"github.com/vishvananda/netns"
	"golang.org/x/sys/unix"
)

// TestCreateRemoveIntegration wires a real veth link between two named network
// namespaces, checks endpoint A exists and is up, then removes the link and
// checks it is gone. It needs root and is excluded from the standard gate by
// the integration build tag. Teardown (namespaces and link) is guaranteed via
// defer even on failure.
func TestCreateRemoveIntegration(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("netlink integration test needs root")
	}

	// Namespace switches must not leak to other goroutines.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	orig, err := netns.Get()
	if err != nil {
		t.Fatalf("get current netns: %v", err)
	}
	defer func() { _ = netns.Set(orig); _ = orig.Close() }()

	const nameA, nameB = "heracles-it-a", "heracles-it-b"
	// Clean any leftovers from an interrupted run.
	_ = netns.DeleteNamed(nameA)
	_ = netns.DeleteNamed(nameB)

	hA, err := netns.NewNamed(nameA)
	if err != nil {
		t.Fatalf("create netns %s: %v", nameA, err)
	}
	defer func() { _ = netns.DeleteNamed(nameA) }()
	_ = hA.Close()

	hB, err := netns.NewNamed(nameB)
	if err != nil {
		t.Fatalf("create netns %s: %v", nameB, err)
	}
	defer func() { _ = netns.DeleteNamed(nameB) }()
	_ = hB.Close()

	// NewNamed switched this thread into nsB; return to the host namespace so the
	// veth is created there before its ends are moved.
	if err := netns.Set(orig); err != nil {
		t.Fatalf("restore netns: %v", err)
	}

	spec := LinkSpec{
		A: Endpoint{AddressSpec: AddressSpec{IfaceRef: IfaceRef{Netns: filepath.Join("/run/netns", nameA), Iface: "vetha"}, Address: "10.123.0.1/24", Gateway: "10.123.0.254"}},
		B: Endpoint{AddressSpec: AddressSpec{IfaceRef: IfaceRef{Netns: filepath.Join("/run/netns", nameB), Iface: "vethb"}, Address: "10.123.0.2/24"}},
	}

	c := New(1000)
	if err := c.Create(context.Background(), spec); err != nil {
		t.Fatalf("Create() = %v", err)
	}
	defer func() { _ = c.Remove(context.Background(), spec) }()

	nsA, err := netns.GetFromName(nameA)
	if err != nil {
		t.Fatalf("get nsA: %v", err)
	}
	defer func() { _ = nsA.Close() }()
	h, err := nl.NewHandleAt(nsA)
	if err != nil {
		t.Fatalf("handle at nsA: %v", err)
	}
	defer h.Close()

	link, err := h.LinkByName("vetha")
	if err != nil {
		t.Fatalf("vetha not found in nsA: %v", err)
	}
	if link.Attrs().Flags&net.FlagUp == 0 {
		t.Error("vetha is not up")
	}

	addrs, err := h.AddrList(link, nl.FAMILY_V4)
	if err != nil {
		t.Fatalf("list addresses on vetha: %v", err)
	}
	foundAddr := false
	for _, a := range addrs {
		if a.IP.String() == "10.123.0.1" {
			foundAddr = true
		}
	}
	if !foundAddr {
		t.Errorf("address 10.123.0.1 not assigned to vetha, got %v", addrs)
	}

	routes, err := h.RouteList(link, nl.FAMILY_V4)
	if err != nil {
		t.Fatalf("list routes on vetha: %v", err)
	}
	foundGw := false
	for _, r := range routes {
		// A default route's Dst is reported as a Go nil by some netlink/kernel
		// combinations and as an explicit 0.0.0.0/0 network by others (observed
		// live: RouteReplace(&nl.Route{Gw: ...}) with no Dst set installs the
		// route correctly either way, but RouteList reads it back as the
		// latter on this host) -- both mean "no destination prefix", so both
		// must count as the default route this test looks for.
		ones, bits := 0, 0
		if r.Dst != nil {
			ones, bits = r.Dst.Mask.Size()
		}
		isDefault := r.Dst == nil || (r.Dst.IP.Equal(net.IPv4zero) && ones == 0 && bits > 0)
		if isDefault && r.Gw != nil && r.Gw.Equal(net.ParseIP("10.123.0.254")) {
			foundGw = true
		}
	}
	if !foundGw {
		t.Errorf("default route via 10.123.0.254 not installed on vetha, got %v", routes)
	}

	// The pair was born in a fresh namespace, so A keeps a low ifindex, and
	// B's transmit queue is the kernel default, not 0
	if idx := link.Attrs().Index; idx > 16 {
		t.Errorf("vetha ifindex = %d, want a low one", idx)
	}
	if vethb, err := handleIn(t, spec.B.Netns).LinkByName("vethb"); err != nil || vethb.Attrs().TxQLen == 0 {
		t.Errorf("vethb = %v (%v), want a non-zero transmit queue", vethb, err)
	}

	// Counters move with traffic
	before, err := c.Statistics(context.Background(), IfaceRef{Netns: spec.A.Netns, Iface: spec.A.Iface})
	if err != nil {
		t.Fatalf("Statistics() = %v", err)
	}
	sendUDP(t, orig, spec.A.Netns, "10.123.0.2:9", 10)
	after, err := c.Statistics(context.Background(), IfaceRef{Netns: spec.A.Netns, Iface: spec.A.Iface})
	if err != nil {
		t.Fatalf("Statistics() = %v", err)
	}
	if after.TxPackets < before.TxPackets+10 {
		t.Errorf("TxPackets %d -> %d, want at least 10 more", before.TxPackets, after.TxPackets)
	}
	if _, err := c.Statistics(context.Background(), IfaceRef{Netns: spec.A.Netns, Iface: "does-not-exist"}); err == nil {
		t.Error("Statistics() on a missing interface should fail")
	}

	if err := c.Remove(context.Background(), spec); err != nil {
		t.Fatalf("Remove() = %v", err)
	}
	if _, err := h.LinkByName("vetha"); err == nil {
		t.Error("vetha still present after Remove")
	}
	// A link already gone counts as removed
	if err := c.Remove(context.Background(), spec); err != nil {
		t.Errorf("second Remove() = %v, want nil", err)
	}
}

// TestCreateLeavesNoOrphanOnANameCollision checks a link whose name is taken
// in a node's namespace is refused and leaves nothing behind.
func TestCreateLeavesNoOrphanOnANameCollision(t *testing.T) {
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

	const nameA, nameB = "heracles-it-orphan-a", "heracles-it-orphan-b"
	_ = netns.DeleteNamed(nameA)
	_ = netns.DeleteNamed(nameB)

	hA, err := netns.NewNamed(nameA)
	if err != nil {
		t.Fatalf("create netns %s: %v", nameA, err)
	}
	defer func() { _ = netns.DeleteNamed(nameA) }()
	_ = hA.Close()

	hB, err := netns.NewNamed(nameB)
	if err != nil {
		t.Fatalf("create netns %s: %v", nameB, err)
	}
	defer func() { _ = netns.DeleteNamed(nameB) }()
	_ = hB.Close()

	if err := netns.Set(orig); err != nil {
		t.Fatalf("restore netns: %v", err)
	}

	nsA, err := netns.GetFromName(nameA)
	if err != nil {
		t.Fatalf("get nsA: %v", err)
	}
	defer func() { _ = nsA.Close() }()
	nh, err := nl.NewHandleAt(nsA)
	if err != nil {
		t.Fatalf("handle at nsA: %v", err)
	}
	defer nh.Close()

	// Occupy the name Create will give endpoint A's interface
	conflict := &nl.Dummy{LinkAttrs: nl.LinkAttrs{Name: "vetha"}}
	if err := nh.LinkAdd(conflict); err != nil {
		t.Fatalf("pre-create conflicting link: %v", err)
	}

	spec := LinkSpec{
		A: Endpoint{AddressSpec: AddressSpec{IfaceRef: IfaceRef{Netns: filepath.Join("/run/netns", nameA), Iface: "vetha"}}},
		B: Endpoint{AddressSpec: AddressSpec{IfaceRef: IfaceRef{Netns: filepath.Join("/run/netns", nameB), Iface: "vethb"}}},
	}

	c := New(1000)
	if err := c.Create(context.Background(), spec); err == nil {
		t.Fatal("Create() with a name collision in nsA = nil error, want an error")
	}

	links, err := nh.LinkList()
	if err != nil {
		t.Fatalf("list links in nsA: %v", err)
	}
	var nonLoopback []nl.Link
	for _, l := range links {
		if l.Attrs().Name != "lo" {
			nonLoopback = append(nonLoopback, l)
		}
	}
	if len(nonLoopback) != 1 || nonLoopback[0].Attrs().Name != "vetha" {
		t.Fatalf("non-loopback links in nsA after failed Create = %v, want only the pre-existing vetha", nonLoopback)
	}
	if _, ok := nonLoopback[0].(*nl.Dummy); !ok {
		t.Errorf("vetha in nsA is %T after failed Create, want it to still be the pre-existing dummy (no orphaned veth end)", nonLoopback[0])
	}
}

// TestHardwareAttachmentIntegration exercises the five hardware-attachment
// methods against a real kernel, using a dummy link as the stand-in for a real
// host port -- the kernel treats it identically for macvlan, netns moves, and
// bridging, so the whole path is covered without any actual hardware.
//
// It walks the sequence a hardware node's attachment performs and then
// reverses it: create a macvlan of the "port" inside a namespace, bridge it to
// a second interface there, remove the bridge, and remove the macvlan. It then
// repeats the passthrough half -- move the whole port in and hand it back --
// asserting the port returns under its original name, which is the property
// Manager.Teardown depends on and that no unit test can reach.
//
// Needs root; the build tag keeps it out of the standard gate. Teardown of the
// namespace and the dummy link is guaranteed via defer even on failure.
func TestHardwareAttachmentIntegration(t *testing.T) {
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

	const nsName, port = "heracles-it-hw", "heracles-hwport"
	_ = netns.DeleteNamed(nsName)
	h, err := netns.NewNamed(nsName)
	if err != nil {
		t.Fatalf("create netns %s: %v", nsName, err)
	}
	defer func() { _ = netns.DeleteNamed(nsName) }()
	h.Close()
	if err := netns.Set(orig); err != nil {
		t.Fatalf("restore netns: %v", err)
	}

	// A dummy link stands in for the real host port; the kernel treats it the
	// same for every operation under test.
	la := nl.NewLinkAttrs()
	la.Name = port
	if err := nl.LinkAdd(&nl.Dummy{LinkAttrs: la}); err != nil {
		t.Fatalf("create dummy port %s: %v", port, err)
	}
	defer func() {
		if l, lerr := nl.LinkByName(port); lerr == nil {
			_ = nl.LinkDel(l)
		}
	}()

	// A second dummy inside the namespace stands in for the veth end the
	// ethernet medium would have created there, so the bridge has a real
	// member to enslave besides the claimed port.
	nsPath := filepath.Join("/var/run/netns", nsName)
	const peer = "eth0"
	if err := addDummyIn(nsPath, peer); err != nil {
		t.Fatalf("create peer interface in namespace: %v", err)
	}

	c := New(1000)

	// Claim the port as a macvlan and bridge it to the peer.
	if err := c.Macvlan(context.Background(), MacvlanSpec{Parent: port, Netns: nsPath, Iface: "hw0"}); err != nil {
		t.Fatalf("Macvlan: %v", err)
	}
	if !existsIn(t, nsPath, "hw0") {
		t.Fatal("macvlan is not present inside the namespace")
	}
	if err := c.Bridge(context.Background(), BridgeSpec{Netns: nsPath, Name: "hwbr0", Members: []string{"hw0", peer}}); err != nil {
		t.Fatalf("Bridge: %v", err)
	}
	if master := masterOf(t, nsPath, "hw0"); master == 0 {
		t.Fatal("the claimed port was not enslaved to the bridge")
	}
	// Every member is promiscuous: a USB NIC may otherwise filter out frames
	// addressed to the bridge's other members
	for _, member := range []string{"hw0", peer} {
		if !promiscIn(t, nsPath, member) {
			t.Fatalf("bridge member %s is not promiscuous", member)
		}
	}

	// Release it in the order Teardown uses: bridge first, then the port.
	if err := c.RemoveInNetns(context.Background(), IfaceRef{Netns: nsPath, Iface: "hwbr0"}); err != nil {
		t.Fatalf("RemoveInNetns(bridge): %v", err)
	}
	// Removing a bridge releases its slaves rather than destroying them, the
	// property the session's teardown order relies on.
	if !existsIn(t, nsPath, peer) {
		t.Fatal("removing the bridge destroyed a slave instead of releasing it")
	}
	if err := c.RemoveInNetns(context.Background(), IfaceRef{Netns: nsPath, Iface: "hw0"}); err != nil {
		t.Fatalf("RemoveInNetns(macvlan): %v", err)
	}

	// Now the passthrough half: move the whole port in and hand it back.
	// A bridge whose member is missing is not left behind
	if err := c.Bridge(context.Background(), BridgeSpec{Netns: nsPath, Name: "hwbr1", Members: []string{peer, "missing0"}}); err == nil {
		t.Fatal("Bridge with a missing member succeeded")
	}
	if existsIn(t, nsPath, "hwbr1") || masterOf(t, nsPath, peer) != 0 {
		t.Fatal("a failed Bridge left the bridge or an enslaved member behind")
	}

	// AssignAddress addresses an interface already in place
	addr := AddressSpec{IfaceRef: IfaceRef{Netns: nsPath, Iface: peer}, Address: "192.0.2.10/24", Gateway: "192.0.2.1"}
	if err := c.AssignAddress(context.Background(), addr); err != nil {
		t.Fatalf("AssignAddress: %v", err)
	}
	if err := c.AssignAddress(context.Background(), AddressSpec{IfaceRef: addr.IfaceRef, Address: "192.0.2.11/24", Gateway: "router"}); err == nil {
		t.Fatal("AssignAddress accepted a malformed gateway")
	}

	// RenameIn to the name the interface already carries is a no-op, not a
	// "file exists" from colliding with itself
	if err := c.RenameIn(context.Background(), IfaceRef{Netns: nsPath, Iface: peer}, peer, time.Second, 10*time.Millisecond); err != nil {
		t.Fatalf("RenameIn to its own name: %v", err)
	}
	if !existsIn(t, nsPath, peer) {
		t.Fatal("RenameIn to its own name lost the interface")
	}

	// RenameIn renames an interface once it is there
	if err := c.RenameIn(context.Background(), IfaceRef{Netns: nsPath, Iface: peer}, "eth9", time.Second, 10*time.Millisecond); err != nil {
		t.Fatalf("RenameIn: %v", err)
	}
	if !existsIn(t, nsPath, "eth9") {
		t.Fatal("RenameIn did not rename the interface")
	}

	move := MoveSpec{HostName: port, Netns: nsPath, Iface: "hw0"}
	if err := c.MoveToNetns(context.Background(), move); err != nil {
		t.Fatalf("MoveToNetns: %v", err)
	}
	if _, err := nl.LinkByName(port); err == nil {
		t.Fatal("the port is still on the host after being moved away")
	}
	// Bridge it as a passthrough attachment does, then release in Teardown's order
	if err := c.Bridge(context.Background(), BridgeSpec{Netns: nsPath, Name: "hwbr0", Members: []string{"hw0"}}); err != nil {
		t.Fatalf("Bridge(passthrough): %v", err)
	}
	if err := c.RemoveInNetns(context.Background(), IfaceRef{Netns: nsPath, Iface: "hwbr0"}); err != nil {
		t.Fatalf("RemoveInNetns(bridge): %v", err)
	}
	if err := c.MoveToHost(context.Background(), move); err != nil {
		t.Fatalf("MoveToHost: %v", err)
	}
	back, err := nl.LinkByName(port)
	if err != nil {
		t.Fatalf("the port did not come back to the host under its original name: %v", err)
	}
	if back.Attrs().Promisc != 0 {
		t.Fatal("the port came back to the host still promiscuous")
	}
}

// TestAssignAddressGatewayOnDownLinkIntegration reproduces a radio just moved
// into its namespace and renamed (which leaves it down): AssignAddress with a
// gateway must bring it up and install the default route, where the kernel
// would otherwise refuse the route with ENETUNREACH. A second interface
// addressed with no gateway stays down, as a monitor radio must for iw to
// retype it.
func TestAssignAddressGatewayOnDownLinkIntegration(t *testing.T) {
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

	const nsName = "heracles-it-gwdown"
	_ = netns.DeleteNamed(nsName)
	h, err := netns.NewNamed(nsName)
	if err != nil {
		t.Fatalf("create netns %s: %v", nsName, err)
	}
	defer func() { _ = netns.DeleteNamed(nsName) }()
	h.Close()
	if err := netns.Set(orig); err != nil {
		t.Fatalf("restore netns: %v", err)
	}
	nsPath := filepath.Join("/var/run/netns", nsName)
	for _, name := range []string{"wlan0", "mon0"} {
		if err := addDummyIn(nsPath, name); err != nil {
			t.Fatalf("create %s in namespace: %v", name, err)
		}
	}

	c := New(1000)
	spec := AddressSpec{IfaceRef: IfaceRef{Netns: nsPath, Iface: "wlan0"}, Address: "10.30.2.11/24", Gateway: "10.30.2.1"}
	if err := c.AssignAddress(context.Background(), spec); err != nil {
		t.Fatalf("AssignAddress on a down link with a gateway: %v", err)
	}
	if err := c.AssignAddress(context.Background(), AddressSpec{IfaceRef: IfaceRef{Netns: nsPath, Iface: "mon0"}, Address: "10.40.0.5/24"}); err != nil {
		t.Fatalf("AssignAddress without a gateway: %v", err)
	}

	ns, err := netns.GetFromPath(nsPath)
	if err != nil {
		t.Fatalf("open netns: %v", err)
	}
	defer func() { _ = ns.Close() }()
	nh, err := nl.NewHandleAt(ns)
	if err != nil {
		t.Fatalf("handle: %v", err)
	}
	defer nh.Close()
	wlan, err := nh.LinkByName("wlan0")
	if err != nil {
		t.Fatalf("find wlan0: %v", err)
	}
	if wlan.Attrs().Flags&net.FlagUp == 0 {
		t.Fatal("wlan0 is still down after a gateway was assigned")
	}
	routes, err := nh.RouteList(wlan, nl.FAMILY_V4)
	if err != nil {
		t.Fatalf("list routes: %v", err)
	}
	found := false
	for _, r := range routes {
		isDefault := r.Dst == nil
		if r.Dst != nil {
			ones, _ := r.Dst.Mask.Size()
			isDefault = ones == 0
		}
		if isDefault && r.Gw.Equal(net.ParseIP("10.30.2.1")) {
			found = true
		}
	}
	if !found {
		t.Fatalf("routes = %v, want a default route via 10.30.2.1", routes)
	}
	mon, err := nh.LinkByName("mon0")
	if err != nil {
		t.Fatalf("find mon0: %v", err)
	}
	if mon.Attrs().Flags&net.FlagUp != 0 {
		t.Fatal("mon0 was brought up although it has no gateway")
	}
}

// TestAssignAddressScopedRoutesKeepDefaultIntegration reproduces a node with
// a scenario gateway and internet egress: eth0 (the management network) holds
// the default route, and eth1's gateway, given scoped Routes, must add only
// those destinations and leave the default route on eth0.
func TestAssignAddressScopedRoutesKeepDefaultIntegration(t *testing.T) {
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

	const nsName = "heracles-it-gwscope"
	_ = netns.DeleteNamed(nsName)
	h, err := netns.NewNamed(nsName)
	if err != nil {
		t.Fatalf("create netns %s: %v", nsName, err)
	}
	defer func() { _ = netns.DeleteNamed(nsName) }()
	h.Close()
	if err := netns.Set(orig); err != nil {
		t.Fatalf("restore netns: %v", err)
	}
	nsPath := filepath.Join("/var/run/netns", nsName)
	for _, name := range []string{"eth0", "eth1"} {
		if err := addDummyIn(nsPath, name); err != nil {
			t.Fatalf("create %s in namespace: %v", name, err)
		}
	}

	c := New(1000)
	mgmt := AddressSpec{IfaceRef: IfaceRef{Netns: nsPath, Iface: "eth0"}, Address: "172.19.0.5/16", Gateway: "172.19.0.1"}
	if err := c.AssignAddress(context.Background(), mgmt); err != nil {
		t.Fatalf("AssignAddress management default route: %v", err)
	}
	scenario := AddressSpec{IfaceRef: IfaceRef{Netns: nsPath, Iface: "eth1"}, Address: "10.10.22.30/24", Gateway: "10.10.22.1", Routes: []string{"10.10.10.0/24"}}
	if err := c.AssignAddress(context.Background(), scenario); err != nil {
		t.Fatalf("AssignAddress scoped gateway: %v", err)
	}

	ns, err := netns.GetFromPath(nsPath)
	if err != nil {
		t.Fatalf("open netns: %v", err)
	}
	defer func() { _ = ns.Close() }()
	nh, err := nl.NewHandleAt(ns)
	if err != nil {
		t.Fatalf("handle: %v", err)
	}
	defer nh.Close()
	for dst, want := range map[string]string{"1.1.1.1": "172.19.0.1", "10.10.10.7": "10.10.22.1"} {
		got, err := nh.RouteGet(net.ParseIP(dst))
		if err != nil {
			t.Fatalf("route to %s: %v", dst, err)
		}
		if len(got) == 0 || !got[0].Gw.Equal(net.ParseIP(want)) {
			t.Fatalf("route to %s = %+v, want via %s", dst, got, want)
		}
	}
}

// promiscIn reports whether an interface inside the namespace is promiscuous.
func promiscIn(t *testing.T, nsPath, name string) bool {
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
	defer h.Close()
	l, err := h.LinkByName(name)
	if err != nil {
		t.Fatalf("find %s in %s: %v", name, nsPath, err)
	}
	return l.Attrs().Promisc != 0
}

// addDummyIn creates a dummy interface inside the namespace at nsPath.
func addDummyIn(nsPath, name string) error {
	ns, err := netns.GetFromPath(nsPath)
	if err != nil {
		return err
	}
	defer func() { _ = ns.Close() }()
	h, err := nl.NewHandleAt(ns)
	if err != nil {
		return err
	}
	defer h.Close()
	la := nl.NewLinkAttrs()
	la.Name = name
	return h.LinkAdd(&nl.Dummy{LinkAttrs: la})
}

// existsIn reports whether an interface is present inside the namespace.
func existsIn(t *testing.T, nsPath, name string) bool {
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
	defer h.Close()
	_, err = h.LinkByName(name)
	return err == nil
}

// masterOf returns an interface's bridge master index inside the namespace, 0
// when it has none.
func masterOf(t *testing.T, nsPath, name string) int {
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
	defer h.Close()
	l, err := h.LinkByName(name)
	if err != nil {
		t.Fatalf("find %s in %s: %v", name, nsPath, err)
	}
	return l.Attrs().MasterIndex
}

// TestIsolateBridgePortsIntegration builds two host bridges, each with a
// gateway address and one dummy port, and checks IsolateBridgePorts flags
// only the ports of the bridge owning the given subnet, and fails for a
// subnet no bridge holds. Teardown is deferred, so a failure leaves no
// interface behind on the host.
func TestIsolateBridgePortsIntegration(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("netlink integration test needs root")
	}
	type bridge struct{ name, port, addr string }
	bridges := []bridge{
		{"hxit-iso-br", "hxit-iso-p", "198.51.100.1/24"},
		{"hxit-oth-br", "hxit-oth-p", "198.51.101.1/24"},
	}
	for _, b := range bridges {
		defer func() {
			if l, err := nl.LinkByName(b.port); err == nil {
				_ = nl.LinkDel(l)
			}
			if l, err := nl.LinkByName(b.name); err == nil {
				_ = nl.LinkDel(l)
			}
		}()
		br := &nl.Bridge{LinkAttrs: nl.LinkAttrs{Name: b.name}}
		if err := nl.LinkAdd(br); err != nil {
			t.Fatalf("add bridge %s: %v", b.name, err)
		}
		addr, err := nl.ParseAddr(b.addr)
		if err != nil {
			t.Fatalf("parse %s: %v", b.addr, err)
		}
		if err := nl.AddrAdd(br, addr); err != nil {
			t.Fatalf("address %s: %v", b.name, err)
		}
		port := &nl.Dummy{LinkAttrs: nl.LinkAttrs{Name: b.port}}
		if err := nl.LinkAdd(port); err != nil {
			t.Fatalf("add port %s: %v", b.port, err)
		}
		if err := nl.LinkSetMaster(port, br); err != nil {
			t.Fatalf("enslave %s: %v", b.port, err)
		}
	}

	c := New(1000)
	if err := c.IsolateBridgePorts(context.Background(), "198.51.100.0/24"); err != nil {
		t.Fatalf("IsolateBridgePorts: %v", err)
	}
	for port, want := range map[string]bool{"hxit-iso-p": true, "hxit-oth-p": false} {
		l, err := nl.LinkByName(port)
		if err != nil {
			t.Fatalf("find %s: %v", port, err)
		}
		pi, err := nl.LinkGetProtinfo(l)
		if err != nil {
			t.Fatalf("protinfo %s: %v", port, err)
		}
		if pi.Isolated != want {
			t.Errorf("%s isolated = %v, want %v", port, pi.Isolated, want)
		}
	}
	if err := c.IsolateBridgePorts(context.Background(), "198.51.102.0/24"); err == nil {
		t.Error("IsolateBridgePorts on a subnet no bridge holds: expected an error")
	}
}

// TestConditioningIntegration conditions one direction of a real link and
// checks the kernel state (tap, filter, netem) and the traffic: the tap sees
// every frame A transmits, B receives about half of them under 50% loss.
// Applying the same conditioning again reuses what is there, and Remove
// leaves no tap behind. Teardown is deferred, so a failure leaves nothing
// on the host.
func TestConditioningIntegration(t *testing.T) {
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

	// Two fresh namespaces, one per endpoint
	const nameA, nameB = "heracles-it-ca", "heracles-it-cb"
	for _, n := range []string{nameA, nameB} {
		_ = netns.DeleteNamed(n)
		ns, err := netns.NewNamed(n)
		if err != nil {
			t.Fatalf("create netns %s: %v", n, err)
		}
		_ = ns.Close()
		defer func(n string) { _ = netns.DeleteNamed(n) }(n)
	}
	if err := netns.Set(orig); err != nil {
		t.Fatalf("restore netns: %v", err)
	}

	// A's egress is conditioned, B's is clean
	egress := Conditioning{Delay: 20 * time.Millisecond, LossPercent: 50}
	spec := LinkSpec{
		A: Endpoint{AddressSpec: AddressSpec{IfaceRef: IfaceRef{Netns: filepath.Join("/run/netns", nameA), Iface: "vetha"}, Address: "10.124.0.1/24"}, Egress: egress},
		B: Endpoint{AddressSpec: AddressSpec{IfaceRef: IfaceRef{Netns: filepath.Join("/run/netns", nameB), Iface: "vethb"}, Address: "10.124.0.2/24"}},
	}
	c := New(10000)
	if err := c.Create(context.Background(), spec); err != nil {
		t.Fatalf("Create() = %v", err)
	}
	defer func() { _ = c.Remove(context.Background(), spec) }()

	hA := handleIn(t, spec.A.Netns)
	hB := handleIn(t, spec.B.Netns)
	vetha, err := hA.LinkByName("vetha")
	if err != nil {
		t.Fatalf("vetha: %v", err)
	}

	// Kernel state on A: tap, filter and netem; nothing on B
	assertConditioned(t, hA, vetha, egress, c.netemLimit)
	if _, err := hB.LinkByName(TapName("vethb")); err == nil {
		t.Error("the unconditioned endpoint got a tap")
	}

	// Applying it again reuses the tap and the clsact qdisc
	if err := c.condition(context.Background(), hA, vetha, egress); err != nil {
		t.Fatalf("condition() again = %v", err)
	}
	assertConditioned(t, hA, vetha, egress, c.netemLimit)

	// Pin the neighbours, so ARP is not itself lost to the conditioning
	pinNeighbour(t, hA, vetha, "10.124.0.2", hB, "vethb")
	vethb, err := hB.LinkByName("vethb")
	if err != nil {
		t.Fatalf("vethb: %v", err)
	}
	pinNeighbour(t, hB, vethb, "10.124.0.1", hA, "vetha")

	// Send datagrams from A and compare what the tap saw with what B got
	const sent = 2000
	tapBefore := txPackets(t, hA, TapName("vetha"))
	rxBefore := rxPackets(t, hB, "vethb")
	sendUDP(t, orig, spec.A.Netns, "10.124.0.2:9", sent)
	time.Sleep(10 * egress.Delay)
	tapSaw := txPackets(t, hA, TapName("vetha")) - tapBefore
	bGot := rxPackets(t, hB, "vethb") - rxBefore
	t.Logf("sent %d, tap saw %d, B received %d", sent, tapSaw, bGot)
	if tapSaw < sent {
		t.Errorf("tap saw %d frames, want at least the %d sent", tapSaw, sent)
	}
	// 50% loss over 2000 frames: about 1000, far inside 40-60%
	if bGot < sent*40/100 || bGot > sent*60/100 {
		t.Errorf("B received %d of %d frames, want about half", bGot, sent)
	}

	// Lifting A's conditioning removes its netem, filter and tap
	if err := c.SetConditioning(context.Background(), IfaceRef{Netns: spec.A.Netns, Iface: "vetha"}, Conditioning{}); err != nil {
		t.Fatalf("SetConditioning(zero) = %v", err)
	}
	assertClean(t, hA, vetha)

	// Conditioning B while running gives it what creation would have
	later := Conditioning{RateBitsPerSec: 1_000_000}
	if err := c.SetConditioning(context.Background(), IfaceRef{Netns: spec.B.Netns, Iface: "vethb"}, later); err != nil {
		t.Fatalf("SetConditioning(B) = %v", err)
	}
	assertConditioned(t, hB, vethb, later, c.netemLimit)

	// Invalid values are refused before touching the kernel
	if err := c.SetConditioning(context.Background(), IfaceRef{Netns: spec.B.Netns, Iface: "vethb"}, Conditioning{LossPercent: 101}); err == nil {
		t.Error("SetConditioning accepted a 101% loss")
	}

	// Remove takes every tap with the link, whenever it was made
	if err := c.Remove(context.Background(), spec); err != nil {
		t.Fatalf("Remove() = %v", err)
	}
	if existsIn(t, spec.B.Netns, TapName("vethb")) {
		t.Error("B's tap survived Remove")
	}
}

// assertClean checks link carries no conditioning: no tap, no egress
// filter, no root netem.
func assertClean(t *testing.T, h *nl.Handle, link nl.Link) {
	t.Helper()
	if _, err := h.LinkByName(TapName(link.Attrs().Name)); err == nil {
		t.Error("tap still present")
	}
	if filters, err := h.FilterList(link, nl.HANDLE_MIN_EGRESS); err != nil || len(filters) != 0 {
		t.Errorf("egress filters = %v (%v), want none", filters, err)
	}
	qdiscs, err := h.QdiscList(link)
	if err != nil {
		t.Fatalf("list qdiscs: %v", err)
	}
	for _, q := range qdiscs {
		if _, ok := q.(*nl.Netem); ok {
			t.Errorf("netem still present: %+v", q)
		}
	}
}

// assertConditioned checks link carries c: a silent tap that is up, the
// copy-to-tap filter last on egress, and a root netem with c's values and limit.
func assertConditioned(t *testing.T, h *nl.Handle, link nl.Link, c Conditioning, limit uint32) {
	t.Helper()

	// The tap: present, up, and without IPv6 addresses to talk from
	tap, err := h.LinkByName(TapName(link.Attrs().Name))
	if err != nil {
		t.Fatalf("tap: %v", err)
	}
	if tap.Attrs().Flags&net.FlagUp == 0 {
		t.Error("tap is not up")
	}
	if v6, err := h.AddrList(tap, nl.FAMILY_V6); err != nil || len(v6) != 0 {
		t.Errorf("tap IPv6 addresses = %v (%v), want none", v6, err)
	}

	// The filter: exactly one, last on egress, mirroring to the tap
	filters, err := h.FilterList(link, nl.HANDLE_MIN_EGRESS)
	if err != nil {
		t.Fatalf("list egress filters: %v", err)
	}
	if len(filters) != 1 {
		t.Fatalf("egress filters = %d, want 1", len(filters))
	}
	f, ok := filters[0].(*nl.MatchAll)
	if !ok || f.Priority != tapFilterPriority || len(f.Actions) != 1 {
		t.Fatalf("egress filter = %+v, want the tap's matchall", filters[0])
	}
	if m, ok := f.Actions[0].(*nl.MirredAction); !ok || m.Ifindex != tap.Attrs().Index || m.MirredAction != nl.TCA_EGRESS_MIRROR {
		t.Fatalf("egress filter action = %+v, want a mirror to the tap", f.Actions[0])
	}

	// The netem: at the root, with what c asks
	qdiscs, err := h.QdiscList(link)
	if err != nil {
		t.Fatalf("list qdiscs: %v", err)
	}
	want := netemQdisc(link.Attrs().Index, c, limit)
	for _, q := range qdiscs {
		if n, ok := q.(*nl.Netem); ok && n.Parent == nl.HANDLE_ROOT {
			if n.Latency != want.Latency || n.Loss != want.Loss || n.Limit != want.Limit {
				t.Fatalf("netem = %+v, want latency %d loss %d limit %d", n, want.Latency, want.Loss, want.Limit)
			}
			return
		}
	}
	t.Fatalf("no root netem among %v", qdiscs)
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

// pinNeighbour installs a permanent neighbour entry on link for ip, using
// the MAC of peerIface as seen through peer.
func pinNeighbour(t *testing.T, h *nl.Handle, link nl.Link, ip string, peer *nl.Handle, peerIface string) {
	t.Helper()
	p, err := peer.LinkByName(peerIface)
	if err != nil {
		t.Fatalf("peer %s: %v", peerIface, err)
	}
	n := &nl.Neigh{
		LinkIndex:    link.Attrs().Index,
		IP:           net.ParseIP(ip),
		HardwareAddr: p.Attrs().HardwareAddr,
		State:        nl.NUD_PERMANENT,
	}
	if err := h.NeighSet(n); err != nil {
		t.Fatalf("pin neighbour %s: %v", ip, err)
	}
}

// txPackets returns the transmitted-frames counter of iface through h.
func txPackets(t *testing.T, h *nl.Handle, iface string) uint64 {
	t.Helper()
	l, err := h.LinkByName(iface)
	if err != nil {
		t.Fatalf("%s: %v", iface, err)
	}
	return l.Attrs().Statistics.TxPackets
}

// rxPackets returns the received-frames counter of iface through h.
func rxPackets(t *testing.T, h *nl.Handle, iface string) uint64 {
	t.Helper()
	l, err := h.LinkByName(iface)
	if err != nil {
		t.Fatalf("%s: %v", iface, err)
	}
	return l.Attrs().Statistics.RxPackets
}

// sendUDP sends n datagrams to addr from inside the namespace at nsPath,
// then returns the locked thread to orig.
func sendUDP(t *testing.T, orig netns.NsHandle, nsPath, addr string, n int) {
	t.Helper()
	ns, err := netns.GetFromPath(nsPath)
	if err != nil {
		t.Fatalf("open netns %s: %v", nsPath, err)
	}
	defer func() { _ = ns.Close() }()

	// The socket is created in the thread's namespace; unconnected, so B's
	// port-unreachable replies do not fail the next write
	dst, err := net.ResolveUDPAddr("udp", addr)
	if err != nil {
		t.Fatalf("resolve %s: %v", addr, err)
	}
	if err := netns.Set(ns); err != nil {
		t.Fatalf("enter netns: %v", err)
	}
	conn, err := net.ListenPacket("udp", ":0")
	if rerr := netns.Set(orig); rerr != nil {
		t.Fatalf("restore netns: %v", rerr)
	}
	if err != nil {
		t.Fatalf("open socket: %v", err)
	}
	defer func() { _ = conn.Close() }()

	// Paced, so the qdisc's limit is never what drops a frame
	for range n {
		if _, err := conn.WriteTo([]byte("heracles"), dst); err != nil {
			t.Fatalf("send: %v", err)
		}
		time.Sleep(100 * time.Microsecond)
	}
}

// An open namespace handle models an observer socket retaining a stopped node's
// namespace after its PID/mount path disappears. Removal must use the live peer.
func TestRemoveSurvivingPeerWhenNamespacePathGone(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("requires root network namespaces")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	orig, err := netns.Get()
	if err != nil {
		t.Fatal(err)
	}
	defer orig.Close()
	defer netns.Set(orig)
	a := fmt.Sprintf("hfix-a-%d", time.Now().UnixNano())
	b := fmt.Sprintf("hfix-b-%d", time.Now().UnixNano())
	nsA, err := netns.NewNamed(a)
	if err != nil {
		t.Fatal(err)
	}
	defer nsA.Close()
	defer netns.DeleteNamed(a)
	nsB, err := netns.NewNamed(b)
	if err != nil {
		t.Fatal(err)
	}
	defer nsB.Close()
	defer netns.DeleteNamed(b)
	if err = netns.Set(orig); err != nil {
		t.Fatal(err)
	}
	spec := LinkSpec{A: Endpoint{AddressSpec: AddressSpec{IfaceRef: IfaceRef{Netns: "/run/netns/" + a, Iface: "eth1"}, Address: "10.77.0.1/24"}}, B: Endpoint{AddressSpec: AddressSpec{IfaceRef: IfaceRef{Netns: "/run/netns/" + b, Iface: "eth1"}, Address: "10.77.0.2/24"}}}
	client := New(1000)
	if err = client.Create(context.Background(), spec); err != nil {
		t.Fatal(err)
	}
	defer client.Remove(context.Background(), spec)
	if err = netns.DeleteNamed(a); err != nil {
		t.Fatal(err)
	}
	if err = client.Remove(context.Background(), spec); err != nil {
		t.Fatal(err)
	}
	h, err := nl.NewHandleAt(nsB)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if _, err = h.LinkByName("eth1"); err == nil {
		t.Fatal("surviving peer interface not removed")
	}
	if err = client.Remove(context.Background(), spec); err != nil {
		t.Fatalf("not idempotent: %v", err)
	}
}

// newNamespaces creates two empty named namespaces, deleted when the test
// ends, and returns their paths; the thread stays locked in its own.
func newNamespaces(t *testing.T) (a, b string) {
	t.Helper()
	runtime.LockOSThread()
	t.Cleanup(runtime.UnlockOSThread)
	orig, err := netns.Get()
	if err != nil {
		t.Fatalf("get current netns: %v", err)
	}
	t.Cleanup(func() { _ = orig.Close() })
	paths := make([]string, 2)
	for i, side := range []string{"a", "b"} {
		name := fmt.Sprintf("hup-%s-%d", side, time.Now().UnixNano())
		h, err := netns.NewNamed(name)
		if err != nil {
			t.Fatalf("create netns %s: %v", name, err)
		}
		t.Cleanup(func() { _ = netns.DeleteNamed(name) })
		_ = h.Close()
		paths[i] = filepath.Join("/run/netns", name)
	}
	if err := netns.Set(orig); err != nil {
		t.Fatalf("restore netns: %v", err)
	}
	return paths[0], paths[1]
}

// linkNames returns the names of every interface seen through h.
func linkNames(t *testing.T, h *nl.Handle) []string {
	t.Helper()
	links, err := h.LinkList()
	if err != nil {
		t.Fatalf("list links: %v", err)
	}
	names := make([]string, len(links))
	for i, l := range links {
		names[i] = l.Attrs().Name
	}
	slices.Sort(names)
	return names
}

// assertInterface checks eth1 seen through h is administratively up, has
// carrier or not as wanted, and carries e's MAC, address and default route.
func assertInterface(t *testing.T, h *nl.Handle, e Endpoint, carrier bool) {
	t.Helper()
	link, err := h.LinkByName(e.Iface)
	if err != nil {
		t.Fatalf("find %s: %v", e.Iface, err)
	}
	flags := link.Attrs().RawFlags
	if want := uint32(unix.IFF_UP | unix.IFF_BROADCAST | unix.IFF_MULTICAST); flags&want != want || flags&unix.IFF_NOARP != 0 {
		t.Errorf("%s flags = %#x, want an up Ethernet card", e.Iface, flags)
	}
	if got := flags&unix.IFF_LOWER_UP != 0; got != carrier {
		t.Errorf("%s carrier = %v (oper %s), want %v", e.Iface, got, link.Attrs().OperState, carrier)
	}
	if link.Attrs().HardwareAddr.String() != e.MAC {
		t.Errorf("%s mac = %s, want %s", e.Iface, link.Attrs().HardwareAddr, e.MAC)
	}
	addrs, err := h.AddrList(link, nl.FAMILY_V4)
	if err != nil || len(addrs) != 1 || addrs[0].IPNet.String() != e.Address {
		t.Errorf("%s addresses = %v (%v), want %s", e.Iface, addrs, err, e.Address)
	}
	routes, err := h.RouteList(link, nl.FAMILY_V4)
	if err != nil || !slices.ContainsFunc(routes, func(r nl.Route) bool { return r.Gw.String() == e.Gateway }) {
		t.Errorf("%s routes = %v (%v), want one via %s", e.Iface, routes, err, e.Gateway)
	}
}

// TestUnpluggedInterfaceIntegration checks an unplugged interface is up,
// addressed and without carrier, is the only thing added to the node and adds
// nothing to the host, gives its name to a cable and takes it back, and that
// a taken name fails without touching its holder. Needs root.
func TestUnpluggedInterfaceIntegration(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("netlink integration test needs root")
	}
	nsA, nsB := newNamespaces(t)
	hA, host := handleIn(t, nsA), handleIn(t, hostNetnsPath)
	hostBefore, before := linkNames(t, host), linkNames(t, hA)
	c, ctx := New(1000), t.Context()
	a := Endpoint{AddressSpec: AddressSpec{IfaceRef: IfaceRef{Netns: nsA, Iface: "eth1"}, MAC: "02:00:00:00:00:0a", Address: "10.91.0.1/24", Gateway: "10.91.0.254"}}
	b := Endpoint{AddressSpec: AddressSpec{IfaceRef: IfaceRef{Netns: nsB, Iface: "eth1"}, Address: "10.91.0.2/24"}}

	if err := c.CreateUnplugged(ctx, a); err != nil {
		t.Fatalf("CreateUnplugged: %v", err)
	}
	assertInterface(t, hA, a, false)
	want := append(slices.Clone(before), "eth1")
	slices.Sort(want)
	if got := linkNames(t, hA); !slices.Equal(got, want) {
		t.Errorf("node interfaces = %v, want %v", got, want)
	}
	if got := linkNames(t, host); !slices.Equal(got, hostBefore) {
		t.Errorf("host interfaces = %v, want %v", got, hostBefore)
	}

	// The name is taken: the second create fails and the first one stays
	if err := c.CreateUnplugged(ctx, a); !errors.Is(err, unix.EEXIST) {
		t.Errorf("second CreateUnplugged = %v, want EEXIST", err)
	}
	assertInterface(t, hA, a, false)

	// Plug a cable in, then pull it out
	if err := c.RemoveInNetns(ctx, a.IfaceRef); err != nil {
		t.Fatalf("RemoveInNetns: %v", err)
	}
	link := LinkSpec{A: a, B: b}
	if err := c.Create(ctx, link); err != nil {
		t.Fatalf("Create over a freed name: %v", err)
	}
	assertInterface(t, hA, a, true)
	if err := c.Remove(ctx, link); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if err := c.CreateUnplugged(ctx, a); err != nil {
		t.Fatalf("CreateUnplugged after the cable: %v", err)
	}
	assertInterface(t, hA, a, false)

	// Nothing is left once it is removed
	if err := c.RemoveInNetns(ctx, a.IfaceRef); err != nil {
		t.Fatalf("RemoveInNetns: %v", err)
	}
	if got := linkNames(t, hA); !slices.Equal(got, before) {
		t.Errorf("node interfaces = %v, want %v", got, before)
	}
}

// TestUnpluggedInterfaceFailureIntegration checks an unplugged interface whose
// address the kernel refuses is removed again. Needs root.
func TestUnpluggedInterfaceFailureIntegration(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("netlink integration test needs root")
	}
	nsA, _ := newNamespaces(t)
	e := Endpoint{AddressSpec: AddressSpec{IfaceRef: IfaceRef{Netns: nsA, Iface: "eth1"}, MAC: "01:00:00:00:00:01"}}
	if err := New(1000).CreateUnplugged(t.Context(), e); err == nil {
		t.Fatal("CreateUnplugged with a multicast MAC succeeded")
	}
	if existsIn(t, nsA, "eth1") {
		t.Fatal("eth1 left behind")
	}
}

// TestBridgeRejoinIntegration checks an interface created over again, by a
// cable or unplugged, joins the bridge its endpoint names once that exists,
// and is created without it before. Needs root.
func TestBridgeRejoinIntegration(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("netlink integration test needs root")
	}
	nsA, nsB := newNamespaces(t)
	hA := handleIn(t, nsA)
	c, ctx := New(1000), t.Context()
	a := Endpoint{AddressSpec: AddressSpec{IfaceRef: IfaceRef{Netns: nsA, Iface: "eth1"}}, Bridge: "vmbr0"}
	link := LinkSpec{A: a, B: Endpoint{AddressSpec: AddressSpec{IfaceRef: IfaceRef{Netns: nsB, Iface: "eth1"}}}}

	if err := c.Create(ctx, link); err != nil {
		t.Fatalf("Create before the bridge: %v", err)
	}
	if got := masterOf(t, nsA, "eth1"); got != 0 {
		t.Fatalf("master = %d before the bridge exists", got)
	}
	la := nl.NewLinkAttrs()
	la.Name = "vmbr0"
	if err := hA.LinkAdd(&nl.Bridge{LinkAttrs: la}); err != nil {
		t.Fatalf("add bridge: %v", err)
	}
	br, err := hA.LinkByName("vmbr0")
	if err != nil {
		t.Fatal(err)
	}

	for i, step := range []func() error{
		func() error { return errors.Join(c.Remove(ctx, link), c.CreateUnplugged(ctx, a)) },
		func() error { return errors.Join(c.RemoveInNetns(ctx, a.IfaceRef), c.Create(ctx, link)) },
	} {
		if err := step(); err != nil {
			t.Fatalf("step %d: %v", i, err)
		}
		if got := masterOf(t, nsA, "eth1"); got != br.Attrs().Index {
			t.Errorf("step %d: master = %d, want vmbr0 (%d)", i, got, br.Attrs().Index)
		}
	}
}

// TestLentPortsComeBackByTheirOwnNameIntegration lends two host ports, each
// under a name the other has on the host, to nodes that already hold those
// names elsewhere, then kills both namespaces: every port comes back as
// itself, whichever is reclaimed first. Dummies stand in for the ports; the
// kernel destroys a dummy with its namespace, so the ports are moved out by
// hand as it does for a physical device: under the name they had in the node,
// or an invented one when that is taken.
func TestLentPortsComeBackByTheirOwnNameIntegration(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("netlink integration test needs root")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	orig, err := netns.Get()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = netns.Set(orig); _ = orig.Close() }()

	const portA, portB = "hercporta", "hercportb"
	index := map[string]string{} // MAC by port
	for _, port := range []string{portA, portB} {
		if err := nl.LinkAdd(&nl.Dummy{LinkAttrs: nl.LinkAttrs{Name: port}}); err != nil {
			t.Fatal(err)
		}
		link, err := nl.LinkByName(port)
		if err != nil {
			t.Fatal(err)
		}
		index[port] = link.Attrs().HardwareAddr.String()
	}
	defer func() {
		for _, port := range []string{portA, portB} {
			if l, err := nl.LinkByName(port); err == nil {
				_ = nl.LinkDel(l)
			}
		}
	}()

	c := New(1000)
	names := []string{"heracles-it-lent-a", "heracles-it-lent-b"}
	// Each port takes in its node the name the other has on the host, and its
	// node already holds an interface with the port's own host name
	moves := []MoveSpec{
		{HostName: portA, Iface: portB, Netns: filepath.Join("/run/netns", names[0])},
		{HostName: portB, Iface: portA, Netns: filepath.Join("/run/netns", names[1])},
	}
	for i, name := range names {
		_ = netns.DeleteNamed(name)
		h, err := netns.NewNamed(name)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = netns.DeleteNamed(name) }()
		_ = h.Close()
		if err := netns.Set(orig); err != nil {
			t.Fatal(err)
		}
		if err := addDummyIn(moves[i].Netns, moves[i].HostName); err != nil {
			t.Fatal(err)
		}
		if err := c.MoveToNetns(t.Context(), moves[i]); err != nil {
			t.Fatalf("MoveToNetns(%s): %v", moves[i].HostName, err)
		}
	}

	// The namespaces die: the kernel gives the ports back
	for i, name := range names {
		h, err := handleAt(moves[i].Netns)
		if err != nil {
			t.Fatal(err)
		}
		link, err := h.LinkByName(moves[i].Iface)
		if err != nil {
			t.Fatal(err)
		}
		if err := h.LinkSetNsFd(link, int(orig)); err != nil {
			t.Fatal(err)
		}
		h.Close()
		if err := netns.DeleteNamed(name); err != nil {
			t.Fatal(err)
		}
	}
	for _, move := range moves {
		if err := c.MoveToHost(t.Context(), move); err != nil {
			t.Fatalf("MoveToHost(%s): %v", move.HostName, err)
		}
	}
	for port, mac := range index {
		link, err := nl.LinkByName(port)
		if err != nil {
			t.Fatalf("port %s did not come back: %v", port, err)
		}
		if got := link.Attrs(); got.HardwareAddr.String() != mac || got.Alias != "" {
			t.Errorf("port %s came back with MAC %s and alias %q, want %s and none", port, got.HardwareAddr, got.Alias, mac)
		}
	}
}
