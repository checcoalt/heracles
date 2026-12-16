package packetcap

import (
	"encoding/binary"
	"errors"
	"fmt"
	"time"

	"golang.org/x/sys/unix"
)

const (
	// vlanHeadroom is the space kept ahead of each read so a VLAN tag can be
	// re-inserted without moving the frame's payload.
	vlanHeadroom = 4
	// macAddrsLen is the length of the two MAC addresses the tag follows.
	macAddrsLen = 12
	// defaultTPID is the 802.1Q tag protocol id, used when the kernel names none.
	defaultTPID = 0x8100
	// oobLen fits the auxdata and timestamp control messages of one read.
	oobLen = 128
)

// frameInfo is what the kernel reports alongside one frame.
type frameInfo struct {
	timestamp time.Time
	// length is the wire length without a stripped tag; 0 when not reported.
	length int
	// vlan is set when the kernel stripped a tag, carried in tpid and tci.
	vlan      bool
	tpid, tci uint16
}

// parseControl decodes the PACKET_AUXDATA and SCM_TIMESTAMPNS control
// messages of one read; others are ignored.
func parseControl(oob []byte) (frameInfo, error) {
	msgs, err := unix.ParseSocketControlMessage(oob)
	if err != nil {
		return frameInfo{}, fmt.Errorf("parse control messages: %w", err)
	}
	var info frameInfo
	for _, m := range msgs {
		switch {
		case m.Header.Level == unix.SOL_PACKET && m.Header.Type == unix.PACKET_AUXDATA:
			var aux unix.TpacketAuxdata
			if !decodeInto(m.Data, &aux) {
				return frameInfo{}, errors.New("short PACKET_AUXDATA")
			}
			info.length = int(aux.Len)
			if aux.Status&unix.TP_STATUS_VLAN_VALID != 0 {
				info.vlan, info.tci, info.tpid = true, aux.Vlan_tci, defaultTPID
				if aux.Status&unix.TP_STATUS_VLAN_TPID_VALID != 0 {
					info.tpid = aux.Vlan_tpid
				}
			}
		case m.Header.Level == unix.SOL_SOCKET && m.Header.Type == unix.SCM_TIMESTAMPNS:
			var ts unix.Timespec
			if !decodeInto(m.Data, &ts) {
				return frameInfo{}, errors.New("short SCM_TIMESTAMPNS")
			}
			info.timestamp = time.Unix(ts.Unix())
		}
	}
	return info, nil
}

// decodeInto decodes data into *v in the kernel's native byte order; it
// reports false when data is too short.
func decodeInto[T any](data []byte, v *T) bool {
	_, err := binary.Decode(data, binary.NativeEndian, v)
	return err == nil
}

// decodeFrame builds the Packet of one read: the frame occupies
// buf[vlanHeadroom:], n is its wire length as recvmsg reported it (it may
// exceed what fitted), and now stands in for a missing kernel timestamp. A
// tag the kernel stripped is re-inserted after the MAC addresses; the data
// never exceeds the read capacity, len(buf)-vlanHeadroom.
func decodeFrame(buf []byte, n int, oob []byte, now time.Time) (Packet, error) {
	info, err := parseControl(oob)
	if err != nil {
		return Packet{}, err
	}
	capacity := len(buf) - vlanHeadroom
	captured := min(n, capacity)
	wire := n
	if info.length > 0 {
		wire = info.length
	}
	if info.timestamp.IsZero() {
		info.timestamp = now
	}
	data := buf[vlanHeadroom : vlanHeadroom+captured]
	if info.vlan && captured >= macAddrsLen {
		// Shift the MAC addresses into the headroom and write the tag behind
		// them; the frame's tail is cut where the tag pushed it past capacity
		copy(buf[:macAddrsLen], buf[vlanHeadroom:vlanHeadroom+macAddrsLen])
		binary.BigEndian.PutUint16(buf[macAddrsLen:], info.tpid)
		binary.BigEndian.PutUint16(buf[macAddrsLen+2:], info.tci)
		data = buf[:min(captured+vlanHeadroom, capacity)]
		wire += vlanHeadroom
	}
	return Packet{Data: data, Timestamp: info.timestamp, Length: wire}, nil
}

// transient reports whether a read error leaves the socket usable: a link
// going down reports ENETDOWN once and the socket resumes when it comes up;
// EINTR only interrupted the call.
func transient(err error) bool {
	return errors.Is(err, unix.ENETDOWN) || errors.Is(err, unix.EINTR)
}

// htons converts a 16-bit value to network byte order, as sockaddr_ll's
// protocol field expects.
func htons(v uint16) uint16 {
	var b [2]byte
	binary.BigEndian.PutUint16(b[:], v)
	return binary.NativeEndian.Uint16(b[:])
}
