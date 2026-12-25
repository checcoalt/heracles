// Package hardware lends real host hardware to a scenario: a wired port
// (a macvlan sub-interface, or the whole port moved) claimed into a hardware
// node's namespace and bridged to that node's emulated links, or a real
// 802.11 radio moved into the node whose interface declares it and run as an
// access point. Everything happens from the host through the Port, Host and
// Radio ports; the node's container is only the namespace.
package hardware

import (
	"context"
	"fmt"
	"net"
	"slices"

	"heracles/backend/adapters/dot11"
	"heracles/backend/adapters/netlink"
	"heracles/backend/domain/medium"
	"heracles/backend/domain/scenario"
	"heracles/backend/schema"
)

// claimedIface names a claimed wired port inside its node's namespace;
// medium.HardwareBridge joins it to the node's links.
const claimedIface = "hw0"

// Port claims a real port and bridges it into a namespace; the netlink
// adapter's Client implements it.
type Port interface {
	// Macvlan creates a sub-interface of a host port inside a namespace,
	// leaving the port itself with the host.
	Macvlan(ctx context.Context, spec netlink.MacvlanSpec) error
	// MoveToNetns hands a whole host interface to a namespace.
	MoveToNetns(ctx context.Context, spec netlink.MoveSpec) error
	// MoveToHost returns an interface a namespace holds back to the host.
	MoveToHost(ctx context.Context, spec netlink.MoveSpec) error
	// Bridge creates a bridge inside a namespace and enslaves members to it.
	Bridge(ctx context.Context, spec netlink.BridgeSpec) error
	// AssignAddress gives an interface its MAC, address and default route.
	AssignAddress(ctx context.Context, spec netlink.AddressSpec) error
	// RemoveInNetns deletes an interface inside a namespace.
	RemoveInNetns(ctx context.Context, ref netlink.IfaceRef) error
}

// Radio claims a real 802.11 radio and runs an access point on it; the dot11
// adapter's Client, which also drives the simulated radios, implements it.
type Radio interface {
	// DiscoverRadios lists the 802.11 radios in the caller's namespace, each
	// with the interface name it currently carries.
	DiscoverRadios(ctx context.Context) ([]dot11.Radio, error)
	// PlaceRadio hands a whole radio to a namespace, naming its interface
	// iface there.
	PlaceRadio(ctx context.Context, radio dot11.Radio, netnsPath, iface string) error
	// StartAP runs hostapd on iface inside a namespace and returns how to stop
	// it.
	StartAP(ctx context.Context, node, netnsPath, iface string, cfg dot11.HostapdConfig) (dot11.Stop, error)
}

// Host is the slice of host facts the lending guards read; the host adapter's
// Probe implements it.
type Host interface {
	// InterfaceExists reports whether the host has an interface by this name.
	InterfaceExists(ctx context.Context, name string) (bool, error)
	// DefaultRouteInterfaces returns every interface carrying an up IPv4 or
	// IPv6 default route, empty when the host has none.
	DefaultRouteInterfaces(ctx context.Context) ([]string, error)
	// InterfaceForAddress returns the interface holding an IP address, empty
	// when no single interface does.
	InterfaceForAddress(ctx context.Context, ip string) (string, error)
}

// Attachment is one node's claim on a host resource, already resolved from
// the authored logical name through the host's inventory.
type Attachment struct {
	// Node is the scenario node this claim belongs to.
	Node string
	// Port is the host resource: an interface name for a wired port, a wiphy
	// name for a radio.
	Port string
	// Mode is how a wired port is claimed; empty for a radio.
	Mode schema.HardwareMode
	// Links are the node's interfaces on wired links, created by the ethernet
	// medium, that join the claimed port on its bridge; empty for a radio.
	Links []string
	// Radio is the access point a real radio runs; nil for a wired port.
	Radio *RadioClaim
}

// exclusive reports whether a takes its host resource whole: a passthrough
// port or a radio.
func (a Attachment) exclusive() bool {
	return a.Radio != nil || a.Mode == schema.HardwareModePassthrough
}

// resource names a's host resource in the host-wide medium.Claims.
func (a Attachment) resource() string {
	if a.Radio != nil {
		return "radio " + a.Port
	}
	return "port " + a.Port
}

// claim is a ledger tag: the node and the host resource of an attachment.
type claim struct{ node, resource string }

// claim returns the tag of what a takes.
func (a Attachment) claim() claim { return claim{a.Node, a.resource()} }

// RadioClaim is what a claimed radio becomes in its node.
type RadioClaim struct {
	// Iface is the name of the interface that declares the radio.
	Iface string
	// MAC is the interface's authored MAC; empty keeps the card's own.
	MAC string
	// Address is the interface's CIDR address.
	Address string
	// Gateway is the node's gateway when it lies in Address's subnet.
	Gateway string
	// Routes are the destinations the gateway carries (schema.Node.GatewayRoutes).
	Routes []string
	// Radio is the authored access point.
	Radio schema.Radio
}

// Plan is the pure shape of a scenario's hardware attachments, in node order.
type Plan struct {
	Attachments []Attachment
}

// Claims returns the host resource each attachment takes, exclusive when it
// takes it whole.
func (p Plan) Claims() []medium.Claim {
	out := make([]medium.Claim, 0, len(p.Attachments))
	for _, a := range p.Attachments {
		out = append(out, medium.Claim{Node: a.Node, Resource: a.resource(), Exclusive: a.exclusive()})
	}
	return out
}

// claimsRadio reports whether any attachment takes an 802.11 radio.
func (p Plan) claimsRadio() bool {
	return slices.ContainsFunc(p.Attachments, func(a Attachment) bool { return a.Radio != nil })
}

// BuildPlan derives a scenario's hardware plan: one attachment per hardware
// node's port and per real radio an interface declares, each logical name
// resolved through inventory. A name absent from inventory (hardware_missing)
// and a second claim of a resource held whole (hardware_taken) are the
// problems, and have no attachment.
func BuildPlan(nodes []schema.Node, links []schema.Link, inventory map[string]string) (Plan, []scenario.Problem) {
	b := planBuilder{inventory: inventory, claimedBy: map[string]Attachment{}}
	for _, n := range nodes {
		if n.Hardware != nil {
			b.add(n.Hardware.Port, Attachment{Node: n.Name, Mode: n.Hardware.Mode, Links: nodeIfaces(links, n.Name)})
		}
		for _, i := range n.Interfaces {
			if i.RealRadio() {
				b.add(i.Radio.Port, Attachment{Node: n.Name, Radio: radioClaim(n, i, nodes)})
			}
		}
	}
	return b.plan, b.problems
}

// planBuilder accumulates a Plan and the problems that keep a claim out of it.
type planBuilder struct {
	inventory map[string]string
	claimedBy map[string]Attachment
	plan      Plan
	problems  []scenario.Problem
}

// add resolves logical to a host resource and appends a for it. Macvlans may
// share a port; a passthrough port or a radio is held by one node.
func (b *planBuilder) add(logical string, a Attachment) {
	port, ok := b.inventory[logical]
	if !ok {
		b.problems = append(b.problems, scenario.HardwareMissingProblem(a.Node, logical))
		return
	}
	a.Port = port
	if other, ok := b.claimedBy[port]; ok && (a.exclusive() || other.exclusive()) {
		b.problems = append(b.problems, scenario.HardwareTakenProblem(a.Node, a.resource(), fmt.Sprintf("node %q", other.Node)))
		return
	}
	b.claimedBy[port] = a
	b.plan.Attachments = append(b.plan.Attachments, a)
}

// radioClaim returns what n's real-radio interface i becomes in n.
func radioClaim(n schema.Node, i schema.Interface, nodes []schema.Node) *RadioClaim {
	claim := &RadioClaim{Iface: i.Name, MAC: i.MAC, Address: i.Address, Radio: *i.Radio}
	if routes, routed := n.GatewayRoutes(i.Address, nodes); routed {
		claim.Gateway, claim.Routes = n.Gateway, routes
	}
	return claim
}

// nodeIfaces returns, in declaration order, node's interfaces on wired links:
// the veths the ethernet medium creates, skipping the same links it skips.
func nodeIfaces(links []schema.Link, node string) []string {
	var out []string
	for _, l := range links {
		if l.Kind() != schema.LinkKindEthernet {
			continue
		}
		if l.A.Node == node {
			out = append(out, l.A.Iface)
		}
		if l.B.Node == node {
			out = append(out, l.B.Iface)
		}
	}
	return out
}

// Manager applies a Plan to the host and gives the resources back: Prepare
// checks the host can lend them, Attach claims them once the nodes exist,
// DetachNode gives back those of a node that ended and Teardown all of them. With
// an empty plan every method is a no-op.
type Manager struct {
	port  Port
	host  Host
	radio Radio
	plan  Plan
	// apiAddress is the control plane's host:port, whose interface is never
	// lent.
	apiAddress string
	// ledger holds what was claimed, tagged with its attachment's claim.
	ledger medium.Ledger
}

// NewManager returns a Manager applying plan through port and radio, with
// host answering the guards and apiAddress the control plane's listen address.
// The caller holds plan's Claims while the Manager is in use.
func NewManager(port Port, host Host, radio Radio, plan Plan, apiAddress string) *Manager {
	return &Manager{port: port, host: host, radio: radio, plan: plan, apiAddress: apiAddress}
}

// Active reports whether the plan claims any host hardware.
func (m *Manager) Active() bool {
	return len(m.plan.Attachments) > 0
}

// Prepare checks, before any node exists, that the host has every resource
// the plan claims and can lend it: neither the interface carrying a default
// route nor the one the control plane listens on.
func (m *Manager) Prepare(ctx context.Context) error {
	if !m.Active() {
		return nil
	}
	radios, err := m.hostRadios(ctx)
	if err != nil {
		return fmt.Errorf("prepare hardware: %w", err)
	}
	return m.checkLendable(ctx, "prepare", m.plan.Attachments, radios)
}

// Reserved names the host interfaces no node may take.
type Reserved struct {
	defaultRoutes []string
	controlPlane  string
}

// ReadReserved reads which interfaces the host keeps: those carrying a default
// route, and the one holding apiAddress, the control plane's host:port, when a
// single interface does.
func ReadReserved(ctx context.Context, host Host, apiAddress string) (Reserved, error) {
	defaultRoutes, err := host.DefaultRouteInterfaces(ctx)
	if err != nil {
		return Reserved{}, fmt.Errorf("read the host's default route: %w", err)
	}
	ip, _, err := net.SplitHostPort(apiAddress)
	if err != nil {
		return Reserved{}, fmt.Errorf("read the control plane's address: %w", err)
	}
	controlPlane, err := host.InterfaceForAddress(ctx, ip)
	if err != nil {
		return Reserved{}, fmt.Errorf("resolve the control plane's interface: %w", err)
	}
	return Reserved{defaultRoutes: defaultRoutes, controlPlane: controlPlane}, nil
}

// Reason returns why the host keeps iface, or "" when it can lend it; a radio
// that carries no interface has an empty one.
func (r Reserved) Reason(iface string) string {
	switch {
	case iface == "":
		return ""
	case slices.Contains(r.defaultRoutes, iface):
		return "carries this host's default route"
	case iface == r.controlPlane:
		return "holds the control plane's address"
	}
	return ""
}

// checkLendable applies the lending guards for attachments to the host as it is
// now, naming stage in its errors. A guard that cannot read the host fails.
func (m *Manager) checkLendable(ctx context.Context, stage string, attachments []Attachment, radios map[string]dot11.Radio) error {
	reserved, err := ReadReserved(ctx, m.host, m.apiAddress)
	if err != nil {
		return fmt.Errorf("%s hardware: %w", stage, err)
	}
	for _, a := range attachments {
		iface, err := m.lentIface(ctx, a, radios)
		if err != nil {
			return fmt.Errorf("%s hardware: %w", stage, err)
		}
		if reason := reserved.Reason(iface); reason != "" {
			return fmt.Errorf("%s hardware: node %q claims %q, which %s", stage, a.Node, a.Port, reason)
		}
	}
	return nil
}

// hostRadios indexes the host's 802.11 radios by wiphy name; nil without
// asking the driver when the plan claims no radio.
func (m *Manager) hostRadios(ctx context.Context) (map[string]dot11.Radio, error) {
	if !m.plan.claimsRadio() {
		return nil, nil
	}
	observed, err := m.radio.DiscoverRadios(ctx)
	if err != nil {
		return nil, fmt.Errorf("list this host's radios: %w", err)
	}
	byPhy := make(map[string]dot11.Radio, len(observed))
	for _, r := range observed {
		byPhy[r.Phy] = r
	}
	return byPhy, nil
}

// lentIface returns the host interface a takes away from the host: the port
// itself, or the interface its radio carries (empty when it carries none). It
// fails when the host lacks the resource or cannot be probed.
func (m *Manager) lentIface(ctx context.Context, a Attachment, radios map[string]dot11.Radio) (string, error) {
	if a.Radio != nil {
		r, ok := radios[a.Port]
		if !ok {
			return "", fmt.Errorf("node %q claims radio %q, which this host does not have", a.Node, a.Port)
		}
		return r.Iface, nil
	}
	exists, err := m.host.InterfaceExists(ctx, a.Port)
	if err != nil {
		return "", fmt.Errorf("node %q: check port %q: %w", a.Node, a.Port, err)
	}
	if !exists {
		return "", fmt.Errorf("node %q claims %q, which this host does not have", a.Node, a.Port)
	}
	return a.Port, nil
}

// Attach claims, into their nodes' namespaces, the planned resources of the nodes in
// netnsByNode that are not claimed yet, after the ethernet medium created the links
// the bridges enslave. It re-runs the lending guards on them, then attaches each,
// reporting it. It stops at the first failure: only a deploy claims hardware, and
// fails with it.
func (m *Manager) Attach(ctx context.Context, netnsByNode map[string]string, report func(string)) ([]schema.Link, []medium.Fault) {
	todo := slices.DeleteFunc(slices.Clone(m.plan.Attachments), func(a Attachment) bool {
		_, running := netnsByNode[a.Node]
		return !running || m.ledger.Holds(func(tag any) bool { return tag == a.claim() })
	})
	if len(todo) == 0 {
		return nil, nil
	}
	fail := func(err error, of ...Attachment) ([]schema.Link, []medium.Fault) {
		fault := medium.Fault{Err: err}
		for _, a := range of {
			fault.Nodes = append(fault.Nodes, a.Node)
		}
		return nil, []medium.Fault{fault}
	}
	radios, err := m.hostRadios(ctx)
	if err != nil {
		return fail(fmt.Errorf("attach hardware: %w", err), todo...)
	}
	if err := m.checkLendable(ctx, "attach", todo, radios); err != nil {
		return fail(err, todo...)
	}
	for _, a := range todo {
		if err := m.attachOne(ctx, a, netnsByNode[a.Node], radios); err != nil {
			return fail(err, a)
		}
		report(attachedMessage(a))
	}
	return nil, nil
}

// DetachNode gives back what node, which does not run, had claimed.
func (m *Manager) DetachNode(ctx context.Context, node string, _ map[string]string) []medium.Fault {
	if err := m.ledger.ReleaseMatching(ctx, func(tag any) bool { return tag.(claim).node == node }); err != nil {
		return []medium.Fault{{Nodes: []string{node}, Err: err}}
	}
	return nil
}

// attachedMessage describes a claimed attachment for the deploy's progress.
func attachedMessage(a Attachment) string {
	if a.Radio != nil {
		return fmt.Sprintf("host radio %s serves node %s as access point %s", a.Port, a.Node, a.Radio.Iface)
	}
	return fmt.Sprintf("host port %s claimed by node %s (%s)", a.Port, a.Node, a.Mode)
}

// attachOne claims one node's resource: a radio becomes its interface's
// access point, a wired port is claimed and bridged onto the node's links.
func (m *Manager) attachOne(ctx context.Context, a Attachment, netns string, radios map[string]dot11.Radio) error {
	if a.Radio != nil {
		return m.attachRadio(ctx, a, netns, radios)
	}
	if err := m.claimPort(ctx, a, netns); err != nil {
		return fmt.Errorf("attach hardware: node %q: %w", a.Node, err)
	}
	return m.bridge(ctx, a, netns, append([]string{claimedIface}, a.Links...))
}

// attachRadio moves a real radio into its node, renames and addresses its
// interface as authored, and runs hostapd on it. Only hostapd goes on the
// ledger: the kernel returns the wiphy to the host when the namespace dies.
func (m *Manager) attachRadio(ctx context.Context, a Attachment, netns string, radios map[string]dot11.Radio) error {
	// checkLendable already refused a radio the host does not have
	radio, c := radios[a.Port], a.Radio
	if radio.Iface == "" {
		return fmt.Errorf("attach hardware: node %q: radio %q carries no interface to run an access point on", a.Node, a.Port)
	}
	if err := m.radio.PlaceRadio(ctx, radio, netns, c.Iface); err != nil {
		return fmt.Errorf("attach hardware: node %q: claim radio %q: %w", a.Node, a.Port, err)
	}
	spec := netlink.AddressSpec{IfaceRef: netlink.IfaceRef{Netns: netns, Iface: c.Iface}, MAC: c.MAC, Address: c.Address, Gateway: c.Gateway, Routes: c.Routes}
	if err := m.port.AssignAddress(ctx, spec); err != nil {
		return fmt.Errorf("attach hardware: node %q: address radio %q: %w", a.Node, c.Iface, err)
	}

	// Run the authored access point and record how to stop it
	stop, err := m.radio.StartAP(ctx, a.Node, netns, c.Iface, medium.AccessPoint(c.Radio))
	if err != nil {
		return fmt.Errorf("attach hardware: node %q: start access point: %w", a.Node, err)
	}
	m.ledger.Add(medium.Resource{Tag: a.claim(), Release: stop})
	return nil
}

// bridge creates the node's bridge with the given members and records how to
// remove it.
func (m *Manager) bridge(ctx context.Context, a Attachment, netns string, members []string) error {
	spec := netlink.BridgeSpec{Netns: netns, Name: medium.HardwareBridge, Members: members}
	if err := m.port.Bridge(ctx, spec); err != nil {
		return fmt.Errorf("attach hardware: node %q: bridge: %w", a.Node, err)
	}
	m.ledger.Add(medium.Resource{
		Tag: a.claim(),
		Release: func(ctx context.Context) error {
			return m.port.RemoveInNetns(ctx, netlink.IfaceRef{Netns: netns, Iface: medium.HardwareBridge})
		},
	})
	return nil
}

// claimPort takes the host port into the node's namespace and records how to give
// it back: a passthrough port moves back to the host under its host name, a
// macvlan sub-interface is deleted.
func (m *Manager) claimPort(ctx context.Context, a Attachment, netns string) error {
	if a.Mode == schema.HardwareModePassthrough {
		spec := netlink.MoveSpec{HostName: a.Port, Netns: netns, Iface: claimedIface}
		if err := m.port.MoveToNetns(ctx, spec); err != nil {
			return err
		}
		m.ledger.Add(medium.Resource{
			Tag:     a.claim(),
			Release: func(ctx context.Context) error { return m.port.MoveToHost(ctx, spec) },
		})
		return nil
	}

	spec := netlink.MacvlanSpec{Parent: a.Port, Netns: netns, Iface: claimedIface}
	if err := m.port.Macvlan(ctx, spec); err != nil {
		return err
	}
	m.ledger.Add(medium.Resource{
		Tag: a.claim(),
		Release: func(ctx context.Context) error {
			return m.port.RemoveInNetns(ctx, netlink.IfaceRef{Netns: netns, Iface: claimedIface})
		},
	})
	return nil
}

// Teardown releases every resource Attach recorded, in reverse acquisition
// order and best-effort, and returns the first release error.
func (m *Manager) Teardown(ctx context.Context) error {
	return m.ledger.ReleaseAll(ctx)
}
