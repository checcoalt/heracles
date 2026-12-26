# adapters/socketcan

## Purpose

`backend/adapters/socketcan` is the adapter over Linux's native CAN stack (`AF_CAN`). It creates `vcan` interfaces inside the network namespaces of a bus's member nodes, opens a `CAN_RAW` socket on each, and joins the sockets with a `Relay` that behaves like a shared wire: a finite bitrate, a transmit queue per member, arbitration by identifier, and frame-level fault confinement (error counters, error-passive, bus-off and recovery), with each controller's events written back to its own interface as SocketCAN error frames. It sits in the adapter layer. Its only caller is the CAN medium, `domain/medium/canbus`, which reaches it through its `Medium` port and builds one relay per bus; `cmd/heracles` constructs the `Client`. It calls `vishvananda/netlink` and `vishvananda/netns` for the interfaces, `x/sys/unix` for the sockets, [adapters/internal/nsthread](internal/nsthread.md) to open a socket from inside a namespace, and [logging](../logging.md).


## Data model

```mermaid
classDiagram
    class Client {
        +CreateInterface(ctx, netnsPath, iface) error
        +RemoveInterface(ctx, netnsPath, iface) error
        +OpenSocket(ctx, netnsPath, iface) Conn
    }
    class Conn {
        <<interface>>
        +ReadFrame() Frame
        +WriteFrame(frame) error
        +Close() error
    }
    class socketConn {
        -f File
    }
    class Relay {
        -seats seat[]
        -tap Tap
        +Join(member, conn)
        +Leave(member) error
        +Stop() error
    }
    class seat {
        -conn Conn
        -drops uint64
    }
    class arbiter {
        -queues pending[][]
        -ctrl controller[]
        -busFreeAt Time
        -current attempt
        -join(member)
        -leave(member)
        -enqueue(from, frame, now) error
        -step(now) busEvent[]
        -nextEvent() Time
    }
    class controller {
        -online bool
        -tec int
        -rec int
        -busOff bool
        -state() errState
        -stateFrame() Frame
    }
    class frameHeader {
        -id uint32
        -extended bool
        -remote bool
        -dataLen int
        -arbitrationKey() uint32
        -bits() int
    }
    class busEvent {
        -at Time
        -frame Frame
        -from int[]
        -to int[]
    }

    socketConn ..|> Conn
    Client ..> socketConn : opens
    Relay *-- seat : one per member on the bus
    seat o-- Conn
    Relay *-- arbiter
    arbiter *-- controller : one per member
    arbiter ..> frameHeader : decodes
    arbiter ..> busEvent : produces
```

`Frame` is a raw `struct can_frame` of `FrameSize` (16) bytes.

| Type | Role |
| :--- | :--- |
| `Client` | Stateless entry point for the kernel calls: create and remove a `vcan` interface, open a bound `CAN_RAW` socket. |
| `Conn` | One member's raw connection, the port the relay reads and writes; `socketConn` is the real one, tests use fakes. |
| `Tap` | Callback told every completed frame and every controller event, with its bus time and the member it concerns. |
| `Relay` | One bus: its members' seats, a reader goroutine for each that is taken, one delivery goroutine. |
| `seat` | One member's stay on the bus, from `Join` to `Leave`: its connection, its reader and its count of dropped frames. |
| `arbiter` | The pure bus model: queues, the attempt on the bus, arbitration and fault confinement on a clock its caller supplies. |
| `controller` | One member's state: whether it is on the bus, and its fault confinement (TEC, REC, bus-off, recovery), and the SocketCAN error frames that report it. |
| `frameHeader` | The decoded identifier, flags and payload of a frame, with its arbitration key and its exact length in bits. |
| `busEvent` | One thing the bus reports at an instant: a completed frame or a controller error or state change. |

## Data flows

### Wiring a bus

```mermaid
sequenceDiagram
    participant M as canbus.Manager
    participant C as Client
    participant K as kernel
    participant R as Relay
    M->>R: NewRelay(ctx, members, bitrate, txQueueFrames, restart, tap), running with no member
    loop each member
        M->>C: CreateInterface(ctx, netns, vcanN)
        C->>K: netlink LinkAdd vcan, up
        M->>C: OpenSocket(ctx, netns, vcanN)
        C->>K: nsthread.In: socket, bind
        C-->>M: Conn
        M->>R: Join(member, conn)
    end
```

The interface is created already up in a single netlink call, so a failure never leaves a half-configured link. The socket is opened on a thread switched into the node's namespace and stays bound there after the thread switches back; its descriptor is made non-blocking and wrapped in a pollable `*os.File`, so `Close` unblocks a pending read. Removal treats a missing namespace or interface as already done.

### Carrying a frame

```mermaid
flowchart TD
    read["reader: ReadFrame from member i"] --> enq{"arbiter.enqueue"}
    enq -- "error frame, length over 8, queue full, bus-off" --> drop["count the drop"]
    enq -- queued --> wake["wake the deliverer"]
    wake --> step["deliverer: step to now"]
    step --> slot["lowest key among ready heads takes the bus"]
    slot --> resolve{"same-key contenders differ?"}
    resolve -- no --> sent["frame completes after its bit time"]
    resolve -- yes --> err["bit error, error flags, counters"]
    sent --> out["tap, then write to every listening member"]
    err --> out2["tap the bus errors, write state changes to their member"]
    out --> timer["sleep until nextEvent or a new frame"]
    out2 --> timer
```

The deliverer holds the arbiter lock only to advance it; the tap and the writes run outside it. Each event carries the bus time at which its attempt ended, not the delivery time, so a late wakeup becomes jitter on one frame and never drift of the timeline. While a frame is on the bus and ends within 2 ms, the deliverer sleeps in the kernel instead of on a Go timer, which wakes an idle process up to 1 ms late. A frame's length is its exact bit count: the span from start of frame through the CRC-15, stuffed, plus the 13-bit trailer. Contenders with the same key compare their stuffed bits: identical frames cross as one; at the first difference an error-passive sender drops out, while an error-active one destroys the frame and the error flags that follow are played bit by bit. A frame no other online member can acknowledge ends in an ACK error.

### Fault confinement

A controller follows the ISO 11898-1 counter rules: a transmitter adds 8 to its TEC for each error flag it sends and removes 1 for each success; a receiver adds 1 to its REC when a frame is destroyed and removes 1 for each reception. It is error-passive from 128 on either counter, and bus-off past 255 on the TEC. An error-passive transmitter waits 8 more bit times after its own frame. A bus-off controller loses its queue, and frames its application writes are dropped until the configured restart; it then rejoins after 128 sequences of 11 recessive bits, counting each finished attempt as one and idle time in whole sequences. Its application is told each state change, bus-off and restart as a SocketCAN error frame carrying both counters; the individual bus errors only reach the tap.

### Joining, leaving and stopping

`Join` and `Leave` move one member while the relay carries the frames of the others. A member that joins has a fresh controller and an empty queue; it hears the frames that start after it joined. `Leave` discards the member's queue and its controller's state, closes its connection and waits for its reader. The frame on the bus was decided when it started, and ends when it would have: a receiver that left does not get it, and a frame whose only sender left is lost, and the next one starts after it. The deliverer writes each event to the members that were seated when the arbiter produced it.

A relay runs from `NewRelay` to `Stop`, with any number of members, none included. `Stop` ends delivery, then takes every member off the bus; queued frames are discarded and the close errors are returned, joined. A reader whose connection fails while the relay runs stops alone and logs at error, since nothing else reports it. An interface its node takes down is not such a failure: the read fails once, and the member is back on the bus when the interface is up again.

## Boundaries

- **Configuration.** The package reads no configuration itself. `canbus` passes the bus's bitrate, `[can] tx_queue_frames` and `[can] restart` to `NewRelay`; see [`[can]`](../../../config-reference.md#can). The fault-confinement constants come from the CAN specification and are not configurable.
- **Host resources.** `vcan` interfaces inside node namespaces, created and removed through netlink (needs `CAP_NET_ADMIN` and the `vcan` module); one `CAN_RAW` socket per member, opened through a namespace switch; one reader goroutine per member on the bus plus one deliverer per relay.
- **Logging.** `Client` methods trace their outcome at `TRACE` on the context's logger, and a relay logs through the logger of the context it was built in. When a context carries none, they fall back to `slog.Default()`.

## Invariants and errors

- A frame reaches every listening member exactly once and never its sender; error frames and frames over 8 bytes from a member never reach the bus.
- Each member's queue holds at most `txQueueFrames` frames; the excess is dropped and counted, and drops are logged only at powers of two.
- The bus order is the order every member observes: one deliverer writes every event.
- A failed write to one member does not stop delivery to the others.
- A second `Leave` does nothing; `Stop` is called once. `Join` needs the member's seat empty.
- A member that joins or leaves changes neither the order nor the times of the other members' frames.
- `Client` errors wrap the underlying netlink or socket error; a missing namespace surfaces as `os.ErrNotExist`.

## Tests

Tier 1 runs without privilege: the frame model, the arbiter on a virtual clock (including a bit-exact same-key collision and the Cho and Shin bus-off trajectory, and members that join and leave in the middle of a frame), the controllers, the relay over fake connections and over socket pairs, and the `Client` error paths on a missing namespace. Tier 4, behind `//go:build integration` and needing root and `vcan`, lives in `client_integration_test.go` and `relay_integration_test.go`: real interfaces, a loopback round trip, priority and throughput on a saturated bus, an interface taken down and up, and the bus-off attack.
