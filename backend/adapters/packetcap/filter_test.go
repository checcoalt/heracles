package packetcap

import (
	"testing"

	"golang.org/x/net/bpf"
	"golang.org/x/sys/unix"
)

// TestInboundFilter runs the filter on frames of every packet type: only an
// outgoing frame is dropped, any other is kept whole.
func TestInboundFilter(t *testing.T) {
	filter := inboundFilter()
	raw := make([]bpf.RawInstruction, len(filter))
	for i, f := range filter {
		raw[i] = bpf.RawInstruction{Op: f.Code, Jt: f.Jt, Jf: f.Jf, K: f.K}
	}
	insns, ok := bpf.Disassemble(raw)
	if !ok {
		t.Fatalf("filter does not disassemble: %v", raw)
	}

	// The packet type is an ancillary value bpf.VM lacks, so run the instructions by hand
	run := func(t *testing.T, pktType uint32) uint32 {
		var a uint32
		for pc := 0; pc < len(insns); pc++ {
			switch in := insns[pc].(type) {
			case bpf.LoadExtension:
				if in.Num != bpf.ExtType {
					t.Fatalf("filter loads extension %v, want the packet type", in.Num)
				}
				a = pktType
			case bpf.JumpIf:
				if in.Cond != bpf.JumpEqual {
					t.Fatalf("filter jumps on %v, want equality", in.Cond)
				}
				if a == in.Val {
					pc += int(in.SkipTrue)
				} else {
					pc += int(in.SkipFalse)
				}
			case bpf.RetConstant:
				return in.Val
			default:
				t.Fatalf("unexpected instruction %#v", in)
			}
		}
		t.Fatal("filter fell off its end")
		return 0
	}

	cases := []struct {
		name    string
		pktType uint32
		want    uint32
	}{
		{"frame to this host is kept whole", unix.PACKET_HOST, SnapLen},
		{"broadcast is kept whole", unix.PACKET_BROADCAST, SnapLen},
		{"multicast is kept whole", unix.PACKET_MULTICAST, SnapLen},
		{"frame to another host is kept whole", unix.PACKET_OTHERHOST, SnapLen},
		{"outgoing frame is dropped", unix.PACKET_OUTGOING, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := run(t, c.pktType); got != c.want {
				t.Fatalf("packet type %d kept %d bytes, want %d", c.pktType, got, c.want)
			}
		})
	}
}

// TestSockFilters converts each assembled instruction field for field.
func TestSockFilters(t *testing.T) {
	got := sockFilters([]bpf.RawInstruction{{Op: 1, Jt: 2, Jf: 3, K: 4}, {Op: 6, K: 7}})
	want := []unix.SockFilter{{Code: 1, Jt: 2, Jf: 3, K: 4}, {Code: 6, K: 7}}
	if len(got) != len(want) {
		t.Fatalf("got %d filters, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("filter %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}
