# domain/deployment/qmp

## Purpose

`backend/domain/deployment/qmp` is a minimal client for QEMU's QMP control protocol. It saves
and loads the full running state of a `vm` node's guest (RAM and devices) under a name, and
lists the snapshots saved so far. It
belongs to the domain layer and does no I/O of its own: it speaks QMP over an `io.ReadWriter`
that the caller has already opened. Its only caller is `orchestration/session`, which opens a
`docker exec` bridge onto the node's QMP socket (the argv comes from `deployment.QMPBridge`),
wraps it in a `Client`, and serves the Control service's `Snapshot`, `RestoreSnapshot` and
`ListSnapshots` calls. The package imports only the Go standard library and `backend/logging`. It traces each command,
each reply and each skipped event at `TRACE` on the logger the context carries; the caller logs
the outcome.

## Data model

```mermaid
classDiagram
    class Client {
        -enc json.Encoder
        -in bufio.Reader
        -dec json.Decoder
        +Negotiate(ctx) error
        +Snapshot(ctx, name) error
        +Restore(ctx, name) error
        +Snapshots(ctx) []SnapshotInfo
    }
    class SnapshotInfo {
        Name string
        Taken time.Time
        SizeBytes int64
    }
    class message {
        Event string
        Return json.RawMessage
        Error class and desc
    }
    Client ..> message : decodes
    Client ..> SnapshotInfo : returns
```

| Type | Role |
| :--- | :--- |
| `Client` | One QMP session over one stream. Commands are answered in order, so it is not safe for concurrent use. |
| `SnapshotInfo` | One snapshot: its name, when it was written (host clock, UTC) and the size of the saved guest state, 0 when QEMU reports none. |
| `message` | One message from QEMU: an asynchronous event when `event` is set, otherwise the response to the last command, with either a `return` value or an `error` object. |

## Data flows

### Opening a session

```mermaid
sequenceDiagram
    participant S as orchestration/session
    participant C as qmp.Client
    participant Q as QEMU on qmp.sock
    S->>C: New(bridge stream)
    S->>C: Negotiate(ctx)
    Q-->>C: greeting with the QMP key
    C->>Q: qmp_capabilities
    Q-->>C: return
```

QEMU sends a greeting on connect, one JSON line, and accepts no command until the client
answers with `qmp_capabilities`. `Negotiate` reads that first line (at most 64 KiB) through a
buffered reader that the JSON decoder then reads from, so a reply that arrived in the same read
as the greeting is not lost. When the line is not a JSON object with a `QMP` key, is longer than
the bound, or never comes (the stream ends first), `Negotiate` fails with a `*GreetingError`,
which `errors.Is` reports as `ErrNoGreeting`; its `Line` field holds the whole first line (empty
when the stream ended first) for a caller that tells the causes apart, and its message quotes the
line cut to 200 bytes. That is what happens when the bridge cannot reach the socket:
socat prints its own error line (it starts with a date, such as `2026/12/15 10:00:00 socat[42] E
connect(...)`) and exits, and the operator reads socat's message instead of a JSON decoding
error. `Negotiate` also fails when QEMU rejects the handshake. The caller then closes the stream
itself when it is done.

### Snapshot and restore

```mermaid
flowchart TD
    A["Snapshot(name) or Restore(name)"] --> B{name is one literal HMP word?}
    B -- no --> E1[error, nothing sent]
    B -- yes --> C["human-monitor-command: savevm or loadvm name"]
    C --> D[read the next message]
    D --> F{event?}
    F -- yes --> D
    F -- no --> G{QMP error object?}
    G -- yes --> E2["error: class and description"]
    G -- no --> H{HMP output empty?}
    H -- yes --> OK[success]
    H -- no --> E3[error carrying the output]
```

Both operations go through HMP (`savevm`, `loadvm`) tunnelled in QMP's `human-monitor-command`.
HMP does not report failure as a QMP error: it answers with text, so any non-empty output is an
error. QEMU stops the guest before saving or loading and emits a `STOP` event (and `RESUME`
afterwards); the client skips events until the command's response arrives, so a failed `loadvm`
that leaves the guest paused is still reported as a failure.

The snapshot is written to the disk overlays the qemu-runner opens with `snapshot=on`, so it
lives as long as the QEMU process and never touches the base image.

`savevm` with a name that already exists replaces it: HMP's `savevm` asks QEMU to overwrite,
so QEMU deletes the snapshots matching that name (or id) on every disk before saving. The
client neither checks nor refuses an existing name.

### Listing snapshots

`Snapshots` sends `query-block` and reads, for each device with a medium, the internal
snapshots of the image on top of it (`inserted.image.snapshots`: `name`, `date-sec`,
`date-nsec`, `vm-state-size`). With `snapshot=on` that top image is QEMU's temporary qcow2
overlay, so the list holds exactly what `savevm` wrote during this QEMU process; snapshots
stored inside the base image appear only under `backing-image` and are not listed, since
`loadvm` cannot load them. `savevm` writes one snapshot per writable disk and the guest state
on one of them, so a name met on several disks is listed once, with its largest guest-state
size and latest date. The result is sorted newest first, then by name.

## Boundaries

- **Configuration.** It reads no key of `config.toml` (see the
  [configuration reference](../../../../config-reference.md)).
- **Host resources.** None directly. The stream it is given reaches
  `/run/qemu-runner/qmp.sock` inside the `vm` node's container; opening and closing that bridge
  is the caller's job.

## Invariants and errors

- A snapshot name is sent only if HMP reads it as one literal argument: not empty, no
  whitespace or control character, not starting with `"`. Any other name is refused before
  anything is written to the stream.
- A stream that does not open with a QMP greeting fails `Negotiate` with the exported sentinel
  `ErrNoGreeting`, quoting at most 200 bytes of its first line; nothing is written to such a
  stream. The caller treats it as "the monitor is not up yet" (see
  [`orchestration/session`](../../orchestration/session.md)).
- Every command waits for its own response; asynchronous events in between are discarded.
- Errors are wrapped with the QMP command (or the HMP verb and name) they belong to: a send or
  read failure on the stream, a malformed reply, a QMP `error` object, or HMP output.
- Snapshot dates are the host's wall clock at save time, as QEMU records them.
- No timeout: a call blocks until QEMU answers or the caller closes the stream.

## Tests

T1 in `backend/domain/deployment/qmp/qmp_test.go`: a scripted fake QMP server on a `net.Pipe`
checks the exact request bytes and the outcome of each reply shape (events, error objects, HMP
output, malformed and missing replies, invalid names), the greeting refusals (socat's error line,
an empty stream, a line past the bound, all `ErrNoGreeting` with a bounded quote), and a greeting
followed in the same read by the next reply, and `query-block` replies as QEMU
sends them for a vm node (an overlay with two snapshots and a backing image holding its own, a
second disk, an empty CD drive). T4 against a real QEMU, through the
Control API, lives in `e2e/control_vm_e2e_test.go` (build tag `e2e`).
