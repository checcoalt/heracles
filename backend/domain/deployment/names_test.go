package deployment

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"heracles/backend/adapters/docker"
	"heracles/backend/adapters/nftables"
	"heracles/backend/schema"
	"heracles/backend/schema/render"
)

// fakeResolver answers every lookup with the next address in answers
// (repeating the last one), so a test can tell a second lookup of the same
// name from a reuse of the first answer.
type fakeResolver struct {
	answers []string
	err     error
	lookups []string
}

func (f *fakeResolver) LookupIP(_ context.Context, _, host string) ([]net.IP, error) {
	f.lookups = append(f.lookups, host)
	if f.err != nil {
		return nil, f.err
	}
	i := min(len(f.lookups)-1, len(f.answers)-1)
	return []net.IP{net.ParseIP(f.answers[i])}, nil
}

var testBlackhole = netip.MustParseAddr("192.0.2.1")

// namesManager builds a Manager wired with egress rules, the given resolver
// and the test blackhole, the shape production runs with.
func namesManager(dep *fakeDeployer, egress *fakeEgressRules, resolver HostResolver) *Manager {
	cfg := testManagerConfig()
	cfg.Egress = egress
	cfg.Resolver = resolver
	cfg.DNSBlackhole = testBlackhole
	return NewManager(dep, testScenarioID, cfg)
}

// imageNode is a plain image node with the given egress.
func imageNode(name string, egress *schema.Egress) schema.Node {
	return schema.Node{Name: name, Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "img"}, Egress: egress}
}

// specNamed returns the deployed spec for node name.
func specNamed(t *testing.T, dep *fakeDeployer, name string) docker.ContainerSpec {
	t.Helper()
	for _, s := range dep.deployed {
		if s.Hostname == name {
			return s
		}
	}
	t.Fatalf("no deployed spec for node %q", name)
	return docker.ContainerSpec{}
}

// TestDeployPinsOneAddressForFirewallAndHosts checks a hostname is looked up
// once per deploy, even when named by several entries, and that the one
// answer reaches both the nftables rule and the node's /etc/hosts -- the
// agreement a name behind a rotating CDN would otherwise break. Address and
// CIDR entries pass through to the rule as authored, with no lookup and no
// /etc/hosts entry.
func TestDeployPinsOneAddressForFirewallAndHosts(t *testing.T) {
	dep, egress := &fakeDeployer{}, &fakeEgressRules{}
	resolver := &fakeResolver{answers: []string{"203.0.113.1", "203.0.113.2"}}
	m := namesManager(dep, egress, resolver)
	gw := imageNode("gw1", &schema.Egress{Mode: schema.EgressAllowlist,
		Allow: []string{"api.example.com:443", "api.example.com:80", "10.1.2.3:22", "10.0.5.0/24:8883"}})
	if err := m.Deploy(context.Background(), []schema.Node{gw}, nil, nil, Layout{}, nil); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	if !reflect.DeepEqual(resolver.lookups, []string{"api.example.com"}) {
		t.Fatalf("lookups = %v, want exactly one lookup of api.example.com", resolver.lookups)
	}
	wantAllow := egressRule(t, nftables.EgressAllowlist, []string{"203.0.113.1:443", "203.0.113.1:80", "10.1.2.3:22", "10.0.5.0/24:8883"}, nil).Allow
	if len(egress.appliedNodes) != 1 || !reflect.DeepEqual(egress.appliedNodes[0].Allow, wantAllow) {
		t.Fatalf("appliedNodes = %+v, want Allow %v", egress.appliedNodes, wantAllow)
	}
	spec := specNamed(t, dep, "gw1")
	if !reflect.DeepEqual(spec.ExtraHosts, []string{"api.example.com:203.0.113.1"}) {
		t.Errorf("ExtraHosts = %v, want [api.example.com:203.0.113.1]", spec.ExtraHosts)
	}
	if !reflect.DeepEqual(spec.DNS, []netip.Addr{testBlackhole}) {
		t.Errorf("DNS = %v, want [%v]", spec.DNS, testBlackhole)
	}
}

// TestDeployNameResolutionByEgressMode checks the DNS posture follows the
// egress mode alone: only a node allowed the internet keeps Docker's own
// upstream; every other node, including one with no egress authored, gets
// the blackhole and no extra hosts.
func TestDeployNameResolutionByEgressMode(t *testing.T) {
	dep := &fakeDeployer{}
	m := namesManager(dep, &fakeEgressRules{}, &fakeResolver{})
	nodes := []schema.Node{
		imageNode("unset", nil),
		imageNode("none", &schema.Egress{Mode: schema.EgressNone}),
		imageNode("internet", &schema.Egress{Mode: schema.EgressInternet}),
	}
	if err := m.Deploy(context.Background(), nodes, nil, nil, Layout{}, nil); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	for _, name := range []string{"unset", "none"} {
		spec := specNamed(t, dep, name)
		if !reflect.DeepEqual(spec.DNS, []netip.Addr{testBlackhole}) || spec.ExtraHosts != nil {
			t.Errorf("node %q: DNS = %v, ExtraHosts = %v, want [%v] and none", name, spec.DNS, spec.ExtraHosts, testBlackhole)
		}
	}
	if spec := specNamed(t, dep, "internet"); spec.DNS != nil || spec.ExtraHosts != nil {
		t.Errorf("internet node: DNS = %v, ExtraHosts = %v, want both nil", spec.DNS, spec.ExtraHosts)
	}
}

// TestDeployWithoutBlackholeKeepsDockerDNS checks a Manager configured with
// no blackhole (the zero address) leaves the DNS upstream untouched.
func TestDeployWithoutBlackholeKeepsDockerDNS(t *testing.T) {
	dep := &fakeDeployer{}
	m := testManager(dep)
	if err := m.Deploy(context.Background(), sampleNodes, nil, nil, Layout{}, nil); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	for _, spec := range dep.deployed {
		if spec.DNS != nil {
			t.Errorf("node %q: DNS = %v, want nil", spec.Hostname, spec.DNS)
		}
	}
}

// TestDeployUnresolvableHostStartsNothing checks a name that cannot be
// resolved fails the deploy before its network or any container exists.
func TestDeployUnresolvableHostStartsNothing(t *testing.T) {
	cases := map[string]HostResolver{
		"lookup error": &fakeResolver{err: errors.New("no such host")},
		"only ipv6":    &fakeResolver{answers: []string{"2001:db8::1"}},
		"no resolver":  nil,
	}
	for name, resolver := range cases {
		t.Run(name, func(t *testing.T) {
			dep := &fakeDeployer{}
			m := namesManager(dep, &fakeEgressRules{}, resolver)
			node := imageNode("gw1", &schema.Egress{Mode: schema.EgressAllowlist, Allow: []string{"api.example.com:443"}})
			if err := m.Deploy(context.Background(), []schema.Node{node}, nil, nil, Layout{}, nil); err == nil {
				t.Fatal("expected an error for an unresolvable allow host")
			}
			if m.networkID != "" || len(dep.deployed) != 0 {
				t.Fatalf("networkID = %q, deployed = %v, want nothing created", m.networkID, dep.deployed)
			}
		})
	}
}

// TestRedeployNodeReusesPinnedAddress checks a redeploy keeps the address the
// deploy pinned instead of looking the name up again, and still resolves a
// name the redeployed definition newly adds.
func TestRedeployNodeReusesPinnedAddress(t *testing.T) {
	dep, egress := &fakeDeployer{}, &fakeEgressRules{}
	resolver := &fakeResolver{answers: []string{"203.0.113.1", "203.0.113.2"}}
	m := namesManager(dep, egress, resolver)
	gw := imageNode("gw1", &schema.Egress{Mode: schema.EgressAllowlist, Allow: []string{"api.example.com:443"}})
	if err := m.Deploy(context.Background(), []schema.Node{gw}, nil, nil, Layout{}, nil); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	gw.Egress.Allow = []string{"api.example.com:443", "hub.example.com:443"}
	if _, err := m.RedeployNode(context.Background(), gw, []schema.Node{gw}, nil, nil, Layout{}); err != nil {
		t.Fatalf("RedeployNode() = %v", err)
	}
	if !reflect.DeepEqual(resolver.lookups, []string{"api.example.com", "hub.example.com"}) {
		t.Fatalf("lookups = %v, want api.example.com once, then only the new name", resolver.lookups)
	}
	want := egressRule(t, nftables.EgressAllowlist, []string{"203.0.113.1:443", "203.0.113.2:443"}, nil).Allow
	if !reflect.DeepEqual(egress.appliedNodes[0].Allow, want) {
		t.Fatalf("Allow = %v, want %v", egress.appliedNodes[0].Allow, want)
	}
}

// TestRedeployNodeUnresolvableHost checks a redeploy whose new definition
// names an unresolvable host fails before touching the running container.
func TestRedeployNodeUnresolvableHost(t *testing.T) {
	dep := &fakeDeployer{}
	resolver := &fakeResolver{answers: []string{"203.0.113.1"}}
	m := namesManager(dep, &fakeEgressRules{}, resolver)
	gw := imageNode("gw1", &schema.Egress{Mode: schema.EgressNone})
	if err := m.Deploy(context.Background(), []schema.Node{gw}, nil, nil, Layout{}, nil); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	resolver.err = errors.New("no such host")
	gw.Egress = &schema.Egress{Mode: schema.EgressAllowlist, Allow: []string{"api.example.com:443"}}
	if _, err := m.RedeployNode(context.Background(), gw, []schema.Node{gw}, nil, nil, Layout{}); err == nil {
		t.Fatal("expected an error for an unresolvable allow host")
	}
	if len(dep.removed) != 0 {
		t.Fatalf("removed = %v, want the running container left alone", dep.removed)
	}
}

// TestTeardownForgetsPinnedAddresses checks a teardown drops the pins, so the
// next deploy resolves afresh rather than reusing a stale answer.
func TestTeardownForgetsPinnedAddresses(t *testing.T) {
	dep := &fakeDeployer{}
	m := namesManager(dep, &fakeEgressRules{}, &fakeResolver{answers: []string{"203.0.113.1"}})
	gw := imageNode("gw1", &schema.Egress{Mode: schema.EgressAllowlist, Allow: []string{"api.example.com:443"}})
	if err := m.Deploy(context.Background(), []schema.Node{gw}, nil, nil, Layout{}, nil); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	if err := m.Teardown(context.Background()); err != nil {
		t.Fatalf("Teardown() = %v", err)
	}
	if m.pinned != nil {
		t.Fatalf("pinned = %v, want cleared", m.pinned)
	}
}

// TestUnpinnedHostIsAnError checks the two readers of the pins refuse a name
// no deploy resolved, instead of silently falling back to the bare name.
func TestUnpinnedHostIsAnError(t *testing.T) {
	m := testManager(&fakeDeployer{})
	if _, err := m.resolvedAllow([]string{"api.example.com:443"}); err == nil {
		t.Error("resolvedAllow: expected an error for an unpinned host")
	}
	node := imageNode("gw1", &schema.Egress{Mode: schema.EgressAllowlist, Allow: []string{"api.example.com:443"}})
	if _, _, err := m.nameResolution(node); err == nil {
		t.Error("nameResolution: expected an error for an unpinned host")
	}
}

// TestAllowlistHosts checks only distinct names are returned: address
// literals and CIDRs need no lookup, and a name repeated across ports is
// looked up once.
func TestAllowlistHosts(t *testing.T) {
	node := imageNode("gw1", &schema.Egress{Mode: schema.EgressAllowlist,
		Allow: []string{"a.example.com:443", "10.0.0.5:22", "10.0.0.0/8:80", "a.example.com:80", "b.example.com:443"}})
	if got, want := (&Manager{}).allowlistHosts(node), []string{"a.example.com", "b.example.com"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("allowlistHosts() = %v, want %v", got, want)
	}
	if got := (&Manager{}).allowlistHosts(imageNode("n", &schema.Egress{Mode: schema.EgressInternet})); got != nil {
		t.Fatalf("allowlistHosts(internet) = %v, want nil", got)
	}
}

// TestDeployMountsResolverResolvConf checks a node with a resolver gets a
// generated resolv.conf naming it, mounted over Docker's own, and a node
// without one keeps Docker's file.
func TestDeployMountsResolverResolvConf(t *testing.T) {
	dep := &fakeDeployer{}
	m := namesManager(dep, &fakeEgressRules{}, &fakeResolver{})
	specDir := t.TempDir()
	withResolver := imageNode("orchestrator", nil)
	withResolver.Resolver = "1.1.1.1"
	nodes := []schema.Node{withResolver, imageNode("plain", nil)}
	if err := m.Deploy(context.Background(), nodes, nil, nil, Layout{SpecDir: specDir}, nil); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	hostPath := filepath.Join(specDir, "orchestrator.resolv.conf")
	if binds := specNamed(t, dep, "orchestrator").Binds; !slices.Contains(binds, hostPath+":/etc/resolv.conf") {
		t.Errorf("Binds = %v, want %s mounted over /etc/resolv.conf", binds, hostPath)
	}
	content, err := os.ReadFile(hostPath)
	if err != nil {
		t.Fatalf("read resolv.conf: %v", err)
	}
	if string(content) != "nameserver 1.1.1.1\n" {
		t.Errorf("resolv.conf = %q, want %q", content, "nameserver 1.1.1.1\n")
	}
	for _, b := range specNamed(t, dep, "plain").Binds {
		if strings.HasSuffix(b, ":/etc/resolv.conf") {
			t.Errorf("node without resolver got bind %q", b)
		}
	}
}

// TestDeployResolverWriteFailure checks a resolv.conf that cannot be written
// fails the deploy instead of starting the node on Docker's resolver.
func TestDeployResolverWriteFailure(t *testing.T) {
	dep := &fakeDeployer{}
	m := namesManager(dep, &fakeEgressRules{}, &fakeResolver{})
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatalf("write blocker: %v", err)
	}
	node := imageNode("orchestrator", nil)
	node.Resolver = "1.1.1.1"
	if err := m.Deploy(context.Background(), []schema.Node{node}, nil, nil, Layout{SpecDir: filepath.Join(blocker, "spec")}, nil); err == nil {
		t.Fatal("expected an error when resolv.conf cannot be written")
	}
	if len(dep.deployed) != 0 {
		t.Fatalf("deployed = %v, want none", dep.deployed)
	}
}

// proxyNode is a proxy node exposing upstream on ports.
func proxyNode(name, upstream string, ports ...int) schema.Node {
	return schema.Node{
		Name:    name,
		Runtime: schema.RuntimeProxy,
		Image:   &schema.ImageSource{Ref: "img"},
		Proxy:   &schema.ProxyConfig{Upstream: upstream, Ports: ports},
	}
}

// TestDeployProxyToLoopbackReachesHostGateway checks a proxy whose upstream
// is the host's loopback, by name or literal, dials the host's address on the
// scenario network and is granted exactly that address and port on the host.
func TestDeployProxyToLoopbackReachesHostGateway(t *testing.T) {
	for _, upstream := range []string{"localhost", "127.0.0.1"} {
		t.Run(upstream, func(t *testing.T) {
			dep, egress := &fakeDeployer{}, &fakeEgressRules{}
			m := namesManager(dep, egress, &fakeResolver{answers: []string{"127.0.0.1"}})
			specDir := t.TempDir()
			if err := m.Deploy(context.Background(), []schema.Node{proxyNode("lo", upstream, 8080)}, nil, nil, Layout{SpecDir: specDir}, nil); err != nil {
				t.Fatalf("Deploy() = %v", err)
			}
			script, err := os.ReadFile(filepath.Join(specDir, "lo.proxy.sh"))
			if err != nil {
				t.Fatalf("read proxy script: %v", err)
			}
			if want := render.ProxyScript(&schema.ProxyConfig{Upstream: upstream, Ports: []int{8080}}, "172.30.0.1"); string(script) != want {
				t.Errorf("proxy script =\n%s\nwant\n%s", script, want)
			}
			want := egressRule(t, nftables.EgressAllowlist, nil, []string{"172.30.0.1:8080"})
			if !reflect.DeepEqual(egress.appliedNodes, []nftables.NodeEgress{want}) {
				t.Errorf("appliedNodes = %+v, want %+v", egress.appliedNodes, want)
			}
		})
	}
}

// TestSplitHostEntries checks only the entries naming the gateway are
// separated out, order kept.
func TestSplitHostEntries(t *testing.T) {
	rest, host := splitHostEntries([]string{"203.0.113.7:443", "172.30.0.1:8080", "10.0.0.0/8:22"}, "172.30.0.1")
	if !reflect.DeepEqual(rest, []string{"203.0.113.7:443", "10.0.0.0/8:22"}) || !reflect.DeepEqual(host, []string{"172.30.0.1:8080"}) {
		t.Fatalf("rest = %v, host = %v", rest, host)
	}
}

// TestDeployProxyForwardsToPinnedAddress checks a proxy node's upstream is
// pinned like any allowlist name, and that the one address reaches its
// socat script, its derived firewall rule and its /etc/hosts alike.
func TestDeployProxyForwardsToPinnedAddress(t *testing.T) {
	dep, egress := &fakeDeployer{}, &fakeEgressRules{}
	resolver := &fakeResolver{answers: []string{"140.82.121.4", "140.82.121.5"}}
	m := namesManager(dep, egress, resolver)
	specDir := t.TempDir()
	if err := m.Deploy(context.Background(), []schema.Node{proxyNode("gh", "github.com", 443, 22)}, nil, nil, Layout{SpecDir: specDir}, nil); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	if !reflect.DeepEqual(resolver.lookups, []string{"github.com"}) {
		t.Fatalf("lookups = %v, want one lookup of github.com", resolver.lookups)
	}
	script, err := os.ReadFile(filepath.Join(specDir, "gh.proxy.sh"))
	if err != nil {
		t.Fatalf("read proxy script: %v", err)
	}
	if want := render.ProxyScript(&schema.ProxyConfig{Upstream: "github.com", Ports: []int{443, 22}}, "140.82.121.4"); string(script) != want {
		t.Errorf("proxy script =\n%s\nwant\n%s", script, want)
	}
	spec := specNamed(t, dep, "gh")
	if !reflect.DeepEqual(spec.Entrypoint, []string{"/bin/sh", proxyScriptMount}) {
		t.Errorf("Entrypoint = %v, want the script run by /bin/sh", spec.Entrypoint)
	}
	if !slices.Contains(spec.Binds, filepath.Join(specDir, "gh.proxy.sh")+":"+proxyScriptMount) {
		t.Errorf("Binds = %v, want the script mounted at %s", spec.Binds, proxyScriptMount)
	}
	if len(spec.CapAdd) != 0 {
		t.Errorf("CapAdd = %v, want none: a proxy is an unprivileged endpoint", spec.CapAdd)
	}
	wantRule := egressRule(t, nftables.EgressAllowlist, []string{"140.82.121.4:443", "140.82.121.4:22"}, nil)
	if !reflect.DeepEqual(egress.appliedNodes, []nftables.NodeEgress{wantRule}) {
		t.Errorf("appliedNodes = %+v, want the derived allowlist %+v", egress.appliedNodes, wantRule)
	}
	if !reflect.DeepEqual(spec.ExtraHosts, []string{"github.com:140.82.121.4"}) || !reflect.DeepEqual(spec.DNS, []netip.Addr{testBlackhole}) {
		t.Errorf("DNS = %v, ExtraHosts = %v, want the blackhole and the pinned upstream", spec.DNS, spec.ExtraHosts)
	}
}

// TestDeployProxyLiteralUpstream checks an IPv4 upstream is used as is, with
// no lookup at all.
func TestDeployProxyLiteralUpstream(t *testing.T) {
	dep := &fakeDeployer{}
	resolver := &fakeResolver{}
	m := namesManager(dep, &fakeEgressRules{}, resolver)
	specDir := t.TempDir()
	if err := m.Deploy(context.Background(), []schema.Node{proxyNode("svc", "203.0.113.10", 80)}, nil, nil, Layout{SpecDir: specDir}, nil); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	if len(resolver.lookups) != 0 {
		t.Fatalf("lookups = %v, want none for a literal upstream", resolver.lookups)
	}
	script, err := os.ReadFile(filepath.Join(specDir, "svc.proxy.sh"))
	if err != nil {
		t.Fatalf("read proxy script: %v", err)
	}
	if !strings.Contains(string(script), "TCP:203.0.113.10:80") {
		t.Errorf("proxy script = %q, want it dialing the literal upstream", script)
	}
}

// TestStageProxyScriptErrors checks the two ways staging can fail: an
// upstream no deploy pinned, and a script that cannot be written.
func TestStageProxyScriptErrors(t *testing.T) {
	m := testManager(&fakeDeployer{})
	if _, err := stageProxyScript(t.Context(), m, proxyNode("gh", "github.com", 443), nil, nil, nil, Layout{SpecDir: t.TempDir()}); err == nil {
		t.Error("expected an error for an unpinned upstream")
	}
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatalf("write blocker: %v", err)
	}
	if _, err := stageProxyScript(t.Context(), m, proxyNode("svc", "203.0.113.10", 80), nil, nil, nil, Layout{SpecDir: filepath.Join(blocker, "spec")}); err == nil {
		t.Error("expected an error when the script cannot be written")
	}
}

// dnsLinks joins dns-1 and hmi-1 on one link; the addresses are their
// interfaces' (see the nodes in TestDeployDNSNodeServesResolvedRecords).
func dnsLinks() []schema.Link {
	return []schema.Link{{
		A: schema.Endpoint{Node: "dns-1", Iface: "eth1"},
		B: schema.Endpoint{Node: "hmi-1", Iface: "eth1"},
	}}
}

// TestDeployDNSNodeServesResolvedRecords checks a dns node runs dnsmasq with
// each record's target resolved to its link address, holds exactly the
// SETUID/SETGID pair dnsmasq drops privileges with, and that a consumer
// naming it as resolver gets its link address in resolv.conf.
func TestDeployDNSNodeServesResolvedRecords(t *testing.T) {
	dep := &fakeDeployer{}
	m := namesManager(dep, &fakeEgressRules{}, &fakeResolver{})
	specDir := t.TempDir()
	dns := schema.Node{
		Name: "dns-1", Runtime: schema.RuntimeDNS, Image: &schema.ImageSource{Ref: "img"},
		DNS:        &schema.DNSConfig{Records: map[string]string{"hmi.plant.local": "hmi-1", "update.vendor.com": "203.0.113.9"}},
		Interfaces: []schema.Interface{{Name: "eth1", Address: "10.0.9.2/24"}},
	}
	consumer := imageNode("hmi-1", nil)
	consumer.Resolver = "dns-1"
	consumer.Interfaces = []schema.Interface{{Name: "eth1", Address: "10.0.9.3/24"}}
	if err := m.Deploy(context.Background(), []schema.Node{dns, consumer}, dnsLinks(), nil, Layout{SpecDir: specDir}, nil); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	script, err := os.ReadFile(filepath.Join(specDir, "dns-1.dns.sh"))
	if err != nil {
		t.Fatalf("read dns script: %v", err)
	}
	want := render.DNSScript(map[string]string{"hmi.plant.local": "10.0.9.3", "update.vendor.com": "203.0.113.9"})
	if string(script) != want {
		t.Errorf("dns script =\n%s\nwant\n%s", script, want)
	}
	spec := specNamed(t, dep, "dns-1")
	if !reflect.DeepEqual(spec.CapAdd, []string{"SETUID", "SETGID"}) {
		t.Errorf("CapAdd = %v, want [SETUID SETGID]", spec.CapAdd)
	}
	if !reflect.DeepEqual(spec.Entrypoint, []string{"/bin/sh", dnsScriptMount}) {
		t.Errorf("Entrypoint = %v, want the script run by /bin/sh", spec.Entrypoint)
	}
	resolvConf, err := os.ReadFile(filepath.Join(specDir, "hmi-1.resolv.conf"))
	if err != nil || string(resolvConf) != "nameserver 10.0.9.2\n" {
		t.Errorf("consumer resolv.conf = %q, %v, want dns-1's link address", resolvConf, err)
	}
}

// TestStageDNSScriptErrors checks the two ways staging can fail: a record
// whose target designates no address, and a script that cannot be written.
func TestStageDNSScriptErrors(t *testing.T) {
	m := testManager(&fakeDeployer{})
	dangling := schema.Node{Name: "dns-1", Runtime: schema.RuntimeDNS, DNS: &schema.DNSConfig{Records: map[string]string{"x.local": "ghost"}}}
	if _, err := stageDNSScript(t.Context(), m, dangling, nil, dnsLinks(), nil, Layout{SpecDir: t.TempDir()}); err == nil {
		t.Error("expected an error for a record target that designates nothing")
	}
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatalf("write blocker: %v", err)
	}
	empty := schema.Node{Name: "dns-1", Runtime: schema.RuntimeDNS, DNS: &schema.DNSConfig{}}
	if _, err := stageDNSScript(t.Context(), m, empty, nil, nil, nil, Layout{SpecDir: filepath.Join(blocker, "spec")}); err == nil {
		t.Error("expected an error when the script cannot be written")
	}
}

// TestResolverBindUnresolvableTarget checks a resolver naming no node's
// interface fails instead of mounting a resolv.conf with no server.
func TestResolverBindUnresolvableTarget(t *testing.T) {
	m := testManager(&fakeDeployer{})
	node := imageNode("hmi-1", nil)
	node.Resolver = "ghost"
	if _, err := m.resolverBind(t.Context(), node, nil, t.TempDir()); err == nil {
		t.Fatal("expected an error for a resolver that designates no address")
	}
}

// TestResolverBindLeavesAVMLauncherAlone checks a vm's resolver is not
// mounted into its launcher container: it is the guest's, handed out by
// DHCP from the compiled spec.
func TestResolverBindLeavesAVMLauncherAlone(t *testing.T) {
	m := testManager(&fakeDeployer{})
	node := vmNode("eng-workstation")
	node.Resolver = "10.31.0.53"
	bind, err := m.resolverBind(t.Context(), node, nil, t.TempDir())
	if err != nil || bind != "" {
		t.Fatalf("resolverBind(vm) = %q, %v; want no bind", bind, err)
	}
}
