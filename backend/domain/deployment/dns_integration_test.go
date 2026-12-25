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

// TestDNSNodeServesItsZone is a Tier-4 test for the dns runtime: a dns node
// runs the generated dnsmasq, and a consumer whose resolver is that node
// resolves the zone's record, gets NXDOMAIN for any other name, and leaves
// its query in the dns node's log -- the defender's view. It also checks
// dnsmasq dropped to an unprivileged user with the SETUID/SETGID pair its
// profile grants.
//
// A resolver naming the dns node resolves through the node's link address,
// and wiring links needs root; the consumer here names the server by its
// address on the scenario network instead, which is only known once it runs,
// so the consumer is deployed against a placeholder and then redeployed.
//
// Needs Docker and network access to build the dns image (debian + dnsmasq),
// not root. It skips when Docker is unavailable.
func TestDNSNodeServesItsZone(t *testing.T) {
	cli, err := docker.New(2 * time.Second)
	if err != nil {
		t.Skipf("docker unavailable: %v", err)
	}
	defer func() { _ = cli.Close() }()

	ctx := context.Background()
	if _, _, err := cli.ServerInfo(ctx); err != nil {
		t.Skipf("docker daemon unreachable: %v", err)
	}

	scenarioID := fmt.Sprintf("dnsnode%d", time.Now().UnixNano())
	defer func() {
		if _, err := cli.RemoveByLabels(context.Background(), map[string]string{docker.HomeLabel: itestHome, docker.ScenarioLabel: scenarioID}); err != nil {
			t.Errorf("final sweep: %v", err)
		}
	}()

	cfg := itestConfig(itestImage, runnerDir(t), "", "", "")
	cfg.DNSBlackhole = netip.MustParseAddr("192.0.2.1")
	m := NewManager(cli, scenarioID, cfg)

	const record, recordAddr = "scada.plant.local", "10.0.3.2"
	consumer := schema.Node{
		Name:     "hmi",
		Runtime:  schema.RuntimeImage,
		Image:    &schema.ImageSource{Ref: "alpine:3.20"},
		Cmd:      []string{"sleep", "300"},
		Resolver: "192.0.2.53",
	}
	nodes := []schema.Node{
		{
			Name:    "dns-1",
			Runtime: schema.RuntimeDNS,
			Image: &schema.ImageSource{Build: &schema.ImageBuild{
				Dockerfile: "FROM debian:12-slim\nRUN apt-get update && apt-get install -y --no-install-recommends dnsmasq && rm -rf /var/lib/apt/lists/*\n",
			}},
			DNS: &schema.DNSConfig{Records: map[string]string{record: recordAddr}},
		},
		consumer,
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

	consumer.Resolver = containerIP(ctx, t, cli, m, "dns-1")
	nodes[1] = consumer
	if _, err := m.RedeployNode(ctx, consumer, nodes, nil, nil, layout); err != nil {
		t.Fatalf("RedeployNode consumer: %v", err)
	}
	consumerID, _ := m.ContainerID("hmi")
	dnsID, _ := m.ContainerID("dns-1")

	// lookup runs nslookup from the consumer through its resolv.conf.
	lookup := func(name string) string {
		_, out, err := cli.Exec(ctx, consumerID, []string{"timeout", "5", "nslookup", name})
		if err != nil {
			t.Fatalf("exec nslookup %s: %v", name, err)
		}
		return out
	}

	var answer string
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if answer = lookup(record); strings.Contains(answer, recordAddr) {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if !strings.Contains(answer, recordAddr) {
		t.Fatalf("nslookup %s = %q, want %s\ndns logs:\n%s", record, answer, recordAddr, logsOf(ctx, m, dnsID))
	}
	if out := lookup("github.com"); !strings.Contains(out, "NXDOMAIN") {
		t.Errorf("nslookup github.com = %q, want NXDOMAIN from a closed zone", out)
	}
	if logs := logsOf(ctx, m, dnsID); !strings.Contains(logs, "query[A] "+record) {
		t.Errorf("dns logs = %q, want the consumer's query logged", logs)
	}
	_, status, err := cli.Exec(ctx, dnsID, []string{"grep", "^Uid:", "/proc/1/status"})
	if err != nil || strings.Contains(status, "\t0\t") {
		t.Errorf("dnsmasq Uid line = %q, %v, want a non-root user", status, err)
	}
}
