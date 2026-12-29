package nsthread

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// skipAsRoot skips a test that relies on lacking root's capabilities.
func skipAsRoot(t *testing.T) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root holds every capability")
	}
}

// deniedFile returns a file whose open is refused with EACCES, as a namespace
// is while its container starts under AppArmor.
func deniedFile(t *testing.T) string {
	t.Helper()
	skipAsRoot(t)
	path := filepath.Join(t.TempDir(), "net")
	if err := os.WriteFile(path, nil, 0); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestOpenWaitsForRefusedNamespace opens a namespace whose access is refused
// at first and granted shortly after.
func TestOpenWaitsForRefusedNamespace(t *testing.T) {
	path := deniedFile(t)
	granted := time.AfterFunc(5*openRetry, func() { _ = os.Chmod(path, 0o600) })
	defer granted.Stop()
	ns, err := Open(t.Context(), path)
	if err != nil {
		t.Fatalf("Open(refused, then granted) = %v; want a handle", err)
	}
	_ = ns.Close()
}

// TestOpenReportsLastingRefusal returns the refusal once the wait is over.
func TestOpenReportsLastingRefusal(t *testing.T) {
	path := deniedFile(t)
	start := time.Now()
	if _, err := Open(t.Context(), path); !errors.Is(err, unix.EACCES) {
		t.Fatalf("Open(refused) = %v; want EACCES", err)
	}
	if waited := time.Since(start); waited < openPatience {
		t.Errorf("Open(refused) gave up after %v; want %v", waited, openPatience)
	}
}

// TestOpenStopsWithItsContext does not wait once ctx has ended.
func TestOpenStopsWithItsContext(t *testing.T) {
	path := deniedFile(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	start := time.Now()
	if _, err := Open(ctx, path); !errors.Is(err, unix.EACCES) {
		t.Fatalf("Open(refused, canceled) = %v; want EACCES", err)
	}
	if waited := time.Since(start); waited >= openPatience {
		t.Errorf("Open(refused, canceled) waited %v; want no wait", waited)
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
