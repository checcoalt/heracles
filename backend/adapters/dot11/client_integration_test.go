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

// stopAtEnd stops (node, iface)'s daemon when the test ends, even on failure.
func stopAtEnd(t *testing.T, c *Client, node, iface string) {
	t.Helper()
	t.Cleanup(func() { _ = c.StopDaemon(context.Background(), node, iface) })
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

// TestMovePhyToNetnsIntegration moves a discovered radio into another
// process's namespace through the real iw call.
func TestMovePhyToNetnsIntegration(t *testing.T) {
	c, _, radios := hwsimClient(t, 1)
	if radios[0].Iface == "" {
		t.Fatalf("radio %+v has no interface", radios[0])
	}
	//nolint:noctx,gosec // fixed args, test fixture
	holder := exec.Command("unshare", "-n", "sleep", "30")
	if err := holder.Start(); err != nil {
		t.Fatalf("start namespace holder: %v", err)
	}
	defer func() { _ = holder.Process.Kill(); _ = holder.Wait() }()
	time.Sleep(100 * time.Millisecond) // let unshare enter its namespace

	if err := c.MovePhyToNetns(t.Context(), radios[0].Phy, fmt.Sprintf("/proc/%d/ns/net", holder.Process.Pid)); err != nil {
		t.Fatalf("MovePhyToNetns() = %v", err)
	}
	if _, err := net.InterfaceByName(radios[0].Iface); err == nil {
		t.Fatalf("%s still in the host namespace after the move", radios[0].Iface)
	}
}

// TestStartAPStopDaemonIntegration starts hostapd, refuses a second daemon
// on the same radio, stops it with its work dir, and treats a second stop
// as a no-op.
func TestStartAPStopDaemonIntegration(t *testing.T) {
	c, workDir, radios := hwsimClient(t, 1)
	iface := radios[0].Iface
	cfg := HostapdConfig{SSID: "heracles-it", FrequencyMHz: 2412, Security: Security{Mode: SecurityOpen}}

	const node = "it-node"
	if err := c.StartAP(t.Context(), node, selfNetns, iface, cfg); err != nil {
		t.Fatalf("StartAP() = %v", err)
	}
	stopAtEnd(t, c, node, iface)
	waitUp(t, iface)

	if err := c.StartAP(t.Context(), node, selfNetns, iface, cfg); !errors.Is(err, errDaemonRunning) {
		t.Fatalf("second StartAP() = %v, want errDaemonRunning", err)
	}
	if err := c.StopDaemon(t.Context(), node, iface); err != nil {
		t.Fatalf("StopDaemon() = %v", err)
	}
	if _, err := os.Stat(filepath.Join(workDir, node, iface)); !os.IsNotExist(err) {
		t.Fatalf("work dir left after StopDaemon: %v", err)
	}
	if err := c.StopDaemon(t.Context(), node, iface); err != nil {
		t.Fatalf("second StopDaemon() = %v, want nil", err)
	}
}

// TestStartAPMACAllowlistIntegration checks hostapd accepts the ACL file
// StartAP writes and the config that points at it.
func TestStartAPMACAllowlistIntegration(t *testing.T) {
	c, workDir, radios := hwsimClient(t, 1)
	iface := radios[0].Iface
	cfg := HostapdConfig{
		SSID: "heracles-acl-it", FrequencyMHz: 2412, Security: Security{Mode: SecurityOpen},
		MACAllowlist: []string{"aa:bb:cc:dd:ee:01"},
	}

	const node = "it-acl-node"
	if err := c.StartAP(t.Context(), node, selfNetns, iface, cfg); err != nil {
		t.Fatalf("StartAP() = %v", err)
	}
	stopAtEnd(t, c, node, iface)
	waitUp(t, iface)

	acceptPath := filepath.Join(workDir, node, iface, "hostapd.accept")
	if content, err := os.ReadFile(acceptPath); err != nil || string(content) != "aa:bb:cc:dd:ee:01\n" {
		t.Fatalf("accept_mac_file = %q, %v", content, err)
	}
	conf, err := os.ReadFile(filepath.Join(workDir, node, iface, "hostapd.conf"))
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

// TestRadioIfaceAfterANameCollisionIntegration moves a first radio into a
// namespace and renames it to the second radio's host name, then moves the
// second, which the kernel must rename: RadioIface finds each radio by its
// wiphy, whatever name it carries.
func TestRadioIfaceAfterANameCollisionIntegration(t *testing.T) {
	c, _, radios := hwsimClient(t, 2)
	first, second := radios[0], radios[1]

	// A process holding a fresh namespace; killing it returns the radios
	//nolint:noctx,gosec // fixed args, test fixture
	holder := exec.Command("unshare", "-n", "sleep", "60")
	if err := holder.Start(); err != nil {
		t.Fatalf("start namespace holder: %v", err)
	}
	defer func() { _ = holder.Process.Kill(); _ = holder.Wait() }()
	netnsPath := fmt.Sprintf("/proc/%d/ns/net", holder.Process.Pid)
	time.Sleep(100 * time.Millisecond) // let unshare enter its namespace

	ctx := t.Context()
	if err := c.MovePhyToNetns(ctx, first.Phy, netnsPath); err != nil {
		t.Fatalf("move %s: %v", first.Phy, err)
	}
	name, err := c.RadioIface(ctx, netnsPath, first, time.Second, 10*time.Millisecond)
	if err != nil {
		t.Fatalf("RadioIface(%s): %v", first.Phy, err)
	}

	// Rename the first radio's interface to the name the second one carries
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
		t.Fatalf("find %s: %v", name, err)
	}
	if err := h.LinkSetName(link, second.Iface); err != nil {
		t.Fatalf("rename %s to %s: %v", name, second.Iface, err)
	}

	if err := c.MovePhyToNetns(ctx, second.Phy, netnsPath); err != nil {
		t.Fatalf("move %s: %v", second.Phy, err)
	}
	got, err := c.RadioIface(ctx, netnsPath, second, time.Second, 10*time.Millisecond)
	if err != nil || got == second.Iface {
		t.Fatalf("RadioIface(%s) = %q, %v; want a name other than %q", second.Phy, got, err, second.Iface)
	}
	if still, err := c.RadioIface(ctx, netnsPath, first, time.Second, 10*time.Millisecond); err != nil || still != second.Iface {
		t.Fatalf("RadioIface(%s) = %q, %v; want %q", first.Phy, still, err, second.Iface)
	}
}

// TestStationWrongPassphraseIntegration runs a WPA2-PSK access point and a
// station with another passphrase on two radios of the same namespace, and
// checks the station never associates.
func TestStationWrongPassphraseIntegration(t *testing.T) {
	c, _, radios := hwsimClient(t, 2)
	apIface, staIface := radios[0].Iface, radios[1].Iface

	const apNode, staNode = "it-wrongpass-ap", "it-wrongpass-sta"
	apCfg := HostapdConfig{SSID: "heracles-it-wrongpass", FrequencyMHz: 2412, Security: Security{Mode: SecurityWPA2PSK, Passphrase: "correctpassphrase1"}}
	if err := c.StartAP(t.Context(), apNode, selfNetns, apIface, apCfg); err != nil {
		t.Fatalf("StartAP() = %v", err)
	}
	stopAtEnd(t, c, apNode, apIface)
	waitUp(t, apIface)

	staCfg := StationConfig{SSID: "heracles-it-wrongpass", Security: Security{Mode: SecurityWPA2PSK, Passphrase: "wrongpassphrase1"}}
	if err := c.StartStation(t.Context(), staNode, selfNetns, staIface, staCfg); err != nil {
		t.Fatalf("StartStation() = %v", err)
	}
	stopAtEnd(t, c, staNode, staIface)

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
	cfg := MeshConfig{MeshID: "heracles-it-mesh", FrequencyMHz: 2412, Security: Security{Mode: SecurityOpen}}

	const node1, node2 = "it-mesh-1", "it-mesh-2"
	for _, r := range []struct{ node, iface string }{{node1, iface1}, {node2, iface2}} {
		if err := c.JoinMesh(t.Context(), r.node, selfNetns, r.iface, cfg); err != nil {
			t.Fatalf("JoinMesh(%s) = %v", r.node, err)
		}
		stopAtEnd(t, c, r.node, r.iface)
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
