package socketcan

import (
	"encoding/binary"
	"errors"
	"fmt"

	"golang.org/x/sys/unix"
)

// FrameSize is the wire size of a struct can_frame (CAN_MTU): a 4-byte CAN
// ID, a 1-byte length, 3 bytes of padding and 8 bytes of data.
const FrameSize = 16

// maxDataLen is a classic CAN frame's largest payload, in bytes. CAN FD's
// longer frames never reach a Conn: FrameSize is CAN_MTU, not CANFD_MTU.
const maxDataLen = 8

// frameTrailerBits is every bit a classic CAN frame carries after its CRC
// sequence and never stuffs: CRC delimiter (1), ACK slot (1), ACK delimiter
// (1), end of frame (7), and the interframe space (3) that must pass before
// the next frame's start of frame.
const frameTrailerBits = 13

// crc15Poly is CAN's CRC-15 generator polynomial,
// x^15 + x^14 + x^10 + x^8 + x^7 + x^4 + x^3 + 1, without its leading term.
const crc15Poly = 0x4599

// errErrorFrame reports a frame carrying CAN_ERR_FLAG: an error frame a
// driver reports, which occupies no arbitration slot and is never relayed.
var errErrorFrame = errors.New("error frame")

// frameHeader is the part of a raw struct can_frame the bus model reads:
// the identifier with its flags decoded and the payload.
type frameHeader struct {
	id       uint32
	extended bool
	remote   bool
	dataLen  int
	// payload holds the data field; only its first dataLen bytes are sent.
	payload [maxDataLen]byte
}

// rtrBit is the frame's RTR bit on the wire: recessive (1) for a remote
// frame, dominant (0) for a data frame.
func (h frameHeader) rtrBit() uint32 {
	if h.remote {
		return 1
	}
	return 0
}

// decodeFrame reads a raw struct can_frame: can_id in host byte order with
// its EFF/RTR/ERR flags, the length in byte 4 and the payload. It rejects an
// error frame and a length a classic frame cannot carry.
func decodeFrame(frame [FrameSize]byte) (frameHeader, error) {
	raw := binary.NativeEndian.Uint32(frame[0:4])
	if raw&unix.CAN_ERR_FLAG != 0 {
		return frameHeader{}, errErrorFrame
	}
	dataLen := int(frame[4])
	if dataLen > maxDataLen {
		return frameHeader{}, fmt.Errorf("data length %d exceeds a classic frame's %d bytes", dataLen, maxDataLen)
	}
	h := frameHeader{
		extended: raw&unix.CAN_EFF_FLAG != 0,
		remote:   raw&unix.CAN_RTR_FLAG != 0,
		dataLen:  dataLen,
	}
	copy(h.payload[:], frame[8:8+dataLen])
	if h.extended {
		h.id = raw & unix.CAN_EFF_MASK
	} else {
		h.id = raw & unix.CAN_SFF_MASK
	}
	return h, nil
}

// arbitrationKey is the arbitration field MSB-first, dominant as 0,
// left-aligned in 32 bits, so the lower key wins.
func (h frameHeader) arbitrationKey() uint32 {
	rtr := h.rtrBit()
	if !h.extended {
		return h.id<<21 | rtr<<20
	}
	base := h.id >> 18
	ext := h.id & (1<<18 - 1)
	return base<<21 | 1<<20 | 1<<19 | ext<<1 | rtr
}

// bits is the exact number of bit times the frame occupies the bus for,
// interframe space included: the stuffed span through the CRC sequence,
// then the unstuffed trailer.
func (h frameHeader) bits() int {
	return len(stuff(h.span())) + frameTrailerBits
}

// errorLocation is the field, as a CAN_ERR_PROT_LOC_* code, holding bit
// index of the unstuffed span. Every index before the control field is
// reported as DLC: two frames with the same arbitration key never differ
// there, so a collision can only diverge from the DLC on.
func (h frameHeader) errorLocation(index int) byte {
	dataStart := 19
	if h.extended {
		dataStart = 39
	}
	dataEnd := dataStart
	if !h.remote {
		dataEnd += 8 * h.dataLen
	}
	switch {
	case index < dataStart:
		return unix.CAN_ERR_PROT_LOC_DLC
	case index < dataEnd:
		return unix.CAN_ERR_PROT_LOC_DATA
	default:
		return unix.CAN_ERR_PROT_LOC_CRC_SEQ
	}
}

// span builds the frame's bits from start of frame through the CRC
// sequence, before stuffing. A remote frame keeps its DLC field but carries
// no data field.
func (h frameHeader) span() []byte {
	bits := make([]byte, 0, 64+8*maxDataLen+15)
	push := func(v uint32, n int) {
		for i := n - 1; i >= 0; i-- {
			bits = append(bits, byte(v>>uint(i)&1))
		}
	}
	rtr := h.rtrBit()

	// Start of frame and arbitration field.
	push(0, 1)
	if h.extended {
		push(h.id>>18, 11)
		push(1, 1) // SRR
		push(1, 1) // IDE
		push(h.id&(1<<18-1), 18)
		push(rtr, 1)
		push(0, 2) // r1, r0
	} else {
		push(h.id, 11)
		push(rtr, 1)
		push(0, 1) // IDE
		push(0, 1) // r0
	}

	// Control and data fields.
	push(uint32(h.dataLen), 4) //nolint:gosec // G115: decodeFrame bounds dataLen to maxDataLen
	if !h.remote {
		for _, b := range h.payload[:h.dataLen] {
			push(uint32(b), 8)
		}
	}

	// CRC-15 over SOF through data.
	push(uint32(crc15(bits)), 15)
	return bits
}

// crc15 is CAN's CRC-15 over bits, one bit per byte, most significant first.
func crc15(bits []byte) uint16 {
	var crc uint16
	for _, b := range bits {
		feedback := (crc>>14)&1 ^ uint16(b)
		crc = (crc << 1) & 0x7fff
		if feedback != 0 {
			crc ^= crc15Poly
		}
	}
	return crc
}

// wireBit is one bit a transmitter puts on the bus: its value, and its
// index in the unstuffed span, or -1 for a stuff bit.
type wireBit struct {
	value byte
	index int
}

// stuff returns bits as a transmitter sends them: a bit of the opposite
// value after every five consecutive equal bits. A stuff bit itself starts
// the next run, so it takes five more equal bits after it to force another.
func stuff(bits []byte) []wireBit {
	out := make([]wireBit, 0, len(bits)+len(bits)/4)
	run := 0
	var prev byte = 2 // matches neither bit value, so the first bit starts a run
	for i, b := range bits {
		if b == prev {
			run++
		} else {
			prev, run = b, 1
		}
		out = append(out, wireBit{value: b, index: i})
		if run == 5 {
			out = append(out, wireBit{value: 1 - b, index: -1})
			prev, run = 1-b, 1
		}
	}
	return out
}
