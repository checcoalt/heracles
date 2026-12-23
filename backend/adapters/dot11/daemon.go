package dot11

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// wpaSupplicantArgs is wpa_supplicant's argv on iface with configPath; the
// nl80211 driver is pinned, since the default probe may pick wext.
func wpaSupplicantArgs(iface, configPath string) []string {
	return []string{"wpa_supplicant", "-D", "nl80211", "-i", iface, "-c", configPath}
}

// errExitedAtStart reports a daemon that ended within its start grace.
var errExitedAtStart = errors.New("exited at start")

// daemon is one running child; reaped closes once it has been waited on.
type daemon struct {
	proc   *os.Process
	reaped chan struct{}
	// dir holds the daemon's config, secrets and log; removed on stop.
	dir string
	// stopTimeout is the SIGTERM grace period before a kill.
	stopTimeout time.Duration
}

// startDaemon launches cmd with its output in logPath, under dir, and returns
// it once it has survived c.startGrace. A daemon that exits sooner rejected its
// config: the error quotes the log tail.
func (c *Client) startDaemon(dir, logPath string, cmd *exec.Cmd, launch func(*exec.Cmd) error) (*daemon, error) {
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600) // #nosec G304 -- framework-built path under the work dir
	if err != nil {
		return nil, fmt.Errorf("open daemon log: %w", err)
	}
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	if err := launch(cmd); err != nil {
		_ = logFile.Close()
		return nil, fmt.Errorf("start %s: %w", filepath.Base(cmd.Path), err)
	}

	// Reap the child however it exits, or it lingers as a zombie
	reaped := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		_ = logFile.Close()
		close(reaped)
	}()

	select {
	case <-reaped:
		return nil, fmt.Errorf("%s %w: %s", filepath.Base(cmd.Path), errExitedAtStart, logTail(logPath, c.opts.LogTailBytes))
	case <-time.After(c.opts.StartGrace):
	}
	return &daemon{proc: cmd.Process, reaped: reaped, dir: dir, stopTimeout: c.opts.StopTimeout}, nil
}

// stop sends SIGTERM to the daemon, kills it after stopTimeout, waits until it
// is reaped, then removes its work dir. A daemon already gone is no error, so a
// failed stop can be tried again; escalated reports a kill.
func (d *daemon) stop() (escalated bool, err error) {
	if err := d.proc.Signal(syscall.SIGTERM); err != nil && !errors.Is(err, os.ErrProcessDone) {
		return false, fmt.Errorf("signal: %w", err)
	}
	select {
	case <-d.reaped:
	case <-time.After(d.stopTimeout):
		escalated = true
		if err := d.proc.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
			return true, fmt.Errorf("kill: %w", err)
		}
		<-d.reaped
	}
	if err := os.RemoveAll(d.dir); err != nil {
		return escalated, fmt.Errorf("remove work dir: %w", err)
	}
	return escalated, nil
}

// daemonAttr confines a daemon as far as the process API allows: caps in
// its ambient set, its own process group, and a kill if the backend dies.
func daemonAttr(caps []uintptr) *syscall.SysProcAttr {
	return &syscall.SysProcAttr{
		AmbientCaps: caps,
		Setpgid:     true,
		Pdeathsig:   syscall.SIGKILL,
	}
}

// permittedCaps returns this process's permitted capability set.
func permittedCaps() (uint64, error) {
	hdr := unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}
	var data [2]unix.CapUserData
	if err := unix.Capget(&hdr, &data[0]); err != nil {
		return 0, fmt.Errorf("read capabilities: %w", err)
	}
	return uint64(data[0].Permitted) | uint64(data[1].Permitted)<<32, nil
}

// ambientWithin keeps the capabilities of want present in permitted; raising
// one the parent lacks would make the spawn fail.
func ambientWithin(permitted uint64, want []uintptr) []uintptr {
	var kept []uintptr
	for _, c := range want {
		if permitted&(1<<c) != 0 {
			kept = append(kept, c)
		}
	}
	return kept
}
