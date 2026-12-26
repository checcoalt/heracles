# domain/capture

## Purpose

`backend/domain/capture` decides what the experiment observer captures on a scenario's wired links, and defines the port it captures through. It sits in the domain layer and is pure: it computes a list of capture targets from the scenario's links and does no I/O, so it does not log (its callers do, see [logging](../logging.md)). `orchestration/session` calls `Targets` for each cable as it is wired, at the deploy and when a node comes back; `orchestration/observer` opens each target through the `Opener` port and writes the frames to pcap files. It imports [`schema`](../schema.md) for the links, [`adapters/netlink`](../adapters/netlink.md) for the name of an interface's tap, and [`adapters/packetcap`](../adapters/packetcap.md), whose capture types it re-exports so the observer never imports the adapter. The composition root, `cmd/heracles`, wires `packetcap.Client` as the `Opener`.


## Data model

```mermaid
classDiagram
    class Opener {
        <<interface>>
        +Open(ctx, netnsPath, iface, tap) Source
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
        +Stop()
        +Close() error
        +Dropped() uint64
    }
    class Packet {
        <<alias of packetcap.Packet>>
    }
    Opener ..> Source : opens
    Source ..> Packet : yields
```

| Type | Role |
| :--- | :--- |
| `Target` | One link endpoint to capture: the node and interface that name it, the node's network namespace path, and `Tap`, the interface that carries what the endpoint transmits, before its conditioning. |
| `Opener` | The port the observer captures through: it opens a capture inside a namespace of the frames an interface receives and of those copied to its tap, in one stream. |
| `Source`, `Packet`, `SnapLen` | Aliases of the `adapters/packetcap` types and constant: a stream of frames from one interface, one captured frame, and the most bytes captured of a frame. |

## Data flows

### Choosing the targets

`Targets(link, netnsByNode)` returns the two endpoints of a wired link, endpoint A first, each with its node's namespace and its tap. Every link is captured at both ends on purpose: a run records what each node saw, and the two ends differ once a link drops or delays frames. Traffic a switch forwards likewise appears on every segment it crosses; deduplicating it is left to offline analysis.

### What a capture sees

A capture on an interface sees what it transmits only after the netem qdisc that conditions it: without the frames netem drops, and with the times it delayed the others to. Every end of a captured cable therefore has a tap, an interface `adapters/netlink` copies the transmitted frames to ahead of the qdisc. The capture of an endpoint holds:

- what the endpoint transmits, as it leaves the node and before the link's conditioning: also the frames the link then drops, with the time they were sent;
- what the endpoint receives, after the conditioning of the direction that brings it.

This is the same whatever the conditioning, none included. The capture opens before the ends of the cable go up, so it holds the first frame a node sends; it and the tap last as long as the cable, so a change of conditioning touches neither. Both parts come through one socket, so the frames of an endpoint are recorded in the order the kernel handled them. The tap sits in the node's namespace: a node that has `NET_ADMIN` and removes its own `clsact` qdisc or the tap takes what it transmits out of its capture.

## Boundaries

- Configuration: none; the package reads no `config.toml` key (see [config-reference](../../../config-reference.md) for the observer's own keys).
- Host resources: none. The `Opener` implementation opens packet sockets inside node namespaces; this package only declares the port.

## Invariants and errors

- `Targets` returns two targets, endpoint A before endpoint B, and never fails; it is given only wired links whose nodes both run.
- `Tap` is the name `netlink.TapName` gives the endpoint's interface.
- `Opener.Open` returns the adapter's error when the namespace, the interface or the tap cannot be captured.

## Tests

- T1 (`capture_test.go`): the two targets of a link, their order, namespaces and taps, plus a compile-time check that `packetcap.Client` satisfies `Opener`.
