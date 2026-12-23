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
	"time"

	"heracles/backend/adapters/internal/nsthread"
	"heracles/backend/logging"

	nl "github.com/vishvananda/netlink"
	nlattr "github.com/vishvananda/netlink/nl"
	"github.com/vishvananda/netns"
	"golang.org/x/sys/unix"
)

// hostNetnsPath is the process's own network namespace: the host's, since only
// nsthread's locked threads ever leave it.
const hostNetnsPath = "/proc/self/ns/net"

// errNoNetemLimit refuses conditioning on a Client built without a netem queue.
var errNoNetemLimit = errors.New("netem queue limit is not configured")

// Client drives namespace networking through netlink. It is stateless beyond
// the netem queue length, and traces each operation on the logger ctx carries.
type Client struct {
	// netemLimit is the queue, in frames, of every netem qdisc; 0 refuses
	// conditioning.
	netemLimit uint32
}

// New returns a Client whose netem qdiscs queue up to netemLimit frames.
func New(netemLimit uint32) *Client {
	return &Client{netemLimit: netemLimit}
}

// Create realises spec: a veth pair born with each end in its namespace, then
// brought up, addressed and conditioned. On failure no interface is left
// behind.
func (c *Client) Create(ctx context.Context, spec LinkSpec) error {
	err := c.create(ctx, spec)
	logging.Trace(ctx, nil, "create link", "iface_a", spec.A.Iface, "netns_a", spec.A.Netns,
		"iface_b", spec.B.Iface, "netns_b", spec.B.Netns, "failed", err != nil)
	if err != nil {
		return fmt.Errorf("create link %s-%s: %w", spec.A.Iface, spec.B.Iface, err)
	}
	return nil
}

// create validates spec, creates the pair, then configures each end.
func (c *Client) create(ctx context.Context, spec LinkSpec) (err error) {
	if err := spec.Validate(); err != nil {
		return err
	}
	if spec.conditioned() && c.netemLimit == 0 {
		return errNoNetemLimit
	}
	hA, err := handleAt(spec.A.Netns)
	if err != nil {
		return err
	}
	defer hA.Close()
	nsB, err := openNetns(spec.B.Netns)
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
	// Deleting one end deletes its peer
	defer func() {
		if err != nil {
			_ = removeEndpoint(spec.A)
		}
	}()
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
		if err := c.condition(ctx, h, link, e.Egress); err != nil {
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
	h, err := handleAt(e.Netns)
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
	err := errors.Join(removeEndpoint(spec.A), removeEndpoint(spec.B))
	logging.Trace(ctx, nil, "remove link", "iface_a", spec.A.Iface, "netns_a", spec.A.Netns,
		"iface_b", spec.B.Iface, "netns_b", spec.B.Netns, "failed", err != nil)
	if err != nil {
		return fmt.Errorf("remove link %s-%s: %w", spec.A.Iface, spec.B.Iface, err)
	}
	return nil
}

// removeEndpoint deletes e's interface and its tap, attempting both.
func removeEndpoint(e Endpoint) error {
	return errors.Join(deleteInNetns(e.IfaceRef), deleteInNetns(IfaceRef{Netns: e.Netns, Iface: TapName(e.Iface)}))
}

// SetConditioning imposes cond on the frames ref transmits, replacing what it
// imposed before; the zero cond removes the conditioning and its tap.
func (c *Client) SetConditioning(ctx context.Context, ref IfaceRef, cond Conditioning) error {
	err := c.setConditioning(ctx, ref, cond)
	logging.Trace(ctx, nil, "set conditioning", "iface", ref.Iface, "netns", ref.Netns, "delay", cond.Delay,
		"jitter", cond.Jitter, "loss_percent", cond.LossPercent, "corrupt_percent", cond.CorruptPercent,
		"rate_bps", cond.RateBitsPerSec, "failed", err != nil)
	if err != nil {
		return fmt.Errorf("set conditioning on %s: %w", ref.Iface, err)
	}
	return nil
}

// setConditioning validates ref and cond, then conditions or unconditions
// ref's interface.
func (c *Client) setConditioning(ctx context.Context, ref IfaceRef, cond Conditioning) error {
	if err := ref.Validate(); err != nil {
		return err
	}
	if err := cond.validate("conditioning"); err != nil {
		return err
	}
	if !cond.IsZero() && c.netemLimit == 0 {
		return errNoNetemLimit
	}
	h, link, err := linkIn(ref)
	if err != nil {
		return err
	}
	defer h.Close()
	if cond.IsZero() {
		return uncondition(ctx, h, link)
	}
	return c.condition(ctx, h, link, cond)
}

// condition imposes cond on the frames link transmits, through h: a tap
// records them as transmitted, then a root netem conditions them. A tap it
// creates is removed again if a later step fails.
func (c *Client) condition(ctx context.Context, h *nl.Handle, link nl.Link, cond Conditioning) (err error) {
	// Create the tap, unless an earlier call already did
	name := TapName(link.Attrs().Name)
	tap, err := h.LinkByName(name)
	if err != nil {
		if tap, err = newTap(h, name); err != nil {
			return err
		}
		defer func() {
			if err != nil {
				_ = h.LinkDel(tap)
			}
		}()
	} else {
		logging.FromContext(ctx, nil).Debug("tap reused", "iface", link.Attrs().Name, "tap", name)
	}

	// Hang the mirror filter off the egress hook; clsact may already be there
	idx := link.Attrs().Index
	if err = h.QdiscAdd(clsactQdisc(idx)); err != nil && !errors.Is(err, unix.EEXIST) {
		return fmt.Errorf("add clsact qdisc: %w", err)
	}
	if err = ensureTapFilter(ctx, h, link, tap.Attrs().Index); err != nil {
		return err
	}

	// Condition the frames after the tap has seen them
	if err = h.QdiscReplace(netemQdisc(idx, cond, c.netemLimit)); err != nil {
		return fmt.Errorf("add netem qdisc: %w", err)
	}
	return nil
}

// uncondition lifts what condition imposed on link through h: the root netem,
// the tap's filter and the tap. clsact stays, since a network node's own rules
// may hang off it; whatever is already gone is skipped.
func uncondition(ctx context.Context, h *nl.Handle, link nl.Link) error {
	// Drop the root netem
	qdiscs, err := consistentDump(ctx, "qdiscs", func() ([]nl.Qdisc, error) { return h.QdiscList(link) })
	if err != nil {
		return fmt.Errorf("list qdiscs: %w", err)
	}
	for _, q := range qdiscs {
		if n, ok := q.(*nl.Netem); ok && n.Parent == nl.HANDLE_ROOT {
			if err := h.QdiscDel(n); err != nil {
				return fmt.Errorf("delete netem qdisc: %w", err)
			}
		}
	}

	// Drop the tap's filter and the tap
	tap, err := h.LinkByName(TapName(link.Attrs().Name))
	if err != nil {
		logging.FromContext(ctx, nil).Debug("no tap to remove", "iface", link.Attrs().Name)
		return nil
	}
	if err := h.FilterDel(tapFilter(link.Attrs().Index, tap.Attrs().Index)); err != nil && !errors.Is(err, unix.ENOENT) {
		return fmt.Errorf("delete tap filter: %w", err)
	}
	return h.LinkDel(tap)
}

// ensureTapFilter makes link's egress filter mirror to the tap at tapIndex. A
// filter already doing so is kept, so no frame is missed; any other filter at
// the tap's priority is replaced, since matchall cannot be updated in place.
func ensureTapFilter(ctx context.Context, h *nl.Handle, link nl.Link, tapIndex int) error {
	filters, err := consistentDump(ctx, "egress filters", func() ([]nl.Filter, error) { return h.FilterList(link, nl.HANDLE_MIN_EGRESS) })
	if err != nil {
		return fmt.Errorf("list egress filters: %w", err)
	}
	if hasTapFilter(filters, tapIndex) {
		logging.FromContext(ctx, nil).Debug("tap filter kept", "iface", link.Attrs().Name)
		return nil
	}

	// Clear the priority and add the filter
	f := tapFilter(link.Attrs().Index, tapIndex)
	if err := h.FilterDel(f); err != nil && !errors.Is(err, unix.ENOENT) {
		return fmt.Errorf("delete stale tap filter: %w", err)
	}
	if err := h.FilterAdd(f); err != nil {
		return fmt.Errorf("add tap filter: %w", err)
	}
	return nil
}

// newTap creates the tap interface named name through h, up and with IPv6
// address generation off, so it never transmits frames of its own.
func newTap(h *nl.Handle, name string) (tap nl.Link, err error) {
	if err = h.LinkAdd(tapDummy(name)); err != nil {
		return nil, fmt.Errorf("create tap %q: %w", name, err)
	}
	tap, err = h.LinkByName(name)
	if err != nil {
		return nil, err
	}

	// Remove it again if it cannot be made silent and up
	defer func() {
		if err != nil {
			_ = h.LinkDel(tap)
		}
	}()
	if err = h.LinkSetIP6AddrGenMode(tap, nlattr.IN6_ADDR_GEN_MODE_NONE); err != nil {
		return nil, fmt.Errorf("disable IPv6 addresses on tap %q: %w", name, err)
	}
	if err = h.LinkSetUp(tap); err != nil {
		return nil, fmt.Errorf("bring tap %q up: %w", name, err)
	}
	return tap, nil
}

// AssignAddress applies spec's MAC, address and gateway routes to an interface
// already present in its namespace.
func (c *Client) AssignAddress(ctx context.Context, spec AddressSpec) error {
	err := assignIn(spec)
	logging.Trace(ctx, nil, "assign address", "iface", spec.Iface, "netns", spec.Netns, "mac", spec.MAC,
		"address", spec.Address, "gateway", spec.Gateway, "routes", spec.Routes, "failed", err != nil)
	if err != nil {
		return fmt.Errorf("assign address to %s: %w", spec.Iface, err)
	}
	return nil
}

// assignIn validates spec, then sets the MAC and the addressing.
func assignIn(spec AddressSpec) error {
	if err := spec.Validate(); err != nil {
		return err
	}
	h, link, err := linkIn(spec.IfaceRef)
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

// RenameIn waits up to wait, polling every poll, for ref's interface to appear
// in its namespace, then renames it to to, bringing it down first. ctx
// cancels the wait.
func (c *Client) RenameIn(ctx context.Context, ref IfaceRef, to string, wait, poll time.Duration) error {
	err := renameIn(ctx, ref, to, wait, poll)
	logging.Trace(ctx, nil, "rename interface", "from", ref.Iface, "to", to, "netns", ref.Netns, "failed", err != nil)
	if err != nil {
		return fmt.Errorf("rename %s to %s: %w", ref.Iface, to, err)
	}
	return nil
}

// renameIn validates ref and to, waits for the interface, then renames it
// unless it already holds to.
func renameIn(ctx context.Context, ref IfaceRef, to string, wait, poll time.Duration) error {
	if err := ref.Validate(); err != nil {
		return err
	}
	if err := validateIface("rename", to); err != nil {
		return err
	}
	h, err := handleAt(ref.Netns)
	if err != nil {
		return err
	}
	defer h.Close()
	link, err := waitForLink(ctx, h, ref.Iface, wait, poll)
	if err != nil {
		return err
	}
	return renameDown(h, link, to)
}

// waitForLink returns the link named name as seen through h, polling every
// poll until wait elapses or ctx ends.
func waitForLink(ctx context.Context, h *nl.Handle, name string, wait, poll time.Duration) (nl.Link, error) {
	deadline := time.Now().Add(wait)
	for {
		link, err := h.LinkByName(name)
		if err == nil {
			return link, nil
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("did not appear within %s: %w", wait, err)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(poll):
		}
	}
}

// Macvlan creates a macvlan sub-interface over spec.Parent on the host and
// moves it into spec.Netns as spec.Iface, up. RemoveInNetns undoes it.
func (c *Client) Macvlan(ctx context.Context, spec MacvlanSpec) error {
	err := macvlan(spec)
	logging.Trace(ctx, nil, "create macvlan", "parent", spec.Parent, "iface", spec.Iface, "netns", spec.Netns, "failed", err != nil)
	if err != nil {
		return fmt.Errorf("create macvlan %s over %s: %w", spec.Iface, spec.Parent, err)
	}
	return nil
}

// macvlan validates spec, then creates the sub-interface under a temporary
// name, so the final one never collides with a host interface, and places it.
func macvlan(spec MacvlanSpec) error {
	if err := spec.Validate(); err != nil {
		return err
	}
	hostNs, host, err := hostHandle()
	if err != nil {
		return err
	}
	defer func() { host.Close(); _ = hostNs.Close() }()
	parent, err := host.LinkByName(spec.Parent)
	if err != nil {
		return fmt.Errorf("find host port %q: %w", spec.Parent, err)
	}
	ns, err := openNetns(spec.Netns)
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
	err := moveToNetns(spec)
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
func moveToNetns(spec MoveSpec) (err error) {
	if err := spec.Validate(); err != nil {
		return err
	}
	h, err := handleAt(spec.Netns)
	if err != nil {
		return err
	}
	defer h.Close()
	ns, err := openNetns(spec.Netns)
	if err != nil {
		return err
	}
	defer func() { _ = ns.Close() }()
	hostNs, host, err := hostHandle()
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
	hostNs, host, err := hostHandle()
	if err != nil {
		return err
	}
	defer func() { host.Close(); _ = hostNs.Close() }()

	// A dead namespace has already returned the port
	ns, err := netns.GetFromPath(spec.Netns)
	if errors.Is(err, fs.ErrNotExist) {
		logging.FromContext(ctx, nil).Debug("netns gone, reclaiming returned port", "host", spec.HostName, "iface", spec.Iface)
		return reclaimReturned(host, spec)
	}
	if err != nil {
		return fmt.Errorf("open netns %q: %w", spec.Netns, err)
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
	err := bridge(spec)
	logging.Trace(ctx, nil, "create bridge", "bridge", spec.Name, "members", spec.Members, "netns", spec.Netns, "failed", err != nil)
	if err != nil {
		return fmt.Errorf("create bridge %s: %w", spec.Name, err)
	}
	return nil
}

// bridge validates spec, then creates the bridge and enslaves its members.
func bridge(spec BridgeSpec) (err error) {
	if err := spec.Validate(); err != nil {
		return err
	}
	h, err := handleAt(spec.Netns)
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

// IsolateBridgePorts sets the isolated flag on every port of the host bridge
// owning an address in subnetCIDR, so nodes cannot reach each other over it
// while each still reaches the host. It is idempotent; the flag dies with the
// port, so the caller re-applies it after every container start.
func (c *Client) IsolateBridgePorts(ctx context.Context, subnetCIDR string) error {
	name, isolated, err := isolateBridgePorts(ctx, subnetCIDR)
	logging.Trace(ctx, nil, "isolate bridge ports", "subnet", subnetCIDR, "bridge", name, "ports", isolated, "failed", err != nil)
	if err != nil {
		return fmt.Errorf("isolate the ports of the bridge holding %s: %w", subnetCIDR, err)
	}
	return nil
}

// isolateBridgePorts isolates the ports of the bridge owning subnetCIDR and
// returns its name and how many ports it isolated.
func isolateBridgePorts(ctx context.Context, subnetCIDR string) (string, int, error) {
	_, subnet, err := net.ParseCIDR(subnetCIDR)
	if err != nil {
		return "", 0, fmt.Errorf("parse subnet %q: %w", subnetCIDR, err)
	}
	hostNs, host, err := hostHandle()
	if err != nil {
		return "", 0, err
	}
	defer func() { host.Close(); _ = hostNs.Close() }()

	// Find the bridge from the host's links and IPv4 addresses; other
	// scenarios deploying meanwhile can interrupt these dumps
	links, err := consistentDump(ctx, "host links", host.LinkList)
	if err != nil {
		return "", 0, fmt.Errorf("list links: %w", err)
	}
	addrs, err := consistentDump(ctx, "host addresses", func() ([]nl.Addr, error) { return host.AddrList(nil, nl.FAMILY_V4) })
	if err != nil {
		return "", 0, fmt.Errorf("list addresses: %w", err)
	}
	br, err := bridgeOwning(links, addrs, subnet)
	if err != nil {
		return "", 0, err
	}

	// Isolate each of its ports
	name := br.Attrs().Name
	var isolated int
	for _, port := range portsOf(links, br.Attrs().Index) {
		if err := host.LinkSetIsolated(port, true); err != nil {
			return name, isolated, fmt.Errorf("isolate port %q of bridge %q: %w", port.Attrs().Name, name, err)
		}
		isolated++
	}
	return name, isolated, nil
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
	guest, err := handleAt(netnsPath)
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
	hostNs, host, err := hostHandle()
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
		err = deleteInNetns(ref)
	}
	logging.Trace(ctx, nil, "remove interface in netns", "iface", ref.Iface, "netns", ref.Netns, "failed", err != nil)
	if err != nil {
		return fmt.Errorf("remove %s: %w", ref.Iface, err)
	}
	return nil
}

// Statistics reads ref's kernel packet counters without mutating anything.
func (c *Client) Statistics(ctx context.Context, ref IfaceRef) (LinkStatistics, error) {
	stats, err := statistics(ref)
	logging.Trace(ctx, nil, "read statistics", "iface", ref.Iface, "netns", ref.Netns, "tx_packets", stats.TxPackets,
		"rx_packets", stats.RxPackets, "tx_dropped", stats.TxDropped, "rx_dropped", stats.RxDropped, "failed", err != nil)
	if err != nil {
		return LinkStatistics{}, fmt.Errorf("read statistics of %s: %w", ref.Iface, err)
	}
	return stats, nil
}

// statistics validates ref, then reads its interface's counters.
func statistics(ref IfaceRef) (LinkStatistics, error) {
	if err := ref.Validate(); err != nil {
		return LinkStatistics{}, err
	}
	h, link, err := linkIn(ref)
	if err != nil {
		return LinkStatistics{}, err
	}
	defer h.Close()
	if link.Attrs().Statistics == nil {
		return LinkStatistics{}, fmt.Errorf("no statistics available for %q", ref.Iface)
	}
	return toLinkStatistics(link.Attrs().Statistics), nil
}

// openNetns opens the namespace at path; the caller closes it.
func openNetns(path string) (netns.NsHandle, error) {
	ns, err := netns.GetFromPath(path)
	if err != nil {
		return netns.None(), fmt.Errorf("open netns %q: %w", path, err)
	}
	return ns, nil
}

// handleAt opens a netlink handle inside the namespace at nsPath; the caller
// closes it.
func handleAt(nsPath string) (*nl.Handle, error) {
	ns, err := openNetns(nsPath)
	if err != nil {
		return nil, err
	}
	defer func() { _ = ns.Close() }()
	return nl.NewHandleAt(ns)
}

// linkIn opens a handle in ref's namespace and finds ref's interface; the
// caller closes the handle.
func linkIn(ref IfaceRef) (*nl.Handle, nl.Link, error) {
	h, err := handleAt(ref.Netns)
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
func hostHandle() (netns.NsHandle, *nl.Handle, error) {
	ns, err := openNetns(hostNetnsPath)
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
func deleteInNetns(ref IfaceRef) error {
	h, err := handleAt(ref.Netns)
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
	return h.LinkDel(link)
}
