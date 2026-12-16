package docker

import (
	"net/netip"
	"testing"

	"github.com/moby/moby/api/types/network"
)

// TestFirstIPv4Subnet checks the IPAM subnet extraction: no config entries,
// an IPv6-only entry (skipped), and an IPv4 entry.
func TestFirstIPv4Subnet(t *testing.T) {
	if got := firstIPv4Subnet(network.IPAM{}); got != "" {
		t.Errorf("firstIPv4Subnet(no config) = %q, want empty", got)
	}
	v6Only := network.IPAM{Config: []network.IPAMConfig{{Subnet: netip.MustParsePrefix("fd00::/64")}}}
	if got := firstIPv4Subnet(v6Only); got != "" {
		t.Errorf("firstIPv4Subnet(ipv6 only) = %q, want empty", got)
	}
	mixed := network.IPAM{Config: []network.IPAMConfig{
		{Subnet: netip.MustParsePrefix("fd00::/64")},
		{Subnet: netip.MustParsePrefix("172.20.0.0/16")},
	}}
	if got := firstIPv4Subnet(mixed); got != "172.20.0.0/16" {
		t.Errorf("firstIPv4Subnet(mixed) = %q, want 172.20.0.0/16", got)
	}
}

// TestCheckedSubnet adopts only a bridge network with an IPv4 subnet.
func TestCheckedSubnet(t *testing.T) {
	v4 := network.IPAM{Config: []network.IPAMConfig{{Subnet: netip.MustParsePrefix("172.20.0.0/16")}}}
	if got, err := checkedSubnet("n", "bridge", v4); err != nil || got != "172.20.0.0/16" {
		t.Errorf("checkedSubnet(bridge, v4) = %q, %v", got, err)
	}
	if _, err := checkedSubnet("n", "macvlan", v4); err == nil {
		t.Error("checkedSubnet(macvlan) = nil error, want refusal")
	}
	if _, err := checkedSubnet("n", "bridge", network.IPAM{}); err == nil {
		t.Error("checkedSubnet(no subnet) = nil error, want refusal")
	}
}
