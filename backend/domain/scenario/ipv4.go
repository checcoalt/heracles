package scenario

import (
	"fmt"
	"net/netip"
)

// Scenario networks are IPv4 only: these are the rules of an authored address
// and prefix. An IPv4 address written in IPv6 form is not one.

// checkIPv4 checks s is a bare IPv4 address.
func checkIPv4(s string) error {
	addr, err := netip.ParseAddr(s)
	if err != nil || !addr.Is4() {
		return fmt.Errorf("%q is not an IPv4 address", s)
	}
	return nil
}

// parseIPv4Prefix parses an IPv4 address with its prefix length.
func parseIPv4Prefix(s string) (netip.Prefix, error) {
	prefix, err := netip.ParsePrefix(s)
	if err != nil || !prefix.Addr().Is4() {
		return netip.Prefix{}, fmt.Errorf("%q is not an IPv4 address with its prefix length, such as 10.0.0.1/24", s)
	}
	return prefix, nil
}

// checkIPv4Network checks s is an IPv4 network: a prefix whose address has no
// host bits set.
func checkIPv4Network(s string) error {
	prefix, err := parseIPv4Prefix(s)
	if err != nil {
		return err
	}
	if prefix != prefix.Masked() {
		return fmt.Errorf("%q has host bits set; want the network address %s", s, prefix.Masked())
	}
	return nil
}
