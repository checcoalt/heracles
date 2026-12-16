package deployment

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strings"

	"heracles/backend/domain/scenario"
	"heracles/backend/schema"
)

// HostResolver looks up a hostname's addresses; *net.Resolver satisfies it.
type HostResolver interface {
	LookupIP(ctx context.Context, network, host string) ([]net.IP, error)
}

// pinHosts resolves, once per deploy, every hostname the nodes' egress
// allowlists name, so the firewall rule and the node's /etc/hosts agree on
// one address.
func (m *Manager) pinHosts(ctx context.Context, nodes []schema.Node) error {
	for _, node := range nodes {
		for _, host := range m.allowlistHosts(node) {
			m.mu.RLock()
			_, done := m.pinned[host]
			m.mu.RUnlock()
			if done {
				continue
			}
			ip, err := m.lookupIPv4(ctx, host)
			if err != nil {
				return fmt.Errorf("node %q: egress allow host %q: %w", node.Name, host, err)
			}
			m.mu.Lock()
			if m.pinned == nil {
				m.pinned = make(map[string]string)
			}
			m.pinned[host] = ip
			m.mu.Unlock()
		}
	}
	return nil
}

// lookupIPv4 resolves host to its first IPv4 address.
func (m *Manager) lookupIPv4(ctx context.Context, host string) (string, error) {
	if m.cfg.Resolver == nil {
		return "", errors.New("no resolver configured")
	}
	addrs, err := m.cfg.Resolver.LookupIP(ctx, "ip4", host)
	if err != nil {
		return "", err
	}
	for _, a := range addrs {
		if v4 := a.To4(); v4 != nil {
			return v4.String(), nil
		}
	}
	return "", errors.New("no IPv4 address")
}

// egressOf returns the egress node is granted: a proxy's derives from its
// upstream, an actor's is the model proxy alone, any other node's is its own.
func (m *Manager) egressOf(node schema.Node) *schema.Egress {
	if node.Proxy != nil {
		return node.Proxy.Egress()
	}
	if node.Actor {
		return m.actorEgress()
	}
	return node.Egress
}

// allowlistHosts returns the distinct hostnames, not address literals,
// node's egress allowlist names.
func (m *Manager) allowlistHosts(node schema.Node) []string {
	egress := m.egressOf(node)
	if egress == nil || egress.Mode != schema.EgressAllowlist {
		return nil
	}
	var hosts []string
	for _, entry := range egress.Allow {
		host, _, _ := strings.Cut(entry, ":")
		if isAddressLiteral(host) || slices.Contains(hosts, host) {
			continue
		}
		hosts = append(hosts, host)
	}
	return hosts
}

// isAddressLiteral reports whether host is an IP address or CIDR rather
// than a name.
func isAddressLiteral(host string) bool {
	if _, err := netip.ParseAddr(host); err == nil {
		return true
	}
	_, err := netip.ParsePrefix(host)
	return err == nil
}

// addressFor returns host itself when it is an address literal, and the
// address this deploy pinned for it otherwise.
func (m *Manager) addressFor(host string) (string, error) {
	if isAddressLiteral(host) {
		return m.containerView(host)
	}
	return m.pinnedAddress(host)
}

// hostGateway returns the host's address on the scenario network: the
// subnet's first address, which Docker gives the bridge.
func (m *Manager) hostGateway() (string, error) {
	m.mu.RLock()
	subnet := m.networkSubnet
	m.mu.RUnlock()
	prefix, err := netip.ParsePrefix(subnet)
	if err != nil || !prefix.Addr().Is4() {
		return "", fmt.Errorf("no IPv4 scenario subnet to derive the host address from (%q)", subnet)
	}
	return prefix.Masked().Addr().Next().String(), nil
}

// containerView returns the address a node dials to reach host: a loopback
// address becomes the host's gateway address, any other stays.
func (m *Manager) containerView(host string) (string, error) {
	addr, err := netip.ParseAddr(host)
	if err != nil || !addr.IsLoopback() {
		return host, nil
	}
	return m.hostGateway()
}

// pinnedAddress returns the address this deploy pinned for host.
func (m *Manager) pinnedAddress(host string) (string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	ip, ok := m.pinned[host]
	if !ok {
		return "", fmt.Errorf("egress allow host %q was never resolved for this deploy", host)
	}
	return m.containerView(ip)
}

// resolvedAllow rewrites allowlist entries onto the addresses a node dials
// (addressFor).
func (m *Manager) resolvedAllow(allow []string) ([]string, error) {
	out := make([]string, len(allow))
	for i, entry := range allow {
		host, port, _ := strings.Cut(entry, ":")
		ip, err := m.addressFor(host)
		if err != nil {
			return nil, err
		}
		out[i] = ip + ":" + port
	}
	return out, nil
}

// splitHostEntries separates the entries aimed at the host's own address,
// gateway, from the rest.
func splitHostEntries(allow []string, gateway string) (rest, host []string) {
	for _, entry := range allow {
		if h, _, _ := strings.Cut(entry, ":"); h == gateway {
			host = append(host, entry)
		} else {
			rest = append(rest, entry)
		}
	}
	return rest, host
}

// nameResolution returns node's DNS upstreams and extra hosts entries. A
// node with internet egress keeps Docker's resolver; any other gets the DNS
// blackhole upstream, since Docker's resolver forwards past the egress
// rules, and an allowlist node also gets its pinned names as hosts entries.
func (m *Manager) nameResolution(node schema.Node) ([]netip.Addr, []string, error) {
	if egress := m.egressOf(node); egress != nil && egress.Mode == schema.EgressInternet {
		return nil, nil, nil
	}
	var dns []netip.Addr
	if m.cfg.DNSBlackhole.IsValid() {
		dns = []netip.Addr{m.cfg.DNSBlackhole}
	}
	var hosts []string
	for _, host := range m.allowlistHosts(node) {
		ip, err := m.pinnedAddress(host)
		if err != nil {
			return nil, nil, err
		}
		hosts = append(hosts, host+":"+ip)
	}
	return dns, hosts, nil
}

// resolvConfMount is where a node's generated resolv.conf is mounted.
const resolvConfMount = "/etc/resolv.conf"

// resolverBind writes a resolv.conf naming the address node's Resolver
// designates and returns the read-write bind mounting it, or "" when the
// node keeps Docker's or is a vm (whose guest gets its resolver by DHCP).
func (m *Manager) resolverBind(ctx context.Context, node schema.Node, nodes []schema.Node, specDir string) (string, error) {
	if node.Resolver == "" || !node.Runtime.RunsInContainer() {
		return "", nil
	}
	addr, _, err := scenario.TargetAddress(node.Resolver, nodes)
	if err != nil {
		return "", fmt.Errorf("resolver: %w", err)
	}
	content := "nameserver " + addr + "\n"
	hostPath, err := m.writeArtifact(ctx, specDir, node.Name+".resolv.conf", []byte(content), specFilePerm)
	if err != nil {
		return "", err
	}
	return hostPath + ":" + resolvConfMount, nil
}
