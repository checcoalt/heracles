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
// link endpoint, fed by one source, or by two when the endpoint is
// conditioned (its reception, and its tap for what it transmits).
type Captures struct {
	run    *Run
	opener capture.Opener
	warn   func(string)

	mu      sync.Mutex
	streams map[string]*stream
	wg      sync.WaitGroup
}

// stream is one endpoint's pcap and the sources writing into it.
type stream struct {
	w *chunkWriter
	// sources are the captures feeding w now; live counts the recording
	// goroutines still writing to w, including sources already replaced.
	sources []capture.Source
	live    int
}

// NewCaptures returns an empty capture set recording into run through
// opener; warn reports a capture that could not start or broke off.
func NewCaptures(run *Run, opener capture.Opener, warn func(string)) *Captures {
	return &Captures{run: run, opener: opener, warn: warn, streams: map[string]*stream{}}
}

// Start opens the captures of every target and records them until Stop. An
// endpoint already captured keeps its stream: the new sources start before
// the old ones close, so a change of conditioning loses no frame. A target
// that cannot be opened is reported and skipped. ctx carries the logger the
// sources trace through.
func (c *Captures) Start(ctx context.Context, targets []capture.Target) {
	for _, t := range targets {
		srcs, err := c.open(ctx, t)
		if err != nil {
			c.warn(fmt.Sprintf("observer: cannot capture %s/%s: %v", t.Node, t.Iface, err))
			continue
		}
		key, st, old := c.attach(t, srcs)
		// Record the new sources, then retire the old ones
		for _, src := range srcs {
			c.wg.Add(1)
			go func(src capture.Source) {
				defer c.wg.Done()
				c.record(t, src, st)
				c.noteDropped(ctx, t, src)
				c.release(key, st)
			}(src)
		}
		closeAll(old)
	}
}

// attach makes srcs the sources of t's stream, creating the stream when the
// endpoint has none, and returns the stream's key, the stream and the
// sources it had before.
func (c *Captures) attach(t capture.Target, srcs []capture.Source) (string, *stream, []capture.Source) {
	key := t.Node + "/" + t.Iface
	c.mu.Lock()
	defer c.mu.Unlock()
	st, ok := c.streams[key]
	if !ok {
		st = &stream{w: c.run.newChunkWriter(pcapDir+"/"+t.Node, t.Iface, pcapExt, pcapHeader)}
		c.streams[key] = st
	}
	old := st.sources
	st.sources = srcs
	st.live += len(srcs)
	return key, st, old
}

// open opens t's sources: the whole interface, or, when t names a tap, the
// interface's reception and the tap's every frame.
func (c *Captures) open(ctx context.Context, t capture.Target) ([]capture.Source, error) {
	if t.Tap == "" {
		src, err := c.opener.Open(ctx, t.Netns, t.Iface, false)
		if err != nil {
			return nil, err
		}
		return []capture.Source{src}, nil
	}
	in, err := c.opener.Open(ctx, t.Netns, t.Iface, true)
	if err != nil {
		return nil, err
	}
	out, err := c.opener.Open(ctx, t.Netns, t.Tap, false)
	if err != nil {
		_ = in.Close()
		return nil, fmt.Errorf("tap %s: %w", t.Tap, err)
	}
	return []capture.Source{in, out}, nil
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

// StopLinks closes the sources of both ends of links, so the observer holds no socket
// on a cable about to go away.
func (c *Captures) StopLinks(links []schema.Link) {
	c.mu.Lock()
	var sources []capture.Source
	for _, l := range links {
		for _, e := range []schema.Endpoint{l.A, l.B} {
			if st := c.streams[e.Node+"/"+e.Iface]; st != nil {
				sources = append(sources, st.sources...)
				st.sources = nil
			}
		}
	}
	c.mu.Unlock()
	closeAll(sources)
}

// Stop closes every capture and waits for its writer to finish.
func (c *Captures) Stop() {
	c.mu.Lock()
	var sources []capture.Source
	for _, st := range c.streams {
		sources = append(sources, st.sources...)
	}
	c.mu.Unlock()
	closeAll(sources)
	c.wg.Wait()
}

// closeAll closes every source; a close error leaves nothing to undo.
func closeAll(sources []capture.Source) {
	for _, src := range sources {
		_ = src.Close()
	}
}
