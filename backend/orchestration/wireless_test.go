package orchestration

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"heracles/backend/adapters/dot11"
	"heracles/backend/adapters/netlink"
	"heracles/backend/schema"
)

// wireDeployer wraps recordingDeployer with a Netns format wifi.Manager's
// internal pid resolution can parse ("/proc/<pid>/ns/net"): recordingDeployer's
// own format is a plain opaque string, since no test needed a real pid before
// the wifi path.
type wireDeployer struct {
	*recordingDeployer
}

func (d *wireDeployer) Netns(context.Context, string) (string, error) {
	return "/proc/4242/ns/net", nil
}

// fakeRadio records every call so Prepare/Attach/Teardown's sequencing is
// observable at the orchestrator level, without a real host.
type fakeRadio struct {
	mu         sync.Mutex
	loaded     int
	unloaded   bool
	moved      []string
	startedAPs []string
	startedSta []string
	stopped    []string
}

func (f *fakeRadio) Load(_ context.Context, n int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.loaded = n
	return nil
}

func (f *fakeRadio) Unload(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.unloaded = true
	return nil
}

func (f *fakeRadio) DiscoverRadios(context.Context) ([]dot11.Radio, error) {
	return []dot11.Radio{
		{Phy: "phy0", MAC: "02:00:00:00:00:00"},
		{Phy: "phy1", MAC: "02:00:00:00:01:00"},
	}, nil
}

func (f *fakeRadio) PlaceRadio(_ context.Context, radio dot11.Radio, _, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.moved = append(f.moved, radio.Phy)
	return nil
}

// AssignAddress accepts every address.
func (f *fakeRadio) AssignAddress(context.Context, netlink.AddressSpec) error {
	return nil
}

// stop returns a daemon stop that records node.
func (f *fakeRadio) stop(node string) dot11.Stop {
	return func(context.Context) error {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.stopped = append(f.stopped, node)
		return nil
	}
}

func (f *fakeRadio) StartAP(_ context.Context, node, _, _ string, _ dot11.HostapdConfig) (dot11.Stop, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.startedAPs = append(f.startedAPs, node)
	return f.stop(node), nil
}

func (f *fakeRadio) StartStation(_ context.Context, node, _, _ string, _ dot11.StationConfig) (dot11.Stop, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.startedSta = append(f.startedSta, node)
	return f.stop(node), nil
}

func (f *fakeRadio) SetMonitor(context.Context, string, string, float64) error {
	return nil
}

func (f *fakeRadio) SetMeshPoint(context.Context, string, string) error {
	return nil
}

func (f *fakeRadio) JoinMesh(context.Context, string, string, string, dot11.MeshConfig) (dot11.Stop, error) {
	return nil, nil
}

func (f *fakeRadio) snapshot() (loaded int, unloaded bool, moved, ap, sta, stopped []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.loaded, f.unloaded,
		append([]string(nil), f.moved...), append([]string(nil), f.startedAPs...),
		append([]string(nil), f.startedSta...), append([]string(nil), f.stopped...)
}

const wirelessScenarioYAML = `
id: demo
signals:
    - id: s
nodes:
    - name: ap
      image: img
      interfaces:
        - name: wlan0
          radio: {role: ap, ssid: heracles-test, frequency_mhz: 2412}
    - name: sta
      image: img
      interfaces:
        - name: wlan0
          radio: {role: station, ssid: heracles-test, frequency_mhz: 2412}
links:
    - endpoints:
        - node: ap
          iface: wlan0
        - node: sta
          iface: wlan0
`

func newWirelessTestOrch(t *testing.T, root string, dep *wireDeployer, radio *fakeRadio) *Orchestrator {
	t.Helper()
	cfg := testOrchConfig(root)
	return New(cfg, filepath.Join(root, "config.toml"), Adapters{Deployer: dep, Linker: &recordingLinker{}, Radio: radio, RadioLinks: radio}, testCoordinator(t, cfg), slog.New(slog.DiscardHandler))
}

// TestDeployWirelessAppliesAndTearsDown checks a scenario with a radio link
// provisions hwsim, places both radios, and reverses all of it on Destroy.
func TestDeployWirelessAppliesAndTearsDown(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", wirelessScenarioYAML)

	radio := &fakeRadio{}
	o := newWirelessTestOrch(t, root, &wireDeployer{&recordingDeployer{}}, radio)

	if _, err := o.Deploy(context.Background(), "demo", revisionFor(o, "demo"), true); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}

	deadline := time.After(2 * time.Second)
	for {
		loaded, _, moved, ap, sta, _ := radio.snapshot()
		if loaded == 2 && len(moved) == 2 && len(ap) == 1 && len(sta) == 1 {
			break
		}
		select {
		case <-deadline:
			t.Fatalf("wireless was never fully applied: loaded=%d moved=%v ap=%v sta=%v", loaded, moved, ap, sta)
		case <-time.After(time.Millisecond):
		}
	}

	if err := destroy(context.Background(), o); err != nil {
		t.Fatalf("Destroy() = %v", err)
	}
	_, unloaded, _, _, _, stopped := radio.snapshot()
	if !unloaded || len(stopped) != 2 {
		t.Fatalf("teardown incomplete: unloaded=%v stopped=%v", unloaded, stopped)
	}
}

// TestDeployWirelessBusyRejectsSecondScenario checks mac80211_hwsim's
// host-global exclusivity: a second wireless scenario cannot deploy while the
// first is still running.
func TestDeployWirelessBusyRejectsSecondScenario(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", wirelessScenarioYAML)
	writeScenario(t, root, "demo2", `
id: demo2
nodes:
    - name: ap
      image: img
      interfaces:
        - name: wlan0
          radio: {role: ap, ssid: heracles-test, frequency_mhz: 2412}
    - name: sta
      image: img
      interfaces:
        - name: wlan0
          radio: {role: station, ssid: heracles-test, frequency_mhz: 2412}
links:
    - endpoints:
        - node: ap
          iface: wlan0
        - node: sta
          iface: wlan0
`)

	o := newWirelessTestOrch(t, root, &wireDeployer{&recordingDeployer{}}, &fakeRadio{})

	if _, err := o.Deploy(context.Background(), "demo", revisionFor(o, "demo"), true); err != nil {
		t.Fatalf("Deploy(demo) = %v", err)
	}
	defer func() { _ = destroy(context.Background(), o) }()

	if _, err := o.Deploy(context.Background(), "demo2", revisionFor(o, "demo2"), true); !errors.Is(err, ErrNotDeployable) || !strings.Contains(err.Error(), `scenario "demo" already holds the simulated wifi radios`) {
		t.Fatalf("Deploy(demo2) = %v, want ErrNotDeployable naming what demo holds", err)
	}
}

// TestDeployWirelessReleasesAfterDestroy checks the host-global claim is
// released once the first wireless scenario stops, so a second one can start.
func TestDeployWirelessReleasesAfterDestroy(t *testing.T) {
	root := t.TempDir()
	writeScenario(t, root, "demo", wirelessScenarioYAML)

	o := newWirelessTestOrch(t, root, &wireDeployer{&recordingDeployer{}}, &fakeRadio{})

	if _, err := o.Deploy(context.Background(), "demo", revisionFor(o, "demo"), true); err != nil {
		t.Fatalf("Deploy() = %v", err)
	}
	if err := destroy(context.Background(), o); err != nil {
		t.Fatalf("Destroy() = %v", err)
	}
	if _, err := o.Deploy(context.Background(), "demo", revisionFor(o, "demo"), true); err != nil {
		t.Fatalf("re-Deploy() after release = %v", err)
	}
	if err := destroy(context.Background(), o); err != nil {
		t.Fatalf("second Destroy() = %v", err)
	}
}

// TestClaimMediaRefusesAHeldPort checks a passthrough port another scenario
// holds is refused before anything deploys, until that scenario releases it.
func TestClaimMediaRefusesAHeldPort(t *testing.T) {
	o := newWirelessTestOrch(t, t.TempDir(), &wireDeployer{&recordingDeployer{}}, &fakeRadio{})
	o.cfg.Hardware.Ports = map[string]string{"lab": "enp3s0"}
	sc := &schema.Scenario{Topology: schema.Topology{
		Nodes: []schema.Node{{
			Name: "plc", Hardware: &schema.HardwareSpec{Kind: schema.HardwareKindEthernet, Port: "lab", Mode: schema.HardwareModePassthrough},
		}},
	}}
	if _, _, err := o.claimMedia("a", sc); err != nil {
		t.Fatalf("claimMedia(a) = %v", err)
	}
	if _, _, err := o.claimMedia("b", sc); !errors.Is(err, ErrNotDeployable) || !strings.Contains(err.Error(), `scenario "a" already holds port enp3s0`) {
		t.Fatalf("claimMedia(b) = %v, want ErrNotDeployable naming what a holds", err)
	}
	o.releaseClaims("a")
	if _, _, err := o.claimMedia("b", sc); err != nil {
		t.Fatalf("claimMedia(b) after a's release = %v", err)
	}
}
