package packetcap

import (
	"golang.org/x/net/bpf"
	"golang.org/x/sys/unix"
)

// inboundFilter is the socket filter that keeps only the frames an interface
// receives: it drops those the kernel marks as outgoing, and keeps the rest
// whole, up to SnapLen. Its instructions are fixed, so an assembly failure is
// a programming error and panics.
func inboundFilter() []unix.SockFilter {
	raw, err := bpf.Assemble([]bpf.Instruction{
		// The packet type the kernel gave the frame
		bpf.LoadExtension{Num: bpf.ExtType},
		// Outgoing: skip to the drop
		bpf.JumpIf{Cond: bpf.JumpEqual, Val: unix.PACKET_OUTGOING, SkipTrue: 1},
		bpf.RetConstant{Val: SnapLen},
		bpf.RetConstant{Val: 0},
	})
	if err != nil {
		panic("packetcap: assemble inbound filter: " + err.Error())
	}
	return sockFilters(raw)
}

// sockFilters converts assembled instructions to the kernel's sock_filter
// form SO_ATTACH_FILTER takes.
func sockFilters(raw []bpf.RawInstruction) []unix.SockFilter {
	out := make([]unix.SockFilter, len(raw))
	for i, in := range raw {
		out[i] = unix.SockFilter{Code: in.Op, Jt: in.Jt, Jf: in.Jf, K: in.K}
	}
	return out
}
