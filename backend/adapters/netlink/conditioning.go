package netlink

import (
	"fmt"
	"hash/fnv"
	"math"
	"time"

	nl "github.com/vishvananda/netlink"
	"golang.org/x/sys/unix"
)

// TapPrefix starts the name of every tap interface, so a scenario can keep
// its own interface names out of the range taps use.
const TapPrefix = "htx-"

// tapFilterHandle identifies the tap's filter within its priority, so it can
// be deleted on its own.
const tapFilterHandle = 1

// tapFilterPriority places the tap's filter last on the egress hook: it sees
// the frames the node's own clsact rules let through, and a network node's
// script, which owns prefs from 1 upward, never deletes it.
const tapFilterPriority = math.MaxUint16

// TapName returns the name of the tap interface that records what iface
// transmits before its conditioning: derived from iface alone, so a capture
// can find it, and always a valid interface name.
func TapName(iface string) string {
	h := fnv.New32a()
	_, _ = h.Write([]byte(iface))
	return fmt.Sprintf("%s%08x", TapPrefix, h.Sum32())
}

// tapDummy describes the tap interface named name: a dummy device, which
// carries nothing on its own once IPv6 address generation is off.
func tapDummy(name string) *nl.Dummy {
	la := nl.NewLinkAttrs()
	la.Name = name
	return &nl.Dummy{LinkAttrs: la}
}

// tapFilter describes the egress filter on the interface at linkIndex that
// mirrors every frame to the tap at tapIndex, ahead of the root qdisc, and
// lets the original continue (pipe).
func tapFilter(linkIndex, tapIndex int) *nl.MatchAll {
	mirror := nl.NewMirredAction(tapIndex)
	mirror.MirredAction = nl.TCA_EGRESS_MIRROR
	mirror.Action = nl.TC_ACT_PIPE
	return &nl.MatchAll{
		FilterAttrs: nl.FilterAttrs{
			LinkIndex: linkIndex,
			Parent:    nl.HANDLE_MIN_EGRESS,
			Handle:    tapFilterHandle,
			Priority:  tapFilterPriority,
			Protocol:  unix.ETH_P_ALL,
		},
		Actions: []nl.Action{mirror},
	}
}

// hasTapFilter reports whether filters, the egress filters of one interface,
// already hold the tap's filter mirroring to the tap at tapIndex.
func hasTapFilter(filters []nl.Filter, tapIndex int) bool {
	for _, f := range filters {
		m, ok := f.(*nl.MatchAll)
		// Only the tap's own priority counts
		if !ok || m.Priority != tapFilterPriority || len(m.Actions) != 1 {
			continue
		}
		if a, ok := m.Actions[0].(*nl.MirredAction); ok && a.MirredAction == nl.TCA_EGRESS_MIRROR && a.Ifindex == tapIndex {
			return true
		}
	}
	return false
}

// clsactQdisc describes the clsact qdisc on the interface at linkIndex, the
// hook tapFilter hangs off.
func clsactQdisc(linkIndex int) *nl.Clsact {
	return &nl.Clsact{QdiscAttrs: nl.QdiscAttrs{
		LinkIndex: linkIndex,
		Handle:    nl.MakeHandle(0xffff, 0),
		Parent:    nl.HANDLE_CLSACT,
	}}
}

// netemQdisc describes the root netem qdisc imposing c on the interface at
// linkIndex, queueing up to limit frames.
func netemQdisc(linkIndex int, c Conditioning, limit uint32) *nl.Netem {
	return nl.NewNetem(
		nl.QdiscAttrs{LinkIndex: linkIndex, Parent: nl.HANDLE_ROOT},
		netemAttrs(c, limit),
	)
}

// netemAttrs converts c to netem's units: microseconds for the durations,
// bytes per second for the rate. c must be valid, so the durations fit.
func netemAttrs(c Conditioning, limit uint32) nl.NetemQdiscAttrs {
	return nl.NetemQdiscAttrs{
		Latency:     micros(c.Delay),
		Jitter:      micros(c.Jitter),
		Loss:        float32(c.LossPercent),
		CorruptProb: float32(c.CorruptPercent),
		Rate64:      c.RateBitsPerSec / 8,
		Limit:       limit,
	}
}

// micros returns d in whole microseconds; d must be within [0, MaxDuration].
func micros(d time.Duration) uint32 {
	return uint32(d / time.Microsecond) //nolint:gosec // G115: Conditioning.validate bounds d to [0, MaxDuration]
}
