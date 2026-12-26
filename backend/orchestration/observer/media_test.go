package observer

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gopacket/gopacket/pcapgo"

	"heracles/backend/domain/medium/canbus"
)

// TestMediaRecorderWritesCAN checks a CAN frame becomes a SocketCAN pcap
// record under its bus and sender with the identifier turned big-endian.
func TestMediaRecorderWritesCAN(t *testing.T) {
	r := openTestRun(t, 1<<20)
	m := NewMediaRecorder(r, 16, func(msg string) { t.Errorf("warning: %s", msg) })

	var frame [canbus.FrameSize]byte
	binary.NativeEndian.PutUint32(frame[:4], 0x123)
	frame[4], frame[8] = 1, 0xab
	m.CANFrame("can0", "ecu1", at, frame)
	m.Close()
	m.Close()

	f, err := os.Open(filepath.Join(r.Dir, canDir, "can0", "ecu1-000001.pcap"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	pr, err := pcapgo.NewReader(f)
	if err != nil || pr.LinkType() != canLinkType {
		t.Fatalf("pcap header: %v, link type %v", err, pr.LinkType())
	}
	data, ci, err := pr.ReadPacketData()
	if err != nil || len(data) != canbus.FrameSize || !ci.Timestamp.Equal(at) {
		t.Fatalf("record = %v, %+v, %v", data, ci, err)
	}
	if id := binary.BigEndian.Uint32(data[:4]); id != 0x123 || data[4] != 1 || data[8] != 0xab {
		t.Fatalf("frame = %x", data)
	}
}

// TestMediaRecorderDropsWhenFull checks a record arriving at a full queue is
// dropped, counted and told, and a closed recorder ignores records.
func TestMediaRecorderDropsWhenFull(t *testing.T) {
	r := openTestRun(t, 1<<20)
	// No writer yet: the one-slot queue fills on the first record
	var told []string
	m := &MediaRecorder{run: r, tell: func(m string) { told = append(told, m) }, queue: make(chan mediaRecord, 1), done: make(chan struct{})}
	for range 3 {
		m.CANFrame("bus", "a", at, [canbus.FrameSize]byte{})
	}
	go m.write()
	m.Close()
	m.CANFrame("bus", "a", at, [canbus.FrameSize]byte{})

	if len(told) != 1 || !strings.HasPrefix(told[0], "2 CAN records dropped") {
		t.Fatalf("told %q", told)
	}
	if n := countPackets(t, filepath.Join(r.Dir, canDir, "bus", "a-000001.pcap")); n != 1 {
		t.Fatalf("written records = %d, want only the queued one", n)
	}
}

// TestMediaRecorderStreamFailures checks a stream that cannot be written is told, while
// the other streams go on.
func TestMediaRecorderStreamFailures(t *testing.T) {
	var mu sync.Mutex
	var warnings []string
	blocked := openTestRun(t, 1<<20)
	if err := os.MkdirAll(filepath.Join(blocked.Dir, canDir), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(blocked.Dir, canDir, "can0"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	mb := NewMediaRecorder(blocked, 16, func(msg string) { mu.Lock(); warnings = append(warnings, msg); mu.Unlock() })
	mb.CANFrame("can0", "ecu", time.Now(), [canbus.FrameSize]byte{})
	mb.CANFrame("can1", "ecu", at, [canbus.FrameSize]byte{})
	mb.Close()
	mu.Lock()
	defer mu.Unlock()
	if len(warnings) != 2 || !strings.Contains(warnings[0], "can/can0/ecu: records are missing from ") || !strings.Contains(warnings[1], "can/can0/ecu: 1 records are missing") {
		t.Fatalf("warnings = %q", warnings)
	}
	if n := countPackets(t, filepath.Join(blocked.Dir, canDir, "can1", "ecu-000001.pcap")); n != 1 {
		t.Fatalf("the other bus's stream did not go on: %d records", n)
	}
}

// TestStreamName checks names become one safe path element.
func TestStreamName(t *testing.T) {
	for in, want := range map[string]string{"can0": "can0", "a/b": "a%2Fb", "..": "_..", ".": "_.", "": "_"} {
		if got := streamName(in); got != want {
			t.Errorf("streamName(%q) = %q, want %q", in, got, want)
		}
	}
}

// countPackets returns how many records the pcap at path holds.
func countPackets(t *testing.T, path string) int {
	t.Helper()
	f, err := os.Open(path) // #nosec G304 -- a path the test built under its run
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	pr, err := pcapgo.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for {
		if _, _, err := pr.ReadPacketData(); err != nil {
			return n
		}
		n++
	}
}
