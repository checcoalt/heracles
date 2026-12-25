package schema

import (
	"fmt"
	"strconv"
	"strings"
)

// PortProto is the transport protocol of a published port.
type PortProto string

const (
	// PortTCP is a TCP port, the default when a rule names none.
	PortTCP PortProto = "tcp"
	// PortUDP is a UDP port.
	PortUDP PortProto = "udp"
)

// PublishedPort is a container port published on the host, written
// "hostPort:containerPort[/proto]"; the protocol is tcp when the rule names
// none (as Docker reads it).
type PublishedPort struct {
	HostPort      uint16
	ContainerPort uint16
	Proto         PortProto
}

// String returns the rule ParsePublishedPort reads back as p, without the
// protocol when it is the default.
func (p PublishedPort) String() string {
	rule := fmt.Sprintf("%d:%d", p.HostPort, p.ContainerPort)
	if p.Proto != PortTCP {
		rule += "/" + string(p.Proto)
	}
	return rule
}

// ParsePublishedPorts parses rules in order, failing on the first malformed
// one; nil for none.
func ParsePublishedPorts(rules []string) ([]PublishedPort, error) {
	var out []PublishedPort
	for _, rule := range rules {
		p, err := ParsePublishedPort(rule)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

// PublishedPortRules renders ports as their rules; nil for none.
func PublishedPortRules(ports []PublishedPort) []string {
	var out []string
	for _, p := range ports {
		out = append(out, p.String())
	}
	return out
}

// ParsePublishedPort parses a "hostPort:containerPort[/proto]" rule: both
// ports must be decimal numbers in 1..65535 and proto, when present, tcp or
// udp.
func ParsePublishedPort(rule string) (PublishedPort, error) {
	hostPart, containerPart, ok := strings.Cut(rule, ":")
	if !ok {
		return PublishedPort{}, fmt.Errorf("published port %q must be \"hostPort:containerPort[/proto]\"", rule)
	}
	containerText, proto, _ := strings.Cut(containerPart, "/")
	p := PublishedPort{Proto: PortProto(proto)}
	switch p.Proto {
	case "":
		p.Proto = PortTCP
	case PortTCP, PortUDP:
	default:
		return PublishedPort{}, fmt.Errorf("published port %q: proto must be \"tcp\" or \"udp\"", rule)
	}
	var err error
	if p.HostPort, err = parsePortNumber(rule, hostPart); err != nil {
		return PublishedPort{}, err
	}
	if p.ContainerPort, err = parsePortNumber(rule, containerText); err != nil {
		return PublishedPort{}, err
	}
	return p, nil
}

// parsePortNumber parses port, one port of the published port rule, as a
// decimal number in 1..65535.
func parsePortNumber(rule, port string) (uint16, error) {
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil || n == 0 {
		return 0, fmt.Errorf("published port %q: port %q must be between 1 and 65535", rule, port)
	}
	return uint16(n), nil
}
