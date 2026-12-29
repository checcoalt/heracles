// Package nsthread opens network namespaces and runs code on an OS thread
// switched into one, so the switch never leaks to other goroutines.
package nsthread

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"time"

	"github.com/vishvananda/netns"
	"golang.org/x/sys/unix"

	"heracles/backend/logging"
)

// How long Open waits for a refused namespace, and how often it tries.
const (
	openPatience = time.Second
	openRetry    = 10 * time.Millisecond
)

// Open opens the network namespace at path; the caller closes it. AppArmor
// refuses the namespace of a container until its first process runs under the
// container's profile, so a refused open is retried for openPatience or until
// ctx ends, and then its error is returned.
func Open(ctx context.Context, path string) (netns.NsHandle, error) {
	ctx, cancel := context.WithTimeout(ctx, openPatience)
	defer cancel()
	for {
		ns, err := netns.GetFromPath(path)
		if err == nil {
			return ns, nil
		}
		if !errors.Is(err, unix.EACCES) || ctx.Err() != nil {
			return netns.None(), fmt.Errorf("open netns %q: %w", path, err)
		}
		logging.Trace(ctx, nil, "netns refused, trying again", "netns", path)
		select {
		case <-ctx.Done():
		case <-time.After(openRetry):
		}
	}
}

// In runs fn on a dedicated OS thread switched into the network namespace at
// path, then switches the thread back. A restore failure is joined to fn's
// error; the caller must release anything fn created when the error is non-nil.
// It traces through the logger ctx carries.
func In(ctx context.Context, path string, fn func() error) error {
	logging.Trace(ctx, nil, "running in netns", "netns", path)
	target, err := Open(ctx, path)
	if err != nil {
		return err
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
