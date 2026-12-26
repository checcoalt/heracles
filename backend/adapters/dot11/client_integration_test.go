//go:build integration

package dot11

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"heracles/backend/schema"

	nl "github.com/vishvananda/netlink"
	"github.com/vishvananda/netns"
)

// selfNetns is the test process's own namespace, where the daemons run.
const selfNetns = "/proc/self/ns/net"

// hwsimClient skips unless the host can run the T4 tests (root, iw, hostapd,
// wpa_supplicant, mac80211_hwsim), loads n radios, and returns a Client over
// a temp work dir, its work dir and the radios. The module is unloaded at
// cleanup, after every daemon the test deferred a stop for.
func hwsimClient(t *testing.T, n int) (*Client, string, []Radio) {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("hwsim integration test needs root")
	}
	for _, bin := range []string{"iw", "hostapd", "wpa_supplicant"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skipf("%s not on PATH: %v", bin, err)
		}
	}
	workDir := t.TempDir()
	c := NewClient(Options{
		WorkDir: workDir, HwsimModule: "mac80211_hwsim", StopTimeout: 2 * time.Second,
		StartGrace: 500 * time.Millisecond, LogTailBytes: 2048,
		MoveTimeout: time.Second, MovePoll: 10 * time.Millisecond,
	})
	if err := c.Load(t.Context(), n); err != nil {
		t.Skipf("load mac80211_hwsim (is the module available?): %v", err)
	}
	t.Cleanup(func() { _ = c.Unload(context.Background()) })
	radios, err := c.DiscoverRadios(t.Context())
	if err != nil || len(radios) < n {
		t.Fatalf("DiscoverRadios() = %+v, %v; want %d radios", radios, err, n)
	}
	return c, workDir, radios
}

// stopAtEnd stops a daemon when the test ends, even on failure.
func stopAtEnd(t *testing.T, stop Stop) {
	t.Helper()
	t.Cleanup(func() { _ = stop(context.Background()) })
}

// waitUp fails the test unless iface comes up within 5 s.
func waitUp(t *testing.T, iface string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if link, err := net.InterfaceByName(iface); err == nil && link.Flags&net.FlagUp != 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s did not come up within 5s", iface)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// iwOutput runs a read-only iw query and returns its output.
func iwOutput(args ...string) (string, error) {
	//nolint:noctx,gosec // fixed binary, short-lived diagnostic command
	out, err := exec.Command("iw", args...).CombinedOutput()
	return string(out), err
}

// TestStartAPStopIntegration starts hostapd, stops it with its work dir, and
// treats a second stop as a no-op.
func TestStartAPStopIntegration(t *testing.T) {
	c, workDir, radios := hwsimClient(t, 1)
	iface := radios[0].Iface
	cfg := schema.Radio{SSID: "heracles-it", FrequencyMHz: 2412, Security: schema.RadioSecurity{Mode: schema.SecurityOpen}}

	const node = "it-node"
	stop, err := c.StartAP(t.Context(), node, selfNetns, iface, cfg)
	if err != nil {
		t.Fatalf("StartAP() = %v", err)
	}
	stopAtEnd(t, stop)
	waitUp(t, iface)

	if err := stop(t.Context()); err != nil {
		t.Fatalf("stop = %v", err)
	}
	if left, err := os.ReadDir(workDir); err != nil || len(left) != 0 {
		t.Fatalf("work dir after the stop = %v, %v; want it empty", left, err)
	}
	if err := stop(t.Context()); err != nil {
		t.Fatalf("second stop = %v, want nil", err)
	}
}

// TestStartAPMACAllowlistIntegration checks hostapd accepts the ACL file
// StartAP writes and the config that points at it.
func TestStartAPMACAllowlistIntegration(t *testing.T) {
	c, workDir, radios := hwsimClient(t, 1)
	iface := radios[0].Iface
	cfg := schema.Radio{
		SSID: "heracles-acl-it", FrequencyMHz: 2412, Security: schema.RadioSecurity{Mode: schema.SecurityOpen},
		MACAllowlist: []string{"aa:bb:cc:dd:ee:01"},
	}

	const node = "it-acl-node"
	stop, err := c.StartAP(t.Context(), node, selfNetns, iface, cfg)
	if err != nil {
		t.Fatalf("StartAP() = %v", err)
	}
	stopAtEnd(t, stop)
	waitUp(t, iface)

	dirs, err := filepath.Glob(filepath.Join(workDir, workDirPrefix+"*"))
	if err != nil || len(dirs) != 1 {
		t.Fatalf("work dirs = %v, %v; want one", dirs, err)
	}
	acceptPath := filepath.Join(dirs[0], "hostapd.accept")
	if content, err := os.ReadFile(acceptPath); err != nil || string(content) != "aa:bb:cc:dd:ee:01\n" {
		t.Fatalf("accept_mac_file = %q, %v", content, err)
	}
	conf, err := os.ReadFile(filepath.Join(dirs[0], "hostapd.conf"))
	if err != nil {
		t.Fatalf("read hostapd.conf: %v", err)
	}
	for _, want := range []string{"macaddr_acl=1", "accept_mac_file=" + acceptPath} {
		if !strings.Contains(string(conf), want) {
			t.Fatalf("hostapd.conf missing %q:\n%s", want, conf)
		}
	}
}

// TestSetMonitorIntegration puts a down radio into monitor mode and checks
// it comes up in that mode on the requested channel.
func TestSetMonitorIntegration(t *testing.T) {
	c, _, radios := hwsimClient(t, 1)
	iface := radios[0].Iface

	// A radio reaches SetMonitor down, as the move and rename leave it
	link, err := nl.LinkByName(iface)
	if err != nil {
		t.Fatalf("find %s: %v", iface, err)
	}
	if err := nl.LinkSetDown(link); err != nil {
		t.Fatalf("bring %s down: %v", iface, err)
	}

	if err := c.SetMonitor(t.Context(), selfNetns, iface, 2412); err != nil {
		t.Fatalf("SetMonitor() = %v", err)
	}
	waitUp(t, iface)
	out, err := iwOutput("dev", iface, "info")
	if err != nil || !strings.Contains(out, "type monitor") || !strings.Contains(out, "2412 MHz") {
		t.Fatalf("iw dev %s info = %v:\n%s\nwant monitor on 2412 MHz", iface, err, out)
	}
}

// TestSetMeshPointIntegration checks a radio becomes a mesh point and stays
// down.
func TestSetMeshPointIntegration(t *testing.T) {
	c, _, radios := hwsimClient(t, 1)
	iface := radios[0].Iface

	if err := c.SetMeshPoint(t.Context(), selfNetns, iface); err != nil {
		t.Fatalf("SetMeshPoint() = %v", err)
	}
	out, err := iwOutput("dev", iface, "info")
	if err != nil || !strings.Contains(out, "type mesh point") {
		t.Fatalf("iw dev %s info = %v:\n%s\nwant a mesh point", iface, err, out)
	}
	if link, err := net.InterfaceByName(iface); err != nil || link.Flags&net.FlagUp != 0 {
		t.Fatalf("%s after SetMeshPoint: %v, want it down", iface, err)
	}
}

// holdNamespace returns the path of a fresh namespace a process holds until
// the test ends; its end returns the radios.
func holdNamespace(t *testing.T) string {
	t.Helper()
	//nolint:noctx,gosec // fixed args, test fixture
	holder := exec.Command("unshare", "-n", "sleep", "60")
	if err := holder.Start(); err != nil {
		t.Fatalf("start namespace holder: %v", err)
	}
	t.Cleanup(func() { _ = holder.Process.Kill(); _ = holder.Wait() })
	time.Sleep(100 * time.Millisecond) // let unshare enter its namespace
	return fmt.Sprintf("/proc/%d/ns/net", holder.Process.Pid)
}

// linkIn returns the link named name in the namespace at netnsPath.
func linkIn(t *testing.T, netnsPath, name string) nl.Link {
	t.Helper()
	ns, err := netns.GetFromPath(netnsPath)
	if err != nil {
		t.Fatalf("open %s: %v", netnsPath, err)
	}
	defer func() { _ = ns.Close() }()
	h, err := nl.NewHandleAt(ns)
	if err != nil {
		t.Fatalf("handle: %v", err)
	}
	defer h.Close()
	link, err := h.LinkByName(name)
	if err != nil {
		t.Fatalf("find %s in %s: %v", name, netnsPath, err)
	}
	return link
}

// TestPlaceRadioIntegration places two radios in one namespace, the first
// under the name the second carries on the host, which the kernel must then
// rename on the move: each ends with its own card and authored name.
func TestPlaceRadioIntegration(t *testing.T) {
	c, _, radios := hwsimClient(t, 2)
	first, second := radios[0], radios[1]
	netnsPath := holdNamespace(t)

	if err := c.PlaceRadio(t.Context(), first, netnsPath, second.Iface); err != nil {
		t.Fatalf("PlaceRadio(%s): %v", first.Phy, err)
	}
	if err := c.PlaceRadio(t.Context(), second, netnsPath, "field0"); err != nil {
		t.Fatalf("PlaceRadio(%s): %v", second.Phy, err)
	}
	for name, radio := range map[string]Radio{second.Iface: first, "field0": second} {
		if got := linkIn(t, netnsPath, name).Attrs().HardwareAddr.String(); got != radio.MAC {
			t.Errorf("%s has MAC %s, want %s of %s", name, got, radio.MAC, radio.Phy)
		}
	}
}

// TestRenameInIntegration renames an up interface inside another namespace,
// and leaves alone one that already holds the name.
func TestRenameInIntegration(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root")
	}
	netnsPath := holdNamespace(t)
	if out, err := exec.Command("nsenter", "--net="+netnsPath, "ip", "link", "add", "old0", "up", "type", "dummy").CombinedOutput(); err != nil { //nolint:noctx,gosec // test fixture
		t.Fatalf("add old0: %v: %s", err, out)
	}
	for _, from := range []string{"old0", "new0"} {
		if err := renameIn(t.Context(), netnsPath, from, "new0"); err != nil {
			t.Fatalf("renameIn(%s) = %v", from, err)
		}
		linkIn(t, netnsPath, "new0")
	}
	if err := renameIn(t.Context(), netnsPath, "missing0", "new1"); err == nil {
		t.Fatal("renaming a missing interface = nil error")
	}
}

// TestSameNamesTwiceIntegration runs two daemons for the same node and
// interface names, as two scenarios may have: stopping one leaves the other
// and its files alone.
func TestSameNamesTwiceIntegration(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root")
	}
	c, dir := testClient(t)
	start := func() Stop {
		stop, err := c.runDaemon(t.Context(), "ap", "wlan0", selfNetns, "sleep", func(string) ([]string, error) { return []string{"sleep", "30"}, nil })
		if err != nil {
			t.Fatalf("runDaemon = %v", err)
		}
		stopAtEnd(t, stop)
		return stop
	}
	first, second := start(), start()
	for left, stop := range []Stop{second, first} {
		if err := stop(t.Context()); err != nil {
			t.Fatalf("stop = %v", err)
		}
		if dirs, err := os.ReadDir(dir); err != nil || len(dirs) != 1-left {
			t.Fatalf("work dirs = %v, %v; want %d", dirs, err, 1-left)
		}
	}
}

// TestRealDaemonsIntegration starts the real wpa_supplicant and hostapd on an
// interface that is no radio: both must accept the rendered config and fail
// only on the driver, leaving no file behind.
func TestRealDaemonsIntegration(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root")
	}
	c, dir := testClient(t)
	c.opts.StartGrace, c.opts.LogTailBytes = 5*time.Second, 4096
	peap := &schema.EnterpriseSecurity{EAPMethod: schema.EAPMethodPEAPMSCHAPv2, Identity: "alice", Password: "pw", RadiusServerAddr: "10.0.0.2:1812", RadiusSharedSecret: "s"}
	sec := schema.RadioSecurity{Mode: schema.SecurityWPA3Enterprise, Enterprise: peap}

	// hostapd reads |mac= as an option in an SAE password of its own
	sae := schema.RadioSecurity{Mode: schema.SecurityWPA3SAE, Passphrase: "a b#c|mac='~"}

	_, apErr := c.StartAP(t.Context(), "ap", selfNetns, "lo", schema.Radio{SSID: "s", FrequencyMHz: 5180, Security: sec})
	_, staErr := c.StartStation(t.Context(), "sta", selfNetns, "lo", schema.Radio{SSID: "s", Security: sec})
	_, saeAPErr := c.StartAP(t.Context(), "ap", selfNetns, "lo", schema.Radio{SSID: "s", FrequencyMHz: 2412, Security: sae})
	_, saeStaErr := c.StartStation(t.Context(), "sta", selfNetns, "lo", schema.Radio{SSID: "s", Security: sae})
	for name, err := range map[string]error{"hostapd": apErr, "wpa_supplicant": staErr, "hostapd with sae": saeAPErr, "wpa_supplicant with sae": saeStaErr} {
		if !errors.Is(err, errExitedAtStart) {
			t.Errorf("%s = %v, want it to exit at start", name, err)
			continue
		}
		t.Logf("%s: %v", name, err)
		if text := err.Error(); strings.Contains(text, "Line ") || strings.Contains(text, "errors found in configuration") {
			t.Errorf("%s refused its config: %v", name, err)
		}
	}
	if apErr == nil || !strings.Contains(apErr.Error(), "iw reg set") {
		t.Errorf("hostapd at 5 GHz = %v, want the country hint", apErr)
	}
	if left, err := os.ReadDir(dir); err != nil || len(left) != 0 {
		t.Errorf("work dir = %v, %v; want it empty", left, err)
	}
}

// TestStationWrongPassphraseIntegration runs a WPA2-PSK access point and a
// station with another passphrase on two radios of the same namespace, and
// checks the station never associates.
func TestStationWrongPassphraseIntegration(t *testing.T) {
	c, _, radios := hwsimClient(t, 2)
	apIface, staIface := radios[0].Iface, radios[1].Iface

	const apNode, staNode = "it-wrongpass-ap", "it-wrongpass-sta"
	apCfg := schema.Radio{SSID: "heracles-it-wrongpass", FrequencyMHz: 2412, Security: schema.RadioSecurity{Mode: schema.SecurityWPA2PSK, Passphrase: "correctpassphrase1"}}
	stop, err := c.StartAP(t.Context(), apNode, selfNetns, apIface, apCfg)
	if err != nil {
		t.Fatalf("StartAP() = %v", err)
	}
	stopAtEnd(t, stop)
	waitUp(t, apIface)

	staCfg := schema.Radio{SSID: "heracles-it-wrongpass", Security: schema.RadioSecurity{Mode: schema.SecurityWPA2PSK, Passphrase: "wrongpassphrase1"}}
	stopSta, err := c.StartStation(t.Context(), staNode, selfNetns, staIface, staCfg)
	if err != nil {
		t.Fatalf("StartStation() = %v", err)
	}
	stopAtEnd(t, stopSta)

	// Association must never happen, so the wait always runs out
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		if out, _ := iwOutput("dev", staIface, "link"); strings.Contains(out, "Connected to") {
			t.Fatalf("station associated with the wrong passphrase: %s", out)
		}
	}
}

// TestJoinMeshIntegration joins two radios into the same open 802.11s mesh
// and checks they peer.
func TestJoinMeshIntegration(t *testing.T) {
	c, _, radios := hwsimClient(t, 2)
	iface1, iface2 := radios[0].Iface, radios[1].Iface
	cfg := schema.Radio{SSID: "heracles-it-mesh", FrequencyMHz: 2412, Security: schema.RadioSecurity{Mode: schema.SecurityOpen}}

	const node1, node2 = "it-mesh-1", "it-mesh-2"
	for _, r := range []struct{ node, iface string }{{node1, iface1}, {node2, iface2}} {
		stop, err := c.JoinMesh(t.Context(), r.node, selfNetns, r.iface, cfg)
		if err != nil {
			t.Fatalf("JoinMesh(%s) = %v", r.node, err)
		}
		stopAtEnd(t, stop)
	}

	deadline := time.Now().Add(10 * time.Second)
	for {
		out, err := iwOutput("dev", iface1, "mesh", "peer", "dump")
		if err == nil && strings.Contains(out, "peer") {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s did not see a mesh peer within 10s: %s (err %v)", iface1, out, err)
		}
		time.Sleep(200 * time.Millisecond)
	}
}
