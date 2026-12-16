package nsthread

import (
	"errors"
	"os"
	"testing"

	"github.com/vishvananda/netns"
	"golang.org/x/sys/unix"
)

// skipAsRoot skips a test that relies on lacking CAP_SYS_ADMIN.
func skipAsRoot(t *testing.T) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root holds CAP_SYS_ADMIN")
	}
}

// TestInRefusesMissingPath refuses a namespace path that does not exist
// without running fn.
func TestInRefusesMissingPath(t *testing.T) {
	ran := false
	err := In(t.Context(), "/proc/self/ns/missing", func() error { ran = true; return nil })
	if !errors.Is(err, unix.ENOENT) || ran {
		t.Fatalf("In(missing) = %v, ran=%v; want ENOENT and fn not run", err, ran)
	}
}

// TestInSkipsFnWhenEnterIsRefused reports the refused setns and never runs fn.
func TestInSkipsFnWhenEnterIsRefused(t *testing.T) {
	skipAsRoot(t)
	ran := false
	err := In(t.Context(), "/proc/self/ns/net", func() error { ran = true; return nil })
	if !errors.Is(err, unix.EPERM) || ran {
		t.Fatalf("In(own netns) = %v, ran=%v; want EPERM and fn not run", err, ran)
	}
}

// TestNewReturnsNoneWhenCreateIsRefused returns the refused unshare and no
// open handle.
func TestNewReturnsNoneWhenCreateIsRefused(t *testing.T) {
	skipAsRoot(t)
	h, err := New(t.Context())
	if !errors.Is(err, unix.EPERM) || h.IsOpen() {
		t.Fatalf("New() = %v, %v; want EPERM and a closed handle", h, err)
	}
	if !h.Equal(netns.None()) {
		t.Fatalf("New() handle = %v; want netns.None()", h)
	}
}

// withNoFreeDescriptor runs f with a soft RLIMIT_NOFILE at the lowest free
// descriptor, so every open inside f fails with EMFILE.
func withNoFreeDescriptor(t *testing.T, f func()) {
	t.Helper()
	var limit unix.Rlimit
	if err := unix.Getrlimit(unix.RLIMIT_NOFILE, &limit); err != nil {
		t.Fatal(err)
	}
	probe, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	lowest := uint64(probe.Fd())
	_ = probe.Close()
	if err := unix.Setrlimit(unix.RLIMIT_NOFILE, &unix.Rlimit{Cur: lowest, Max: limit.Max}); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = unix.Setrlimit(unix.RLIMIT_NOFILE, &limit) }()
	f()
}

// TestOnLockedThreadFailsWithoutCurrentNamespace returns the failed open of the
// thread's namespace without running enter or fn.
func TestOnLockedThreadFailsWithoutCurrentNamespace(t *testing.T) {
	ran := false
	var err error
	withNoFreeDescriptor(t, func() {
		err = onLockedThread(
			func() error { ran = true; return nil },
			func() error { ran = true; return nil },
		)
	})
	if !errors.Is(err, unix.EMFILE) || ran {
		t.Fatalf("onLockedThread = %v, ran=%v; want EMFILE and nothing run", err, ran)
	}
}

// TestOnLockedThread checks which errors reach the caller and whether fn
// runs. Without CAP_SYS_ADMIN the restoring setns is refused.
func TestOnLockedThread(t *testing.T) {
	skipAsRoot(t)
	enterErr := errors.New("enter failed")
	fnErr := errors.New("fn failed")
	tests := []struct {
		name     string
		enter    error
		fn       error
		wantRun  bool
		wantErrs []error
		notErrs  []error
	}{
		{
			name:     "failed enter returns its error and skips fn",
			enter:    enterErr,
			wantErrs: []error{enterErr},
			notErrs:  []error{unix.EPERM},
		},
		{
			name:     "failed restore is joined to fn's error",
			fn:       fnErr,
			wantRun:  true,
			wantErrs: []error{fnErr, unix.EPERM},
		},
		{
			name:     "failed restore is reported when fn succeeds",
			wantRun:  true,
			wantErrs: []error{unix.EPERM},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ran := false
			err := onLockedThread(
				func() error { return tc.enter },
				func() error { ran = true; return tc.fn },
			)
			if ran != tc.wantRun {
				t.Fatalf("fn ran = %v; want %v", ran, tc.wantRun)
			}
			for _, want := range tc.wantErrs {
				if !errors.Is(err, want) {
					t.Errorf("onLockedThread = %v; want it to wrap %v", err, want)
				}
			}
			for _, unwanted := range tc.notErrs {
				if errors.Is(err, unwanted) {
					t.Errorf("onLockedThread = %v; want it not to wrap %v", err, unwanted)
				}
			}
		})
	}
}

// TestOpenCurrent opens the calling thread's namespace into the handle, and
// leaves the handle alone when the open fails with EMFILE.
func TestOpenCurrent(t *testing.T) {
	h := netns.None()
	if err := openCurrent(&h)(); err != nil || !h.IsOpen() {
		t.Fatalf("openCurrent() = %v, handle %v; want an open handle", err, h)
	}
	_ = h.Close()

	failed := netns.None()
	withNoFreeDescriptor(t, func() {
		if err := openCurrent(&failed)(); !errors.Is(err, unix.EMFILE) {
			t.Errorf("openCurrent() with no free descriptor = %v; want EMFILE", err)
		}
	})
	if !failed.Equal(netns.None()) {
		t.Fatalf("handle after a failed open = %v; want netns.None()", failed)
	}
}
