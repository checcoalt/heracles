// Package netlink is the adapter that wires veth links, macvlans, bridges and
// netem conditioning into container network namespaces through the kernel's
// netlink API. It holds no domain logic.
package netlink

import (
	"fmt"
	"net"
	"regexp"
	"strings"

	"heracles/backend/schema"
)

// ifacePattern is the interface-name shape this adapter accepts: an
// alphanumeric, then alphanumerics, `_`, `.` or `-`.
var ifacePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)

// maxIfaceLen is the kernel's interface-name limit: IFNAMSIZ less its NUL.
const maxIfaceLen = 15

// IfaceRef names one interface inside one network namespace.
type IfaceRef struct {
	// Netns is the absolute host path of the namespace, such as /proc/<pid>/ns/net.
	Netns string
	// Iface is the interface's name inside that namespace.
	Iface string
}

// Validate reports the first malformed field of r, or nil.
func (r IfaceRef) Validate() error {
	return r.validate("interface")
}

// validate reports the first malformed field of r, or nil; subject prefixes
// the message.
func (r IfaceRef) validate(subject string) error {
	if err := validateNetns(subject, r.Netns); err != nil {
		return err
	}
	return validateIface(subject, r.Iface)
}

// AddressSpec is the L2 and L3 configuration of one interface in its
// namespace: hardware address, IP address and gateway routes.
type AddressSpec struct {
	IfaceRef
	// MAC is an optional hardware address, set while the interface is down;
	// empty keeps the interface's own.
	MAC string
	// Address is an optional CIDR to assign; empty assigns none.
	Address string
	// Gateway is an optional bare IP inside Address's subnet that Routes go
	// through; a down interface is brought up for it.
	Gateway string
	// Routes are the CIDR destinations sent via Gateway; empty sends the
	// default route there.
	Routes []string
}

// Validate reports the first malformed field of s, or nil.
func (s AddressSpec) Validate() error {
	return s.validate("interface")
}

// validate reports the first malformed field of s, or nil; subject prefixes
// the message.
func (s AddressSpec) validate(subject string) error {
	if err := s.IfaceRef.validate(subject); err != nil {
		return err
	}
	if s.MAC != "" {
		if _, err := net.ParseMAC(s.MAC); err != nil {
			return fmt.Errorf("%s: mac %q: %w", subject, s.MAC, err)
		}
	}
	return validateAddressing(subject, s.Address, s.Gateway, s.Routes)
}

// Endpoint is a node's wired interface to create, as one side of a veth link
// or unplugged: its addressing, and the conditioning of what it transmits.
type Endpoint struct {
	AddressSpec
	// Bridge names a bridge of the namespace the interface joins when that
	// bridge exists; empty, or a bridge not there yet, joins none.
	Bridge string
	// Egress is the conditioning of the frames leaving this endpoint; the zero
	// value leaves the direction unconditioned.
	Egress schema.Conditioning
}

// validate reports the first malformed field of e, or nil; subject prefixes
// the message.
func (e Endpoint) validate(subject string) error {
	if err := e.AddressSpec.validate(subject); err != nil {
		return err
	}
	if e.Bridge != "" {
		if err := validateIface(subject+" bridge", e.Bridge); err != nil {
			return err
		}
	}
	if err := e.Egress.Validate(); err != nil {
		return fmt.Errorf("%s egress: %w", subject, err)
	}
	return nil
}

// validateUnplugged reports the first reason e could not be created with no
// cable, or nil: a malformed field, or an egress it has no wire to condition.
func (e Endpoint) validateUnplugged() error {
	if err := e.validate("interface"); err != nil {
		return err
	}
	if !e.Egress.IsZero() {
		return fmt.Errorf("interface %q: an unplugged interface transmits nothing to condition", e.Iface)
	}
	return nil
}

// LinkSpec describes a veth pair joining endpoints A and B.
type LinkSpec struct {
	// A is the endpoint whose interface owns the pair; deleting it deletes both.
	A Endpoint
	// B is the peer endpoint.
	B Endpoint
}

// Validate reports the first reason the spec could not be realised, or nil:
// both endpoints valid and in different namespaces.
func (s LinkSpec) Validate() error {
	if err := s.A.validate("endpoint A"); err != nil {
		return err
	}
	if err := s.B.validate("endpoint B"); err != nil {
		return err
	}
	if s.A.Netns == s.B.Netns {
		return fmt.Errorf("link endpoints share namespace %q; a link must join two different namespaces", s.A.Netns)
	}
	return nil
}

// MacvlanSpec describes a macvlan sub-interface to create over a host port and
// hand to a namespace.
type MacvlanSpec struct {
	// Parent is the host interface the sub-interface is created over.
	Parent string
	// Netns is the absolute path of the namespace to move it into.
	Netns string
	// Iface is the name it takes inside that namespace.
	Iface string
}

// Validate reports the first malformed field of s, or nil.
func (s MacvlanSpec) Validate() error {
	if err := validateIface("macvlan parent", s.Parent); err != nil {
		return err
	}
	return IfaceRef{Netns: s.Netns, Iface: s.Iface}.validate("macvlan")
}

// MoveSpec names an interface on the host (HostName) and inside Netns (Iface)
// for a move in either direction.
type MoveSpec struct {
	// HostName is the interface's name in the host namespace.
	HostName string
	// Netns is the absolute path of the container namespace.
	Netns string
	// Iface is the interface's name inside that namespace.
	Iface string
}

// Validate reports the first malformed field of s, or nil.
func (s MoveSpec) Validate() error {
	if err := validateIface("move host", s.HostName); err != nil {
		return err
	}
	return IfaceRef{Netns: s.Netns, Iface: s.Iface}.validate("move")
}

// BridgeSpec describes a bridge to create inside a namespace and the
// interfaces to enslave to it.
type BridgeSpec struct {
	// Netns is the absolute path of the namespace the bridge lives in.
	Netns string
	// Name is the bridge interface's name inside that namespace.
	Name string
	// Members are the interfaces to enslave, all inside the same namespace.
	Members []string
}

// Validate reports the first malformed field of s, or nil; a bridge needs at
// least one member and cannot enslave itself.
func (s BridgeSpec) Validate() error {
	if err := (IfaceRef{Netns: s.Netns, Iface: s.Name}).validate("bridge"); err != nil {
		return err
	}
	if len(s.Members) == 0 {
		return fmt.Errorf("bridge %q: at least one member is required", s.Name)
	}
	for _, m := range s.Members {
		if err := validateIface("bridge member", m); err != nil {
			return err
		}
		if m == s.Name {
			return fmt.Errorf("bridge %q cannot enslave itself", s.Name)
		}
	}
	return nil
}

// ValidateIfaceName reports why name is not an interface name this adapter
// accepts, or nil.
func ValidateIfaceName(name string) error {
	return validateIface("interface", name)
}

// validateNetns reports why netns is not an absolute namespace path, or nil;
// subject prefixes the message.
func validateNetns(subject, netns string) error {
	if !strings.HasPrefix(netns, "/") {
		return fmt.Errorf("%s: netns %q must be an absolute path", subject, netns)
	}
	return nil
}

// validateIface reports why the kernel would refuse iface as an interface
// name, or nil; subject prefixes the message.
func validateIface(subject, iface string) error {
	switch {
	case iface == "":
		return fmt.Errorf("%s: interface name is required", subject)
	case len(iface) > maxIfaceLen:
		return fmt.Errorf("%s: interface name %q exceeds %d characters", subject, iface, maxIfaceLen)
	case !ifacePattern.MatchString(iface):
		return fmt.Errorf("%s: interface name %q has invalid characters", subject, iface)
	}
	return nil
}

// validateAddressing reports why addr (a CIDR), gw (a bare IP) and the
// destinations routed through it could not be installed on one interface, or
// nil; subject prefixes the message.
func validateAddressing(subject, addr, gw string, routes []string) error {
	var subnet *net.IPNet
	if addr != "" {
		_, n, err := net.ParseCIDR(addr)
		if err != nil {
			return fmt.Errorf("%s: address %q must be in CIDR form: %w", subject, addr, err)
		}
		subnet = n
	}

	// Routes need a gateway, and must be CIDRs
	if gw == "" {
		if len(routes) > 0 {
			return fmt.Errorf("%s: routes %v need a gateway", subject, routes)
		}
		return nil
	}
	for _, r := range routes {
		if _, _, err := net.ParseCIDR(r); err != nil {
			return fmt.Errorf("%s: route %q must be in CIDR form: %w", subject, r, err)
		}
	}

	// The gateway is a bare IP on the interface's own subnet
	if subnet == nil {
		return fmt.Errorf("%s: gateway %q needs an address on the same interface", subject, gw)
	}
	ip := net.ParseIP(gw)
	if ip == nil {
		return fmt.Errorf("%s: gateway %q must be a bare IP address", subject, gw)
	}
	if !subnet.Contains(ip) {
		return fmt.Errorf("%s: gateway %q is outside the interface's subnet %s", subject, gw, subnet)
	}
	return nil
}
