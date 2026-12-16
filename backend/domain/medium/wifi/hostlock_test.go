package wifi

import (
	"errors"
	"sync"
	"testing"
)

// TestHostLockClaim checks Claim's outcome after a sequence of claims and
// releases.
func TestHostLockClaim(t *testing.T) {
	cases := []struct {
		name    string
		setup   func(l *HostLock)
		claim   string
		wantErr error
	}{
		{name: "free lock is claimed", setup: func(*HostLock) {}, claim: "demo"},
		{name: "owner claims again", setup: func(l *HostLock) { _ = l.Claim("demo") }, claim: "demo"},
		{name: "second scenario is busy", setup: func(l *HostLock) { _ = l.Claim("demo") }, claim: "other", wantErr: ErrHostBusy},
		{name: "release frees the lock", setup: func(l *HostLock) { _ = l.Claim("demo"); l.Release("demo") }, claim: "other"},
		{name: "release by a non-owner keeps it held", setup: func(l *HostLock) { _ = l.Claim("demo"); l.Release("other") }, claim: "second", wantErr: ErrHostBusy},
		{name: "release of a free lock is a no-op", setup: func(l *HostLock) { l.Release("ghost") }, claim: "demo"},
		{name: "empty id is refused", setup: func(*HostLock) {}, claim: "", wantErr: errEmptyOwner},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var l HostLock
			tc.setup(&l)
			if err := l.Claim(tc.claim); !errors.Is(err, tc.wantErr) {
				t.Fatalf("Claim(%q) = %v, want %v", tc.claim, err, tc.wantErr)
			}
		})
	}
}

// TestHostLockEmptyIDLeavesTheLockFree checks a refused empty id does not
// take the lock from, or give it to, anyone.
func TestHostLockEmptyIDLeavesTheLockFree(t *testing.T) {
	var l HostLock
	_ = l.Claim("")
	if err := l.Claim("demo"); err != nil {
		t.Fatalf("Claim after an empty id = %v, want the lock free", err)
	}
	if err := l.Claim("other"); !errors.Is(err, ErrHostBusy) {
		t.Fatalf("second Claim = %v, want ErrHostBusy", err)
	}
}

// TestHostLockConcurrentClaimsLeaveItFree checks concurrent claim/release
// pairs leave the lock free.
func TestHostLockConcurrentClaimsLeaveItFree(t *testing.T) {
	var l HostLock
	var wg sync.WaitGroup
	for i := range 20 {
		id := "scenario"
		if i%2 == 0 {
			id = "other"
		}
		wg.Go(func() {
			if err := l.Claim(id); err == nil {
				l.Release(id)
			}
		})
	}
	wg.Wait()
	if err := l.Claim("final"); err != nil {
		t.Fatalf("Claim after concurrent claims = %v, want the lock free", err)
	}
}
