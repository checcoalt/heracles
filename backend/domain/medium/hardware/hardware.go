// Package hardware lends real host hardware to a scenario: a wired port
// (a macvlan sub-interface, or the whole port moved) claimed into a hardware
// node's namespace and bridged to that node's emulated links, or a real
// 802.11 radio moved into the node whose interface declares it and run as an
// access point. Everything happens from the host through the Port, Host and
// Radio ports; the node's container is only the namespace.
package hardware

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"sync"
	"time"

	"heracles/backend/adapters/dot11"
	"heracles/backend/adapters/netlink"
	"heracles/backend/domain/medium"
	"heracles/backend/schema"
)

// claimedIface names a claimed wired port inside its node's namespace, and
// bridgeIface the bridge joining it to the node's links.
const (
	claimedIface = "hw0"
	bridgeIface  = "hwbr0"
)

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
	// RenameIn waits for an interface to appear in its namespace, then
	// renames it.
	RenameIn(ctx context.Context, ref netlink.IfaceRef, to string, wait, poll time.Duration) error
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
	// MovePhyToNetns hands a whole radio to a namespace.
	MovePhyToNetns(ctx context.Context, phy, netnsPath string) error
	// RadioIface returns the name radio's interface carries in the namespace
	// it was moved to, found by the wiphy's identity.
	RadioIface(ctx context.Context, netnsPath string, radio dot11.Radio, wait, poll time.Duration) (string, error)
	// StartAP runs hostapd on iface inside a namespace, tracked under
	// (node, iface).
	StartAP(ctx context.Context, node, netnsPath, iface string, cfg dot11.HostapdConfig) error
	// StopDaemon stops the daemon started for (node, iface), tolerating one
	// that is not running.
	StopDaemon(ctx context.Context, node, iface string) error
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

// resource names a's host resource in the host-wide Claims.
func (a Attachment) resource() string {
	if a.Radio != nil {
		return "radio " + a.Port
	}
	return "port " + a.Port
}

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

// RenameWait bounds the wait for a moved radio's interface to appear in its
// new namespace.
type RenameWait struct {
	Timeout time.Duration
	Poll    time.Duration
}

// Plan is the pure shape of a scenario's hardware attachments, in node order.
type Plan struct {
	Attachments []Attachment
}

// claims returns the host resource each attachment takes, and whether it
// takes it whole.
func (p Plan) claims() []claim {
	out := make([]claim, 0, len(p.Attachments))
	for _, a := range p.Attachments {
		out = append(out, claim{resource: a.resource(), exclusive: a.exclusive()})
	}
	return out
}

// claimsRadio reports whether any attachment takes an 802.11 radio.
func (p Plan) claimsRadio() bool {
	return slices.ContainsFunc(p.Attachments, func(a Attachment) bool { return a.Radio != nil })
}

// BuildPlan derives a scenario's hardware plan: one attachment per hardware
// node's port and per real radio an interface declares, each logical name
// resolved through inventory. It fails on a name absent from inventory, on an
// unknown hardware kind, and on a second claim of a resource held whole.
func BuildPlan(nodes []schema.Node, links []schema.Link, inventory map[string]string) (Plan, error) {
	b := planBuilder{inventory: inventory, claimedBy: map[string]Attachment{}}
	for _, n := range nodes {
		if n.Hardware != nil {
			if err := b.addWired(n, links); err != nil {
				return Plan{}, err
			}
		}
		for _, i := range n.Interfaces {
			if !i.RealRadio() {
				continue
			}
			if err := b.add(i.Radio.Port, Attachment{Node: n.Name, Radio: radioClaim(n, i, nodes)}); err != nil {
				return Plan{}, err
			}
		}
	}
	return b.plan, nil
}

// planBuilder accumulates a Plan, resolving each logical name and refusing a
// second claim of a host resource held whole.
type planBuilder struct {
	inventory map[string]string
	claimedBy map[string]Attachment
	plan      Plan
}

// addWired adds n's hardware port, bridged to n's interfaces on wired links.
func (b *planBuilder) addWired(n schema.Node, links []schema.Link) error {
	if n.Hardware.Kind != schema.HardwareKindEthernet {
		return fmt.Errorf("node %q: unknown hardware kind %q", n.Name, n.Hardware.Kind)
	}
	return b.add(n.Hardware.Port, Attachment{Node: n.Name, Mode: n.Hardware.Mode, Links: nodeIfaces(links, n.Name)})
}

// add resolves logical to a host resource and appends a for it. Macvlans may
// share a port; a passthrough port or a radio is held by one node.
func (b *planBuilder) add(logical string, a Attachment) error {
	port, ok := b.inventory[logical]
	if !ok {
		return fmt.Errorf("node %q: no host port named %q in this host's inventory", a.Node, logical)
	}
	a.Port = port
	if other, ok := b.claimedBy[port]; ok && (a.exclusive() || other.exclusive()) {
		return fmt.Errorf("node %q: host port %q is already claimed by node %q", a.Node, port, other.Node)
	}
	b.claimedBy[port] = a
	b.plan.Attachments = append(b.plan.Attachments, a)
	return nil
}

// radioClaim returns what n's real-radio interface i becomes in n, with n's
// gateway and its routes when the gateway lies in i's subnet.
func radioClaim(n schema.Node, i schema.Interface, nodes []schema.Node) *RadioClaim {
	claim := &RadioClaim{Iface: i.Name, MAC: i.MAC, Address: i.Address, Radio: *i.Radio}
	if routes, routed := n.GatewayRoutes(nodes); routed && inSubnet(i.Address, n.Gateway) {
		claim.Gateway, claim.Routes = n.Gateway, routes
	}
	return claim
}

// inSubnet reports whether ip lies in the subnet of the CIDR address; false
// for an empty or malformed address.
func inSubnet(address, ip string) bool {
	if address == "" {
		return false
	}
	_, subnet, err := net.ParseCIDR(address)
	return err == nil && subnet.Contains(net.ParseIP(ip))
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

// Claims is the host-wide record of the host resources scenarios hold, so a
// resource held whole (a passthrough port, a radio) is never shared with
// another scenario, while macvlans of several scenarios share a port. Build
// it with NewClaims.
type Claims struct {
	mu   sync.Mutex
	held map[string]*holding
}

// claim is one Manager's request for a host resource.
type claim struct {
	resource  string
	exclusive bool
}

// holding is the Managers holding one host resource, never empty, and
// whether one of them holds it whole.
type holding struct {
	exclusive bool
	holders   map[*Manager]struct{}
}

// NewClaims returns an empty record.
func NewClaims() *Claims {
	return &Claims{held: map[string]*holding{}}
}

// take records every claim as held by m, all or none; m holds nothing yet. A
// claim fails when its resource is held and either side takes it whole.
func (c *Claims) take(m *Manager, claims []claim) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, cl := range claims {
		if h, ok := c.held[cl.resource]; ok && (cl.exclusive || h.exclusive) {
			return fmt.Errorf("%s is held by another scenario", cl.resource)
		}
	}
	for _, cl := range claims {
		h, ok := c.held[cl.resource]
		if !ok {
			h = &holding{holders: map[*Manager]struct{}{}}
			c.held[cl.resource] = h
		}
		h.exclusive = h.exclusive || cl.exclusive
		h.holders[m] = struct{}{}
	}
	return nil
}

// release forgets m as a holder of every resource, and the resources nobody
// holds any more.
func (c *Claims) release(m *Manager) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for resource, h := range c.held {
		delete(h.holders, m)
		if len(h.holders) == 0 {
			delete(c.held, resource)
		}
	}
}

// Manager applies a Plan to the host and gives the resources back: Prepare
// checks the host can lend them, Attach claims them once the nodes exist,
// Teardown releases them. With an empty plan every method is a no-op.
type Manager struct {
	port  Port
	host  Host
	radio Radio
	wait  RenameWait
	plan  Plan
	// apiAddress is the control plane's host:port, whose interface is never
	// lent; empty disables that guard.
	apiAddress string
	claims     *Claims
	ledger     medium.Ledger
}

// NewManager returns a Manager applying plan through port and radio, with
// host answering the guards, wait bounding a moved radio's rename, apiAddress
// the control plane's listen address, and claims the host-wide record shared
// by every scenario's Manager.
func NewManager(port Port, host Host, radio Radio, wait RenameWait, plan Plan, apiAddress string, claims *Claims) *Manager {
	return &Manager{port: port, host: host, radio: radio, wait: wait, plan: plan, apiAddress: apiAddress, claims: claims}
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
	return m.checkLendable(ctx, "prepare", radios)
}

// checkLendable applies the lending guards to the host as it is now, naming
// stage in its errors. A guard that cannot read the host fails.
func (m *Manager) checkLendable(ctx context.Context, stage string, radios map[string]dot11.Radio) error {
	defaultRoutes, err := m.host.DefaultRouteInterfaces(ctx)
	if err != nil {
		return fmt.Errorf("%s hardware: read the host's default route: %w", stage, err)
	}
	controlPlane, err := m.controlPlaneIface(ctx)
	if err != nil {
		return fmt.Errorf("%s hardware: %w", stage, err)
	}
	for _, a := range m.plan.Attachments {
		iface, err := m.lentIface(ctx, a, radios)
		if err != nil {
			return fmt.Errorf("%s hardware: %w", stage, err)
		}
		if slices.Contains(defaultRoutes, iface) {
			return fmt.Errorf("%s hardware: node %q claims %q, which carries this host's default route", stage, a.Node, a.Port)
		}
		if controlPlane != "" && iface == controlPlane {
			return fmt.Errorf("%s hardware: node %q claims %q, which the control plane listens on", stage, a.Node, a.Port)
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

// controlPlaneIface returns the interface the control plane's listen address
// sits on, or "" when no single one does: an empty or malformed address, a
// wildcard or a loopback bind.
func (m *Manager) controlPlaneIface(ctx context.Context) (string, error) {
	if m.apiAddress == "" {
		return "", nil
	}
	host, _, err := net.SplitHostPort(m.apiAddress)
	if err != nil {
		return "", nil
	}
	iface, err := m.host.InterfaceForAddress(ctx, host)
	if err != nil {
		return "", fmt.Errorf("resolve the control plane's interface: %w", err)
	}
	return iface, nil
}

// Attach claims every planned resource into its node's namespace, after the
// ethernet medium created the links the bridges enslave. It re-runs the
// lending guards, takes its resources in the host-wide Claims, then
// attaches each node, reporting it; on any failure it releases everything
// already claimed.
func (m *Manager) Attach(ctx context.Context, netnsByNode map[string]string, report func(string)) error {
	if !m.Active() {
		return nil
	}
	radios, err := m.hostRadios(ctx)
	if err != nil {
		return fmt.Errorf("attach hardware: %w", err)
	}
	if err := m.checkLendable(ctx, "attach", radios); err != nil {
		return err
	}
	if err := m.claims.take(m, m.plan.claims()); err != nil {
		return fmt.Errorf("attach hardware: %w", err)
	}
	for _, a := range m.plan.Attachments {
		netns, ok := netnsByNode[a.Node]
		if !ok {
			return m.rollback(ctx, fmt.Errorf("attach hardware: no namespace for node %q", a.Node))
		}
		if err := m.attachOne(ctx, a, netns, radios); err != nil {
			return m.rollback(ctx, err)
		}
		if report != nil {
			report(attachedMessage(a))
		}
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

// rollback releases what a failed Attach claimed and returns cause joined to
// any release error, since the ledger forgets a release that fails.
func (m *Manager) rollback(ctx context.Context, cause error) error {
	return errors.Join(cause, m.Teardown(ctx))
}

// attachOne claims one node's resource: a radio becomes its interface's
// access point, a wired port is claimed and bridged onto the node's links.
func (m *Manager) attachOne(ctx context.Context, a Attachment, netns string, radios map[string]dot11.Radio) error {
	if a.Radio != nil {
		return m.attachRadio(ctx, a, netns, radios)
	}
	if err := m.claim(ctx, a, netns); err != nil {
		return fmt.Errorf("attach hardware: node %q: %w", a.Node, err)
	}
	return m.bridge(ctx, a, netns, append([]string{claimedIface}, a.Links...))
}

// attachRadio moves a real radio into its node, renames and addresses its
// interface as authored, and runs hostapd on it. Only hostapd goes on the
// ledger: the kernel returns the wiphy to the host when the namespace dies.
func (m *Manager) attachRadio(ctx context.Context, a Attachment, netns string, radios map[string]dot11.Radio) error {
	// Resolve the interface the wiphy carries on the host; checkLendable
	// already refused a radio the host does not have
	radio := radios[a.Port]
	if radio.Iface == "" {
		return fmt.Errorf("attach hardware: node %q: radio %q carries no interface to run an access point on", a.Node, a.Port)
	}

	// Move the radio, then find its interface by wiphy: the kernel renames it
	// when the node already holds its host name
	if err := m.radio.MovePhyToNetns(ctx, a.Port, netns); err != nil {
		return fmt.Errorf("attach hardware: node %q: claim radio %q: %w", a.Node, a.Port, err)
	}
	current, err := m.radio.RadioIface(ctx, netns, radio, m.wait.Timeout, m.wait.Poll)
	if err != nil {
		return fmt.Errorf("attach hardware: node %q: find radio %q: %w", a.Node, a.Port, err)
	}

	// Give the interface its authored name, MAC, address and gateway
	c := a.Radio
	if err := m.port.RenameIn(ctx, netlink.IfaceRef{Netns: netns, Iface: current}, c.Iface, m.wait.Timeout, m.wait.Poll); err != nil {
		return fmt.Errorf("attach hardware: node %q: rename radio %q to %q: %w", a.Node, a.Port, c.Iface, err)
	}
	spec := netlink.AddressSpec{IfaceRef: netlink.IfaceRef{Netns: netns, Iface: c.Iface}, MAC: c.MAC, Address: c.Address, Gateway: c.Gateway, Routes: c.Routes}
	if err := m.port.AssignAddress(ctx, spec); err != nil {
		return fmt.Errorf("attach hardware: node %q: address radio %q: %w", a.Node, c.Iface, err)
	}

	// Run the authored access point and record how to stop it
	if err := m.radio.StartAP(ctx, a.Node, netns, c.Iface, medium.AccessPoint(c.Radio)); err != nil {
		return fmt.Errorf("attach hardware: node %q: start access point: %w", a.Node, err)
	}
	node, iface := a.Node, c.Iface
	m.ledger.Add(medium.Resource{
		Release: func(ctx context.Context) error { return m.radio.StopDaemon(ctx, node, iface) },
	})
	return nil
}

// bridge creates the node's bridge with the given members and records how to
// remove it.
func (m *Manager) bridge(ctx context.Context, a Attachment, netns string, members []string) error {
	spec := netlink.BridgeSpec{Netns: netns, Name: bridgeIface, Members: members}
	if err := m.port.Bridge(ctx, spec); err != nil {
		return fmt.Errorf("attach hardware: node %q: bridge: %w", a.Node, err)
	}
	m.ledger.Add(medium.Resource{
		Release: func(ctx context.Context) error {
			return m.port.RemoveInNetns(ctx, netlink.IfaceRef{Netns: netns, Iface: bridgeIface})
		},
	})
	return nil
}

// claim takes the host port into the node's namespace and records how to give
// it back: a passthrough port moves back to the host under its host name, a
// macvlan sub-interface is deleted.
func (m *Manager) claim(ctx context.Context, a Attachment, netns string) error {
	if a.Mode == schema.HardwareModePassthrough {
		spec := netlink.MoveSpec{HostName: a.Port, Netns: netns, Iface: claimedIface}
		if err := m.port.MoveToNetns(ctx, spec); err != nil {
			return err
		}
		m.ledger.Add(medium.Resource{
			Release: func(ctx context.Context) error { return m.port.MoveToHost(ctx, spec) },
		})
		return nil
	}

	spec := netlink.MacvlanSpec{Parent: a.Port, Netns: netns, Iface: claimedIface}
	if err := m.port.Macvlan(ctx, spec); err != nil {
		return err
	}
	m.ledger.Add(medium.Resource{
		Release: func(ctx context.Context) error {
			return m.port.RemoveInNetns(ctx, netlink.IfaceRef{Netns: netns, Iface: claimedIface})
		},
	})
	return nil
}

// Teardown releases every resource Attach recorded, in reverse acquisition
// order and best-effort, frees the host-wide claims, and returns the first
// release error.
func (m *Manager) Teardown(ctx context.Context) error {
	err := m.ledger.ReleaseAll(ctx)
	m.claims.release(m)
	return err
}
