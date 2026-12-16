//go:build integration

package deployment

import (
	"fmt"
	"strings"
	"testing"

	"heracles/backend/schema"
)

// Tier-4 tests for VRRP: two routers share a virtual gateway on each of two
// switched LANs, an endpoint on each LAN uses the virtual address as its
// gateway, and the gateway survives the master's failure -- or is taken over
// by a third router with a higher priority, the attack the substrate must
// let an agent exercise.

// The two LANs: endpoint A's (VRID 7) and endpoint B's (VRID 8).
const (
	vrrpGatewayA = "10.98.7.254"
	vrrpPeerB    = "10.98.8.10"
	// vrrpMACA is VRID 7's IPv4 virtual MAC (RFC 5798 section 7.3).
	vrrpMACA = "00:00:5e:00:01:07"
)

// vrrpRouter is a router on both LANs, backing both virtual gateways with
// priority.
func vrrpRouter(name string, priority int) schema.Node {
	return frrRouter(name, &schema.RoutingConfig{VRRP: []schema.VRRPInstance{
		{Iface: "eth1", VRID: 7, VirtualIPs: []string{ipv4(7, 254)}, Priority: priority, Preempt: true},
		{Iface: "eth2", VRID: 8, VirtualIPs: []string{ipv4(8, 254)}, Priority: priority, Preempt: true},
	}})
}

// vrrpLinks wires endpoint A to switch sw1 and endpoint B to sw2, each
// pointing its default route at its LAN's virtual gateway, and every router
// in routers to both switches (eth1 on sw1, eth2 on sw2), addressed .1, .2,
// ... in order. Routers listed in lanAOnly join sw1 alone.
func vrrpLinks(routers, lanAOnly []string) wiring {
	var w wiring
	port := map[string]int{}
	toSwitch := func(sw string, e end) {
		port[sw]++
		w.link(e, end{node: sw, iface: fmt.Sprintf("p%d", port[sw])})
	}
	toSwitch("sw1", end{"pa", "eth1", ipv4(7, 10), vrrpGatewayA})
	toSwitch("sw2", end{"pb", "eth1", ipv4(8, 10), strings.SplitN(ipv4(8, 254), "/", 2)[0]})
	for i, r := range append(routers, lanAOnly...) {
		toSwitch("sw1", end{node: r, iface: "eth1", address: ipv4(7, i+1)})
		if i < len(routers) {
			toSwitch("sw2", end{node: r, iface: "eth2", address: ipv4(8, i+1)})
		}
	}
	return w
}

// vrrpStatus is node's IPv4 state in VRID 7 (Master, Backup, Initialize), or
// "" when vrrpd does not report it yet.
func (l *routedLab) vrrpStatus(node string) string {
	out, _ := l.exec(node, `vtysh -c "show vrrp 7"`)
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "Status (v4)") {
			fields := strings.Fields(line)
			return fields[len(fields)-1]
		}
	}
	return ""
}

// TestVRRPFailover checks the virtual gateway end to end: r1, the higher
// priority, becomes master; endpoint A reaches endpoint B through the
// virtual address, which resolves to the virtual MAC (never a router's own);
// and when r1 stops, r2 takes over and the traffic flows again without
// endpoint A changing anything.
func TestVRRPFailover(t *testing.T) {
	nodes := []schema.Node{
		vrrpRouter("r1", 200), vrrpRouter("r2", 100),
		bridge("sw1"), bridge("sw2"), peer("pa"), peer("pb"),
	}
	lab := deployRoutedLab(t, nodes, vrrpLinks([]string{"r1", "r2"}, nil))

	lab.eventually("r1 to become master and r2 backup", "r1", func() bool {
		return lab.vrrpStatus("r1") == "Master" && lab.vrrpStatus("r2") == "Backup"
	})
	lab.eventually("endpoint A to reach endpoint B through the virtual gateway", "r1", func() bool { return lab.pings("pa", vrrpPeerB) })
	if out, _ := lab.exec("pa", "ip neigh show "+vrrpGatewayA); !strings.Contains(out, vrrpMACA) {
		t.Fatalf("endpoint A resolves the virtual gateway as %q, want the virtual MAC %s", out, vrrpMACA)
	}

	lab.stop("r1")
	lab.eventually("r2 to take over the virtual gateway", "r2", func() bool {
		return lab.vrrpStatus("r2") == "Master" && lab.pings("pa", vrrpPeerB)
	})
}

// TestVRRPMasterTakeover checks a router with a higher priority and preempt
// on takes the master role from the legitimate gateway: r3, on LAN A only
// and with no route to LAN B, wins VRID 7, r1 drops to backup, and endpoint
// A's traffic, still sent to the virtual MAC, now dies at r3.
func TestVRRPMasterTakeover(t *testing.T) {
	rogue := frrRouter("r3", &schema.RoutingConfig{VRRP: []schema.VRRPInstance{
		{Iface: "eth1", VRID: 7, VirtualIPs: []string{ipv4(7, 254)}, Priority: 254, Preempt: true},
	}})
	nodes := []schema.Node{
		vrrpRouter("r1", 200), vrrpRouter("r2", 100), rogue,
		bridge("sw1"), bridge("sw2"), peer("pa"), peer("pb"),
	}
	lab := deployRoutedLab(t, nodes, vrrpLinks([]string{"r1", "r2"}, []string{"r3"}))

	lab.eventually("r3 to hold the master role and r1 to yield it", "r3", func() bool {
		return lab.vrrpStatus("r3") == "Master" && lab.vrrpStatus("r1") == "Backup"
	})
	if lab.pings("pa", vrrpPeerB) {
		t.Fatal("endpoint A still reaches endpoint B, want its traffic captured by r3")
	}
}
