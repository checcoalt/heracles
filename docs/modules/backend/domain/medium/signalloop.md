# domain/medium/signalloop

## Purpose

`signalloop` is Medium A, the analog signal medium, in the domain layer. It holds the value of
every signal a node of the scenario reads or writes inside the backend and serves them to the nodes over one Unix
socket, the front, which is the only way a node reads or writes a signal. It also sets the start
instant from which every simulated node takes its steps. `orchestration/session` builds it, runs
it for the scenario's whole life, mounts its socket into the nodes, sets the start, and reads the values
for diagnostics and the observer. On the guest side, the node-runner of `plant` and `controller`
nodes and the bridge of `openplc` nodes talk to the front. The package imports
[`schema`](../../schema.md), [`medium`](../medium.md) and [`logging`](../../logging.md), and
reads the clock through `golang.org/x/sys/unix`.

## Data model

```mermaid
classDiagram
    class Manager {
        +Read() Map~string,Signal~
        +Run(ctx) error
        +GuestMounts(node) List~Mount~
        +StartNodes(ctx, nodes, margin, timeout) Start
        +NodeExited(node)
    }
    class front {
        -string path
        -int maxConns
        -RWMutex valuesMu
        -Map~string,Signal~ values
        -Start start
        -Set~string~ waiting
        -Set~Conn~ conns
        -serve(ctx) error
        -dispatch(line) string
    }
    class Signal {
        +float64 Value
        +uint64 Seq
        +string Writer
    }
    class Start {
        +Duration Monotonic
        +Time Wall
    }
    Manager *-- front
    front *-- Signal
    front o-- Start
```

| Type | Role |
| :--- | :--- |
| `Manager` | The medium of one scenario, built by `Build` from the signals its nodes read and write. `Read` returns all of them under one lock, so the values are of one instant. |
| `front` | The Unix-socket server: every signal's value under one lock, the protocol, the connection cap, the start barrier's state. |
| `Signal` | One signal's latest value, the number of writes that produced it, and the node that writes it, empty for one no node writes. |
| `Start` | The start instant on CLOCK_MONOTONIC, with the wall-clock time it falls at. |

Only `Manager`, `Build`, `Signal`, `CheckSocketPath`, `Start` and `MonotonicNow` are exported. Every signal starts
at zero, with no writes.

## Data flows

### The protocol

Each request line gets one response line on the same connection.

| Request | Response |
| :--- | :--- |
| `GET id1 id2 ...` | `VALS id1=v1 id2=v2 ...`, the named signals in the order asked |
| `SET_ALL id1=v1 id2=v2 ...` | `OK` |
| `WAIT_START <node>` | `START <ns>`, the start instant in CLOCK_MONOTONIC nanoseconds |
| anything else | `ERR <reason>` |

```mermaid
sequenceDiagram
    participant P as plant node-runner
    participant F as front
    participant R as values
    participant C as controller node-runner
    P->>F: SET_ALL level=1.2 flow=0.4
    F->>R: validate every token
    F->>R: write the image under the lock
    F-->>P: OK
    C->>F: GET level
    F->>R: read the named values under the lock
    F-->>C: VALS level=1.2
```

`SET_ALL` validates every token before it writes any: an unknown signal, a token without `=`, or
a value that is not a finite number rejects the whole image and writes nothing. A whole image is
written under the same lock `GET` reads under, so a reader never sees half of one. Command
words match exactly, so `SET_ALLx=1` is an unknown command. A line longer than
64 KiB is answered `ERR request line too long`, and the connection ends.

### Start barrier

```mermaid
sequenceDiagram
    participant S as orchestration/session
    participant M as Manager
    participant F as front
    participant N as node
    N->>F: WAIT_START tank
    F->>F: record tank as waiting
    S->>M: StartNodes(ctx, nodes, margin, timeout)
    M->>F: wait until every node is waiting or has exited, or timeout
    M->>M: read CLOCK_MONOTONIC and the wall clock
    M->>F: set the start once, now plus margin
    F-->>N: START ns
    M-->>S: Start and the missing nodes
```

A started container is not yet a ready node, so the session waits for the nodes themselves. When
the timeout passes first, `StartNodes` still sets the start and returns the nodes that never
asked. The start is set once: a later `StartNodes` returns the same instant, and a node that asks
late, or again after a restart, is answered with it at once. `NodeExited` names a node whose container has
stopped, which the start does not wait for. The containers share the host's CLOCK_MONOTONIC, so one instant aligns every node's
step grid; `MonotonicNow` is the one reader of that clock, also used by the session's signal
sampler.

### Serving

```mermaid
flowchart TD
    run["Run(ctx)"] --> clear["remove a stale file at the path"]
    clear --> bind["bind the socket and set mode 0666"]
    bind --> accept{"Accept"}
    accept -- connection --> cap{"under maxConns?"}
    cap -- yes --> handle["serve it in its own goroutine"]
    cap -- no --> close["close it, and warn on the first refusal"]
    handle --> accept
    close --> accept
    accept -- "ctx ended or accept failed" --> stop["shut down: fail pending WAIT_START, close every connection"]
    stop --> wait["wait for every handler"]
    wait --> ret["return nil when ctx ended, else the accept error"]
```

`CheckSocketPath` refuses a path over the 107 bytes a Unix socket takes, naming it and its length; the
session calls it before it starts anything. The scenario owns the socket path, so a file already there was left by an unclean stop and is
removed. The socket is world-writable because the guests dial it as an unprivileged user. Both
stop paths close the served connections before waiting for their handlers, so `Run` never waits
on a guest.

## Boundaries

```mermaid
flowchart LR
    subgraph orchestration
        session["orchestration/session"]
    end
    subgraph domain
        sl["signalloop.Manager"]
        med["domain/medium roles"]
        dep["domain/deployment"]
    end
    subgraph guests["node containers"]
        runner["node-runner: plant, controller"]
        bridge["openplc bridge"]
    end
    session -- "Build, Run, StartNodes, NodeExited, Read" --> sl
    sl -. implements .-> med
    session -- "mounts from GuestMounts" --> dep
    runner -- "Unix socket at /bus" --> sl
    bridge -- "Unix socket at /bus" --> sl
```

- **Configuration:** none read directly. The session passes `[signal] max_connections`,
  `start_margin` and `start_timeout` from [`config.toml`](../../../../config-reference.md#signal).
- **Host resources:** one Unix socket file at the path the session gives (`var/bus/signal/` in
  the scenario directory). Its directory is mounted at `/bus` only into the nodes that run
  the node-runner: `plant`, `controller`, and `openplc` when it has an `io` map. No other gets the mount: `GET` returns the process ground
  truth, which a node such as an attacker workstation must not read around the network.
- **Logging:** TRACE when the front starts and stops and when the start is set, through the
  context's logger; WARN on the first connection refused over the cap and on the first overlong request
  line. Requests are never logged.

## Invariants and errors

- A `SET_ALL` image is applied whole or not at all, and never seen half-applied by `GET`.
- No signal ever holds NaN or an infinity.
- The start instant is set at most once and never changes.
- At most `maxConns` connections are served at once; any other is closed on accept.
- `Run` returns nil when its context ends, and an error when the stale file
  cannot be removed, the socket cannot be bound or opened to the guests, or accepting fails.
- `StartNodes` fails only when its context ends first, without setting the start, or when the
  clock cannot be read.

## Tests

T1 and T2, next to the sources. `front_test.go` has the table-driven protocol tests and, over a real socket, the bind and accept
failures, the cap, atomic images and `WAIT_START`; `medium_test.go` covers `Read`, `Run`,
`GuestMounts` per node and the start barrier.
