package wifi

import (
	"errors"
	"fmt"
	"sync"
)

// ErrHostBusy is returned by HostLock.Claim when another scenario already
// holds the host's wifi radios.
var ErrHostBusy = errors.New("wifi radios are in use by another scenario")

// errEmptyOwner is returned by HostLock.Claim for an empty scenario id.
var errEmptyOwner = errors.New("wifi host lock: empty scenario id")

// HostLock gives mac80211_hwsim, a host-global kernel module, to one scenario
// at a time within this process; it does not coordinate separate processes.
// The zero value is free and safe for concurrent use.
type HostLock struct {
	mu    sync.Mutex
	owner string
}

// Claim reserves the lock for scenario id. It is idempotent for the current
// owner, fails with ErrHostBusy when another scenario holds the lock, and
// refuses an empty id, which would leave the lock looking free.
func (l *HostLock) Claim(id string) error {
	if id == "" {
		return errEmptyOwner
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.owner != "" && l.owner != id {
		return fmt.Errorf("%w: scenario %q is already using the wifi radios", ErrHostBusy, l.owner)
	}
	l.owner = id
	return nil
}

// Release frees the lock if id holds it; otherwise it is a no-op.
func (l *HostLock) Release(id string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.owner == id {
		l.owner = ""
	}
}
