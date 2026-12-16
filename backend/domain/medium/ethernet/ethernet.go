// Package ethernet is the switched-Ethernet medium: it wires the scenario's
// wired links as veth pairs between node namespaces, conditions each
// direction, and rewires a rebuilt node. Kernel access goes through the
// Linker port.
package ethernet

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"

	"heracles/backend/adapters/netlink"
	"heracles/backend/domain/medium"
	"heracles/backend/schema"
)

// IfaceRef names one interface inside one network namespace.
type IfaceRef = netlink.IfaceRef

// Linker creates, conditions and removes veth links; the netlink adapter's
// Client satisfies it.
type Linker interface {
	// Create wires the link described by spec.
	Create(ctx context.Context, spec netlink.LinkSpec) error
	// Remove tears the link down; removing one endpoint removes its peer.
	Remove(ctx context.Context, spec netlink.LinkSpec) error
	// Statistics reads ref's kernel packet counters, without mutating anything.
	Statistics(ctx context.Context, ref netlink.IfaceRef) (netlink.LinkStatistics, error)
	// SetConditioning replaces what the frames ref transmits are subjected
	// to; the zero value lifts it.
	SetConditioning(ctx context.Context, ref netlink.IfaceRef, c netlink.Conditioning) error
}

// ErrNoWiredLink reports an endpoint that terminates no wired link.
var ErrNoWiredLink = errors.New("no wired link at this endpoint")

// ErrInvalidConditioning reports conditioning values a link cannot take.
var ErrInvalidConditioning = errors.New("invalid link conditioning")

// Manager wires a scenario's wired links through a Linker, owns their
// current conditioning, and removes them, all or one node's, in reverse
// creation order.
type Manager struct {
	lnk Linker
	// ends is the addressing each endpoint's veth takes.
	ends map[schema.Endpoint]end
	// ledger holds every created link, tagged by a linkTag.
	ledger medium.Ledger

	// mu guards links, whose conditioning Condition changes at run time.
	mu    sync.Mutex
	links []schema.Link
}

// end is what one endpoint's veth carries: its interface's MAC and address,
// and the node's gateway, with the destinations it routes, when it lies in
// that interface's subnet.
type end struct {
	mac, address, gateway string
	routes                []string
}

// linkTag is a created link's ledger tag: its spec and the two nodes it joins.
type linkTag struct {
	spec netlink.LinkSpec
	a, b string
}

// NewManager returns a Manager over its own copy of links, addressing each
// veth from its node's interface. addrInGuest names the nodes that take their
// address and MAC inside the guest (a vm, by DHCP), whose container veth
// stays unaddressed and keeps a kernel MAC.
func NewManager(lnk Linker, links []schema.Link, nodes []schema.Node, addrInGuest map[string]bool) *Manager {
	return &Manager{lnk: lnk, links: append([]schema.Link(nil), links...), ends: endsOf(nodes, addrInGuest)}
}

// endsOf returns the addressing of every interface of nodes, skipping the
// nodes in addrInGuest.
func endsOf(nodes []schema.Node, addrInGuest map[string]bool) map[schema.Endpoint]end {
	ends := map[schema.Endpoint]end{}
	for _, n := range nodes {
		if addrInGuest[n.Name] {
			continue
		}
		routes, routed := n.GatewayRoutes(nodes)
		for _, i := range n.Interfaces {
			e := end{mac: n.EffectiveMAC(i), address: i.Address}
			if routed && inSubnet(i.Address, n.Gateway) {
				e.gateway, e.routes = n.Gateway, routes
			}
			ends[schema.Endpoint{Node: n.Name, Iface: i.Name}] = e
		}
	}
	return ends
}

// inSubnet reports whether ip lies in the subnet of the CIDR address; an
// empty or malformed address holds nothing.
func inSubnet(address, ip string) bool {
	_, subnet, err := net.ParseCIDR(address)
	return err == nil && subnet.Contains(net.ParseIP(ip))
}

// Links returns the links as they are now, conditioning included.
func (m *Manager) Links() []schema.Link {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]schema.Link(nil), m.links...)
}

// NodeLinks returns the links touching node as they are now.
func (m *Manager) NodeLinks(node string) []schema.Link {
	var links []schema.Link
	for _, l := range m.Links() {
		if l.A.Node == node || l.B.Node == node {
			links = append(links, l)
		}
	}
	return links
}

// LinkAt returns the wired link ending at node's iface as it is now, and
// whether there is one.
func (m *Manager) LinkAt(node, iface string) (schema.Link, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	i := m.wiredLinkAt(node, iface)
	if i < 0 {
		return schema.Link{}, false
	}
	return m.links[i], true
}

// wiredLinkAt returns the index of the wired link ending at node's iface, or
// -1; m.mu must be held.
func (m *Manager) wiredLinkAt(node, iface string) int {
	for i, l := range m.links {
		if l.Kind() != schema.LinkKindEthernet {
			continue
		}
		if (l.A.Node == node && l.A.Iface == iface) || (l.B.Node == node && l.B.Iface == iface) {
			return i
		}
	}
	return -1
}

// Attach wires every wired link with its current conditioning, resolving
// nodes through netnsByNode, and reports each link created. On failure the
// links it created are removed.
func (m *Manager) Attach(ctx context.Context, netnsByNode map[string]string, report func(string)) error {
	return m.attachLinks(ctx, m.Links(), netnsByNode, report)
}

// AttachNode wires only the wired links touching node, with their current
// conditioning: the counterpart of RemoveNodeLinks for a rebuilt node. On
// failure only the links it created are removed.
func (m *Manager) AttachNode(ctx context.Context, node string, netnsByNode map[string]string, report func(string)) error {
	return m.attachLinks(ctx, m.NodeLinks(node), netnsByNode, report)
}

// Teardown removes every created link in reverse order, best-effort,
// returning the first error.
func (m *Manager) Teardown(ctx context.Context) error {
	return m.ledger.ReleaseAll(ctx)
}

// RemoveNodeLinks removes, in reverse order, every created link touching
// node, best-effort, returning the first error. It needs no namespace of
// node's, which may be gone.
func (m *Manager) RemoveNodeLinks(ctx context.Context, node string) error {
	return m.ledger.ReleaseMatching(ctx, func(tag any) bool {
		t := tag.(linkTag)
		return t.a == node || t.b == node
	})
}

// attachLinks wires the wired links among links, reporting each to report
// (nil discards them). On failure it removes the links this call created and
// nothing else, and returns the error with the failing link's index, joined
// with any removal error.
func (m *Manager) attachLinks(ctx context.Context, links []schema.Link, netnsByNode map[string]string, report func(string)) error {
	// A link is identified by its A interface, which no other link can hold
	created := map[IfaceRef]bool{}
	for i, l := range links {
		// Radio links belong to the wifi medium
		if l.Kind() != schema.LinkKindEthernet {
			continue
		}
		spec, err := m.wire(ctx, l, netnsByNode)
		if err != nil {
			return errors.Join(fmt.Errorf("link %d: %w", i, err), m.unwire(ctx, created))
		}
		created[spec.A.IfaceRef] = true
		if report != nil {
			report(fmt.Sprintf("link %s:%s - %s:%s created", l.A.Node, l.A.Iface, l.B.Node, l.B.Iface))
		}
	}
	return nil
}

// wire creates l's veth pair through netnsByNode and records it on the
// ledger, returning its spec.
func (m *Manager) wire(ctx context.Context, l schema.Link, netnsByNode map[string]string) (netlink.LinkSpec, error) {
	spec, err := m.specFor(l, netnsByNode)
	if err != nil {
		return netlink.LinkSpec{}, err
	}
	if err := spec.Validate(); err != nil {
		return netlink.LinkSpec{}, err
	}
	if err := m.lnk.Create(ctx, spec); err != nil {
		return netlink.LinkSpec{}, err
	}
	release := func(ctx context.Context) error { return m.lnk.Remove(ctx, spec) }
	m.ledger.Add(medium.Resource{Tag: linkTag{spec: spec, a: l.A.Node, b: l.B.Node}, Release: release})
	return spec, nil
}

// unwire removes the created links whose A interface is in created,
// returning the first removal error; a link it cannot remove stays on the
// ledger for Teardown.
func (m *Manager) unwire(ctx context.Context, created map[IfaceRef]bool) error {
	return m.ledger.ReleaseMatching(ctx, func(tag any) bool { return created[tag.(linkTag).spec.A.IfaceRef] })
}

// Condition changes, on the running wired link that ends at node's iface,
// what the frames leaving that endpoint (outbound) and arriving at it
// (inbound) are subjected to; a zero value lifts a direction's conditioning.
// netnsByNode locates the link's two nodes. The link keeps the new values,
// through a rewire of either node too, and is returned as it now is. A
// failure leaves the link as it was: ErrNoWiredLink for an unknown endpoint,
// ErrInvalidConditioning for values the link cannot take.
func (m *Manager) Condition(ctx context.Context, node, iface string, outbound, inbound schema.Conditioning, netnsByNode map[string]string) (schema.Link, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	// Find the link and orient the two directions on it
	i := m.wiredLinkAt(node, iface)
	if i < 0 {
		return schema.Link{}, fmt.Errorf("%s:%s: %w", node, iface, ErrNoWiredLink)
	}
	old := m.links[i]
	next := old
	if old.A.Node == node && old.A.Iface == iface {
		next.AToB, next.BToA = outbound, inbound
	} else {
		next.AToB, next.BToA = inbound, outbound
	}

	// Both nodes must be placed; the endpoints were valid at deploy, so a
	// spec refused from here on is refusing the values
	spec, err := m.specFor(next, netnsByNode)
	if err != nil {
		return schema.Link{}, err
	}
	if err := spec.Validate(); err != nil {
		return schema.Link{}, fmt.Errorf("%w: %w", ErrInvalidConditioning, err)
	}

	if err := m.setEgress(ctx, spec, egress(old.AToB)); err != nil {
		return schema.Link{}, err
	}
	m.links[i] = next
	return next, nil
}

// setEgress applies each endpoint's egress of spec, A first. When B fails,
// A goes back to undoA, and an undo error is joined to B's.
func (m *Manager) setEgress(ctx context.Context, spec netlink.LinkSpec, undoA netlink.Conditioning) error {
	if err := m.lnk.SetConditioning(ctx, spec.A.IfaceRef, spec.A.Egress); err != nil {
		return err
	}
	if err := m.lnk.SetConditioning(ctx, spec.B.IfaceRef, spec.B.Egress); err != nil {
		if undoErr := m.lnk.SetConditioning(context.WithoutCancel(ctx), spec.A.IfaceRef, undoA); undoErr != nil {
			return errors.Join(err, fmt.Errorf("undo %s: %w", spec.A.Iface, undoErr))
		}
		return err
	}
	return nil
}

// specFor translates l into the unvalidated LinkSpec that wires it through
// netnsByNode, each endpoint's egress being the direction leaving it; a node
// without a namespace is an error.
func (m *Manager) specFor(l schema.Link, netnsByNode map[string]string) (netlink.LinkSpec, error) {
	nsA, ok := netnsByNode[l.A.Node]
	if !ok {
		return netlink.LinkSpec{}, fmt.Errorf("no network namespace for node %q", l.A.Node)
	}
	nsB, ok := netnsByNode[l.B.Node]
	if !ok {
		return netlink.LinkSpec{}, fmt.Errorf("no network namespace for node %q", l.B.Node)
	}
	return netlink.LinkSpec{
		A: m.endpoint(l.A, nsA, egress(l.AToB)),
		B: m.endpoint(l.B, nsB, egress(l.BToA)),
	}, nil
}

// endpoint builds the netlink endpoint of e in netns, with its addressing
// and egress out.
func (m *Manager) endpoint(e schema.Endpoint, netns string, out netlink.Conditioning) netlink.Endpoint {
	a := m.ends[e]
	return netlink.Endpoint{
		AddressSpec: netlink.AddressSpec{IfaceRef: netlink.IfaceRef{Netns: netns, Iface: e.Iface}, MAC: a.mac, Address: a.address, Gateway: a.gateway, Routes: a.routes},
		Egress:      out,
	}
}

// egress translates one direction's conditioning for the adapter.
func egress(c schema.Conditioning) netlink.Conditioning {
	return netlink.Conditioning{
		Delay:          c.Delay,
		Jitter:         c.Jitter,
		LossPercent:    c.LossPercent,
		CorruptPercent: c.CorruptPercent,
		RateBitsPerSec: c.RateBitsPerSec,
	}
}
