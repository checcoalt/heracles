//go:build integration

package ethernet

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"heracles/backend/adapters/netlink"
	"heracles/backend/adapters/packetcap"
	"heracles/backend/schema"
	"heracles/backend/schema/render"

	"github.com/vishvananda/netns"
	"golang.org/x/sys/unix"
)

// probeType is the EtherType of the tests' own frames, one for local experiments.
const probeType = 0x88b5

// namespaces makes a fresh network namespace per node, gone when the test ends, and
// returns their paths. It skips a test that is not root.
func namespaces(t *testing.T, nodes ...string) map[string]string {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("netlink integration test needs root")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	orig, err := netns.Get()
	if err != nil {
		t.Fatalf("get current netns: %v", err)
	}
	defer func() { _ = netns.Set(orig); _ = orig.Close() }()
	paths := map[string]string{}
	for _, n := range nodes {
		name := "heracles-probe-" + n
		_ = netns.DeleteNamed(name)
		ns, err := netns.NewNamed(name)
		if err != nil {
			t.Fatalf("create netns %s: %v", name, err)
		}
		_ = ns.Close()
		t.Cleanup(func() { _ = netns.DeleteNamed(name) })
		paths[n] = filepath.Join("/run/netns", name)
	}
	return paths
}

// rawSocket opens a packet socket that receives nothing in the namespace at path.
func rawSocket(t *testing.T, path string) int {
	t.Helper()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	orig, err := netns.Get()
	if err != nil {
		t.Fatalf("get current netns: %v", err)
	}
	defer func() { _ = netns.Set(orig); _ = orig.Close() }()
	ns, err := netns.GetFromPath(path)
	if err != nil {
		t.Fatalf("open netns: %v", err)
	}
	defer func() { _ = ns.Close() }()
	if err := netns.Set(ns); err != nil {
		t.Fatalf("enter netns: %v", err)
	}
	fd, err := unix.Socket(unix.AF_PACKET, unix.SOCK_RAW|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatalf("open packet socket: %v", err)
	}
	t.Cleanup(func() { _ = unix.Close(fd) })
	return fd
}

// probe is the broadcast frame numbered seq.
func probe(seq uint32) []byte {
	frame := append(bytes.Repeat([]byte{0xff}, 6), 0x02, 0, 0, 0, 0, 1, probeType>>8, probeType&0xff)
	return append(binary.BigEndian.AppendUint32(frame, seq), make([]byte, 46)...)
}

// probeSeq returns the number of a probe, and whether frame is one.
func probeSeq(frame []byte) (uint32, bool) {
	if len(frame) < 18 || binary.BigEndian.Uint16(frame[12:]) != probeType {
		return 0, false
	}
	return binary.BigEndian.Uint32(frame[14:]), true
}

// probesUntilClosed returns the numbers of the probes in src, in order, until it is closed.
func probesUntilClosed(src packetcap.Source) <-chan []uint32 {
	out := make(chan []uint32, 1)
	go func() {
		var seen []uint32
		for {
			p, err := src.ReadPacket()
			if err != nil {
				out <- seen
				return
			}
			if seq, ok := probeSeq(p.Data); ok {
				seen = append(seen, seq)
			}
		}
	}()
	return out
}

// captured attaches links between the nodes of ns and captures the end of the first link
// at its A endpoint.
func captured(t *testing.T, ns map[string]string, nodes []schema.Node, links []schema.Link) packetcap.Source {
	t.Helper()
	var src packetcap.Source
	m := NewManager(netlink.New(1000), links, nodes, nil, func(ctx context.Context, l schema.Link, netnsByNode map[string]string) {
		if l != links[0] {
			return
		}
		var err error
		if src, err = (packetcap.Client{}).Open(ctx, netnsByNode[l.A.Node], l.A.Iface, netlink.TapName(l.A.Iface)); err != nil {
			t.Fatalf("Open: %v", err)
		}
	})
	t.Cleanup(func() { _ = m.Teardown(context.WithoutCancel(t.Context())) })
	if err := faultErr(m.Attach(t.Context(), ns, discard)); err != nil {
		t.Fatalf("Attach: %v", err)
	}
	t.Cleanup(func() { _ = src.Close() })
	return src
}

// TestSwitchCaptureHoldsOnlyItsCableIntegration runs a switch's own script between two
// nodes, sends broadcasts from one, and finds each once in the capture of the port they
// leave from: the switch bridges its cables, not their taps. Needs root.
func TestSwitchCaptureHoldsOnlyItsCableIntegration(t *testing.T) {
	ns := namespaces(t, "sw", "left", "right")
	script := exec.CommandContext(t.Context(), "ip", "netns", "exec", filepath.Base(ns["sw"]), "sh", "-c", render.NetworkScript(&schema.NetworkDeviceConfig{Mode: schema.NetworkModeSwitch})) //nolint:gosec // G204: the script under test
	script.SysProcAttr = &unix.SysProcAttr{Setpgid: true}
	if err := script.Start(); err != nil {
		t.Fatalf("run the switch: %v", err)
	}
	t.Cleanup(func() { _ = unix.Kill(-script.Process.Pid, unix.SIGKILL); _ = script.Wait() })

	links := []schema.Link{
		{A: schema.Endpoint{Node: "sw", Iface: "eth2"}, B: schema.Endpoint{Node: "right", Iface: "eth1"}},
		{A: schema.Endpoint{Node: "sw", Iface: "eth1"}, B: schema.Endpoint{Node: "left", Iface: "eth1"}},
	}
	nodes := []schema.Node{
		{Name: "sw", Interfaces: []schema.Interface{{Name: "eth1"}, {Name: "eth2"}}},
		{Name: "left", Interfaces: []schema.Interface{{Name: "eth1"}}},
		{Name: "right", Interfaces: []schema.Interface{{Name: "eth1"}}},
	}
	src := captured(t, ns, nodes, links)

	// The loop enslaves every port of a tick; two more ticks would enslave the taps too
	h := handleIn(t, ns["sw"])
	enslaved := func(iface string) bool {
		l, err := h.LinkByName(iface)
		return err == nil && l.Attrs().MasterIndex != 0
	}
	for deadline := time.Now().Add(10 * time.Second); !enslaved("eth1") || !enslaved("eth2"); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the switch never bridged its ports")
		}
	}
	time.Sleep(2500 * time.Millisecond)

	seen := probesUntilClosed(src)
	fd := rawSocket(t, ns["left"])
	left, err := handleIn(t, ns["left"]).LinkByName("eth1")
	if err != nil {
		t.Fatal(err)
	}
	const sent = 10
	for i := range uint32(sent) {
		if err := unix.Sendto(fd, probe(i), 0, &unix.SockaddrLinklayer{Ifindex: left.Attrs().Index, Halen: 6}); err != nil {
			t.Fatalf("send: %v", err)
		}
	}
	time.Sleep(300 * time.Millisecond)
	_ = src.Close()
	got := <-seen
	if len(got) != sent {
		t.Fatalf("the switch's port has %d frames, want the %d that crossed its cable: %v", len(got), sent, got)
	}
}

// TestCaptureHoldsTheFirstFrameIntegration has a node send from the instant its cable
// lets it, among forty that are wired, until the capture stops, and finds in the capture
// every frame the kernel took, once. Needs root.
func TestCaptureHoldsTheFirstFrameIntegration(t *testing.T) {
	ns := namespaces(t, "a", "b")
	var links []schema.Link
	nodes := []schema.Node{{Name: "a"}, {Name: "b"}}
	for i := range 40 {
		iface := fmt.Sprintf("eth%d", i+1)
		links = append(links, schema.Link{A: schema.Endpoint{Node: "a", Iface: iface}, B: schema.Endpoint{Node: "b", Iface: iface}})
		for n := range nodes {
			nodes[n].Interfaces = append(nodes[n].Interfaces, schema.Interface{Name: iface})
		}
	}

	// Try all the time: the interface does not exist, then is down, then takes frames
	fd, h := rawSocket(t, ns["a"]), handleIn(t, ns["a"])
	stop, sent := make(chan struct{}), make(chan uint32, 1)
	go func() {
		var seq uint32
		index := 0
		for {
			select {
			case <-stop:
				sent <- seq
				return
			default:
			}
			if index == 0 {
				if l, err := h.LinkByName("eth1"); err == nil {
					index = l.Attrs().Index
				}
				continue
			}
			err := unix.Sendto(fd, probe(seq), 0, &unix.SockaddrLinklayer{Ifindex: index, Halen: 6})
			if err == nil {
				seq++
				time.Sleep(100 * time.Microsecond)
			} else if !errors.Is(err, unix.ENETDOWN) && !errors.Is(err, unix.ENOBUFS) {
				time.Sleep(time.Microsecond)
			}
		}
	}()
	src := captured(t, ns, nodes, links)
	seen := probesUntilClosed(src)
	time.Sleep(200 * time.Millisecond)
	close(stop)
	n := <-sent
	src.Stop()

	held := map[uint32]bool{}
	for _, seq := range <-seen {
		if held[seq] {
			t.Errorf("frame %d is captured twice", seq)
		}
		held[seq] = true
	}
	missing := 0
	for seq := range n {
		if !held[seq] {
			missing++
		}
	}
	t.Logf("%d frames sent from the first instant, %d missing", n, missing)
	if n == 0 || missing > 0 {
		t.Errorf("%d of %d frames are missing from the capture", missing, n)
	}
}
