package scenario

import (
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"strings"

	"heracles/backend/schema"
)

// hostnamePattern is an RFC 1123 hostname: dot-separated labels of letters,
// digits and inner hyphens, each 1-63 characters.
var hostnamePattern = regexp.MustCompile(`^([a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?)(\.[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?)*$`)

// maxHostnameLen is the longest name DNS can carry (RFC 1035).
const maxHostnameLen = 253

// isHostname reports whether s is a hostname. One of digits and dots alone is a
// mistyped address.
func isHostname(s string) bool {
	return len(s) <= maxHostnameLen && hostnamePattern.MatchString(s) && strings.Trim(s, "0123456789.") != ""
}

// validateProxy checks a proxy block: an upstream that is
// a hostname or an IPv4 address (the deployer pins a name to IPv4 once per
// deploy), and at least one distinct TCP port.
func validateProxy(rp schema.ProxyConfig) (schema.ProxyConfig, error) {
	if err := validateUpstream(rp.Upstream); err != nil {
		return schema.ProxyConfig{}, err
	}
	if len(rp.Ports) == 0 {
		return schema.ProxyConfig{}, errors.New("ports must list at least one port")
	}
	seen := make(map[int]bool, len(rp.Ports))
	for _, p := range rp.Ports {
		if !validPort(p) {
			return schema.ProxyConfig{}, fmt.Errorf("port %d must be between 1 and 65535", p)
		}
		if seen[p] {
			return schema.ProxyConfig{}, fmt.Errorf("port %d is listed twice", p)
		}
		seen[p] = true
	}
	return rp, nil
}

// validateUpstream checks a proxy upstream is a hostname or an IPv4 address.
func validateUpstream(upstream string) error {
	if upstream == "" {
		return errors.New("upstream is required")
	}
	if addr, err := netip.ParseAddr(upstream); err == nil {
		if !addr.Is4() {
			return fmt.Errorf("upstream %q must be a hostname or an IPv4 address", upstream)
		}
		return nil
	}
	if !isHostname(upstream) {
		return fmt.Errorf("upstream %q must be a hostname or an IPv4 address", upstream)
	}
	return nil
}
