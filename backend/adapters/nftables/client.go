// Package nftables programs one scenario's packet-filter rules into its
// Heracles instance's own nftables base chains on the host, in the table
// heracles-<home> of each family: egress in `ip heracles-<home> forward`,
// control-plane access in `ip heracles-<home> input` and
// `ip6 heracles-<home> input`, and the anti-spoof drops in
// `bridge heracles-<home> prerouting`. Instances of different homes on one
// host never touch each other's tables.
package nftables

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"

	"heracles/backend/logging"

	nft "github.com/google/nftables"
	"github.com/google/nftables/expr"
	"github.com/mdlayher/netlink"
	"golang.org/x/sys/unix"
)

// baseChain is one of Heracles's base chains, in the client's table of its
// family, created with an accept policy.
type baseChain struct {
	family   nft.TableFamily
	name     string
	hook     *nft.ChainHook
	priority *nft.ChainPriority
}

// tablePrefix starts the name of every home's table.
const tablePrefix = "heracles-"

// homePattern is the shape of a home id a table name may carry.
var homePattern = regexp.MustCompile(`^[0-9a-z]{1,32}$`)

// TableName is the table of home's rules in every family.
func TableName(home string) string {
	return tablePrefix + home
}

// tableHome returns the home id a Heracles table name carries; ok is false
// for a table Heracles does not name.
func tableHome(name string) (home string, ok bool) {
	home, found := strings.CutPrefix(name, tablePrefix)
	return home, found && homePattern.MatchString(home)
}

// The chains a scenario's rules live in: forward ahead of Docker's filter
// chains (priority 0), input in both families, and the bridge family's
// prerouting at its filter priority (-200).
var (
	forwardChain = baseChain{nft.TableFamilyIPv4, "forward", nft.ChainHookForward, nft.ChainPriorityRef(-10)}
	inputChain   = baseChain{nft.TableFamilyIPv4, "input", nft.ChainHookInput, nft.ChainPriorityFilter}
	input6Chain  = baseChain{nft.TableFamilyIPv6, "input", nft.ChainHookInput, nft.ChainPriorityFilter}
	bridgeChain  = baseChain{nft.TableFamilyBridge, "prerouting", nft.ChainHookPrerouting, nft.ChainPriorityRef(-200)}
	baseChains   = []baseChain{forwardChain, inputChain, input6Chain, bridgeChain}
)

// Client programs scenario rules into table through one nft.Conn. mu makes
// each method's reads and queue-then-Flush one batch; bridgeFilter, set by
// Probe, records whether the kernel has nftables for the bridge family.
type Client struct {
	conn         *nft.Conn
	table        string
	mu           sync.Mutex
	bridgeFilter bool
}

// socketBuffer bounds the netlink messages waiting on the socket, in bytes. A
// batch is sent whole and the kernel answers each of its messages before the
// first is read, so the default fails on a few hundred rules, after having
// applied them. Memory is used only while messages wait.
const socketBuffer = 16 << 20

// growBuffers sizes conn's buffers for the largest batch.
func growBuffers(conn *netlink.Conn) error {
	return errors.Join(conn.SetReadBuffer(socketBuffer), conn.SetWriteBuffer(socketBuffer))
}

// New returns a Client for the rules of home (a home id: 1 to 32 lowercase
// letters and digits), kept in TableName(home); it contacts nothing until
// its first call.
func New(home string) (*Client, error) {
	if !homePattern.MatchString(home) {
		return nil, fmt.Errorf("nftables: home id %q is not 1 to 32 lowercase letters and digits", home)
	}
	conn, err := nft.New(nft.WithSockOptions(growBuffers))
	if err != nil {
		return nil, fmt.Errorf("nftables: connect: %w", err)
	}
	return &Client{conn: conn, table: TableName(home)}, nil
}

// Probe reads the ruleset, so a host without netfilter access fails at
// startup, and finds whether the kernel filters the bridge family by creating
// Heracles's bridge table there. A kernel without the family
// (EAFNOSUPPORT, or EOPNOTSUPP on newer kernels) still runs every scenario,
// only without the anti-spoof chain, logged once at warn; any other failure
// is returned.
func (c *Client) Probe(ctx context.Context) error {
	if _, err := c.conn.ListTablesOfFamily(nft.TableFamilyIPv4); err != nil {
		return fmt.Errorf("nftables: read the ruleset (CAP_NET_ADMIN needed): %w", err)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.conn.AddTable(&nft.Table{Family: nft.TableFamilyBridge, Name: c.table})
	err := c.conn.Flush()
	// Only a missing family disables the chain; any other failure stops startup
	if err != nil && !errors.Is(err, unix.EAFNOSUPPORT) && !errors.Is(err, unix.EOPNOTSUPP) {
		return fmt.Errorf("nftables: create the bridge table: %w", err)
	}
	c.bridgeFilter = err == nil
	if !c.bridgeFilter {
		logging.FromContext(ctx, nil).Warn("kernel has no nftables bridge family: egress grants are not pinned to their owner's veth",
			"kernel_option", "CONFIG_NF_TABLES_BRIDGE")
	}
	logging.Trace(ctx, nil, "nftables probed", "bridge_filter", c.bridgeFilter)
	return nil
}

// chains returns the base chains this host can hold: all of them, or all but
// the bridge chain when the kernel has no bridge family.
func (c *Client) chains() []baseChain {
	if c.bridgeFilter {
		return baseChains
	}
	return baseChains[:len(baseChains)-1]
}

// ApplyScenarioRules replaces scenarioID's rules with the set built from
// network and nodes in one batch, so the scenario is never unfiltered in
// between. It fails on an invalid grant, an id that cannot tag a rule, an
// unreadable ruleset or a rejected batch, and then changes nothing.
func (c *Client) ApplyScenarioRules(ctx context.Context, scenarioID string, network ScenarioNetwork, nodes []NodeEgress) error {
	rules, err := buildScenarioRules(network, nodes)
	if err != nil {
		return fmt.Errorf("nftables: %w", err)
	}
	tag, err := ruleTag(scenarioID)
	if err != nil {
		return fmt.Errorf("nftables: %w", err)
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	// Read every chain before queueing, so an early return leaves nothing queued
	existing := make(map[baseChain][]*nft.Rule, len(baseChains))
	for _, bc := range c.chains() {
		if existing[bc], err = c.listRules(ctx, bc); err != nil {
			return err
		}
	}

	// Delete the old rules and add the new ones in the same batch
	deleted := 0
	for _, bc := range c.chains() {
		table, chain := c.queueChain(bc)
		deleted += c.queueDeleteTagged(existing[bc], scenarioID)
		c.queueRules(table, chain, tag, rules.forChain(bc))
	}
	if err := c.conn.Flush(); err != nil {
		return fmt.Errorf("nftables: apply scenario %q rules: %w", scenarioID, err)
	}
	antiSpoof := 0
	if c.bridgeFilter {
		antiSpoof = len(rules.Bridge)
	}
	logging.Trace(ctx, nil, "scenario rules applied", "scenario", scenarioID, "subnet", network.Subnet,
		"bridge", network.Bridge, "nodes", len(nodes), "replaced_rules", deleted,
		"forward_rules", len(rules.Forward), "input_rules", len(rules.Input)+len(rules.Input6),
		"anti_spoof_rules", antiSpoof)
	return nil
}

// Teardown deletes every rule tagged with scenarioID from Heracles's chains,
// attempting every chain even when another cannot be read, and returns the
// joined errors. A scenario with no rules is a no-op.
func (c *Client) Teardown(ctx context.Context, scenarioID string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	var errs []error
	deleted := 0
	for _, bc := range c.chains() {
		rules, err := c.listRules(ctx, bc)
		errs = append(errs, err)
		deleted += c.queueDeleteTagged(rules, scenarioID)
	}
	// Always flush, so no queued delete outlives this call
	errs = append(errs, c.conn.Flush())
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("nftables: teardown scenario %q: %w", scenarioID, err)
	}
	logging.Trace(ctx, nil, "scenario rules removed", "scenario", scenarioID, "rules", deleted)
	return nil
}

// Reset drops the client's table in every family, discarding the rules a
// crashed previous run of this home left behind; it is meant for startup,
// before any deploy. A table already absent is skipped; it fails on an
// unreadable ruleset or a rejected batch.
func (c *Client) Reset(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	// Find the families holding the table before queueing any drop
	var present []nft.TableFamily
	for _, family := range c.families() {
		tables, err := c.conn.ListTablesOfFamily(family)
		if err != nil {
			return fmt.Errorf("nftables: reset: list tables: %w", err)
		}
		if slices.ContainsFunc(tables, func(t *nft.Table) bool { return t.Name == c.table }) {
			present = append(present, family)
		}
	}

	for _, family := range present {
		c.conn.DelTable(&nft.Table{Family: family, Name: c.table})
	}
	if err := c.conn.Flush(); err != nil {
		return fmt.Errorf("nftables: reset stale rules: %w", err)
	}
	logging.Trace(ctx, nil, "stale scenario rules reset", "table", c.table, "tables", len(present))
	return nil
}

// DropStale drops every other home's Heracles table that still holds a
// Heracles rule while live reports that its home owns nothing on the host any
// more, and returns how many it dropped. Such rules name subnets the daemon may hand to a new network,
// where they would filter traffic they were never meant for; a table whose
// home is live, or that holds no Heracles rule, is kept. It fails on an
// unreadable ruleset or a rejected batch, and then drops nothing.
func (c *Client) DropStale(ctx context.Context, live func(home string) bool) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	var stale []*nft.Table
	for _, family := range c.families() {
		found, err := c.staleTables(family, live)
		if err != nil {
			return 0, fmt.Errorf("nftables: drop stale tables: %w", err)
		}
		stale = append(stale, found...)
	}
	for _, t := range stale {
		c.conn.DelTable(t)
	}
	if err := c.conn.Flush(); err != nil {
		return 0, fmt.Errorf("nftables: drop stale tables: %w", err)
	}
	logging.Trace(ctx, nil, "stale tables of other homes dropped", "tables", len(stale))
	return len(stale), nil
}

// staleTables returns family's Heracles tables of other homes that live
// reports gone and that still hold a Heracles rule.
func (c *Client) staleTables(family nft.TableFamily, live func(string) bool) ([]*nft.Table, error) {
	tables, err := c.conn.ListTablesOfFamily(family)
	if err != nil {
		return nil, fmt.Errorf("list tables: %w", err)
	}
	var candidates []*nft.Table
	for _, t := range tables {
		if home, ok := tableHome(t.Name); ok && t.Name != c.table && !live(home) {
			candidates = append(candidates, t)
		}
	}
	if len(candidates) == 0 {
		return nil, nil
	}
	chains, err := c.conn.ListChainsOfTableFamily(family)
	if err != nil {
		return nil, fmt.Errorf("list chains: %w", err)
	}
	var stale []*nft.Table
	for _, t := range candidates {
		held, err := c.holdsHeraclesRule(t, chains)
		if err != nil {
			return nil, err
		}
		if held {
			stale = append(stale, &nft.Table{Family: family, Name: t.Name})
		}
	}
	return stale, nil
}

// holdsHeraclesRule reports whether any of chains in table t holds a rule
// tagged by Heracles.
func (c *Client) holdsHeraclesRule(t *nft.Table, chains []*nft.Chain) (bool, error) {
	for _, ch := range chains {
		if ch.Table == nil || ch.Table.Name != t.Name {
			continue
		}
		rules, err := c.conn.GetRules(ch.Table, ch)
		if err != nil {
			return false, fmt.Errorf("list rules of %s %s: %w", t.Name, ch.Name, err)
		}
		if slices.ContainsFunc(rules, func(r *nft.Rule) bool { return heraclesTagged(r.UserData) }) {
			return true, nil
		}
	}
	return false, nil
}

// families returns the families of the base chains this host can hold, once
// each.
func (c *Client) families() []nft.TableFamily {
	var out []nft.TableFamily
	for _, bc := range c.chains() {
		if !slices.Contains(out, bc.family) {
			out = append(out, bc.family)
		}
	}
	return out
}

// queueRules queues one tagged rule per expression list, in order.
func (c *Client) queueRules(table *nft.Table, chain *nft.Chain, tag []byte, exprs [][]expr.Any) {
	for _, e := range exprs {
		c.conn.AddRule(&nft.Rule{Table: table, Chain: chain, UserData: tag, Exprs: e})
	}
}

// queueDeleteTagged queues a delete for each rule tagged with scenarioID and
// returns how many it queued.
func (c *Client) queueDeleteTagged(rules []*nft.Rule, scenarioID string) int {
	n := 0
	for _, r := range rules {
		if taggedWith(r.UserData, scenarioID) {
			// DelRule fails only on a rule without a handle, which a listed rule always has
			_ = c.conn.DelRule(r)
			n++
		}
	}
	return n
}

// queueChain queues the creation of bc and its table, a no-op for those that
// exist, and returns them.
func (c *Client) queueChain(bc baseChain) (*nft.Table, *nft.Chain) {
	table := c.conn.AddTable(&nft.Table{Family: bc.family, Name: c.table})
	policy := nft.ChainPolicyAccept
	chain := c.conn.AddChain(&nft.Chain{
		Name:     bc.name,
		Table:    table,
		Type:     nft.ChainTypeFilter,
		Hooknum:  bc.hook,
		Priority: bc.priority,
		Policy:   &policy,
	})
	return table, chain
}

// listRules lists the rules of bc; an absent table or chain has none, and any
// read error is returned.
func (c *Client) listRules(ctx context.Context, bc baseChain) ([]*nft.Rule, error) {
	chains, err := c.conn.ListChainsOfTableFamily(bc.family)
	if err != nil {
		return nil, fmt.Errorf("nftables: list %s chains: %w", bc.name, err)
	}
	i := slices.IndexFunc(chains, func(ch *nft.Chain) bool {
		return ch.Table != nil && ch.Table.Name == c.table && ch.Name == bc.name
	})
	if i < 0 {
		logging.Trace(ctx, nil, "chain absent", "family", bc.family, "chain", bc.name)
		return nil, nil
	}
	rules, err := c.conn.GetRules(chains[i].Table, chains[i])
	if err != nil {
		return nil, fmt.Errorf("nftables: list %s rules: %w", bc.name, err)
	}
	logging.Trace(ctx, nil, "chain rules listed", "family", bc.family, "chain", bc.name, "rules", len(rules))
	return rules, nil
}
