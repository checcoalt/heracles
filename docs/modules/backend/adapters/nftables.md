# adapters/nftables

## Purpose

`backend/adapters/nftables` programs a scenario's network boundary into the host's netfilter ruleset: which nodes may originate connections beyond the scenario (egress), which host ports they may reach (host access), and the anti-spoof drops that keep each grant on its owner's wire. It sits in the adapter layer. `domain/deployment` drives it through its `EgressRules` port, implemented in production by `deployment.HostBoundary`, which pairs the `Client` with the netlink client; `cmd/heracles` builds the client for its home, probes it at startup and, before serving, resets its own stale rules and drops the tables of homes that own nothing on the host any more. It talks to the kernel only through the `google/nftables` SDK over `NETLINK_NETFILTER`, with no `nft` or `iptables` command. Every operation takes a `context.Context` and traces its outcome at `TRACE` on the logger the context carries; errors are returned wrapped, and the callers log them (see [logging](../logging.md)).

The API reference is generated from the package's doc comments.

## Data model

```mermaid
classDiagram
    class Client {
        -conn nft.Conn
        -table string
        -mu Mutex
        -bridgeFilter bool
        +Probe(ctx) error
        +ApplyScenarioRules(ctx, scenarioID, network, nodes) error
        +Teardown(ctx, scenarioID) error
        +Reset(ctx) error
        +DropStale(ctx, live) int, error
    }
    class ScenarioNetwork {
        +Subnet Prefix
        +Bridge string
    }
    class NodeEgress {
        +IP Addr
        +Veth string
        +Mode EgressMode
        +Allow Destination[]
        +HostAccess Destination[]
        -validate() error
    }
    class Destination {
        +Prefix Prefix
        +Port uint16
    }
    class EgressMode {
        <<enumeration>>
        none
        internet
        allowlist
    }
    class scenarioRules {
        +Forward
        +Input
        +Input6
        +Bridge
        -forChain(baseChain)
        -addGrant(bridge, node)
    }
    class baseChain {
        -family
        -name
        -hook
        -priority
    }
    Client ..> ScenarioNetwork : receives
    Client ..> NodeEgress : receives
    Client ..> scenarioRules : builds
    Client ..> baseChain : writes into
    NodeEgress *-- Destination
    NodeEgress --> EgressMode
    scenarioRules ..> baseChain : one list per chain
```

| Type | Role |
| :--- | :--- |
| `Client` | Holds one `nft.Conn` and the name of its home's table, `TableName(home)`; serializes each operation so its reads and its batch are not interleaved with another's. Knows whether the kernel filters the bridge family. |
| `ScenarioNetwork` | The scenario's management network: its IPv4 subnet and the host bridge carrying it. |
| `NodeEgress` | One node's resolved grant: address, host-side veth, mode, and its `Allow` (through the host) and `HostAccess` (on the host) destinations. |
| `Destination` | An IPv4 address or network and a TCP port; `ParseDestination` reads `IPv4[/CIDR]:port`. |
| `scenarioRules` | The rule lists a scenario puts in each base chain, in evaluation order. |
| `baseChain` | One of Heracles's four base chains: family, name, hook and priority. |

The four base chains live in the table of the client's home, `heracles-<home>` in their family (the home id is `deployment.HomeID`: 8 hex digits), each with an accept policy: an accept hands the packet on to the host's other chains (Docker's included), a drop is final.

| Chain | Hook, priority | Rules of a scenario, in order |
| :--- | :--- | :--- |
| `ip heracles-<home> forward` | forward, -10 | accept established/related to or from the subnet; drop subnet-to-subnet; accept each grant (`internet`: any traffic from the node; `allowlist`: TCP to each `Allow` entry); drop the rest from the subnet |
| `ip heracles-<home> input` | input, filter | accept established/related from the subnet; accept TCP to each `HostAccess` entry; drop the rest from the subnet |
| `ip6 heracles-<home> input` | input, filter | drop new connections arriving on the scenario bridge (only when the bridge is known) |
| `bridge heracles-<home> prerouting` | prerouting, -200 | per granted node, drop IPv4 frames carrying its address that enter the bridge on any port but its veth |

Grants anchor to the scenario bridge as input interface, because a routed packet reaches the forward and input hooks with the bridge as its input interface. The bridge chain then pins each granted address to the owner's veth, so a node forging another's address cannot borrow its grant. Every rule carries the comment `heracles:<scenario id>`, which is how a scenario's rules are found again.

## Data flows

### Applying a scenario's rules

```mermaid
sequenceDiagram
    participant D as domain/deployment
    participant C as Client
    participant K as Kernel netfilter
    D->>C: ApplyScenarioRules(ctx, id, network, nodes)
    C->>C: buildScenarioRules, ruleTag
    alt invalid grant or id
        C-->>D: error, nothing sent
    end
    loop each base chain the host supports
        C->>K: list chains of the family, then the chain's rules
    end
    alt a read fails
        C-->>D: error, nothing queued
    end
    C->>K: one batch that creates tables and chains, deletes the id's rules, adds the new ones
    K-->>C: all applied, or none
    C-->>D: nil or error
```

`ApplyScenarioRules` validates and builds every rule before touching the kernel, then reads every chain before queueing anything, so a failure leaves nothing pending on the connection. The deletion of the old rules and the addition of the new ones travel in the same batch, which the kernel applies atomically: the scenario is never unfiltered in between, and a re-apply replaces the rules instead of doubling them. `domain/deployment` applies the subnet-wide boundary (no nodes) as soon as the network exists, then the full set once every node's address and veth are known, and again whenever the node set changes.

### Teardown and reset

`Teardown` lists every chain, queues a delete for each rule tagged with the scenario, and always flushes what it queued, even when one chain could not be read; it returns the joined errors. A scenario with no rules is a no-op. `Reset` runs at startup, before any deploy: it lists the tables of each family and drops its own home's table wherever it exists, discarding whatever a crashed previous run of this home left behind; the next apply recreates the tables. Another home's table is never reset: it belongs to another instance on the same host.

### Several instances on one host

Each Heracles instance (one per home, see `deployment.HomeID`) keeps its rules in its own `heracles-<home>` tables. A netfilter hook runs every base chain registered on it, table by table, and a drop in any of them is final, so two homes' rules never interfere: each one's rules match only its own scenario subnets and bridges, which the daemon never hands to two live networks at once. Within a table, rules are still found by their `heracles:<scenario id>` comment, so two homes may both run a scenario named `demo`.

A table whose home is gone (the home was deleted or moved, or an older binary's legacy `heracles` table, read as home `""`) is a hazard: its subnets may be handed to a new network, which its drops would then filter. `DropStale` runs at startup after the instance's own sweep: for each family, it drops every Heracles table of another home that `live` reports gone and that still holds a rule tagged `heracles:`. `cmd/heracles` passes the Docker census as `live`: a home is live while it owns any labelled container or scenario network, and every deploy creates the network before it installs any rule. An empty table, or one whose home is live, is kept. A table that another instance starts filling between the census and the drop would lose its rules until that instance's next apply; the window is a few milliseconds at one instance's startup.

### Probe

`Probe` lists the IPv4 tables, so a host without netfilter access fails at startup rather than at the first deploy. It then creates the bridge-family table: if the kernel lacks the family (no `CONFIG_NF_TABLES_BRIDGE`, reported as `EAFNOSUPPORT` or, on newer kernels, `EOPNOTSUPP`), the client leaves the bridge chain out of every later operation and logs one warning. Scenarios still run, without the anti-spoof drops. Any other failure is returned, so a transient error never disables the anti-spoof chain silently.

## Boundaries

- **Configuration:** none; the package reads no `config.toml` key (see [configuration reference](../../../config-reference.md)).
- **Host resources:** the netfilter tables `ip heracles-<home>`, `ip6 heracles-<home>` and `bridge heracles-<home>` and their base chains. They need `CAP_NET_ADMIN`. Teardown leaves the tables and chains in place, empty; `Reset` removes them; another instance's `DropStale` removes them once their home owns nothing on the host and they still hold a rule.
- **Collaborators:** `domain/deployment` supplies the network, the nodes' addresses and their veths (resolved by the netlink adapter), and parses allowlist entries with `ParseDestination`.

## Invariants and errors

- Each operation is serialized on the client and sent as one kernel batch: it applies whole or not at all.
- A failed apply leaves the ruleset unchanged, including the scenario's previous rules.
- Rules are found by their `heracles:<id>` comment in the client's own table only; another scenario's rules, another home's tables (except a gone home's, through `DropStale`), and other tools' rules, are never touched.
- `New` refuses a home id that is not 1 to 32 lowercase letters and digits, so a table name always reads back to its home.
- Every grant is IPv4, inside the scenario subnet, and, unless its mode is `none`, carries the veth that anchors it; allow entries require mode `allowlist`. A grant that breaks any of these is rejected before any kernel call.
- A scenario id must be non-empty and fit the 255-byte comment with its `heracles:` prefix.
- Read errors are returned, never taken for an absent chain.

## Tests

- T1 (`rules_test.go`): every expression builder, `ParseDestination`, grant validation, the exact rule lists per chain, and the comment tag.
- T2 (`client_test.go`, with the in-memory kernel of `fakekernel_test.go` behind `nft.WithTestDial`): probe, apply, replace, teardown, reset (only the own table goes) and `DropStale` (gone homes and the legacy table with Heracles rules go; live, empty, foreign-tagged and non-Heracles tables stay), including read failures and rejected batches, without root; `tableHome` and `New`'s home validation.
- T4 (`client_integration_test.go`, `egress_integration_test.go`, `-tags integration`, root): the rules in a real kernel, and real packets through a bridge: a granted node gets out, an ungranted one does not, a forged source is dropped; two homes' tables with the same scenario id survive each other's `Reset`, and `DropStale` removes a gone home's. The tests use their own home ids (`itest`, `itestother`), so they never touch a running instance's table.
