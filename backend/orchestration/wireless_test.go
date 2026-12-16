package orchestration

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"heracles/backend/adapters/dot11"
	"heracles/backend/adapters/netlink"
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

func (f *fakeRadio) MovePhyToNetns(_ context.Context, phy, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.moved = append(f.moved, phy)
	return nil
}

// RadioIface answers the radio's host name: no name collides in these tests.
func (f *fakeRadio) RadioIface(_ context.Context, _ string, radio dot11.Radio, _, _ time.Duration) (string, error) {
	return radio.Iface, nil
}

// RenameIn accepts every rename.
func (f *fakeRadio) RenameIn(context.Context, netlink.IfaceRef, string, time.Duration, time.Duration) error {
	return nil
}

// AssignAddress accepts every address.
func (f *fakeRadio) AssignAddress(context.Context, netlink.AddressSpec) error {
	return nil
}

func (f *fakeRadio) StartAP(_ context.Context, node, _, _ string, _ dot11.HostapdConfig) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.startedAPs = append(f.startedAPs, node)
	return nil
}

func (f *fakeRadio) StartStation(_ context.Context, node, _, _ string, _ dot11.StationConfig) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.startedSta = append(f.startedSta, node)
	return nil
}

func (f *fakeRadio) StopDaemon(_ context.Context, node, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stopped = append(f.stopped, node)
	return nil
}

func (f *fakeRadio) SetMonitor(context.Context, string, string, float64) error {
	return nil
}

func (f *fakeRadio) SetMeshPoint(context.Context, string, string) error {
	return nil
}

func (f *fakeRadio) JoinMesh(context.Context, string, string, string, dot11.MeshConfig) error {
	return nil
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

	if _, err := o.Deploy(context.Background(), "demo2", revisionFor(o, "demo2"), true); !errors.Is(err, ErrWifiBusy) {
		t.Fatalf("Deploy(demo2) = %v, want ErrWifiBusy", err)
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
