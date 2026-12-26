package observer

import (
	"bytes"
	"encoding/binary"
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
	tell  func(string)
	queue chan mediaRecord
	done  chan struct{}

	dropped atomic.Int64
	// mu guards closed against a send racing Close.
	mu     sync.RWMutex
	closed bool
}

// NewMediaRecorder starts recording into run through a queue of queueLen
// records; tell reports the records that could not be written.
func NewMediaRecorder(run *Run, queueLen int, tell func(string)) *MediaRecorder {
	m := &MediaRecorder{run: run, tell: tell, queue: make(chan mediaRecord, queueLen), done: make(chan struct{})}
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
// closes the queue.
func (m *MediaRecorder) write() {
	defer close(m.done)
	writers := map[string]*chunkWriter{}
	for rec := range m.queue {
		key := rec.dir + "/" + rec.name
		w, ok := writers[key]
		if !ok {
			w = m.run.newChunkWriter(rec.dir, rec.name, pcapExt, canHeader, m.tell)
			writers[key] = w
		}
		w.write(rec.data)
	}
	for _, w := range writers {
		w.close()
	}
}

// Close stops accepting records, writes what is queued, closes every stream
// and tells how many records were dropped, if any. A second Close does nothing.
func (m *MediaRecorder) Close() {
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
		m.tell(fmt.Sprintf("%d CAN records dropped: the recorder fell behind the media", n))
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
