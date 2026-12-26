package packetcap

import (
	"testing"

	"golang.org/x/net/bpf"
	"golang.org/x/sys/unix"
)

// TestEndFilter runs the filter on frames of every packet type and interface: of the
// interface captured only the outgoing are dropped, the tap's are all kept, whole, and
// those of any other interface are none of its business.
func TestEndFilter(t *testing.T) {
	const iface, tap, other = 7, 9, 2
	filter := endFilter(iface, tap)
	raw := make([]bpf.RawInstruction, len(filter))
	for i, f := range filter {
		raw[i] = bpf.RawInstruction{Op: f.Code, Jt: f.Jt, Jf: f.Jf, K: f.K}
	}
	insns, ok := bpf.Disassemble(raw)
	if !ok {
		t.Fatalf("filter does not disassemble: %v", raw)
	}

	// Both values are ancillary ones bpf.VM lacks, so run the instructions by hand
	run := func(t *testing.T, index, pktType uint32) uint32 {
		loads := map[bpf.Extension]uint32{bpf.ExtInterfaceIndex: index, bpf.ExtType: pktType}
		var a uint32
		for pc := 0; pc < len(insns); pc++ {
			switch in := insns[pc].(type) {
			case bpf.LoadExtension:
				v, ok := loads[in.Num]
				if !ok {
					t.Fatalf("filter loads extension %v, want the interface or the packet type", in.Num)
				}
				a = v
			case bpf.JumpIf:
				equal := a == in.Val
				if in.Cond == bpf.JumpNotEqual {
					equal = !equal
				} else if in.Cond != bpf.JumpEqual {
					t.Fatalf("filter jumps on %v, want equality", in.Cond)
				}
				if equal {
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
		name           string
		index, pktType uint32
		want           uint32
	}{
		{"received frame is kept whole", iface, unix.PACKET_HOST, SnapLen},
		{"received broadcast is kept whole", iface, unix.PACKET_BROADCAST, SnapLen},
		{"received multicast is kept whole", iface, unix.PACKET_MULTICAST, SnapLen},
		{"received frame to another host is kept whole", iface, unix.PACKET_OTHERHOST, SnapLen},
		{"frame leaving after its conditioning is dropped", iface, unix.PACKET_OUTGOING, 0},
		{"frame copied to the tap is kept whole", tap, unix.PACKET_OUTGOING, SnapLen},
		{"frame received elsewhere is dropped", other, unix.PACKET_HOST, 0},
		{"frame sent elsewhere is dropped", other, unix.PACKET_OUTGOING, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := run(t, c.index, c.pktType); got != c.want {
				t.Fatalf("kept %d bytes, want %d", got, c.want)
			}
		})
	}
}

// TestNothingFilter checks the filter of a stopped capture is one instruction that keeps
// no byte.
func TestNothingFilter(t *testing.T) {
	f := nothingFilter()
	insns, ok := bpf.Disassemble([]bpf.RawInstruction{{Op: f[0].Code, Jt: f[0].Jt, Jf: f[0].Jf, K: f[0].K}})
	if len(f) != 1 || !ok || insns[0] != (bpf.RetConstant{Val: 0}) {
		t.Fatalf("filter = %+v, want it to keep nothing", insns)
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
