# domain/medium/canbus

## Purpose

`backend/domain/medium/canbus` is the CAN medium. Each `can`-kind bus of a scenario becomes one `vcan` interface per member, inside that member's network namespace, and one relay that carries every frame to the other members at the bus's bitrate, with identifier arbitration and frame-level fault confinement. The package sits in the domain layer. `orchestration/session` builds one `Manager` per scenario, drives it through the [medium](../medium.md) roles `Attacher`, `Runner` and `Teardowner`, and rebuilds a node's buses when the node gets a new namespace; `orchestration/observer` receives the frames as a `Recorder`. The package reaches the kernel only through its `Medium` port, which [adapters/socketcan](../../adapters/socketcan.md) satisfies, builds its relays with `socketcan.NewRelay`, and records what it acquires on a `medium.Ledger`.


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
        -ledger Ledger
        -relays map~int, Relay~
        +Attach(ctx, netnsByNode, report) error
        +Run(ctx) error
        +Teardown(ctx) error
        +RemoveNodeBuses(ctx, node) busIdx, members, error
        +AttachBuses(ctx, busIdx, netnsByNode) error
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
        +Start()
        +Stop() error
    }
    Manager o-- Medium
    Manager o-- Recorder
    Manager *-- Ledger
    Manager *-- "0..*" Relay : one per bus
```

| Type | Role |
| :--- | :--- |
| `Manager` | Owns a scenario's CAN buses: wires them, starts their relays, rebuilds them and tears them down. |
| `Medium` | Port to the kernel: create and remove a `vcan` interface in a namespace, open a raw CAN socket on it. |
| `Recorder` | Port to the observer: told every frame and controller event a bus carries, by bus name and sender node name. It runs on the relay's delivery goroutine and must not block. |
| `FrameSize` | Size of the raw `struct can_frame` a `Recorder` receives, re-exported from the adapter. |

Bus `i` uses the interface name `vcan<i>` in every member's namespace; the name is local to each namespace, so it never collides across nodes. A bus runs at its authored bitrate, or at `[can] default_bitrate` when it authors none.

Every member interface and every relay goes on the ledger, tagged with its bus index, in acquisition order. Releasing in reverse order stops a relay before its members' interfaces go, and the tag lets one bus be released alone.

## Data flows

### Attach and run

```mermaid
sequenceDiagram
    participant S as session
    participant M as Manager
    participant H as Medium
    participant R as Relay
    S->>M: Attach(ctx, netnsByNode, report)
    loop every bus, every member
        M->>H: CreateInterface(netns, vcanN)
        M->>H: OpenSocket(netns, vcanN)
    end
    M->>R: NewRelay(ctx, conns, bitrate, ...)
    S->>M: Run(ctx)
    M->>R: Start()
    Note over M: blocks until ctx is cancelled
    S->>M: Teardown(ctx)
    M->>R: Stop()
    M->>H: RemoveInterface, newest first
```

`Attach` builds every relay but starts none, and reports each bus once wired (`CAN bus <name> wired: <members>`): frames flow only once `Run` starts them, and `Run` returns nil when its context ends. A relay logs a member's read failure without reporting it, so `Run` never ends on its own. `Teardown` stops the relays, which close their sockets, and removes the interfaces; a second call does nothing.

### Rollback of a failed attach

```mermaid
flowchart TD
    A["next member"] --> B{"namespace known?"}
    B -- no --> F["close the bus's open sockets"]
    B -- yes --> C["CreateInterface, then record its removal"]
    C -- error --> F
    C --> D["OpenSocket"]
    D -- error --> F
    D --> A
    F --> G["release the bus's ledger entries"]
    G --> H["Teardown every bus already wired"]
    H --> I["return the error, joined with any release error"]
```

A bus is never left half-wired: the sockets opened so far are closed and the interfaces created so far are removed. Release errors are joined to the returned error, so an interface left on the host shows up in the attach error.

### Rebuilding a node's buses

A relay cannot replace one member's socket, so when a node gets a new namespace (restart, rebuild) every bus it belongs to is rebuilt whole. `RemoveNodeBuses` releases those buses and returns their indices and their members, once each; the caller resolves the namespaces of the members that run and passes them to `AttachBuses`, which rewires each bus between those members and starts its relay at once, since no later `Run` will. A member that is stopped is left out, and joins when its own restart rebuilds the bus; a bus with no running member stays down. A failed release stays on the ledger for `Teardown` to retry; a failed rebuild releases its partial bus.

## Boundaries

- **Configuration:** the session passes the [`[can]`](../../../../config-reference.md#can) keys `default_bitrate`, `tx_queue_frames` and `restart` to `NewManager`; the package reads no file itself.
- **Host resources:** one `vcan` interface per bus member, in the member's network namespace, and one raw CAN socket on it, all through the `Medium` port. A started relay runs one goroutine per member and one delivery goroutine.

## Invariants and errors

- `Attach` needs every member of a bus; `AttachBuses` wires the ones that run. A bus is wired between those members or not at all; on failure everything already wired is released before the error returns.
- Resources are released in reverse acquisition order, with the caller's context values but not its cancellation, and best-effort: every release is attempted and the first error is returned.
- Errors name the bus index and the node: `bus <i>: node "<name>": <cause>`, or `bus <i>: no network namespace for node "<name>"`.
- `RemoveNodeBuses` for a node on no bus, and a second `Teardown`, change nothing.

## Tests

T1 and T2 tests in `canbus_test.go` run the `Manager` with a fake `Medium` and the real `socketcan.Relay`: wiring, rollback on each failing step, rollback errors, teardown order and errors, `Run` carrying a frame only once started, bus selection, rebuild, with a member missing too, and failed rebuild. The T4 test with real `vcan` interfaces is `domain/deployment/canbus_integration_test.go` (`//go:build integration`).
