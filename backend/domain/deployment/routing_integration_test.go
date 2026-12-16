//go:build integration

package deployment

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"heracles/backend/adapters/docker"
	"heracles/backend/adapters/netlink"
	"heracles/backend/domain/medium/ethernet"
	"heracles/backend/schema"
)

// Tier-4 tests for dynamic routing: real routers built on the framework FRR
// image, wired by real veths, converging, failing over and filtering the way
// their scenario's routing block says. Convergence is timing-dependent, so each
// check polls until a deadline instead of asserting at a fixed instant -- the
// tier promises an outcome distribution, not a bit-exact replay.

// routingDeadline bounds every convergence wait. OSPF on a point-to-point link
// forms its adjacency in about ten seconds; BGP may wait for a retry if its
// first connect went out before the links were wired.
const routingDeadline = 150 * time.Second

// routedLab is a deployed routing topology.
type routedLab struct {
	t   *testing.T
	cli *docker.Client
	mgr *Manager
	// stopped is set once the test stops a node on purpose (see stop).
	stopped bool
}

// deployRoutedLab deploys nodes, addressed by w, wires w's links between
// them, and registers the teardown of both (and of the routers' derived
// images) on t. It skips without root (wiring veths) or Docker.
func deployRoutedLab(t *testing.T, nodes []schema.Node, w wiring) *routedLab {
	t.Helper()
	nodes, links := w.addressed(nodes), w.links
	if os.Geteuid() != 0 {
		t.Skip("routing integration test needs root to wire the veths")
	}
	cli, err := docker.New(2 * time.Second)
	if err != nil {
		t.Skipf("docker unavailable: %v", err)
	}
	t.Cleanup(func() { _ = cli.Close() })
	ctx := context.Background()
	if err := cli.Ping(ctx); err != nil {
		t.Skipf("docker daemon unreachable: %v", err)
	}

	scenarioID := fmt.Sprintf("routing%d", time.Now().UnixNano())
	mgr := NewManager(cli, scenarioID, itestConfig(itestImage, runnerDir(t), "", "", ""))
	for _, n := range nodes {
		if n.Runtime != schema.RuntimeNetwork {
			continue
		}
		ref, _, err := mgr.imagePlan(n)
		if err != nil {
			t.Fatalf("imagePlan(%s): %v", n.Name, err)
		}
		t.Cleanup(func() { _ = cli.RemoveImage(context.Background(), ref, true) })
	}
	t.Cleanup(func() {
		if _, err := cli.RemoveByLabels(context.Background(), map[string]string{docker.HomeLabel: itestHome, docker.ScenarioLabel: scenarioID}); err != nil {
			t.Errorf("final sweep: %v", err)
		}
	})
	if err := mgr.Deploy(ctx, nodes, links, nil, Layout{SpecDir: t.TempDir()}, nil); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	t.Cleanup(func() {
		if err := mgr.Teardown(context.Background()); err != nil {
			t.Errorf("Teardown nodes: %v", err)
		}
	})

	names := make([]string, len(nodes))
	for i, n := range nodes {
		names[i] = n.Name
	}
	netns, err := mgr.Namespaces(ctx, names)
	if err != nil {
		t.Fatalf("Namespaces: %v", err)
	}
	wires := ethernet.NewManager(netlink.New(1000), links, nodes, map[string]bool{})
	if err := wires.Attach(t.Context(), netns, nil); err != nil {
		t.Fatalf("wire links: %v", err)
	}
	lab := &routedLab{t: t, cli: cli, mgr: mgr}
	t.Cleanup(func() {
		err := wires.Teardown(t.Context())
		switch {
		case err != nil && lab.stopped:
			// A stopped node's namespace is gone, and the kernel destroyed
			// its veth ends with it; every other veth lives in a container
			// namespace the node teardown removes. Nothing is left behind.
			t.Logf("Teardown links after a node was stopped: %v", err)
		case err != nil:
			t.Errorf("Teardown links: %v", err)
		}
	})
	return lab
}

// stop stops node's container, as a router failure.
func (l *routedLab) stop(node string) {
	l.t.Helper()
	id, _ := l.mgr.ContainerID(node)
	if err := l.cli.Stop(context.Background(), id); err != nil {
		l.t.Fatalf("stop %s: %v", node, err)
	}
	l.stopped = true
}

// exec runs a shell command in node and returns its trimmed output.
func (l *routedLab) exec(node, cmd string) (string, error) {
	id, ok := l.mgr.ContainerID(node)
	if !ok {
		return "", fmt.Errorf("node %q has no container", node)
	}
	code, out, err := l.cli.Exec(context.Background(), id, []string{"sh", "-c", cmd})
	if err == nil && code != 0 {
		err = fmt.Errorf("exit %d", code)
	}
	return strings.TrimSpace(out), err
}

// eventually polls cond until it holds or routingDeadline passes, then fails
// with what, the node's FRR log tail and its routing table for diagnosis.
func (l *routedLab) eventually(what, node string, cond func() bool) {
	l.t.Helper()
	deadline := time.Now().Add(routingDeadline)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(time.Second)
	}
	log, _ := l.exec(node, `tail -n 30 /var/log/frr/frr.log; ip route; vtysh -c "show ip ospf neighbor"; vtysh -c "show bgp summary"; vtysh -c "show bgp ipv4 unicast"`)
	l.t.Fatalf("timed out waiting for %s; %s:\n%s", what, node, log)
}

// pings reports whether from reaches addr.
func (l *routedLab) pings(from, addr string) bool {
	_, err := l.exec(from, "ping -c 2 -W 2 "+addr)
	return err == nil
}

// adjacencyQueries is, per link-state protocol, the vtysh command listing its
// neighbors and the marker of an established one. A neighbor still forming
// (an OSPF router id announced before frr.conf loaded, say) does not count.
var adjacencyQueries = map[schema.RouteSource]struct{ show, up string }{
	schema.RouteSourceOSPF:  {"show ip ospf neighbor", "Full/"},
	schema.RouteSourceOSPF6: {"show ipv6 ospf6 neighbor", "Full/"},
	schema.RouteSourceISIS:  {"show isis neighbor", " Up "},
}

// adjacencies counts the established neighbors node holds in protocol, each
// once: IS-IS on a broadcast circuit of a level-1-2 router lists a neighbor
// once per level, so the lines are deduplicated on their first two columns
// (the neighbor and, for IS-IS, the interface).
func (l *routedLab) adjacencies(node string, protocol schema.RouteSource) int {
	q := adjacencyQueries[protocol]
	out, _ := l.exec(node, `vtysh -c "`+q.show+`"`)
	seen := map[string]bool{}
	for _, line := range strings.Split(out, "\n") {
		if fields := strings.Fields(line); strings.Contains(line, q.up) && len(fields) >= 2 {
			seen[fields[0]+" "+fields[1]] = true
		}
	}
	return len(seen)
}

// frrRouter is a network node building on the framework FRR image and running
// routing.
func frrRouter(name string, routing *schema.RoutingConfig) schema.Node {
	return schema.Node{
		Name:          name,
		Runtime:       schema.RuntimeNetwork,
		Image:         &schema.ImageSource{Packages: &schema.ImagePackages{Apt: []string{"iproute2", "iputils-ping"}}},
		NetworkDevice: &schema.NetworkDeviceConfig{Routing: routing},
	}
}

// peer is an endpoint that only answers pings.
func peer(name string) schema.Node {
	return schema.Node{
		Name: name, Runtime: schema.RuntimeImage,
		Image: &schema.ImageSource{Ref: "alpine:3.20"}, Cmd: []string{"sleep", "600"},
	}
}

// The triangle every test wires: peer A behind r1, peer B behind r3, and three
// transit links r1-r2, r2-r3, r1-r3, addressed in IPv4 or IPv6.
const (
	peerA  = "10.98.1.2"
	peerB  = "10.98.3.2"
	peerB6 = "fd00:98:3::2"
)

// ipv4 addresses host on subnet: 10.98.<subnet>.<host>, a /24 LAN for the
// one-digit subnets and a /30 transit link for the others.
func ipv4(subnet, host int) string {
	prefix := 30
	if subnet < 10 {
		prefix = 24
	}
	return fmt.Sprintf("10.98.%d.%d/%d", subnet, host, prefix)
}

// ipv6 addresses host on subnet: fd00:98:<subnet>::<host>/64.
func ipv6(subnet, host int) string {
	return fmt.Sprintf("fd00:98:%d::%d/64", subnet, host)
}

// triangleLinks wires peer pa to r1, r1-r2, r2-r3, r1-r3, and r3 to peer pb,
// addressed by addr; the peers route through r1 and r3.
func triangleLinks(addr func(subnet, host int) string) wiring {
	gateway := func(subnet, host int) string { return strings.SplitN(addr(subnet, host), "/", 2)[0] }
	var w wiring
	w.link(end{"pa", "eth1", addr(1, 2), gateway(1, 1)}, end{"r1", "eth1", addr(1, 1), ""})
	w.link(end{"r1", "eth2", addr(12, 1), ""}, end{"r2", "eth1", addr(12, 2), ""})
	w.link(end{"r2", "eth2", addr(23, 1), ""}, end{"r3", "eth1", addr(23, 2), ""})
	w.link(end{"r1", "eth3", addr(13, 1), ""}, end{"r3", "eth2", addr(13, 2), ""})
	w.link(end{"r3", "eth3", addr(3, 1), ""}, end{"pb", "eth1", addr(3, 2), gateway(3, 1)})
	return w
}

// switchedTriangleLinks is the IPv4 triangle with the r1-r3 link running
// through a switch node "sw" (a Linux bridge), so a protocol must cross a
// layer-2 segment on it.
func switchedTriangleLinks() wiring {
	w := triangleLinks(ipv4)
	direct := w.links[3]
	w.links[3] = schema.Link{A: direct.A, B: schema.Endpoint{Node: "sw", Iface: "p1"}}
	w.links = append(w.links, schema.Link{A: schema.Endpoint{Node: "sw", Iface: "p2"}, B: direct.B})
	return w
}

// bridge is a switch node: a plain network node bridging its ports.
func bridge(name string) schema.Node {
	return schema.Node{
		Name:          name,
		Runtime:       schema.RuntimeNetwork,
		Image:         &schema.ImageSource{Packages: &schema.ImagePackages{Base: "debian:12-slim", Apt: []string{"iproute2"}}},
		NetworkDevice: &schema.NetworkDeviceConfig{},
	}
}

// protocolRouter runs protocol on a router's transit interfaces and, as a
// passive one where the protocol has the notion, its LAN interface (lan may
// be empty). key, when non-empty, authenticates every interface. Link-state
// transit interfaces are point-to-point when p2p is set, broadcast otherwise.
func protocolRouter(protocol schema.RouteSource, name, lan, key string, transit []string, p2p bool) schema.Node {
	ifaces := transit
	if lan != "" {
		ifaces = append([]string{lan}, transit...)
	}
	network := schema.NetworkBroadcast
	if p2p {
		network = schema.NetworkPointToPoint
	}
	routing := &schema.RoutingConfig{}
	switch protocol {
	case schema.RouteSourceOSPF, schema.RouteSourceOSPF6:
		var ospf []schema.OSPFInterface
		for _, i := range ifaces {
			ospf = append(ospf, schema.OSPFInterface{Iface: i, Area: "0", Passive: i == lan, Network: network})
		}
		if protocol == schema.RouteSourceOSPF {
			routing.OSPF = &schema.OSPFConfig{Interfaces: ospf}
			if key != "" {
				routing.OSPF.Auth = &schema.OSPFAuth{KeyID: 1, Key: key}
			}
		} else {
			routing.OSPF6 = &schema.OSPF6Config{Interfaces: ospf}
			if key != "" {
				routing.OSPF6.Auth = &schema.OSPF6Auth{KeyID: 1, Algorithm: "hmac-sha-256", Key: key}
			}
		}
	case schema.RouteSourceRIP:
		var rip []schema.RIPInterface
		for _, i := range ifaces {
			rip = append(rip, schema.RIPInterface{Iface: i, Passive: i == lan})
		}
		routing.RIP = &schema.RIPConfig{Interfaces: rip}
		if key != "" {
			routing.RIP.Auth = &schema.PasswordAuth{Mode: schema.PasswordMD5, Key: key}
		}
	case schema.RouteSourceRIPng:
		var ripng []schema.RIPngInterface
		for _, i := range ifaces {
			ripng = append(ripng, schema.RIPngInterface{Iface: i})
		}
		routing.RIPng = &schema.RIPngConfig{Interfaces: ripng}
	case schema.RouteSourceISIS:
		var isis []schema.ISISInterface
		for _, i := range ifaces {
			isis = append(isis, schema.ISISInterface{Iface: i, Passive: i == lan, Network: network})
		}
		// The system id is the router's number: r1 -> 0000.0000.0001.
		routing.ISIS = &schema.ISISConfig{NET: "49.0001.0000.0000.000" + name[1:] + ".00", Interfaces: isis}
		if key != "" {
			routing.ISIS.Auth = &schema.PasswordAuth{Mode: schema.PasswordMD5, Key: key}
		}
	}
	return frrRouter(name, routing)
}

// ospfRouter runs OSPF on the given transit interfaces (point-to-point, with
// the given cost per interface; 0 keeps the default) plus a passive LAN
// interface, all with the given MD5 key.
func ospfRouter(name, lan string, key string, transit map[string]int) schema.Node {
	ifaces := []schema.OSPFInterface{}
	if lan != "" {
		ifaces = append(ifaces, schema.OSPFInterface{Iface: lan, Area: "0", Passive: true})
	}
	for _, iface := range []string{"eth1", "eth2", "eth3"} {
		if cost, ok := transit[iface]; ok {
			ifaces = append(ifaces, schema.OSPFInterface{Iface: iface, Area: "0", Cost: cost, Network: schema.NetworkPointToPoint})
		}
	}
	return frrRouter(name, &schema.RoutingConfig{OSPF: &schema.OSPFConfig{
		Interfaces: ifaces,
		Auth:       &schema.OSPFAuth{KeyID: 1, Key: key},
	}})
}

// TestOSPFConvergesExcludesEth0AndFailsOver checks the full OSPF path: peers
// behind different routers reach each other once OSPF converges, every router
// peers only over the scenario's links (never Docker's eth0), traffic prefers
// the cheaper path through r2, and when r2 stops it moves to the direct
// r1-r3 link on its own.
func TestOSPFConvergesExcludesEth0AndFailsOver(t *testing.T) {
	nodes := []schema.Node{
		// The direct r1-r3 link costs 100, so the 10+10 path through r2 wins.
		ospfRouter("r1", "eth1", "k3y", map[string]int{"eth2": 10, "eth3": 100}),
		ospfRouter("r2", "", "k3y", map[string]int{"eth1": 10, "eth2": 10}),
		ospfRouter("r3", "eth3", "k3y", map[string]int{"eth1": 10, "eth2": 100}),
		peer("pa"), peer("pb"),
	}
	lab := deployRoutedLab(t, nodes, triangleLinks(ipv4))

	lab.eventually("peer A to reach peer B over OSPF", "r1", func() bool { return lab.pings("pa", peerB) })
	lab.eventually("r1 to form both adjacencies", "r1", func() bool { return lab.adjacencies("r1", schema.RouteSourceOSPF) == 2 })
	// Exactly the two scenario links: an adjacency over eth0 would make it 3+.
	if got := lab.adjacencies("r1", schema.RouteSourceOSPF); got != 2 {
		t.Fatalf("r1 has %d Full OSPF neighbors, want 2 (one per scenario link, none over eth0)", got)
	}
	// Full adjacencies do not mean SPF has run on every LSA yet: until it has,
	// r1 may still route over the first link that came up.
	lab.eventually("r1 to route to peer B over the cheaper path via r2 (10.98.12.2)", "r1", func() bool {
		out, _ := lab.exec("r1", "ip route get "+peerB)
		return strings.Contains(out, "via 10.98.12.2")
	})
	if out, _ := lab.exec("r1", "ip route show 10.98.3.0/24"); !strings.Contains(out, "proto ospf") {
		t.Errorf("r1's route to peer B's LAN was not installed by OSPF: %q", out)
	}

	lab.stop("r2")
	lab.eventually("r1 to fail over to the direct link", "r1", func() bool {
		out, _ := lab.exec("r1", "ip route get "+peerB)
		return strings.Contains(out, "via 10.98.13.2") && lab.pings("pa", peerB)
	})
}

// TestKeyMismatchBlocksAdjacency checks each link-state protocol's key is a
// real defense: r3, keyed differently, never becomes r1's neighbor, while r2,
// sharing r1's key, does. For IS-IS the key is the circuit password: the area
// and domain passwords alone never stop an adjacency.
func TestKeyMismatchBlocksAdjacency(t *testing.T) {
	cases := []struct {
		protocol schema.RouteSource
		addr     func(subnet, host int) string
	}{
		{schema.RouteSourceOSPF, ipv4},
		{schema.RouteSourceOSPF6, ipv6},
		{schema.RouteSourceISIS, ipv4},
	}
	for _, tc := range cases {
		t.Run(string(tc.protocol), func(t *testing.T) {
			nodes := []schema.Node{
				protocolRouter(tc.protocol, "r1", "eth1", "k3y", []string{"eth2", "eth3"}, true),
				protocolRouter(tc.protocol, "r2", "", "k3y", []string{"eth1", "eth2"}, true),
				protocolRouter(tc.protocol, "r3", "eth3", "other", []string{"eth1", "eth2"}, true),
				peer("pa"), peer("pb"),
			}
			lab := deployRoutedLab(t, nodes, triangleLinks(tc.addr))

			lab.eventually("r1 to peer with r2", "r1", func() bool { return lab.adjacencies("r1", tc.protocol) >= 1 })
			// Give the mismatched link the same chance to come up: several
			// hello intervals past the matched one.
			time.Sleep(30 * time.Second)
			if got := lab.adjacencies("r1", tc.protocol); got != 1 {
				out, _ := lab.exec("r1", `vtysh -c "`+adjacencyQueries[tc.protocol].show+`"`)
				t.Fatalf("r1 has %d %s adjacencies, want only r2's (r3's key differs):\n%s", got, tc.protocol, out)
			}
		})
	}
}

// TestProtocolsConverge checks OSPFv3, RIP, RIPng and IS-IS each carry peer
// A's traffic to peer B across the triangle on their own, over the address
// family they route. IS-IS crosses a switch on the r1-r3 link, since its PDUs
// are layer-2 frames a Linux bridge must forward.
func TestProtocolsConverge(t *testing.T) {
	cases := []struct {
		protocol schema.RouteSource
		links    wiring
		target   string
		p2p      bool
		extra    []schema.Node
	}{
		{schema.RouteSourceOSPF6, triangleLinks(ipv6), peerB6, true, nil},
		{schema.RouteSourceRIP, triangleLinks(ipv4), peerB, false, nil},
		{schema.RouteSourceRIPng, triangleLinks(ipv6), peerB6, false, nil},
		{schema.RouteSourceISIS, switchedTriangleLinks(), peerB, false, []schema.Node{bridge("sw")}},
	}
	for _, tc := range cases {
		t.Run(string(tc.protocol), func(t *testing.T) {
			nodes := append([]schema.Node{
				protocolRouter(tc.protocol, "r1", "eth1", "k3y", []string{"eth2", "eth3"}, tc.p2p),
				protocolRouter(tc.protocol, "r2", "", "k3y", []string{"eth1", "eth2"}, tc.p2p),
				protocolRouter(tc.protocol, "r3", "eth3", "k3y", []string{"eth1", "eth2"}, tc.p2p),
				peer("pa"), peer("pb"),
			}, tc.extra...)
			lab := deployRoutedLab(t, nodes, tc.links)

			lab.eventually("peer A to reach peer B over "+string(tc.protocol), "r1", func() bool { return lab.pings("pa", tc.target) })
			if _, linkState := adjacencyQueries[tc.protocol]; linkState {
				lab.eventually("r1 to form both adjacencies", "r1", func() bool { return lab.adjacencies("r1", tc.protocol) == 2 })
			}
		})
	}
}

// exceededMaxPrefix reports whether node tore its session with neighbor down
// for exceeding the neighbor's prefix limit. It reads the JSON view, whose
// flag is stable across FRR releases, unlike the text of the last reset.
func (l *routedLab) exceededMaxPrefix(node, neighbor string) bool {
	out, err := l.exec(node, `vtysh -c "show bgp neighbors `+neighbor+` json"`)
	if err != nil {
		return false
	}
	var peers map[string]struct {
		BGPState       string `json:"bgpState"`
		ExceededMaxPfx bool   `json:"prefixesConfigExceedMax"`
	}
	if json.Unmarshal([]byte(out), &peers) != nil {
		return false
	}
	p, ok := peers[neighbor]
	return ok && p.ExceededMaxPfx && p.BGPState != "Established"
}

// TestBGPFiltersAndMaxPrefix checks the BGP path and its defenses: r1
// originates its LAN and r3 redistributes its connected subnets, so the peers
// reach each other over the r1-r3 session; r1's exact-match filter on that
// session admits only peer B's LAN; and r2, announcing three prefixes against
// r1's limit of one for it, gets its session torn down. eth0's subnet is never
// redistributed.
//
// Three prefixes, not two: some FRR releases (8.4 among them) compare the
// count with the limit before adding each prefix, so a limit of N trips only
// on the N+2nd; three trip a limit of one under either counting.
func TestBGPFiltersAndMaxPrefix(t *testing.T) {
	connected := []schema.RouteSource{schema.RouteSourceConnected}
	r2 := frrRouter("r2", &schema.RoutingConfig{BGP: &schema.BGPConfig{
		ASN:          65002,
		Neighbors:    []schema.BGPNeighbor{{Address: "10.98.12.1", RemoteASN: 65001}},
		Redistribute: []schema.RouteSource{schema.RouteSourceConnected, schema.RouteSourceStatic},
	}})
	// The third prefix: a static route r2 redistributes.
	r2.NetworkDevice.Routes = []schema.RouteRule{{Destination: "10.98.200.0/24", Via: "10.98.23.2"}}
	nodes := []schema.Node{
		frrRouter("r1", &schema.RoutingConfig{BGP: &schema.BGPConfig{
			ASN: 65001,
			Neighbors: []schema.BGPNeighbor{
				{Address: "10.98.12.2", RemoteASN: 65002, MaxPrefix: 1},
				{Address: "10.98.13.2", RemoteASN: 65003, Password: "s3cret", PrefixesIn: []string{"10.98.3.0/24"}},
			},
			Networks: []string{"10.98.1.0/24"},
		}}),
		r2,
		frrRouter("r3", &schema.RoutingConfig{BGP: &schema.BGPConfig{
			ASN:          65003,
			Neighbors:    []schema.BGPNeighbor{{Address: "10.98.13.1", RemoteASN: 65001, Password: "s3cret"}},
			Redistribute: connected,
		}}),
		peer("pa"), peer("pb"),
	}
	lab := deployRoutedLab(t, nodes, triangleLinks(ipv4))

	lab.eventually("peer A to reach peer B over BGP", "r1", func() bool { return lab.pings("pa", peerB) })
	if out, _ := lab.exec("r1", "ip route show 10.98.3.0/24"); !strings.Contains(out, "proto bgp") || !strings.Contains(out, "10.98.13.2") {
		t.Fatalf("r1's route to peer B's LAN = %q, want a BGP route via r3", out)
	}
	// r3 announces three connected subnets; the filter admits only peer B's.
	fromR3, _ := lab.exec("r1", `vtysh -c "show bgp ipv4 unicast neighbors 10.98.13.2 routes"`)
	if !strings.Contains(fromR3, "10.98.3.0/24") || strings.Contains(fromR3, "10.98.13.0/30") || strings.Contains(fromR3, "10.98.23.0/30") {
		t.Errorf("r1 accepted from r3 more than its filter admits:\n%s", fromR3)
	}
	lab.eventually("r2's session to go down past its prefix limit", "r1", func() bool {
		return lab.exceededMaxPrefix("r1", "10.98.12.2")
	})
	// r3's eth0 subnet is the connected route the kernel holds on eth0.
	mgmt, err := lab.exec("r3", "ip -4 route show dev eth0 scope link proto kernel | cut -d' ' -f1")
	if err != nil || mgmt == "" {
		t.Fatalf("read r3's eth0 subnet: %q, %v", mgmt, err)
	}
	if out, _ := lab.exec("r3", `vtysh -c "show bgp ipv4 unicast"`); strings.Contains(out, mgmt) {
		t.Errorf("r3 announces its Docker management subnet %s:\n%s", mgmt, out)
	}
}
