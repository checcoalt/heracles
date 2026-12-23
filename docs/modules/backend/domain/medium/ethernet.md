# domain/medium/ethernet

## Purpose

`backend/domain/medium/ethernet` is the switched-Ethernet medium, in the domain layer. It gives every node its declared wired interfaces, each with its MAC, address and gateway: as one end of a veth pair when a link plugs into it, and as a card with no cable otherwise. It conditions each direction of a link (delay, jitter, loss, corruption, rate), changes that conditioning while the scenario runs, and moves cables as nodes stop and come back. An interface belongs to its node and lives as long as the node runs; a cable stands only while both its nodes do. `orchestration/session` builds one `Manager` per scenario, drives it through the [medium](../medium.md) roles `Attacher` and `Teardowner`, and calls `DetachNode`, `AttachNode` and `Condition` directly. The package reaches the kernel only through its `Linker` port, which [adapters/netlink](../../adapters/netlink.md) satisfies, and records every cable and uncabled interface it creates on a `medium.Ledger`. Wireless links are skipped: they belong to the wifi medium.


## Data model

```mermaid
classDiagram
    class Manager {
        -lnk Linker
        -ends map~Endpoint, end~
        -wired Endpoint[]
        -ledger Ledger
        -links Link[]
        +Attach(ctx, netnsByNode, report) error
        +AttachNode(ctx, node, netnsByNode, report) error
        +DetachNode(ctx, node, netnsByNode) error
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
        +CreateUnplugged(ctx, endpoint) error
        +RemoveInNetns(ctx, ref) error
        +Statistics(ctx, ref) LinkStatistics
        +SetConditioning(ctx, ref, c) error
    }
    class end {
        mac, address, gateway
        routes
        bridge
    }
    class plugs {
        Endpoint[]
    }
    class Ledger {
        <<domain/medium>>
    }
    Manager o-- Linker
    Manager *-- end
    Manager *-- Ledger
    Ledger o-- plugs
```

| Type | Role |
| :--- | :--- |
| `Manager` | Owns the scenario's links as they are now (conditioning included), the wired interfaces of every node with their addressing, and the ledger of what stands at each. |
| `Linker` | The kernel port: create, remove and condition a veth pair, create and remove an uncabled interface, and read an interface's counters. `Statistics` is not used by the `Manager`; the session reads link counters through the same port. |
| `end` | What one interface carries, cabled or not: MAC, address, and the node's gateway with its routes when the gateway lies in that interface's subnet. Built once by `NewManager`. |
| `plugs` | A ledger tag: the endpoints a resource realises, two for a cable and one for an uncabled interface. It answers what stands at an interface, and lets a node's be removed without knowing its namespace. |
| `ErrNoWiredLink`, `ErrNotWired`, `ErrInvalidConditioning` | The errors of `Condition` a caller can tell apart. |

A node listed in `guestBridges` (a vm, whose guest takes its address by DHCP) has only a bridge name in its `end`: its interfaces stay unaddressed and keep a kernel MAC, and one that is replaced while the node runs joins that bridge again, so the guest never notices. The MAC of every other interface is `schema.Node.EffectiveMAC`, and the gateway routes come from `schema.Node.GatewayRoutes` (see [schema](../../schema.md)).

## Data flows

### Wiring links and filling the rest

```mermaid
flowchart TD
    start["Attach or AttachNode"] --> next{"next link"}
    next -- "wireless, or a node is down (AttachNode)" --> next
    next -- "wired" --> spec["specFor: both namespaces, addressing, egress; validate"]
    spec --> free["remove the uncabled interfaces at its two ends"]
    free --> create["Linker.Create, Ledger.Add"]
    create --> next
    next -- "none left" --> fill["every wired interface with nothing on the ledger: Linker.CreateUnplugged, Ledger.Add"]
    fill --> done["return"]
```

An uncabled interface is present, up and addressed, and has no carrier, like a card with no cable in it. A cable takes the place of the uncabled interfaces at its ends, which are removed just before it is created, so the names never clash.

`Attach` wires every link at the deploy, needs the namespace of every linked node, then fills the interfaces no link plugs into on each node it was given; after a failure `Teardown` removes what it created. `AttachNode` wires one node again after it got a fresh namespace. It removes what the node had, wires the links whose two nodes are both in `netnsByNode`, and fills every other interface of those nodes. A link to a node that is down stays out until that node's own `AttachNode`. When a link fails, the links of that call are removed and their interfaces are left uncabled, so a node always has its interfaces. Both report each creation to the caller's `report` (`link a:eth1 - b:eth1 created`, `interface a:eth2 created, no cable`), which may be nil, and use the links as they are now, so a rewired node keeps any conditioning changed at run time. Each endpoint's egress is the direction leaving it: `AToB` on A, `BToA` on B.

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

`DetachNode` serves a node that stops or has exited: it removes the node's interfaces and cables, then gives its neighbours in `netnsByNode` their own ends back, uncabled. The node's own namespace is not needed, since it may be gone. `Teardown` releases everything on the ledger, newest first. Both are best-effort: every removal is attempted, and the ledger runs the releases without the caller's cancellation.

## Boundaries

- **Config:** none read directly. The netlink client it is given queues each conditioned direction up to [`[ethernet] netem_limit`](../../../../config-reference.md) frames.
- **Host resources:** veth pairs and uncabled interfaces, their addresses and routes, netem qdiscs and taps inside node namespaces, all created and removed by the `Linker`.
- **Logging:** none. Every failure, including a failed rollback or undo, is returned to the session, which logs it; the adapters trace their kernel calls through the logger in the context.

## Invariants and errors

- Only wired links (`schema.Link.Kind` is ethernet) are wired, conditioned or found by `LinkAt`.
- The `Manager` keeps its own copy of the links; `Links` and `NodeLinks` return copies.
- After `Attach`, `AttachNode` or `DetachNode`, every wired interface of every node in `netnsByNode` exists, cabled or not, except where the kernel refused one, which the error names. At most one ledger entry realises an endpoint.
- What a failed `Attach` created stays for `Teardown`, and a failed `AttachNode` leaves none of its links; the error names the index of the failing link.
- The calls that create and remove interfaces run one at a time.
- A linked node missing from `netnsByNode` is an error for `Attach`. `Condition` returns `ErrNoWiredLink` for an endpoint with no wired link, `ErrNotWired` for a link whose cable is out because a node is down, and wraps `ErrInvalidConditioning` around the netlink validation error of values the link cannot take. Any failed `Condition` leaves the link's stored conditioning unchanged.
- Removals are best-effort and return the first error; what could not be removed stays on the ledger for `Teardown`.

## Tests

- T1/T2: `ethernet_test.go`, with a fake `Linker` that records calls and fails chosen ones; it also pins the scenario's conditioning bound and tap-name reservation to the netlink adapter's.
- T4: `ethernet_integration_test.go` (`//go:build integration`, root) wires an addressed, conditioned link between two real namespaces, changes its conditioning, and checks the kernel after teardown; a second test follows an interface through its cable's end, the neighbour's death and the cable's return, checking its address and carrier at each step.
