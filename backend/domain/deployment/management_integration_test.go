//go:build integration

package deployment

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"heracles/backend/adapters/docker"
	"heracles/backend/adapters/netlink"
	"heracles/backend/adapters/nftables"
	"heracles/backend/schema"
)

// itestBoundary builds the production EgressRules over the real host, or, when
// the test does not run as root and cannot program it, rules that do nothing;
// enforced tells the two apart.
func itestBoundary(t *testing.T) (rules EgressRules, enforced bool) {
	t.Helper()
	if os.Geteuid() != 0 {
		return &fakeEgressRules{}, false
	}
	client, err := nftables.New(itestHome)
	if err != nil {
		t.Fatalf("nftables: %v", err)
	}
	return HostBoundary{Client: client, Ports: netlink.New(1000)}, true
}

// openNetwork creates the scenario network m would, but one whose containers
// reach each other, for a test that has no root to wire links with: the deploy
// adopts it.
func openNetwork(t *testing.T, m *Manager) {
	t.Helper()
	args := []string{"network", "create", "--label", docker.HomeLabel + "=" + itestHome}
	if out, err := exec.CommandContext(t.Context(), "docker", append(args, m.networkName())...).CombinedOutput(); err != nil {
		t.Fatalf("docker network create: %v: %s", err, out)
	}
}

// TestManagementNetworkIsolatesNodes is a Tier-4 test for the management
// network boundary. Two nodes, both with internet egress and no scenario link
// between them, are deployed through the real docker client; "server" answers
// on a TCP port. Over the one deploy:
//
//   - "backend reaches every node": the host connects to the server over the
//     management network. Needs Docker only.
//   - "nodes do not reach each other": the client cannot connect to the server
//     on its management address, although its egress is internet. Needs Docker
//     only: the network itself lets no packet pass between its containers.
//   - "isolation survives a restart": after Manager.Restart gives the server a
//     new management port, the host reaches it again and the client still does
//     not, with the port isolated. Needs root.
func TestManagementNetworkIsolatesNodes(t *testing.T) {
	cli, err := docker.New(2 * time.Second)
	if err != nil {
		t.Skipf("docker unavailable: %v", err)
	}
	defer func() { _ = cli.Close() }()
	ctx := context.Background()
	if _, _, err := cli.ServerInfo(ctx); err != nil {
		t.Skipf("docker daemon unreachable: %v", err)
	}

	scenarioID := fmt.Sprintf("mgmt%d", time.Now().UnixNano())
	defer func() {
		if _, err := cli.RemoveByLabels(context.Background(), map[string]string{docker.HomeLabel: itestHome, docker.ScenarioLabel: scenarioID}); err != nil {
			t.Errorf("final sweep: %v", err)
		}
	}()

	cfg := itestConfig(itestImage, runnerDir(t), "", "", "")
	var enforced bool
	cfg.Egress, enforced = itestBoundary(t)
	m := NewManager(cli, scenarioID, cfg)

	const port = 8080
	internet := &schema.Egress{Mode: schema.EgressInternet}
	nodes := []schema.Node{
		{
			Name: "server", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "alpine:3.20"}, Egress: internet,
			Cmd: []string{"sh", "-c", fmt.Sprintf("while true; do echo pong | nc -l -p %d; done", port)},
		},
		{
			Name: "client", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "alpine:3.20"}, Egress: internet,
			Cmd: []string{"sleep", "300"},
		},
	}
	if err := m.Deploy(ctx, nodes, nil, nil, Layout{SpecDir: t.TempDir()}, quiet); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	defer func() {
		if err := m.Teardown(context.Background()); err != nil {
			t.Errorf("Teardown: %v", err)
		}
	}()
	serverID, _ := m.ContainerID("server")
	clientID, _ := m.ContainerID("client")

	// serverAddr reads the server's current management address: a restart
	// may hand it a different one.
	serverAddr := func(t *testing.T) string {
		t.Helper()
		state, err := cli.Inspect(ctx, serverID)
		if err != nil || state.IP == "" {
			t.Fatalf("inspect server: ip %q, err %v", state.IP, err)
		}
		return net.JoinHostPort(state.IP, strconv.Itoa(port))
	}
	hostReaches := func(t *testing.T) {
		t.Helper()
		addr := serverAddr(t)
		waitUntil(t, "host reaches server at "+addr, func() bool { return hostGets(ctx, addr) == "pong" })
	}
	clientDoesNotReach := func(t *testing.T) {
		t.Helper()
		host, p, _ := net.SplitHostPort(serverAddr(t))
		_, out, _ := cli.Exec(ctx, clientID, []string{"sh", "-c", fmt.Sprintf("nc -w 3 %s %s </dev/null", host, p)})
		if strings.Contains(out, "pong") {
			t.Fatalf("client reached the server over the management network")
		}
	}

	t.Run("backend reaches every node", hostReaches)

	t.Run("nodes do not reach each other", clientDoesNotReach)

	t.Run("isolation survives a restart", func(t *testing.T) {
		if !enforced {
			t.Skip("programming the management boundary needs root")
		}
		id, _ := m.ContainerID("server")
		if _, err := m.Restart(ctx, "server", id, nodes); err != nil {
			t.Fatalf("Restart: %v", err)
		}
		hostReaches(t)
		clientDoesNotReach(t)
	})
}

// hostGets dials addr from the host and returns the first line it answers,
// or "" when it cannot connect.
func hostGets(ctx context.Context, addr string) string {
	conn, err := (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "tcp4", addr)
	if err != nil {
		return ""
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetReadDeadline(time.Now().Add(time.Second))
	line, _ := bufio.NewReader(conn).ReadString('\n')
	return strings.TrimSpace(line)
}
