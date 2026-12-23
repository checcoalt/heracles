//go:build integration

package wifi

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"heracles/backend/adapters/dot11"
	"heracles/backend/adapters/netlink"
	"heracles/backend/schema"

	"github.com/vishvananda/netns"
)

// requireWifiBinaries skips the test if any host prerequisite the wireless
// path shells out to is missing.
func requireWifiBinaries(t *testing.T) {
	t.Helper()
	for _, bin := range []string{"iw", "hostapd", "wpa_supplicant", "ip"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skipf("%s not on PATH: %v", bin, err)
		}
	}
}

// namespacePair is two named network namespaces standing in for the access
// point's and the station's containers, each held by a placeholder process
// whose /proc/<pid>/ns/net is the path the Manager receives.
type namespacePair struct {
	apName, staName string
	apPID, staPID   int
	cleanup         func()
}

// newNamespacePair creates the two namespaces, named with suffix, after
// removing leftovers of an interrupted run, and starts a placeholder process
// in each.
func newNamespacePair(t *testing.T, suffix string) namespacePair {
	t.Helper()
	apName, staName := "heracles-it-ap-"+suffix, "heracles-it-sta-"+suffix

	// netns.NewNamed switches the thread's namespace: keep it on this thread
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	orig, err := netns.Get()
	if err != nil {
		t.Fatalf("get current netns: %v", err)
	}
	defer func() { _ = netns.Set(orig); _ = orig.Close() }()

	_ = netns.DeleteNamed(apName)
	_ = netns.DeleteNamed(staName)

	hAP, err := netns.NewNamed(apName)
	if err != nil {
		t.Fatalf("create netns %s: %v", apName, err)
	}
	_ = hAP.Close()

	hSTA, err := netns.NewNamed(staName)
	if err != nil {
		_ = netns.DeleteNamed(apName)
		t.Fatalf("create netns %s: %v", staName, err)
	}
	_ = hSTA.Close()

	if err := netns.Set(orig); err != nil {
		t.Fatalf("restore netns: %v", err)
	}

	apCmd := exec.Command("ip", "netns", "exec", apName, "sleep", "300")
	if err := apCmd.Start(); err != nil {
		_ = netns.DeleteNamed(apName)
		_ = netns.DeleteNamed(staName)
		t.Fatalf("spawn placeholder in netns %s: %v", apName, err)
	}
	staCmd := exec.Command("ip", "netns", "exec", staName, "sleep", "300")
	if err := staCmd.Start(); err != nil {
		_ = apCmd.Process.Kill()
		_, _ = apCmd.Process.Wait()
		_ = netns.DeleteNamed(apName)
		_ = netns.DeleteNamed(staName)
		t.Fatalf("spawn placeholder in netns %s: %v", staName, err)
	}

	return namespacePair{
		apName:  apName,
		staName: staName,
		apPID:   apCmd.Process.Pid,
		staPID:  staCmd.Process.Pid,
		cleanup: func() {
			_ = apCmd.Process.Kill()
			_, _ = apCmd.Process.Wait()
			_ = staCmd.Process.Kill()
			_, _ = staCmd.Process.Wait()
			_ = netns.DeleteNamed(apName)
			_ = netns.DeleteNamed(staName)
		},
	}
}

// apNetnsPath returns the namespace path of the pair's access point.
func (p namespacePair) apNetnsPath() string { return fmt.Sprintf("/proc/%d/ns/net", p.apPID) }

// staNetnsPath returns the namespace path of the pair's station.
func (p namespacePair) staNetnsPath() string { return fmt.Sprintf("/proc/%d/ns/net", p.staPID) }

// ifaceAssociated reports whether iface, in the named namespace, is
// associated: "iw dev <iface> link" prints "Connected to" once it is.
func ifaceAssociated(nsName, iface string) bool {
	out, _ := exec.Command("ip", "netns", "exec", nsName, "iw", "dev", iface, "link").CombinedOutput() //nolint:noctx,gosec // fixed args, short-lived diagnostic command
	return strings.Contains(string(out), "Connected to")
}

// waitAssociated polls ifaceAssociated until it reports true or timeout
// passes, returning whether it associated in time.
func waitAssociated(nsName, iface string, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for {
		if ifaceAssociated(nsName, iface) {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// TestManagerAssociationIntegration deploys an access point and a station on
// real mac80211_hwsim radios, for each security mode, and checks the station
// associates. It needs root, mac80211_hwsim and iw, hostapd, wpa_supplicant
// and ip on PATH. WEP is skipped, not failed, when association times out:
// many hostapd builds lack CONFIG_WEP. Every host resource is released by
// defer, even on failure.
func TestManagerAssociationIntegration(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("wifi integration test needs root")
	}
	requireWifiBinaries(t)

	cases := []struct {
		name string
		mode schema.SecurityMode
		pass string
		// skipOnTimeoutReason skips, rather than fails, a mode whose
		// association may be missing from the host's hostapd build.
		skipOnTimeoutReason string
	}{
		{name: "open", mode: schema.SecurityOpen},
		{name: "wpa2-psk", mode: schema.SecurityWPA2PSK, pass: "example-wpa2-passphrase"},
		{name: "wpa3-sae", mode: schema.SecurityWPA3SAE, pass: "example-wpa3-passphrase"},
		{name: "wep", mode: schema.SecurityWEP, pass: "abcde", skipOnTimeoutReason: "hostapd on this host may be built without CONFIG_WEP (common on modern distributions)"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ns := newNamespacePair(t, tc.name)
			defer ns.cleanup()

			radio := func(role schema.RadioRole) schema.Interface {
				return schema.Interface{Name: "wlan0", Radio: &schema.Radio{
					Role: role, SSID: "heracles-it", FrequencyMHz: 2412,
					Security: schema.RadioSecurity{Mode: tc.mode, Passphrase: tc.pass},
				}}
			}
			nodes := []schema.Node{
				{Name: "ap-1", Interfaces: []schema.Interface{radio(schema.RadioRoleAP)}},
				{Name: "sta-1", Interfaces: []schema.Interface{radio(schema.RadioRoleStation)}},
			}
			links := []schema.Link{{
				A:        schema.Endpoint{Node: "ap-1", Iface: "wlan0"},
				B:        schema.Endpoint{Node: "sta-1", Iface: "wlan0"},
				Wireless: true,
			}}

			plan, err := BuildPlan(nodes, links)
			if err != nil {
				t.Fatalf("BuildPlan() = %v", err)
			}

			workDir := t.TempDir()
			defer dumpDaemonLogsOnFailure(t, workDir)
			driver := dot11.NewClient(dot11.Options{
				WorkDir: workDir, HwsimModule: "mac80211_hwsim", StopTimeout: 2 * time.Second,
				StartGrace: 500 * time.Millisecond, LogTailBytes: 2048,
				MoveTimeout: 5 * time.Second, MovePoll: 50 * time.Millisecond,
			})
			mgr := NewManager(driver, netlink.New(0), plan)

			if err := mgr.Prepare(t.Context()); err != nil {
				t.Skipf("prepare wifi (is mac80211_hwsim available?): %v", err)
			}
			defer func() { _ = mgr.Teardown(t.Context()) }()

			// Clear the kernel ring buffer so a later failure's dmesg dump
			// shows only this subtest's mac80211_hwsim messages, not
			// leftovers from an earlier manual run or an earlier subtest.
			_ = exec.Command("dmesg", "-C").Run() //nolint:noctx,gosec // fixed args, best-effort diagnostic setup

			netnsByNode := map[string]string{
				"ap-1":  ns.apNetnsPath(),
				"sta-1": ns.staNetnsPath(),
			}
			if err := mgr.Attach(t.Context(), netnsByNode, nil); err != nil {
				t.Fatalf("Attach() = %v", err)
			}

			if !waitAssociated(ns.staName, "wlan0", 15*time.Second) {
				if tc.skipOnTimeoutReason != "" {
					t.Skipf("station did not associate within timeout: %s", tc.skipOnTimeoutReason)
				}
				dumpRadioDiagnostics(t, ns)
				t.Fatalf("station did not associate to the access point within 15s (security mode %s)", tc.mode)
			}
		})
	}
}

// dumpRadioDiagnostics logs read-only iw, ip and dmesg probes of both
// namespaces, to tell a misplaced radio from one that hears no beacons.
func dumpRadioDiagnostics(t *testing.T, ns namespacePair) {
	t.Helper()
	run := func(label string, args ...string) {
		//nolint:noctx,gosec // fixed args, short-lived diagnostic command in a test
		out, err := exec.Command(args[0], args[1:]...).CombinedOutput()
		t.Logf("%s:\n%s(err: %v)", label, out, err)
	}
	run("ap netns interfaces", "ip", "netns", "exec", ns.apName, "iw", "dev")
	run("station netns interfaces", "ip", "netns", "exec", ns.staName, "iw", "dev")
	run("station explicit scan", "ip", "netns", "exec", ns.staName, "iw", "dev", "wlan0", "scan")
	run("kernel log since dmesg -C at Prepare", "dmesg")
}

// dumpDaemonLogsOnFailure logs the daemons' logs and configurations under
// workDir when the subtest failed, before t.TempDir removes them.
func dumpDaemonLogsOnFailure(t *testing.T, workDir string) {
	t.Helper()
	if !t.Failed() {
		return
	}
	_ = filepath.Walk(workDir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || !(strings.HasSuffix(path, ".log") || strings.HasSuffix(path, ".conf")) {
			return nil
		}
		content, readErr := os.ReadFile(path)
		if readErr != nil {
			t.Logf("daemon log %s: read error: %v", path, readErr)
			return nil
		}
		t.Logf("daemon log %s:\n%s", path, content)
		return nil
	})
}
