package dot11

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// errDaemonRunning means a daemon is already tracked for the radio.
var errDaemonRunning = errors.New("a daemon is already running for this radio")

// daemonKey identifies the daemon of one node's radio interface.
func daemonKey(node, iface string) string {
	return node + "/" + iface
}

// wpaSupplicantArgs is wpa_supplicant's argv on iface with configPath; the
// nl80211 driver is pinned, since the default probe may pick wext.
func wpaSupplicantArgs(iface, configPath string) []string {
	return []string{"wpa_supplicant", "-D", "nl80211", "-i", iface, "-c", configPath}
}

// daemon is one tracked child; reaped closes once it has been waited on.
type daemon struct {
	proc   *os.Process
	reaped chan struct{}
	// dir holds the daemon's config, secrets and log; removed on stop.
	dir string
}

// supervisor tracks the running hostapd/wpa_supplicant daemons.
type supervisor struct {
	// stopTimeout is the SIGTERM grace period before a kill.
	stopTimeout time.Duration
	// startGrace is how long a fresh daemon must survive to count as started.
	startGrace time.Duration
	// tailBytes bounds the log tail quoted when a daemon dies at start.
	tailBytes int
	// mu guards daemons.
	mu sync.Mutex
	// daemons maps daemonKey to its daemon; nil marks a reserved key still
	// starting.
	daemons map[string]*daemon
}

// newSupervisor returns an empty supervisor.
func newSupervisor(stopTimeout, startGrace time.Duration, tailBytes int) *supervisor {
	return &supervisor{stopTimeout: stopTimeout, startGrace: startGrace, tailBytes: tailBytes, daemons: make(map[string]*daemon)}
}

// reserve claims key for a starting daemon, refusing one already tracked.
func (s *supervisor) reserve(key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.daemons[key]; ok {
		return fmt.Errorf("%s: %w", key, errDaemonRunning)
	}
	s.daemons[key] = nil
	return nil
}

// release drops a reservation whose daemon never started.
func (s *supervisor) release(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if d, ok := s.daemons[key]; ok && d == nil {
		delete(s.daemons, key)
	}
}

// start launches cmd under a reserved key with its output in logPath, and
// tracks it once it has survived startGrace. A daemon that exits sooner
// rejected its config: the error quotes the log tail.
func (s *supervisor) start(key, dir, logPath string, cmd *exec.Cmd, launch func(*exec.Cmd) error) error {
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600) // #nosec G304 -- framework-built path under the work dir
	if err != nil {
		return fmt.Errorf("open daemon log: %w", err)
	}
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	if err := launch(cmd); err != nil {
		_ = logFile.Close()
		return fmt.Errorf("start %s: %w", filepath.Base(cmd.Path), err)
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
		return fmt.Errorf("%s exited at start: %s", filepath.Base(cmd.Path), logTail(logPath, s.tailBytes))
	case <-time.After(s.startGrace):
	}
	s.mu.Lock()
	s.daemons[key] = &daemon{proc: cmd.Process, reaped: reaped, dir: dir}
	s.mu.Unlock()
	return nil
}

// stop sends SIGTERM to key's daemon, kills it after stopTimeout, and once it
// is reaped untracks it and removes its work dir. An untracked key is a
// no-op; escalated reports a kill.
func (s *supervisor) stop(key string) (stopped, escalated bool, err error) {
	s.mu.Lock()
	d, ok := s.daemons[key]
	s.mu.Unlock()
	if !ok {
		return false, false, nil
	}
	if d == nil {
		return false, false, fmt.Errorf("%s: daemon is still starting", key)
	}
	if err := d.proc.Signal(syscall.SIGTERM); err != nil && !errors.Is(err, os.ErrProcessDone) {
		return false, false, fmt.Errorf("signal: %w", err)
	}
	select {
	case <-d.reaped:
	case <-time.After(s.stopTimeout):
		escalated = true
		if err := d.proc.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
			return false, true, fmt.Errorf("kill: %w", err)
		}
		<-d.reaped
	}
	s.mu.Lock()
	delete(s.daemons, key)
	s.mu.Unlock()
	if err := removeWorkDir(d.dir); err != nil {
		return true, escalated, fmt.Errorf("remove work dir: %w", err)
	}
	return true, escalated, nil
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
