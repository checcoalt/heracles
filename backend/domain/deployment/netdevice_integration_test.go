//go:build integration

package deployment

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"heracles/backend/adapters/docker"
	"heracles/backend/schema"
)

// deployNetworkNode deploys one network node running device's generated
// script, with no links, and returns a function running a shell command in
// it (trimmed output). Teardown is registered on t. The image is debian with
// iproute2 and ping. Needs Docker and network access to build it, not root;
// it skips when Docker is unavailable.
func deployNetworkNode(t *testing.T, device *schema.NetworkDeviceConfig) func(cmd string) string {
	t.Helper()
	cli, err := docker.New(2 * time.Second)
	if err != nil {
		t.Skipf("docker unavailable: %v", err)
	}
	t.Cleanup(func() { _ = cli.Close() })

	ctx := context.Background()
	if _, _, err := cli.ServerInfo(ctx); err != nil {
		t.Skipf("docker daemon unreachable: %v", err)
	}

	scenarioID := fmt.Sprintf("netdevice%d", time.Now().UnixNano())
	t.Cleanup(func() {
		if _, err := cli.RemoveByLabels(context.Background(), map[string]string{docker.HomeLabel: itestHome, docker.ScenarioLabel: scenarioID}); err != nil {
			t.Errorf("final sweep: %v", err)
		}
	})

	m := NewManager(cli, scenarioID, itestConfig(itestImage, runnerDir(t), "", "", ""))
	node := schema.Node{
		Name:    "net-1",
		Runtime: schema.RuntimeNetwork,
		Image: &schema.ImageSource{Build: &schema.ImageBuild{
			Dockerfile: "FROM debian:12-slim\nRUN apt-get update && apt-get install -y --no-install-recommends iproute2 iputils-ping && rm -rf /var/lib/apt/lists/*\n",
		}},
		NetworkDevice: device,
	}
	if err := m.Deploy(ctx, []schema.Node{node}, nil, nil, Layout{SpecDir: t.TempDir()}, quiet); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	t.Cleanup(func() {
		if err := m.Teardown(context.Background()); err != nil {
			t.Errorf("Teardown: %v", err)
		}
	})
	id, _ := m.ContainerID("net-1")

	return func(cmd string) string {
		t.Helper()
		_, out, err := cli.Exec(ctx, id, []string{"sh", "-c", cmd})
		if err != nil {
			t.Fatalf("exec %q: %v", cmd, err)
		}
		return strings.TrimSpace(out)
	}
}

// TestNetworkNodeKeepsManualChanges is a Tier-4 test for a network node's
// generated script: it applies the declared configuration to ports that
// appear after start, leaves an administrator's later changes in place, and
// configures a recreated port again as the new port it is.
//
// The ports are dummy interfaces created inside the node rather than wired
// links: they can join br0 and carry tc filters like a veth end, but have no
// peer, so they cannot close a layer-2 loop through the bridge.
func TestNetworkNodeKeepsManualChanges(t *testing.T) {
	sh := deployNetworkNode(t, &schema.NetworkDeviceConfig{
		Mode:      schema.NetworkModeSwitch,
		Vlans:     []schema.VlanRule{{Iface: "p3", Mode: "access", VlanIDs: []int{10}}},
		Mirrors:   []schema.MirrorRule{{From: "p1", To: "p2"}, {From: "p1", To: "p3"}},
		RateLimit: []schema.RateLimitRule{{Iface: "p1", Rate: "1mbit"}},
	})

	// port reports a port's bridge master ("-" for none) and whether it is
	// administratively up.
	port := func(name string) string {
		return sh(fmt.Sprintf(`m=$(basename "$(readlink /sys/class/net/%[1]s/master)" 2>/dev/null); ip -o link show dev %[1]s | grep -q '[<,]UP[,>]' && s=up || s=down; echo "${m:--} $s"`, name))
	}
	// prefs lists the tc filter prefs installed on p1's ingress.
	prefs := func() string {
		return sh(`tc filter show dev p1 ingress | grep -o 'pref [0-9]*' | sort -u | cut -d' ' -f2 | tr '\n' ' '`)
	}
	addPort := func(name string) { sh(fmt.Sprintf("ip link add %s type dummy", name)) }

	// Ports appear after the script started, as wired links do.
	for _, p := range []string{"p1", "p2", "p3"} {
		addPort(p)
	}
	waitUntil(t, "declared configuration on late ports", func() bool {
		return prefs() == "1 2 3" && port("p1") == "br0 up" && port("p2") == "br0 up" && port("p3") == "br0 up"
	})
	if vlan := sh("bridge vlan show dev p3"); !strings.Contains(vlan, "10 PVID") {
		t.Fatalf("p3 vlans = %q, want access vlan 10", vlan)
	}

	// An administrator isolates p2, unbridges p3 and drops one mirror.
	sh("ip link set p2 down && ip link set p3 nomaster && tc filter del dev p1 ingress pref 2")
	// The loops tick every second; several ticks must pass without a revert.
	time.Sleep(3 * time.Second)
	if got := port("p2"); got != "br0 down" {
		t.Errorf("p2 = %q after an administrator set it down, want it left down", got)
	}
	if got := port("p3"); got != "- up" {
		t.Errorf("p3 = %q after an administrator unbridged it, want it left out of br0", got)
	}
	if got := prefs(); got != "1 3" {
		t.Errorf("p1 prefs = %q after an administrator deleted pref 2, want it left deleted", got)
	}

	// A recreated port is a new port: only it gets the declared configuration.
	sh("ip link del p2")
	addPort("p2")
	waitUntil(t, "recreated p2 configured", func() bool { return port("p2") == "br0 up" })
	if got := port("p3"); got != "- up" {
		t.Errorf("p3 = %q after p2 was recreated, want the administrator's change kept", got)
	}
	if got := prefs(); got != "1 3" {
		t.Errorf("p1 prefs = %q after p2 was recreated, want pref 2 still deleted (p1 and p3 unchanged)", got)
	}

	// Recreating the mirrored port brings back every rule it carries.
	sh("ip link del p1")
	addPort("p1")
	waitUntil(t, "recreated p1 carries every declared rule", func() bool { return prefs() == "1 2 3" })
}

// TestNetworkNodeMirrorsEachDirection is a Tier-4 test for mirror
// directions: real packets received on and sent out of a mirrored port
// reach its destination according to the rule's direction.
//
// The node routes, so nothing is bridged. Each mirrored port pN is one end
// of a veth pair whose other end qN stays in the node; the destinations dN
// are dummies, whose tx counter counts the copies. A routing node's script
// does not bring ports up (a deploy's link wiring does), so the test does. A static neighbor on each
// sending side makes every ping a real frame on the wire with no ARP
// exchange in between, and no reply comes back to blur the count.
func TestNetworkNodeMirrorsEachDirection(t *testing.T) {
	sh := deployNetworkNode(t, &schema.NetworkDeviceConfig{
		Mode: schema.NetworkModeRouter,
		Mirrors: []schema.MirrorRule{
			{From: "p1", To: "d1", Direction: schema.MirrorBoth},
			{From: "p2", To: "d2", Direction: schema.MirrorIngress},
		},
	})
	for i := 1; i <= 2; i++ {
		sh(fmt.Sprintf(`ip link add d%[1]d type dummy && ip link add p%[1]d type veth peer name q%[1]d \
			&& ip link set d%[1]d up && ip link set p%[1]d up && ip link set q%[1]d up && ip addr add 10.77.%[1]d.1/24 dev p%[1]d && ip addr add 10.78.%[1]d.1/24 dev q%[1]d \
			&& ip neigh add 10.77.%[1]d.9 lladdr 02:00:00:00:00:09 dev p%[1]d && ip neigh add 10.78.%[1]d.9 lladdr 02:00:00:00:00:09 dev q%[1]d`, i))
	}
	for _, p := range []string{"p1", "p2"} {
		waitUntil(t, p+" mirror installed", func() bool {
			return strings.Contains(sh("tc filter show dev "+p+" ingress"), "mirred")
		})
	}

	const n = 200
	txCopies := func(dst string) int {
		v, err := strconv.Atoi(sh("cat /sys/class/net/" + dst + "/statistics/tx_packets"))
		if err != nil {
			t.Fatalf("read %s tx counter: %v", dst, err)
		}
		return v
	}
	before1, before2 := txCopies("d1"), txCopies("d2")
	for i := 1; i <= 2; i++ {
		// Received on pN: sent from its peer qN. Sent out of pN: from pN itself.
		sh(fmt.Sprintf("ping -q -I q%[1]d -c %[2]d -i 0.002 -W 1 10.78.%[1]d.9; ping -q -I p%[1]d -c %[2]d -i 0.002 -W 1 10.77.%[1]d.9; true", i, n))
	}
	got1, got2 := txCopies("d1")-before1, txCopies("d2")-before2

	// The margin absorbs the few control frames a fresh link sends.
	if got1 < 2*n || got1 > 2*n+n/4 {
		t.Errorf("both-direction mirror copied %d packets, want about %d (%d received + %d sent)", got1, 2*n, n, n)
	}
	if got2 < n || got2 > n+n/4 {
		t.Errorf("ingress mirror copied %d packets, want about %d (received only, not the %d sent)", got2, n, n)
	}
}
