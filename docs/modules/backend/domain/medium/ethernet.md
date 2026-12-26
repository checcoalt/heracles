# domain/medium/ethernet

## Purpose

`backend/domain/medium/ethernet` is the switched-Ethernet medium, in the domain layer. It gives every node its declared wired interfaces, each with its MAC, address and gateway: as one end of a veth pair when a link plugs into it, and as a card with no cable otherwise. It conditions each direction of a link (delay, jitter, loss, corruption, rate), changes that conditioning while the scenario runs, and moves cables as nodes stop and come back. An interface belongs to its node and lives as long as the node runs; a cable stands only while both its nodes do. `orchestration/session` builds one `Manager` per scenario, calls its `Attach` and `Teardown` with those of the other [media](../medium.md), `DetachNode` for a node that ended and `Condition` for one link. The package reaches the kernel only through its `Linker` port, which [adapters/netlink](../../adapters/netlink.md) satisfies, and records every cable and uncabled interface it creates on a `medium.Ledger`. Wireless links are skipped: they belong to the wifi medium.


## Data model

```mermaid
classDiagram
    class Manager {
        -lnk Linker
        -ends map~Endpoint, end~
        -wired Endpoint[]
        -ledger Ledger
        -capture Capture
        -declared Link[]
        -links Link[]
        +Attach(ctx, netnsByNode, report) Fault[]
        +DetachNode(ctx, node, netnsByNode) Fault[]
        +Teardown(ctx) error
        +Condition(ctx, end, outbound, inbound, locate) Link
        +NodeLinks(node) Link[]
        +Links() LinkState[]
    }
    class Linker {
        <<interface>>
        +Create(ctx, spec, tapped) error
        +Remove(ctx, spec) error
        +CreateUnplugged(ctx, endpoint) error
        +RemoveInNetns(ctx, ref) error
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
| `Manager` | Owns the scenario's links as they are now (conditioning included) beside the declared ones, what captures their cables, the wired interfaces of every node with their addressing, and the ledger of what stands at each. |
| `LinkState` | A wired link as it was deployed and as it is now, for the status. |
| `Capture` | What a recorded session gives `NewManager`: called for each cable once its ends have their taps and before they carry anything, it opens their captures. |
| `Linker` | The kernel port: create, remove and condition a veth pair, and create and remove an uncabled interface. |
| `end` | What one interface carries, cabled or not: MAC, address, and the node's gateway with its routes when the gateway lies in that interface's subnet. Built once by `NewManager`. |
| `plugs` | A ledger tag: the endpoints a resource realises, two for a cable and one for an uncabled interface. It answers what stands at an interface, and lets a node's be removed without knowing its namespace. |
| `ErrNoWiredLink`, `ErrNotWired` | The errors of `Condition` a caller can tell apart. |

A node listed in `guestBridges` (a vm, whose guest takes its address by DHCP) has only a bridge name in its `end`: its interfaces stay unaddressed and keep a kernel MAC, and one that is replaced while the node runs joins that bridge again, so the guest never notices. The interfaces of a hardware node keep their address and join `hwbr0` (`medium.HardwareBridge`), the bridge that carries its lent port, so a neighbour that comes back is on the real network again. The MAC of every other interface is `schema.Node.EffectiveMAC`, and the gateway routes come from `schema.Node.GatewayRoutes` (see [schema](../../schema.md)).

## Data flows

### Wiring links and filling the rest

```mermaid
flowchart TD
    start["Attach"] --> next{"next link"}
    next -- "wireless, cabled already, or a node is down" --> next
    next -- "wired" --> spec["specFor: both namespaces, addressing, egress; validate"]
    spec --> free["remove the uncabled interfaces at its two ends"]
    free --> create["Linker.Create, Ledger.Add"]
    create --> next
    next -- "none left" --> fill["every wired interface with nothing on the ledger: Linker.CreateUnplugged, Ledger.Add"]
    fill --> done["return"]
```

An uncabled interface is present, up and addressed, and has no carrier, like a card with no cable in it. A cable takes the place of the uncabled interfaces at its ends, which are removed just before it is created, so the names never clash.

`Attach` wires every link that has no cable yet and whose two nodes are in `netnsByNode`, the nodes that run, then fills every other interface those nodes lack. It serves the deploy and every node that starts again: what is there is left alone, and a link to a node that is down stays out until that node runs. A link that fails does not keep the others from being wired; its interfaces are left uncabled, so a node always has its interfaces, and the next `Attach` tries it again. It reports each creation to the caller's `report` (`link a:eth1 - b:eth1 created`, `interface a:eth2 created, no cable`), and uses the links as they are now, so a node that comes back keeps any conditioning changed at run time. It returns a `medium.Fault` for each link or interface that failed, naming its nodes. Each endpoint's egress is the direction leaving it: `AToB` on A, `BToA` on B.

### Conditioning a running link

```mermaid
sequenceDiagram
    participant S as orchestration/session
    participant M as Manager
    participant L as Linker
    S->>M: Condition(ctx, end, outbound, inbound, locate)
    M->>M: find the wired link at end, orient outbound and inbound
    M->>S: locate(its two nodes)
    S-->>M: the namespaces of those that run
    M->>L: SetConditioning(A, A egress), if it changes
    M->>L: SetConditioning(B, B egress), if it changes
    alt B fails
        M->>L: SetConditioning(A, old A egress)
    end
    M-->>S: the link as it now is
```

`outbound` is what the frames leaving the named endpoint are subjected to, `inbound` what the frames arriving at it are subjected to; the `Manager` maps them onto `AToB` and `BToA` whichever end was named. A direction left out (nil) stays as it is, and a zero value lifts it. A direction whose values do not change is not touched, and nothing is created or removed at either end, so the captures go on. The new values are stored only once both ends are set. `Links` gives every wired link with the declared values and those in force. If B fails, A is restored; if that also fails, both errors are returned.

### Removing links

`DetachNode` serves a node that stops or has exited: it removes the node's interfaces and cables, then gives its neighbours in `netnsByNode` their own ends back, uncabled. The node's own namespace is not needed, since it may be gone. `Teardown` releases everything on the ledger, newest first. Both are best-effort: every removal is attempted, and the ledger runs the releases without the caller's cancellation.

## Boundaries

- **Config:** none read directly. The netlink client it is given queues each conditioned direction up to [`[ethernet] netem_limit`](../../../../config-reference.md) frames.
- **Host resources:** veth pairs and uncabled interfaces, their addresses and routes, netem qdiscs and taps inside node namespaces, all created and removed by the `Linker`.
- **Logging:** none. Every failure, including a failed rollback or undo, is returned to the session, which logs it; the adapters trace their kernel calls through the logger in the context.

## Invariants and errors

- Only wired links (`schema.Link.Kind` is ethernet) are wired or conditioned.
- `NodeLinks` and `Links` return copies.
- After `Attach` or `DetachNode`, every wired interface of every node in `netnsByNode` exists, cabled or not, except where the kernel refused one, which the error names. At most one ledger entry realises an endpoint.
- Each fault of an `Attach` names the link or interface that could not be created; the others stay.
- The calls that create, condition and remove interfaces run one at a time.
- `Condition` returns `ErrNoWiredLink` for an endpoint with no wired link, `ErrNotWired` for a link whose cable is out because a node is down or has just ended. The values must be valid (`schema.Conditioning.Validate`). Any failed `Condition` leaves the link's stored conditioning unchanged.
- Removals are best-effort and return the first error; what could not be removed stays on the ledger for `Teardown`.

## Tests

- T1/T2: `ethernet_test.go`, with a fake `Linker` that records calls and fails chosen ones; it also pins the scenario's tap-name reservation to the netlink adapter's.
- T4: `ethernet_integration_test.go` (`//go:build integration`, root) wires an addressed, conditioned link between two real namespaces, changes its conditioning, and checks the kernel after teardown; another sends numbered datagrams over a captured cable while its conditioning goes through every kind of change, and finds each one once and in order in the capture; others run a switch's own script between two nodes and count its broadcasts in the capture of a port, and find in a capture every frame a node sends from the instant its cable lets it; the last follows an interface through its cable's end, the neighbour's death and the cable's return, checking its address and carrier at each step.
