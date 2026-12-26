package observer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"sync"

	"heracles/backend/domain/capture"
	"heracles/backend/schema"

	"github.com/gopacket/gopacket"
	"github.com/gopacket/gopacket/layers"
	"github.com/gopacket/gopacket/pcapgo"
)

// Layout of the packet captures inside a run: pcap/<node>/<iface>-N.pcap.
const (
	pcapDir = "pcap"
	pcapExt = ".pcap"
)

// pcapHeader is the global header every pcap chunk starts with:
// nanosecond timestamps, Ethernet frames, capture.SnapLen.
var pcapHeader = func() []byte {
	var buf bytes.Buffer
	// Writing to a bytes.Buffer cannot fail
	_ = pcapgo.NewWriterNanos(&buf).WriteFileHeader(capture.SnapLen, layers.LinkTypeEthernet)
	return buf.Bytes()
}()

// Captures is the set of packet captures of one run: one pcap stream per
// link endpoint, which goes on when the endpoint is cabled again.
type Captures struct {
	run    *Run
	opener capture.Opener
	tell   func(string)

	mu      sync.Mutex
	streams map[string]*stream
	wg      sync.WaitGroup
}

// stream is one endpoint's pcap and the source writing into it.
type stream struct {
	w *chunkWriter
	// source is the capture of the endpoint's cable; live counts the recording
	// goroutines still writing to w, including that of a source it replaced.
	source capture.Source
	live   int
	// ended closes when the last of them is done.
	ended chan struct{}
}

// NewCaptures returns an empty capture set recording into run through
// opener; tell reports a capture that could not start or broke off, and the frames
// that are missing.
func NewCaptures(run *Run, opener capture.Opener, tell func(string)) *Captures {
	return &Captures{run: run, opener: opener, tell: tell, streams: map[string]*stream{}}
}

// Start opens the capture of every target, the end of a cable, and records it until
// StopLinks or Stop, or until the endpoint gets another cable. A target that cannot be
// opened is reported and skipped. ctx carries the logger the sources trace through.
func (c *Captures) Start(ctx context.Context, targets []capture.Target) {
	for _, t := range targets {
		src, err := c.opener.Open(ctx, t.Netns, t.Iface, t.Tap)
		if err != nil {
			c.tell(fmt.Sprintf("%s/%s cannot be captured: %v", t.Node, t.Iface, err))
			continue
		}
		key, st := c.attach(t, src)
		c.wg.Go(func() {
			c.record(t, src, st)
			c.tellDropped(t, src)
			c.release(key, st)
		})
	}
}

// attach makes src the source of t's stream, creating the stream when the
// endpoint has none, and returns the stream and its key.
func (c *Captures) attach(t capture.Target, src capture.Source) (string, *stream) {
	key := t.Node + "/" + t.Iface
	c.mu.Lock()
	defer c.mu.Unlock()
	st, ok := c.streams[key]
	if !ok {
		st = &stream{w: c.run.newChunkWriter(pcapDir+"/"+t.Node, t.Iface, pcapExt, pcapHeader, c.tell), ended: make(chan struct{})}
		c.streams[key] = st
	}
	// A cable that could not be wired after its capture opened leaves one behind
	if st.source != nil {
		st.source.Stop()
	}
	st.source = src
	st.live++
	return key, st
}

// release ends one recording goroutine on st; the last one closes st's pcap
// and forgets the stream, so a later Start opens a new one.
func (c *Captures) release(key string, st *stream) {
	c.mu.Lock()
	defer c.mu.Unlock()
	st.live--
	if st.live > 0 {
		return
	}
	st.w.close()
	close(st.ended)
	if c.streams[key] == st {
		delete(c.streams, key)
	}
}

// tellDropped closes src and tells how many of t's frames the kernel discarded before
// they were read, if any.
func (c *Captures) tellDropped(t capture.Target, src capture.Source) {
	_ = src.Close()
	if n := src.Dropped(); n > 0 {
		c.tell(fmt.Sprintf("%d frames missing from the capture of %s/%s: they came faster than they could be recorded", n, t.Node, t.Iface))
	}
}

// record copies frames from src to st's pcap until src fails. A source that ends
// without being closed is reported.
func (c *Captures) record(t capture.Target, src capture.Source, st *stream) {
	var buf bytes.Buffer
	pw := pcapgo.NewWriterNanos(&buf)
	for {
		p, err := src.ReadPacket()
		if err != nil {
			if !errors.Is(err, os.ErrClosed) {
				c.tell(fmt.Sprintf("the capture of %s/%s ended: %v", t.Node, t.Iface, err))
			}
			return
		}
		// Encode the record whole, so a chunk never splits a frame
		buf.Reset()
		ci := gopacket.CaptureInfo{Timestamp: p.Timestamp, CaptureLength: len(p.Data), Length: p.Length}
		if err := pw.WritePacket(ci, p.Data); err != nil {
			c.tell(fmt.Sprintf("a frame of %s/%s cannot be encoded: %v", t.Node, t.Iface, err))
			continue
		}
		st.w.write(buf.Bytes())
	}
}

// StopLinks ends the captures of both ends of links and waits until what they received
// is written, so the observer holds no socket on a cable about to go away.
func (c *Captures) StopLinks(links []schema.Link) {
	c.mu.Lock()
	var streams []*stream
	for _, l := range links {
		for _, e := range []schema.Endpoint{l.A, l.B} {
			if st := c.streams[e.Node+"/"+e.Iface]; st != nil {
				streams = append(streams, st)
			}
		}
	}
	c.mu.Unlock()
	c.end(streams)
}

// Stop ends every capture and waits until what they received is written.
func (c *Captures) Stop() {
	c.mu.Lock()
	streams := slices.Collect(maps.Values(c.streams))
	c.mu.Unlock()
	c.end(streams)
	c.wg.Wait()
}

// end stops the sources of streams, all at once, and waits for their writers. A stopped
// source is closed by its recording goroutine, once it is read out.
func (c *Captures) end(streams []*stream) {
	c.mu.Lock()
	for _, st := range streams {
		st.source.Stop()
	}
	c.mu.Unlock()
	for _, st := range streams {
		<-st.ended
	}
}
