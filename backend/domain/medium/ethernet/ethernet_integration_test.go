//go:build integration

package ethernet

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"heracles/backend/adapters/netlink"
	"heracles/backend/schema"

	nl "github.com/vishvananda/netlink"
	"github.com/vishvananda/netns"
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
	m := NewManager(netlink.New(500), []schema.Link{link}, nodes, nil)
	if err := m.Attach(t.Context(), netnsByNode, nil); err != nil {
		t.Fatalf("Attach: %v", err)
	}
	defer func() { _ = m.Teardown(context.WithoutCancel(t.Context())) }()
	assertAddress(t, netnsByNode["rtu"], "eth1", "10.99.0.1/24")
	assertNetem(t, netnsByNode["rtu"], "eth1", true)
	assertNetem(t, netnsByNode["scada"], "eth1", false)

	// From scada's side: its outbound lossy, its inbound (rtu's uplink) clean
	if _, err := m.Condition(t.Context(), "scada", "eth1", schema.Conditioning{LossPercent: 10}, schema.Conditioning{}, netnsByNode); err != nil {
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

// assertNetem checks whether iface inside the namespace at nsPath carries a
// root netem and its tap, both or neither.
func assertNetem(t *testing.T, nsPath, iface string, want bool) {
	t.Helper()
	h := handleIn(t, nsPath)
	link, err := h.LinkByName(iface)
	if err != nil {
		t.Fatalf("%s in %s: %v", iface, nsPath, err)
	}
	qdiscs, err := h.QdiscList(link)
	if err != nil {
		t.Fatalf("list qdiscs: %v", err)
	}
	netem := false
	for _, q := range qdiscs {
		if _, ok := q.(*nl.Netem); ok {
			netem = true
		}
	}
	_, tapErr := h.LinkByName(netlink.TapName(iface))
	if netem != want || (tapErr == nil) != want {
		t.Fatalf("%s in %s: netem %v, tap %v, want both %v", iface, nsPath, netem, tapErr == nil, want)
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
