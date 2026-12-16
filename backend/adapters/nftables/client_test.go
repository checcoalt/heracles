package nftables

import (
	"bytes"
	"context"
	"log/slog"
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"testing"

	"heracles/backend/logging"

	nft "github.com/google/nftables"
	"github.com/google/nftables/expr"
	"github.com/google/nftables/userdata"
	"golang.org/x/sys/unix"
)

// quietCtx returns a context whose logger discards everything.
func quietCtx() context.Context {
	return logging.IntoContext(context.Background(), slog.New(slog.DiscardHandler))
}

// testNetwork and testNodes are a scenario with one node of each mode.
var (
	testNetwork = ScenarioNetwork{Subnet: subnet, Bridge: bridgeName}
	testNodes   = []NodeEgress{
		{IP: netip.MustParseAddr("172.20.0.2"), Mode: EgressNone},
		{IP: netip.MustParseAddr("172.20.0.3"), Veth: "veth-i", Mode: EgressInternet},
		{IP: netip.MustParseAddr("172.20.0.4"), Veth: "veth-a", Mode: EgressAllowlist,
			Allow:      []Destination{{Prefix: netip.MustParsePrefix("93.184.216.34/32"), Port: 443}},
			HostAccess: []Destination{{Prefix: netip.MustParsePrefix("172.20.0.1/32"), Port: 8090}}},
	}
)

// mustTag returns scenarioID's rule tag.
func mustTag(t *testing.T, scenarioID string) []byte {
	t.Helper()
	tag, err := ruleTag(scenarioID)
	if err != nil {
		t.Fatal(err)
	}
	return tag
}

// countTagged counts the userdata entries tagged with scenarioID.
func countTagged(udata [][]byte, scenarioID string) int {
	n := 0
	for _, u := range udata {
		if taggedWith(u, scenarioID) {
			n++
		}
	}
	return n
}

// chainExprs reads bc's rules back through the client's own connection.
func chainExprs(t *testing.T, c *Client, bc baseChain) [][]expr.Any {
	t.Helper()
	rules, err := c.listRules(quietCtx(), bc)
	if err != nil {
		t.Fatalf("listRules(%s): %v", bc.name, err)
	}
	var out [][]expr.Any
	for _, r := range rules {
		out = append(out, r.Exprs)
	}
	return out
}

// TestNewContactsNothing returns a client without opening a socket, so it
// works without privileges; bridge filtering stays off until Probe.
func TestNewContactsNothing(t *testing.T) {
	c, err := New("ab12cd34")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if c.conn == nil || c.bridgeFilter || c.table != "heracles-ab12cd34" {
		t.Fatalf("New = %+v, want a connection on table heracles-ab12cd34 and no bridge filtering before Probe", c)
	}
}

// TestNewRefusesInvalidHome refuses a home id a table name cannot carry.
func TestNewRefusesInvalidHome(t *testing.T) {
	for _, home := range []string{"", "AB12", "a-b", "a b", strings.Repeat("a", 33)} {
		if _, err := New(home); err == nil {
			t.Errorf("New(%q) = nil error, want a refusal", home)
		}
	}
}

// TestTableHome reads the home id out of a Heracles table name, the legacy
// table as home "", and refuses every other name.
func TestTableHome(t *testing.T) {
	cases := map[string]struct {
		home string
		ok   bool
	}{
		"heracles":          {"", true},
		"heracles-ab12cd34": {"ab12cd34", true},
		"heracles-":         {"", false},
		"heracles-AB":       {"", false},
		"heracles-a-b":      {"", false},
		"docker":            {"", false},
		"heraclesx":         {"", false},
	}
	for name, want := range cases {
		if home, ok := tableHome(name); home != want.home && want.ok || ok != want.ok {
			t.Errorf("tableHome(%q) = %q, %v; want %q, %v", name, home, ok, want.home, want.ok)
		}
	}
}

// TestChainsFollowsBridgeSupport keeps the anti-spoof chain only on a kernel
// that filters the bridge family.
func TestChainsFollowsBridgeSupport(t *testing.T) {
	if with := (&Client{bridgeFilter: true}).chains(); !slices.Equal(with, baseChains) {
		t.Fatalf("chains(bridge) = %v, want every base chain", with)
	}
	without := (&Client{}).chains()
	if slices.Contains(without, bridgeChain) || len(without) != len(baseChains)-1 {
		t.Fatalf("chains(no bridge) = %v, want every chain but the bridge one", without)
	}
}

// TestProbe finds bridge-family support from whether the kernel accepts the
// bridge table, warns when it does not, and fails on an unreadable ruleset.
func TestProbe(t *testing.T) {
	cases := []struct {
		name     string
		noBridge bool
		listErr  bool
		flushErr unix.Errno
		want     bool
		warns    bool
	}{
		{"kernel with the bridge family", false, false, 0, true, false},
		{"kernel without the bridge family", true, false, 0, false, true},
		{"newer kernel without the bridge family", false, false, unix.EOPNOTSUPP, false, true},
		{"unreadable ruleset", false, true, 0, false, false},
		{"transient failure creating the bridge table", false, false, unix.ENOBUFS, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			k := newFakeKernel()
			k.noBridge = tc.noBridge
			if tc.listErr {
				k.fail[unix.NFT_MSG_GETTABLE] = unix.EPERM
			}
			if tc.flushErr != 0 {
				k.fail[unix.NFT_MSG_NEWTABLE] = tc.flushErr
			}
			wantErr := tc.listErr || tc.flushErr == unix.ENOBUFS
			c := k.client(t, false)
			var logs bytes.Buffer
			err := c.Probe(logging.IntoContext(context.Background(), slog.New(slog.NewTextHandler(&logs, nil))))
			if (err != nil) != wantErr {
				t.Fatalf("Probe = %v, want error=%v", err, wantErr)
			}
			if c.bridgeFilter != tc.want || k.tables[fakeTable{byte(nft.TableFamilyBridge), testTable}] != tc.want {
				t.Fatalf("bridgeFilter = %v, bridge table present = %v; want %v", c.bridgeFilter,
					k.tables[fakeTable{byte(nft.TableFamilyBridge), testTable}], tc.want)
			}
			if got := strings.Contains(logs.String(), "level=WARN"); got != tc.warns {
				t.Fatalf("warned = %v, want %v (log: %q)", got, tc.warns, logs.String())
			}
		})
	}
}

// TestApplyScenarioRulesWritesEveryChain installs the built rules, tagged and
// in order, in every chain, and reads them back unchanged.
func TestApplyScenarioRulesWritesEveryChain(t *testing.T) {
	k := newFakeKernel()
	c := k.client(t, true)
	if err := c.ApplyScenarioRules(quietCtx(), "s1", testNetwork, testNodes); err != nil {
		t.Fatalf("ApplyScenarioRules: %v", err)
	}
	want, err := buildScenarioRules(testNetwork, testNodes)
	if err != nil {
		t.Fatal(err)
	}
	for _, bc := range baseChains {
		if got := countTagged(k.tagged(bc), "s1"); got != len(want.forChain(bc)) {
			t.Errorf("%v %s: %d tagged rules, want %d", bc.family, bc.name, got, len(want.forChain(bc)))
		}
		if got := chainExprs(t, c, bc); !reflect.DeepEqual(got, want.forChain(bc)) {
			t.Errorf("%v %s: rules read back differ from the built ones", bc.family, bc.name)
		}
	}
	if k.batches != 1 {
		t.Fatalf("batches = %d, want the apply as one batch", k.batches)
	}
}

// TestApplyScenarioRulesReplaces re-applies without doubling the rules and
// leaves another scenario's rules alone.
func TestApplyScenarioRulesReplaces(t *testing.T) {
	k := newFakeKernel()
	k.seed(forwardChain, mustTag(t, "other"), mustTag(t, "s1"))
	c := k.client(t, true)
	for range 2 {
		if err := c.ApplyScenarioRules(quietCtx(), "s1", testNetwork, testNodes); err != nil {
			t.Fatalf("ApplyScenarioRules: %v", err)
		}
	}
	want, _ := buildScenarioRules(testNetwork, testNodes)
	if got := countTagged(k.tagged(forwardChain), "s1"); got != len(want.Forward) {
		t.Fatalf("forward holds %d rules of s1, want %d", got, len(want.Forward))
	}
	if got := countTagged(k.tagged(forwardChain), "other"); got != 1 {
		t.Fatalf("forward holds %d rules of the other scenario, want 1", got)
	}
}

// TestApplyScenarioRulesWithoutBridgeFamily leaves the bridge family alone on
// a kernel that cannot filter it.
func TestApplyScenarioRulesWithoutBridgeFamily(t *testing.T) {
	k := newFakeKernel()
	k.noBridge = true
	c := k.client(t, false)
	if err := c.ApplyScenarioRules(quietCtx(), "s1", testNetwork, testNodes); err != nil {
		t.Fatalf("ApplyScenarioRules: %v", err)
	}
	if len(k.tagged(bridgeChain)) != 0 || len(k.tagged(forwardChain)) == 0 {
		t.Fatalf("bridge rules = %d, forward rules = %d; want only the IP families", len(k.tagged(bridgeChain)), len(k.tagged(forwardChain)))
	}
}

// TestApplyScenarioRulesFailsWithoutChange checks every failure leaves the
// ruleset as it was, including the stale rules of the scenario itself.
func TestApplyScenarioRulesFailsWithoutChange(t *testing.T) {
	cases := []struct {
		name       string
		scenarioID string
		nodes      []NodeEgress
		fail       map[uint16]unix.Errno
	}{
		{"invalid grant", "s1", []NodeEgress{{IP: nodeIP, Mode: "open"}}, nil},
		{"id that cannot tag a rule", "", testNodes, nil},
		{"unreadable chains", "s1", testNodes, map[uint16]unix.Errno{unix.NFT_MSG_GETCHAIN: unix.EIO}},
		{"unreadable rules", "s1", testNodes, map[uint16]unix.Errno{unix.NFT_MSG_GETRULE: unix.EIO}},
		{"rejected batch", "s1", testNodes, map[uint16]unix.Errno{unix.NFT_MSG_NEWRULE: unix.EINVAL}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			k := newFakeKernel()
			k.seed(forwardChain, mustTag(t, "s1"))
			for typ, errno := range tc.fail {
				k.fail[typ] = errno
			}
			c := k.client(t, true)
			if err := c.ApplyScenarioRules(quietCtx(), tc.scenarioID, testNetwork, tc.nodes); err == nil {
				t.Fatal("ApplyScenarioRules = nil, want an error")
			}
			if k.batches != 0 || len(k.tagged(forwardChain)) != 1 {
				t.Fatalf("batches = %d, forward rules = %d; want the ruleset unchanged", k.batches, len(k.tagged(forwardChain)))
			}
			// Nothing stays queued: the next apply replaces the stale rule
			clear(k.fail)
			if err := c.ApplyScenarioRules(quietCtx(), "s1", testNetwork, testNodes); err != nil {
				t.Fatalf("ApplyScenarioRules after recovery: %v", err)
			}
			want, _ := buildScenarioRules(testNetwork, testNodes)
			if got := countTagged(k.tagged(forwardChain), "s1"); got != len(want.Forward) {
				t.Fatalf("forward holds %d rules of s1 after recovery, want %d", got, len(want.Forward))
			}
		})
	}
}

// TestTeardown removes only the scenario's own rules, is a no-op for a
// scenario never applied, and reports an unreadable or rejected ruleset.
func TestTeardown(t *testing.T) {
	t.Run("removes only its own rules", func(t *testing.T) {
		k := newFakeKernel()
		c := k.client(t, true)
		for _, id := range []string{"s1", "other"} {
			if err := c.ApplyScenarioRules(quietCtx(), id, testNetwork, testNodes); err != nil {
				t.Fatal(err)
			}
		}
		if err := c.Teardown(quietCtx(), "s1"); err != nil {
			t.Fatalf("Teardown: %v", err)
		}
		for _, bc := range baseChains {
			if n := countTagged(k.tagged(bc), "s1"); n != 0 {
				t.Errorf("%v %s still holds %d rules of s1", bc.family, bc.name, n)
			}
		}
		if countTagged(k.tagged(forwardChain), "other") == 0 {
			t.Error("Teardown removed another scenario's rules")
		}
	})
	t.Run("never applied is a no-op", func(t *testing.T) {
		k := newFakeKernel()
		if err := k.client(t, true).Teardown(quietCtx(), "s1"); err != nil {
			t.Fatalf("Teardown: %v", err)
		}
	})
	for name, typ := range map[string]uint16{"unreadable chains": unix.NFT_MSG_GETCHAIN, "rejected batch": unix.NFT_MSG_DELRULE} {
		t.Run(name, func(t *testing.T) {
			k := newFakeKernel()
			k.seed(forwardChain, mustTag(t, "s1"))
			k.fail[typ] = unix.EIO
			if err := k.client(t, true).Teardown(quietCtx(), "s1"); err == nil {
				t.Fatal("Teardown = nil, want an error")
			}
		})
	}
}

// TestReset drops the client's table in every family that has one, keeps
// other homes' and the legacy table, skips absent tables, and drops nothing
// when the ruleset cannot be read.
func TestReset(t *testing.T) {
	t.Run("drops only its own table", func(t *testing.T) {
		k := newFakeKernel()
		k.seed(forwardChain, mustTag(t, "s1"))
		k.seed(input6Chain, mustTag(t, "s1"))
		k.seedIn(TableName("other"), forwardChain, mustTag(t, "s1"))
		k.seedIn(legacyTable, forwardChain, mustTag(t, "s1"))
		k.tables[fakeTable{byte(nft.TableFamilyIPv4), "docker"}] = true
		if err := k.client(t, true).Reset(quietCtx()); err != nil {
			t.Fatalf("Reset: %v", err)
		}
		want := map[fakeTable]bool{
			{byte(nft.TableFamilyIPv4), "docker"}:           true,
			{byte(nft.TableFamilyIPv4), TableName("other")}: true,
			{byte(nft.TableFamilyIPv4), legacyTable}:        true,
		}
		if !reflect.DeepEqual(k.tables, want) {
			t.Fatalf("tables after Reset = %v, want %v", k.tables, want)
		}
	})
	t.Run("absent tables are a no-op", func(t *testing.T) {
		k := newFakeKernel()
		if err := k.client(t, true).Reset(quietCtx()); err != nil {
			t.Fatalf("Reset: %v", err)
		}
	})
	t.Run("unreadable ruleset drops nothing", func(t *testing.T) {
		k := newFakeKernel()
		k.seed(forwardChain, mustTag(t, "s1"))
		k.fail[unix.NFT_MSG_GETTABLE] = unix.EIO
		if err := k.client(t, true).Reset(quietCtx()); err == nil {
			t.Fatal("Reset = nil, want an error")
		}
		if len(k.tables) != 1 {
			t.Fatalf("tables = %v, want the heracles table kept", k.tables)
		}
	})
	t.Run("rejected batch", func(t *testing.T) {
		k := newFakeKernel()
		k.seed(forwardChain)
		k.fail[unix.NFT_MSG_DELTABLE] = unix.EBUSY
		if err := k.client(t, true).Reset(quietCtx()); err == nil {
			t.Fatal("Reset = nil, want an error")
		}
	})
}

// TestDropStale drops the tables of gone homes, the legacy one included,
// that still hold a Heracles rule, and keeps its own table, live homes'
// tables, empty or foreign-tagged ones and non-Heracles tables.
func TestDropStale(t *testing.T) {
	k := newFakeKernel()
	k.seed(forwardChain, mustTag(t, "s1"))
	k.seedIn(TableName("gone"), forwardChain, mustTag(t, "s1"))
	k.seedIn(TableName("gone"), input6Chain, mustTag(t, "s1"))
	k.seedIn(TableName("live"), forwardChain, mustTag(t, "s1"))
	k.seedIn(TableName("empty"), forwardChain)
	k.seedIn(TableName("other"), forwardChain, userdata.AppendString(nil, userdata.TypeComment, "not heracles"))
	k.seedIn(legacyTable, bridgeChain, mustTag(t, "old"))
	k.seedIn("docker", forwardChain, mustTag(t, "s1"))
	var asked []string
	live := func(home string) bool {
		asked = append(asked, home)
		return home == "live"
	}
	n, err := k.client(t, true).DropStale(quietCtx(), live)
	if err != nil {
		t.Fatalf("DropStale: %v", err)
	}
	if n != 3 {
		t.Fatalf("DropStale dropped %d tables, want 3 (gone in two families, legacy)", n)
	}
	want := map[fakeTable]bool{
		{byte(nft.TableFamilyIPv4), testTable}:          true,
		{byte(nft.TableFamilyIPv4), TableName("live")}:  true,
		{byte(nft.TableFamilyIPv4), TableName("empty")}: true,
		{byte(nft.TableFamilyIPv4), TableName("other")}: true,
		{byte(nft.TableFamilyIPv4), "docker"}:           true,
	}
	if !reflect.DeepEqual(k.tables, want) {
		t.Fatalf("tables after DropStale = %v, want %v", k.tables, want)
	}
	if slices.Contains(asked, testHome) {
		t.Fatalf("DropStale asked whether its own home is live: %v", asked)
	}
}

// TestDropStaleFailures drops nothing when the ruleset cannot be read and
// reports a rejected batch.
func TestDropStaleFailures(t *testing.T) {
	gone := func(string) bool { return false }
	for _, msg := range []uint16{unix.NFT_MSG_GETTABLE, unix.NFT_MSG_GETCHAIN, unix.NFT_MSG_GETRULE, unix.NFT_MSG_DELTABLE} {
		k := newFakeKernel()
		k.seedIn(legacyTable, forwardChain, mustTag(t, "old"))
		k.fail[msg] = unix.EIO
		if _, err := k.client(t, true).DropStale(quietCtx(), gone); err == nil {
			t.Errorf("DropStale with message %d failing = nil, want an error", msg)
		}
		if len(k.tables) != 1 {
			t.Errorf("tables = %v after message %d failed, want the legacy table kept", k.tables, msg)
		}
	}
	k := newFakeKernel()
	if n, err := k.client(t, false).DropStale(quietCtx(), gone); n != 0 || err != nil {
		t.Fatalf("DropStale on an empty ruleset = %d, %v", n, err)
	}
}
