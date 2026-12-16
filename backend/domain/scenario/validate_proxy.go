package scenario

import (
	"errors"
	"fmt"
	"net/netip"
	"regexp"

	"heracles/backend/schema"
)

// hostnamePattern is an RFC 1123 hostname: dot-separated labels of letters,
// digits and inner hyphens, each 1-63 characters.
var hostnamePattern = regexp.MustCompile(`^([a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?)(\.[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?)*$`)

// maxHostnameLen is the longest name DNS can carry (RFC 1035).
const maxHostnameLen = 253

// validate turns a raw proxy block into a validated one: an upstream that is
// a hostname or an IPv4 address (the deployer pins a name to IPv4 once per
// deploy), and at least one distinct TCP port.
func (rp rawProxy) validate() (schema.ProxyConfig, error) {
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
	return schema.ProxyConfig{Upstream: rp.Upstream, Ports: rp.Ports}, nil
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
	if len(upstream) > maxHostnameLen || !hostnamePattern.MatchString(upstream) {
		return fmt.Errorf("upstream %q must be a hostname or an IPv4 address", upstream)
	}
	return nil
}
