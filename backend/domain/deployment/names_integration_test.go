//go:build integration

package deployment

import (
	"context"
	"net"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"heracles/backend/adapters/docker"
	"heracles/backend/adapters/netlink"
	"heracles/backend/domain/medium/ethernet"
	"heracles/backend/schema"
)

// TestNameResolutionFollowsEgressMode is a Tier-4 test for the DNS side
// channel: Docker's embedded resolver forwards a node's lookups from the
// host's network namespace, past every egress rule, so without the blackhole
// a node with no egress could still resolve (and exfiltrate through) any
// internet name. It deploys one node per egress mode, plus a node whose
// resolver is the scenario's own dns node, through the real docker client,
// and checks from inside each container, in two subtests over the one deploy:
//
//   - "public names follow egress mode": none does not resolve an internet
//     name; allowlist maps its allowed name, in /etc/hosts, to the very
//     address the deploy pinned (the one its firewall rule would carry) and
//     resolves no other name; internet resolves as usual. These lookups go
//     through the host's own DNS, so the subtest is skipped as a whole when
//     the host cannot resolve the name itself: a non-answer would then prove
//     nothing. Each lookup is tried a few times because a flaky host
//     resolver (WSL's alternates answers) must neither fake a pass nor a
//     failure.
//   - "configured resolver answers the queries": the node whose `resolver`
//     names the dns node gets its answer for the same name from that server, over the link
//     between them, and the answer is the one record the dns node carries,
//     a TEST-NET-3 address no public resolver hands out -- so it can only
//     have come from the configured resolver. The link is wired here with
//     netlink, which is why this subtest alone needs root.
//
// The pin for the allowlist comes from a fixed-answer resolver, so the
// /etc/hosts check does not depend on the host's DNS either. Needs Docker
// and a daemon that can build the dns node's packages image (apt); the
// first subtest additionally needs outbound DNS on the host, the second
// root. It skips when Docker is unavailable.
func TestNameResolutionFollowsEgressMode(t *testing.T) {
	cli, err := docker.New(2 * time.Second)
	if err != nil {
		t.Skipf("docker unavailable: %v", err)
	}
	defer func() { _ = cli.Close() }()

	ctx := context.Background()
	if _, _, err := cli.ServerInfo(ctx); err != nil {
		t.Skipf("docker daemon unreachable: %v", err)
	}
	const allowed, other = "github.com", "huggingface.co"
	const attempts = 3
	// The dns node's one record, and the link the custom node reaches it over.
	const dnsAnswer = "203.0.113.77"
	const resolverAddr, customAddr = "10.99.0.1", "10.99.0.2"

	// One suffix for the scenario and for the dns node: the node's derived
	// image is tagged with the node's name, so a per-run name keeps that
	// image this run's own (see claimDerivedImage).
	suffix := strconv.FormatInt(time.Now().UnixNano(), 10)
	scenarioID := "dns" + suffix
	defer func() {
		if _, err := cli.RemoveByLabels(context.Background(), map[string]string{docker.HomeLabel: itestHome, docker.ScenarioLabel: scenarioID}); err != nil {
			t.Errorf("final sweep: %v", err)
		}
	}()

	node := func(name string, egress *schema.Egress) schema.Node {
		return schema.Node{
			Name:    name,
			Runtime: schema.RuntimeImage,
			Image:   &schema.ImageSource{Ref: "alpine:3.20"},
			Cmd:     []string{"sleep", "300"},
			Egress:  egress,
		}
	}
	dnsNode := schema.Node{
		Name:    "dns" + suffix,
		Runtime: schema.RuntimeDNS,
		Image:   &schema.ImageSource{Packages: &schema.ImagePackages{Base: "debian:12-slim", Apt: []string{"dnsmasq"}}},
		DNS:     &schema.DNSConfig{Records: map[string]string{allowed: dnsAnswer}},
	}
	var w wiring
	w.link(end{node: "custom", iface: "eth1", address: customAddr + "/24"}, end{node: dnsNode.Name, iface: "eth1", address: resolverAddr + "/24"})
	nodes := w.addressed([]schema.Node{
		node("none", &schema.Egress{Mode: schema.EgressNone}),
		node("allow", &schema.Egress{Mode: schema.EgressAllowlist, Allow: []string{allowed + ":443"}}),
		node("internet", &schema.Egress{Mode: schema.EgressInternet}),
		node("custom", &schema.Egress{Mode: schema.EgressInternet}),
		dnsNode,
	})
	nodes[3].Resolver = dnsNode.Name
	links := w.links

	cfg := itestConfig(itestImage, runnerDir(t), "", "", "")
	const pinned = "203.0.113.9"
	cfg.Resolver = &fakeResolver{answers: []string{pinned}}
	cfg.DNSBlackhole = netip.MustParseAddr("192.0.2.1")
	m := NewManager(cli, scenarioID, cfg)
	// The dns node's derived image: removed afterwards only if this run built
	// it, without force (claimDerivedImage), after the containers using it are
	// gone (defers run last to first, so this one runs after Teardown).
	derivedRef, _, err := m.imagePlan(dnsNode)
	if err != nil {
		t.Fatalf("imagePlan: %v", err)
	}
	releaseImage, err := claimDerivedImage(ctx, cli, derivedRef)
	if err != nil {
		t.Fatalf("claimDerivedImage: %v", err)
	}
	defer func() {
		if err := releaseImage(); err != nil {
			t.Errorf("derived image cleanup: %v", err)
		}
	}()
	if err := m.Deploy(ctx, nodes, links, nil, Layout{SpecDir: t.TempDir()}, quiet); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	defer func() {
		if err := m.Teardown(context.Background()); err != nil {
			t.Errorf("Teardown: %v", err)
		}
	}()

	// lookup reports whether any of a few nslookups of name from inside node
	// succeeds, and the last output; busybox's nslookup has no timeout flag,
	// so the blackhole's silence is bounded here.
	lookup := func(t *testing.T, nodeName, name string) (bool, string) {
		t.Helper()
		id, ok := m.ContainerID(nodeName)
		if !ok {
			t.Fatalf("no container for node %q", nodeName)
		}
		var out string
		for range attempts {
			code, output, err := cli.Exec(ctx, id, []string{"timeout", "5", "nslookup", name})
			if err != nil {
				t.Fatalf("exec nslookup in %q: %v", nodeName, err)
			}
			out = output
			if code == 0 {
				return true, out
			}
		}
		return false, out
	}

	t.Run("public names follow egress mode", func(t *testing.T) {
		hostResolves := false
		for range attempts {
			if _, err := net.DefaultResolver.LookupIP(ctx, "ip4", allowed); err == nil {
				hostResolves = true
				break
			}
		}
		if !hostResolves {
			t.Skipf("host cannot resolve %s, so whether a node can proves nothing", allowed)
		}

		if ok, _ := lookup(t, "none", allowed); ok {
			t.Errorf("node with egress none resolved %s through Docker's resolver", allowed)
		}
		if ok, _ := lookup(t, "allow", other); ok {
			t.Errorf("allowlist node resolved %s, which its allowlist does not name", other)
		}
		if ok, out := lookup(t, "internet", allowed); !ok {
			t.Errorf("node with egress internet could not resolve %s: %q", allowed, out)
		}

		id, _ := m.ContainerID("allow")
		_, hosts, err := cli.Exec(ctx, id, []string{"cat", "/etc/hosts"})
		if err != nil {
			t.Fatalf("exec cat /etc/hosts: %v", err)
		}
		if !strings.Contains(hosts, pinned+"\t"+allowed) {
			t.Errorf("/etc/hosts = %q, want an entry %s -> pinned %s", hosts, allowed, pinned)
		}
	})

	t.Run("configured resolver answers the queries", func(t *testing.T) {
		if os.Geteuid() != 0 {
			t.Skip("wiring the link to the dns node needs root (netlink)")
		}
		netnsByNode, err := m.RunningNamespaces(ctx, []string{"custom", dnsNode.Name})
		if err != nil {
			t.Fatalf("RunningNamespaces: %v", err)
		}
		ethernetMgr := ethernet.NewManager(netlink.New(1000), links, nodes, nil, nil)
		if faults := ethernetMgr.Attach(t.Context(), netnsByNode, quiet); len(faults) != 0 {
			t.Fatalf("wire link: %v", faults)
		}
		defer func() {
			if err := ethernetMgr.Teardown(t.Context()); err != nil {
				t.Errorf("Teardown link: %v", err)
			}
		}()

		// dnsmasq binds the wildcard address, so it serves the link as soon
		// as it is wired; the deadline covers its startup.
		var last string
		deadline := time.Now().Add(30 * time.Second)
		for time.Now().Before(deadline) {
			ok, out := lookup(t, "custom", allowed)
			last = out
			if ok && strings.Contains(out, "Server:\t\t"+resolverAddr) && strings.Contains(out, dnsAnswer) {
				return
			}
			time.Sleep(2 * time.Second)
		}
		t.Fatalf("nslookup %s from the node with resolver %s answered %q, want %s from server %s", allowed, dnsNode.Name, last, dnsAnswer, resolverAddr)
	})
}
