package hardware

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"heracles/backend/adapters/dot11"
	"heracles/backend/adapters/netlink"
	"heracles/backend/schema"
)

// fakePort records every host operation in order, so a test can assert the
// sequence of claims and releases, which is the Port contract.
type fakePort struct {
	calls []string
	// failOn makes every operation whose record starts with it fail.
	failOn string
}

// record logs op and fails when op matches failOn.
func (f *fakePort) record(op string) error {
	f.calls = append(f.calls, op)
	if f.failOn != "" && strings.HasPrefix(op, f.failOn) {
		return errors.New("boom")
	}
	return nil
}

// Macvlan records the call.
func (f *fakePort) Macvlan(_ context.Context, s netlink.MacvlanSpec) error {
	return f.record(fmt.Sprintf("macvlan %s->%s@%s", s.Parent, s.Iface, s.Netns))
}

// MoveToNetns records the call.
func (f *fakePort) MoveToNetns(_ context.Context, s netlink.MoveSpec) error {
	return f.record(fmt.Sprintf("move-in %s->%s@%s", s.HostName, s.Iface, s.Netns))
}

// MoveToHost records the call.
func (f *fakePort) MoveToHost(_ context.Context, s netlink.MoveSpec) error {
	return f.record(fmt.Sprintf("move-out %s->%s@%s", s.Iface, s.HostName, s.Netns))
}

// Bridge records the call.
func (f *fakePort) Bridge(_ context.Context, s netlink.BridgeSpec) error {
	return f.record(fmt.Sprintf("bridge %s[%s]@%s", s.Name, strings.Join(s.Members, ","), s.Netns))
}

// RenameIn records the call.
func (f *fakePort) RenameIn(_ context.Context, ref netlink.IfaceRef, to string, _, _ time.Duration) error {
	return f.record(fmt.Sprintf("rename %s->%s@%s", ref.Iface, to, ref.Netns))
}

// AssignAddress records the call.
func (f *fakePort) AssignAddress(_ context.Context, s netlink.AddressSpec) error {
	return f.record(fmt.Sprintf("address %s mac=%s addr=%s gw=%s@%s", s.Iface, s.MAC, s.Address, s.Gateway, s.Netns))
}

// RemoveInNetns records the call.
func (f *fakePort) RemoveInNetns(_ context.Context, ref netlink.IfaceRef) error {
	return f.record(fmt.Sprintf("remove %s@%s", ref.Iface, ref.Netns))
}

// releaseFailingPort is a fakePort whose RemoveInNetns always fails.
type releaseFailingPort struct {
	*fakePort
}

// RemoveInNetns records the call and fails.
func (f releaseFailingPort) RemoveInNetns(ctx context.Context, ref netlink.IfaceRef) error {
	if err := f.fakePort.RemoveInNetns(ctx, ref); err != nil {
		return err
	}
	return errors.New("remove failed")
}

// fakeRadio is a scripted Radio recording its calls like fakePort.
type fakeRadio struct {
	calls       []string
	discovered  []dot11.Radio
	discoverErr error
	failOn      string
	// startedAPs maps each node to the hostapd config StartAP received.
	startedAPs map[string]dot11.HostapdConfig
	// inNetns is the name each phy's interface carries once moved; a phy
	// absent from it kept its host name.
	inNetns map[string]string
	// startedIfaces are the interfaces StartAP ran on, in call order.
	startedIfaces []string
}

// record logs op and fails when op matches failOn.
func (f *fakeRadio) record(op string) error {
	f.calls = append(f.calls, op)
	if f.failOn != "" && strings.HasPrefix(op, f.failOn) {
		return errors.New("boom")
	}
	return nil
}

// DiscoverRadios returns the scripted radios or error.
func (f *fakeRadio) DiscoverRadios(context.Context) ([]dot11.Radio, error) {
	return f.discovered, f.discoverErr
}

// MovePhyToNetns records the call.
func (f *fakeRadio) MovePhyToNetns(_ context.Context, phy, netnsPath string) error {
	return f.record(fmt.Sprintf("move-phy %s@%s", phy, netnsPath))
}

// RadioIface records the lookup and answers the interface's name in the
// namespace.
func (f *fakeRadio) RadioIface(_ context.Context, netnsPath string, radio dot11.Radio, _, _ time.Duration) (string, error) {
	if err := f.record(fmt.Sprintf("find-iface %s@%s", radio.Phy, netnsPath)); err != nil {
		return "", err
	}
	if name, ok := f.inNetns[radio.Phy]; ok {
		return name, nil
	}
	return radio.Iface, nil
}

// StartAP records the call and the config it received.
func (f *fakeRadio) StartAP(_ context.Context, node, netnsPath, iface string, cfg dot11.HostapdConfig) error {
	if f.startedAPs == nil {
		f.startedAPs = make(map[string]dot11.HostapdConfig)
	}
	f.startedAPs[node] = cfg
	f.startedIfaces = append(f.startedIfaces, iface)
	return f.record(fmt.Sprintf("start-ap %s@%s", node, netnsPath))
}

// StopDaemon records the call.
func (f *fakeRadio) StopDaemon(_ context.Context, node, iface string) error {
	return f.record("stop-ap " + node + "/" + iface)
}

// fakeHost is a scripted Host.
type fakeHost struct {
	ifaces        map[string]bool
	ifaceErr      error
	defaultRoutes []string
	routeErr      error
	// apiIface is the interface the control plane's address resolves to.
	apiIface    string
	apiIfaceErr error
}

// InterfaceExists answers from ifaces, or fails with ifaceErr.
func (f *fakeHost) InterfaceExists(_ context.Context, name string) (bool, error) {
	if f.ifaceErr != nil {
		return false, f.ifaceErr
	}
	return f.ifaces[name], nil
}

// DefaultRouteInterfaces returns the scripted routes or error.
func (f *fakeHost) DefaultRouteInterfaces(context.Context) ([]string, error) {
	return f.defaultRoutes, f.routeErr
}

// InterfaceForAddress returns the scripted interface or error.
func (f *fakeHost) InterfaceForAddress(context.Context, string) (string, error) {
	return f.apiIface, f.apiIfaceErr
}

// testWait bounds the fake rename, which never waits.
var testWait = RenameWait{Timeout: time.Second, Poll: time.Millisecond}

// nsOne and nsSeven are the namespace paths the tests hand to Attach.
const (
	nsOne   = "/proc/1/ns/net"
	nsSeven = "/proc/7/ns/net"
)

// wiredNode returns a hardware node claiming port under mode.
func wiredNode(name, port string, mode schema.HardwareMode) schema.Node {
	return schema.Node{
		Name:     name,
		Runtime:  schema.RuntimeHardware,
		Hardware: &schema.HardwareSpec{Kind: schema.HardwareKindEthernet, Port: port, Mode: mode},
	}
}

// pskRadio is a real access-point radio on port, broadcasting a protected
// network.
func pskRadio(port string) *schema.Radio {
	return &schema.Radio{
		Port: port, Role: schema.RadioRoleAP, SSID: "plant-wifi", FrequencyMHz: 2437,
		Security: schema.RadioSecurity{Mode: schema.SecurityWPA2PSK, Passphrase: "labpass1"},
	}
}

// apNode returns a router whose wlan0 is a real radio on port, addressed in
// the subnet of the node's gateway.
func apNode(name, port string) schema.Node {
	return schema.Node{
		Name:       name,
		Runtime:    schema.RuntimeImage,
		Gateway:    "10.30.2.254",
		Interfaces: []schema.Interface{{Name: "wlan0", Address: "10.30.2.1/24", Radio: pskRadio(port)}},
	}
}

// healthyHost has the inventory's port and a default route elsewhere.
func healthyHost() *fakeHost {
	return &fakeHost{ifaces: map[string]bool{"enp3s0": true}, defaultRoutes: []string{"eth0"}}
}

// wiredPlan is a one-node plan claiming enp3s0 with two links.
func wiredPlan(mode schema.HardwareMode) Plan {
	return Plan{Attachments: []Attachment{{
		Node: "plc-real", Port: "enp3s0", Mode: mode, Links: []string{"eth0", "eth1"},
	}}}
}

// radioPlan is a one-node plan claiming the phy1 radio as wlan0.
func radioPlan() Plan {
	r := *pskRadio("lab-radio")
	r.Security.Pmf = true
	return Plan{Attachments: []Attachment{{
		Node:  "ap-real",
		Port:  "phy1",
		Radio: &RadioClaim{Iface: "wlan0", Address: "10.30.2.1/24", Gateway: "10.30.2.254", Radio: r},
	}}}
}

// labRadio is a host radio carrying an interface, the shape Attach needs.
func labRadio() *fakeRadio {
	return &fakeRadio{discovered: []dot11.Radio{{Phy: "phy1", Iface: "wlp2s0", MAC: "aa:bb:cc:dd:ee:ff"}}}
}

// newManager builds a Manager with a loopback control plane and its own
// Claims.
func newManager(p Port, h *fakeHost, r *fakeRadio, plan Plan) *Manager {
	return NewManager(p, h, r, testWait, plan, "127.0.0.1:8080", NewClaims())
}

// TestBuildPlan checks the attachments BuildPlan derives from nodes, links
// and the inventory.
func TestBuildPlan(t *testing.T) {
	inventory := map[string]string{"uplink-a": "enp3s0", "lab-radio": "phy1"}
	egressAP := apNode("ap-real", "lab-radio")
	egressAP.Egress = &schema.Egress{Mode: schema.EgressInternet}
	offSubnetAP := apNode("ap-real", "lab-radio")
	offSubnetAP.Gateway = "10.40.0.1"
	offSubnetAP.Interfaces[0].MAC = "02:00:00:00:00:aa"
	unaddressedAP := apNode("ap-real", "lab-radio")
	unaddressedAP.Interfaces[0].Address = ""
	plc := schema.Node{Name: "plc", Interfaces: []schema.Interface{{Name: "eth1", Address: "10.40.0.5/24"}}}

	cases := []struct {
		name  string
		nodes []schema.Node
		links []schema.Link
		want  []Attachment
	}{
		{
			name: "wired port resolves through the inventory and takes the node's wired links",
			nodes: []schema.Node{
				{Name: "plc-sim", Runtime: schema.RuntimeImage},
				wiredNode("plc-real", "uplink-a", schema.HardwareModeMacvlan),
			},
			links: []schema.Link{
				{A: schema.Endpoint{Node: "plc-real", Iface: "eth0"}, B: schema.Endpoint{Node: "plc-sim", Iface: "eth0"}},
				{A: schema.Endpoint{Node: "plc-sim", Iface: "eth1"}, B: schema.Endpoint{Node: "plc-real", Iface: "eth1"}},
				{A: schema.Endpoint{Node: "plc-real", Iface: "wlan0"}, B: schema.Endpoint{Node: "ap", Iface: "wlan0"}, Wireless: true},
			},
			want: []Attachment{{Node: "plc-real", Port: "enp3s0", Mode: schema.HardwareModeMacvlan, Links: []string{"eth0", "eth1"}}},
		},
		{
			name:  "real radio carries its interface, the gateway in its subnet and the authored network",
			nodes: []schema.Node{apNode("ap-real", "lab-radio")},
			want: []Attachment{{Node: "ap-real", Port: "phy1", Radio: &RadioClaim{
				Iface: "wlan0", Address: "10.30.2.1/24", Gateway: "10.30.2.254", Radio: *pskRadio("lab-radio"),
			}}},
		},
		{
			name:  "gateway outside the radio's subnet is dropped, the authored MAC kept",
			nodes: []schema.Node{offSubnetAP},
			want: []Attachment{{Node: "ap-real", Port: "phy1", Radio: &RadioClaim{
				Iface: "wlan0", MAC: "02:00:00:00:00:aa", Address: "10.30.2.1/24", Radio: *pskRadio("lab-radio"),
			}}},
		},
		{
			name:  "unaddressed radio gets no gateway",
			nodes: []schema.Node{unaddressedAP},
			want: []Attachment{{Node: "ap-real", Port: "phy1", Radio: &RadioClaim{
				Iface: "wlan0", Radio: *pskRadio("lab-radio"),
			}}},
		},
		{
			name:  "egress node's gateway carries only the scenario's other subnets",
			nodes: []schema.Node{egressAP, plc},
			want: []Attachment{{Node: "ap-real", Port: "phy1", Radio: &RadioClaim{
				Iface: "wlan0", Address: "10.30.2.1/24", Gateway: "10.30.2.254", Routes: []string{"10.40.0.0/24"}, Radio: *pskRadio("lab-radio"),
			}}},
		},
		{
			name:  "simulated radio stays with the wifi medium",
			nodes: []schema.Node{apNode("ap-sim", "")},
		},
		{
			name:  "fully emulated scenario plans nothing",
			nodes: []schema.Node{{Name: "n", Runtime: schema.RuntimeImage}},
		},
		{
			name: "macvlans share a host port",
			nodes: []schema.Node{
				wiredNode("one", "uplink-a", schema.HardwareModeMacvlan),
				wiredNode("two", "uplink-a", schema.HardwareModeMacvlan),
			},
			want: []Attachment{
				{Node: "one", Port: "enp3s0", Mode: schema.HardwareModeMacvlan},
				{Node: "two", Port: "enp3s0", Mode: schema.HardwareModeMacvlan},
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			plan, err := BuildPlan(tc.nodes, tc.links, inventory)
			if err != nil {
				t.Fatalf("BuildPlan: %v", err)
			}
			if !reflect.DeepEqual(plan.Attachments, tc.want) {
				t.Fatalf("Attachments = %+v, want %+v", plan.Attachments, tc.want)
			}
		})
	}
}

// TestBuildPlanRefuses checks the plans BuildPlan rejects, each with an
// error naming the reason and no partial plan.
func TestBuildPlanRefuses(t *testing.T) {
	inventory := map[string]string{"uplink-a": "enp3s0", "uplink-b": "enp3s0"}
	cases := []struct {
		name    string
		nodes   []schema.Node
		wantErr string
	}{
		{
			name:    "logical port absent from the inventory",
			nodes:   []schema.Node{wiredNode("plc-real", "uplink-z", schema.HardwareModeMacvlan)},
			wantErr: "no host port named",
		},
		{
			name: "unknown hardware kind",
			nodes: []schema.Node{{
				Name: "mystery", Runtime: schema.RuntimeHardware,
				Hardware: &schema.HardwareSpec{Kind: schema.HardwareKind("infiniband"), Port: "uplink-a"},
			}},
			wantErr: "unknown hardware kind",
		},
		{
			name:    "passthrough then macvlan on one port",
			nodes:   []schema.Node{wiredNode("one", "uplink-a", schema.HardwareModePassthrough), wiredNode("two", "uplink-b", schema.HardwareModeMacvlan)},
			wantErr: "already claimed",
		},
		{
			name:    "macvlan then passthrough on one port",
			nodes:   []schema.Node{wiredNode("one", "uplink-a", schema.HardwareModeMacvlan), wiredNode("two", "uplink-b", schema.HardwareModePassthrough)},
			wantErr: "already claimed",
		},
		{
			name:    "two radios on one wiphy",
			nodes:   []schema.Node{apNode("one", "uplink-a"), apNode("two", "uplink-b")},
			wantErr: "already claimed",
		},
		{
			name:    "real radio absent from the inventory",
			nodes:   []schema.Node{apNode("ap", "lab-radio")},
			wantErr: "no host port named",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			plan, err := BuildPlan(tc.nodes, nil, inventory)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("BuildPlan error = %v, want one containing %q", err, tc.wantErr)
			}
			if len(plan.Attachments) != 0 {
				t.Fatalf("BuildPlan returned a partial plan %+v with its error", plan)
			}
		})
	}
}

// TestInactiveManagerDoesNothing checks a plan without hardware makes every
// method a no-op that touches neither the host nor the drivers.
func TestInactiveManagerDoesNothing(t *testing.T) {
	p := &fakePort{}
	h := &fakeHost{routeErr: errors.New("never read")}
	r := &fakeRadio{discoverErr: errors.New("never read")}
	m := newManager(p, h, r, Plan{})
	if m.Active() {
		t.Fatal("Active = true for an empty plan")
	}
	if err := m.Prepare(t.Context()); err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	if err := m.Attach(t.Context(), nil, nil); err != nil {
		t.Fatalf("Attach: %v", err)
	}
	if err := m.Teardown(t.Context()); err != nil {
		t.Fatalf("Teardown: %v", err)
	}
	if len(p.calls)+len(r.calls) != 0 {
		t.Fatalf("calls = %v %v, want none", p.calls, r.calls)
	}
}

// TestPrepareAccepts checks the plans and hosts whose resources Prepare lets
// the scenario borrow, without changing the host.
func TestPrepareAccepts(t *testing.T) {
	cases := []struct {
		name       string
		plan       Plan
		radio      *fakeRadio
		apiAddress string
	}{
		{name: "lendable wired port", plan: wiredPlan(schema.HardwareModeMacvlan), radio: &fakeRadio{}, apiAddress: "127.0.0.1:8080"},
		{name: "wired plan never asks the 802.11 driver", plan: wiredPlan(schema.HardwareModeMacvlan), radio: &fakeRadio{discoverErr: errors.New("no 802.11")}, apiAddress: "127.0.0.1:8080"},
		{name: "radio the host does not route through", plan: radioPlan(), radio: labRadio(), apiAddress: "127.0.0.1:8080"},
		{name: "radio carrying no interface yet", plan: radioPlan(), radio: &fakeRadio{discovered: []dot11.Radio{{Phy: "phy1"}}}, apiAddress: "127.0.0.1:8080"},
		{name: "unset control plane address", plan: wiredPlan(schema.HardwareModeMacvlan), radio: &fakeRadio{}, apiAddress: ""},
		{name: "malformed control plane address", plan: wiredPlan(schema.HardwareModeMacvlan), radio: &fakeRadio{}, apiAddress: "not-an-address"},
		{name: "wildcard control plane address", plan: wiredPlan(schema.HardwareModeMacvlan), radio: &fakeRadio{}, apiAddress: "0.0.0.0:8080"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := &fakePort{}
			m := NewManager(p, healthyHost(), tc.radio, testWait, tc.plan, tc.apiAddress, NewClaims())
			if err := m.Prepare(t.Context()); err != nil {
				t.Fatalf("Prepare: %v", err)
			}
			if len(p.calls)+len(tc.radio.calls) != 0 {
				t.Fatalf("Prepare changed the host: %v %v", p.calls, tc.radio.calls)
			}
		})
	}
}

// TestPrepareRefuses checks every guard that stops a deploy before any node
// exists, including a guard that cannot read the host.
func TestPrepareRefuses(t *testing.T) {
	cases := []struct {
		name    string
		host    func(*fakeHost)
		plan    Plan
		radio   *fakeRadio
		wantErr string
	}{
		{name: "port carrying a default route", host: func(h *fakeHost) { h.defaultRoutes = []string{"eth0", "enp3s0"} }, plan: wiredPlan(schema.HardwareModeMacvlan), radio: &fakeRadio{}, wantErr: "default route"},
		{name: "port the control plane listens on", host: func(h *fakeHost) { h.apiIface = "enp3s0" }, plan: wiredPlan(schema.HardwareModeMacvlan), radio: &fakeRadio{}, wantErr: "control plane listens on"},
		{name: "port the host does not have", host: func(h *fakeHost) { h.ifaces["enp3s0"] = false }, plan: wiredPlan(schema.HardwareModeMacvlan), radio: &fakeRadio{}, wantErr: "does not have"},
		{name: "unreadable routing table", host: func(h *fakeHost) { h.routeErr = errors.New("proc unavailable") }, plan: wiredPlan(schema.HardwareModeMacvlan), radio: &fakeRadio{}, wantErr: "default route: proc unavailable"},
		{name: "unresolvable control plane interface", host: func(h *fakeHost) { h.apiIfaceErr = errors.New("netlink unavailable") }, plan: wiredPlan(schema.HardwareModeMacvlan), radio: &fakeRadio{}, wantErr: "control plane's interface"},
		{name: "unreadable port", host: func(h *fakeHost) { h.ifaceErr = errors.New("sysfs unavailable") }, plan: wiredPlan(schema.HardwareModeMacvlan), radio: &fakeRadio{}, wantErr: "check port"},
		{name: "radio whose interface carries a default route", host: func(h *fakeHost) { h.defaultRoutes = []string{"wlp2s0"} }, plan: radioPlan(), radio: labRadio(), wantErr: "default route"},
		{name: "radio the host does not have", host: func(*fakeHost) {}, plan: radioPlan(), radio: &fakeRadio{discovered: []dot11.Radio{{Phy: "phy0", Iface: "wlan0"}}}, wantErr: "does not have"},
		{name: "radio driver that cannot answer", host: func(*fakeHost) {}, plan: radioPlan(), radio: &fakeRadio{discoverErr: errors.New("sysfs unavailable")}, wantErr: "list this host's radios"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := healthyHost()
			tc.host(h)
			p := &fakePort{}
			m := NewManager(p, h, tc.radio, testWait, tc.plan, "10.0.0.5:8080", NewClaims())
			err := m.Prepare(t.Context())
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) || !strings.HasPrefix(err.Error(), "prepare hardware: ") {
				t.Fatalf("Prepare error = %v, want a prepare error containing %q", err, tc.wantErr)
			}
			if len(p.calls)+len(tc.radio.calls) != 0 {
				t.Fatalf("Prepare changed the host before refusing: %v %v", p.calls, tc.radio.calls)
			}
		})
	}
}

// TestAttachAndTeardownWiredPort checks the host operations each claim mode
// performs, and that Teardown undoes them in reverse.
func TestAttachAndTeardownWiredPort(t *testing.T) {
	cases := []struct {
		name string
		mode schema.HardwareMode
		want []string
	}{
		{
			name: "macvlan is created, bridged, then deleted",
			mode: schema.HardwareModeMacvlan,
			want: []string{
				"macvlan enp3s0->hw0@" + nsOne,
				"bridge hwbr0[hw0,eth0,eth1]@" + nsOne,
				"remove hwbr0@" + nsOne,
				"remove hw0@" + nsOne,
			},
		},
		{
			name: "passthrough port is moved in, bridged, then handed back to the host",
			mode: schema.HardwareModePassthrough,
			want: []string{
				"move-in enp3s0->hw0@" + nsOne,
				"bridge hwbr0[hw0,eth0,eth1]@" + nsOne,
				"remove hwbr0@" + nsOne,
				"move-out hw0->enp3s0@" + nsOne,
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := &fakePort{}
			m := newManager(p, healthyHost(), &fakeRadio{}, wiredPlan(tc.mode))
			if err := m.Attach(t.Context(), map[string]string{"plc-real": nsOne}, nil); err != nil {
				t.Fatalf("Attach: %v", err)
			}
			if err := m.Teardown(t.Context()); err != nil {
				t.Fatalf("Teardown: %v", err)
			}
			if !reflect.DeepEqual(p.calls, tc.want) {
				t.Fatalf("calls = %v, want %v", p.calls, tc.want)
			}
		})
	}
}

// TestAttachRollsBack checks a failed Attach returns its cause and releases
// everything it had claimed, across nodes.
func TestAttachRollsBack(t *testing.T) {
	twoNodes := Plan{Attachments: []Attachment{
		{Node: "first", Port: "enp3s0", Mode: schema.HardwareModeMacvlan, Links: []string{"eth0"}},
		{Node: "second", Port: "enp4s0", Mode: schema.HardwareModeMacvlan, Links: []string{"eth0"}},
	}}
	cases := []struct {
		name    string
		plan    Plan
		failOn  string
		netns   map[string]string
		wantErr string
		want    []string
	}{
		{
			name: "bridge failure deletes the macvlan", plan: wiredPlan(schema.HardwareModeMacvlan), failOn: "bridge",
			netns: map[string]string{"plc-real": nsOne}, wantErr: "bridge: boom",
			want: []string{"macvlan enp3s0->hw0@" + nsOne, "bridge hwbr0[hw0,eth0,eth1]@" + nsOne, "remove hw0@" + nsOne},
		},
		{
			name: "passthrough move failure claims nothing", plan: wiredPlan(schema.HardwareModePassthrough), failOn: "move-in",
			netns: map[string]string{"plc-real": nsOne}, wantErr: `node "plc-real": boom`,
			want: []string{"move-in enp3s0->hw0@" + nsOne},
		},
		{
			name: "second node's failure releases the first node", plan: twoNodes, failOn: "macvlan enp4s0",
			netns: map[string]string{"first": nsOne, "second": nsSeven}, wantErr: `node "second": boom`,
			want: []string{
				"macvlan enp3s0->hw0@" + nsOne, "bridge hwbr0[hw0,eth0]@" + nsOne, "macvlan enp4s0->hw0@" + nsSeven,
				"remove hwbr0@" + nsOne, "remove hw0@" + nsOne,
			},
		},
		{
			name: "missing namespace claims nothing", plan: wiredPlan(schema.HardwareModeMacvlan),
			netns: map[string]string{"other": nsOne}, wantErr: `no namespace for node "plc-real"`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := &fakePort{failOn: tc.failOn}
			h := healthyHost()
			h.ifaces["enp4s0"] = true
			m := newManager(p, h, &fakeRadio{}, tc.plan)
			err := m.Attach(t.Context(), tc.netns, nil)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("Attach error = %v, want one containing %q", err, tc.wantErr)
			}
			if !reflect.DeepEqual(p.calls, tc.want) {
				t.Fatalf("calls = %v, want %v", p.calls, tc.want)
			}
		})
	}
}

// TestAttachReportsARollbackFailure checks a release that fails during
// rollback reaches the caller joined to the original cause, since the ledger
// forgets it.
func TestAttachReportsARollbackFailure(t *testing.T) {
	p := releaseFailingPort{fakePort: &fakePort{failOn: "bridge"}}
	m := newManager(p, healthyHost(), &fakeRadio{}, wiredPlan(schema.HardwareModeMacvlan))

	err := m.Attach(t.Context(), map[string]string{"plc-real": nsOne}, nil)
	if err == nil || !strings.Contains(err.Error(), "bridge: boom") || !strings.Contains(err.Error(), "remove failed") {
		t.Fatalf("Attach error = %v, want the bridge failure joined to the failed release", err)
	}
}

// TestTeardownReturnsTheFirstReleaseError checks Teardown tries every
// release, reports the first failure, and leaves nothing for a second call.
func TestTeardownReturnsTheFirstReleaseError(t *testing.T) {
	p := &fakePort{}
	m := newManager(p, healthyHost(), &fakeRadio{}, wiredPlan(schema.HardwareModePassthrough))
	var reported []string
	if err := m.Attach(t.Context(), map[string]string{"plc-real": nsOne}, func(msg string) { reported = append(reported, msg) }); err != nil {
		t.Fatalf("Attach: %v", err)
	}
	if want := []string{"host port enp3s0 claimed by node plc-real (passthrough)"}; !slices.Equal(reported, want) {
		t.Fatalf("reported %q, want %q", reported, want)
	}
	p.failOn = "remove"
	err := m.Teardown(t.Context())
	if err == nil || err.Error() != "boom" {
		t.Fatalf("Teardown error = %v, want the bridge removal's failure", err)
	}
	if last := p.calls[len(p.calls)-1]; last != "move-out hw0->enp3s0@"+nsOne {
		t.Fatalf("last call = %q, want the port handed back despite the earlier failure", last)
	}
	if err := m.Teardown(t.Context()); err != nil {
		t.Fatalf("second Teardown = %v, want a no-op", err)
	}
}

// TestAttachRechecksTheGuardsOnTheHostAsItIsNow checks Attach refuses a port
// that started carrying the default route after Prepare passed.
func TestAttachRechecksTheGuardsOnTheHostAsItIsNow(t *testing.T) {
	p := &fakePort{}
	h := healthyHost()
	m := newManager(p, h, &fakeRadio{}, wiredPlan(schema.HardwareModeMacvlan))
	if err := m.Prepare(t.Context()); err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	h.defaultRoutes = append(h.defaultRoutes, "enp3s0")
	err := m.Attach(t.Context(), map[string]string{"plc-real": nsOne}, nil)
	if err == nil || !strings.HasPrefix(err.Error(), "attach hardware: ") || !strings.Contains(err.Error(), "default route") {
		t.Fatalf("Attach error = %v, want an attach refusal naming the default route", err)
	}
	if len(p.calls) != 0 {
		t.Fatalf("calls = %v, want none", p.calls)
	}
}

// TestAttachRadio checks the radio sequence: move, find by wiphy, rename,
// address, then hostapd with the authored network.
func TestAttachRadio(t *testing.T) {
	p := &fakePort{}
	r := labRadio()
	m := newManager(p, healthyHost(), r, radioPlan())

	var reported []string
	if err := m.Attach(t.Context(), map[string]string{"ap-real": nsSeven}, func(msg string) { reported = append(reported, msg) }); err != nil {
		t.Fatalf("Attach: %v", err)
	}
	if want := []string{"host radio phy1 serves node ap-real as access point wlan0"}; !slices.Equal(reported, want) {
		t.Fatalf("reported %q, want %q", reported, want)
	}
	if want := []string{"move-phy phy1@" + nsSeven, "find-iface phy1@" + nsSeven, "start-ap ap-real@" + nsSeven}; !reflect.DeepEqual(r.calls, want) {
		t.Fatalf("radio calls = %v, want %v", r.calls, want)
	}
	want := []string{
		"rename wlp2s0->wlan0@" + nsSeven,
		"address wlan0 mac= addr=10.30.2.1/24 gw=10.30.2.254@" + nsSeven,
	}
	if !reflect.DeepEqual(p.calls, want) {
		t.Fatalf("port calls = %v, want %v", p.calls, want)
	}
	wantCfg := dot11.HostapdConfig{
		SSID:         "plant-wifi",
		FrequencyMHz: 2437,
		Security:     dot11.Security{Mode: dot11.SecurityWPA2PSK, Passphrase: "labpass1", Pmf: true},
	}
	if cfg := r.startedAPs["ap-real"]; !reflect.DeepEqual(cfg, wantCfg) {
		t.Fatalf("hostapd config = %+v, want %+v", cfg, wantCfg)
	}
	if !reflect.DeepEqual(r.startedIfaces, []string{"wlan0"}) {
		t.Fatalf("hostapd interfaces = %v, want [wlan0]", r.startedIfaces)
	}
}

// TestAttachRadioRenamesTheMovedInterfaceNotItsHostName checks the rename
// targets the name the kernel gave the moved card when the node already held
// its host name.
func TestAttachRadioRenamesTheMovedInterfaceNotItsHostName(t *testing.T) {
	p := &fakePort{}
	r := &fakeRadio{
		discovered: []dot11.Radio{{Phy: "phy1", Index: 1, Iface: "wlan0", MAC: "aa:bb:cc:dd:ee:ff"}},
		inNetns:    map[string]string{"phy1": "wlan1"},
	}
	m := newManager(p, healthyHost(), r, radioPlan())
	if err := m.Attach(t.Context(), map[string]string{"ap-real": nsSeven}, nil); err != nil {
		t.Fatalf("Attach: %v", err)
	}
	if len(p.calls) == 0 || p.calls[0] != "rename wlan1->wlan0@"+nsSeven {
		t.Fatalf("port calls = %v, want the moved card (wlan1) renamed", p.calls)
	}
}

// TestAttachRadioStopsAtTheFailedStep checks each failing step of the radio
// sequence stops the ones after it, names itself, and leaves no hostapd to
// stop.
func TestAttachRadioStopsAtTheFailedStep(t *testing.T) {
	addressed := []string{"rename wlp2s0->wlan0@" + nsSeven, "address wlan0 mac= addr=10.30.2.1/24 gw=10.30.2.254@" + nsSeven}
	failing := func(op string) *fakeRadio {
		r := labRadio()
		r.failOn = op
		return r
	}
	cases := []struct {
		name       string
		radio      *fakeRadio
		portFailOn string
		wantErr    string
		wantPort   []string
	}{
		{name: "wiphy with no interface", radio: &fakeRadio{discovered: []dot11.Radio{{Phy: "phy1"}}}, wantErr: "carries no interface"},
		{name: "move", radio: failing("move-phy"), wantErr: `claim radio "phy1"`},
		{name: "lookup in the namespace", radio: failing("find-iface"), wantErr: `find radio "phy1"`},
		{name: "rename", radio: labRadio(), portFailOn: "rename", wantErr: `rename radio "phy1" to "wlan0"`, wantPort: addressed[:1]},
		{name: "address", radio: labRadio(), portFailOn: "address", wantErr: `address radio "wlan0"`, wantPort: addressed},
		{name: "hostapd start", radio: failing("start-ap"), wantErr: "start access point", wantPort: addressed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := &fakePort{failOn: tc.portFailOn}
			m := newManager(p, healthyHost(), tc.radio, radioPlan())
			err := m.Attach(t.Context(), map[string]string{"ap-real": nsSeven}, nil)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("Attach error = %v, want one containing %q", err, tc.wantErr)
			}
			if !reflect.DeepEqual(p.calls, tc.wantPort) {
				t.Fatalf("port calls = %v, want %v", p.calls, tc.wantPort)
			}
			for _, c := range tc.radio.calls {
				if strings.HasPrefix(c, "stop-ap") {
					t.Fatalf("radio calls = %v: stopped a daemon that never started", tc.radio.calls)
				}
			}
		})
	}
}

// TestTeardownStopsTheAccessPoint checks a claimed radio's release is its
// hostapd alone.
func TestTeardownStopsTheAccessPoint(t *testing.T) {
	p := &fakePort{}
	r := labRadio()
	m := newManager(p, healthyHost(), r, radioPlan())
	if err := m.Attach(t.Context(), map[string]string{"ap-real": nsSeven}, nil); err != nil {
		t.Fatalf("Attach: %v", err)
	}
	r.calls, p.calls = nil, nil

	if err := m.Teardown(t.Context()); err != nil {
		t.Fatalf("Teardown: %v", err)
	}
	if want := []string{"stop-ap ap-real/wlan0"}; !reflect.DeepEqual(r.calls, want) {
		t.Fatalf("radio calls = %v, want %v", r.calls, want)
	}
	if len(p.calls) != 0 {
		t.Fatalf("port calls = %v, want none", p.calls)
	}
}

// TestAttachReportsARadioDiscoveryFailure checks Attach re-reads the host's
// radios and stops when it cannot.
func TestAttachReportsARadioDiscoveryFailure(t *testing.T) {
	r := &fakeRadio{discoverErr: errors.New("sysfs unavailable")}
	m := newManager(&fakePort{}, healthyHost(), r, radioPlan())
	err := m.Attach(t.Context(), map[string]string{"ap-real": nsSeven}, nil)
	if err == nil || !strings.Contains(err.Error(), "attach hardware: list this host's radios") {
		t.Fatalf("Attach error = %v, want the discovery failure", err)
	}
	if len(r.calls) != 0 {
		t.Fatalf("radio calls = %v, want none", r.calls)
	}
}

// claimStep is one scenario's Attach or Teardown in a Claims sequence.
type claimStep struct {
	who     string
	attach  bool
	refused bool
}

// TestClaimsAcrossScenarios checks the host-wide record across scenarios: a
// passthrough port or a radio is refused while any other scenario holds it,
// shared or whole; macvlans share a port; each release frees only its own
// holder.
func TestClaimsAcrossScenarios(t *testing.T) {
	macvlan, passthrough := wiredPlan(schema.HardwareModeMacvlan), wiredPlan(schema.HardwareModePassthrough)
	attach := func(who string) claimStep { return claimStep{who: who, attach: true} }
	refuse := func(who string) claimStep { return claimStep{who: who, attach: true, refused: true} }
	release := func(who string) claimStep { return claimStep{who: who} }
	cases := []struct {
		name  string
		plans map[string]Plan
		steps []claimStep
	}{
		{
			name:  "passthrough is refused to a second passthrough until released",
			plans: map[string]Plan{"a": passthrough, "b": passthrough},
			steps: []claimStep{attach("a"), refuse("b"), release("a"), attach("b")},
		},
		{
			name:  "radio is refused to a second scenario until released",
			plans: map[string]Plan{"a": radioPlan(), "b": radioPlan()},
			steps: []claimStep{attach("a"), refuse("b"), release("a"), attach("b")},
		},
		{
			name:  "macvlan is refused on a port held in passthrough",
			plans: map[string]Plan{"a": passthrough, "b": macvlan},
			steps: []claimStep{attach("a"), refuse("b"), release("a"), attach("b")},
		},
		{
			name:  "passthrough is refused on a port a macvlan shares",
			plans: map[string]Plan{"a": macvlan, "b": passthrough},
			steps: []claimStep{attach("a"), refuse("b"), release("a"), attach("b")},
		},
		{
			name:  "macvlans of several scenarios share a port",
			plans: map[string]Plan{"a": macvlan, "b": macvlan, "c": macvlan},
			steps: []claimStep{attach("a"), attach("b"), attach("c")},
		},
		{
			name:  "releasing one shared holder keeps the port held by the other",
			plans: map[string]Plan{"a": macvlan, "b": macvlan, "c": passthrough},
			steps: []claimStep{attach("a"), attach("b"), release("a"), refuse("c"), release("b"), attach("c")},
		},
		{
			name:  "a refused claim holds nothing",
			plans: map[string]Plan{"a": passthrough, "b": macvlan, "c": passthrough},
			steps: []claimStep{attach("a"), refuse("b"), release("a"), attach("c")},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			claims := NewClaims()
			managers := map[string]*Manager{}
			for who, plan := range tc.plans {
				managers[who] = NewManager(&fakePort{}, healthyHost(), labRadio(), testWait, plan, "", claims)
			}
			netns := map[string]string{"plc-real": nsOne, "ap-real": nsSeven}
			for i, step := range tc.steps {
				m := managers[step.who]
				if !step.attach {
					if err := m.Teardown(t.Context()); err != nil {
						t.Fatalf("step %d: %s Teardown: %v", i, step.who, err)
					}
					continue
				}
				err := m.Attach(t.Context(), netns, nil)
				if step.refused {
					if err == nil || !strings.Contains(err.Error(), "held by another scenario") {
						t.Fatalf("step %d: %s Attach error = %v, want the resource held by another scenario", i, step.who, err)
					}
					continue
				}
				if err != nil {
					t.Fatalf("step %d: %s Attach: %v", i, step.who, err)
				}
			}
		})
	}
}
