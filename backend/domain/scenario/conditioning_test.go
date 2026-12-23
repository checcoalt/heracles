package scenario

import (
	"strings"
	"testing"
	"time"

	"heracles/backend/schema"

	"gopkg.in/yaml.v3"
)

// conditionedScenario returns a two-host scenario whose one wired link
// carries the given conditioning block, indented under the link.
func conditionedScenario(block string) string {
	return `
id: s
nodes:
  - {name: h1, image: img, interfaces: [{name: eth1}]}
  - {name: h2, image: img, interfaces: [{name: eth1}]}
links:
  - endpoints:
      - {node: h1, iface: eth1}
      - {node: h2, iface: eth1}
    conditioning:
` + block
}

// roundTrip exports sc's nodes and links to YAML and parses them back,
// returning the YAML too.
func roundTrip(t *testing.T, sc *schema.Scenario) (*schema.Scenario, string) {
	t.Helper()
	out, err := yaml.Marshal(rawScenario{ID: sc.ID, Nodes: toRawNodes(sc.Nodes), Links: toRawLinks(sc.Links)})
	if err != nil {
		t.Fatalf("marshal exported yaml: %v", err)
	}
	back, err := Parse(out)
	if err != nil {
		t.Fatalf("re-Parse exported yaml: %v\n%s", err, out)
	}
	return back, string(out)
}

// TestParseLinkConditioning checks both directions parse into the link with
// their own values, and survive export unchanged.
func TestParseLinkConditioning(t *testing.T) {
	sc, err := Parse([]byte(conditionedScenario(`
      a_to_b: {delay: 10ms, jitter: 2ms, loss: 1.5, corrupt: 0.1, rate: 1000000}
      b_to_a: {delay: 600ms, rate: 64000}
`)))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	// Each direction keeps its own values
	l := sc.Links[0]
	wantAB := schema.Conditioning{Delay: 10 * time.Millisecond, Jitter: 2 * time.Millisecond, LossPercent: 1.5, CorruptPercent: 0.1, RateBitsPerSec: 1_000_000}
	wantBA := schema.Conditioning{Delay: 600 * time.Millisecond, RateBitsPerSec: 64_000}
	if l.AToB != wantAB || l.BToA != wantBA {
		t.Fatalf("AToB/BToA = %+v / %+v, want %+v / %+v", l.AToB, l.BToA, wantAB, wantBA)
	}

	// Export and re-parse give the same link
	back, _ := roundTrip(t, sc)
	if back.Links[0] != l {
		t.Fatalf("round trip = %+v, want %+v", back.Links[0], l)
	}
}

// TestParseLinkConditioningOneDirection checks a single block conditions
// only its direction, and export writes no block for the clean one.
func TestParseLinkConditioningOneDirection(t *testing.T) {
	sc, err := Parse([]byte(conditionedScenario(`
      a_to_b: {loss: 50}
`)))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	l := sc.Links[0]
	if l.AToB != (schema.Conditioning{LossPercent: 50}) || !l.BToA.IsZero() {
		t.Fatalf("AToB/BToA = %+v / %+v, want loss 50 one way only", l.AToB, l.BToA)
	}

	back, out := roundTrip(t, sc)
	if back.Links[0] != l {
		t.Fatalf("round trip = %+v, want %+v", back.Links[0], l)
	}
	if strings.Contains(out, "b_to_a") || strings.Contains(out, "delay") {
		t.Fatalf("export wrote fields nobody set:\n%s", out)
	}
}

// TestParseLinkConditioningEmpty checks an empty block is a clean link, and
// a clean link exports with no conditioning block.
func TestParseLinkConditioningEmpty(t *testing.T) {
	sc, err := Parse([]byte(conditionedScenario("      {}\n")))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if sc.Links[0].Conditioned() {
		t.Fatalf("link = %+v, want clean", sc.Links[0])
	}
	if _, out := roundTrip(t, sc); strings.Contains(out, "conditioning") {
		t.Fatalf("a clean link exported a conditioning block:\n%s", out)
	}
}

// TestParseLinkConditioningBounds checks the limits themselves are accepted.
func TestParseLinkConditioningBounds(t *testing.T) {
	sc, err := Parse([]byte(conditionedScenario(`
      a_to_b: {delay: 274877906880ns, jitter: 274877906880ns, loss: 100, corrupt: 100, rate: 8}
      b_to_a: {loss: 0.001}
`)))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if got := sc.Links[0].AToB.Delay; got != schema.MaxConditioningDuration {
		t.Fatalf("delay = %s, want the maximum %s", got, schema.MaxConditioningDuration)
	}
}

// TestParseLinkConditioningRejects checks every value netem could not take,
// or would silently misread, is refused with the direction named.
func TestParseLinkConditioningRejects(t *testing.T) {
	cases := map[string]struct {
		block string
		want  string
	}{
		"bad delay":        {"      a_to_b: {delay: soon}\n", "a_to_b: invalid delay"},
		"negative delay":   {"      a_to_b: {delay: -1ms}\n", "a_to_b: delay"},
		"delay overflow":   {"      b_to_a: {delay: 72m}\n", "b_to_a: delay"},
		"bad jitter":       {"      a_to_b: {delay: 1ms, jitter: often}\n", "a_to_b: invalid jitter"},
		"jitter overflow":  {"      a_to_b: {delay: 1ms, jitter: 72m}\n", "a_to_b: jitter"},
		"jitter no delay":  {"      b_to_a: {jitter: 1ms}\n", "b_to_a: jitter needs a delay"},
		"negative loss":    {"      a_to_b: {loss: -1}\n", "a_to_b: loss"},
		"loss over 100":    {"      a_to_b: {loss: 100.5}\n", "a_to_b: loss"},
		"loss NaN":         {"      a_to_b: {loss: .nan}\n", "a_to_b: loss"},
		"corrupt over 100": {"      b_to_a: {corrupt: 101}\n", "b_to_a: corrupt"},
		"negative corrupt": {"      b_to_a: {corrupt: -0.5}\n", "b_to_a: corrupt"},
		"rate below 8":     {"      a_to_b: {rate: 7}\n", "a_to_b: rate"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Parse([]byte(conditionedScenario(tc.block)))
			if err == nil || !strings.Contains(err.Error(), "conditioning "+tc.want) {
				t.Fatalf("Parse: err = %v, want one containing %q", err, "conditioning "+tc.want)
			}
		})
	}
}

// TestParseWirelessLinkRejectsConditioning checks a wireless link may not
// carry conditioning: it has no veth for netem to sit on.
func TestParseWirelessLinkRejectsConditioning(t *testing.T) {
	const y = `
id: s
nodes:
    - name: ap
      image: img
      interfaces:
        - name: wlan0
          radio: {role: ap, ssid: plant-wifi, frequency_mhz: 2412}
    - name: sta
      image: img
      interfaces:
        - name: wlan0
          radio: {role: station, ssid: plant-wifi, frequency_mhz: 2412}
links:
    - endpoints:
        - node: ap
          iface: wlan0
        - node: sta
          iface: wlan0
      conditioning:
        a_to_b: {delay: 5ms}
`
	if _, err := Parse([]byte(y)); err == nil || !strings.Contains(err.Error(), "wired links only") {
		t.Fatalf("Parse: err = %v, want the wired-only refusal", err)
	}
}

// TestLinkRejectsTapInterfaceNames checks an interface may not take a name in
// the range the conditioning taps use, on any node.
func TestLinkRejectsTapInterfaceNames(t *testing.T) {
	y := strings.ReplaceAll(strings.Replace(conditionedScenario("      {}\n"), "{name: h2, image: img, interfaces: [{name: eth1}]}", "{name: h2, image: img, interfaces: [{name: htx-1}]}", 1), "{node: h2, iface: eth1}", "{node: h2, iface: htx-1}")
	if _, err := Parse([]byte(y)); err == nil || !strings.Contains(err.Error(), "reserved for the taps") {
		t.Fatalf("Parse: err = %v, want the reserved-name refusal", err)
	}
}
