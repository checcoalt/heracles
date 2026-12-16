package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// errConfigBusy reports another Heracles writer holding the configuration's
// lock; nothing was replaced.
var errConfigBusy = errors.New("the configuration is being updated by another Heracles writer; retry when it completes")

// configLock is the exclusive lock held on a configuration's sidecar file,
// <config>.lock, which outlives every atomic replacement of the file itself.
type configLock struct {
	// path is the configuration's resolved path, symlinks followed.
	path string
	// file is the open sidecar; closing it releases the lock.
	file *os.File
}

// lockConfig takes the advisory lock of the configuration at path, whose
// directory must exist, resolving symlinks so aliases share one lock. It
// fails at once with errConfigBusy when another writer holds it.
func lockConfig(path string) (*configLock, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("resolve config %q: %w", path, err)
	}
	// A missing file resolves through its directory; a dangling link is refused
	target, err := filepath.EvalSymlinks(abs)
	if errors.Is(err, os.ErrNotExist) {
		if _, statErr := os.Lstat(abs); statErr == nil {
			return nil, fmt.Errorf("resolve config %q: %w", path, err)
		}
		var dir string
		dir, err = filepath.EvalSymlinks(filepath.Dir(abs))
		target = filepath.Join(dir, filepath.Base(abs))
	}
	if err != nil {
		return nil, fmt.Errorf("resolve config %q: %w", path, err)
	}
	// Open the sidecar without following a link, then lock it without waiting
	fd, err := unix.Open(target+".lock", unix.O_CREAT|unix.O_RDWR|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open config lock for %q: %w", path, err)
	}
	file := os.NewFile(uintptr(fd), target+".lock")
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		_ = file.Close()
		if err != nil {
			return nil, fmt.Errorf("stat config lock for %q: %w", path, err)
		}
		return nil, fmt.Errorf("config lock for %q is not a regular file", path)
	}
	if err := unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		_ = file.Close()
		if errors.Is(err, unix.EWOULDBLOCK) {
			return nil, fmt.Errorf("config %q: %w", path, errConfigBusy)
		}
		return nil, fmt.Errorf("lock config %q: %w", path, err)
	}
	return &configLock{path: target, file: file}, nil
}
