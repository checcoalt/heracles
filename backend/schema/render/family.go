package render

import (
	"net/netip"
	"strconv"
	"strings"
)

// ipFamily is one address family's keyword in each tool the renderers drive.
type ipFamily struct {
	v6       bool
	frr      string // FRR keyword before route, prefix-list and a VRRP address
	afi      string // FRR's address-family name
	iproute  string // iproute2 command
	iptables string // packet-filter command
	icmp     string // packet-filter name for ICMP
}

// ipFamilies lists both families, IPv4 first.
var ipFamilies = []ipFamily{
	{false, "ip", "ipv4", "ip", "iptables", "icmp"},
	{true, "ipv6", "ipv6", "ip -6", "ip6tables", "icmpv6"},
}

// familyOf returns the family of s, an address or a prefix.
func familyOf(s string) ipFamily {
	if isIPv6(s) {
		return ipFamilies[1]
	}
	return ipFamilies[0]
}

// isIPv6 reports whether s, an address or a prefix, is IPv6. Only the
// address is parsed, so a prefix length with leading zeros still counts.
func isIPv6(s string) bool {
	addr, _, _ := strings.Cut(s, "/")
	a, err := netip.ParseAddr(addr)
	return err == nil && a.Is6()
}

// isDefaultRoute reports whether the prefix dst has length zero, whatever
// spelling its address and length use.
func isDefaultRoute(dst string) bool {
	_, bits, ok := strings.Cut(dst, "/")
	n, err := strconv.Atoi(bits)
	return ok && err == nil && n == 0
}
