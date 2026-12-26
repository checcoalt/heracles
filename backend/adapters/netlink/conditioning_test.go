package netlink

import (
	"math"
	"strings"
	"testing"
	"time"

	"heracles/backend/schema"

	nl "github.com/vishvananda/netlink"
	nlattr "github.com/vishvananda/netlink/nl"
	"golang.org/x/sys/unix"
)

// TestTapName checks a tap name is kernel-valid even for the longest
// interface name, carries the reserved prefix, is stable, and differs
// between interfaces.
func TestTapName(t *testing.T) {
	ifaces := []string{"eth0", "eth1", "eth10", strings.Repeat("e", maxIfaceLen), "a"}
	seen := make(map[string]string)
	for _, iface := range ifaces {
		n := TapName(iface)
		// Valid and recognizable
		if err := validateIface("tap", n); err != nil {
			t.Fatalf("TapName(%q) = %q: %v", iface, n, err)
		}
		if !strings.HasPrefix(n, schema.TapPrefix) {
			t.Fatalf("TapName(%q) = %q, want prefix %q", iface, n, schema.TapPrefix)
		}
		// Derived from the name alone
		if again := TapName(iface); again != n {
			t.Fatalf("TapName(%q) = %q then %q, want stable", iface, n, again)
		}
		// One tap per interface of a namespace
		if other, ok := seen[n]; ok {
			t.Fatalf("TapName(%q) = TapName(%q) = %q", iface, other, n)
		}
		seen[n] = iface
	}
}

// TestNetemAttrs checks the conversion to netem's units: microseconds,
// bytes per second, percentages and limit carried over.
func TestNetemAttrs(t *testing.T) {
	got := netemAttrs(schema.Conditioning{
		Delay:          10 * time.Millisecond,
		Jitter:         1500 * time.Nanosecond,
		LossPercent:    2.5,
		CorruptPercent: 0.5,
		RateBitsPerSec: 1_000_007,
	}, 321)
	want := nl.NetemQdiscAttrs{
		Latency:     10_000,
		Jitter:      1, // sub-microsecond remainder truncated
		Loss:        2.5,
		CorruptProb: 0.5,
		Rate64:      125_000, // sub-byte remainder truncated
		Limit:       321,
	}
	if got != want {
		t.Fatalf("netemAttrs() = %+v, want %+v", got, want)
	}

	// The kernel counts 15.625 ticks a microsecond: the longest valid duration
	// still fits its 32-bit field, and one second more would wrap
	const ticksPerMicro = 15.625
	if ticks := float64(micros(schema.MaxConditioningDuration)) * ticksPerMicro; ticks > math.MaxUint32 || ticks+1e6*ticksPerMicro < math.MaxUint32 {
		t.Fatalf("the longest duration is %.0f ticks, want the most below %d", ticks, uint32(math.MaxUint32))
	}
}

// TestNetemQdiscTotalLoss checks a 100% loss reaches netem as its highest
// probability, so the direction drops every frame: the one-way link the
// scenario authors as a data diode.
func TestNetemQdiscTotalLoss(t *testing.T) {
	q := netemQdisc(7, schema.Conditioning{LossPercent: 100}, 50)
	if q.Loss != ^uint32(0) {
		t.Fatalf("Loss = %d, want %d", q.Loss, ^uint32(0))
	}
}

// TestNetemQdisc checks the qdisc sits at the interface's root and carries
// the converted limit and rate.
func TestNetemQdisc(t *testing.T) {
	q := netemQdisc(7, schema.Conditioning{RateBitsPerSec: 800}, 50)
	if q.LinkIndex != 7 || q.Parent != nl.HANDLE_ROOT {
		t.Fatalf("netem attrs = %+v, want link 7 at root", q.QdiscAttrs)
	}
	if q.Limit != 50 || q.Rate64 != 100 {
		t.Fatalf("netem limit/rate = %d/%d, want 50/100", q.Limit, q.Rate64)
	}
}

// TestNetemOptionsSendWhatIsNone checks the request carries the corruption and the rates
// also when they are none: the kernel keeps the old value of an option left out.
func TestNetemOptionsSendWhatIsNone(t *testing.T) {
	attrs, err := nlattr.ParseRouteAttr(netemOptions(netemQdisc(7, schema.Conditioning{Delay: time.Millisecond}, 50)).Serialize())
	if err != nil || len(attrs) != 1 {
		t.Fatalf("options = %+v, %v; want one attribute", attrs, err)
	}
	nested, err := nlattr.ParseRouteAttr(attrs[0].Value[nlattr.SizeofTcNetemQopt:])
	if err != nil {
		t.Fatalf("parse the options: %v", err)
	}
	sent := map[uint16][]byte{}
	for _, a := range nested {
		sent[a.Attr.Type] = a.Value
	}
	for name, kind := range map[string]uint16{"corruption": nlattr.TCA_NETEM_CORRUPT, "rate": nlattr.TCA_NETEM_RATE, "64-bit rate": nlattr.TCA_NETEM_RATE64} {
		value, ok := sent[kind]
		if !ok || strings.Trim(string(value), "\x00") != "" {
			t.Errorf("%s = %v (sent %v), want it sent as zero", name, value, ok)
		}
	}
}

// TestClsactQdisc checks the qdisc is the clsact one, on the interface.
func TestClsactQdisc(t *testing.T) {
	q := clsactQdisc(7)
	if q.Type() != "clsact" || q.LinkIndex != 7 || q.Parent != nl.HANDLE_CLSACT {
		t.Fatalf("clsact = %s %+v, want clsact on link 7", q.Type(), q.QdiscAttrs)
	}
}

// TestTapFilter checks the filter copies every frame on egress to the tap,
// last among the hook's filters, and lets the original go on to the qdisc.
func TestTapFilter(t *testing.T) {
	f := tapFilter(7, 9)
	// Placement: egress hook of link 7, last, every protocol
	a := f.Attrs()
	if a.LinkIndex != 7 || a.Parent != nl.HANDLE_MIN_EGRESS {
		t.Fatalf("filter attrs = %+v, want link 7 egress", *a)
	}
	if a.Priority != tapFilterPriority || a.Protocol != unix.ETH_P_ALL {
		t.Fatalf("filter priority/protocol = %d/%#x, want %d/%#x", a.Priority, a.Protocol, tapFilterPriority, unix.ETH_P_ALL)
	}

	// Action: a mirror to the tap that continues classification
	if len(f.Actions) != 1 {
		t.Fatalf("filter actions = %d, want 1", len(f.Actions))
	}
	m, ok := f.Actions[0].(*nl.MirredAction)
	if !ok {
		t.Fatalf("filter action = %T, want *MirredAction", f.Actions[0])
	}
	if m.MirredAction != nl.TCA_EGRESS_MIRROR || m.Ifindex != 9 || m.Action != nl.TC_ACT_PIPE {
		t.Fatalf("mirred = %+v, want an egress mirror to 9 that pipes", *m)
	}
}

// TestTapDummy checks the tap is a dummy device under the given name.
func TestTapDummy(t *testing.T) {
	d := tapDummy("htx-00000001")
	if d.Type() != "dummy" || d.Name != "htx-00000001" {
		t.Fatalf("tap = %s %q, want dummy htx-00000001", d.Type(), d.Name)
	}
}
