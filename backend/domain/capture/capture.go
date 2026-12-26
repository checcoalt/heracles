// Package capture decides which link endpoints the observer captures on a
// scenario's wired links, and defines the port it captures through.
package capture

import (
	"context"

	"heracles/backend/adapters/netlink"
	"heracles/backend/adapters/packetcap"
	"heracles/backend/schema"
)

// Source and Packet are the adapter's capture types, re-exported so the
// observer reaches them through the domain, never the adapter.
type (
	// Source yields the frames crossing one interface until closed.
	Source = packetcap.Source
	// Packet is one captured frame.
	Packet = packetcap.Packet
)

// SnapLen is the most bytes captured of one frame, re-exported likewise.
const SnapLen = packetcap.SnapLen

// Opener opens a frame capture inside a network namespace: the frames iface receives
// and those copied to tap, in the order the kernel handled them; ctx carries the
// logger. packetcap.Client satisfies it.
type Opener interface {
	Open(ctx context.Context, netnsPath, iface, tap string) (Source, error)
}

// Target is one link endpoint to capture.
type Target struct {
	// Node and Iface name the endpoint, and the capture's place in the
	// observed tree.
	Node  string
	Iface string
	// Netns is the node's network namespace path.
	Netns string
	// Tap is the interface that carries what Iface transmits, before its
	// conditioning.
	Tap string
}

// Targets returns the two endpoints of l, a wired link whose nodes netnsByNode locates,
// A first.
func Targets(l schema.Link, netnsByNode map[string]string) []Target {
	target := func(e schema.Endpoint) Target {
		return Target{Node: e.Node, Iface: e.Iface, Netns: netnsByNode[e.Node], Tap: netlink.TapName(e.Iface)}
	}
	return []Target{target(l.A), target(l.B)}
}
