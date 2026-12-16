# domain/medium/hardware

## Purpose

`backend/domain/medium/hardware` lends real host hardware to a scenario, in the domain layer. A wired port is claimed into a hardware node's network namespace, as a macvlan sub-interface or as the whole port moved, and bridged to that node's emulated links; a real 802.11 radio is moved into the node whose interface declares it and run as an access point. `orchestration` builds a `Plan` and a `Manager` for each deploy and owns the one host-wide `Claims`; `orchestration/session` calls `Prepare` before the nodes are deployed, then drives the `Manager` through the [medium](../medium.md) roles `Attacher` and `Teardowner`. The package reaches the host only through three ports: `Port` ([adapters/netlink](../../adapters/netlink.md)), `Radio` ([adapters/dot11](../../adapters/dot11.md)) and `Host` ([adapters/host](../../adapters/host.md)). The node's container is only the namespace: all the work happens from the host.

The API reference is generated from the package's doc comments.

## Data model

```mermaid
classDiagram
    class Plan {
        +Attachments Attachment[]
        -claims() claim[]
        -claimsRadio() bool
    }
    class Attachment {
        +Node string
        +Port string
        +Mode HardwareMode
        +Links string[]
        +Radio RadioClaim
    }
    class RadioClaim {
        +Iface string
        +MAC string
        +Address string
        +Gateway string
        +Routes string[]
        +Radio Radio
    }
    class Manager {
        -plan Plan
        -apiAddress string
        -claims Claims
        -ledger Ledger
        +Active() bool
        +Prepare(ctx) error
        +Attach(ctx, netnsByNode, report) error
        +Teardown(ctx) error
    }
    class Claims {
        -held map~string, holding~
        -take(m, resources) error
        -release(m)
    }
    class Port {
        <<interface>>
    }
    class Radio {
        <<interface>>
    }
    class Host {
        <<interface>>
    }
    Plan *-- Attachment
    Attachment *-- RadioClaim
    Manager *-- Plan
    Manager o-- Claims
    Manager --> Port
    Manager --> Radio
    Manager --> Host
```

| Type | Role |
| :--- | :--- |
| `Plan` | The scenario's attachments, built by `BuildPlan` from the authored nodes and links and the host's inventory. Pure: it holds no handle. |
| `Attachment` | One node's claim on one host resource: a wired port (`Mode`, `Links`) or a radio (`Radio` set). `Port` is already the host name, never the authored logical name. |
| `RadioClaim` | What a claimed radio becomes in its node: the declaring interface's name, MAC, address, gateway and routes, and the authored access point. |
| `Manager` | Applies a `Plan` to the host and gives it back; records every acquired resource on a `medium.Ledger`. |
| `Claims` | Host-wide record of the host resources every scenario holds, shared by every scenario's `Manager`: for each resource, its holders and whether one holds it whole. |
| `Port`, `Radio`, `Host` | The ports to netlink, the 802.11 driver and the host's routing facts. |

## Data flows

### Building the plan

```mermaid
flowchart TD
    A["node with Hardware"] --> K{"kind ethernet?"}
    K -- no --> E1["error: unknown hardware kind"]
    K -- yes --> R["resolve logical port in inventory"]
    B["interface with a real radio"] --> R
    R -- absent --> E2["error: no host port named"]
    R -- found --> X{"resource already claimed and either claim exclusive?"}
    X -- yes --> E3["error: already claimed by node"]
    X -- no --> P["append Attachment"]
```

`BuildPlan` walks the nodes in order. A hardware node yields one wired attachment, whose `Links` are the node's interfaces on wired links (wireless links create no veth). Each interface with a real radio yields a radio attachment; the node's gateway goes with it only when it lies in the interface's subnet. The inventory is the allowlist: a logical name it lacks fails, so an imported scenario cannot name hardware the host never offered. Macvlans may share a port; a passthrough port or a radio is held by one node.

### Prepare and Attach

```mermaid
sequenceDiagram
    participant S as session
    participant M as Manager
    participant H as Host
    participant R as Radio
    participant C as Claims
    participant P as Port
    S->>M: Prepare(ctx)
    M->>R: DiscoverRadios, only if a radio is planned
    M->>H: DefaultRouteInterfaces, InterfaceForAddress, InterfaceExists
    M-->>S: refuse a missing or unlendable resource
    Note over S: nodes deployed, ethernet links created
    S->>M: Attach(ctx, netnsByNode, report)
    M->>R: DiscoverRadios
    M->>H: same guards, on the host as it is now
    M->>C: take every resource, all or none
    loop each attachment
        alt wired port
            M->>P: Macvlan or MoveToNetns, as hw0
            M->>P: Bridge hwbr0 with hw0 and the node's links
        else radio
            M->>R: MovePhyToNetns, RadioIface
            M->>P: RenameIn, AssignAddress
            M->>R: StartAP
        end
    end
    M-->>S: on failure, Teardown and the joined error
```

The guards refuse a resource the host does not have, one carrying a default route, and the interface the control plane's listen address sits on; for a radio the guarded name is the interface its wiphy carries. A guard that cannot read the host fails the stage. The guards query `Host` with the stage's `ctx`, so the host probes trace through the logger it carries. `Attach` re-runs them because the host may have changed since `Prepare`, and reports each attachment once claimed: the host port and its mode, or the host radio and the access point it serves. A moved radio's interface is found by its wiphy, because the kernel renames it when the node already holds its host name; it is then renamed to the authored interface name.

### Teardown

`Teardown` releases the ledger in reverse acquisition order, best-effort, and removes this `Manager` from the `Claims`; a resource stays held while another scenario still holds it. A macvlan is deleted, a passthrough port is moved back to the host under its host name, a bridge is removed, and a radio's hostapd is stopped. The radio itself is not on the ledger: the kernel returns the wiphy to the host, unconfigured, when the node's namespace is destroyed. The session tears the media down before it removes the nodes, so a passthrough port is back on the host before its namespace goes.

## Boundaries

- **Configuration.** The package reads no configuration itself. `orchestration` passes it the inventory `hardware.ports` ([`[hardware]`](../../../../config-reference.md#hardware)), the radio rename wait `wireless.radio_rename_timeout` and `wireless.radio_rename_poll_interval` ([`[wireless]`](../../../../config-reference.md#wireless)), and `api.address` ([`[api]`](../../../../config-reference.md#api)).
- **Host resources.** Real network interfaces and wiphys, moved or sub-interfaced into node namespaces; a bridge `hwbr0` and a claimed interface `hw0` inside a hardware node's namespace; hostapd processes, through the dot11 adapter.

## Invariants and errors

- With an empty plan, `Prepare`, `Attach` and `Teardown` do nothing and touch neither the host nor the drivers.
- No resource is claimed unless the guards pass on the host as it is at `Attach`.
- A passthrough port or a radio is held by one scenario at a time: another scenario's claim on it, whole or as a macvlan, fails until the holder tears down. Macvlans of several scenarios share a port, and a passthrough claim on that port fails until every one of them has torn down.
- A failed `Attach` releases everything it had claimed; a release that fails during that rollback is joined to the returned error.
- `Teardown` attempts every release, returns the first error, and is a no-op when called again.
- Errors are prefixed with the stage (`prepare hardware:`, `attach hardware:`) and name the node and the resource.

## Tests

T1 and T2 tests in `hardware_test.go` drive the `Manager` through recording fakes of the three ports and assert the exact host operations and their order. The T4 test `hardware_integration_test.go` (`//go:build integration`, root) lends a real port in passthrough mode to a namespace bridged to an emulated peer and pings a real device on its segment; it runs only when `HERACLES_HW_PORT`, `HERACLES_HW_PEER_ADDRESS` and `HERACLES_HW_TARGET` are set.
