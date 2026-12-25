package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// lockFile is the file of a home its running Heracles holds locked. It
// contains the URL the instance answers at.
const lockFile = "heracles.lock"

// ErrHomeInUse means another running Heracles holds the home.
var ErrHomeInUse = errors.New("another Heracles is already running on this home")

// Lock is the hold of one process on a home. The kernel drops it with the
// process, however that ends, so a file left behind never blocks a start.
type Lock struct{ file *os.File }

// LockHome creates home when missing and takes it for this process; a home
// taken already, also from inside a container, is ErrHomeInUse.
func LockHome(home string) (*Lock, error) {
	// #nosec G301 -- node containers, running as other users, read the home's content through bind mounts; config.toml itself is written 0600.
	if err := os.MkdirAll(home, 0o755); err != nil {
		return nil, fmt.Errorf("create home: %w", err)
	}
	// #nosec G304 -- home is the operator's own data directory.
	file, err := os.OpenFile(filepath.Join(home, lockFile), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("lock home: %w. The home must belong to the user who runs Heracles: sudo chown -R %d %s", err, os.Getuid(), home)
	}
	// #nosec G115 -- a file descriptor fits an int.
	if err := unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		_ = file.Close()
		if errors.Is(err, unix.EWOULDBLOCK) {
			return nil, fmt.Errorf("%w: %s. Stop it, or set %s to another directory", ErrHomeInUse, home, heraclesHomeEnv)
		}
		return nil, fmt.Errorf("lock home %s: %w", home, err)
	}
	return &Lock{file: file}, file.Truncate(0)
}

// Announce records url, where this process answers, in the locked file: the
// image's health check and scripts/docker-run.sh read it there.
func (l *Lock) Announce(url string) error {
	if _, err := l.file.WriteAt([]byte(url+"\n"), 0); err != nil {
		return fmt.Errorf("record the address: %w", err)
	}
	return nil
}

// Close gives the home up.
func (l *Lock) Close() { _ = l.file.Close() }
