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
	// Create wires the link described by spec; tapped, when not nil, is called once
	// both ends have a tap, before they carry anything.
	Create(ctx context.Context, spec netlink.LinkSpec, tapped func()) error
	// Remove tears the link down; removing one endpoint removes its peer.
	Remove(ctx context.Context, spec netlink.LinkSpec) error
	// CreateUnplugged creates e's interface up and addressed, without carrier.
	CreateUnplugged(ctx context.Context, e netlink.Endpoint) error
	// RemoveInNetns removes an unplugged interface; one already gone counts
	// as removed.
	RemoveInNetns(ctx context.Context, ref netlink.IfaceRef) error
	// SetConditioning replaces what the frames ref transmits are subjected
	// to; the zero value lifts it.
	SetConditioning(ctx context.Context, ref netlink.IfaceRef, c schema.Conditioning) error
}

// ErrNoWiredLink reports an endpoint that terminates no wired link.
var ErrNoWiredLink = errors.New("no wired link at this endpoint")

// ErrNotWired reports a link that is down because the node at one of its ends
// is not running, so there is nothing to condition.
var ErrNotWired = errors.New("the link is not wired: one of its nodes is not running")

// Capture opens the captures of the two ends of l, whose nodes netnsByNode locates: each
// end has its tap (netlink.TapName) and carries nothing yet. It must not call the Manager.
type Capture func(ctx context.Context, l schema.Link, netnsByNode map[string]string)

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

	// capture opens the captures of a cable; nil captures none.
	capture Capture

	// wiring serializes the calls that create, condition and remove interfaces, so
	// each sees the ledger the previous one left.
	wiring sync.Mutex
	// ledger holds every cable and unplugged interface, tagged by a plugs.
	ledger medium.Ledger

	// declared are the links with the scenario's conditioning.
	declared []schema.Link
	// mu guards links, the same ones with the conditioning Condition gave them since.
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

// LinkState is a wired link with the conditioning it was deployed with, the scenario's,
// and with the one in force, which Condition changes.
type LinkState struct {
	Deployed, Current schema.Link
}

// plugs is a ledger tag: the endpoints a resource realises, two for a cable
// and one for an unplugged interface.
type plugs []schema.Endpoint

// NewManager returns a Manager over links, which must not change, and the wired
// interfaces of nodes. guestBridges names, per endpoint of a node that takes its address
// and MAC inside the guest (a vm, by DHCP), the bridge its launcher joins that interface
// to; the interface stays unaddressed, keeps a kernel MAC, and joins the bridge again
// when it is replaced. capture, when not nil, is called for every cable as it is wired.
func NewManager(lnk Linker, links []schema.Link, nodes []schema.Node, guestBridges map[string]map[string]string, capture Capture) *Manager {
	m := &Manager{lnk: lnk, capture: capture, declared: links, links: slices.Clone(links), ends: endsOf(nodes, guestBridges)}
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

// Links returns every wired link, in declaration order.
func (m *Manager) Links() []LinkState {
	var out []LinkState
	for i, l := range m.current() {
		if l.Kind() == schema.LinkKindEthernet {
			out = append(out, LinkState{Deployed: m.declared[i], Current: l})
		}
	}
	return out
}

// Attach wires every link that has no cable yet and whose two nodes are in
// netnsByNode, those running, with its current conditioning, then gives each node
// there the other interfaces it lacks, without a cable. It reports each one created.
// Every link and interface is tried; those of a link that fails are left without a cable.
func (m *Manager) Attach(ctx context.Context, netnsByNode map[string]string, report func(string)) (faults []medium.Fault) {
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
		report(name + " created")
	}
	return append(faults, m.fillUnplugged(ctx, netnsByNode, report)...)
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
	var tapped func()
	if m.capture != nil {
		tapped = func() { m.capture(ctx, l, netnsByNode) }
	}
	if err := m.lnk.Create(ctx, spec, tapped); err != nil {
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
		spec := m.endpoint(e, netns)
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

// Condition changes, on the running wired link that ends at end, what the frames
// leaving that endpoint (outbound) and arriving at it (inbound) are subjected to: nil
// leaves a direction as it is, and the zero value lifts its conditioning. The values must
// be valid. locate gives the network namespaces of those of the nodes it is asked for
// that run. It returns the link as it now is, which it stays through a rewire of either
// node too. A failure leaves the link as it was: ErrNoWiredLink for an endpoint no link
// ends at, ErrNotWired for a link whose cable is out because a node is down.
func (m *Manager) Condition(ctx context.Context, end schema.Endpoint, outbound, inbound *schema.Conditioning, locate func(context.Context, []string) (map[string]string, error)) (schema.Link, error) {
	m.wiring.Lock()
	defer m.wiring.Unlock()

	// Find the link and orient the two directions on it
	links := m.current()
	i := slices.IndexFunc(links, func(l schema.Link) bool {
		return l.Kind() == schema.LinkKindEthernet && (l.A == end || l.B == end)
	})
	if i < 0 {
		return schema.Link{}, ErrNoWiredLink
	}
	old := links[i]
	if !m.cabled(old) {
		return schema.Link{}, ErrNotWired
	}
	aToB, bToA := outbound, inbound
	if old.B == end {
		aToB, bToA = inbound, outbound
	}
	next := old
	if aToB != nil {
		next.AToB = *aToB
	}
	if bToA != nil {
		next.BToA = *bToA
	}

	// A node that has just ended is still cabled, until its exit is handled
	netnsByNode, err := locate(ctx, []string{old.A.Node, old.B.Node})
	if err != nil {
		return schema.Link{}, err
	}
	a, b := netnsByNode[old.A.Node], netnsByNode[old.B.Node]
	if a == "" || b == "" {
		return schema.Link{}, ErrNotWired
	}
	if err := m.recondition(ctx, IfaceRef{Netns: a, Iface: old.A.Iface}, IfaceRef{Netns: b, Iface: old.B.Iface}, old, next); err != nil {
		return schema.Link{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.links[i] = next
	return next, nil
}

// recondition takes the link whose ends are a and b from old to next, touching only the
// directions that change, A's first. When B fails, A goes back, and an error of that is
// joined to B's.
func (m *Manager) recondition(ctx context.Context, a, b IfaceRef, old, next schema.Link) error {
	set := func(ctx context.Context, ref IfaceRef, from, to schema.Conditioning) error {
		if from == to {
			return nil
		}
		return m.lnk.SetConditioning(ctx, ref, to)
	}
	if err := set(ctx, a, old.AToB, next.AToB); err != nil {
		return err
	}
	if err := set(ctx, b, old.BToA, next.BToA); err != nil {
		if undoErr := set(context.WithoutCancel(ctx), a, next.AToB, old.AToB); undoErr != nil {
			return errors.Join(err, fmt.Errorf("undo %s: %w", a.Iface, undoErr))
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
	spec := netlink.LinkSpec{A: m.endpoint(l.A, nsA), B: m.endpoint(l.B, nsB)}
	spec.A.Egress, spec.B.Egress = l.AToB, l.BToA
	return spec, nil
}

// endpoint builds the netlink endpoint of e in netns, with its addressing.
func (m *Manager) endpoint(e schema.Endpoint, netns string) netlink.Endpoint {
	a := m.ends[e]
	return netlink.Endpoint{
		AddressSpec: netlink.AddressSpec{IfaceRef: netlink.IfaceRef{Netns: netns, Iface: e.Iface}, MAC: a.mac, Address: a.address, Gateway: a.gateway, Routes: a.routes},
		Bridge:      a.bridge,
	}
}
