// Package ethernet is the switched-Ethernet medium: it gives every node its
// wired interfaces, joined two by two by the scenario's links or unplugged,
// conditions each direction of a link, and takes a node that ended out of its
// cables. Kernel access goes through the Linker port.
package ethernet

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"

	"heracles/backend/adapters/netlink"
	"heracles/backend/domain/medium"
	"heracles/backend/schema"
)

// IfaceRef names one interface inside one network namespace.
type IfaceRef = netlink.IfaceRef

// Linker creates, conditions and removes wired interfaces, as the two ends of
// a veth link or unplugged; the netlink adapter's Client satisfies it.
type Linker interface {
	// Create wires the link described by spec.
	Create(ctx context.Context, spec netlink.LinkSpec) error
	// Remove tears the link down; removing one endpoint removes its peer.
	Remove(ctx context.Context, spec netlink.LinkSpec) error
	// CreateUnplugged creates e's interface up and addressed, without carrier.
	CreateUnplugged(ctx context.Context, e netlink.Endpoint) error
	// RemoveInNetns removes an unplugged interface; one already gone counts
	// as removed.
	RemoveInNetns(ctx context.Context, ref netlink.IfaceRef) error
	// SetConditioning replaces what the frames ref transmits are subjected
	// to; the zero value lifts it.
	SetConditioning(ctx context.Context, ref netlink.IfaceRef, c netlink.Conditioning) error
}

// ErrNoWiredLink reports an endpoint that terminates no wired link.
var ErrNoWiredLink = errors.New("no wired link at this endpoint")

// ErrNotWired reports a link that is down because the node at one of its ends
// is not running, so there is nothing to condition.
var ErrNotWired = errors.New("the link is not wired: one of its nodes is not running")

// ErrInvalidConditioning reports conditioning values a link cannot take.
var ErrInvalidConditioning = errors.New("invalid link conditioning")

// Manager gives a scenario's nodes their wired interfaces through a Linker.
// An interface belongs to its node, whether or not a link plugs a cable into
// it: every declared one exists in a running node, as a cable's end or
// unplugged. The Manager owns the links' current conditioning and removes what
// it created, all or one node's, in reverse creation order.
type Manager struct {
	lnk Linker
	// ends is what each wired interface carries, and wired lists them in
	// declaration order.
	ends  map[schema.Endpoint]end
	wired []schema.Endpoint

	// wiring serializes the calls that create and remove interfaces, so each
	// sees the ledger the previous one left.
	wiring sync.Mutex
	// ledger holds every cable and unplugged interface, tagged by a plugs.
	ledger medium.Ledger

	// mu guards links, whose conditioning Condition changes at run time.
	mu    sync.Mutex
	links []schema.Link
}

// end is what one wired interface carries: its MAC and address, the node's
// gateway, with the destinations it routes, when it lies in the interface's
// subnet, and the bridge it joins in a guest's container or in a hardware node.
type end struct {
	mac, address, gateway string
	routes                []string
	bridge                string
}

// plugs is a ledger tag: the endpoints a resource realises, two for a cable
// and one for an unplugged interface.
type plugs []schema.Endpoint

// NewManager returns a Manager over its own copy of links and the wired
// interfaces of nodes. guestBridges names, per endpoint of a node that takes
// its address and MAC inside the guest (a vm, by DHCP), the bridge its
// launcher joins that interface to; the interface stays unaddressed, keeps a
// kernel MAC, and joins the bridge again when it is replaced.
func NewManager(lnk Linker, links []schema.Link, nodes []schema.Node, guestBridges map[string]map[string]string) *Manager {
	m := &Manager{lnk: lnk, links: append([]schema.Link(nil), links...), ends: endsOf(nodes, guestBridges)}
	for _, n := range nodes {
		for _, i := range n.Interfaces {
			if !i.Wireless() {
				m.wired = append(m.wired, schema.Endpoint{Node: n.Name, Iface: i.Name})
			}
		}
	}
	return m
}

// endsOf returns what every interface of nodes carries; those of a node in
// guestBridges carry only their bridge, and those of a hardware node join the
// lent port's, which the hardware medium makes after the first cables.
func endsOf(nodes []schema.Node, guestBridges map[string]map[string]string) map[schema.Endpoint]end {
	ends := map[schema.Endpoint]end{}
	for _, n := range nodes {
		bridges, inGuest := guestBridges[n.Name]
		for _, i := range n.Interfaces {
			e := end{mac: n.EffectiveMAC(i), address: i.Address}
			if routes, routed := n.GatewayRoutes(i.Address, nodes); routed {
				e.gateway, e.routes = n.Gateway, routes
			}
			switch {
			case inGuest:
				e = end{bridge: bridges[i.Name]}
			case n.Hardware != nil:
				e.bridge = medium.HardwareBridge
			}
			ends[schema.Endpoint{Node: n.Name, Iface: i.Name}] = e
		}
	}
	return ends
}

// current returns every link as it is now.
func (m *Manager) current() []schema.Link {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.links)
}

// NodeLinks returns the links touching node as they are now.
func (m *Manager) NodeLinks(node string) []schema.Link {
	return slices.DeleteFunc(m.current(), func(l schema.Link) bool { return l.A.Node != node && l.B.Node != node })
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

// Attach wires every link that has no cable yet and whose two nodes are in
// netnsByNode, those running, with its current conditioning, then gives each node
// there the other interfaces it lacks, without a cable. It reports each one created
// and returns the links it wired. Every link and interface is tried; those of a link
// that fails are left without a cable.
func (m *Manager) Attach(ctx context.Context, netnsByNode map[string]string, report func(string)) (cabled []schema.Link, faults []medium.Fault) {
	m.wiring.Lock()
	defer m.wiring.Unlock()
	for _, l := range m.current() {
		_, a := netnsByNode[l.A.Node]
		_, b := netnsByNode[l.B.Node]
		// Radio links belong to the wifi medium
		if !a || !b || l.Kind() != schema.LinkKindEthernet || m.cabled(l) {
			continue
		}
		name := fmt.Sprintf("link %s:%s - %s:%s", l.A.Node, l.A.Iface, l.B.Node, l.B.Iface)
		if err := m.wire(ctx, l, netnsByNode); err != nil {
			faults = append(faults, medium.Fault{Nodes: []string{l.A.Node, l.B.Node}, Err: fmt.Errorf("%s: %w", name, err)})
			continue
		}
		cabled = append(cabled, l)
		report(name + " created")
	}
	return cabled, append(faults, m.fillUnplugged(ctx, netnsByNode, report)...)
}

// DetachNode removes the interfaces of node, which does not run, and pulls its
// cables out of its neighbours, whose own interfaces stay, unplugged: those in
// netnsByNode, the namespaces of the nodes that run. It is best-effort.
func (m *Manager) DetachNode(ctx context.Context, node string, netnsByNode map[string]string) []medium.Fault {
	m.wiring.Lock()
	defer m.wiring.Unlock()
	var faults []medium.Fault
	if err := m.release(ctx, func(e schema.Endpoint) bool { return e.Node == node }); err != nil {
		faults = append(faults, medium.Fault{Nodes: []string{node}, Err: err})
	}
	return append(faults, m.fillUnplugged(context.WithoutCancel(ctx), netnsByNode, func(string) {})...)
}

// Teardown removes every cable and unplugged interface in reverse order,
// best-effort, returning the first error.
func (m *Manager) Teardown(ctx context.Context) error {
	m.wiring.Lock()
	defer m.wiring.Unlock()
	return m.ledger.ReleaseAll(ctx)
}

// wire creates l's veth pair through netnsByNode and records it on the
// ledger. The unplugged interfaces holding its names are removed first.
func (m *Manager) wire(ctx context.Context, l schema.Link, netnsByNode map[string]string) error {
	spec, err := m.specFor(l, netnsByNode)
	if err != nil {
		return err
	}
	if err := spec.Validate(); err != nil {
		return err
	}
	if err := m.release(ctx, func(e schema.Endpoint) bool { return e == l.A || e == l.B }); err != nil {
		return err
	}
	if err := m.lnk.Create(ctx, spec); err != nil {
		return err
	}
	release := func(ctx context.Context) error { return m.lnk.Remove(ctx, spec) }
	m.ledger.Add(medium.Resource{Tag: plugs{l.A, l.B}, Release: release})
	return nil
}

// fillUnplugged creates, unplugged, every wired interface that nothing on the
// ledger realises, on the nodes in netnsByNode, reporting each to report. Every
// interface is tried.
func (m *Manager) fillUnplugged(ctx context.Context, netnsByNode map[string]string, report func(string)) (faults []medium.Fault) {
	for _, e := range m.wired {
		netns, running := netnsByNode[e.Node]
		if !running || m.ledger.Holds(realises(func(held schema.Endpoint) bool { return held == e })) {
			continue
		}
		spec := m.endpoint(e, netns, netlink.Conditioning{})
		if err := m.lnk.CreateUnplugged(ctx, spec); err != nil {
			faults = append(faults, medium.Fault{Nodes: []string{e.Node}, Err: fmt.Errorf("interface %s:%s: %w", e.Node, e.Iface, err)})
			continue
		}
		release := func(ctx context.Context) error { return m.lnk.RemoveInNetns(ctx, spec.IfaceRef) }
		m.ledger.Add(medium.Resource{Tag: plugs{e}, Release: release})
		report(fmt.Sprintf("interface %s:%s created, no cable", e.Node, e.Iface))
	}
	return faults
}

// release removes, in reverse order, what realises an endpoint match accepts,
// best-effort, returning the first error; what it cannot remove stays on the
// ledger for Teardown.
func (m *Manager) release(ctx context.Context, match func(schema.Endpoint) bool) error {
	return m.ledger.ReleaseMatching(ctx, realises(match))
}

// realises matches the ledger tags of what realises an endpoint match accepts.
func realises(match func(schema.Endpoint) bool) func(tag any) bool {
	return func(tag any) bool { return slices.ContainsFunc(tag.(plugs), match) }
}

// cabled reports whether l's veth pair exists now.
func (m *Manager) cabled(l schema.Link) bool {
	return m.ledger.Holds(func(tag any) bool { return slices.Equal(tag.(plugs), plugs{l.A, l.B}) })
}

// Condition changes, on the running wired link that ends at node's iface,
// what the frames leaving that endpoint (outbound) and arriving at it
// (inbound) are subjected to; a zero value lifts a direction's conditioning.
// netnsByNode locates the link's two nodes. The link keeps the new values,
// through a rewire of either node too, and is returned as it now is. A
// failure leaves the link as it was: ErrNoWiredLink for an endpoint no link
// ends at, ErrNotWired for a link whose cable is out because a node is down,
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
	if !m.cabled(old) {
		return schema.Link{}, fmt.Errorf("%s:%s: %w", node, iface, ErrNotWired)
	}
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
		Bridge:      a.bridge,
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
