package observer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"heracles/backend/domain/capture"
	"heracles/backend/schema"

	"github.com/gopacket/gopacket/layers"
	"github.com/gopacket/gopacket/pcapgo"
)

// errClosed is what a fake source returns once closed, as the port requires.
var errClosed = fmt.Errorf("source closed: %w", os.ErrClosed)

// failingSource fails its first read on its own, as a vanished interface does.
type failingSource struct{}

// ReadPacket fails without having been closed.
func (failingSource) ReadPacket() (capture.Packet, error) {
	return capture.Packet{}, errors.New("interface gone")
}

// Stop does nothing.
func (failingSource) Stop() {}

// Close does nothing.
func (failingSource) Close() error { return nil }

// Dropped reports no loss.
func (failingSource) Dropped() uint64 { return 0 }

// failingOpener hands out a failingSource for every capture.
type failingOpener struct{}

// Open returns a failingSource.
func (failingOpener) Open(context.Context, string, string, bool) (capture.Source, error) {
	return failingSource{}, nil
}

// TestCapturesWarnWhenSourceEnds reports a capture that ends without being
// closed, and stays quiet for one Stop closes.
func TestCapturesWarnWhenSourceEnds(t *testing.T) {
	r := openTestRun(t, 1<<20)
	var mu sync.Mutex
	var warnings []string
	c := NewCaptures(r, failingOpener{}, func(m string) { mu.Lock(); warnings = append(warnings, m); mu.Unlock() })
	c.Start(t.Context(), []capture.Target{{Node: "n", Iface: "eth0", Netns: "/ns"}})
	c.Stop()
	mu.Lock()
	defer mu.Unlock()
	if len(warnings) != 1 || !strings.Contains(warnings[0], "n/eth0 ended") {
		t.Fatalf("warnings = %q, want one naming the ended capture", warnings)
	}
}

// fakeSource yields its frames, then signals drained and blocks until
// closed. Only the capture goroutine reads it.
type fakeSource struct {
	frames  []capture.Packet
	closed  chan struct{}
	drained chan struct{}
	once    sync.Once
	dropped uint64
}

// newFakeSource returns a source yielding frames.
func newFakeSource(frames ...capture.Packet) *fakeSource {
	return &fakeSource{frames: frames, closed: make(chan struct{}), drained: make(chan struct{})}
}

// ReadPacket returns the next frame, or blocks until Close. Asking past the
// last frame means every frame was already handled.
func (f *fakeSource) ReadPacket() (capture.Packet, error) {
	if len(f.frames) > 0 {
		p := f.frames[0]
		f.frames = f.frames[1:]
		return p, nil
	}
	select {
	case <-f.drained:
	default:
		close(f.drained)
	}
	<-f.closed
	return capture.Packet{}, errClosed
}

// Stop unblocks ReadPacket.
func (f *fakeSource) Stop() { _ = f.Close() }

// Close unblocks ReadPacket.
func (f *fakeSource) Close() error {
	f.once.Do(func() { close(f.closed) })
	return nil
}

// Dropped returns the loss the test set.
func (f *fakeSource) Dropped() uint64 { return f.dropped }

// TestCapturesTellDroppedFrames tells the frames one endpoint lost, and says nothing of a
// whole capture.
func TestCapturesTellDroppedFrames(t *testing.T) {
	r := openTestRun(t, 1<<20)
	lossy := newFakeSource()
	lossy.dropped = 7
	var mu sync.Mutex
	var warnings []string
	c := NewCaptures(r, fakeOpener{"/a|eth1": lossy, "/b|eth1": newFakeSource()},
		func(m string) { mu.Lock(); warnings = append(warnings, m); mu.Unlock() })
	c.Start(t.Context(), []capture.Target{{Node: "plc", Iface: "eth1", Netns: "/a"}, {Node: "hmi", Iface: "eth1", Netns: "/b"}})
	c.Stop()
	mu.Lock()
	defer mu.Unlock()
	if len(warnings) != 1 || !strings.HasPrefix(warnings[0], "7 frames missing from the capture of plc/eth1") {
		t.Fatalf("told %q, want the loss of plc/eth1", warnings)
	}
}

// fakeOpener hands out one source per "netns|iface", suffixed "|in" for a
// reception-only capture, failing for the others.
type fakeOpener map[string]*fakeSource

// Open returns the source registered for netns, iface and inbound.
func (o fakeOpener) Open(_ context.Context, netns, iface string, inbound bool) (capture.Source, error) {
	key := netns + "|" + iface
	if inbound {
		key += "|in"
	}
	src, ok := o[key]
	if !ok {
		return nil, errors.New("no such interface")
	}
	return src, nil
}

// readPcap decodes every frame of one pcap file.
func readPcap(t *testing.T, path string) [][]byte {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	defer func() { _ = f.Close() }()
	r, err := pcapgo.NewReader(f)
	if err != nil {
		t.Fatalf("pcap header of %s: %v", path, err)
	}
	if r.LinkType() != layers.LinkTypeEthernet || r.Snaplen() != capture.SnapLen {
		t.Fatalf("pcap link type %v snaplen %d", r.LinkType(), r.Snaplen())
	}
	var frames [][]byte
	for {
		data, _, err := r.ReadPacketData()
		if err != nil {
			return frames
		}
		frames = append(frames, data)
	}
}

// TestCapturesRecordFrames checks every target's frames land in its node's
// pcap, a target that cannot be opened is reported and skipped, and Stop
// ends the captures.
func TestCapturesRecordFrames(t *testing.T) {
	r := openTestRun(t, 1<<20)
	ts := time.Date(2026, 10, 7, 12, 0, 0, 0, time.UTC)
	plc := newFakeSource(capture.Packet{Data: []byte{1, 2, 3}, Timestamp: ts, Length: 3}, capture.Packet{Data: []byte{4}, Timestamp: ts, Length: 60})
	opener := fakeOpener{"/ns/plc|eth0": plc}
	var warnings []string
	var mu sync.Mutex
	c := NewCaptures(r, opener, func(m string) { mu.Lock(); warnings = append(warnings, m); mu.Unlock() })

	c.Start(t.Context(), []capture.Target{{Node: "plc", Iface: "eth0", Netns: "/ns/plc"}, {Node: "gone", Iface: "eth0", Netns: "/ns/gone"}})
	// Wait for both frames to be written before stopping
	select {
	case <-plc.drained:
	case <-time.After(2 * time.Second):
		t.Fatal("the capture never drained its source")
	}
	c.Stop()
	path := filepath.Join(r.Dir, pcapDir, "plc", "eth0-000001.pcap")

	frames := readPcap(t, path)
	if len(frames) != 2 || string(frames[0]) != string([]byte{1, 2, 3}) || string(frames[1]) != string([]byte{4}) {
		t.Fatalf("frames = %v", frames)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(warnings) != 1 {
		t.Fatalf("warnings = %q, want one for the unopenable target", warnings)
	}
}

// waitDrained waits until each source has handed out every frame.
func waitDrained(t *testing.T, srcs ...*fakeSource) {
	t.Helper()
	for _, src := range srcs {
		select {
		case <-src.drained:
		case <-time.After(2 * time.Second):
			t.Fatal("a capture never drained its source")
		}
	}
}

// TestCapturesConditionedEndpoint checks a target with a tap is captured as
// its interface's reception plus its tap, both into the endpoint's one pcap.
func TestCapturesConditionedEndpoint(t *testing.T) {
	r := openTestRun(t, 1<<20)
	ts := time.Now()
	rx := newFakeSource(capture.Packet{Data: []byte{1}, Timestamp: ts, Length: 1})
	tx := newFakeSource(capture.Packet{Data: []byte{2}, Timestamp: ts, Length: 1}, capture.Packet{Data: []byte{3}, Timestamp: ts, Length: 1})
	opener := fakeOpener{"/ns|eth1|in": rx, "/ns|htx-1": tx}
	c := NewCaptures(r, opener, func(m string) { t.Errorf("unexpected warning: %s", m) })

	c.Start(t.Context(), []capture.Target{{Node: "rtu", Iface: "eth1", Netns: "/ns", Tap: "htx-1"}})
	waitDrained(t, rx, tx)
	c.Stop()

	// Both directions land in the endpoint's pcap, in whatever interleaving
	frames := readPcap(t, filepath.Join(r.Dir, pcapDir, "rtu", "eth1-000001.pcap"))
	seen := map[byte]bool{}
	for _, f := range frames {
		seen[f[0]] = true
	}
	if len(frames) != 3 || !seen[1] || !seen[2] || !seen[3] {
		t.Fatalf("frames = %v, want the received one and both transmitted", frames)
	}
}

// TestCapturesTapFailureKeepsNothingOpen checks a tap that cannot be opened
// skips the target with a warning, closing the reception it had opened.
func TestCapturesTapFailureKeepsNothingOpen(t *testing.T) {
	r := openTestRun(t, 1<<20)
	rx := newFakeSource()
	var warned bool
	c := NewCaptures(r, fakeOpener{"/ns|eth1|in": rx}, func(string) { warned = true })
	c.Start(t.Context(), []capture.Target{{Node: "rtu", Iface: "eth1", Netns: "/ns", Tap: "htx-1"}})
	select {
	case <-rx.closed:
	default:
		t.Fatal("the reception capture was left open")
	}
	c.Stop()
	if !warned {
		t.Fatal("the missing tap was not reported")
	}
}

// TestCapturesRestartKeepsStream checks starting an endpoint again, as a
// change of conditioning does, closes its old source and keeps writing the
// same pcap with the new ones.
func TestCapturesRestartKeepsStream(t *testing.T) {
	r := openTestRun(t, 1<<20)
	ts := time.Now()
	before := newFakeSource(capture.Packet{Data: []byte{1}, Timestamp: ts, Length: 1})
	rx := newFakeSource(capture.Packet{Data: []byte{2}, Timestamp: ts, Length: 1})
	tx := newFakeSource(capture.Packet{Data: []byte{3}, Timestamp: ts, Length: 1})
	opener := fakeOpener{"/ns|eth1": before, "/ns|eth1|in": rx, "/ns|htx-1": tx}
	c := NewCaptures(r, opener, func(m string) { t.Errorf("unexpected warning: %s", m) })

	// Clean at first, then conditioned
	c.Start(t.Context(), []capture.Target{{Node: "rtu", Iface: "eth1", Netns: "/ns"}})
	waitDrained(t, before)
	c.Start(t.Context(), []capture.Target{{Node: "rtu", Iface: "eth1", Netns: "/ns", Tap: "htx-1"}})
	select {
	case <-before.closed:
	case <-time.After(2 * time.Second):
		t.Fatal("the replaced capture was not closed")
	}
	waitDrained(t, rx, tx)
	c.Stop()

	// One pcap holds the frames of both periods
	frames := readPcap(t, filepath.Join(r.Dir, pcapDir, "rtu", "eth1-000001.pcap"))
	if len(frames) != 3 || frames[0][0] != 1 {
		t.Fatalf("frames = %v, want the clean period's first, then both new ones", frames)
	}
	if _, err := os.Stat(filepath.Join(r.Dir, pcapDir, "rtu", "eth1-000002.pcap")); err == nil {
		t.Fatal("the restart opened a second chunk instead of continuing the stream")
	}
}

// TestCapturesSkipUnencodableFrame checks a frame whose captured length
// exceeds its wire length is reported and skipped, and the capture goes on.
func TestCapturesSkipUnencodableFrame(t *testing.T) {
	r := openTestRun(t, 1<<20)
	ts := time.Now()
	src := newFakeSource(capture.Packet{Data: []byte{1, 2}, Timestamp: ts, Length: 1}, capture.Packet{Data: []byte{3}, Timestamp: ts, Length: 1})
	var mu sync.Mutex
	var warnings []string
	c := NewCaptures(r, fakeOpener{"/ns|eth0": src}, func(m string) { mu.Lock(); warnings = append(warnings, m); mu.Unlock() })
	c.Start(t.Context(), []capture.Target{{Node: "n", Iface: "eth0", Netns: "/ns"}})
	waitDrained(t, src)
	c.Stop()
	frames := readPcap(t, filepath.Join(r.Dir, pcapDir, "n", "eth0-000001.pcap"))
	if len(frames) != 1 || frames[0][0] != 3 {
		t.Fatalf("frames = %v, want only the valid one", frames)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(warnings) != 1 || !strings.Contains(warnings[0], "a frame of n/eth0 cannot be encoded") {
		t.Fatalf("warnings = %q", warnings)
	}
}

// TestStopLinksEndsOnlyTheirCaptures checks StopLinks returns once the captures of a
// link's ends are written and closed, and leaves the others open.
func TestStopLinksEndsOnlyTheirCaptures(t *testing.T) {
	r := openTestRun(t, 1<<20)
	a := &slowSource{fakeSource: newFakeSource()}
	b := newFakeSource()
	c := NewCaptures(r, sourceOpener{"/a": a, "/b": b}, func(m string) { t.Errorf("told %q", m) })
	c.Start(t.Context(), []capture.Target{{Node: "a", Iface: "eth1", Netns: "/a"}, {Node: "b", Iface: "eth2", Netns: "/b"}})
	c.StopLinks([]schema.Link{{A: schema.Endpoint{Node: "ghost", Iface: "eth0"}, B: schema.Endpoint{Node: "a", Iface: "eth1"}}})
	if n := countPackets(t, filepath.Join(r.Dir, pcapDir, "a", "eth1-000001.pcap")); n != 1 {
		t.Fatalf("frames written when StopLinks returns = %d, want the one received", n)
	}
	select {
	case <-b.closed:
		t.Fatal("unrelated socket closed")
	default:
	}
	c.Stop()
}

// slowSource has one frame left when it is stopped, which takes a while to come.
type slowSource struct {
	*fakeSource
	given bool
}

// ReadPacket gives the last frame once the source is stopped, then its end.
func (s *slowSource) ReadPacket() (capture.Packet, error) {
	<-s.closed
	if s.given {
		return capture.Packet{}, errClosed
	}
	s.given = true
	time.Sleep(50 * time.Millisecond)
	return capture.Packet{Data: []byte{1}, Timestamp: at, Length: 1}, nil
}

// sourceOpener hands out one source per namespace.
type sourceOpener map[string]capture.Source

// Open returns the source of netns.
func (o sourceOpener) Open(_ context.Context, netns, _ string, _ bool) (capture.Source, error) {
	return o[netns], nil
}
