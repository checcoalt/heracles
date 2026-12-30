//go:build integration

package socketcan

import (
	"net"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	nl "github.com/vishvananda/netlink"
	"github.com/vishvananda/netns"
	"golang.org/x/sys/unix"
)

// TestCreateOpenRemoveIntegration creates a vcan interface in a named netns,
// checks a child process would not inherit a socket on it, round-trips a frame
// between two CAN_RAW sockets through vcan loopback, and removes it. Needs root
// and the vcan module; teardown is deferred.
func TestCreateOpenRemoveIntegration(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("socketcan integration test needs root")
	}

	// Namespace switches must not leak to other goroutines.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	orig, err := netns.Get()
	if err != nil {
		t.Fatalf("get current netns: %v", err)
	}
	defer func() { _ = netns.Set(orig); _ = orig.Close() }()

	const nsName = "heracles-it-can"
	// Clean any leftovers from an interrupted run.
	_ = netns.DeleteNamed(nsName)

	h, err := netns.NewNamed(nsName)
	if err != nil {
		t.Fatalf("create netns %s: %v", nsName, err)
	}
	defer func() { _ = netns.DeleteNamed(nsName) }()
	_ = h.Close()

	// NewNamed switched this thread into the new netns; return to the host
	// namespace so CreateInterface enters it deliberately, the same way a real
	// caller (which never runs inside the target netns already) would.
	if err := netns.Set(orig); err != nil {
		t.Fatalf("restore netns: %v", err)
	}

	netnsPath := filepath.Join("/run/netns", nsName)
	const iface = "vcan0"

	c := &Client{}
	if err := c.CreateInterface(t.Context(), netnsPath, iface); err != nil {
		t.Skipf("create vcan interface (is the vcan module loaded?): %v", err)
	}
	defer func() { _ = c.RemoveInterface(t.Context(), netnsPath, iface) }()

	nsHandle, err := netns.GetFromName(nsName)
	if err != nil {
		t.Fatalf("get netns handle: %v", err)
	}
	defer func() { _ = nsHandle.Close() }()
	nh, err := nl.NewHandleAt(nsHandle)
	if err != nil {
		t.Fatalf("handle at netns: %v", err)
	}
	defer nh.Close()

	link, err := nh.LinkByName(iface)
	if err != nil {
		t.Fatalf("%s not found after CreateInterface: %v", iface, err)
	}
	if link.Attrs().Flags&net.FlagUp == 0 {
		t.Error("vcan0 is not up after CreateInterface")
	}

	conn, err := c.OpenSocket(t.Context(), netnsPath, iface)
	if err != nil {
		t.Fatalf("OpenSocket() = %v", err)
	}
	defer func() { _ = conn.Close() }()
	if raw, err := conn.(*socketConn).f.SyscallConn(); err != nil {
		t.Fatalf("SyscallConn() = %v", err)
	} else if err := raw.Control(func(fd uintptr) {
		if flags, err := unix.FcntlInt(fd, unix.F_GETFD, 0); err != nil || flags&unix.FD_CLOEXEC == 0 {
			t.Errorf("descriptor flags = %#x, %v, want close-on-exec: a child process would inherit the socket", flags, err)
		}
	}); err != nil {
		t.Fatalf("Control() = %v", err)
	}
	// The reader must be bound before the write: vcan delivers a frame only
	// to sockets that exist when it is sent.
	reader, err := c.OpenSocket(t.Context(), netnsPath, iface)
	if err != nil {
		t.Fatalf("OpenSocket() reader = %v", err)
	}
	defer func() { _ = reader.Close() }()

	// struct can_frame: can_id (4 bytes, little-endian) | dlc (1 byte) | 3
	// bytes padding | 8 bytes data.
	var want [FrameSize]byte
	want[0], want[1], want[2], want[3] = 0x23, 0x01, 0x00, 0x00 // can_id = 0x123
	want[4] = 1                                                 // dlc = 1
	want[8] = 0xAB                                              // data[0]

	if err := conn.WriteFrame(want); err != nil {
		t.Fatalf("WriteFrame() = %v", err)
	}

	type readResult struct {
		frame [FrameSize]byte
		err   error
	}
	done := make(chan readResult, 1)
	go func() {
		frame, err := reader.ReadFrame()
		done <- readResult{frame, err}
	}()

	select {
	case r := <-done:
		if r.err != nil {
			t.Fatalf("ReadFrame() = %v", r.err)
		}
		if r.frame != want {
			t.Fatalf("ReadFrame() = %v, want %v (vcan loopback of the frame the other socket wrote)", r.frame, want)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ReadFrame() did not return the vcan loopback frame within 2s")
	}

	if err := conn.Close(); err != nil {
		t.Fatalf("Close() = %v", err)
	}
	if err := reader.Close(); err != nil {
		t.Fatalf("Close() reader = %v", err)
	}

	if err := c.RemoveInterface(t.Context(), netnsPath, iface); err != nil {
		t.Fatalf("RemoveInterface() = %v", err)
	}
	if _, err := nh.LinkByName(iface); err == nil {
		t.Error("vcan0 still present after RemoveInterface")
	}
	if err := c.RemoveInterface(t.Context(), netnsPath, iface); err != nil {
		t.Fatalf("repeated RemoveInterface() = %v", err)
	}
}

// TestOpenErrorsIntegration checks OpenSocket fails on a missing interface
// and leaves the caller's namespace intact; client_test.go covers a missing
// namespace without root.
func TestOpenErrorsIntegration(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("socketcan integration test needs root")
	}
	before, err := netns.Get()
	if err != nil {
		t.Fatalf("get current netns: %v", err)
	}
	defer func() { _ = before.Close() }()

	c := &Client{}
	if _, err := c.OpenSocket(t.Context(), "/proc/self/ns/net", "heracles-missing0"); err == nil {
		t.Error("OpenSocket accepted a missing interface")
	}

	after, err := netns.Get()
	if err != nil {
		t.Fatalf("get current netns: %v", err)
	}
	defer func() { _ = after.Close() }()
	if !after.Equal(before) {
		t.Fatal("caller's namespace changed")
	}
}
