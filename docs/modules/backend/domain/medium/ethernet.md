# domain/medium/ethernet

## Purpose

`backend/domain/medium/ethernet` is the switched-Ethernet medium, in the domain layer. It turns the scenario's wired links into veth pairs between the nodes' network namespaces, gives each veth its interface's MAC, address and gateway, conditions each direction of a link (delay, jitter, loss, corruption, rate), changes that conditioning while the scenario runs, and rewires the links of a node that got a new namespace. `orchestration/session` builds one `Manager` per scenario, drives it through the [medium](../medium.md) roles `Attacher` and `Teardowner`, and calls `RemoveNodeLinks`, `AttachNode` and `Condition` directly. The package reaches the kernel only through its `Linker` port, which [adapters/netlink](../../adapters/netlink.md) satisfies, and records every link it creates on a `medium.Ledger`. Wireless links are skipped: they belong to the wifi medium.

The API reference is generated from the package's doc comments.

## Data model

```mermaid
classDiagram
    class Manager {
        -lnk Linker
        -ends map~Endpoint, end~
        -ledger Ledger
        -links Link[]
        +Attach(ctx, netnsByNode, report) error
        +AttachNode(ctx, node, netnsByNode, report) error
        +RemoveNodeLinks(ctx, node) error
        +Teardown(ctx) error
        +Condition(ctx, node, iface, outbound, inbound, netnsByNode) Link
        +Links() Link[]
        +NodeLinks(node) Link[]
        +LinkAt(node, iface) Link
    }
    class Linker {
        <<interface>>
        +Create(ctx, spec) error
        +Remove(ctx, spec) error
        +Statistics(ctx, ref) LinkStatistics
        +SetConditioning(ctx, ref, c) error
    }
    class end {
        mac, address, gateway
        routes
    }
    class linkTag {
        spec LinkSpec
        a, b node names
    }
    class Ledger {
        <<domain/medium>>
    }
    class LinkSpec {
        <<adapters/netlink>>
        A, B Endpoint
    }
    Manager o-- Linker
    Manager *-- end
    Manager *-- Ledger
    Ledger o-- linkTag
    linkTag --> LinkSpec
```

| Type | Role |
| :--- | :--- |
| `Manager` | Owns the scenario's links as they are now (conditioning included), the addressing of every endpoint, and the ledger of created links. |
| `Linker` | The kernel port: create, remove, condition a veth pair and read an interface's counters. `Statistics` is not used by the `Manager`; the session reads link counters through the same port. |
| `end` | What one endpoint's veth carries: MAC, address, and the node's gateway with its routes when the gateway lies in that interface's subnet. Built once by `NewManager`. |
| `linkTag` | A created link's ledger tag: its `netlink.LinkSpec` and the two node names, so links can be removed by node without knowing the node's namespace. |
| `ErrNoWiredLink`, `ErrInvalidConditioning` | The two errors of `Condition` a caller can tell apart. |

A node listed in `addrInGuest` (a vm, which takes its address by DHCP inside the guest) gets no `end`: its veth stays unaddressed and keeps a kernel MAC. The MAC of every other interface is `schema.Node.EffectiveMAC`, and the gateway routes come from `schema.Node.GatewayRoutes` (see [schema](../../schema.md)).

## Data flows

### Wiring links

```mermaid
flowchart TD
    start["Attach or AttachNode"] --> next{"next link"}
    next -- "none left" --> done["return nil"]
    next -- "wireless" --> next
    next -- "wired" --> spec["specFor: resolve both namespaces, add addressing and egress"]
    spec --> valid["LinkSpec.Validate"]
    valid --> create["Linker.Create"]
    create --> ledger["Ledger.Add with linkTag"]
    ledger --> next
    spec -- error --> rollback
    valid -- error --> rollback
    create -- error --> rollback["remove the links this call created"]
    rollback --> fail["return link index and error, joined with any removal error"]
```

`Attach` wires every link; `AttachNode` wires only the links touching one node, after `RemoveNodeLinks` removed them from its old namespace. Both report each link they create to the caller's `report` (`link a:eth1 - b:eth1 created`), which may be nil. Both use the links as they are now, so a rewired node keeps any conditioning changed at run time. Each endpoint's egress is the direction leaving it: `AToB` on A, `BToA` on B. On failure only the links created by this call are removed (identified by their A interface), so a failed rewire never unwires the rest of the topology. A link the rollback cannot remove stays on the ledger for `Teardown`, and its removal error is joined to the returned one.

### Conditioning a running link

```mermaid
sequenceDiagram
    participant S as orchestration/session
    participant M as Manager
    participant L as Linker
    S->>M: Condition(ctx, node, iface, outbound, inbound, netnsByNode)
    M->>M: find the wired link at node:iface, orient outbound and inbound
    M->>M: specFor and Validate
    M->>L: SetConditioning(A, A egress)
    M->>L: SetConditioning(B, B egress)
    alt B fails
        M->>L: SetConditioning(A, old A egress)
    end
    M-->>S: the link as it now is
```

`outbound` is what the frames leaving the named endpoint are subjected to, `inbound` what the frames arriving at it are subjected to; the `Manager` maps them onto `AToB` and `BToA` whichever end was named. A zero value lifts that direction. The new values are stored only once both ends are set, and the whole call holds the `Manager`'s lock. If B fails, A is restored; if that also fails, both errors are returned.

### Removing links

`Teardown` releases every link on the ledger, newest first. `RemoveNodeLinks` releases the links whose tag names the node, newest first, and keeps the others. Both are best-effort: every removal is attempted, the first error is returned, and the ledger runs the releases without the caller's cancellation.

## Boundaries

- **Config:** none read directly. The netlink client it is given queues each conditioned direction up to [`[ethernet] netem_limit`](../../../../config-reference.md) frames.
- **Host resources:** veth pairs, their addresses and routes, netem qdiscs and taps inside node namespaces, all created and removed by the `Linker`.
- **Logging:** none. Every failure, including a failed rollback or undo, is returned to the session, which logs it; the adapters trace their kernel calls through the logger in the context.

## Invariants and errors

- Only wired links (`schema.Link.Kind` is ethernet) are wired, conditioned or found by `LinkAt`.
- The `Manager` keeps its own copy of the links; `Links` and `NodeLinks` return copies.
- `Attach` and `AttachNode` either succeed or remove the links they created; their error names the index of the failing link, and a link whose removal failed stays on the ledger.
- A node missing from `netnsByNode` is an error; `Condition` returns `ErrNoWiredLink` for an endpoint with no wired link and wraps `ErrInvalidConditioning` around the netlink validation error of values the link cannot take. Any failed `Condition` leaves the link's stored conditioning unchanged.
- Removals are best-effort and return the first error; a link whose removal failed stays on the ledger.

## Tests

- T1/T2: `ethernet_test.go`, with a fake `Linker` that records calls and fails chosen ones; it also pins the scenario's conditioning bound and tap-name reservation to the netlink adapter's.
- T4: `ethernet_integration_test.go` (`//go:build integration`, root) wires an addressed, conditioned link between two real namespaces, changes its conditioning, and checks the kernel after teardown.
