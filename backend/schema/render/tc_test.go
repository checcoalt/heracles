package render

import (
	"slices"
	"strings"
	"testing"

	"heracles/backend/schema"
)

// TestPolicerBurstBytes checks the burst is one second of traffic in bytes
// for every tc rate unit, never below one frame.
func TestPolicerBurstBytes(t *testing.T) {
	cases := map[string]int64{
		"1mbit":    125000,
		"500kbit":  62500,
		"1gbit":    125000000,
		"80000bit": 10000,
		"1MBIT":    125000,
		"1.5mbit":  187500,
		"2kbps":    2000,
		"1mbps":    1000000,
		"1gbps":    1000000000,
		"4000bps":  4000,
		"8bit":     minPolicerBurstBytes,
		"junk":     minPolicerBurstBytes,
		"x.ymbit":  minPolicerBurstBytes,
	}
	for rate, want := range cases {
		if got := policerBurstBytes(rate); got != want {
			t.Errorf("policerBurstBytes(%q) = %d, want %d", rate, got, want)
		}
	}
}

// TestMirrorHooks checks each direction maps to its tc hooks, empty meaning
// both.
func TestMirrorHooks(t *testing.T) {
	cases := map[schema.MirrorDirection][]string{
		schema.MirrorIngress: {"ingress"},
		schema.MirrorEgress:  {"egress"},
		schema.MirrorBoth:    {"ingress", "egress"},
		"":                   {"ingress", "egress"},
	}
	for d, want := range cases {
		if got := mirrorHooks(schema.MirrorRule{Direction: d}); !slices.Equal(got, want) {
			t.Errorf("mirrorHooks(%q) = %v, want %v", d, got, want)
		}
	}
}

// TestTCRule checks a rule is guarded by its interfaces' instance key,
// replaces its own filter on every hook, and records the key only once all
// filters are in.
func TestTCRule(t *testing.T) {
	got := strings.Join(tcRule("m1", 1, "eth1", []string{"ingress", "egress"}, []string{"eth1", "eth2"}, "ACT"), "\n")
	want := `  if [ -e /sys/class/net/'eth1' ] && [ -e /sys/class/net/'eth2' ] && ` +
		`k="$(stat -L -c %i /sys/class/net/'eth1' 2>/dev/null):$(stat -L -c %i /sys/class/net/'eth2' 2>/dev/null)" && [ "$k" != "$m1" ]; then` + "\n" +
		"    tc qdisc add dev 'eth1' clsact 2>/dev/null || true\n" +
		"    tc filter del dev 'eth1' ingress pref 1 2>/dev/null || true\n" +
		"    tc filter del dev 'eth1' egress pref 1 2>/dev/null || true\n" +
		"    tc filter add dev 'eth1' ingress pref 1 protocol all u32 match u32 0 0 action ACT 2>/dev/null && " +
		"tc filter add dev 'eth1' egress pref 1 protocol all u32 match u32 0 0 action ACT 2>/dev/null && " +
		`m1="$k" || true` + "\n" +
		"  fi"
	if got != want {
		t.Fatalf("tcRule() =\n%s\nwant\n%s", got, want)
	}
}

// TestMirrorBlock checks each mirror is its own rule, at its own pref and
// state, on its direction's hooks, copying to its target and continuing.
func TestMirrorBlock(t *testing.T) {
	if got := mirrorBlock(&schema.NetworkDeviceConfig{}); got != nil {
		t.Fatalf("mirrorBlock() without mirrors = %q, want nil", got)
	}
	c := &schema.NetworkDeviceConfig{Mirrors: []schema.MirrorRule{
		{From: "eth1", To: "eth2", Direction: schema.MirrorIngress},
		{From: "eth3", To: "eth4"},
	}}
	want := pollLoop(slices.Concat(
		tcRule("m1", 1, "eth1", []string{"ingress"}, []string{"eth1", "eth2"}, "mirred egress mirror dev 'eth2' continue"),
		tcRule("m2", 2, "eth3", []string{"ingress", "egress"}, []string{"eth3", "eth4"}, "mirred egress mirror dev 'eth4' continue"),
	))
	if got := mirrorBlock(c); !slices.Equal(got, want) {
		t.Fatalf("mirrorBlock() =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// TestRateLimitBlock checks each limit is an ingress policer on its own
// interface, at prefs after the mirrors', with the computed burst.
func TestRateLimitBlock(t *testing.T) {
	if got := rateLimitBlock(&schema.NetworkDeviceConfig{}); got != nil {
		t.Fatalf("rateLimitBlock() without limits = %q, want nil", got)
	}
	c := &schema.NetworkDeviceConfig{
		Mirrors:   []schema.MirrorRule{{From: "eth1", To: "eth2"}},
		RateLimit: []schema.RateLimitRule{{Iface: "eth1", Rate: "1mbit"}, {Iface: "eth3", Rate: "500kbit"}},
	}
	want := pollLoop(slices.Concat(
		tcRule("r1", 2, "eth1", []string{"ingress"}, []string{"eth1"}, "police rate '1mbit' burst 125000 drop"),
		tcRule("r2", 3, "eth3", []string{"ingress"}, []string{"eth3"}, "police rate '500kbit' burst 62500 drop"),
	))
	if got := rateLimitBlock(c); !slices.Equal(got, want) {
		t.Fatalf("rateLimitBlock() =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
