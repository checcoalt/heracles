// Package nsthread runs code on an OS thread switched into a network
// namespace, so the switch never leaks to other goroutines.
package nsthread

import (
	"context"
	"errors"
	"fmt"
	"runtime"

	"github.com/vishvananda/netns"
	"golang.org/x/sys/unix"

	"heracles/backend/logging"
)

// In runs fn on a dedicated OS thread switched into the network namespace at
// path, then switches the thread back. A restore failure is joined to fn's
// error; the caller must release anything fn created when the error is non-nil.
// It traces through the logger ctx carries.
func In(ctx context.Context, path string, fn func() error) error {
	logging.Trace(ctx, nil, "running in netns", "netns", path)
	target, err := netns.GetFromPath(path)
	if err != nil {
		return fmt.Errorf("open netns %q: %w", path, err)
	}
	defer func() { _ = target.Close() }()
	err = onLockedThread(func() error {
		if err := netns.Set(target); err != nil {
			return fmt.Errorf("enter netns %q: %w", path, err)
		}
		return nil
	}, fn)
	logging.Trace(ctx, nil, "left netns", "netns", path, "failed", err != nil)
	return err
}

// New creates an empty network namespace and returns a handle to it; no
// thread is left inside it. On error the handle is netns.None(). It traces
// through the logger ctx carries.
func New(ctx context.Context) (netns.NsHandle, error) {
	logging.Trace(ctx, nil, "creating netns")
	created := netns.None()
	// Unshare moves the thread only when it succeeds; the handle is opened
	// inside, so a failure to open it still switches the thread back.
	err := onLockedThread(func() error {
		if err := unix.Unshare(unix.CLONE_NEWNET); err != nil {
			return fmt.Errorf("create netns: %w", err)
		}
		return nil
	}, openCurrent(&created))

	// A handle opened before a failed restore is closed; closing None is a no-op
	if err != nil {
		_ = created.Close()
		logging.Trace(ctx, nil, "netns creation failed")
		return netns.None(), err
	}
	logging.Trace(ctx, nil, "netns created")
	return created, nil
}

// openCurrent returns a step that opens the calling thread's network
// namespace into h.
func openCurrent(h *netns.NsHandle) func() error {
	return func() error {
		current, err := netns.Get()
		if err != nil {
			return fmt.Errorf("open created netns: %w", err)
		}
		*h = current
		return nil
	}
}

// onLockedThread runs enter then fn on a fresh locked OS thread and switches
// the thread back to its original namespace. enter must leave the thread
// where it was when it fails. A thread that cannot be switched back stays
// locked, so it exits with its goroutine instead of returning to the
// scheduler. It returns enter's error, or fn's error joined to the restore
// failure.
func onLockedThread(enter, fn func() error) error {
	done := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		origin, err := netns.Get()
		if err != nil {
			runtime.UnlockOSThread()
			done <- fmt.Errorf("open current netns: %w", err)
			return
		}
		defer func() { _ = origin.Close() }()

		// A failed enter has not moved the thread, so it may return to the scheduler
		if err := enter(); err != nil {
			runtime.UnlockOSThread()
			done <- err
			return
		}

		// Run fn, then switch back; a thread that stays switched is never unlocked
		fnErr := fn()
		if err := netns.Set(origin); err != nil {
			done <- errors.Join(fnErr, fmt.Errorf("restore netns: %w", err))
			return
		}
		runtime.UnlockOSThread()
		done <- fnErr
	}()
	return <-done
}
