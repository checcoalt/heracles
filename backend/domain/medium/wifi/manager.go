package wifi

import (
	"context"
	"errors"
	"fmt"
	"time"

	"heracles/backend/adapters/dot11"
	"heracles/backend/adapters/netlink"
	"heracles/backend/domain/medium"
	"heracles/backend/schema"
)

// Driver manages the mac80211_hwsim radios and their 802.11 daemons;
// adapters/dot11.Client satisfies it.
type Driver interface {
	// Load loads mac80211_hwsim with n radios.
	Load(ctx context.Context, n int) error
	// Unload removes mac80211_hwsim and every radio with it.
	Unload(ctx context.Context) error
	// DiscoverRadios lists the radios in the host namespace.
	DiscoverRadios(ctx context.Context) ([]dot11.Radio, error)
	// MovePhyToNetns moves a radio into the namespace at netnsPath.
	MovePhyToNetns(ctx context.Context, phy, netnsPath string) error
	// RadioIface returns the name the moved radio's interface carries in
	// its new namespace, which the kernel may have changed.
	RadioIface(ctx context.Context, netnsPath string, radio dot11.Radio, wait, poll time.Duration) (string, error)
	// StartAP starts hostapd for (node, iface).
	StartAP(ctx context.Context, node, netnsPath, iface string, cfg dot11.HostapdConfig) error
	// StartStation starts a station wpa_supplicant for (node, iface).
	StartStation(ctx context.Context, node, netnsPath, iface string, cfg dot11.StationConfig) error
	// StopDaemon stops the daemon of (node, iface); none running is a no-op.
	StopDaemon(ctx context.Context, node, iface string) error
	// SetMonitor puts iface in monitor mode on freqMHz; it starts no daemon.
	SetMonitor(ctx context.Context, netnsPath, iface string, freqMHz float64) error
	// SetMeshPoint makes a down iface a mesh point.
	SetMeshPoint(ctx context.Context, netnsPath, iface string) error
	// JoinMesh starts a mesh wpa_supplicant for (node, iface).
	JoinMesh(ctx context.Context, node, netnsPath, iface string, cfg dot11.MeshConfig) error
}

// Links renames and addresses a radio's interface inside its node's
// namespace; adapters/netlink.Client satisfies it.
type Links interface {
	// RenameIn renames ref to to, waiting for ref to appear.
	RenameIn(ctx context.Context, ref netlink.IfaceRef, to string, wait, poll time.Duration) error
	// AssignAddress sets the interface's MAC, address and routes.
	AssignAddress(ctx context.Context, spec netlink.AddressSpec) error
}

// RenameWait bounds the wait for a moved radio's interface to appear in its
// new namespace.
type RenameWait struct {
	// Timeout is the longest wait.
	Timeout time.Duration
	// Poll is how often the interface is looked for.
	Poll time.Duration
}

// Manager realises a Plan on hwsim radios: Prepare loads them, Attach places
// each in its node and starts its daemon, Reapply redoes one rebuilt node,
// Teardown stops the daemons and unloads hwsim. With an empty plan every
// method is a no-op. A Manager is driven by one goroutine at a time.
type Manager struct {
	driver Driver
	links  Links
	wait   RenameWait
	plan   Plan
	// ledger holds a daemon stop for every radio Attach placed.
	ledger medium.Ledger
}

// NewManager returns a Manager that realises plan through driver and links,
// waiting up to wait for a moved radio's interface.
func NewManager(driver Driver, links Links, plan Plan, wait RenameWait) *Manager {
	return &Manager{driver: driver, links: links, plan: plan, wait: wait}
}

// Active reports whether the plan has any radio, so the caller knows whether
// to claim the HostLock.
func (w *Manager) Active() bool {
	return len(w.plan.Radios) > 0
}

// Prepare loads mac80211_hwsim with one radio per planned radio. Call it
// before the nodes are deployed.
func (w *Manager) Prepare(ctx context.Context) error {
	if !w.Active() {
		return nil
	}
	if err := w.driver.Load(ctx, len(w.plan.Radios)); err != nil {
		return fmt.Errorf("prepare wifi: %w", err)
	}
	return nil
}

// Attach places every planned radio in its node's namespace, taken from
// netnsByNode, starts its daemon and reports it. On failure it stops the
// daemons it started.
func (w *Manager) Attach(ctx context.Context, netnsByNode map[string]string, report func(string)) error {
	if !w.Active() {
		return nil
	}
	byMAC, err := w.radiosByMAC(ctx)
	if err != nil {
		return fmt.Errorf("attach wifi: %w", err)
	}
	for _, r := range w.plan.Radios {
		if err := w.attachOne(ctx, r, byMAC, netnsByNode); err != nil {
			// A daemon the rollback could not stop is reported with the cause
			return fmt.Errorf("attach wifi: %w", errors.Join(err, w.ledger.ReleaseAll(ctx)))
		}
		w.ledger.Add(medium.Resource{Release: func(ctx context.Context) error {
			return w.driver.StopDaemon(ctx, r.Node, r.Name)
		}})
		if report != nil {
			report(fmt.Sprintf("radio %s:%s started as %s", r.Node, r.Name, r.Radio.Role))
		}
	}
	return nil
}

// Reapply places node's radios again in its rebuilt namespace at netnsPath
// and restarts their daemons, after stopping the old ones. On failure it
// stops every daemon of node, so none of its radios is left half running.
// The ledger entries Attach recorded still stop the new daemons at Teardown.
func (w *Manager) Reapply(ctx context.Context, node, netnsPath string) error {
	radios := w.plan.radiosOf(node)
	if len(radios) == 0 {
		return nil
	}
	if err := w.stopRadios(ctx, radios); err != nil {
		return fmt.Errorf("reapply wifi: %w", err)
	}
	byMAC, err := w.radiosByMAC(ctx)
	if err != nil {
		return fmt.Errorf("reapply wifi: %w", err)
	}
	netnsByNode := map[string]string{node: netnsPath}
	for _, r := range radios {
		if err := w.attachOne(ctx, r, byMAC, netnsByNode); err != nil {
			return fmt.Errorf("reapply wifi: %w", errors.Join(err, w.stopRadios(context.WithoutCancel(ctx), radios)))
		}
	}
	return nil
}

// Teardown stops every daemon Attach started, then unloads mac80211_hwsim,
// best-effort, returning the first error. Neither step is cancelled by ctx.
func (w *Manager) Teardown(ctx context.Context) error {
	if !w.Active() {
		return nil
	}
	err := w.ledger.ReleaseAll(ctx)
	if unloadErr := w.driver.Unload(context.WithoutCancel(ctx)); unloadErr != nil && err == nil {
		err = unloadErr
	}
	return err
}

// radiosByMAC indexes the host's hwsim radios by MAC.
func (w *Manager) radiosByMAC(ctx context.Context) (map[string]dot11.Radio, error) {
	observed, err := w.driver.DiscoverRadios(ctx)
	if err != nil {
		return nil, fmt.Errorf("discover radios: %w", err)
	}
	byMAC := make(map[string]dot11.Radio, len(observed))
	for _, r := range observed {
		byMAC[r.MAC] = r
	}
	return byMAC, nil
}

// stopRadios stops the daemon of every radio, tolerating ones not running,
// and returns the first error.
func (w *Manager) stopRadios(ctx context.Context, radios []RadioSpec) error {
	var first error
	for _, r := range radios {
		if err := w.driver.StopDaemon(ctx, r.Node, r.Name); err != nil && first == nil {
			first = fmt.Errorf("stop node %q radio %q: %w", r.Node, r.Name, err)
		}
	}
	return first
}

// attachOne checks r's preconditions, moves its radio into the node, names
// and addresses it, and starts the daemon of its role.
func (w *Manager) attachOne(ctx context.Context, r RadioSpec, byMAC map[string]dot11.Radio, netnsByNode map[string]string) error {
	host, netnsPath, err := w.target(r, byMAC, netnsByNode)
	if err != nil {
		return err
	}
	if err := w.place(ctx, r, host, netnsPath); err != nil {
		return err
	}
	if err := w.address(ctx, r, netnsPath); err != nil {
		return err
	}
	return w.start(ctx, r, netnsPath)
}

// target returns r's host radio and its node's namespace path. It fails,
// before anything is moved, for a station without an access point in the
// plan, a radio not found on the host, or a node without a namespace.
func (w *Manager) target(r RadioSpec, byMAC map[string]dot11.Radio, netnsByNode map[string]string) (dot11.Radio, string, error) {
	if r.Radio.Role == schema.RadioRoleStation && !w.plan.hasAccessPoint(r.Node, r.Name) {
		return dot11.Radio{}, "", fmt.Errorf("no access point found for station %q radio %q", r.Node, r.Name)
	}
	host, ok := byMAC[r.MAC]
	if !ok {
		return dot11.Radio{}, "", fmt.Errorf("no host radio observed for node %q radio %q (mac %s)", r.Node, r.Name, r.MAC)
	}
	netnsPath, ok := netnsByNode[r.Node]
	if !ok {
		return dot11.Radio{}, "", fmt.Errorf("no namespace for node %q", r.Node)
	}
	return host, netnsPath, nil
}

// place moves host into netnsPath and renames its interface to r.Name.
func (w *Manager) place(ctx context.Context, r RadioSpec, host dot11.Radio, netnsPath string) error {
	if err := w.driver.MovePhyToNetns(ctx, host.Phy, netnsPath); err != nil {
		return fmt.Errorf("move node %q radio %q: %w", r.Node, r.Name, err)
	}

	// The kernel renames a moved interface whose name is taken there, so it
	// is found by its wiphy before being given the authored name
	current, err := w.driver.RadioIface(ctx, netnsPath, host, w.wait.Timeout, w.wait.Poll)
	if err != nil {
		return fmt.Errorf("find node %q radio %q: %w", r.Node, r.Name, err)
	}
	if err := w.links.RenameIn(ctx, netlink.IfaceRef{Netns: netnsPath, Iface: current}, r.Name, w.wait.Timeout, w.wait.Poll); err != nil {
		return fmt.Errorf("rename node %q radio %q: %w", r.Node, r.Name, err)
	}
	return nil
}

// address gives r's interface its MAC, address and routes. A mesh radio is
// made a mesh point first, while still down: wpa_supplicant would otherwise
// retype it with a down/up that drops the routes.
func (w *Manager) address(ctx context.Context, r RadioSpec, netnsPath string) error {
	if r.Radio.Role == schema.RadioRoleMesh {
		if err := w.driver.SetMeshPoint(ctx, netnsPath, r.Name); err != nil {
			return fmt.Errorf("set mesh point node %q radio %q: %w", r.Node, r.Name, err)
		}
	}
	spec := netlink.AddressSpec{
		IfaceRef: netlink.IfaceRef{Netns: netnsPath, Iface: r.Name},
		MAC:      r.IfaceMAC, Address: r.Address, Gateway: r.Gateway, Routes: r.Routes,
	}
	if err := w.links.AssignAddress(ctx, spec); err != nil {
		return fmt.Errorf("assign node %q radio %q address: %w", r.Node, r.Name, err)
	}
	return nil
}

// start starts the daemon of r's role: hostapd for an access point,
// wpa_supplicant for a station or a mesh point; a monitor is only tuned.
func (w *Manager) start(ctx context.Context, r RadioSpec, netnsPath string) error {
	var err error
	switch r.Radio.Role {
	case schema.RadioRoleAP:
		err = w.driver.StartAP(ctx, r.Node, netnsPath, r.Name, medium.AccessPoint(r.Radio))
	case schema.RadioRoleStation:
		cfg := dot11.StationConfig{SSID: r.Radio.SSID, Security: medium.Security(r.Radio.Security)}
		err = w.driver.StartStation(ctx, r.Node, netnsPath, r.Name, cfg)
	case schema.RadioRoleMonitor:
		err = w.driver.SetMonitor(ctx, netnsPath, r.Name, r.Radio.FrequencyMHz)
	case schema.RadioRoleMesh:
		cfg := dot11.MeshConfig{MeshID: r.Radio.SSID, FrequencyMHz: r.Radio.FrequencyMHz, Security: medium.Security(r.Radio.Security)}
		err = w.driver.JoinMesh(ctx, r.Node, netnsPath, r.Name, cfg)
	}
	if err != nil {
		return fmt.Errorf("start %s node %q radio %q: %w", r.Radio.Role, r.Node, r.Name, err)
	}
	return nil
}
