//go:build integration

package canbus

import (
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/vishvananda/netns"

	"heracles/backend/adapters/socketcan"
	"heracles/backend/schema"
)

// createNetns creates a named network namespace, deleted on cleanup, and returns its
// path. The calling thread stays in its own.
func createNetns(t *testing.T, name string) string {
	t.Helper()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	orig, err := netns.Get()
	if err != nil {
		t.Fatalf("get current netns: %v", err)
	}
	defer func() { _ = netns.Set(orig); _ = orig.Close() }()
	_ = netns.DeleteNamed(name) // leftovers from an interrupted run
	h, err := netns.NewNamed(name)
	if err != nil {
		t.Fatalf("create netns %s: %v", name, err)
	}
	_ = h.Close()
	t.Cleanup(func() { _ = netns.DeleteNamed(name) })
	return filepath.Join("/run/netns", name)
}

// openApp opens the socket of a node's own program on the first bus's interface, closed
// on cleanup.
func openApp(t *testing.T, netnsPath string) socketcan.Conn {
	t.Helper()
	conn, err := (&socketcan.Client{}).OpenSocket(t.Context(), netnsPath, schema.CANIface(0))
	if err != nil {
		t.Fatalf("open the program's socket in %s: %v", netnsPath, err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

// numbered is a data frame with identifier id that carries n.
func numbered(id, n uint32) (frame [FrameSize]byte) {
	binary.NativeEndian.PutUint32(frame[0:4], id)
	frame[4] = 4
	binary.NativeEndian.PutUint32(frame[8:12], n)
	return frame
}

// listen sends the numbers of the frames with identifier id that conn reads on the
// returned channel, which it closes when a read fails.
func listen(conn socketcan.Conn, id uint32) <-chan uint32 {
	out := make(chan uint32, 1<<16)
	go func() {
		defer close(out)
		for {
			frame, err := conn.ReadFrame()
			if err != nil {
				return
			}
			if binary.NativeEndian.Uint32(frame[0:4]) == id {
				out <- binary.NativeEndian.Uint32(frame[8:12])
			}
		}
	}()
	return out
}

// expectOne waits for a number on heard.
func expectOne(t *testing.T, heard <-chan uint32, what string) {
	t.Helper()
	select {
	case _, open := <-heard:
		if open {
			return
		}
	case <-time.After(2 * time.Second):
	}
	t.Fatalf("%s: no frame arrived", what)
}

// TestMembersKeepTheirSocketsWhileAnotherLeavesAndJoins checks two members exchange
// frames on the sockets they opened at the deploy, none lost, none doubled and in order,
// while a third leaves the bus and joins it again from a new namespace, over and over;
// and that the third is heard and hears again each time.
func TestMembersKeepTheirSocketsWhileAnotherLeavesAndJoins(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("CAN bus integration test needs root")
	}
	const idA, idB, idC, rounds = 0x100, 0x101, 0x102, 10
	const every = 500 * time.Microsecond
	running := map[string]string{"a": createNetns(t, "heracles-it-can-a"), "b": createNetns(t, "heracles-it-can-b"), "c": createNetns(t, "heracles-it-can-c")}
	buses := []schema.Bus{{Name: "can0", Kind: schema.BusKindCAN, Members: []string{"c", "a", "b"}}}
	mgr := NewManager(&socketcan.Client{}, buses, nil)
	// Queues no stall of the host can fill, so a frame that is missing was lost by the bus
	mgr.txQueueFrames = 1 << 16
	t.Cleanup(func() { _ = mgr.Teardown(context.Background()) })
	if err := faultErr(mgr.Attach(t.Context(), running, discard)); err != nil {
		t.Fatalf("Attach: %v", err)
	}
	a, b := openApp(t, running["a"]), openApp(t, running["b"])
	atA, atB, cAtB := listen(a, idB), listen(b, idA), listen(openApp(t, running["b"]), idC)

	// a and b send a numbered frame each until c has come and gone enough
	stop, sent := make(chan struct{}), make(chan uint32)
	go func() {
		n := uint32(0)
		defer func() { sent <- n }()
		for tick := time.NewTicker(every); ; n++ {
			select {
			case <-stop:
				tick.Stop()
				return
			case <-tick.C:
			}
			if a.WriteFrame(numbered(idA, n)) != nil || b.WriteFrame(numbered(idB, n)) != nil {
				return
			}
		}
	}()
	for range rounds {
		if err := faultErr(mgr.DetachNode(t.Context(), "c", nil)); err != nil {
			t.Fatalf("DetachNode: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
		running["c"] = createNetns(t, "heracles-it-can-c")
		if err := faultErr(mgr.Attach(t.Context(), running, discard)); err != nil {
			t.Fatalf("Attach: %v", err)
		}
		c := openApp(t, running["c"])
		expectOne(t, listen(c, idA), "a to c")
		if err := c.WriteFrame(numbered(idC, 0)); err != nil {
			t.Fatalf("send from c: %v", err)
		}
		expectOne(t, cAtB, "c to b")
	}
	close(stop)
	total := <-sent
	time.Sleep(50 * time.Millisecond)
	_, _ = a.Close(), b.Close()

	var want []uint32
	for n := range total {
		want = append(want, n)
	}
	for name, at := range map[string]<-chan uint32{"a": atA, "b": atB} {
		var got []uint32
		for n := range at {
			got = append(got, n)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s received %d frames, want the %d sent, in order", name, len(got), total)
		}
	}
}
