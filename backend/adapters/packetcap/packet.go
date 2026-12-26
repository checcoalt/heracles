// Package packetcap captures the frames crossing a network interface inside a
// node's network namespace, through an AF_PACKET socket it owns (no libpcap,
// no cgo). It holds no domain logic: the observer decides what to capture and
// where to write it.
package packetcap

import "time"

// SnapLen is the most bytes captured of one frame, sized for the
// GSO-aggregated frames a veth delivers rather than for its MTU.
const SnapLen = 262144

// recvBuffer is the socket buffer asked for, in bytes. The kernel's default
// holds only a few GSO frames, so a bulk transfer would overflow it.
const recvBuffer = 4 << 20

// Packet is one captured frame.
type Packet struct {
	// Data is the captured bytes, at most SnapLen, with any VLAN tag the
	// kernel stripped re-inserted; it is valid only until the next ReadPacket
	// on the same Source.
	Data []byte
	// Timestamp is when the kernel received the frame.
	Timestamp time.Time
	// Length is the frame's length on the wire, which may exceed len(Data).
	Length int
}

// Source yields the frames crossing one interface until it is closed.
type Source interface {
	// ReadPacket blocks for the next frame. It fails with an error matching
	// os.ErrClosed once the source is closed; any other error means the
	// capture ended on its own. Packet.Data is reused by the next call.
	ReadPacket() (Packet, error)
	// Stop ends the capture at this moment: ReadPacket goes on to give the frames
	// already received, for a limited time, and then fails as for a closed source.
	Stop()
	// Close releases the socket, with the frames not read, and unblocks a pending
	// ReadPacket.
	Close() error
	// Dropped is how many frames of the capture were discarded because they were not
	// read in time. It is known once ReadPacket has failed or the source is closed.
	Dropped() uint64
}
