package dot11

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// startShell starts script as a daemon of c, whose timings are short, in a
// fresh work dir.
func startShell(t *testing.T, c *Client, script string) (*daemon, error) {
	t.Helper()
	dir := t.TempDir()
	cmd := exec.CommandContext(t.Context(), "sh", "-c", script)
	return c.startDaemon(dir, filepath.Join(dir, "d.log"), cmd, (*exec.Cmd).Start)
}

// TestDaemonStop stops a daemon that survived the grace period, killing one
// that ignores SIGTERM, removes its work dir, and can be repeated.
func TestDaemonStop(t *testing.T) {
	for script, wantKill := range map[string]bool{"sleep 30": false, `trap "" TERM; sleep 30`: true} {
		t.Run(script, func(t *testing.T) {
			c, _ := testClient(t)
			c.opts.StopTimeout = 200 * time.Millisecond
			d, err := startShell(t, c, script)
			if err != nil {
				t.Fatalf("start: %v", err)
			}
			if killed, err := d.stop(); err != nil || killed != wantKill {
				t.Fatalf("stop = %v, %v; want killed %v", killed, err, wantKill)
			}
			if err := syscall.Kill(d.proc.Pid, 0); !errors.Is(err, syscall.ESRCH) {
				t.Fatalf("process still there: %v", err)
			}
			if _, err := os.Stat(d.dir); !os.IsNotExist(err) {
				t.Fatalf("work dir still present: %v", err)
			}
			if killed, err := d.stop(); err != nil || killed {
				t.Fatalf("second stop = %v, %v; want a no-op", killed, err)
			}
		})
	}
}

// TestStartDaemonEarlyExit reports a daemon that dies at start with its log
// tail.
func TestStartDaemonEarlyExit(t *testing.T) {
	// A long grace keeps a loaded machine from counting the dying shell as
	// started; the start still returns as soon as the shell exits.
	c, _ := testClient(t)
	c.opts.StartGrace = 10 * time.Second
	_, err := startShell(t, c, "echo 'invalid ssid length'; exit 1")
	if !errors.Is(err, errExitedAtStart) || !strings.Contains(err.Error(), "invalid ssid length") {
		t.Fatalf("start = %v, want the log tail", err)
	}
}

// TestStartDaemonErrors reports an unopenable log and a failed launch.
func TestStartDaemonErrors(t *testing.T) {
	c, _ := testClient(t)
	dir := t.TempDir()
	cmd := exec.CommandContext(t.Context(), "true")
	if _, err := c.startDaemon(dir, filepath.Join(dir, "missing", "d.log"), cmd, (*exec.Cmd).Start); err == nil {
		t.Fatal("unopenable log = nil error")
	}
	want := errors.New("launch failed")
	if _, err := c.startDaemon(dir, filepath.Join(dir, "d.log"), cmd, func(*exec.Cmd) error { return want }); !errors.Is(err, want) {
		t.Fatalf("failed launch = %v, want %v", err, want)
	}
}

// TestWpaSupplicantArgs pins the nl80211 driver, the interface and the
// config.
func TestWpaSupplicantArgs(t *testing.T) {
	got := wpaSupplicantArgs("wlan0", "/w/c.conf")
	want := []string{"wpa_supplicant", "-D", "nl80211", "-i", "wlan0", "-c", "/w/c.conf"}
	if !slices.Equal(got, want) {
		t.Fatalf("args = %v, want %v", got, want)
	}
}

// TestDaemonAttr confines a daemon: ambient caps, own process group, killed
// with the backend.
func TestDaemonAttr(t *testing.T) {
	caps := []uintptr{unix.CAP_NET_ADMIN, unix.CAP_NET_RAW}
	attr := daemonAttr(caps)
	if len(attr.AmbientCaps) != 2 || attr.AmbientCaps[0] != unix.CAP_NET_ADMIN || attr.AmbientCaps[1] != unix.CAP_NET_RAW {
		t.Fatalf("AmbientCaps = %v", attr.AmbientCaps)
	}
	if !attr.Setpgid || attr.Pdeathsig != syscall.SIGKILL {
		t.Fatalf("attr = %+v, want Setpgid and Pdeathsig SIGKILL", attr)
	}
}

// TestAmbientWithin keeps only permitted capabilities.
func TestAmbientWithin(t *testing.T) {
	permitted := uint64(1)<<unix.CAP_NET_ADMIN | uint64(1)<<unix.CAP_SYS_MODULE
	got := ambientWithin(permitted, []uintptr{unix.CAP_NET_ADMIN, unix.CAP_NET_RAW, unix.CAP_SYS_MODULE})
	if len(got) != 2 || got[0] != unix.CAP_NET_ADMIN || got[1] != unix.CAP_SYS_MODULE {
		t.Fatalf("ambientWithin = %v", got)
	}
	if got := ambientWithin(0, []uintptr{unix.CAP_NET_ADMIN}); len(got) != 0 {
		t.Fatalf("nothing permitted = %v", got)
	}
}

// TestPermittedCaps reads this process's permitted set.
func TestPermittedCaps(t *testing.T) {
	permitted, err := permittedCaps()
	if err != nil {
		t.Fatalf("permittedCaps: %v", err)
	}
	if os.Geteuid() == 0 && permitted&(1<<unix.CAP_NET_ADMIN) == 0 {
		t.Fatalf("root without CAP_NET_ADMIN: %x", permitted)
	}
}
