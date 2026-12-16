package packetcap

import (
	"bytes"
	"errors"
	"fmt"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// cmsg encodes one control message the way the kernel lays it out.
func cmsg(level, typ int, data []byte) []byte {
	out := make([]byte, unix.CmsgSpace(len(data)))
	h := (*unix.Cmsghdr)(unsafe.Pointer(&out[0]))
	h.Level, h.Type = int32(level), int32(typ)
	h.SetLen(unix.CmsgLen(len(data)))
	copy(out[unix.CmsgLen(0):], data)
	return out
}

// raw returns the in-memory bytes of v.
func raw[T any](v T) []byte {
	return append([]byte(nil), unsafe.Slice((*byte)(unsafe.Pointer(&v)), unsafe.Sizeof(v))...)
}

// auxMsg is a PACKET_AUXDATA message.
func auxMsg(aux unix.TpacketAuxdata) []byte {
	return cmsg(unix.SOL_PACKET, unix.PACKET_AUXDATA, raw(aux))
}

// tsMsg is an SCM_TIMESTAMPNS message for at.
func tsMsg(at time.Time) []byte {
	return cmsg(unix.SOL_SOCKET, unix.SCM_TIMESTAMPNS, raw(unix.NsecToTimespec(at.UnixNano())))
}

// badLength is a control message whose header claims more bytes than follow.
func badLength() []byte {
	out := cmsg(unix.SOL_SOCKET, unix.SCM_TIMESTAMPNS, nil)
	(*unix.Cmsghdr)(unsafe.Pointer(&out[0])).SetLen(1000)
	return out
}

// concat joins control messages into one read's oob bytes.
func concat(msgs ...[]byte) []byte {
	return bytes.Join(msgs, nil)
}

// TestParseControl decodes the auxdata and timestamp messages of one read.
func TestParseControl(t *testing.T) {
	at := time.Unix(1700000000, 123456789)
	cases := []struct {
		name string
		oob  []byte
		want frameInfo
	}{
		{
			name: "tag with its TPID, timestamp, other messages ignored",
			oob: concat(
				auxMsg(unix.TpacketAuxdata{Status: unix.TP_STATUS_VLAN_VALID | unix.TP_STATUS_VLAN_TPID_VALID, Len: 60, Vlan_tci: 0x0064, Vlan_tpid: 0x88a8}),
				tsMsg(at),
				cmsg(unix.SOL_SOCKET, unix.SCM_RIGHTS, make([]byte, 4)),
			),
			want: frameInfo{timestamp: at, length: 60, vlan: true, tpid: 0x88a8, tci: 0x0064},
		},
		{
			name: "tag without a TPID defaults to 802.1Q",
			oob:  auxMsg(unix.TpacketAuxdata{Status: unix.TP_STATUS_VLAN_VALID, Vlan_tci: 5}),
			want: frameInfo{vlan: true, tpid: defaultTPID, tci: 5},
		},
		{
			name: "TCI without the valid flag is no tag",
			oob:  auxMsg(unix.TpacketAuxdata{Len: 42, Vlan_tci: 5}),
			want: frameInfo{length: 42},
		},
		{
			name: "no control messages is an empty report",
			oob:  nil,
			want: frameInfo{},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := parseControl(c.oob)
			if err != nil {
				t.Fatalf("parseControl: %v", err)
			}
			if !got.timestamp.Equal(c.want.timestamp) || got.length != c.want.length || got.vlan != c.want.vlan || got.tpid != c.want.tpid || got.tci != c.want.tci {
				t.Fatalf("parseControl = %+v, want %+v", got, c.want)
			}
		})
	}
}

// TestParseControlRejectsMalformed refuses truncated payloads and headers.
func TestParseControlRejectsMalformed(t *testing.T) {
	cases := []struct {
		name string
		oob  []byte
	}{
		{"short auxdata", cmsg(unix.SOL_PACKET, unix.PACKET_AUXDATA, make([]byte, 4))},
		{"short timestamp", cmsg(unix.SOL_SOCKET, unix.SCM_TIMESTAMPNS, make([]byte, 4))},
		{"header longer than the buffer", badLength()},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if info, err := parseControl(c.oob); err == nil {
				t.Fatalf("parseControl = %+v, want an error", info)
			}
		})
	}
}

// frameBuf places frame in a read buffer of the given capacity, after the headroom.
func frameBuf(frame []byte, capacity int) []byte {
	buf := make([]byte, vlanHeadroom+capacity)
	copy(buf[vlanHeadroom:], frame)
	return buf
}

// TestDecodeFrame builds the Packet of one read: data, wire length and timestamp.
func TestDecodeFrame(t *testing.T) {
	at := time.Unix(1700000000, 0)
	now := time.Unix(1800000000, 0)
	frame := []byte{1, 1, 1, 1, 1, 1, 2, 2, 2, 2, 2, 2, 0x08, 0x00, 0xaa, 0xbb}
	tagged := []byte{1, 1, 1, 1, 1, 1, 2, 2, 2, 2, 2, 2, 0x81, 0x00, 0x01, 0x23, 0x08, 0x00, 0xaa, 0xbb}
	tag := unix.TpacketAuxdata{Status: unix.TP_STATUS_VLAN_VALID, Len: uint32(len(frame)), Vlan_tci: 0x0123}

	cases := []struct {
		name     string
		buf      []byte
		n        int
		oob      []byte
		wantData []byte
		wantLen  int
		wantTime time.Time
	}{
		{"untagged frame is returned as read", frameBuf(frame, 64), len(frame), tsMsg(at), frame, len(frame), at},
		{"stripped tag is re-inserted after the MAC addresses", frameBuf(frame, 64), len(frame), concat(auxMsg(tag), tsMsg(at)),
			tagged, len(frame) + vlanHeadroom, at},
		{"re-inserted tag never exceeds the read capacity", frameBuf(frame, len(frame)), len(frame), auxMsg(tag),
			tagged[:len(frame)], len(frame) + vlanHeadroom, now},
		{"frame longer than the buffer is truncated, wire length kept", frameBuf(frame, 4), len(frame), tsMsg(at), frame[:4], len(frame), at},
		{"frame shorter than the MAC addresses is not tagged", frameBuf(frame[:6], 64), 6, auxMsg(unix.TpacketAuxdata{Status: unix.TP_STATUS_VLAN_VALID, Len: 6}), frame[:6], 6, now},
		{"wire length comes from auxdata when reported", frameBuf(frame, 64), len(frame), auxMsg(unix.TpacketAuxdata{Len: 1500}), frame, 1500, now},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p, err := decodeFrame(c.buf, c.n, c.oob, now)
			if err != nil {
				t.Fatalf("decodeFrame: %v", err)
			}
			if !bytes.Equal(p.Data, c.wantData) || p.Length != c.wantLen || !p.Timestamp.Equal(c.wantTime) {
				t.Errorf("got data %x len %d at %v; want %x len %d at %v", p.Data, p.Length, p.Timestamp, c.wantData, c.wantLen, c.wantTime)
			}
		})
	}
}

// TestDecodeFrameRejectsMalformedControl fails on control messages it cannot parse.
func TestDecodeFrameRejectsMalformedControl(t *testing.T) {
	if p, err := decodeFrame(frameBuf([]byte{1}, 64), 1, badLength(), time.Now()); err == nil {
		t.Fatalf("decodeFrame = %+v, want an error", p)
	}
}

// TestTransient keeps reading through a link-down or an interrupted call only.
func TestTransient(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"link down", unix.ENETDOWN, true},
		{"wrapped link down", fmt.Errorf("read: %w", unix.ENETDOWN), true},
		{"interrupted call", unix.EINTR, true},
		{"device gone", unix.ENODEV, false},
		{"other error", errors.New("other"), false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := transient(c.err); got != c.want {
				t.Fatalf("transient(%v) = %v, want %v", c.err, got, c.want)
			}
		})
	}
}

// TestHtons puts ETH_P_ALL in network byte order in memory.
func TestHtons(t *testing.T) {
	v := htons(unix.ETH_P_ALL)
	if b := raw(v); b[0] != 0x00 || b[1] != 0x03 {
		t.Fatalf("htons(ETH_P_ALL) is %x in memory, want 0003", b)
	}
}
