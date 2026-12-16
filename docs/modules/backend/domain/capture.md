# domain/capture

## Purpose

`backend/domain/capture` decides what the experiment observer captures on a scenario's wired links, and defines the port it captures through. It sits in the domain layer and is pure: it computes a list of capture targets from the scenario's links and does no I/O, so it does not log (its callers do, see [logging](../logging.md)). `orchestration/session` calls `Targets` when the links are wired and again after every rewire or change of conditioning; `orchestration/observer` opens each target through the `Opener` port and writes the frames to pcap files. It imports [`schema`](../schema.md) for the links, [`adapters/netlink`](../adapters/netlink.md) for the name of a conditioned interface's tap, and [`adapters/packetcap`](../adapters/packetcap.md), whose capture types it re-exports so the observer never imports the adapter. The composition root, `cmd/heracles`, wires `packetcap.Client` as the `Opener`.

The API reference is generated from the package's doc comments.

## Data model

```mermaid
classDiagram
    class Opener {
        <<interface>>
        +Open(ctx, netnsPath, iface, inbound) Source
    }
    class Target {
        +string Node
        +string Iface
        +string Netns
        +string Tap
    }
    class Source {
        <<alias of packetcap.Source>>
        +ReadPacket() Packet
        +Close() error
    }
    class Packet {
        <<alias of packetcap.Packet>>
    }
    Opener ..> Source : opens
    Source ..> Packet : yields
```

| Type | Role |
| :--- | :--- |
| `Target` | One link endpoint to capture: the node and interface that name it, the node's network namespace path, and `Tap`, the interface that carries what the endpoint transmits before its conditioning, empty when its outgoing direction is not conditioned. |
| `Opener` | The port the observer captures through: it opens a capture on an interface inside a namespace, of every frame or, with `inbound`, of the frames the interface receives only. |
| `Source`, `Packet`, `SnapLen` | Aliases of the `adapters/packetcap` types and constant: a stream of frames from one interface, one captured frame, and the most bytes captured of a frame. |

## Data flows

### Choosing the targets

```mermaid
flowchart TD
    L[next link] --> W{"wired?"}
    W -- no --> L
    W -- yes --> E["for endpoint A, then B"]
    E --> N{"node has a namespace?"}
    N -- no --> E
    N -- yes --> C{"direction it transmits conditioned?"}
    C -- yes --> T["Target with Tap = netlink.TapName(iface)"]
    C -- no --> P[Target without Tap]
    T --> E
    P --> E
```

`Targets(links, netnsByNode)` walks the links in order and yields both endpoints of each wired link, endpoint A first. A wireless link is not a veth and is left out; so is an endpoint whose node has no entry in `netnsByNode`. Every link is captured at both ends on purpose: a run records what each node saw, and the two ends differ once a link drops or delays frames. Traffic a switch forwards likewise appears on every segment it crosses; deduplicating it is left to offline analysis.

### Capturing a conditioned endpoint

```mermaid
sequenceDiagram
    participant O as orchestration/observer
    participant P as Opener
    O->>P: Open(ctx, Netns, Iface, inbound=true)
    P-->>O: reception Source
    O->>P: Open(ctx, Netns, Tap, inbound=false)
    P-->>O: transmission Source
    O->>O: both sources into one pcap per endpoint
```

A capture on an interface sees what it transmits only after the netem qdisc that conditions it. When a target names a tap, the observer therefore opens the interface for what it receives and the tap, which `adapters/netlink` mirrors the transmitted frames to ahead of the qdisc, for what it transmits. A target without a tap is opened once, for every frame. This package only names the tap; opening and recording belong to the observer.

## Boundaries

- Configuration: none; the package reads no `config.toml` key (see [config-reference](../../../config-reference.md) for the observer's own keys).
- Host resources: none. The `Opener` implementation opens packet sockets inside node namespaces; this package only declares the port.

## Invariants and errors

- `Targets` returns nil for no links, and otherwise targets in link order, endpoint A before endpoint B.
- Only wired links whose endpoint's node is in `netnsByNode` yield a target; the namespace path is copied as given, even when empty.
- `Tap` is set exactly when the direction the endpoint transmits is conditioned, and it is the name `netlink.TapName` gives the endpoint's interface.
- `Targets` never fails. `Opener.Open` returns the adapter's error when the namespace or interface cannot be captured.

## Tests

- T1 (`capture_test.go`): a table-driven `TestTargets` covering wired and wireless links, link order, endpoints without a namespace, and taps on either or both directions, plus a compile-time check that `packetcap.Client` satisfies `Opener`.
