package wifi

import (
	"context"
	"fmt"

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
	// FindRadios returns, by MAC, the host namespace's radios once those with these
	// MACs are all there, waiting for the ones on their way back from another. When
	// some do not come it returns the others with an error.
	FindRadios(ctx context.Context, macs []string) (map[string]dot11.Radio, error)
	// PlaceRadio moves a radio into the namespace at netnsPath and names its
	// interface iface there.
	PlaceRadio(ctx context.Context, radio dot11.Radio, netnsPath, iface string) error
	// StartAP starts hostapd on iface and returns how to stop it.
	StartAP(ctx context.Context, node, netnsPath, iface string, cfg dot11.HostapdConfig) (dot11.Stop, error)
	// StartStation starts a station wpa_supplicant and returns how to stop it.
	StartStation(ctx context.Context, node, netnsPath, iface string, cfg dot11.StationConfig) (dot11.Stop, error)
	// SetMonitor puts iface in monitor mode on freqMHz; it starts no daemon.
	SetMonitor(ctx context.Context, netnsPath, iface string, freqMHz float64) error
	// SetMeshPoint makes a down iface a mesh point.
	SetMeshPoint(ctx context.Context, netnsPath, iface string) error
	// JoinMesh starts a mesh wpa_supplicant and returns how to stop it.
	JoinMesh(ctx context.Context, node, netnsPath, iface string, cfg dot11.MeshConfig) (dot11.Stop, error)
}

// Links addresses a radio's interface inside its node's namespace;
// adapters/netlink.Client satisfies it.
type Links interface {
	// AssignAddress sets the interface's MAC, address and routes.
	AssignAddress(ctx context.Context, spec netlink.AddressSpec) error
}

// Manager realises a Plan on hwsim radios: Prepare loads them, Attach places
// each in its node and starts its daemon, DetachNode stops those of a node that
// ended, Teardown stops the daemons and unloads hwsim. With an empty plan every
// method is a no-op. A Manager is driven by one goroutine at a time.
type Manager struct {
	driver Driver
	links  Links
	plan   Plan
	// loaded says that Prepare loaded the radios, so Teardown unloads them.
	loaded bool
	// ledger holds every radio given to a node and how to stop every running
	// daemon, both tagged with the radio's place.
	ledger medium.Ledger
}

// place is a ledger tag: the radio of a node's interface.
type place struct{ node, iface string }

// NewManager returns a Manager that realises plan through driver and links.
func NewManager(driver Driver, links Links, plan Plan) *Manager {
	return &Manager{driver: driver, links: links, plan: plan}
}

// Active reports whether the plan has any radio.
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
	w.loaded = true
	return nil
}

// Attach places every planned radio that is not in its node yet in the node's
// namespace, taken from netnsByNode, starts its daemon and reports it. The radios
// of a node that is not there stay on the host. Every radio is tried, once until its
// node is detached.
func (w *Manager) Attach(ctx context.Context, netnsByNode map[string]string, report func(string)) (_ []schema.Link, faults []medium.Fault) {
	var todo []RadioSpec
	var macs []string
	for _, r := range w.plan.Radios {
		tag := place{r.Node, r.Name}
		if _, running := netnsByNode[r.Node]; running && !w.ledger.Holds(func(held any) bool { return held == tag }) {
			todo, macs = append(todo, r), append(macs, r.MAC)
			// The kernel takes the radio back when the namespace dies
			w.ledger.Add(medium.Resource{Tag: tag, Release: func(context.Context) error { return nil }})
		}
	}
	if len(todo) == 0 {
		return nil, nil
	}
	byMAC, findErr := w.driver.FindRadios(ctx, macs)
	for _, r := range todo {
		host, found := byMAC[r.MAC]
		err := findErr
		if found {
			err = w.attachOne(ctx, r, host, netnsByNode[r.Node])
		}
		if err != nil {
			faults = append(faults, medium.Fault{Nodes: []string{r.Node}, Err: fmt.Errorf("node %q radio %q: %w", r.Node, r.Name, err)})
			continue
		}
		report(fmt.Sprintf("radio %s:%s started as %s", r.Node, r.Name, r.Radio.Role))
	}
	return nil, faults
}

// DetachNode stops the daemons on the radios of node, which does not run. They are
// the last to hold its namespace, so its radios then return to the host.
func (w *Manager) DetachNode(ctx context.Context, node string, _ map[string]string) []medium.Fault {
	if err := w.ledger.ReleaseMatching(ctx, func(tag any) bool { return tag.(place).node == node }); err != nil {
		return []medium.Fault{{Nodes: []string{node}, Err: err}}
	}
	return nil
}

// Teardown stops every running daemon, then unloads the mac80211_hwsim that
// Prepare loaded, best-effort, returning the first error. Neither step is
// cancelled by ctx.
func (w *Manager) Teardown(ctx context.Context) error {
	err := w.ledger.ReleaseAll(ctx)
	if !w.loaded {
		return err
	}
	if unloadErr := w.driver.Unload(context.WithoutCancel(ctx)); unloadErr != nil && err == nil {
		err = unloadErr
	}
	return err
}

// attachOne moves host, r's radio, into its node's namespace at netnsPath, names
// and addresses it, and starts the daemon of its role. A station starts whether or not its access point is there.
func (w *Manager) attachOne(ctx context.Context, r RadioSpec, host dot11.Radio, netnsPath string) error {
	if err := w.driver.PlaceRadio(ctx, host, netnsPath, r.Name); err != nil {
		return fmt.Errorf("place: %w", err)
	}
	if err := w.address(ctx, r, netnsPath); err != nil {
		return err
	}
	return w.start(ctx, r, netnsPath)
}

// address gives r's interface its MAC, address and routes. A mesh radio is
// made a mesh point first, while still down: wpa_supplicant would otherwise
// retype it with a down/up that drops the routes.
func (w *Manager) address(ctx context.Context, r RadioSpec, netnsPath string) error {
	if r.Radio.Role == schema.RadioRoleMesh {
		if err := w.driver.SetMeshPoint(ctx, netnsPath, r.Name); err != nil {
			return fmt.Errorf("set mesh point: %w", err)
		}
	}
	spec := netlink.AddressSpec{
		IfaceRef: netlink.IfaceRef{Netns: netnsPath, Iface: r.Name},
		MAC:      r.IfaceMAC, Address: r.Address, Gateway: r.Gateway, Routes: r.Routes,
	}
	if err := w.links.AssignAddress(ctx, spec); err != nil {
		return fmt.Errorf("assign address: %w", err)
	}
	return nil
}

// start starts the daemon of r's role: hostapd for an access point,
// wpa_supplicant for a station or a mesh point; a monitor is only tuned.
func (w *Manager) start(ctx context.Context, r RadioSpec, netnsPath string) error {
	var stop dot11.Stop
	var err error
	switch r.Radio.Role {
	case schema.RadioRoleAP:
		stop, err = w.driver.StartAP(ctx, r.Node, netnsPath, r.Name, medium.AccessPoint(r.Radio))
	case schema.RadioRoleStation:
		cfg := dot11.StationConfig{SSID: r.Radio.SSID, Security: medium.Security(r.Radio.Security)}
		stop, err = w.driver.StartStation(ctx, r.Node, netnsPath, r.Name, cfg)
	case schema.RadioRoleMonitor:
		err = w.driver.SetMonitor(ctx, netnsPath, r.Name, r.Radio.FrequencyMHz)
	case schema.RadioRoleMesh:
		cfg := dot11.MeshConfig{MeshID: r.Radio.SSID, FrequencyMHz: r.Radio.FrequencyMHz, Security: medium.Security(r.Radio.Security)}
		stop, err = w.driver.JoinMesh(ctx, r.Node, netnsPath, r.Name, cfg)
	}
	if err != nil {
		return fmt.Errorf("start %s: %w", r.Radio.Role, err)
	}
	if stop != nil {
		w.ledger.Add(medium.Resource{Tag: place{r.Node, r.Name}, Release: stop})
	}
	return nil
}
