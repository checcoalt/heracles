package observer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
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
	warn   func(string)

	mu      sync.Mutex
	streams map[string]*stream
	wg      sync.WaitGroup
}

// stream is one endpoint's pcap and the source writing into it.
type stream struct {
	w *chunkWriter
	// source is the capture of the endpoint's cable, nil once closed; live counts the
	// recording goroutines still writing to w, including those of closed sources.
	source capture.Source
	live   int
}

// NewCaptures returns an empty capture set recording into run through
// opener; warn reports a capture that could not start or broke off.
func NewCaptures(run *Run, opener capture.Opener, warn func(string)) *Captures {
	return &Captures{run: run, opener: opener, warn: warn, streams: map[string]*stream{}}
}

// Start opens the capture of every target, the end of a new cable, and records it
// until StopLinks or Stop, or until the endpoint gets another cable. A target that cannot be opened is reported and
// skipped. ctx carries the logger the sources trace through.
func (c *Captures) Start(ctx context.Context, targets []capture.Target) {
	for _, t := range targets {
		src, err := c.opener.Open(ctx, t.Netns, t.Iface, t.Tap)
		if err != nil {
			c.warn(fmt.Sprintf("observer: cannot capture %s/%s: %v", t.Node, t.Iface, err))
			continue
		}
		key, st := c.attach(t, src)
		c.wg.Go(func() {
			c.record(t, src, st)
			c.noteDropped(ctx, t, src)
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
		st = &stream{w: c.run.newChunkWriter(pcapDir+"/"+t.Node, t.Iface, pcapExt, pcapHeader)}
		c.streams[key] = st
	}
	// A cable that could not be wired after its capture opened leaves one behind
	st.closeSource()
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
	if err := st.w.close(); err != nil {
		c.warn(err.Error())
	}
	if c.streams[key] == st {
		delete(c.streams, key)
	}
}

// noteDropped closes src and notes in run.json how many of t's frames the
// kernel discarded before they were read, if any.
func (c *Captures) noteDropped(ctx context.Context, t capture.Target, src capture.Source) {
	_ = src.Close()
	n := src.Dropped()
	if n == 0 {
		return
	}
	msg := fmt.Sprintf("%d frames missing from the capture of %s/%s: they came faster than they could be recorded", n, t.Node, t.Iface)
	c.warn("observer: " + msg)
	if err := c.run.Note(ctx, msg); err != nil {
		c.warn(err.Error())
	}
}

// record copies frames from src to st's pcap until src fails or the run's
// budget is spent. A source that ends without being closed is reported.
func (c *Captures) record(t capture.Target, src capture.Source, st *stream) {
	var buf bytes.Buffer
	pw := pcapgo.NewWriterNanos(&buf)
	for {
		p, err := src.ReadPacket()
		if err != nil {
			if !errors.Is(err, os.ErrClosed) {
				c.warn(fmt.Sprintf("observer: capture %s/%s ended: %v", t.Node, t.Iface, err))
			}
			return
		}
		// Encode the record whole, so a chunk never splits a frame
		buf.Reset()
		ci := gopacket.CaptureInfo{Timestamp: p.Timestamp, CaptureLength: len(p.Data), Length: p.Length}
		if err := pw.WritePacket(ci, p.Data); err != nil {
			c.warn(fmt.Sprintf("observer: encode frame of %s/%s: %v", t.Node, t.Iface, err))
			continue
		}
		if err := st.w.write(buf.Bytes()); err != nil {
			if !errors.Is(err, ErrTruncated) {
				c.warn(fmt.Sprintf("observer: capture %s/%s stopped: %v", t.Node, t.Iface, err))
			}
			return
		}
	}
}

// StopLinks closes the captures of both ends of links, so the observer holds no socket
// on a cable about to go away.
func (c *Captures) StopLinks(links []schema.Link) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, l := range links {
		for _, e := range []schema.Endpoint{l.A, l.B} {
			if st := c.streams[e.Node+"/"+e.Iface]; st != nil {
				st.closeSource()
			}
		}
	}
}

// Stop closes every capture and waits for its writer to finish.
func (c *Captures) Stop() {
	c.mu.Lock()
	for _, st := range c.streams {
		st.closeSource()
	}
	c.mu.Unlock()
	c.wg.Wait()
}

// closeSource closes st's source, if it has one; a close error leaves nothing to undo.
func (st *stream) closeSource() {
	if st.source != nil {
		_ = st.source.Close()
		st.source = nil
	}
}
