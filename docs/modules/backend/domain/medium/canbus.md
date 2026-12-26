# domain/medium/canbus

## Purpose

`backend/domain/medium/canbus` is the CAN medium. Each CAN interface a node declares becomes a `vcan` interface inside its network namespace, and each bus of the scenario one relay that carries every frame of a member to the others at the bus's bitrate, with identifier arbitration and frame-level fault confinement. The package sits in the domain layer. `orchestration/session` builds one `Manager` per scenario, calls its `Attach` and `Teardown` with those of the other [media](../medium.md), and its `DetachNode` for a node that ended; `orchestration/observer` receives the frames as a `Recorder`. The package reaches the kernel only through its `Medium` port, which [adapters/socketcan](../../adapters/socketcan.md) satisfies, builds its relays with `socketcan.NewRelay`, and records what it acquires on a `medium.Ledger`.


## Data model

```mermaid
classDiagram
    class Manager {
        -host Medium
        -buses Bus[]
        -free Endpoint[]
        -txQueueFrames int
        -rec Recorder
        -relays Relay[]
        -wired map
        -ledger Ledger
        +Attach(ctx, netnsByNode, report) Fault[]
        +DetachNode(ctx, node, netnsByNode) Fault[]
        +Teardown(ctx) error
    }
    class Medium {
        <<interface>>
        +CreateInterface(ctx, netnsPath, iface) error
        +RemoveInterface(ctx, netnsPath, iface) error
        +OpenSocket(ctx, netnsPath, iface) Conn
    }
    class Recorder {
        <<interface>>
        +CANFrame(bus, sender, at, frame)
    }
    class Ledger {
        +Add(resource)
        +ReleaseAll(ctx) error
        +ReleaseMatching(ctx, match) error
    }
    class Relay {
        +Join(member, conn)
        +Leave(member) error
        +Stop() error
    }
    Manager o-- Medium
    Manager o-- Recorder
    Manager *-- Ledger
    Manager *-- "0..*" Relay : one per bus
```

| Type | Role |
| :--- | :--- |
| `Manager` | Owns a scenario's CAN interfaces and buses: makes the interfaces of the nodes that run and puts the members on their buses, takes off those of a node that ended, and tears the buses down. |
| `Medium` | Port to the kernel: create and remove a `vcan` interface in a namespace, open a raw CAN socket on it. |
| `Recorder` | Port to the observer: told every frame and controller event a bus carries, by bus name and sender node name. It runs on the relay's delivery goroutine and must not block. |
| `FrameSize` | Size of the raw `struct can_frame` a `Recorder` receives, re-exported from the adapter. |

A member names its node and the interface that joins the bus, and the `vcan` interface has that name. A CAN interface no bus joins (`free`) is made too, with no socket on it: a program of its node can open it, and nobody hears what it sends. A bus runs at its authored bitrate, or at `schema.DefaultCANBitrate`, 500 kbit/s, when it authors none.

What each member acquired, its seat on the relay and its interface, is one resource of the ledger, tagged with its endpoint, so one member is released alone. `wired` holds the namespace each interface is up in.

## Data flows

### Attach and teardown

```mermaid
sequenceDiagram
    participant S as session
    participant M as Manager
    participant H as Medium
    participant R as Relay
    S->>M: Attach(ctx, netnsByNode, report)
    M->>R: NewRelay(ctx, members, bitrate, ...) for each bus, once
    loop every bus, every member that runs and is not on it
        M->>H: CreateInterface(netns, iface)
        M->>H: OpenSocket(netns, iface)
        M->>R: Join(member, conn)
    end
    loop every other CAN interface of a node that runs
        M->>H: CreateInterface(netns, iface)
    end
    S->>M: DetachNode(ctx, node)
    M->>R: Leave(member)
    M->>H: RemoveInterface(netns, iface)
    S->>M: Teardown(ctx)
    M->>R: Stop()
    M->>H: RemoveInterface, newest first
```

The first `Attach` starts the relay of every bus, which runs until `Teardown`. Every `Attach` reports, for each bus, the members that joined it (`CAN bus <name> wired: <members>`), and each interface made without one (`interface <node>:<iface> created, no bus`). Members join one at a time, so a frame one sends while it is alone on the bus is repeated, with an ACK error each time, until another joins, as on a real bus whose nodes power up. A relay logs a member's read failure without reporting it. `Teardown` stops every relay before it removes the first interface, so the recording of a bus does not end with the errors of the members left on it; a second call does nothing.

### A member that cannot be reached

A member whose interface or socket cannot be made is left out, and the bus runs between the others: its interface is removed, and the failure is a `medium.Fault` of that node, joined with a failed removal. The next `Attach` tries it again.

### A member that ends or comes back

A member's interface lives as long as its node runs, whatever the other members do: the sockets their programs opened stay bound, and their frames go on in order. `DetachNode` takes a member that ended off its own buses, where it would otherwise go on acknowledging frames, and removes its CAN interfaces. `Attach` puts on its buses a member that is not on them, or that has a new namespace, which leaves the old one first; a member missing from `netnsByNode` stays on its buses until its `DetachNode`, so one whose state cannot be read is not thrown off. A failed release stays on the ledger: the next `Attach` of that member tries it again, and leaves the member off the bus until it works, and so does `Teardown`.

## Boundaries

- **Configuration:** none. The bitrate is the bus's own; the transmit queue of a member (`txQueueFrames`) and the bus-off restart delay (`restart`) are constants, the same on every host.
- **Host resources:** one `vcan` interface per CAN interface of a node, in its network namespace, and one raw CAN socket on each that is on a bus, all through the `Medium` port. A relay runs one goroutine per member on the bus and one delivery goroutine.

## Invariants and errors

- A member joins and leaves its bus alone: no call touches the interface or the socket of another one, and a member that fails does not keep the others off the bus.
- A member leaves the relay before its interface is removed. Interfaces are removed with the caller's context values but not its cancellation, at `Teardown` newest first and best-effort.
- Errors name the interface: `interface <node>:<iface>: <cause>`.
- An `Attach` with the same running members, a `DetachNode` of a node without CAN interfaces, and a second `Teardown`, change nothing.

## Tests

T1 and T2 tests in `canbus_test.go` run the `Manager` with a fake `Medium` and the real `socketcan.Relay`: wiring, an interface no bus joins, a member that does not run, the teardown after each failing step, release errors, teardown order and errors, an attached bus carrying a frame, a member that ends and comes back while the others keep their sockets, one that cannot be reached, and one whose namespace is not given. Two T4 tests (`//go:build integration`) use real `vcan` interfaces: `canbus_integration_test.go`, where two members exchange numbered frames on the same sockets while a third leaves and joins over and over, and `domain/deployment/canbus_integration_test.go`, with CANopen in real containers.
