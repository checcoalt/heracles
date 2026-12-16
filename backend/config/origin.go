package config

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
)

// exactOrigin is one browser origin in the canonical form of an Origin
// header: lower-case scheme and host, an IPv6 host in brackets, and no
// default port.
type exactOrigin struct {
	// Scheme is "http" or "https".
	Scheme string
	// Host is the lower-case host name or IP literal, IPv6 in brackets.
	Host string
	// Port is the explicit port, or "" for the scheme's default.
	Port string
}

// defaultPorts maps each accepted scheme to the port a browser omits.
var defaultPorts = map[string]string{"http": "80", "https": "443"}

// errNotExactOrigin is the cause of every parseOrigin refusal.
var errNotExactOrigin = errors.New("not an exact origin of the form scheme://host[:port]")

// parseOrigin parses raw as one exact origin, http or https with a host and
// an optional port and nothing else, and returns its canonical form.
func parseOrigin(raw string) (exactOrigin, error) {
	fail := func(why string) (exactOrigin, error) {
		return exactOrigin{}, fmt.Errorf("%q: %s: %w", raw, why, errNotExactOrigin)
	}
	if strings.TrimSpace(raw) != raw || raw == "" {
		return fail("empty or padded with spaces")
	}
	if raw == "null" || strings.Contains(raw, "*") {
		return fail("wildcards and the opaque origin null are never allowed")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fail("does not parse as a URL")
	}
	scheme := strings.ToLower(u.Scheme)
	if _, ok := defaultPorts[scheme]; !ok {
		return fail("the scheme must be http or https")
	}
	if u.Opaque != "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.HasSuffix(raw, "#") {
		return fail("an origin has no path, query, fragment, or credentials")
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return fail("the host is missing")
	}
	// An IP literal is canonicalized; any other host must be a DNS name
	if ip, err := netip.ParseAddr(host); err == nil {
		switch {
		case ip.Zone() != "":
			return fail("an IPv6 zone is not allowed")
		case ip.Is4In6():
			return fail("an IPv4-mapped IPv6 host is not supported; write the IPv4 address")
		case ip.Is6():
			host = "[" + ip.String() + "]"
		default:
			host = ip.String()
		}
	} else if !validHostName(host) {
		return fail("the host is not a valid name or IP literal")
	}
	// A port is numeric, in range, and dropped when it is the default
	port := u.Port()
	if port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 || strconv.Itoa(n) != port {
			return fail("the port must be a number between 1 and 65535")
		}
		if port == defaultPorts[scheme] {
			port = ""
		}
	} else if strings.HasSuffix(u.Host, ":") {
		return fail("the port is empty")
	}
	return exactOrigin{Scheme: scheme, Host: host, Port: port}, nil
}

// validHostName reports whether name is a lower-case DNS host name whose
// last label is not purely numeric, which a browser would read as IPv4.
func validHostName(name string) bool {
	if len(name) > 253 {
		return false
	}
	labels := strings.Split(name, ".")
	if _, err := strconv.Atoi(labels[len(labels)-1]); err == nil {
		return false
	}
	for _, label := range labels {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, r := range label {
			if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
				return false
			}
		}
	}
	return true
}

// String is the origin as a browser serializes it in the Origin header.
func (o exactOrigin) String() string {
	return o.Scheme + "://" + o.HostHeader()
}

// HostHeader is the Host header a browser sends to this origin: the host,
// plus the port when it is not the scheme's default.
func (o exactOrigin) HostHeader() string {
	if o.Port == "" {
		return o.Host
	}
	return o.Host + ":" + o.Port
}

// IsLoopback reports whether the origin's host names the local machine:
// the name localhost or a loopback IP literal (127.0.0.0/8, ::1).
func (o exactOrigin) IsLoopback() bool {
	if o.Host == "localhost" {
		return true
	}
	ip, err := netip.ParseAddr(strings.TrimSuffix(strings.TrimPrefix(o.Host, "["), "]"))
	return err == nil && ip.IsLoopback()
}

// isLoopbackListenAddress reports whether addr, a host:port, binds a
// loopback IP literal; a host name such as localhost does not qualify.
func isLoopbackListenAddress(addr string) bool {
	host, port, err := net.SplitHostPort(addr)
	if err != nil || port == "" {
		return false
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.Zone() == "" && ip.IsLoopback()
}
