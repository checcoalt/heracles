package netlink

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/netip"
	"slices"
	"strings"

	"heracles/backend/adapters/internal/nsthread"
	"heracles/backend/logging"
	"heracles/backend/schema"

	nl "github.com/vishvananda/netlink"
	nlattr "github.com/vishvananda/netlink/nl"
	"github.com/vishvananda/netns"
	"golang.org/x/sys/unix"
)

// hostNetnsPath is the process's own network namespace: the host's, since only
// nsthread's locked threads ever leave it.
const hostNetnsPath = "/proc/self/ns/net"

// Client drives namespace networking through netlink. It is stateless beyond
// the netem queue length, and traces each operation on the logger ctx carries.
type Client struct {
	// netemLimit is the queue, in frames, of every netem qdisc.
	netemLimit uint32
}

// New returns a Client whose netem qdiscs queue up to netemLimit frames.
func New(netemLimit uint32) *Client {
	return &Client{netemLimit: netemLimit}
}

// Create realises spec: a veth pair born with each end in its namespace, then brought
// up, addressed and conditioned. With tapped not nil both ends get a tap (TapName)
// first, and tapped is called while they are still down, so a capture it opens misses
// nothing. On failure no interface is left behind.
func (c *Client) Create(ctx context.Context, spec LinkSpec, tapped func()) error {
	err := c.create(ctx, spec, tapped)
	logging.Trace(ctx, nil, "create link", "iface_a", spec.A.Iface, "netns_a", spec.A.Netns,
		"iface_b", spec.B.Iface, "netns_b", spec.B.Netns, "failed", err != nil)
	if err != nil {
		return fmt.Errorf("create link %s-%s: %w", spec.A.Iface, spec.B.Iface, err)
	}
	return nil
}

// create validates spec, creates the pair, then configures each end.
func (c *Client) create(ctx context.Context, spec LinkSpec, tapped func()) (err error) {
	if err := spec.Validate(); err != nil {
		return err
	}
	hA, err := handleAt(ctx, spec.A.Netns)
	if err != nil {
		return err
	}
	defer hA.Close()
	nsB, err := nsthread.Open(ctx, spec.B.Netns)
	if err != nil {
		return err
	}
	defer func() { _ = nsB.Close() }()
	hB, err := nl.NewHandleAt(nsB)
	if err != nil {
		return err
	}
	defer hB.Close()

	if err := addVeth(hA, nsB, spec); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = errors.Join(removeEndpoint(ctx, spec.A), removeEndpoint(ctx, spec.B))
		}
	}()
	if tapped != nil {
		if err := errors.Join(addTap(hA, spec.A.Iface), addTap(hB, spec.B.Iface)); err != nil {
			return err
		}
		tapped()
	}
	if err := c.configure(ctx, hA, spec.A); err != nil {
		return fmt.Errorf("configure endpoint A: %w", err)
	}
	if err := c.configure(ctx, hB, spec.B); err != nil {
		return fmt.Errorf("configure endpoint B: %w", err)
	}
	return nil
}

// addVeth creates spec's pair in one request, through h on A's namespace: a
// name already taken on either side fails it whole.
func addVeth(h *nl.Handle, nsB netns.NsHandle, spec LinkSpec) error {
	la := nl.NewLinkAttrs()
	la.Name = spec.A.Iface
	// NewVeth sets the peer's queue length; a zero one breaks raw-socket GOOSE
	veth := nl.NewVeth(la)
	veth.PeerName, veth.PeerNamespace = spec.B.Iface, nl.NsFd(nsB)
	// Validate parsed both MACs; an empty one leaves the kernel's choice
	veth.HardwareAddr, _ = net.ParseMAC(spec.A.MAC)
	veth.PeerHardwareAddr, _ = net.ParseMAC(spec.B.MAC)
	if err := h.LinkAdd(veth); err != nil {
		return fmt.Errorf("create veth: %w", err)
	}
	return nil
}

// configure brings e's interface up through h, on its namespace, then
// addresses, conditions and bridges it.
func (c *Client) configure(ctx context.Context, h *nl.Handle, e Endpoint) error {
	link, err := h.LinkByName(e.Iface)
	if err != nil {
		return err
	}
	if err := h.LinkSetUp(link); err != nil {
		return fmt.Errorf("bring it up: %w", err)
	}
	if err := assignAddress(h, link, e.Address, e.Gateway, e.Routes); err != nil {
		return err
	}
	if !e.Egress.IsZero() {
		if err := replaceNetem(ctx, e.Netns, netemQdisc(link.Attrs().Index, e.Egress, c.netemLimit)); err != nil {
			return err
		}
	}
	return joinBridge(h, link, e.Bridge)
}

// joinBridge attaches link to the bridge named name through h; an empty name
// or a bridge that does not exist leaves it alone.
func joinBridge(h *nl.Handle, link nl.Link, name string) error {
	if name == "" {
		return nil
	}
	br, err := h.LinkByName(name)
	if errors.As(err, new(nl.LinkNotFoundError)) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("find bridge %q: %w", name, err)
	}
	if err := h.LinkSetMaster(link, br); err != nil {
		return fmt.Errorf("join %q to bridge %q: %w", link.Attrs().Name, name, err)
	}
	return nil
}

// CreateUnplugged creates e as a card with no cable in it: present, up and
// addressed, without carrier. It lives in e's namespace alone and dies with
// it. On failure no interface is left behind. RemoveInNetns undoes it.
func (c *Client) CreateUnplugged(ctx context.Context, e Endpoint) error {
	err := createUnplugged(ctx, e)
	logging.Trace(ctx, nil, "create unplugged interface", "iface", e.Iface, "netns", e.Netns, "mac", e.MAC,
		"address", e.Address, "gateway", e.Gateway, "failed", err != nil)
	if err != nil {
		return fmt.Errorf("create unplugged interface %s: %w", e.Iface, err)
	}
	return nil
}

// createUnplugged validates e, then creates it as a dummy device whose
// carrier is off, the one device that needs no second end to report none.
func createUnplugged(ctx context.Context, e Endpoint) (err error) {
	if err := e.validateUnplugged(); err != nil {
		return err
	}
	h, err := handleAt(ctx, e.Netns)
	if err != nil {
		return err
	}
	defer h.Close()
	if err = h.LinkAdd(tapDummy(e.Iface)); err != nil {
		return err
	}
	link, err := h.LinkByName(e.Iface)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = h.LinkDel(link)
		}
	}()

	// Before it comes up, so it is never seen with a carrier
	if err = setNoCarrier(ctx, e.Netns, link.Attrs().Index); err != nil {
		return fmt.Errorf("turn the carrier off: %w", err)
	}
	// A dummy starts without the ARP and multicast flags an Ethernet card has
	if err = errors.Join(h.LinkSetARPOn(link), h.LinkSetMulticastOn(link)); err != nil {
		return fmt.Errorf("set its Ethernet flags: %w", err)
	}
	if e.MAC != "" {
		hw, _ := net.ParseMAC(e.MAC)
		if err = h.LinkSetHardwareAddr(link, hw); err != nil {
			return fmt.Errorf("set mac %s: %w", e.MAC, err)
		}
	}
	if err = h.LinkSetUp(link); err != nil {
		return fmt.Errorf("bring it up: %w", err)
	}
	if link, err = h.LinkByName(e.Iface); err != nil {
		return err
	}
	if err = assignAddress(h, link, e.Address, e.Gateway, e.Routes); err != nil {
		return err
	}
	return joinBridge(h, link, e.Bridge)
}

// setNoCarrier turns off the carrier of the device at index in the namespace
// at path. The netlink library has no call for it, so the request is built
// here and sent from inside the namespace.
func setNoCarrier(ctx context.Context, path string, index int) error {
	return nsthread.In(ctx, path, func() error {
		req := nlattr.NewNetlinkRequest(unix.RTM_SETLINK, unix.NLM_F_ACK)
		msg := nlattr.NewIfInfomsg(unix.AF_UNSPEC)
		msg.Index = int32(index) //nolint:gosec // G115: a kernel ifindex is an int32
		req.AddData(msg)
		req.AddData(nlattr.NewRtAttr(unix.IFLA_CARRIER, nlattr.Uint8Attr(0)))
		_, err := req.Execute(unix.NETLINK_ROUTE, 0)
		return err
	})
}

// Remove deletes spec's pair and taps. It tries both endpoints: a vanished
// namespace path does not prove the peer vanished, since a capture socket can
// keep its namespace alive.
func (c *Client) Remove(ctx context.Context, spec LinkSpec) error {
	err := errors.Join(removeEndpoint(ctx, spec.A), removeEndpoint(ctx, spec.B))
	logging.Trace(ctx, nil, "remove link", "iface_a", spec.A.Iface, "netns_a", spec.A.Netns,
		"iface_b", spec.B.Iface, "netns_b", spec.B.Netns, "failed", err != nil)
	if err != nil {
		return fmt.Errorf("remove link %s-%s: %w", spec.A.Iface, spec.B.Iface, err)
	}
	return nil
}

// removeEndpoint deletes e's interface and its tap, attempting both.
func removeEndpoint(ctx context.Context, e Endpoint) error {
	return errors.Join(deleteInNetns(ctx, e.IfaceRef), deleteInNetns(ctx, IfaceRef{Netns: e.Netns, Iface: TapName(e.Iface)}))
}

// SetConditioning imposes cond, which must be valid, on the frames ref transmits, in
// place of what it imposed before; the zero cond lifts it. The kernel applies the change
// whole: the frames already waiting in the netem keep the time they were due at, and the
// tap goes on.
func (c *Client) SetConditioning(ctx context.Context, ref IfaceRef, cond schema.Conditioning) error {
	err := c.setConditioning(ctx, ref, cond)
	logging.Trace(ctx, nil, "set conditioning", "iface", ref.Iface, "netns", ref.Netns, "delay", cond.Delay,
		"jitter", cond.Jitter, "loss_percent", cond.LossPercent, "corrupt_percent", cond.CorruptPercent,
		"rate_bps", cond.RateBitsPerSec, "failed", err != nil)
	if err != nil {
		return fmt.Errorf("set conditioning on %s: %w", ref.Iface, err)
	}
	return nil
}

// setConditioning validates ref, then replaces its interface's netem.
func (c *Client) setConditioning(ctx context.Context, ref IfaceRef, cond schema.Conditioning) error {
	if err := ref.Validate(); err != nil {
		return err
	}
	h, link, err := linkIn(ctx, ref)
	if err != nil {
		return err
	}
	defer h.Close()
	return replaceNetem(ctx, ref.Netns, netemQdisc(link.Attrs().Index, cond, c.netemLimit))
}

// replaceNetem makes q its interface's root qdisc in the namespace at path; a netem
// already there takes every value of q and keeps its queue. The request is built here,
// since the netlink library leaves out a corruption or a rate of none, which the kernel
// reads as unchanged.
func replaceNetem(ctx context.Context, path string, q *nl.Netem) error {
	err := nsthread.In(ctx, path, func() error {
		req := nlattr.NewNetlinkRequest(unix.RTM_NEWQDISC, unix.NLM_F_CREATE|unix.NLM_F_REPLACE|unix.NLM_F_ACK)
		req.AddData(&nlattr.TcMsg{Family: unix.AF_UNSPEC, Ifindex: int32(q.LinkIndex), Parent: q.Parent}) //nolint:gosec // G115: a kernel ifindex is an int32
		req.AddData(nlattr.NewRtAttr(nlattr.TCA_KIND, nlattr.ZeroTerminated(q.Type())))
		req.AddData(netemOptions(q))
		_, err := req.Execute(unix.NETLINK_ROUTE, 0)
		return err
	})
	if err != nil {
		return fmt.Errorf("replace netem qdisc: %w", err)
	}
	return nil
}

// addTap gives iface its tap through h: a new interface and the egress filter that copies
// to it every frame iface transmits, ahead of the root qdisc.
func addTap(h *nl.Handle, iface string) error {
	link, err := h.LinkByName(iface)
	if err != nil {
		return err
	}
	tap, err := newTap(h, TapName(iface))
	if err != nil {
		return err
	}
	// A network node adds the same qdisc for its own rules, and may be first
	if err := h.QdiscAdd(clsactQdisc(link.Attrs().Index)); err != nil && !hasClsact(h, link) {
		return fmt.Errorf("add clsact qdisc: %w", err)
	}
	if err := h.FilterAdd(tapFilter(link.Attrs().Index, tap.Attrs().Index)); err != nil {
		return fmt.Errorf("add tap filter: %w", err)
	}
	return nil
}

// hasClsact reports whether link has a clsact qdisc. An ingress one takes its place in
// the kernel, but holds no egress filter.
func hasClsact(h *nl.Handle, link nl.Link) bool {
	qdiscs, err := h.QdiscList(link)
	return err == nil && slices.ContainsFunc(qdiscs, func(q nl.Qdisc) bool { return q.Type() == "clsact" })
}

// newTap creates the tap interface named name through h, up and with IPv6
// address generation off, so it never transmits frames of its own.
func newTap(h *nl.Handle, name string) (nl.Link, error) {
	if err := h.LinkAdd(tapDummy(name)); err != nil {
		return nil, fmt.Errorf("create tap %q: %w", name, err)
	}
	tap, err := h.LinkByName(name)
	if err != nil {
		return nil, err
	}
	if err := h.LinkSetIP6AddrGenMode(tap, nlattr.IN6_ADDR_GEN_MODE_NONE); err != nil {
		return nil, fmt.Errorf("disable IPv6 addresses on tap %q: %w", name, err)
	}
	if err := h.LinkSetUp(tap); err != nil {
		return nil, fmt.Errorf("bring tap %q up: %w", name, err)
	}
	return tap, nil
}

// AssignAddress applies spec's MAC, address and gateway routes to an interface
// already present in its namespace.
func (c *Client) AssignAddress(ctx context.Context, spec AddressSpec) error {
	err := assignIn(ctx, spec)
	logging.Trace(ctx, nil, "assign address", "iface", spec.Iface, "netns", spec.Netns, "mac", spec.MAC,
		"address", spec.Address, "gateway", spec.Gateway, "routes", spec.Routes, "failed", err != nil)
	if err != nil {
		return fmt.Errorf("assign address to %s: %w", spec.Iface, err)
	}
	return nil
}

// assignIn validates spec, then sets the MAC and the addressing.
func assignIn(ctx context.Context, spec AddressSpec) error {
	if err := spec.Validate(); err != nil {
		return err
	}
	h, link, err := linkIn(ctx, spec.IfaceRef)
	if err != nil {
		return err
	}
	defer h.Close()
	if spec.MAC != "" {
		hw, _ := net.ParseMAC(spec.MAC)
		if err := h.LinkSetHardwareAddr(link, hw); err != nil {
			return fmt.Errorf("set mac %s: %w", spec.MAC, err)
		}
	}
	return assignAddress(h, link, spec.Address, spec.Gateway, spec.Routes)
}

// assignAddress adds addr (a CIDR) to link and replaces the routes to dsts
// (the default route when empty) via gw, through h; empty values are skipped.
// A down link is brought up first when there is a gateway.
func assignAddress(h *nl.Handle, link nl.Link, addr, gw string, dsts []string) error {
	if addr != "" {
		a, err := nl.ParseAddr(addr)
		if err != nil {
			return err
		}
		if err := h.AddrAdd(link, a); err != nil {
			return fmt.Errorf("add address %s: %w", addr, err)
		}
	}
	if gw == "" {
		return nil
	}

	// A nil gateway would install an on-link route instead
	ip := net.ParseIP(gw)
	if ip == nil {
		return fmt.Errorf("gateway %q is not an IP address", gw)
	}
	routes, err := gatewayRoutes(link.Attrs().Index, ip, dsts)
	if err != nil {
		return err
	}

	// The kernel resolves a gateway only on an up link
	if needsUpForGateway(link.Attrs().Flags, gw) {
		if err := h.LinkSetUp(link); err != nil {
			return fmt.Errorf("bring %q up for its gateway routes: %w", link.Attrs().Name, err)
		}
	}
	for i := range routes {
		if err := h.RouteReplace(&routes[i]); err != nil {
			return fmt.Errorf("install route %v via %s: %w", routes[i].Dst, gw, err)
		}
	}
	return nil
}

// Macvlan creates a macvlan sub-interface over spec.Parent on the host and
// moves it into spec.Netns as spec.Iface, up. RemoveInNetns undoes it.
func (c *Client) Macvlan(ctx context.Context, spec MacvlanSpec) error {
	err := macvlan(ctx, spec)
	logging.Trace(ctx, nil, "create macvlan", "parent", spec.Parent, "iface", spec.Iface, "netns", spec.Netns, "failed", err != nil)
	if err != nil {
		return fmt.Errorf("create macvlan %s over %s: %w", spec.Iface, spec.Parent, err)
	}
	return nil
}

// macvlan validates spec, then creates the sub-interface under a temporary
// name, so the final one never collides with a host interface, and places it.
func macvlan(ctx context.Context, spec MacvlanSpec) error {
	if err := spec.Validate(); err != nil {
		return err
	}
	hostNs, host, err := hostHandle(ctx)
	if err != nil {
		return err
	}
	defer func() { host.Close(); _ = hostNs.Close() }()
	parent, err := host.LinkByName(spec.Parent)
	if err != nil {
		return fmt.Errorf("find host port %q: %w", spec.Parent, err)
	}
	ns, err := nsthread.Open(ctx, spec.Netns)
	if err != nil {
		return err
	}
	defer func() { _ = ns.Close() }()

	h, err := nl.NewHandleAt(ns)
	if err != nil {
		return err
	}
	defer h.Close()

	la := nl.NewLinkAttrs()
	la.Name, la.Namespace = spec.Iface, nl.NsFd(ns)
	la.ParentIndex = parent.Attrs().Index
	if err := host.LinkAdd(&nl.Macvlan{LinkAttrs: la, Mode: nl.MACVLAN_MODE_BRIDGE}); err != nil {
		return fmt.Errorf("create macvlan over %q: %w", spec.Parent, err)
	}
	link, err := h.LinkByName(spec.Iface)
	if err != nil {
		return err
	}
	if err := h.LinkSetUp(link); err != nil {
		return errors.Join(fmt.Errorf("bring it up: %w", err), h.LinkDel(link))
	}
	return nil
}

// MoveToNetns moves the host interface spec.HostName into spec.Netns as
// spec.Iface. The host loses the port until MoveToHost returns it. The port
// carries its host name in its alias meanwhile, so it is recognised wherever
// it ends up. On failure it is back on the host.
func (c *Client) MoveToNetns(ctx context.Context, spec MoveSpec) error {
	err := moveToNetns(ctx, spec)
	logging.Trace(ctx, nil, "move interface into netns", "host", spec.HostName, "iface", spec.Iface, "netns", spec.Netns, "failed", err != nil)
	if err != nil {
		return fmt.Errorf("move %s into netns as %s: %w", spec.HostName, spec.Iface, err)
	}
	return nil
}

// lentPrefix starts the alias of a host port lent to a node; its host name
// follows.
const lentPrefix = "heracles:"

// moveToNetns validates spec, then lends the host port to the namespace.
func moveToNetns(ctx context.Context, spec MoveSpec) (err error) {
	if err := spec.Validate(); err != nil {
		return err
	}
	h, err := handleAt(ctx, spec.Netns)
	if err != nil {
		return err
	}
	defer h.Close()
	ns, err := nsthread.Open(ctx, spec.Netns)
	if err != nil {
		return err
	}
	defer func() { _ = ns.Close() }()
	hostNs, host, err := hostHandle(ctx)
	if err != nil {
		return err
	}
	defer func() { host.Close(); _ = hostNs.Close() }()

	port, err := host.LinkByName(spec.HostName)
	if err != nil {
		return err
	}
	if err := host.LinkSetAlias(port, lentPrefix+spec.HostName); err != nil {
		return fmt.Errorf("mark %q as lent: %w", spec.HostName, err)
	}
	// It travels under a name neither side can hold
	travel := tempName()
	if err := errors.Join(renameDown(host, port, travel), host.LinkSetNsFd(port, int(ns))); err != nil {
		return errors.Join(err, restorePort(host, port, spec.HostName))
	}
	moved, err := h.LinkByName(travel)
	if err != nil {
		return err
	}
	if err := errors.Join(renameDown(h, moved, spec.Iface), h.LinkSetUp(moved)); err != nil {
		return errors.Join(err, returnPort(h, moved, host, int(hostNs), spec))
	}
	return nil
}

// MoveToHost returns spec.Iface from spec.Netns to the host as spec.HostName,
// the inverse of MoveToNetns, with promiscuous mode cleared. When the
// namespace is already gone, it restores the host name on the port the
// kernel returned.
func (c *Client) MoveToHost(ctx context.Context, spec MoveSpec) error {
	err := moveToHost(ctx, spec)
	logging.Trace(ctx, nil, "return interface to host", "host", spec.HostName, "iface", spec.Iface, "netns", spec.Netns, "failed", err != nil)
	if err != nil {
		return fmt.Errorf("return %s to the host as %s: %w", spec.Iface, spec.HostName, err)
	}
	return nil
}

// moveToHost validates spec, then returns the port from the namespace, or, when
// that is gone, restores the one the kernel returned.
func moveToHost(ctx context.Context, spec MoveSpec) error {
	if err := spec.Validate(); err != nil {
		return err
	}
	hostNs, host, err := hostHandle(ctx)
	if err != nil {
		return err
	}
	defer func() { host.Close(); _ = hostNs.Close() }()

	// A dead namespace has already returned the port
	ns, err := nsthread.Open(ctx, spec.Netns)
	if errors.Is(err, fs.ErrNotExist) {
		logging.FromContext(ctx, nil).Debug("netns gone, reclaiming returned port", "host", spec.HostName, "iface", spec.Iface)
		return reclaimReturned(host, spec)
	}
	if err != nil {
		return err
	}
	defer func() { _ = ns.Close() }()
	h, err := nl.NewHandleAt(ns)
	if err != nil {
		return err
	}
	defer h.Close()

	link, err := h.LinkByName(spec.Iface)
	if err != nil {
		return fmt.Errorf("find %q in %q: %w", spec.Iface, spec.Netns, err)
	}
	return returnPort(h, link, host, int(hostNs), spec)
}

// returnPort moves a lent port, seen through h, back to the host namespace
// hostNs and restores it there through host. When the move fails it keeps the
// name the rest of the scenario expects.
func returnPort(h *nl.Handle, port nl.Link, host *nl.Handle, hostNs int, spec MoveSpec) error {
	travel := tempName()
	if err := errors.Join(renameDown(h, port, travel), h.LinkSetNsFd(port, hostNs)); err != nil {
		return errors.Join(fmt.Errorf("return %q to the host namespace: %w", spec.HostName, err), renameDown(h, port, spec.Iface))
	}
	returned, err := host.LinkByName(travel)
	if err != nil {
		return err
	}
	return restorePort(host, returned, spec.HostName)
}

// reclaimReturned restores, through host, the port the kernel returned to the
// host when its namespace died. The kernel keeps the name the port had in the
// node, or invents one, so its alias tells which port it is.
func reclaimReturned(host *nl.Handle, spec MoveSpec) error {
	links, err := host.LinkList()
	if err != nil {
		return fmt.Errorf("list host links: %w", err)
	}
	i := slices.IndexFunc(links, func(l nl.Link) bool { return l.Attrs().Alias == lentPrefix+spec.HostName })
	if i < 0 {
		return fmt.Errorf("netns %q is gone and port %q did not come back to the host", spec.Netns, spec.HostName)
	}
	return restorePort(host, links[i], spec.HostName)
}

// restorePort gives a port back on the host its name, not promiscuous and no
// longer marked as lent. Another lent port the kernel returned under that name
// gives it up, and gets its own when it is restored.
func restorePort(host *nl.Handle, port nl.Link, name string) error {
	if err := host.SetPromiscOff(port); err != nil {
		return fmt.Errorf("clear promiscuous mode of %q: %w", name, err)
	}
	if holder, err := host.LinkByName(name); err == nil && holder.Attrs().Index != port.Attrs().Index && strings.HasPrefix(holder.Attrs().Alias, lentPrefix) {
		if err := renameDown(host, holder, tempName()); err != nil {
			return err
		}
	}
	if err := renameDown(host, port, name); err != nil {
		return err
	}
	if err := host.LinkSetAlias(port, ""); err != nil {
		return fmt.Errorf("clear the mark of %q: %w", name, err)
	}
	return nil
}

// renameDown brings link down and renames it to name through h, unless it
// already holds that name.
func renameDown(h *nl.Handle, link nl.Link, name string) error {
	if link.Attrs().Name == name {
		return nil
	}
	if err := h.LinkSetDown(link); err != nil {
		return fmt.Errorf("bring %q down: %w", link.Attrs().Name, err)
	}
	if err := h.LinkSetName(link, name); err != nil {
		return fmt.Errorf("rename %q to %q: %w", link.Attrs().Name, name, err)
	}
	link.Attrs().Name = name
	return nil
}

// Bridge creates spec.Name inside spec.Netns and enslaves every member, all
// up and promiscuous. A failure deletes the bridge, releasing any member
// already enslaved. RemoveInNetns undoes it.
func (c *Client) Bridge(ctx context.Context, spec BridgeSpec) error {
	err := bridge(ctx, spec)
	logging.Trace(ctx, nil, "create bridge", "bridge", spec.Name, "members", spec.Members, "netns", spec.Netns, "failed", err != nil)
	if err != nil {
		return fmt.Errorf("create bridge %s: %w", spec.Name, err)
	}
	return nil
}

// bridge validates spec, then creates the bridge and enslaves its members.
func bridge(ctx context.Context, spec BridgeSpec) (err error) {
	if err := spec.Validate(); err != nil {
		return err
	}
	h, err := handleAt(ctx, spec.Netns)
	if err != nil {
		return err
	}
	defer h.Close()

	// Create the bridge; deleting it on failure releases its members
	la := nl.NewLinkAttrs()
	la.Name = spec.Name
	br := &nl.Bridge{LinkAttrs: la}
	if err := h.LinkAdd(br); err != nil {
		return fmt.Errorf("create bridge %q: %w", spec.Name, err)
	}
	defer func() {
		if err != nil {
			_ = h.LinkDel(br)
		}
	}()
	if err = h.LinkSetUp(br); err != nil {
		return fmt.Errorf("bring bridge %q up: %w", spec.Name, err)
	}
	for _, name := range spec.Members {
		if err = enslave(h, br, name); err != nil {
			return err
		}
	}
	return nil
}

// enslave attaches the interface name to br through h, brings it up and sets
// it promiscuous explicitly, since some USB NIC drivers miss the promiscuity
// the bridge requests.
func enslave(h *nl.Handle, br *nl.Bridge, name string) error {
	member, err := h.LinkByName(name)
	if err != nil {
		return fmt.Errorf("find bridge member %q: %w", name, err)
	}
	if err := h.LinkSetMaster(member, br); err != nil {
		return fmt.Errorf("enslave %q to %q: %w", name, br.Name, err)
	}
	if err := h.LinkSetUp(member); err != nil {
		return fmt.Errorf("bring %q up: %w", name, err)
	}
	if err := h.SetPromiscOn(member); err != nil {
		return fmt.Errorf("set %q promiscuous: %w", name, err)
	}
	return nil
}

// IsolatePort sets the isolated flag on the host's bridge port named port, so what
// hangs off it cannot reach the bridge's other isolated ports while it still
// reaches the host. The flag dies with the port.
func (c *Client) IsolatePort(ctx context.Context, port string) error {
	err := isolatePort(ctx, port)
	logging.Trace(ctx, nil, "isolate bridge port", "port", port, "failed", err != nil)
	if err != nil {
		return fmt.Errorf("isolate bridge port %q: %w", port, err)
	}
	return nil
}

// isolatePort sets port's isolated flag in the host namespace.
func isolatePort(ctx context.Context, port string) error {
	hostNs, host, err := hostHandle(ctx)
	if err != nil {
		return err
	}
	defer func() { host.Close(); _ = hostNs.Close() }()
	link, err := host.LinkByName(port)
	if err != nil {
		return err
	}
	return host.LinkSetIsolated(link, true)
}

// HostVeth returns the name of the host-side veth that the interface carrying
// ip inside the namespace at netnsPath hangs off: the veth peer of a node's
// management interface, which anchors its egress rules against spoofing.
func (c *Client) HostVeth(ctx context.Context, netnsPath string, ip netip.Addr) (string, error) {
	name, err := hostVeth(ctx, netnsPath, ip)
	logging.Trace(ctx, nil, "resolve host veth", "netns", netnsPath, "ip", ip.String(), "veth", name, "failed", err != nil)
	if err != nil {
		return "", fmt.Errorf("resolve the host veth of %s: %w", ip, err)
	}
	return name, nil
}

// hostVeth finds the interface holding ip in the namespace, follows its peer
// index (IFLA_LINK) and names that index in the host namespace.
func hostVeth(ctx context.Context, netnsPath string, ip netip.Addr) (string, error) {
	guest, err := handleAt(ctx, netnsPath)
	if err != nil {
		return "", err
	}
	defer guest.Close()

	// The interface holding ip, and its peer's index
	addrs, err := consistentDump(ctx, "netns addresses", func() ([]nl.Addr, error) { return guest.AddrList(nil, nl.FAMILY_V4) })
	if err != nil {
		return "", fmt.Errorf("list netns addresses: %w", err)
	}
	index, err := indexHolding(addrs, ip)
	if err != nil {
		return "", err
	}
	iface, err := guest.LinkByIndex(index)
	if err != nil {
		return "", fmt.Errorf("find the interface holding %s: %w", ip, err)
	}
	peerIndex := iface.Attrs().ParentIndex
	if peerIndex == 0 {
		return "", fmt.Errorf("interface %q holding %s has no veth peer", iface.Attrs().Name, ip)
	}

	// The peer's name on the host
	hostNs, host, err := hostHandle(ctx)
	if err != nil {
		return "", err
	}
	defer func() { host.Close(); _ = hostNs.Close() }()
	peer, err := host.LinkByIndex(peerIndex)
	if err != nil {
		return "", fmt.Errorf("find host veth (index %d): %w", peerIndex, err)
	}
	return peer.Attrs().Name, nil
}

// RemoveInNetns deletes ref's interface; one already gone counts as deleted.
// Deleting a bridge releases its members rather than destroying them.
func (c *Client) RemoveInNetns(ctx context.Context, ref IfaceRef) error {
	err := ref.Validate()
	if err == nil {
		err = deleteInNetns(ctx, ref)
	}
	logging.Trace(ctx, nil, "remove interface in netns", "iface", ref.Iface, "netns", ref.Netns, "failed", err != nil)
	if err != nil {
		return fmt.Errorf("remove %s: %w", ref.Iface, err)
	}
	return nil
}

// handleAt opens a netlink handle inside the namespace at nsPath; the caller
// closes it.
func handleAt(ctx context.Context, nsPath string) (*nl.Handle, error) {
	ns, err := nsthread.Open(ctx, nsPath)
	if err != nil {
		return nil, err
	}
	defer func() { _ = ns.Close() }()
	return nl.NewHandleAt(ns)
}

// linkIn opens a handle in ref's namespace and finds ref's interface; the
// caller closes the handle.
func linkIn(ctx context.Context, ref IfaceRef) (*nl.Handle, nl.Link, error) {
	h, err := handleAt(ctx, ref.Netns)
	if err != nil {
		return nil, nil, err
	}
	link, err := h.LinkByName(ref.Iface)
	if err != nil {
		h.Close()
		return nil, nil, fmt.Errorf("find %q in %q: %w", ref.Iface, ref.Netns, err)
	}
	return h, link, nil
}

// hostHandle opens the host namespace and a netlink handle on it; the caller
// closes both.
func hostHandle(ctx context.Context) (netns.NsHandle, *nl.Handle, error) {
	ns, err := nsthread.Open(ctx, hostNetnsPath)
	if err != nil {
		return netns.None(), nil, err
	}
	h, err := nl.NewHandleAt(ns)
	if err != nil {
		_ = ns.Close()
		return netns.None(), nil, fmt.Errorf("open host netns handle: %w", err)
	}
	return ns, h, nil
}

// deleteInNetns deletes ref's interface. A namespace or interface already
// gone counts as deleted.
func deleteInNetns(ctx context.Context, ref IfaceRef) error {
	h, err := handleAt(ctx, ref.Netns)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer h.Close()
	link, err := h.LinkByName(ref.Iface)
	if isLinkNotFound(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("find %q in %q: %w", ref.Iface, ref.Netns, err)
	}
	// The kernel removes the other end of a cable whose node has just ended
	if err := h.LinkDel(link); !errors.Is(err, unix.ENODEV) {
		return err
	}
	return nil
}
