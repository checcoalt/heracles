package observer

import (
	"bytes"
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

// Close does nothing.
func (failingSource) Close() error { return nil }

// Dropped reports no loss.
func (failingSource) Dropped() uint64 { return 0 }

// failingOpener hands out a failingSource for every capture.
type failingOpener struct{}

// Open returns a failingSource.
func (failingOpener) Open(context.Context, string, string, string) (capture.Source, error) {
	return failingSource{}, nil
}

// TestCapturesWarnWhenSourceEnds reports a capture that ends without being
// closed, and stays quiet for one Stop closes.
func TestCapturesWarnWhenSourceEnds(t *testing.T) {
	r := openTestRun(t, Limits{ChunkBytes: 1 << 20, MaxRunBytes: 1 << 30})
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

// Close unblocks ReadPacket.
func (f *fakeSource) Close() error {
	f.once.Do(func() { close(f.closed) })
	return nil
}

// Dropped returns the loss the test set.
func (f *fakeSource) Dropped() uint64 { return f.dropped }

// TestCapturesNoteDroppedFrames records in run.json, and warns of, the frames
// one endpoint lost, and says nothing of a whole capture.
func TestCapturesNoteDroppedFrames(t *testing.T) {
	r := openTestRun(t, Limits{ChunkBytes: 1 << 20, MaxRunBytes: 1 << 30})
	lossy := newFakeSource()
	lossy.dropped = 7
	var mu sync.Mutex
	var warnings []string
	c := NewCaptures(r, fakeOpener{"/a|eth1": lossy, "/b|eth1": newFakeSource()},
		func(m string) { mu.Lock(); warnings = append(warnings, m); mu.Unlock() })
	c.Start(t.Context(), []capture.Target{{Node: "plc", Iface: "eth1", Netns: "/a"}, {Node: "hmi", Iface: "eth1", Netns: "/b"}})
	c.Stop()
	notes := mustReadRecord(t, r.Dir).Notes
	if len(notes) != 1 || !strings.HasPrefix(notes[0], "7 frames missing from the capture of plc/eth1") {
		t.Fatalf("notes = %q, want one for plc/eth1", notes)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(warnings) != 1 || !strings.Contains(warnings[0], notes[0]) {
		t.Fatalf("warnings = %q, want the note", warnings)
	}
}

// fakeOpener hands out one source per "netns|iface", failing for the others.
type fakeOpener map[string]*fakeSource

// Open returns the source registered for netns and iface.
func (o fakeOpener) Open(_ context.Context, netns, iface, _ string) (capture.Source, error) {
	src, ok := o[netns+"|"+iface]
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
	r := openTestRun(t, Limits{ChunkBytes: 1 << 20, MaxRunBytes: 1 << 30})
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

// TestCapturesStopOnTruncation checks a capture stops quietly, closing its
// source, once the run's budget is spent.
func TestCapturesStopOnTruncation(t *testing.T) {
	r := openTestRun(t, Limits{ChunkBytes: 1 << 20, MaxRunBytes: int64(len(pcapHeader)) + 20})
	big := capture.Packet{Data: make([]byte, 64), Timestamp: time.Now(), Length: 64}
	src := newFakeSource(big)
	var warned bool
	c := NewCaptures(r, fakeOpener{"/ns|eth0": src}, func(string) { warned = true })
	c.Start(t.Context(), []capture.Target{{Node: "n", Iface: "eth0", Netns: "/ns"}})

	select {
	case <-src.closed:
	case <-time.After(2 * time.Second):
		t.Fatal("the capture did not close its source on truncation")
	}
	c.Stop()
	if warned {
		t.Fatal("truncation was reported as a warning")
	}
	if !mustReadRecord(t, r.Dir).Truncated {
		t.Fatal("run not marked truncated")
	}
}

// TestCapturesWarnOnWriteError checks a stream that cannot be written stops
// its capture with a warning.
func TestCapturesWarnOnWriteError(t *testing.T) {
	r := openTestRun(t, Limits{ChunkBytes: 1 << 20, MaxRunBytes: 1 << 30})
	if err := os.WriteFile(filepath.Join(r.Dir, pcapDir), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	src := newFakeSource(capture.Packet{Data: []byte{1}, Timestamp: time.Now(), Length: 1})
	var mu sync.Mutex
	var warnings []string
	c := NewCaptures(r, fakeOpener{"/ns|eth0": src}, func(m string) { mu.Lock(); warnings = append(warnings, m); mu.Unlock() })
	c.Start(t.Context(), []capture.Target{{Node: "n", Iface: "eth0", Netns: "/ns"}})
	select {
	case <-src.closed:
	case <-time.After(2 * time.Second):
		t.Fatal("the capture did not stop on a write error")
	}
	c.Stop()
	mu.Lock()
	defer mu.Unlock()
	if len(warnings) == 0 {
		t.Fatal("the write error was not reported")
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

// TestCapturesGoOnWithTheNextCable checks an endpoint cabled again, once the capture of
// its first cable is closed, keeps writing the same pcap.
func TestCapturesGoOnWithTheNextCable(t *testing.T) {
	r := openTestRun(t, Limits{ChunkBytes: 1 << 20, MaxRunBytes: 1 << 30})
	first := newFakeSource(capture.Packet{Data: []byte{1}, Timestamp: time.Now(), Length: 1})
	second := newFakeSource(capture.Packet{Data: []byte{2}, Timestamp: time.Now(), Length: 1})
	// Both ends, so the stream of rtu outlives its first source
	c := NewCaptures(r, fakeOpener{"/ns/1|eth1": first, "/ns/2|eth1": second}, func(m string) { t.Errorf("unexpected warning: %s", m) })
	link := schema.Link{A: schema.Endpoint{Node: "rtu", Iface: "eth1"}, B: schema.Endpoint{Node: "scada", Iface: "eth1"}}

	c.Start(t.Context(), []capture.Target{{Node: "rtu", Iface: "eth1", Netns: "/ns/1"}})
	waitDrained(t, first)
	c.StopLinks([]schema.Link{link})
	c.Start(t.Context(), []capture.Target{{Node: "rtu", Iface: "eth1", Netns: "/ns/2"}})
	waitDrained(t, second)
	c.Stop()

	var frames []byte
	chunks, err := filepath.Glob(filepath.Join(r.Dir, pcapDir, "rtu", "eth1-*.pcap"))
	if err != nil {
		t.Fatal(err)
	}
	for _, chunk := range chunks {
		for _, f := range readPcap(t, chunk) {
			frames = append(frames, f...)
		}
	}
	if !bytes.Equal(frames, []byte{1, 2}) {
		t.Fatalf("frames = %v in %v, want those of both cables in order", frames, chunks)
	}
}

// TestCapturesSkipUnencodableFrame checks a frame whose captured length
// exceeds its wire length is reported and skipped, and the capture goes on.
func TestCapturesSkipUnencodableFrame(t *testing.T) {
	r := openTestRun(t, Limits{ChunkBytes: 1 << 20, MaxRunBytes: 1 << 30})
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
	if len(warnings) != 1 || !strings.Contains(warnings[0], "encode frame of n/eth0") {
		t.Fatalf("warnings = %q", warnings)
	}
}

// TestStopLinksOnlyClosesTheirSockets checks StopLinks closes the sources of a link's
// captured ends and leaves the others open.
func TestStopLinksOnlyClosesTheirSockets(t *testing.T) {
	a := newFakeSource()
	b := newFakeSource()
	// Streams set up by hand: no recording goroutine runs
	c := &Captures{streams: map[string]*stream{"a/eth1": {source: a}, "b/eth2": {source: b}}}
	c.StopLinks([]schema.Link{{A: schema.Endpoint{Node: "ghost", Iface: "eth0"}, B: schema.Endpoint{Node: "a", Iface: "eth1"}}})
	select {
	case <-a.closed:
	default:
		t.Fatal("the link's socket left open")
	}
	select {
	case <-b.closed:
		t.Fatal("unrelated socket closed")
	default:
	}
	_ = b.Close()
}
