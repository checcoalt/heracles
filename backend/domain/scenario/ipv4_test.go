package scenario

import "testing"

// TestParseIPv4 checks each rule takes IPv4 in its one form and refuses
// IPv6, an IPv4 address in IPv6 form included.
func TestParseIPv4(t *testing.T) {
	for _, tc := range []struct {
		in                    string
		addr, prefix, network bool
	}{
		{"10.0.0.1", true, false, false},
		{"10.0.0.1/24", false, true, false},
		{"10.0.0.0/24", false, true, true},
		{"0.0.0.0/0", false, true, true},
		{"10.0.0.1/32", false, true, true},
		{"10.0.0.0/33", false, false, false},
		{"10.0.0.0/024", false, false, false},
		{"010.0.0.1", false, false, false},
		{"fd00::1", false, false, false},
		{"fd00::/64", false, false, false},
		{"::ffff:10.0.0.1", false, false, false},
		{"::ffff:10.0.0.0/120", false, false, false},
		{"plc-1", false, false, false},
		{"", false, false, false},
	} {
		addr := checkIPv4(tc.in)
		_, prefix := parseIPv4Prefix(tc.in)
		network := checkIPv4Network(tc.in)
		if (addr == nil) != tc.addr || (prefix == nil) != tc.prefix || (network == nil) != tc.network {
			t.Errorf("%q: address %v, prefix %v, network %v, want %v, %v, %v", tc.in, addr, prefix, network, tc.addr, tc.prefix, tc.network)
		}
	}
}
