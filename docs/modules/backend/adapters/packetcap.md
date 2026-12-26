# adapters/packetcap

## Purpose

`backend/adapters/packetcap` captures the Ethernet frames crossing one network interface inside a node's network namespace. It sits in the adapter layer and owns its `AF_PACKET` socket directly, with no libpcap and no cgo. Its one caller is the observer, through the `Opener` port of `domain/capture`: `orchestration/observer` opens a capture on every link endpoint and writes the frames into the run's pcap files. It calls `adapters/internal/nsthread` to open the socket inside the namespace (see [nsthread](internal/nsthread.md)), `golang.org/x/sys/unix` for the socket calls, `golang.org/x/net/bpf` to assemble its socket filter, and `backend/logging`. It holds no domain logic: what to capture and where to write it are the observer's decisions.


## Data model

```mermaid
classDiagram
    class Client {
        +Open(ctx, netnsPath, iface, inbound) Source
    }
    class Source {
        <<interface>>
        +ReadPacket() Packet
        +Stop()
        +Close() error
        +Dropped() uint64
    }
    class socketSource {
        -iface string
        -file os.File
        -buf, oob bytes
        -closed atomic.Bool
        -dropped atomic.Uint64
        -logger slog.Logger
        +ReadPacket() Packet
        +Stop()
        +Close() error
        +Dropped() uint64
    }
    class Packet {
        +Data bytes
        +Timestamp time.Time
        +Length int
    }
    class frameInfo {
        -timestamp time.Time
        -length int
        -vlan bool
        -tpid, tci uint16
    }
    Client ..> socketSource : creates
    socketSource ..|> Source
    socketSource ..> frameInfo : decodes control messages into
    socketSource ..> Packet : returns
```

| Type | Role |
| :--- | :--- |
| `Client` | Stateless opener; the zero value is ready. It satisfies `domain/capture.Opener`. |
| `Source` | The capture contract: frames until stopped and read out, or closed; such a source fails with `os.ErrClosed`, any other error means the capture ended on its own. |
| `socketSource` | The one `Source`: a bound packet socket, wrapped in an `*os.File` so the Go runtime poller parks its reads. One read buffer and one control buffer are reused by every read. |
| `Packet` | One frame: its bytes (at most `SnapLen`, valid until the next read), the kernel's receive time, and its length on the wire. |
| `frameInfo` | What the kernel reports next to a frame: timestamp, wire length, and a VLAN tag it stripped. |
| `SnapLen` | 262144 bytes, the most kept of one frame: a veth hands a packet socket GSO-aggregated frames far above its MTU. The observer writes the same value into every pcap header. |

## Data flows

### Opening a capture

```mermaid
sequenceDiagram
    participant O as observer.Captures
    participant C as Client
    participant N as nsthread
    participant K as kernel
    O->>C: Open(ctx, netnsPath, iface, inbound)
    C->>N: In(ctx, netnsPath, fn)
    N->>K: setns into the node's namespace
    C->>K: socket(AF_PACKET, protocol 0)
    C->>K: enable PACKET_AUXDATA and SO_TIMESTAMPNS
    opt inbound
        C->>K: attach the inbound filter
    end
    C->>K: bind to iface with ETH_P_ALL
    N->>K: setns back
    C-->>O: Source
```

The socket is created with protocol 0, which queues nothing, and starts receiving only at the bind, so the inbound filter applies to every frame delivered. The socket stays bound to the node's interface after the thread leaves the namespace. On any failure the socket is closed and the error names the interface and the namespace path. The source keeps the logger the context carries.

The inbound filter is a four-instruction classic BPF program: it reads the packet type the kernel assigned and drops `PACKET_OUTGOING` frames, keeping any other whole. The observer uses it for an endpoint whose outgoing direction is conditioned: the endpoint's own interface gives what it receives, and a tap ahead of the netem qdisc gives what it transmits.

### Reading a frame

```mermaid
flowchart TD
    read["recvmsg with MSG_TRUNC into buf after the headroom"] --> closed{"closed, or stopped and empty?"}
    closed -- yes --> eclosed["fail with os.ErrClosed"]
    closed -- no --> err{"read error?"}
    err -- "ENETDOWN or EINTR" --> debug["log at DEBUG, read again"] --> read
    err -- other --> efail["fail: the capture ended"]
    err -- none --> parse["parse auxdata and timestamp"]
    parse --> tag{"kernel stripped a VLAN tag?"}
    tag -- yes --> insert["shift the MAC addresses into the headroom, write the tag, cut at SnapLen"]
    tag -- no --> packet["Packet"]
    insert --> packet
```

`MSG_TRUNC` makes `recvmsg` report the frame's full length even when it did not fit; the auxdata's length takes precedence when the kernel reports it, because a frame the inbound filter trimmed to `SnapLen` reads back with only the trimmed length. A stripped 802.1Q tag is written back after the MAC addresses with the TPID the kernel reports, or `0x8100` when it reports none, and the wire length grows by four bytes. A frame with no kernel timestamp gets the read time. A link going down reports `ENETDOWN` once and the socket resumes when the link comes back, so the capture survives the cycle.

### Stopping

`Stop` ends the capture at one moment without losing what it received: it reads the kernel's count of the frames discarded because the socket buffer was full, marks the moment and wakes a pending `ReadPacket` with a read deadline. From then on `ReadPacket` takes only what is already in the socket. It fails with `os.ErrClosed` when the socket is empty, or at the first frame the kernel received after the stop. Frames still queued two seconds after the stop are not given but counted. `Dropped` returns both counts.

`Close` stops the capture and closes the socket with whatever it holds. The observer stops a source, reads it out and then closes it: at the end of a run, in `StopTargets` before a node stops, in a pause for space, and when a newer `Start` replaces the endpoint's sources.

## Boundaries

- **Configuration:** none. The capture length is the constant `SnapLen`; the run's limits belong to the observer (see [config reference](../../../config-reference.md)).
- **Host resources:** one `AF_PACKET` socket per source, which needs `CAP_NET_RAW`, and entering a namespace through `/proc/<pid>/ns/net`, which needs `CAP_SYS_ADMIN`; about 256 KiB of read buffer per open source. The socket buffer asked for is 4 MiB, used only while frames wait to be read; without `CAP_NET_ADMIN` it stops at `net.core.rmem_max`. A veth at line rate can still overflow it, while a link limited to 1 Gbit/s or less leaves the reader time to keep up.
- **Logging:** `Open` and `Close` trace at `TRACE`, and a link going down is logged at `DEBUG`, on the logger the opening context carried; the callers log the outcome (see [logging](../logging.md)).

## Invariants and errors

- `Packet.Data` never exceeds `SnapLen`, tag included; `Packet.Length` is the length on the wire and may exceed it.
- `Packet.Data` is reused by the next `ReadPacket`; a source is read by one goroutine.
- After `Close`, every `ReadPacket`, pending or later, fails with an error matching `os.ErrClosed`; after `Stop`, once the frames received before it are read.
- Every frame received before `Stop` is given or counted in `Dropped`.
- `ENETDOWN` and `EINTR` never end a capture; any other read error does, wrapped with the interface name.
- `Open` fails, leaving nothing open, when the namespace or the interface is missing or a socket call is refused.

## Tests

- T1 (`frame_test.go`, `filter_test.go`, `source_test.go`): control-message decoding, tag re-insertion and the capacity cut, the inbound filter interpreted on every packet type, and the read loop over an unprivileged socket pair and pipe (frame read, close unblocking a read, a fatal read error, the trace on close), and the stop over a loopback UDP socket (queued frames given, or counted past the time limit).
- T4 (`client_integration_test.go`, `//go:build integration`, root): loopback capture, missing namespace and interface, the inbound filter on loopback, a VLAN tag captured on a veth, a capture surviving its link going down and up, and a stop that loses no queued frame. `client.go` is reachable only there.
