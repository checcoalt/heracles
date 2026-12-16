//go:build integration

package deployment

import (
	"slices"

	"heracles/backend/schema"
)

// end is one end of a test link: the node and interface it joins, the CIDR
// address that interface takes (empty for none) and, when set, the node's
// gateway.
type end struct {
	node, iface, address, gateway string
}

// wiring is a test topology: its links, and the interface addresses and
// gateways its ends give their nodes.
type wiring struct {
	links []schema.Link
	ends  []end
}

// link joins a and b.
func (w *wiring) link(a, b end) {
	w.links = append(w.links, schema.Link{
		A: schema.Endpoint{Node: a.node, Iface: a.iface},
		B: schema.Endpoint{Node: b.node, Iface: b.iface},
	})
	w.ends = append(w.ends, a, b)
}

// addressed returns a copy of nodes with every addressed end's interface and
// gateway written into its node.
func (w wiring) addressed(nodes []schema.Node) []schema.Node {
	out := slices.Clone(nodes)
	for i := range out {
		out[i].Interfaces = slices.Clone(out[i].Interfaces)
		for _, e := range w.ends {
			if e.node != out[i].Name {
				continue
			}
			if e.address != "" {
				out[i].Interfaces = append(out[i].Interfaces, schema.Interface{Name: e.iface, Address: e.address})
			}
			if e.gateway != "" {
				out[i].Gateway = e.gateway
			}
		}
	}
	return out
}
