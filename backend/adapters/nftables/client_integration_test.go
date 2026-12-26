//go:build integration

package nftables

import (
	"context"
	"fmt"
	"net/netip"
	"os"
	"reflect"
	"testing"

	"github.com/google/nftables/expr"

	"heracles/backend/schema"
)

// integrationHome is the home id of the integration tests' tables, so they
// never touch a running instance's rules.
const integrationHome = "itest"

// integrationClient returns a Client of integrationHome against the host
// ruleset; it needs root.
func integrationClient(t *testing.T) *Client {
	t.Helper()
	return integrationClientOf(t, integrationHome)
}

// integrationClientOf returns a Client of home against the host ruleset; it
// needs root.
func integrationClientOf(t *testing.T, home string) *Client {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("nftables integration test needs root")
	}
	c, err := New(home)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := c.Probe(context.Background()); err != nil {
		t.Fatalf("Probe: %v", err)
	}
	return c
}

// taggedRules returns the expressions of bc's rules tagged with scenarioID,
// in chain order.
func taggedRules(t *testing.T, c *Client, bc baseChain, scenarioID string) [][]expr.Any {
	t.Helper()
	rules, err := c.listRules(context.Background(), bc)
	if err != nil {
		t.Fatalf("listRules(%s): %v", bc.name, err)
	}
	var out [][]expr.Any
	for _, r := range rules {
		if taggedWith(r.UserData, scenarioID) {
			out = append(out, r.Exprs)
		}
	}
	return out
}

// TestApplyReplaceAndTeardownIntegration applies a scenario, checks every
// chain's tagged rules, re-applies to check replacement, and tears down while
// another scenario's rules survive. Teardown is deferred even on failure.
func TestApplyReplaceAndTeardownIntegration(t *testing.T) {
	c := integrationClient(t)
	const scenarioID, otherID = "heracles-it-nftables", "heracles-it-nftables-other"
	_ = c.Teardown(context.Background(), scenarioID)
	_ = c.Teardown(context.Background(), otherID)
	defer func() {
		_ = c.Teardown(context.Background(), scenarioID)
		_ = c.Teardown(context.Background(), otherID)
	}()

	network := ScenarioNetwork{Subnet: netip.MustParsePrefix("203.0.113.0/24"), Bridge: "br-heraclesit"}
	web, _ := ParseDestination("93.184.216.34:443")
	proxy, _ := ParseDestination("203.0.113.1:8090")
	nodes := []NodeEgress{
		{IP: netip.MustParseAddr("203.0.113.10"), Mode: schema.EgressNone},
		{IP: netip.MustParseAddr("203.0.113.11"), Veth: "vethit11", Mode: schema.EgressInternet},
		{IP: netip.MustParseAddr("203.0.113.12"), Veth: "vethit12", Mode: schema.EgressAllowlist, Allow: []Destination{web}, HostAccess: []Destination{proxy}},
	}
	if err := c.ApplyScenarioRules(context.Background(), otherID, ScenarioNetwork{Subnet: netip.MustParsePrefix("198.51.100.0/24")}, nil); err != nil {
		t.Fatalf("ApplyScenarioRules(other): %v", err)
	}
	for range 2 {
		if err := c.ApplyScenarioRules(context.Background(), scenarioID, network, nodes); err != nil {
			t.Fatalf("ApplyScenarioRules: %v", err)
		}
	}
	want, err := buildScenarioRules(network, nodes)
	if err != nil {
		t.Fatal(err)
	}
	// Re-applying replaced the rules instead of doubling them, in order
	if got := taggedRules(t, c, forwardChain, scenarioID); len(got) != len(want.Forward) || !reflect.DeepEqual(got[0], want.Forward[0]) {
		t.Fatalf("forward tagged rules = %d, want %d starting with the established accept", len(got), len(want.Forward))
	}
	if got := taggedRules(t, c, inputChain, scenarioID); len(got) != len(want.Input) {
		t.Fatalf("ip input tagged rules = %d, want %d", len(got), len(want.Input))
	}
	if got := taggedRules(t, c, input6Chain, scenarioID); len(got) != len(want.Input6) {
		t.Fatalf("ip6 input tagged rules = %d, want %d", len(got), len(want.Input6))
	}
	if got := taggedRules(t, c, bridgeChain, scenarioID); c.bridgeFilter && len(got) != len(want.Bridge) {
		t.Fatalf("bridge prerouting tagged rules = %d, want %d (one per granted node)", len(got), len(want.Bridge))
	}

	if err := c.Teardown(context.Background(), scenarioID); err != nil {
		t.Fatalf("Teardown: %v", err)
	}
	for _, bc := range baseChains {
		if got := taggedRules(t, c, bc, scenarioID); len(got) != 0 {
			t.Errorf("chain %s still holds %d rules after Teardown", bc.name, len(got))
		}
	}
	if got := taggedRules(t, c, forwardChain, otherID); len(got) == 0 {
		t.Error("Teardown removed another scenario's rules")
	}
}

// liveHomes reports every home but gone as live.
func liveHomes(gone string) func(string) bool {
	return func(home string) bool { return home != gone }
}

// TestDropStaleIntegration applies two scenarios, then DropStale drops the home's
// table so no scenario's rules survive, and a second one over the now-absent
// tables is a no-op.
func TestDropStaleIntegration(t *testing.T) {
	c := integrationClient(t)
	const a, b = "heracles-it-reset-a", "heracles-it-reset-b"
	defer func() { _ = c.Teardown(context.Background(), a); _ = c.Teardown(context.Background(), b) }()

	for _, id := range []string{a, b} {
		if err := c.ApplyScenarioRules(context.Background(), id, ScenarioNetwork{Subnet: netip.MustParsePrefix("198.51.100.0/24")}, nil); err != nil {
			t.Fatalf("ApplyScenarioRules(%s): %v", id, err)
		}
	}
	if _, err := c.DropStale(context.Background(), liveHomes("")); err != nil {
		t.Fatalf("DropStale: %v", err)
	}
	for _, id := range []string{a, b} {
		for _, bc := range baseChains {
			if got := taggedRules(t, c, bc, id); len(got) != 0 {
				t.Errorf("after DropStale, chain %s still holds %d rules of %s", bc.name, len(got), id)
			}
		}
	}
	if _, err := c.DropStale(context.Background(), liveHomes("")); err != nil {
		t.Fatalf("DropStale of absent tables: %v", err)
	}
}

// TestHomesAreIsolatedIntegration applies the same scenario id from two
// homes, then checks one home's DropStale leaves the other's rules in place and
// that DropStale removes them once their home is reported gone.
func TestHomesAreIsolatedIntegration(t *testing.T) {
	mine, other := integrationClient(t), integrationClientOf(t, "itestother")
	const id = "heracles-it-homes"
	defer func() { _, _ = mine.DropStale(context.Background(), liveHomes("itestother")) }()

	for _, c := range []*Client{mine, other} {
		if err := c.ApplyScenarioRules(context.Background(), id, ScenarioNetwork{Subnet: netip.MustParsePrefix("198.51.100.0/24")}, nil); err != nil {
			t.Fatalf("ApplyScenarioRules(%s): %v", c.table, err)
		}
	}
	if _, err := mine.DropStale(context.Background(), liveHomes("")); err != nil {
		t.Fatalf("DropStale: %v", err)
	}
	if got := taggedRules(t, other, forwardChain, id); len(got) == 0 {
		t.Fatal("one home's DropStale removed the other home's rules")
	}
	if n, err := mine.DropStale(context.Background(), liveHomes("itestother")); err != nil || n == 0 {
		t.Fatalf("DropStale = %d, %v; want the gone home's tables dropped", n, err)
	}
	if got := taggedRules(t, other, forwardChain, id); len(got) != 0 {
		t.Fatalf("after DropStale the gone home still holds %d rules", len(got))
	}
}

// TestReplaceManyRulesIntegration applies, twice, the rules of 100 nodes with
// 10 allowed destinations each: the kernel answers every rule deleted and
// added, and all the answers wait on the socket together.
func TestReplaceManyRulesIntegration(t *testing.T) {
	c := integrationClient(t)
	const scenarioID = "heracles-it-many"
	defer func() { _ = c.Teardown(context.Background(), scenarioID) }()
	network := ScenarioNetwork{Subnet: netip.MustParsePrefix("203.0.113.0/24"), Bridge: "br-heraclesit"}
	nodes := make([]NodeEgress, 100)
	for i := range nodes {
		nodes[i] = NodeEgress{IP: netip.AddrFrom4([4]byte{203, 0, 113, byte(i + 2)}), Veth: fmt.Sprintf("vethit%d", i), Mode: schema.EgressAllowlist}
		for port := range 10 {
			d, err := ParseDestination(fmt.Sprintf("93.184.216.34:%d", 1000+port))
			if err != nil {
				t.Fatal(err)
			}
			nodes[i].Allow = append(nodes[i].Allow, d)
		}
	}
	for round := range 3 {
		if err := c.ApplyScenarioRules(context.Background(), scenarioID, network, nodes); err != nil {
			t.Fatalf("ApplyScenarioRules, round %d: %v", round, err)
		}
	}
	if err := c.Teardown(context.Background(), scenarioID); err != nil {
		t.Fatalf("Teardown: %v", err)
	}
}
