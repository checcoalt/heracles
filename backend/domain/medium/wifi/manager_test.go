package wifi

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"

	"heracles/backend/adapters/dot11"
	"heracles/backend/adapters/netlink"
	"heracles/backend/domain/medium"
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
	loaded      int
	unloaded    bool
	looked      [][]string // the MACs of each FindRadios
	discovered  []dot11.Radio
	moved       map[string]string              // phy -> netns path
	named       map[string]string              // phy -> interface name
	assigned    map[string]netlink.AddressSpec // netns path/iface -> spec
	startedAPs  map[string]dot11.HostapdConfig // daemonKey -> cfg
	startedStas map[string]dot11.StationConfig // daemonKey -> cfg
	monitors    map[string]float64             // netns path/iface -> MHz
	joinedMesh  map[string]dot11.MeshConfig    // daemonKey -> cfg
	calls       []string                       // mesh-point, assign, join-mesh, in order
	stopped     []string                       // daemonKey, in order

	loadErr, unloadErr, findErr, placeErr, assignErr                            error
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

// FindRadios returns the configured host radios, or fails for one that is not there.
func (f *fakeRadio) FindRadios(_ context.Context, macs []string) (map[string]dot11.Radio, error) {
	f.looked = append(f.looked, macs)
	if f.findErr != nil {
		return nil, f.findErr
	}
	found := map[string]dot11.Radio{}
	for _, r := range f.discovered {
		found[r.MAC] = r
	}
	for _, mac := range macs {
		if _, ok := found[mac]; !ok {
			return found, errors.New("find radio " + mac)
		}
	}
	return found, nil
}

// PlaceRadio records the phy's namespace and its interface's name.
func (f *fakeRadio) PlaceRadio(_ context.Context, radio dot11.Radio, netnsPath, iface string) error {
	if f.placeErr != nil {
		return f.placeErr
	}
	f.moved = setKey(f.moved, radio.Phy, netnsPath)
	f.named = setKey(f.named, radio.Phy, iface)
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
func (f *fakeRadio) StartAP(_ context.Context, node, _, iface string, cfg dot11.HostapdConfig) (dot11.Stop, error) {
	if f.startAPErr != nil {
		return nil, f.startAPErr
	}
	f.startedAPs = setKey(f.startedAPs, daemonKey(node, iface), cfg)
	return f.stop(node, iface), nil
}

// StartStation records the station's configuration.
func (f *fakeRadio) StartStation(_ context.Context, node, _, iface string, cfg dot11.StationConfig) (dot11.Stop, error) {
	if f.startStationErr != nil {
		return nil, f.startStationErr
	}
	f.startedStas = setKey(f.startedStas, daemonKey(node, iface), cfg)
	return f.stop(node, iface), nil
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
func (f *fakeRadio) JoinMesh(_ context.Context, node, _, iface string, cfg dot11.MeshConfig) (dot11.Stop, error) {
	if f.joinMeshErr != nil {
		return nil, f.joinMeshErr
	}
	f.calls = append(f.calls, "join-mesh")
	f.joinedMesh = setKey(f.joinedMesh, daemonKey(node, iface), cfg)
	return f.stop(node, iface), nil
}

// stop returns a daemon stop that records (node, radio).
func (f *fakeRadio) stop(node, radio string) dot11.Stop {
	return func(context.Context) error {
		f.stopped = append(f.stopped, daemonKey(node, radio))
		return f.stopErr
	}
}

// discard is a report nobody reads.
func discard(string) {}

// setKey sets m[k] = v, allocating m when nil, and returns m.
func setKey[V any](m map[string]V, k string, v V) map[string]V {
	if m == nil {
		m = make(map[string]V)
	}
	m[k] = v
	return m
}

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
		Radios: []RadioSpec{ap, spec("sta", 1, schema.RadioRoleStation)},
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
	radio := &fakeRadio{loadErr: errFakeRadio, findErr: errFakeRadio, unloadErr: errFakeRadio}
	w := NewManager(radio, radio, Plan{})

	if w.Active() {
		t.Fatal("Active() = true for an empty plan")
	}
	errs := []error{
		w.Prepare(t.Context()),
		faultErr(w.Attach(t.Context(), nil, discard)),
		faultErr(nil, w.DetachNode(t.Context(), "ap", nil)),
		w.Teardown(t.Context()),
	}
	if err := errors.Join(errs...); err != nil {
		t.Fatalf("operations on an empty plan = %v, want nil", err)
	}
	if radio.loaded != 0 || len(radio.looked) != 0 || radio.unloaded || len(radio.stopped) != 0 {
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
			w := NewManager(radio, radio, fourRolePlan())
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
	w := NewManager(radio, radio, fourRolePlan())

	var reported []string
	if err := faultErr(w.Attach(t.Context(), fourRoleNetns, func(msg string) { reported = append(reported, msg) })); err != nil {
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
		if got := radio.named[phy.Phy]; got != "wlan0" {
			t.Errorf("%s named %q, want wlan0", n, got)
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

// TestManagerAttachTypesAMeshRadioBeforeAddressingIt checks a mesh radio is
// made a mesh point before it is addressed, and joins the mesh after.
func TestManagerAttachTypesAMeshRadioBeforeAddressingIt(t *testing.T) {
	mp := spec("relay", 0, schema.RadioRoleMesh)
	mp.Address, mp.Gateway = "10.30.3.2/30", "10.30.3.1"
	radio := &fakeRadio{discovered: hostRadios(1)}
	w := NewManager(radio, radio, Plan{Radios: []RadioSpec{mp}})

	if err := faultErr(w.Attach(t.Context(), map[string]string{"relay": "/proc/1/ns/net"}, discard)); err != nil {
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
	w := NewManager(radio, radio, Plan{Radios: []RadioSpec{ap}})

	if err := faultErr(w.Attach(t.Context(), map[string]string{"ap": "/proc/1/ns/net"}, discard)); err != nil {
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

// TestManagerAttachFailures checks each failing step is reported, that the other radios
// work all the same, that Teardown stops their daemons newest first, and that a radio
// failing a precondition is never moved.
func TestManagerAttachFailures(t *testing.T) {
	cases := []struct {
		name        string
		radio       fakeRadio
		wantErr     string
		wantStopped []string
		wantMoved   int
	}{
		{name: "discovery fails", radio: fakeRadio{findErr: errFakeRadio}, wantErr: errFakeRadio.Error()},
		{name: "host radio missing", radio: fakeRadio{discovered: hostRadios(4)[1:]}, wantErr: "find radio " + hwsimMAC(0), wantStopped: []string{"mp/wlan0", "sta/wlan0"}, wantMoved: 3},
		{name: "placement fails", radio: fakeRadio{placeErr: errFakeRadio}, wantErr: "place"},
		{name: "addressing fails", radio: fakeRadio{assignErr: errFakeRadio}, wantErr: "assign address", wantMoved: 4},
		{name: "access point fails", radio: fakeRadio{startAPErr: errFakeRadio}, wantErr: "start ap", wantStopped: []string{"mp/wlan0", "sta/wlan0"}, wantMoved: 4},
		{name: "station fails", radio: fakeRadio{startStationErr: errFakeRadio}, wantErr: "start station", wantStopped: []string{"mp/wlan0", "ap/wlan0"}, wantMoved: 4},
		{name: "monitor fails", radio: fakeRadio{monitorErr: errFakeRadio}, wantErr: "start monitor", wantStopped: []string{"mp/wlan0", "sta/wlan0", "ap/wlan0"}, wantMoved: 4},
		{name: "mesh retype fails", radio: fakeRadio{meshPointErr: errFakeRadio}, wantErr: "set mesh point", wantStopped: []string{"sta/wlan0", "ap/wlan0"}, wantMoved: 4},
		{name: "mesh join fails", radio: fakeRadio{joinMeshErr: errFakeRadio}, wantErr: "start mesh", wantStopped: []string{"sta/wlan0", "ap/wlan0"}, wantMoved: 4},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			radio := &tc.radio
			if radio.discovered == nil {
				radio.discovered = hostRadios(4)
			}
			w := NewManager(radio, radio, fourRolePlan())
			if err := w.Prepare(t.Context()); err != nil {
				t.Fatalf("Prepare: %v", err)
			}

			err := faultErr(w.Attach(t.Context(), fourRoleNetns, discard))
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("Attach = %v, want an error containing %q", err, tc.wantErr)
			}
			if len(radio.moved) != tc.wantMoved {
				t.Fatalf("moved = %v, want %d radios moved", radio.moved, tc.wantMoved)
			}

			if err := w.Teardown(t.Context()); err != nil || !slices.Equal(radio.stopped, tc.wantStopped) || !radio.unloaded {
				t.Fatalf("Teardown = %v, stopped = %v, unloaded = %v; want nil, %v, true", err, radio.stopped, radio.unloaded, tc.wantStopped)
			}
		})
	}
}

// TestManagerAttachWithoutAnAccessPoint checks a station whose access point is
// missing starts all the same, as real hardware does, and that the radios of a
// node that does not run are left where they are.
func TestManagerAttachWithoutAnAccessPoint(t *testing.T) {
	radio := &fakeRadio{discovered: hostRadios(2)}
	w := NewManager(radio, radio, apStationPlan())
	if err := faultErr(w.Attach(t.Context(), map[string]string{"sta": "/proc/2/ns/net"}, discard)); err != nil {
		t.Fatalf("Attach = %v, want the station started alone", err)
	}
	if _, ok := radio.startedStas["sta/wlan0"]; !ok || len(radio.startedAPs) != 0 || len(radio.moved) != 1 {
		t.Fatalf("stations = %v, access points = %v, moved = %v; want the station alone", radio.startedStas, radio.startedAPs, radio.moved)
	}
}

// TestManagerTeardownLeavesRadiosItDidNotLoad checks a Teardown after a failed
// load, or none, does not unload the hwsim radios another program may use.
func TestManagerTeardownLeavesRadiosItDidNotLoad(t *testing.T) {
	radio := &fakeRadio{loadErr: errFakeRadio}
	w := NewManager(radio, radio, apStationPlan())
	if err := w.Prepare(t.Context()); err == nil {
		t.Fatal("Prepare succeeded although the load failed")
	}
	if err := w.Teardown(t.Context()); err != nil || radio.unloaded {
		t.Fatalf("Teardown = %v, unloaded = %v; want nothing unloaded", err, radio.unloaded)
	}
}

// TestManagerDetachAndAttachAgain checks a node that ends takes its daemons down, those
// of the others left alone, and that an Attach places its radios in its new
// namespace, looking for them alone; one more has nothing to do.
func TestManagerDetachAndAttachAgain(t *testing.T) {
	radio := &fakeRadio{discovered: hostRadios(4)}
	w := NewManager(radio, radio, fourRolePlan())
	if err := faultErr(w.Attach(t.Context(), fourRoleNetns, discard)); err != nil {
		t.Fatalf("Attach: %v", err)
	}
	for _, node := range []string{"ap", "mon", "no-such-node"} {
		if err := faultErr(nil, w.DetachNode(t.Context(), node, nil)); err != nil {
			t.Fatalf("DetachNode(%s): %v", node, err)
		}
	}
	if !slices.Equal(radio.stopped, []string{"ap/wlan0"}) {
		t.Fatalf("stopped = %v, want only ap/wlan0", radio.stopped)
	}

	radio.startedAPs, radio.startedStas, radio.looked = nil, nil, nil
	back := maps.Clone(fourRoleNetns)
	back["ap"], back["mon"] = "/proc/8/ns/net", "/proc/9/ns/net"
	for range 2 {
		if err := faultErr(w.Attach(t.Context(), back, discard)); err != nil {
			t.Fatalf("second Attach: %v", err)
		}
	}
	if len(radio.looked) != 1 || !slices.Equal(radio.looked[0], []string{hwsimMAC(0), hwsimMAC(2)}) {
		t.Fatalf("radios looked for = %v, want those of ap and mon, once", radio.looked)
	}
	if radio.moved["phy0"] != "/proc/8/ns/net" || radio.moved["phy2"] != "/proc/9/ns/net" || radio.moved["phy1"] != "/proc/2/ns/net" {
		t.Fatalf("moved = %v, want phy0 and phy2 in the new namespaces and phy1 untouched", radio.moved)
	}
	if _, ok := radio.startedAPs["ap/wlan0"]; !ok || len(radio.startedStas) != 0 {
		t.Fatalf("access points %v, stations %v; want ap/wlan0 alone started again", radio.startedAPs, radio.startedStas)
	}

	// The ledger still stops every daemon at teardown
	radio.stopped = nil
	if err := w.Teardown(t.Context()); err != nil || !slices.Equal(radio.stopped, []string{"ap/wlan0", "mp/wlan0", "sta/wlan0"}) {
		t.Fatalf("Teardown = %v, stopped = %v; want every daemon stopped, the restarted one first", err, radio.stopped)
	}
}

// TestManagerAttachTriesEveryRadio checks a radio that is missing and one whose daemon
// does not start are the faults of their nodes, while the others work, and that they are
// tried again only once their node is detached.
func TestManagerAttachTriesEveryRadio(t *testing.T) {
	radio := &fakeRadio{discovered: hostRadios(4)[1:], startStationErr: errFakeRadio}
	w := NewManager(radio, radio, fourRolePlan())
	_, faults := w.Attach(t.Context(), fourRoleNetns, discard)
	if len(faults) != 2 || !slices.Equal(faults[0].Nodes, []string{"ap"}) || !slices.Equal(faults[1].Nodes, []string{"sta"}) {
		t.Fatalf("faults = %+v, want one of ap and one of sta", faults)
	}
	if len(radio.monitors) != 1 || len(radio.joinedMesh) != 1 {
		t.Fatalf("monitors %v, mesh points %v; want both working", radio.monitors, radio.joinedMesh)
	}
	if _, again := w.Attach(t.Context(), fourRoleNetns, discard); len(again) != 0 || len(radio.looked) != 1 {
		t.Fatalf("second Attach: faults %+v, looks %d; want nothing tried again", again, len(radio.looked))
	}
	radio.discovered, radio.startStationErr = hostRadios(4), nil
	if err := errors.Join(faultErr(nil, w.DetachNode(t.Context(), "ap", nil)), faultErr(w.Attach(t.Context(), fourRoleNetns, discard))); err != nil {
		t.Fatalf("ap back: %v", err)
	}
	if _, ok := radio.startedAPs["ap/wlan0"]; !ok {
		t.Fatal("ap's access point did not start once its node came back")
	}
}

// TestManagerDetachFailureIsRetried checks a daemon that would not stop is stopped by
// the next DetachNode.
func TestManagerDetachFailureIsRetried(t *testing.T) {
	radio := &fakeRadio{discovered: hostRadios(2)}
	w := NewManager(radio, radio, apStationPlan())
	if err := faultErr(w.Attach(t.Context(), apStationNetns, discard)); err != nil {
		t.Fatalf("Attach: %v", err)
	}
	radio.stopErr = errFakeRadio
	if err := faultErr(nil, w.DetachNode(t.Context(), "ap", nil)); !errors.Is(err, errFakeRadio) {
		t.Fatalf("DetachNode = %v, want the stop error", err)
	}
	radio.stopErr = nil
	if err := faultErr(nil, w.DetachNode(t.Context(), "ap", nil)); err != nil || len(radio.stopped) != 2 {
		t.Fatalf("second DetachNode = %v, stopped %v; want the daemon stopped again", err, radio.stopped)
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
			w := NewManager(radio, radio, fourRolePlan())
			if err := errors.Join(w.Prepare(t.Context()), faultErr(w.Attach(t.Context(), fourRoleNetns, discard))); err != nil {
				t.Fatalf("Attach: %v", err)
			}
			radio.stopErr, radio.unloadErr = tc.stopErr, tc.unloadErr

			if err := w.Teardown(t.Context()); !errors.Is(err, tc.wantErr) {
				t.Fatalf("Teardown = %v, want %v", err, tc.wantErr)
			}
			want := []string{"mp/wlan0", "sta/wlan0", "ap/wlan0"} // a monitor runs no daemon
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
		Radios: []RadioSpec{spec("ap", 0, schema.RadioRoleAP), spec("repeater", 1, schema.RadioRoleStation), field},
	}
	radio := &fakeRadio{discovered: hostRadios(3)}
	w := NewManager(radio, radio, plan)

	if err := faultErr(w.Attach(t.Context(), map[string]string{"ap": "/proc/1/ns/net", "repeater": "/proc/2/ns/net"}, discard)); err != nil {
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

// faultErr returns the errors of faults, joined, as the caller of a medium reads them.
func faultErr(_ []schema.Link, faults []medium.Fault) error {
	var errs []error
	for _, f := range faults {
		errs = append(errs, f.Err)
	}
	return errors.Join(errs...)
}
