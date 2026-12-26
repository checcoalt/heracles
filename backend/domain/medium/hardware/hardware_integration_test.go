//go:build integration

package hardware

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"heracles/backend/adapters/host"
	"heracles/backend/adapters/netlink"
	"heracles/backend/schema"
)

// TestLendARealPortReal lends a real host port, in passthrough mode, to a
// namespace bridged to an emulated peer, pings a real device on the port's
// segment from that peer, and checks Teardown hands the port back. It runs
// only as root and only when every variable below is set:
//
//   - HERACLES_HW_PORT: the host interface to lend (its link goes down for
//     the test's length; its addresses are restored afterwards);
//   - HERACLES_HW_PEER_ADDRESS: the CIDR address the emulated peer takes on
//     the real segment;
//   - HERACLES_HW_TARGET: the IP of a device on that segment that answers
//     ping.
func TestLendARealPortReal(t *testing.T) {
	port, peerAddress, target := os.Getenv("HERACLES_HW_PORT"), os.Getenv("HERACLES_HW_PEER_ADDRESS"), os.Getenv("HERACLES_HW_TARGET")
	if port == "" || peerAddress == "" || target == "" {
		t.Skip("set HERACLES_HW_PORT, HERACLES_HW_PEER_ADDRESS and HERACLES_HW_TARGET to lend a real port")
	}
	if os.Geteuid() != 0 {
		t.Fatal("lending a real port requires root")
	}
	hostAddrs := portAddresses(t, port)

	// Two namespaces: the hardware node and its emulated peer
	suffix := strconv.FormatInt(time.Now().UnixNano()%1_000_000, 10)
	ns := map[string]string{}
	for _, node := range []string{"dev", "peer"} {
		label := "hw-" + node + "-" + suffix
		run(t, "ip", "netns", "add", label)
		ns[node] = filepath.Join("/run/netns", label)
		t.Cleanup(func() {
			if out, err := exec.CommandContext(context.Background(), "ip", "netns", "delete", label).CombinedOutput(); err != nil {
				t.Errorf("delete namespace %s: %v %s", label, err, out)
			}
		})
	}

	// The emulated link between them, as the ethernet medium would create it
	client := netlink.New(1000)
	link := netlink.LinkSpec{
		A: netlink.Endpoint{AddressSpec: netlink.AddressSpec{IfaceRef: netlink.IfaceRef{Netns: ns["dev"], Iface: "eth1"}}},
		B: netlink.Endpoint{AddressSpec: netlink.AddressSpec{IfaceRef: netlink.IfaceRef{Netns: ns["peer"], Iface: "eth1"}, Address: peerAddress}},
	}
	if err := client.Create(context.Background(), link, nil); err != nil {
		t.Fatalf("create link: %v", err)
	}
	t.Cleanup(func() {
		if err := client.Remove(context.Background(), link); err != nil {
			t.Errorf("remove link: %v", err)
		}
	})

	// Plan and lend the port; the cleanup hands it back before the namespaces go
	nodes := []schema.Node{wiredNode("dev", "lab-port", schema.HardwareModePassthrough)}
	links := []schema.Link{{A: schema.Endpoint{Node: "dev", Iface: "eth1"}, B: schema.Endpoint{Node: "peer", Iface: "eth1"}}}
	plan, problems := BuildPlan(nodes, links, map[string]string{"lab-port": port})
	if problems != nil {
		t.Fatalf("BuildPlan problems = %+v, want none", problems)
	}
	m := NewManager(client, host.New(), nil, plan, "127.0.0.1:8080")
	t.Cleanup(func() {
		if err := m.Teardown(context.Background()); err != nil {
			t.Errorf("Teardown: %v", err)
		}
		restorePort(t, port, hostAddrs)
	})
	if err := m.Prepare(t.Context()); err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	if err := faultErr(m.Attach(t.Context(), ns, discard)); err != nil {
		t.Fatalf("Attach: %v", err)
	}
	if _, err := net.InterfaceByName(port); err == nil {
		t.Fatalf("port %s is still on the host after Attach", port)
	}

	// The emulated peer reaches the real segment through the bridge
	t.Log(run(t, "ip", "netns", "exec", filepath.Base(ns["peer"]), "ping", "-c", "3", "-W", "3", target))

	if err := m.Teardown(t.Context()); err != nil {
		t.Fatalf("Teardown: %v", err)
	}
	if _, err := net.InterfaceByName(port); err != nil {
		t.Fatalf("port %s is not back on the host after Teardown: %v", port, err)
	}
}

// portAddresses returns the CIDR addresses port holds on the host, which a
// passthrough move drops.
func portAddresses(t *testing.T, port string) []string {
	t.Helper()
	iface, err := net.InterfaceByName(port)
	if err != nil {
		t.Fatalf("port %s: %v", port, err)
	}
	addrs, err := iface.Addrs()
	if err != nil {
		t.Fatalf("port %s addresses: %v", port, err)
	}
	out := make([]string, 0, len(addrs))
	for _, a := range addrs {
		// The kernel restores an IPv6 link-local address by itself
		if ipnet, ok := a.(*net.IPNet); ok && (ipnet.IP.To4() != nil || !ipnet.IP.IsLinkLocalUnicast()) {
			out = append(out, a.String())
		}
	}
	return out
}

// restorePort brings port up with the addresses it had before the test.
func restorePort(t *testing.T, port string, addrs []string) {
	t.Helper()
	run(t, "ip", "link", "set", "dev", port, "up")
	for _, a := range addrs {
		run(t, "ip", "address", "replace", a, "dev", port)
	}
}

// run executes a host command and returns its output, failing the test on
// error.
func run(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.CommandContext(context.Background(), args[0], args[1:]...).CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %v: %s", args, err, out)
	}
	return string(out)
}
