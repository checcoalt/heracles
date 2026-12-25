package deployment

import (
	"context"
	"net/netip"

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

// NodeBinding is a host binding and the node whose published port opens it.
type NodeBinding struct {
	Node string
	HostBinding
}

// HostBindings returns every host binding nodes' published ports open on
// addr (the [deployment] published_port_address every one binds to), in
// node then rule order.
func HostBindings(nodes []schema.Node, addr netip.Addr) []NodeBinding {
	var out []NodeBinding
	for _, n := range nodes {
		for _, p := range n.PublishedPorts {
			out = append(out, NodeBinding{Node: n.Name, HostBinding: HostBinding{Addr: addr, Port: p.HostPort, Proto: p.Proto}})
		}
	}
	return out
}

// PortProbe tells whether a host port is held by any socket on this host,
// without keeping it (adapters/host.PortProber).
type PortProbe interface {
	PortInUse(ctx context.Context, network string, addr netip.AddrPort) (bool, error)
}
