//go:build integration

package deployment

import (
	"strings"
	"testing"

	"heracles/backend/schema"
)

// TestFirewallFilters is a Tier-4 test for a firewall node: peer A sits behind
// its eth1 and peer B behind its eth2, and the only allow rule is ICMP from
// eth1 to peer B. Peer A must reach peer B, and peer B must not reach peer A.
// No node has an IPv6 address, link-local ones included, on the interfaces it
// starts with or on those moved in later: the firewall would not see it.
func TestFirewallFilters(t *testing.T) {
	const pa, pb = "10.97.1.2", "10.97.2.2"
	fw := schema.Node{
		Name:    "fw",
		Runtime: schema.RuntimeNetwork,
		Image:   &schema.ImageSource{Packages: &schema.ImagePackages{Apt: []string{"iproute2", "iptables"}}},
		NetworkDevice: &schema.NetworkDeviceConfig{
			Mode: schema.NetworkModeFirewall,
			ForwardAllow: []schema.ForwardAllowRule{
				{InIface: "eth1", OutIface: "eth2", Protocol: schema.ForwardProtocolICMP, DstIP: pb},
			},
		},
	}
	var w wiring
	w.link(end{"pa", "eth1", pa + "/24", "10.97.1.1"}, end{"fw", "eth1", "10.97.1.1/24", ""})
	w.link(end{"fw", "eth2", "10.97.2.1/24", ""}, end{"pb", "eth1", pb + "/24", "10.97.2.1"})
	lab := deployRoutedLab(t, []schema.Node{fw, peer("pa"), peer("pb")}, w)

	lab.eventually("peer A to reach peer B through the allow rule", "fw", func() bool { return lab.pings("pa", pb) })
	if lab.pings("pb", pa) {
		t.Error("peer B reached peer A with no allow rule")
	}
	for _, node := range []string{"fw", "pa", "pb"} {
		if v6, err := lab.exec(node, "cat /proc/net/if_inet6"); err != nil || strings.TrimSpace(v6) != "" {
			t.Errorf("%s has IPv6 addresses: %q (err %v)", node, v6, err)
		}
	}
}
