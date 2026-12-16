package socketcan

import (
	"bytes"
	"encoding/binary"
	"errors"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// rawFrame builds a struct can_frame with canID (flags included), a payload
// length of dlc, and data copied into the payload.
func rawFrame(canID uint32, dlc byte, data ...byte) [FrameSize]byte {
	var f [FrameSize]byte
	binary.NativeEndian.PutUint32(f[0:4], canID)
	f[4] = dlc
	copy(f[8:], data)
	return f
}

// header decodes rawFrame's arguments, failing the test on a decode error.
func header(t *testing.T, canID uint32, dlc byte, data ...byte) frameHeader {
	t.Helper()
	h, err := decodeFrame(rawFrame(canID, dlc, data...))
	if err != nil {
		t.Fatalf("decodeFrame(%#x, %d): %v", canID, dlc, err)
	}
	return h
}

// frameTime is how long h occupies a bus running at bitrate bits per second.
func frameTime(h frameHeader, bitrate int) time.Duration {
	return time.Duration(h.bits()) * time.Second / time.Duration(bitrate)
}

// TestDecodeFrame checks every flag combination decodeFrame reads, and both
// frames it refuses.
func TestDecodeFrame(t *testing.T) {
	cases := []struct {
		name    string
		canID   uint32
		dlc     byte
		want    frameHeader
		wantErr bool
	}{
		{name: "standard data", canID: 0x123, dlc: 3, want: frameHeader{id: 0x123, dataLen: 3, payload: [maxDataLen]byte{0xab}}},
		{name: "standard ignores bits above 11", canID: 0x1fff_f923, want: frameHeader{id: 0x123}},
		{name: "standard remote", canID: 0x123 | unix.CAN_RTR_FLAG, dlc: 8, want: frameHeader{id: 0x123, remote: true, dataLen: 8}},
		{name: "extended data", canID: 0x1abc_def0 | unix.CAN_EFF_FLAG, dlc: 8, want: frameHeader{id: 0x1abc_def0, extended: true, dataLen: 8}},
		{name: "extended remote", canID: 0x5 | unix.CAN_EFF_FLAG | unix.CAN_RTR_FLAG, want: frameHeader{id: 0x5, extended: true, remote: true}},
		{name: "classic maximum length", canID: 0x1, dlc: maxDataLen, want: frameHeader{id: 0x1, dataLen: maxDataLen}},
		{name: "error frame refused", canID: unix.CAN_ERR_FLAG, dlc: 8, wantErr: true},
		{name: "length past a classic frame refused", canID: 0x123, dlc: maxDataLen + 1, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := decodeFrame(rawFrame(tc.canID, tc.dlc, tc.want.payload[:tc.want.dataLen]...))
			if tc.wantErr {
				if err == nil {
					t.Fatalf("decodeFrame accepted %#x with length %d", tc.canID, tc.dlc)
				}
				return
			}
			if err != nil {
				t.Fatalf("decodeFrame: %v", err)
			}
			if got != tc.want {
				t.Fatalf("decodeFrame = %+v, want %+v", got, tc.want)
			}
		})
	}
	if _, err := decodeFrame(rawFrame(unix.CAN_ERR_FLAG, 8)); !errors.Is(err, errErrorFrame) {
		t.Fatalf("error frame: err = %v, want errErrorFrame", err)
	}
}

// TestArbitrationKeyOrdering checks each pair's first frame wins arbitration
// against the second, covering every rule the left-aligned key encodes.
func TestArbitrationKeyOrdering(t *testing.T) {
	ext := func(id uint32) uint32 { return id | unix.CAN_EFF_FLAG }
	cases := []struct {
		name          string
		winner, loser uint32
	}{
		{"lower standard id", 0x000, 0x001},
		{"dominant id bit decides", 0x0ff, 0x100},
		{"data beats remote, same id", 0x100, 0x100 | unix.CAN_RTR_FLAG},
		{"standard data beats extended, same base id", 0x100, ext(0x100 << 18)},
		{"standard remote beats extended, same base id", 0x100 | unix.CAN_RTR_FLAG, ext(0x100 << 18)},
		{"extended with lower base beats standard", ext(0x0ff << 18), 0x100},
		{"lower extended low bits", ext(0x100<<18 | 0x1), ext(0x100<<18 | 0x2)},
		{"extended data beats extended remote", ext(0x42), ext(0x42) | unix.CAN_RTR_FLAG},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w, l := header(t, tc.winner, 0).arbitrationKey(), header(t, tc.loser, 0).arbitrationKey()
			if w >= l {
				t.Fatalf("key(%#x) = %#x, key(%#x) = %#x: want the first to win", tc.winner, w, tc.loser, l)
			}
		})
	}
}

// TestCRC15CheckValue checks crc15 against CRC-15/CAN's published check
// value: the CRC of the ASCII string "123456789" is 0x059e.
func TestCRC15CheckValue(t *testing.T) {
	var bits []byte
	for _, c := range []byte("123456789") {
		for i := 7; i >= 0; i-- {
			bits = append(bits, c>>uint(i)&1)
		}
	}
	if got := crc15(bits); got != 0x059e {
		t.Fatalf("crc15(\"123456789\") = %#x, want 0x059e", got)
	}
}

// TestStuff checks the stuffing rule, including that a stuff bit starts the
// next run, and that every wire bit names its span index or -1 if stuffed.
func TestStuff(t *testing.T) {
	cases := []struct {
		name string
		bits []byte
		want []byte
	}{
		{"empty", nil, nil},
		{"four equal bits", []byte{0, 0, 0, 0}, []byte{0, 0, 0, 0}},
		{"five equal bits", []byte{1, 1, 1, 1, 1}, []byte{1, 1, 1, 1, 1, 0}},
		{"ten equal bits", []byte{0, 0, 0, 0, 0, 0, 0, 0, 0, 0}, []byte{0, 0, 0, 0, 0, 1, 0, 0, 0, 0, 0, 1}},
		{"stuff bit starts the next run", []byte{0, 0, 0, 0, 0, 1, 1, 1, 1}, []byte{0, 0, 0, 0, 0, 1, 1, 1, 1, 1, 0}},
		{"alternating", []byte{0, 1, 0, 1, 0, 1, 0, 1}, []byte{0, 1, 0, 1, 0, 1, 0, 1}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := stuff(tc.bits)
			values := make([]byte, 0, len(got))
			next := 0
			for _, b := range got {
				values = append(values, b.value)
				if b.index >= 0 {
					if b.index != next {
						t.Fatalf("wire bit names span index %d, want %d", b.index, next)
					}
					next++
				}
			}
			if !bytes.Equal(values, tc.want) || next != len(tc.bits) {
				t.Fatalf("stuff(%v) = %v covering %d span bits, want %v covering %d", tc.bits, values, next, tc.want, len(tc.bits))
			}
		})
	}
}

// TestErrorLocation checks each span index maps to its field, for standard,
// extended and remote frames.
func TestErrorLocation(t *testing.T) {
	cases := []struct {
		name  string
		canID uint32
		dlc   byte
		index int
		want  byte
	}{
		{"standard DLC", 0x123, 2, 15, unix.CAN_ERR_PROT_LOC_DLC},
		{"standard first data bit", 0x123, 2, 19, unix.CAN_ERR_PROT_LOC_DATA},
		{"standard last data bit", 0x123, 2, 34, unix.CAN_ERR_PROT_LOC_DATA},
		{"standard CRC", 0x123, 2, 35, unix.CAN_ERR_PROT_LOC_CRC_SEQ},
		{"extended DLC", 0x123 | unix.CAN_EFF_FLAG, 1, 38, unix.CAN_ERR_PROT_LOC_DLC},
		{"extended data", 0x123 | unix.CAN_EFF_FLAG, 1, 39, unix.CAN_ERR_PROT_LOC_DATA},
		{"remote frame has no data field", 0x123 | unix.CAN_RTR_FLAG, 8, 19, unix.CAN_ERR_PROT_LOC_CRC_SEQ},
		{"past the CRC", 0x123, 0, pastCRC, unix.CAN_ERR_PROT_LOC_CRC_SEQ},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := header(t, tc.canID, tc.dlc).errorLocation(tc.index); got != tc.want {
				t.Fatalf("errorLocation(%d) = %#x, want %#x", tc.index, got, tc.want)
			}
		})
	}
}

// TestFrameBitsExact checks frame lengths computed by hand: standard id 0
// with no payload is a 34-bit all-dominant span (its CRC is zero), 6 stuff
// bits and the 13-bit trailer; the extended frame is a 78-bit span, 3 stuff
// bits and the trailer.
func TestFrameBitsExact(t *testing.T) {
	cases := []struct {
		name  string
		canID uint32
		data  []byte
		want  int
	}{
		{"all-zero standard", 0x000, nil, 53},
		{"extended with payload", 0x1abc_def0 | unix.CAN_EFF_FLAG, []byte{0x12, 0x34, 0x56}, 94},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := header(t, tc.canID, byte(len(tc.data)), tc.data...).bits(); got != tc.want {
				t.Fatalf("bits = %d, want %d", got, tc.want)
			}
		})
	}
}

// TestFrameBitsWithinBounds checks every frame lands between its unstuffed
// length and the worst case stuffing allows, one stuff bit per four span
// bits after the first: 47+8n standard and 67+8n extended, before stuffing.
func TestFrameBitsWithinBounds(t *testing.T) {
	payloads := [][]byte{
		{},
		{0xaa},
		{0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00},
		{0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff},
		{0x12, 0x34, 0x56, 0x78, 0x9a, 0xbc, 0xde, 0xf0},
	}
	for _, id := range []uint32{0x000, 0x555, 0x7ff, 0x1fff_ffff | unix.CAN_EFF_FLAG, 0x0 | unix.CAN_EFF_FLAG} {
		for _, data := range payloads {
			h := header(t, id, byte(len(data)), data...)
			n := len(data)
			span, base := 34+8*n, 47+8*n
			if h.extended {
				span, base = 54+8*n, 67+8*n
			}
			got := h.bits()
			if got < base || got > base+(span-1)/4 {
				t.Fatalf("bits(%#x, %x) = %d, want within [%d, %d]", id, data, got, base, base+(span-1)/4)
			}
		}
	}
}

// TestFrameBitsRemoteIgnoresPayload checks a remote frame's length depends
// on its DLC field, never on the payload bytes it does not send.
func TestFrameBitsRemoteIgnoresPayload(t *testing.T) {
	a := header(t, 0x123|unix.CAN_RTR_FLAG, 8, 0, 0, 0, 0, 0, 0, 0, 0).bits()
	b := header(t, 0x123|unix.CAN_RTR_FLAG, 8, 0xff, 0x0f, 0xf0, 0x55, 0xaa, 0x01, 0x80, 0x7e).bits()
	if a != b {
		t.Fatalf("remote bits = %d and %d for different payloads, want equal", a, b)
	}
	if data := header(t, 0x123, 8, 0, 0, 0, 0, 0, 0, 0, 0).bits(); data <= a {
		t.Fatalf("data frame bits = %d, want more than the remote frame's %d", data, a)
	}
}
