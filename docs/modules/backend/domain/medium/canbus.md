# domain/medium/canbus

## Purpose

`backend/domain/medium/canbus` is the CAN medium. Each `can`-kind bus of a scenario becomes one `vcan` interface per member, inside that member's network namespace, and one relay that carries every frame to the other members at the bus's bitrate, with identifier arbitration and frame-level fault confinement. The package sits in the domain layer. `orchestration/session` builds one `Manager` per scenario, calls its `Attach` and `Teardown` with those of the other [media](../medium.md), and its `DetachNode` for a node that ended; `orchestration/observer` receives the frames as a `Recorder`. The package reaches the kernel only through its `Medium` port, which [adapters/socketcan](../../adapters/socketcan.md) satisfies, builds its relays with `socketcan.NewRelay`, and records what it acquires on a `medium.Ledger`.


## Data model

```mermaid
classDiagram
    class Manager {
        -host Medium
        -buses Bus[]
        -defaultBitrate int
        -txQueueFrames int
        -restart Duration
        -rec Recorder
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
        +Stop() error
    }
    Manager o-- Medium
    Manager o-- Recorder
    Manager *-- Ledger
    Manager *-- "0..*" Relay : one per bus
```

| Type | Role |
| :--- | :--- |
| `Manager` | Owns a scenario's CAN buses: wires them between the members that run, and tears them down. |
| `Medium` | Port to the kernel: create and remove a `vcan` interface in a namespace, open a raw CAN socket on it. |
| `Recorder` | Port to the observer: told every frame and controller event a bus carries, by bus name and sender node name. It runs on the relay's delivery goroutine and must not block. |
| `FrameSize` | Size of the raw `struct can_frame` a `Recorder` receives, re-exported from the adapter. |

Bus `i` uses the interface name `vcan<i>` in every member's namespace; the name is local to each namespace, so it never collides across nodes. A bus runs at its authored bitrate, or at `[can] default_bitrate` when it authors none.

Every member interface and every relay goes on the ledger, tagged with its bus and member, in acquisition order. Releasing in reverse order stops a relay before its members' interfaces go, and the tag lets one bus, or one member, be released alone.

## Data flows

### Attach and teardown

```mermaid
sequenceDiagram
    participant S as session
    participant M as Manager
    participant H as Medium
    participant R as Relay
    S->>M: Attach(ctx, netnsByNode, report)
    loop every bus, every member that runs
        M->>H: CreateInterface(netns, vcanN)
        M->>H: OpenSocket(netns, vcanN)
    end
    M->>R: NewRelay(ctx, conns, bitrate, ...)
    Note over R: carries frames until Stop
    S->>M: Teardown(ctx)
    M->>R: Stop()
    M->>H: RemoveInterface, newest first
```

`Attach` reports each bus once wired (`CAN bus <name> wired: <members>`), and frames flow from then on. A relay logs a member's read failure without reporting it. `Teardown` stops the relays, which close their sockets, and removes the interfaces; a second call does nothing.

### A member that cannot be reached

A member whose interface or socket cannot be made is left out, and the bus runs between the others: its interface is removed, and the failure is a `medium.Fault` of that node, joined with a failed removal. It is tried again when the bus is next wired.

### A member that ends or comes back

The `Manager` remembers the members each bus was last wired between, with their namespaces. `Attach` wires again every bus that gained a member or whose member has a new namespace; a member missing from `netnsByNode` stays on its buses until its `DetachNode`, so one whose state cannot be read is not thrown off. `DetachNode` takes a member that ended off its own buses, where it would otherwise go on acknowledging frames, and touches no other bus. A relay cannot replace one member's socket, so such a bus is taken down and wired again whole, and its members are off it for a moment. A bus with no running member stays down. A failed release stays on the ledger, and is tried again when the bus is next wired, or at `Teardown`.

## Boundaries

- **Configuration:** the session passes the [`[can]`](../../../../config-reference.md#can) keys `default_bitrate`, `tx_queue_frames` and `restart` to `NewManager`; the package reads no file itself.
- **Host resources:** one `vcan` interface per bus member, in the member's network namespace, and one raw CAN socket on it, all through the `Medium` port. A relay runs one goroutine per member and one delivery goroutine.

## Invariants and errors

- A bus is wired between its members that run, the ones in `netnsByNode`, or not at all; one with none is left out; a member that fails does not keep the others off the bus.
- Resources are released in reverse acquisition order, with the caller's context values but not its cancellation, and best-effort: every release is attempted and the first error is returned.
- Errors name the bus index and the node: `bus <i>: node "<name>": <cause>`.
- An `Attach` with the same running members, a `DetachNode` of a node on no bus, and a second `Teardown`, change nothing.

## Tests

T1 and T2 tests in `canbus_test.go` run the `Manager` with a fake `Medium` and the real `socketcan.Relay`: wiring, a member that does not run, the teardown after each failing step, release errors, teardown order and errors, an attached bus carrying a frame, a member that ends and comes back, one that cannot be reached, and one whose namespace is not given. The T4 test with real `vcan` interfaces is `domain/deployment/canbus_integration_test.go` (`//go:build integration`).
