//go:build integration

package deployment

import (
	"strings"
	"testing"

	"heracles/backend/schema"
)

// TestFirewallFiltersIPv6 is a Tier-4 test for a firewall node routing IPv6:
// peer A sits behind its eth1 and peer B behind its eth2, and the only allow
// rule is ICMP from eth1 to peer B's IPv6 address. Peer A must reach peer B,
// and peer B must not reach peer A: the FORWARD policy holds in IPv6 too, and
// a rule naming an IPv6 address renders under ip6tables without breaking the
// node's script.
func TestFirewallFiltersIPv6(t *testing.T) {
	const pa6, pb6 = "fd00:97:1::2", "fd00:97:2::2"
	fw := schema.Node{
		Name:    "fw",
		Runtime: schema.RuntimeNetwork,
		Image:   &schema.ImageSource{Packages: &schema.ImagePackages{Apt: []string{"iproute2", "iptables"}}},
		NetworkDevice: &schema.NetworkDeviceConfig{
			Firewall: true,
			ForwardAllow: []schema.ForwardAllowRule{
				{InIface: "eth1", OutIface: "eth2", Protocol: schema.ForwardProtocolICMP, DstIP: pb6},
			},
		},
	}
	var w wiring
	w.link(end{"pa", "eth1", pa6 + "/64", "fd00:97:1::1"}, end{"fw", "eth1", "fd00:97:1::1/64", ""})
	w.link(end{"fw", "eth2", "fd00:97:2::1/64", ""}, end{"pb", "eth1", pb6 + "/64", "fd00:97:2::1"})
	lab := deployRoutedLab(t, []schema.Node{fw, peer("pa"), peer("pb")}, w)

	lab.eventually("peer A to reach peer B through the allow rule", "fw", func() bool { return lab.pings("pa", pb6) })
	if rules, err := lab.exec("fw", "ip6tables -S FORWARD"); err != nil || !strings.Contains(rules, "-P FORWARD DROP") {
		t.Fatalf("fw ip6tables FORWARD = %q (err %v), want policy DROP", rules, err)
	}
	if lab.pings("pb", pa6) {
		t.Error("peer B reached peer A over IPv6 with no allow rule")
	}
}
