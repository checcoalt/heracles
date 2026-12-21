package deployment

import (
	"context"
	"fmt"
	"net/netip"
	"slices"
	"sync"

	"heracles/backend/schema"
)

// HostBinding is one socket a published port opens on the host: the bind
// address, the host port and the protocol.
type HostBinding struct {
	Addr  netip.Addr
	Port  uint16
	Proto schema.PortProto
}

// AddrPort returns the binding's address and port.
func (b HostBinding) AddrPort() netip.AddrPort {
	return netip.AddrPortFrom(b.Addr, b.Port)
}

// String returns the binding as "addr:port/proto", such as
// "127.0.0.1:8086/tcp" or "[::1]:53/udp".
func (b HostBinding) String() string {
	return b.AddrPort().String() + "/" + string(b.Proto)
}

// Overlaps reports whether b and o cannot both be bound: the same port and
// protocol on the same address, or on two addresses one of which is a
// wildcard covering the other. 0.0.0.0 covers every IPv4 address; :: covers
// every address, since Docker binds it dual-stack.
func (b HostBinding) Overlaps(o HostBinding) bool {
	if b.Port != o.Port || b.Proto != o.Proto {
		return false
	}
	x, y := b.Addr.Unmap(), o.Addr.Unmap()
	switch {
	case x == y:
		return true
	case x.IsUnspecified() && x.Is6(), y.IsUnspecified() && y.Is6():
		return true
	case x.IsUnspecified():
		return y.Is4()
	case y.IsUnspecified():
		return x.Is4()
	}
	return false
}

// NodeBinding is a host binding and the node whose published port opens it.
type NodeBinding struct {
	Node string
	HostBinding
}

// HostBindings returns every host binding nodes' published ports open on
// addr (the [deployment] published_port_address every one binds to), in
// node then rule order. A rule schema.ParsePublishedPort refuses is an
// error; a loaded scenario has none.
func HostBindings(nodes []schema.Node, addr netip.Addr) ([]NodeBinding, error) {
	var out []NodeBinding
	for _, n := range nodes {
		for _, rule := range n.PublishedPorts {
			p, err := schema.ParsePublishedPort(rule)
			if err != nil {
				return nil, fmt.Errorf("node %q: %w", n.Name, err)
			}
			out = append(out, NodeBinding{Node: n.Name, HostBinding: HostBinding{Addr: addr, Port: p.HostPort, Proto: p.Proto}})
		}
	}
	return out, nil
}

// PortProbe tells whether a host port is held by any socket on this host,
// without keeping it (adapters/host.PortProber).
type PortProbe interface {
	PortInUse(ctx context.Context, network string, addr netip.AddrPort) (bool, error)
}

// PortHolder names the scenario, and its node, holding a host binding.
type PortHolder struct {
	Scenario string
	Node     string
}

// PortConflict is a binding a scenario wants and the scenario that holds
// an overlapping one.
type PortConflict struct {
	Binding NodeBinding
	Holder  PortHolder
}

// PortClaims records, instance-wide, the host bindings each running
// scenario's published ports hold, so two scenarios never publish the same
// host port. Build it with NewPortClaims.
type PortClaims struct {
	mu   sync.Mutex
	held []heldBinding
}

// heldBinding is one binding a scenario holds.
type heldBinding struct {
	scenario string
	binding  NodeBinding
}

// NewPortClaims returns an empty record.
func NewPortClaims() *PortClaims {
	return &PortClaims{}
}

// Holder returns the scenario and node holding a binding that overlaps b;
// ok is false when none does.
func (c *PortClaims) Holder(b HostBinding) (holder PortHolder, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.holderLocked(b, "")
}

// holderLocked returns the first holder of a binding overlapping b, other
// than scenario except; c.mu is held.
func (c *PortClaims) holderLocked(b HostBinding, except string) (PortHolder, bool) {
	for _, h := range c.held {
		if h.scenario != except && h.binding.Overlaps(b) {
			return PortHolder{Scenario: h.scenario, Node: h.binding.Node}, true
		}
	}
	return PortHolder{}, false
}

// Claim records bindings as held by scenario, in one step: when another
// scenario holds an overlapping binding it records none and returns every
// conflict. A scenario's own earlier claim never conflicts with it.
func (c *PortClaims) Claim(scenario string, bindings []NodeBinding) []PortConflict {
	c.mu.Lock()
	defer c.mu.Unlock()
	var conflicts []PortConflict
	for _, b := range bindings {
		if holder, ok := c.holderLocked(b.HostBinding, scenario); ok {
			conflicts = append(conflicts, PortConflict{Binding: b, Holder: holder})
		}
	}
	if len(conflicts) > 0 {
		return conflicts
	}
	for _, b := range bindings {
		c.held = append(c.held, heldBinding{scenario: scenario, binding: b})
	}
	return nil
}

// Release forgets every binding scenario holds.
func (c *PortClaims) Release(scenario string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.held = slices.DeleteFunc(c.held, func(h heldBinding) bool { return h.scenario == scenario })
}
