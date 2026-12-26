package docker

import (
	"net/netip"
	"testing"

	"github.com/moby/moby/api/types/network"
)

// TestScenarioNetwork checks a network is usable only as a bridge with an IPv4
// subnet and gateway, which are found past an IPv6 one.
func TestScenarioNetwork(t *testing.T) {
	v6 := network.IPAMConfig{Subnet: netip.MustParsePrefix("fd00::/64"), Gateway: netip.MustParseAddr("fd00::1")}
	v4 := network.IPAMConfig{Subnet: netip.MustParsePrefix("172.20.0.0/16"), Gateway: netip.MustParseAddr("172.20.0.1")}
	for name, tc := range map[string]struct {
		driver string
		ipam   []network.IPAMConfig
		ok     bool
	}{
		"both families": {"bridge", []network.IPAMConfig{v6, v4}, true},
		"macvlan":       {"macvlan", []network.IPAMConfig{v4}, false},
		"no subnet":     {"bridge", nil, false},
		"ipv6 only":     {"bridge", []network.IPAMConfig{v6}, false},
		"no gateway":    {"bridge", []network.IPAMConfig{{Subnet: v4.Subnet}}, false},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := scenarioNetwork(network.Network{ID: "n1", Driver: tc.driver, IPAM: network.IPAM{Config: tc.ipam}})
			if (err == nil) != tc.ok || tc.ok && got != (Network{ID: "n1", Subnet: v4.Subnet, Gateway: v4.Gateway, Bridge: "br-n1"}) {
				t.Fatalf("scenarioNetwork = %+v, %v", got, err)
			}
		})
	}
}
