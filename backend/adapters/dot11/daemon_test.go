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

// testSupervisor has short timings for daemons that are plain shell
// processes.
func testSupervisor() *supervisor {
	return newSupervisor(200*time.Millisecond, 50*time.Millisecond, 256)
}

// startShell reserves key and starts script as its daemon in a fresh work dir.
func startShell(t *testing.T, s *supervisor, key, script string) (string, error) {
	t.Helper()
	if err := s.reserve(key); err != nil {
		t.Fatalf("reserve: %v", err)
	}
	dir := t.TempDir()
	cmd := exec.CommandContext(t.Context(), "sh", "-c", script)
	return dir, s.start(key, dir, filepath.Join(dir, "d.log"), cmd, func(c *exec.Cmd) error { return c.Start() })
}

// TestSupervisorReserve refuses a second daemon for a tracked key and frees a
// released reservation.
func TestSupervisorReserve(t *testing.T) {
	s := testSupervisor()
	if err := s.reserve("ap/wlan0"); err != nil {
		t.Fatal(err)
	}
	if err := s.reserve("ap/wlan0"); !errors.Is(err, errDaemonRunning) {
		t.Fatalf("second reserve = %v, want errDaemonRunning", err)
	}
	if _, _, err := s.stop("ap/wlan0"); err == nil {
		t.Fatal("stop of a starting daemon = nil error")
	}
	s.release("ap/wlan0")
	if err := s.reserve("ap/wlan0"); err != nil {
		t.Fatalf("reserve after release = %v", err)
	}
}

// TestSupervisorStartStop tracks a daemon that survives the grace period,
// then stops it, untracks it and removes its work dir.
func TestSupervisorStartStop(t *testing.T) {
	s := testSupervisor()
	dir, err := startShell(t, s, "ap/wlan0", "sleep 30")
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if err := s.reserve("ap/wlan0"); !errors.Is(err, errDaemonRunning) {
		t.Fatalf("reserve while running = %v, want errDaemonRunning", err)
	}
	stopped, escalated, err := s.stop("ap/wlan0")
	if err != nil || !stopped || escalated {
		t.Fatalf("stop = %v, %v, %v; want stopped without a kill", stopped, escalated, err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("work dir still present: %v", err)
	}
	if stopped, _, err := s.stop("ap/wlan0"); stopped || err != nil {
		t.Fatalf("second stop = %v, %v; want a no-op", stopped, err)
	}
}

// TestSupervisorStopEscalates kills a daemon that ignores SIGTERM.
func TestSupervisorStopEscalates(t *testing.T) {
	s := testSupervisor()
	if _, err := startShell(t, s, "sta/wlan0", `trap "" TERM; sleep 30`); err != nil {
		t.Fatalf("start: %v", err)
	}
	stopped, escalated, err := s.stop("sta/wlan0")
	if err != nil || !stopped || !escalated {
		t.Fatalf("stop = %v, %v, %v; want a kill", stopped, escalated, err)
	}
}

// TestSupervisorEarlyExit reports a daemon that dies at start with its log
// tail and does not track it.
func TestSupervisorEarlyExit(t *testing.T) {
	// A long grace keeps a loaded machine from counting the dying shell as
	// started; start still returns as soon as the shell exits.
	s := newSupervisor(200*time.Millisecond, 10*time.Second, 256)
	_, err := startShell(t, s, "ap/wlan0", "echo 'invalid ssid length'; exit 1")
	if err == nil || !strings.Contains(err.Error(), "invalid ssid length") {
		t.Fatalf("start = %v, want the log tail", err)
	}
	s.release("ap/wlan0")
	if stopped, _, err := s.stop("ap/wlan0"); stopped || err != nil {
		t.Fatalf("stop = %v, %v; want nothing tracked", stopped, err)
	}
}

// TestSupervisorStartErrors reports an unopenable log and a failed launch.
func TestSupervisorStartErrors(t *testing.T) {
	s := testSupervisor()
	cmd := exec.CommandContext(t.Context(), "true")
	if err := s.start("k", t.TempDir(), filepath.Join(t.TempDir(), "missing", "d.log"), cmd, func(c *exec.Cmd) error { return c.Start() }); err == nil {
		t.Fatal("unopenable log = nil error")
	}
	want := errors.New("launch failed")
	dir := t.TempDir()
	err := s.start("k", dir, filepath.Join(dir, "d.log"), exec.CommandContext(t.Context(), "true"), func(*exec.Cmd) error { return want })
	if !errors.Is(err, want) {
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
