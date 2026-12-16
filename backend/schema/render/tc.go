package render

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"heracles/backend/schema"
)

// minPolicerBurstBytes is the smallest burst a policer gets: one full
// Ethernet frame, so a low rate still passes traffic.
const minPolicerBurstBytes = 1514

// rateUnitBits maps tc's rate suffixes to bits per second, longest suffix of
// each family first so "kbit" is never read as "bit".
var rateUnitBits = []struct {
	suffix string
	bits   float64
}{
	{"kbit", 1e3}, {"mbit", 1e6}, {"gbit", 1e9}, {"bit", 1},
	{"kbps", 8e3}, {"mbps", 8e6}, {"gbps", 8e9}, {"bps", 8},
}

// mirrorBlock renders the port-mirroring rules as a background loop, one tc
// mirred filter per rule and direction. Mirrors take the lowest prefs and
// end in `continue`, so a rate limit on the same port still sees the packet.
func mirrorBlock(c *schema.NetworkDeviceConfig) []string {
	var body []string
	for i, m := range c.Mirrors {
		action := fmt.Sprintf("mirred egress mirror dev %s continue", shQuote(m.To))
		body = append(body, tcRule(fmt.Sprintf("m%d", i+1), i+1, m.From, mirrorHooks(m), []string{m.From, m.To}, action)...)
	}
	return pollLoop(body)
}

// mirrorHooks returns the tc hooks of m.From that m.Direction copies.
func mirrorHooks(m schema.MirrorRule) []string {
	switch m.Direction {
	case schema.MirrorIngress:
		return []string{"ingress"}
	case schema.MirrorEgress:
		return []string{"egress"}
	default:
		return []string{"ingress", "egress"}
	}
}

// rateLimitBlock renders each RateLimitRule as a tc ingress policer in a
// background loop, with prefs after the mirrors'.
func rateLimitBlock(c *schema.NetworkDeviceConfig) []string {
	var body []string
	for i, r := range c.RateLimit {
		action := fmt.Sprintf("police rate %s burst %d drop", shQuote(r.Rate), policerBurstBytes(r.Rate))
		body = append(body, tcRule(fmt.Sprintf("r%d", i+1), len(c.Mirrors)+i+1, r.Iface, []string{"ingress"}, []string{r.Iface}, action)...)
	}
	return pollLoop(body)
}

// policerBurstBytes returns the burst of a policer at rate: one second of
// traffic in bytes, at least one full frame.
func policerBurstBytes(rate string) int64 {
	lower := strings.ToLower(rate)
	for _, u := range rateUnitBits {
		if num, ok := strings.CutSuffix(lower, u.suffix); ok {
			value, err := strconv.ParseFloat(num, 64)
			if err != nil {
				break
			}
			return max(int64(math.Ceil(value*u.bits/8)), minPolicerBurstBytes)
		}
	}
	return minPolicerBurstBytes
}

// tcRule renders one poll-loop rule: a filter running action at pref on each
// of iface's hooks, applied once per instance of the interfaces in deps. The
// shell variable state holds the deps' ifindex key it was last applied for.
func tcRule(state string, pref int, iface string, hooks, deps []string, action string) []string {
	exists := make([]string, len(deps))
	keys := make([]string, len(deps))
	for i, d := range deps {
		exists[i] = fmt.Sprintf("[ -e /sys/class/net/%s ]", shQuote(d))
		keys[i] = fmt.Sprintf("$(cat /sys/class/net/%s/ifindex 2>/dev/null)", shQuote(d))
	}
	dev := shQuote(iface)
	lines := []string{
		fmt.Sprintf(`  if %s && k="%s" && [ "$k" != "$%s" ]; then`, strings.Join(exists, " && "), strings.Join(keys, ":"), state),
		fmt.Sprintf("    tc qdisc add dev %s clsact 2>/dev/null || true", dev),
	}
	// Replace the rule's own filters, then record the key once all are in.
	adds := make([]string, len(hooks))
	for i, h := range hooks {
		lines = append(lines, fmt.Sprintf("    tc filter del dev %s %s pref %d 2>/dev/null || true", dev, h, pref))
		adds[i] = fmt.Sprintf("tc filter add dev %s %s pref %d protocol all u32 match u32 0 0 action %s 2>/dev/null", dev, h, pref, action)
	}
	return append(lines,
		fmt.Sprintf(`    %s && %s="$k" || true`, strings.Join(adds, " && "), state),
		"  fi",
	)
}
