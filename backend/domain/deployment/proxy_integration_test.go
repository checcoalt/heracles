//go:build integration

package deployment

import (
	"context"
	"fmt"
	"net/netip"
	"strings"
	"testing"
	"time"

	"heracles/backend/adapters/docker"
	"heracles/backend/schema"
)

// TestProxyForwardsToUpstream is a Tier-4 test for the proxy runtime: a
// stand-in upstream service answers on port 80, a proxy node forwards its own
// port 80 to it, and a consumer reads the upstream's reply through the proxy.
// Port 80 is below 1024 on purpose: the proxy holds no capability, and the
// bind must still succeed.
//
// Docker isolates one bridge network from another, so the stand-in lives on
// the proxy's own scenario network; its address is only known once it runs,
// so the proxy is first deployed against a placeholder and then redeployed
// against the real address -- which also exercises RedeployNode re-staging a
// proxy's script.
//
// Needs Docker and network access to build the proxy image (alpine + socat),
// not root: no link and no nftables rule is involved. It skips when Docker is
// unavailable.
func TestProxyForwardsToUpstream(t *testing.T) {
	cli, err := docker.New(2 * time.Second)
	if err != nil {
		t.Skipf("docker unavailable: %v", err)
	}
	defer func() { _ = cli.Close() }()

	ctx := context.Background()
	if _, _, err := cli.ServerInfo(ctx); err != nil {
		t.Skipf("docker daemon unreachable: %v", err)
	}

	scenarioID := fmt.Sprintf("proxy%d", time.Now().UnixNano())
	defer func() {
		if _, err := cli.RemoveByLabels(context.Background(), map[string]string{docker.HomeLabel: itestHome, docker.ScenarioLabel: scenarioID}); err != nil {
			t.Errorf("final sweep: %v", err)
		}
	}()

	cfg := itestConfig(itestImage, runnerDir(t), "", "", "")
	cfg.DNSBlackhole = netip.MustParseAddr("192.0.2.1")
	m := NewManager(cli, scenarioID, cfg)

	const reply = "hello-from-upstream"
	gateway := schema.Node{
		Name:    "gateway",
		Runtime: schema.RuntimeProxy,
		Image: &schema.ImageSource{Build: &schema.ImageBuild{
			Dockerfile: "FROM alpine:3.20\nRUN apk add --no-cache socat\n",
		}},
		Proxy: &schema.ProxyConfig{Upstream: "192.0.2.10", Ports: []int{80}},
	}
	nodes := []schema.Node{
		{
			Name:    "service",
			Runtime: schema.RuntimeImage,
			Image:   &schema.ImageSource{Ref: "alpine:3.20"},
			Cmd:     []string{"sh", "-c", "while true; do echo " + reply + " | nc -l -p 80; done"},
		},
		gateway,
		{
			Name:    "consumer",
			Runtime: schema.RuntimeImage,
			Image:   &schema.ImageSource{Ref: "alpine:3.20"},
			Cmd:     []string{"sleep", "300"},
		},
	}
	layout := Layout{SpecDir: t.TempDir()}
	openNetwork(t, m)
	if err := m.Deploy(ctx, nodes, nil, nil, layout, quiet); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	defer func() {
		if err := m.Teardown(context.Background()); err != nil {
			t.Errorf("Teardown: %v", err)
		}
	}()

	gateway.Proxy = &schema.ProxyConfig{Upstream: containerIP(ctx, t, cli, m, "service"), Ports: []int{80}}
	nodes[1] = gateway
	if _, err := m.RedeployNode(ctx, gateway, nodes, nil, nil, layout); err != nil {
		t.Fatalf("RedeployNode gateway: %v", err)
	}
	gatewayIP := containerIP(ctx, t, cli, m, "gateway")
	consumerID, _ := m.ContainerID("consumer")

	var last string
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		_, out, err := cli.Exec(ctx, consumerID, []string{"sh", "-c", "nc -w 3 " + gatewayIP + " 80 </dev/null"})
		last = out
		if err == nil && strings.Contains(out, reply) {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	gatewayID, _ := m.ContainerID("gateway")
	t.Fatalf("consumer read %q through the proxy, want %q\nproxy logs:\n%s", last, reply, logsOf(ctx, m, gatewayID))
}

// containerIP returns node's address on its scenario network.
func containerIP(ctx context.Context, t *testing.T, cli *docker.Client, m *Manager, node string) string {
	t.Helper()
	id, ok := m.ContainerID(node)
	if !ok {
		t.Fatalf("no container for node %q", node)
	}
	state, err := cli.Inspect(ctx, id)
	if err != nil || state.IP == "" {
		t.Fatalf("inspect %q: ip %q, err %v", node, state.IP, err)
	}
	return state.IP
}
