package render

import "testing"

// TestIsIPv6 checks addresses and prefixes of both families, including the
// leading-zero prefix lengths validation accepts.
func TestIsIPv6(t *testing.T) {
	cases := map[string]bool{
		"fd00::1":    true,
		"fd00::/64":  true,
		"fd00::/064": true,
		"::/0":       true,
		"10.0.0.1":   false,
		"10.0.0.0/8": false,
		"0.0.0.0/00": false,
		"junk":       false,
		"":           false,
	}
	for s, want := range cases {
		if got := isIPv6(s); got != want {
			t.Errorf("isIPv6(%q) = %v, want %v", s, got, want)
		}
	}
}

// TestFamilyOf checks a value selects its family's keywords.
func TestFamilyOf(t *testing.T) {
	if got := familyOf("10.0.0.0/24"); got.v6 || got.frr != "ip" || got.iptables != "iptables" {
		t.Errorf("familyOf(IPv4) = %+v", got)
	}
	if got := familyOf("fd00::/64"); !got.v6 || got.frr != "ipv6" || got.iptables != "ip6tables" {
		t.Errorf("familyOf(IPv6) = %+v", got)
	}
}

// TestIsDefaultRoute checks every spelling of a zero-length prefix is a
// default route, and nothing else is.
func TestIsDefaultRoute(t *testing.T) {
	cases := map[string]bool{
		"0.0.0.0/0":   true,
		"0.0.0.0/00":  true,
		"::/0":        true,
		"0::/0":       true,
		"::/00":       true,
		"10.0.0.0/8":  false,
		"fd00::/64":   false,
		"0.0.0.0":     false,
		"0.0.0.0/x":   false,
		"0.0.0.0/-0x": false,
	}
	for dst, want := range cases {
		if got := isDefaultRoute(dst); got != want {
			t.Errorf("isDefaultRoute(%q) = %v, want %v", dst, got, want)
		}
	}
}
