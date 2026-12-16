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

// Opener opens a frame capture on an interface inside a network namespace:
// every frame, or only those it receives when inbound is set; ctx carries the
// logger. packetcap.Client satisfies it.
type Opener interface {
	Open(ctx context.Context, netnsPath, iface string, inbound bool) (Source, error)
}

// Target is one link endpoint to capture.
type Target struct {
	// Node and Iface name the endpoint, and the capture's place in the
	// observed tree.
	Node  string
	Iface string
	// Netns is the node's network namespace path.
	Netns string
	// Tap, when set, is the interface carrying what Iface transmits before
	// its conditioning; Iface then contributes only what it receives.
	Tap string
}

// Targets returns both endpoints of every wired link whose node has a
// namespace in netnsByNode, in link order, endpoint A first; an endpoint
// whose outgoing direction is conditioned names its tap. Wireless links are
// left out, and no links give nil.
func Targets(links []schema.Link, netnsByNode map[string]string) []Target {
	var out []Target
	for _, l := range links {
		if l.Kind() != schema.LinkKindEthernet {
			continue
		}
		// Each endpoint with the direction it transmits
		ends := []struct {
			e   schema.Endpoint
			out schema.Conditioning
		}{{l.A, l.AToB}, {l.B, l.BToA}}
		for _, end := range ends {
			ns, ok := netnsByNode[end.e.Node]
			if !ok {
				continue
			}
			t := Target{Node: end.e.Node, Iface: end.e.Iface, Netns: ns}
			if !end.out.IsZero() {
				t.Tap = netlink.TapName(end.e.Iface)
			}
			out = append(out, t)
		}
	}
	return out
}
