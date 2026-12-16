package observer

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net/url"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gopacket/gopacket"
	"github.com/gopacket/gopacket/layers"
	"github.com/gopacket/gopacket/pcapgo"

	"heracles/backend/domain/medium/canbus"
)

// canDir is where a run keeps its CAN buses: can/<bus>/<sender>-N.pcap, the
// frames each member sent.
const canDir = "can"

// canLinkType is pcap's LINKTYPE_CAN_SOCKETCAN: a struct can_frame with the
// identifier in network byte order.
const canLinkType = layers.LinkType(227)

// canHeader is the global header every CAN pcap chunk starts with.
var canHeader = func() []byte {
	var buf bytes.Buffer
	// Writing to a bytes.Buffer cannot fail
	_ = pcapgo.NewWriterNanos(&buf).WriteFileHeader(canbus.FrameSize, canLinkType)
	return buf.Bytes()
}()

// mediaRecord is one encoded pcap record bound for the stream name under
// the run's subdirectory dir.
type mediaRecord struct {
	dir, name string
	data      []byte
}

// MediaRecorder records the frames the CAN buses carry into a run without
// ever blocking the buses: records go through a bounded queue to one writer
// goroutine, and a record arriving at a full queue is dropped and counted.
type MediaRecorder struct {
	run   *Run
	warn  func(string)
	queue chan mediaRecord
	done  chan struct{}

	dropped atomic.Int64
	// mu guards closed against a send racing Close.
	mu     sync.RWMutex
	closed bool
}

// NewMediaRecorder starts recording into run through a queue of queueLen
// records; warn reports a stream that could not be written.
func NewMediaRecorder(run *Run, queueLen int, warn func(string)) *MediaRecorder {
	m := &MediaRecorder{run: run, warn: warn, queue: make(chan mediaRecord, queueLen), done: make(chan struct{})}
	go m.write()
	return m
}

// CANFrame records one frame a CAN bus carried at at, under the bus and its
// sender, as a pcap record in can/<bus>/<sender>-N.pcap.
func (m *MediaRecorder) CANFrame(bus, sender string, at time.Time, frame [canbus.FrameSize]byte) {
	// The socket hands the identifier in host order; the link type wants it big-endian
	out := frame
	binary.BigEndian.PutUint32(out[:4], binary.NativeEndian.Uint32(frame[:4]))
	var buf bytes.Buffer
	ci := gopacket.CaptureInfo{Timestamp: at, CaptureLength: len(out), Length: len(out)}
	// Lengths match the data and a bytes.Buffer never fails: no error is possible
	_ = pcapgo.NewWriterNanos(&buf).WritePacket(ci, out[:])
	m.send(mediaRecord{dir: canDir + "/" + streamName(bus), name: streamName(sender), data: buf.Bytes()})
}

// send queues rec without blocking: a full queue drops it and counts the
// drop, and a closed recorder ignores it.
func (m *MediaRecorder) send(rec mediaRecord) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.closed {
		return
	}
	select {
	case m.queue <- rec:
	default:
		m.dropped.Add(1)
	}
}

// write drains the queue into one chunked stream per (dir, name) until Close
// closes the queue. A stream out of budget stops quietly and one that fails
// stops with a warning; the others go on.
func (m *MediaRecorder) write() {
	defer close(m.done)
	writers := map[string]*chunkWriter{}
	stopped := map[string]bool{}
	for rec := range m.queue {
		key := rec.dir + "/" + rec.name
		if stopped[key] {
			continue
		}
		w, ok := writers[key]
		if !ok {
			w = m.run.newChunkWriter(rec.dir, rec.name, pcapExt, canHeader)
			writers[key] = w
		}
		if err := w.write(rec.data); err != nil {
			stopped[key] = true
			if !errors.Is(err, ErrTruncated) {
				m.warn(fmt.Sprintf("observer: %s stopped: %v", key, err))
			}
		}
	}
	for key, w := range writers {
		if err := w.close(); err != nil {
			m.warn(fmt.Sprintf("observer: close %s: %v", key, err))
		}
	}
}

// Close stops accepting records, writes what is queued, closes every stream
// and notes in run.json how many records were dropped, if any. A second Close
// does nothing. ctx carries the logger.
func (m *MediaRecorder) Close(ctx context.Context) {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	close(m.queue)
	m.mu.Unlock()
	<-m.done
	if n := m.dropped.Load(); n > 0 {
		if err := m.run.Note(ctx, fmt.Sprintf("%d CAN records dropped: the recorder fell behind the media", n)); err != nil {
			m.warn(err.Error())
		}
	}
}

// streamName makes a bus or node name one safe path element: unsafe
// characters are escaped, and "", "." and ".." are prefixed with "_".
func streamName(name string) string {
	escaped := url.PathEscape(name)
	if escaped == "." || escaped == ".." || escaped == "" {
		return "_" + escaped
	}
	return escaped
}
