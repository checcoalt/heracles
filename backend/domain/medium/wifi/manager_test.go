package wifi

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"heracles/backend/adapters/dot11"
	"heracles/backend/adapters/netlink"
	"heracles/backend/schema"
)

// errFakeRadio is the failure the fake returns when configured to fail.
var errFakeRadio = errors.New("fake radio failure")

// daemonKey is the (node, radio) identity the fake tracks daemons by, as
// adapters/dot11 does.
func daemonKey(node, radio string) string {
	return node + "/" + radio
}

// fakeRadio is a Driver and Links that records the host state each call
// would produce and fails with the configured errors.
type fakeRadio struct {
	loaded        int
	unloaded      bool
	discoverCalls int
	discovered    []dot11.Radio
	moved         map[string]string              // phy -> netns path
	renamed       map[string]string              // netns path/old name -> new name
	assigned      map[string]netlink.AddressSpec // netns path/iface -> spec
	startedAPs    map[string]dot11.HostapdConfig // daemonKey -> cfg
	startedStas   map[string]dot11.StationConfig // daemonKey -> cfg
	monitors      map[string]float64             // netns path/iface -> MHz
	joinedMesh    map[string]dot11.MeshConfig    // daemonKey -> cfg
	calls         []string                       // mesh-point, assign, join-mesh, in order
	stopped       []string                       // daemonKey, in order
	// inNetns is the name a phy's interface carries once moved; a phy
	// absent from it keeps its host name.
	inNetns map[string]string

	loadErr, unloadErr, discoverErr, moveErr, findErr, renameErr, assignErr     error
	startAPErr, startStationErr, monitorErr, meshPointErr, joinMeshErr, stopErr error
}

// Load records the number of radios loaded.
func (f *fakeRadio) Load(_ context.Context, n int) error {
	f.loaded = n
	return f.loadErr
}

// Unload records the unload.
func (f *fakeRadio) Unload(context.Context) error {
	f.unloaded = true
	return f.unloadErr
}

// DiscoverRadios returns the configured host radios.
func (f *fakeRadio) DiscoverRadios(context.Context) ([]dot11.Radio, error) {
	f.discoverCalls++
	return f.discovered, f.discoverErr
}

// MovePhyToNetns records the phy's namespace.
func (f *fakeRadio) MovePhyToNetns(_ context.Context, phy, netnsPath string) error {
	if f.moveErr != nil {
		return f.moveErr
	}
	f.moved = setKey(f.moved, phy, netnsPath)
	return nil
}

// RadioIface returns the moved interface's name.
func (f *fakeRadio) RadioIface(_ context.Context, _ string, radio dot11.Radio, _, _ time.Duration) (string, error) {
	if f.findErr != nil {
		return "", f.findErr
	}
	if name, ok := f.inNetns[radio.Phy]; ok {
		return name, nil
	}
	return radio.Iface, nil
}

// RenameIn records the rename.
func (f *fakeRadio) RenameIn(_ context.Context, ref netlink.IfaceRef, to string, _, _ time.Duration) error {
	if f.renameErr != nil {
		return f.renameErr
	}
	f.renamed = setKey(f.renamed, ref.Netns+"/"+ref.Iface, to)
	return nil
}

// AssignAddress records the address spec.
func (f *fakeRadio) AssignAddress(_ context.Context, spec netlink.AddressSpec) error {
	if f.assignErr != nil {
		return f.assignErr
	}
	f.calls = append(f.calls, "assign")
	f.assigned = setKey(f.assigned, spec.Netns+"/"+spec.Iface, spec)
	return nil
}

// StartAP records the access point's configuration.
func (f *fakeRadio) StartAP(_ context.Context, node, _, iface string, cfg dot11.HostapdConfig) error {
	if f.startAPErr != nil {
		return f.startAPErr
	}
	f.startedAPs = setKey(f.startedAPs, daemonKey(node, iface), cfg)
	return nil
}

// StartStation records the station's configuration.
func (f *fakeRadio) StartStation(_ context.Context, node, _, iface string, cfg dot11.StationConfig) error {
	if f.startStationErr != nil {
		return f.startStationErr
	}
	f.startedStas = setKey(f.startedStas, daemonKey(node, iface), cfg)
	return nil
}

// SetMonitor records the monitor's frequency.
func (f *fakeRadio) SetMonitor(_ context.Context, netnsPath, iface string, freqMHz float64) error {
	if f.monitorErr != nil {
		return f.monitorErr
	}
	f.monitors = setKey(f.monitors, netnsPath+"/"+iface, freqMHz)
	return nil
}

// SetMeshPoint records the retype.
func (f *fakeRadio) SetMeshPoint(context.Context, string, string) error {
	if f.meshPointErr != nil {
		return f.meshPointErr
	}
	f.calls = append(f.calls, "mesh-point")
	return nil
}

// JoinMesh records the mesh configuration.
func (f *fakeRadio) JoinMesh(_ context.Context, node, _, iface string, cfg dot11.MeshConfig) error {
	if f.joinMeshErr != nil {
		return f.joinMeshErr
	}
	f.calls = append(f.calls, "join-mesh")
	f.joinedMesh = setKey(f.joinedMesh, daemonKey(node, iface), cfg)
	return nil
}

// StopDaemon records the stop.
func (f *fakeRadio) StopDaemon(_ context.Context, node, radio string) error {
	f.stopped = append(f.stopped, daemonKey(node, radio))
	return f.stopErr
}

// setKey sets m[k] = v, allocating m when nil, and returns m.
func setKey[V any](m map[string]V, k string, v V) map[string]V {
	if m == nil {
		m = make(map[string]V)
	}
	m[k] = v
	return m
}

// testWait is the rename wait the fakes ignore.
var testWait = RenameWait{Timeout: time.Second, Poll: time.Millisecond}

// spec returns a RadioSpec of node's wlan0 with the given role and hwsim
// MAC index.
func spec(node string, idx int, role schema.RadioRole) RadioSpec {
	return RadioSpec{Node: node, MAC: hwsimMAC(idx), Name: "wlan0",
		Radio: schema.Radio{Role: role, SSID: "net", FrequencyMHz: 2412}}
}

// hostRadios returns n discovered host radios phy0..phy<n-1> with hwsim MACs.
func hostRadios(n int) []dot11.Radio {
	radios := make([]dot11.Radio, n)
	for i := range radios {
		radios[i] = dot11.Radio{Phy: "phy" + strconv.Itoa(i), Index: uint32(i), Iface: "wlan" + strconv.Itoa(i), MAC: hwsimMAC(i)}
	}
	return radios
}

// apStationPlan is an access point and its station.
func apStationPlan() Plan {
	ap := spec("ap", 0, schema.RadioRoleAP)
	ap.IfaceMAC, ap.Address = "02:00:00:00:aa:01", "10.0.0.1/24"
	return Plan{
		Radios:       []RadioSpec{ap, spec("sta", 1, schema.RadioRoleStation)},
		Associations: []Association{{NodeA: "ap", RadioA: "wlan0", NodeB: "sta", RadioB: "wlan0"}},
	}
}

// apStationNetns is the namespace of each node of apStationPlan.
var apStationNetns = map[string]string{"ap": "/proc/1/ns/net", "sta": "/proc/2/ns/net"}

// fourRolePlan is an access point, its station, a monitor and a mesh point,
// placed in that order.
func fourRolePlan() Plan {
	plan := apStationPlan()
	plan.Radios = append(plan.Radios, spec("mon", 2, schema.RadioRoleMonitor), spec("mp", 3, schema.RadioRoleMesh))
	return plan
}

// fourRoleNetns is the namespace of each node of fourRolePlan.
var fourRoleNetns = map[string]string{"ap": "/proc/1/ns/net", "sta": "/proc/2/ns/net", "mon": "/proc/3/ns/net", "mp": "/proc/4/ns/net"}

// TestManagerInactivePlanIsNoOp checks an empty plan never reaches the driver.
func TestManagerInactivePlanIsNoOp(t *testing.T) {
	radio := &fakeRadio{loadErr: errFakeRadio, discoverErr: errFakeRadio, unloadErr: errFakeRadio}
	w := NewManager(radio, radio, Plan{}, testWait)

	if w.Active() {
		t.Fatal("Active() = true for an empty plan")
	}
	errs := []error{
		w.Prepare(t.Context()),
		w.Attach(t.Context(), nil, nil),
		w.Reapply(t.Context(), "ap", "/proc/3/ns/net"),
		w.Teardown(t.Context()),
	}
	if err := errors.Join(errs...); err != nil {
		t.Fatalf("operations on an empty plan = %v, want nil", err)
	}
	if radio.loaded != 0 || radio.discoverCalls != 0 || radio.unloaded || len(radio.stopped) != 0 {
		t.Fatalf("driver touched: %+v", radio)
	}
}

// TestManagerPrepare checks Prepare loads one hwsim radio per planned radio
// and reports a load failure.
func TestManagerPrepare(t *testing.T) {
	cases := []struct {
		name    string
		loadErr error
	}{
		{name: "loads one radio per planned radio"},
		{name: "load failure is reported", loadErr: errFakeRadio},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			radio := &fakeRadio{loadErr: tc.loadErr}
			w := NewManager(radio, radio, fourRolePlan(), testWait)
			if err := w.Prepare(t.Context()); !errors.Is(err, tc.loadErr) {
				t.Fatalf("Prepare = %v, want %v", err, tc.loadErr)
			}
			if !w.Active() || radio.loaded != 4 {
				t.Fatalf("Active = %v, loaded = %d; want true, 4", w.Active(), radio.loaded)
			}
		})
	}
}

// TestManagerAttachPlacesEveryRole checks each radio is moved to its node,
// addressed, and started according to its role.
func TestManagerAttachPlacesEveryRole(t *testing.T) {
	radio := &fakeRadio{discovered: hostRadios(4)}
	w := NewManager(radio, radio, fourRolePlan(), testWait)

	var reported []string
	if err := w.Attach(t.Context(), fourRoleNetns, func(msg string) { reported = append(reported, msg) }); err != nil {
		t.Fatalf("Attach: %v", err)
	}
	wantReported := []string{
		"radio ap:wlan0 started as ap", "radio sta:wlan0 started as station",
		"radio mon:wlan0 started as monitor", "radio mp:wlan0 started as mesh",
	}
	if !slices.Equal(reported, wantReported) {
		t.Errorf("reported %q, want %q", reported, wantReported)
	}
	for i, n := range []string{"ap", "sta", "mon", "mp"} {
		phy := hostRadios(4)[i]
		if radio.moved[phy.Phy] != fourRoleNetns[n] {
			t.Errorf("moved[%s] = %q, want %q", phy.Phy, radio.moved[phy.Phy], fourRoleNetns[n])
		}
		if got := radio.renamed[fourRoleNetns[n]+"/"+phy.Iface]; got != "wlan0" {
			t.Errorf("%s renamed to %q, want wlan0", n, got)
		}
	}
	ap := radio.assigned["/proc/1/ns/net/wlan0"]
	if ap.MAC != "02:00:00:00:aa:01" || ap.Address != "10.0.0.1/24" {
		t.Errorf("ap address spec = %+v, want the interface MAC and address", ap)
	}
	if _, ok := radio.assigned["/proc/2/ns/net/wlan0"]; !ok {
		t.Error("station not addressed: AssignAddress runs even without an authored address")
	}
	if cfg := radio.startedAPs["ap/wlan0"]; cfg.SSID != "net" || cfg.FrequencyMHz != 2412 {
		t.Errorf("access point config = %+v, want SSID net at 2412 MHz", cfg)
	}
	if cfg := radio.startedStas["sta/wlan0"]; cfg.SSID != "net" {
		t.Errorf("station config = %+v, want SSID net", cfg)
	}
	if freq := radio.monitors["/proc/3/ns/net/wlan0"]; freq != 2412 {
		t.Errorf("monitor frequency = %v, want 2412", freq)
	}
	if cfg := radio.joinedMesh["mp/wlan0"]; cfg.MeshID != "net" || cfg.FrequencyMHz != 2412 {
		t.Errorf("mesh config = %+v, want mesh ID net at 2412 MHz", cfg)
	}
	if len(radio.startedAPs) != 1 || len(radio.startedStas) != 1 || len(radio.joinedMesh) != 1 {
		t.Errorf("daemons aps=%v stas=%v mesh=%v, want one of each", radio.startedAPs, radio.startedStas, radio.joinedMesh)
	}
}

// TestManagerAttachRenamesTheMovedRadioByIdentity checks a radio the kernel
// renamed in its new namespace is renamed from that name, not its host one.
func TestManagerAttachRenamesTheMovedRadioByIdentity(t *testing.T) {
	radio := &fakeRadio{discovered: hostRadios(2), inNetns: map[string]string{"phy0": "wlan3"}}
	w := NewManager(radio, radio, apStationPlan(), testWait)
	if err := w.Attach(t.Context(), apStationNetns, nil); err != nil {
		t.Fatalf("Attach: %v", err)
	}
	if got := radio.renamed["/proc/1/ns/net/wlan3"]; got != "wlan0" {
		t.Fatalf("renamed = %v, want wlan3 renamed to wlan0", radio.renamed)
	}
	if _, wrong := radio.renamed["/proc/1/ns/net/wlan0"]; wrong {
		t.Fatalf("renamed = %v: renamed the interface carrying the host name", radio.renamed)
	}
}

// TestManagerAttachTypesAMeshRadioBeforeAddressingIt checks a mesh radio is
// made a mesh point before it is addressed, and joins the mesh after.
func TestManagerAttachTypesAMeshRadioBeforeAddressingIt(t *testing.T) {
	mp := spec("relay", 0, schema.RadioRoleMesh)
	mp.Address, mp.Gateway = "10.30.3.2/30", "10.30.3.1"
	radio := &fakeRadio{discovered: hostRadios(1)}
	w := NewManager(radio, radio, Plan{Radios: []RadioSpec{mp}}, testWait)

	if err := w.Attach(t.Context(), map[string]string{"relay": "/proc/1/ns/net"}, nil); err != nil {
		t.Fatalf("Attach: %v", err)
	}
	if want := []string{"mesh-point", "assign", "join-mesh"}; !slices.Equal(radio.calls, want) {
		t.Fatalf("calls = %v, want %v", radio.calls, want)
	}
	if got := radio.assigned["/proc/1/ns/net/wlan0"]; got.Address != mp.Address || got.Gateway != mp.Gateway {
		t.Fatalf("assigned = %+v, want the mesh address and gateway", got)
	}
}

// TestManagerAttachCarriesTheAccessPointSettings checks the authored access
// lists, hidden SSID and enterprise security reach hostapd's configuration.
func TestManagerAttachCarriesTheAccessPointSettings(t *testing.T) {
	ap := spec("ap", 0, schema.RadioRoleAP)
	ap.Radio.HiddenSSID = true
	ap.Radio.MACAllowlist = []string{"aa:bb:cc:dd:ee:01"}
	ap.Radio.Security = schema.RadioSecurity{
		Mode: schema.SecurityWPA2Enterprise,
		Enterprise: &schema.EnterpriseSecurity{
			RadiusServerAddr: "10.0.0.9:1812", RadiusSharedSecret: "example-secret",
			EAPMethod: schema.EAPMethodPEAPMSCHAPv2, Identity: "tech1", Password: "example-password",
		},
	}
	radio := &fakeRadio{discovered: hostRadios(1)}
	w := NewManager(radio, radio, Plan{Radios: []RadioSpec{ap}}, testWait)

	if err := w.Attach(t.Context(), map[string]string{"ap": "/proc/1/ns/net"}, nil); err != nil {
		t.Fatalf("Attach: %v", err)
	}
	cfg := radio.startedAPs["ap/wlan0"]
	if !cfg.HiddenSSID || !slices.Equal(cfg.MACAllowlist, []string{"aa:bb:cc:dd:ee:01"}) || len(cfg.MACDenylist) != 0 {
		t.Fatalf("access lists = %+v, want hidden SSID and the authored allowlist", cfg)
	}
	ent := cfg.Security.Enterprise
	if cfg.Security.Mode != dot11.SecurityWPA2Enterprise || ent == nil ||
		ent.RadiusServerAddr != "10.0.0.9:1812" || ent.RadiusSharedSecret != "example-secret" ||
		ent.EAPMethod != dot11.EAPMethodPEAPMSCHAPv2 || ent.Identity != "tech1" || ent.Password != "example-password" {
		t.Fatalf("security = %+v (enterprise %+v), want the authored RADIUS settings", cfg.Security, ent)
	}
}

// TestManagerAttachFailures checks each failing step is reported, that the
// daemons already started are stopped newest first, and that a radio failing
// a precondition is never moved.
func TestManagerAttachFailures(t *testing.T) {
	noAssociation := fourRolePlan()
	noAssociation.Associations = nil
	cases := []struct {
		name        string
		plan        Plan
		radio       fakeRadio
		netns       map[string]string
		wantErr     string
		wantStopped []string
		wantMoved   int
	}{
		{name: "discovery fails", radio: fakeRadio{discoverErr: errFakeRadio}, wantErr: "discover radios"},
		{name: "host radio missing", radio: fakeRadio{discovered: hostRadios(4)[1:]}, wantErr: "no host radio observed for node \"ap\""},
		{name: "namespace missing", netns: map[string]string{"sta": "/proc/2/ns/net"}, wantErr: "no namespace for node \"ap\""},
		{name: "station without access point", plan: noAssociation, wantErr: "no access point found for station \"sta\"", wantStopped: []string{"ap/wlan0"}, wantMoved: 1},
		{name: "move fails", radio: fakeRadio{moveErr: errFakeRadio}, wantErr: "move node \"ap\""},
		{name: "lookup fails", radio: fakeRadio{findErr: errFakeRadio}, wantErr: "find node \"ap\"", wantMoved: 1},
		{name: "rename fails", radio: fakeRadio{renameErr: errFakeRadio}, wantErr: "rename node \"ap\"", wantMoved: 1},
		{name: "addressing fails", radio: fakeRadio{assignErr: errFakeRadio}, wantErr: "assign node \"ap\"", wantMoved: 1},
		{name: "access point fails", radio: fakeRadio{startAPErr: errFakeRadio}, wantErr: "start ap node \"ap\"", wantMoved: 1},
		{name: "station fails", radio: fakeRadio{startStationErr: errFakeRadio}, wantErr: "start station node \"sta\"", wantStopped: []string{"ap/wlan0"}, wantMoved: 2},
		{name: "monitor fails", radio: fakeRadio{monitorErr: errFakeRadio}, wantErr: "start monitor node \"mon\"", wantStopped: []string{"sta/wlan0", "ap/wlan0"}, wantMoved: 3},
		{name: "mesh retype fails", radio: fakeRadio{meshPointErr: errFakeRadio}, wantErr: "set mesh point node \"mp\"", wantStopped: []string{"mon/wlan0", "sta/wlan0", "ap/wlan0"}, wantMoved: 4},
		{name: "mesh join fails", radio: fakeRadio{joinMeshErr: errFakeRadio}, wantErr: "start mesh node \"mp\"", wantStopped: []string{"mon/wlan0", "sta/wlan0", "ap/wlan0"}, wantMoved: 4},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			radio := &tc.radio
			if radio.discovered == nil {
				radio.discovered = hostRadios(4)
			}
			plan, netns := tc.plan, tc.netns
			if plan.Radios == nil {
				plan = fourRolePlan()
			}
			if netns == nil {
				netns = fourRoleNetns
			}
			w := NewManager(radio, radio, plan, testWait)

			err := w.Attach(t.Context(), netns, nil)
			if err == nil || !strings.HasPrefix(err.Error(), "attach wifi: ") || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("Attach = %v, want an attach wifi error containing %q", err, tc.wantErr)
			}
			if !slices.Equal(radio.stopped, tc.wantStopped) {
				t.Fatalf("stopped = %v, want %v", radio.stopped, tc.wantStopped)
			}
			if len(radio.moved) != tc.wantMoved {
				t.Fatalf("moved = %v, want %d radios moved", radio.moved, tc.wantMoved)
			}

			// The rollback emptied the ledger: Teardown stops nothing more
			radio.stopped = nil
			if err := w.Teardown(t.Context()); err != nil || len(radio.stopped) != 0 || !radio.unloaded {
				t.Fatalf("Teardown = %v, stopped = %v, unloaded = %v; want nil, none, true", err, radio.stopped, radio.unloaded)
			}
		})
	}
}

// TestManagerAttachReportsARollbackFailure checks a daemon the rollback
// could not stop is reported along with the failure that triggered it.
func TestManagerAttachReportsARollbackFailure(t *testing.T) {
	stopErr := errors.New("stop refused")
	radio := &fakeRadio{discovered: hostRadios(2), startStationErr: errFakeRadio, stopErr: stopErr}
	w := NewManager(radio, radio, apStationPlan(), testWait)

	err := w.Attach(t.Context(), apStationNetns, nil)
	if !errors.Is(err, errFakeRadio) || !errors.Is(err, stopErr) {
		t.Fatalf("Attach = %v, want both the station failure and the rollback failure", err)
	}
}

// TestManagerReapply checks Reapply stops and re-places only the rebuilt
// node's radios in its new namespace.
func TestManagerReapply(t *testing.T) {
	radio := &fakeRadio{discovered: hostRadios(2)}
	w := NewManager(radio, radio, apStationPlan(), testWait)
	if err := w.Attach(t.Context(), apStationNetns, nil); err != nil {
		t.Fatalf("Attach: %v", err)
	}
	radio.startedAPs = nil

	if err := w.Reapply(t.Context(), "ap", "/proc/9/ns/net"); err != nil {
		t.Fatalf("Reapply: %v", err)
	}
	if !slices.Equal(radio.stopped, []string{"ap/wlan0"}) {
		t.Fatalf("stopped = %v, want only ap/wlan0", radio.stopped)
	}
	if radio.moved["phy0"] != "/proc/9/ns/net" || radio.moved["phy1"] != "/proc/2/ns/net" {
		t.Fatalf("moved = %v, want phy0 in the new namespace and phy1 untouched", radio.moved)
	}
	if _, ok := radio.startedAPs["ap/wlan0"]; !ok {
		t.Fatalf("startedAPs = %v, want ap/wlan0 restarted", radio.startedAPs)
	}

	// The ledger still stops both daemons at teardown
	radio.stopped = nil
	if err := w.Teardown(t.Context()); err != nil || !slices.Equal(radio.stopped, []string{"sta/wlan0", "ap/wlan0"}) {
		t.Fatalf("Teardown = %v, stopped = %v; want sta then ap stopped", err, radio.stopped)
	}
}

// TestManagerReapplyFailures checks a failing Reapply reports the step and
// leaves the node with no daemon running.
func TestManagerReapplyFailures(t *testing.T) {
	cases := []struct {
		name        string
		radio       fakeRadio
		wantErr     string
		wantStopped []string
		wantMoved   bool
	}{
		{name: "stopping the old daemon fails", radio: fakeRadio{stopErr: errFakeRadio}, wantErr: "stop node \"ap\"", wantStopped: []string{"ap/wlan0"}},
		{name: "discovery fails", radio: fakeRadio{discoverErr: errFakeRadio}, wantErr: "discover radios", wantStopped: []string{"ap/wlan0"}},
		{name: "restart fails", radio: fakeRadio{startAPErr: errFakeRadio}, wantErr: "start ap node \"ap\"", wantStopped: []string{"ap/wlan0", "ap/wlan0"}, wantMoved: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			radio := &tc.radio
			radio.discovered = hostRadios(2)
			w := NewManager(radio, radio, apStationPlan(), testWait)

			err := w.Reapply(t.Context(), "ap", "/proc/9/ns/net")
			if err == nil || !strings.HasPrefix(err.Error(), "reapply wifi: ") || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("Reapply = %v, want a reapply wifi error containing %q", err, tc.wantErr)
			}
			if !slices.Equal(radio.stopped, tc.wantStopped) {
				t.Fatalf("stopped = %v, want %v", radio.stopped, tc.wantStopped)
			}
			if _, moved := radio.moved["phy0"]; moved != tc.wantMoved {
				t.Fatalf("moved = %v, want phy0 moved %v", radio.moved, tc.wantMoved)
			}
		})
	}
}

// TestManagerReapplyUnknownNodeIsNoOp checks a node without radios touches
// nothing.
func TestManagerReapplyUnknownNodeIsNoOp(t *testing.T) {
	radio := &fakeRadio{discovered: hostRadios(2)}
	w := NewManager(radio, radio, apStationPlan(), testWait)
	if err := w.Reapply(t.Context(), "no-such-node", "/proc/9/ns/net"); err != nil {
		t.Fatalf("Reapply: %v", err)
	}
	if len(radio.stopped) != 0 || radio.discoverCalls != 0 || len(radio.moved) != 0 {
		t.Fatalf("driver touched: stopped=%v discover=%d moved=%v", radio.stopped, radio.discoverCalls, radio.moved)
	}
}

// TestManagerTeardown checks Teardown stops every daemon newest first and
// unloads hwsim, attempting every step and returning the first error.
func TestManagerTeardown(t *testing.T) {
	cases := []struct {
		name      string
		stopErr   error
		unloadErr error
		wantErr   error
	}{
		{name: "stops every daemon and unloads"},
		{name: "stop failure is reported after every step", stopErr: errFakeRadio, wantErr: errFakeRadio},
		{name: "unload failure is reported", unloadErr: errFakeRadio, wantErr: errFakeRadio},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			radio := &fakeRadio{discovered: hostRadios(4)}
			w := NewManager(radio, radio, fourRolePlan(), testWait)
			if err := w.Attach(t.Context(), fourRoleNetns, nil); err != nil {
				t.Fatalf("Attach: %v", err)
			}
			radio.stopErr, radio.unloadErr = tc.stopErr, tc.unloadErr

			if err := w.Teardown(t.Context()); !errors.Is(err, tc.wantErr) {
				t.Fatalf("Teardown = %v, want %v", err, tc.wantErr)
			}
			want := []string{"mp/wlan0", "mon/wlan0", "sta/wlan0", "ap/wlan0"}
			if !slices.Equal(radio.stopped, want) || !radio.unloaded {
				t.Fatalf("stopped = %v, unloaded = %v; want %v and unloaded", radio.stopped, radio.unloaded, want)
			}
		})
	}
}

// TestManagerTwoRadiosOnOneNode checks a node's two radios start and stop as
// two daemons.
func TestManagerTwoRadiosOnOneNode(t *testing.T) {
	field := spec("repeater", 2, schema.RadioRoleAP)
	field.Name = "wlan1"
	plan := Plan{
		Radios:       []RadioSpec{spec("ap", 0, schema.RadioRoleAP), spec("repeater", 1, schema.RadioRoleStation), field},
		Associations: []Association{{NodeA: "ap", RadioA: "wlan0", NodeB: "repeater", RadioB: "wlan0"}},
	}
	radio := &fakeRadio{discovered: hostRadios(3)}
	w := NewManager(radio, radio, plan, testWait)

	if err := w.Attach(t.Context(), map[string]string{"ap": "/proc/1/ns/net", "repeater": "/proc/2/ns/net"}, nil); err != nil {
		t.Fatalf("Attach: %v", err)
	}
	_, sta := radio.startedStas["repeater/wlan0"]
	_, ap := radio.startedAPs["repeater/wlan1"]
	if !sta || !ap {
		t.Fatalf("stas = %v, aps = %v; want repeater/wlan0 station and repeater/wlan1 access point", radio.startedStas, radio.startedAPs)
	}
	if err := w.Teardown(t.Context()); err != nil {
		t.Fatalf("Teardown: %v", err)
	}
	if want := []string{"repeater/wlan1", "repeater/wlan0", "ap/wlan0"}; !slices.Equal(radio.stopped, want) {
		t.Fatalf("stopped = %v, want %v", radio.stopped, want)
	}
}
