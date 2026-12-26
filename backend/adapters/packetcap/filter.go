package packetcap

import (
	"golang.org/x/net/bpf"
	"golang.org/x/sys/unix"
)

// endFilter is the socket filter that keeps, of a namespace's frames, those the interface
// at index received gets and every one on the interface at index transmitted, whole up to
// SnapLen. Its instructions are fixed, so an assembly failure is a programming error and
// panics.
func endFilter(received, transmitted int) []unix.SockFilter {
	raw, err := bpf.Assemble([]bpf.Instruction{
		bpf.LoadExtension{Num: bpf.ExtInterfaceIndex},
		bpf.JumpIf{Cond: bpf.JumpEqual, Val: uint32(transmitted), SkipTrue: 3}, //nolint:gosec // G115: a kernel ifindex is a positive int32
		bpf.JumpIf{Cond: bpf.JumpEqual, Val: uint32(received), SkipFalse: 3},   //nolint:gosec // G115: likewise
		// On the interface itself, the frames the kernel marks as outgoing are dropped
		bpf.LoadExtension{Num: bpf.ExtType},
		bpf.JumpIf{Cond: bpf.JumpEqual, Val: unix.PACKET_OUTGOING, SkipTrue: 1},
		bpf.RetConstant{Val: SnapLen},
		bpf.RetConstant{Val: 0},
	})
	if err != nil {
		panic("packetcap: assemble the capture filter: " + err.Error())
	}
	return sockFilters(raw)
}

// nothingFilter is the socket filter that keeps no frame.
func nothingFilter() []unix.SockFilter {
	return []unix.SockFilter{{Code: unix.BPF_RET | unix.BPF_K}}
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
