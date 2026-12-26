# orchestration/observer

## Purpose

`backend/orchestration/observer` records executions of a scenario. A recorded deploy (one that asks to be recorded, or any deploy of a scenario with an `actor` node) opens a run, a directory under the scenario's `observed/` tree, and the run's collectors write into it what happened while the scenario ran: the frames of every wired link, the CAN frames, the containers' logs, the twin's signal values, the files copied into each container before it started, the files copied out of it at teardown, and the events written to `run.json`. The package sits in the orchestration layer. The orchestrator (`orchestration`) opens and closes runs and serves the recorded ones to the API; the session (`orchestration/session`) drives the collectors; the model proxy (`orchestration/observer/modelproxy`) finds a scenario's open run through `Runs` and charges what it writes to the run's budget. The package imports [`domain/capture`](../domain/capture.md) for the capture port and [`domain/medium/canbus`](../domain/medium/canbus.md) for the CAN frame size, and writes pcap files with `gopacket/pcapgo`.

Heracles records runs, not episodes: what an episode is, and how it went, belongs to the external controller that drives deploys through the API.

## Data model

```mermaid
classDiagram
    class Run {
        +string ID
        +string Dir
        -Limits limits
        -record record
        +Close(reason, now)
        +Reserve(n) bool
        +Note(msg)
        +RecordStart()
        +RecordNodeExit()
        +StartNodeAction()
        +EndNodeAction()
        +StartPause()
        +EndPause()
        +RecordConditioning()
        +RecordSeed()
        +RecordSpec()
        +CollectFiles()
        +StartSignalSampler() Sampler
    }
    class chunkWriter {
        -string dir
        -string name
        -int seq
        -int64 size
        -write(rec)
        -close()
    }
    class Captures {
        +Start(ctx, targets)
        +StopLinks(links)
        +Stop()
    }
    class LogFollowers {
        +Follow(node, containerID)
        +Drain(ctx, node) bool
        +Stop()
    }
    class MediaRecorder {
        +CANFrame(bus, sender, at, frame)
        +Close()
    }
    class Sampler {
        +Stop()
    }
    Captures --> Run
    LogFollowers --> Run
    MediaRecorder --> Run
    Sampler --> Run
    Captures *-- chunkWriter : one per endpoint
    LogFollowers *-- chunkWriter : one per node
    MediaRecorder *-- chunkWriter : one per bus and sender
    Sampler *-- chunkWriter
    chunkWriter --> Run : Reserve
```

| Type | Role |
| :--- | :--- |
| `Run` | One execution: its timestamp id, its directory, the byte budget every collector draws from, and `run.json`, rewritten whole on every change. |
| `Limits` | The run's chunk size and total byte budget. |
| `chunkWriter` | One append-only stream written as numbered chunk files, each begun with the stream's header; records are written whole. |
| `Captures` | The packet captures of a run: one pcap stream per link endpoint, fed by the capture of its cable. |
| `LogFollowers` | One live copy of each node's container log. |
| `MediaRecorder` | The CAN frames of every bus, through a bounded queue and one writer goroutine. |
| `Sampler` | The signals stream: one JSON line per tick. |
| `RunInfo`, `FileInfo` | What `ReadRun`, `ListRuns` and `ListFiles` return about a recorded run and its files. `ArchiveRun` returns a reader of the whole run as a gzip-compressed tar. |
| `Source`, `RunStart`, `NodeExit`, `NodeAction`, `Pause`, `ConditioningChange`, `LinkConditioning`, `CloseReason`, `SignalSample` | The shapes written to `run.json` and to the signals stream. |

A run directory holds:

| Path | Written by |
| :--- | :--- |
| `run.json` | `Open`, `Close`, `Note`, `RecordStart`, `RecordNodeExit`, `StartNodeAction`, `EndNodeAction`, `StartPause`, `EndPause`, `RecordConditioning`, and the first refused reservation (`truncated`). |
| `pcap/<node>/<iface>-NNNNNN.pcap` | `Captures`: Ethernet frames, nanosecond timestamps. |
| `can/<bus>/<sender>-NNNNNN.pcap` | `MediaRecorder`: link type 227 (SocketCAN), identifier in network byte order. |
| `logs/<node>/<node>-NNNNNN.log` | `LogFollowers`. |
| `signals-NNNNNN.jsonl` | `Sampler`: `time`, `monotonic_ns`, and `values` with a `SignalSample` per signal id: its value and `seq`, the number of writes that produced it. The values of a line are of one instant. |
| `seeds/<node>/<container path>` | `RecordSeed`: the exact bytes of each file copied into the container before it started (a bind with `:copy`). |
| `specs/<name>` | `RecordSpec`: the files the deploy compiled under `var/specs/`. |
| `files/<node>/<container path>` | `CollectFiles`: the regular files and directories copied out of the node's last container, as the scenario stops. |
| `resets/<node>/<n>/<container path>` | `CollectFiles`: the same, out of the container the node's n-th reset replaced (`ResetDir`). |

`FormatVersion`, written into `run.json`, versions this layout for readers outside the backend, such as the Python SDK. A field added to `run.json` or to a stream's lines, which an older reader ignores, needs no new version; a renamed or reshaped file does. `TestObservedRunFixture` compares a recorded run with the fixture under `sdk/python/tests/fixtures/observed/`, so a format change fails until the fixture is regenerated with `-update`.

## Data flows

### Life of a run

```mermaid
sequenceDiagram
    participant O as orchestration
    participant R as Run
    participant S as orchestration/session
    participant C as collectors
    O->>R: Open(scenarioDir, scenario, revision, source, now, limits)
    O->>S: session built with the run
    O->>O: register the scenario with its run
    S->>C: NewCaptures, NewLogFollowers, NewMediaRecorder
    S->>C: Captures.Start, StartSignalSampler, Follow
    C->>R: chunks, each reserved against the budget
    S->>R: RecordStart, RecordSeed, RecordSpec, RecordNodeExit, RecordConditioning
    S->>R: StartNodeAction, EndNodeAction, StartPause, EndPause
    S->>R: CollectFiles at a reset and at teardown
    S->>C: stop and close every collector
    O->>R: Close(reason, now)
    O->>O: forget the scenario
```

`Open` claims the first free id under `observed/`: the UTC second of the deploy, with `-2`, `-3`, ... for a deploy within the same second, using `os.Mkdir` as the atomic check. Only an orderly teardown writes a closing, with the reason `destroy`, `shutdown` or `failed`, so a run without one was cut short by a crash. Only the first `Close` counts: it writes the closing; a later `Close` changes nothing and returns nil.

### Writing a stream under the budget

```mermaid
flowchart TD
    W["chunkWriter.write(rec)"] --> F{"chunk would grow past the chunk size?"}
    F -- yes --> X[close the chunk]
    F -- no --> R
    X --> R{"Reserve the record, plus the header for a new chunk"}
    R -- refused --> T["run marked truncated, ErrTruncated returned"]
    R -- granted --> O{"chunk open?"}
    O -- no --> N["create the next free chunk, write its header"]
    O -- yes --> A[append the record]
    N --> A
```

Every byte a collector writes is reserved first: stream records and chunk headers, seeds, specs, each copied file plus one tar block per archive entry, the node exits appended to `run.json`, and the model proxy's writes. The operator's actions, the pauses and the changes of conditioning are not counted, so a run out of budget still tells them: without them the rest of it would be misread. The first refusal marks the run truncated and every later reservation is refused, so all streams stop while the simulation goes on. A stream treats `ErrTruncated` as a quiet end, a node exit past the budget is a warning, and any other failure as a warning on its `warn` callback, which the session turns into a scenario warning: observation never stops the scenario. A stream reopened later, such as the log of a node that was reset, continues the chunk numbering instead of overwriting.

### What the operator did

`node_actions` lists every stop, start and reset of a single node, with its interval and, when it failed, its error: `StartNodeAction` writes it as it begins and `EndNodeAction` completes it, so one a crash cut short is there with no end; `node_exits` only the containers that stopped on their own. `pauses` holds the intervals the nodes were frozen in: `StartPause` writes the beginning before any node freezes and `EndPause` the end once every one is thawed, so everything a pause may have touched lies within it. One with an error failed and was undone, with only some of the nodes frozen meanwhile. One with no end goes on, or is the one the run ended in. Neither is among the `notes`, which tell what the observer could not collect and, with their time, the faults that took a node off a medium or its egress.

### Collectors

- **Captures.** `Start` opens each target through the `capture.Opener`: what the interface receives and what it transmits, before the link's conditioning, in the order the kernel handled them. The capture opens before the cable carries anything and lasts as long as it, so a change of conditioning does not touch it; an endpoint cabled again goes on in the same stream. The last recording goroutine of a stream closes its pcap. A source that ends with frames discarded by the kernel, read too late, leaves their number and its endpoint in `run.json` and as a warning. `StopLinks` closes the sources of both ends of the links of a node that ended.
- **Logs.** `Follow` ends the node's previous follower, then copies the container's log from the stream the session's opener returns. Following the same container again (a restart keeps its log) skips the bytes already written; a new container starts from its first byte. `Drain` waits until the log of a container that stopped is written whole, before the container is removed, and tells when it gave up. Lines longer than the reader's buffer are written in pieces, so a guest that never writes a newline does not grow the backend's memory.
- **CAN.** The buses call `CANFrame` from their relay loops, so it never blocks: a record arriving at a full queue is dropped and counted, and `Close` notes the count in `run.json`. Bus and sender names are path-escaped.
- **Signals.** The sampler reads the wall clock and `CLOCK_MONOTONIC` together on every tick, so a line can be placed against `RunStart` exactly even when the wall clock is slewed.
- **Seeds and specs.** The first version of a path wins; the same bytes again change nothing, different bytes are noted in `run.json` and the first copy is kept.
- **Copied files.** `CollectFiles` extracts a container's tar copy of a path into the directory it is given (`FilesDir` or `ResetDir`) at the same path. Entry names are cleaned as rooted paths, so none leaves the copied path's parent; links and devices are skipped.

### Reading recorded runs

`ListRuns` returns a scenario's runs newest first, leaving out any entry of `observed/` without a readable `run.json`. `ReadRun` returns one run's `RunInfo`, size included. `ListFiles` lists a run's regular files, and `OpenFile` opens one of them by that path. It resolves the path through an `os.Root` opened on the run directory, so neither `..` nor a link anywhere along the path leaves the run, and it refuses a final link or a directory. `ArchiveRun` streams a whole run as a tar compressed with gzip at its fastest level: the regular files `ListFiles` lists, in path order, under their run-relative paths, each opened through the same `os.Root`, so no link is archived or followed out of the run. The archive is written as it is read, never held in memory, and closing the reader early stops it. A run still being written archives as a snapshot: each file is cut at the size it had when the archive reached it, and a file gone since the walk listed it is left out. `DeleteRun` removes a run and returns the bytes it held.

## Boundaries

- Configuration: the package receives its values as parameters. The orchestrator builds `Limits` from `chunk_bytes` and `max_run_bytes`; the session passes `signal_sample_interval` and `media_queue_records`. All four are in [`[observer]`](../../../config-reference.md#observer).
- Logging: `Open`, `Close`, `Note`, the `Record*` functions, `CollectFiles` and the readers of recorded runs take a `ctx` first and trace their outcome at TRACE through the logger it carries ([logging](../logging.md)); the log followers trace through the `ctx` given to `NewLogFollowers`. The streaming collectors report problems to their `warn` callback instead, and the package logs nothing above TRACE.
- Host resources: the scenario's `observed/` tree, with directories `0750` and files `0600`; the packet sockets the `capture.Opener` opens inside node namespaces; the containers' log streams and tar copies, through the functions the session passes in.

## Invariants and errors

- A run id is a single path element. `ReadRun`, `ListFiles`, `OpenFile`, `ArchiveRun` and `DeleteRun` return `ErrRunNotFound` for any other id, a missing run or an unparsable `run.json`; `OpenFile` returns `ErrFileNotFound` for a path that is not a regular file of the run.
- `run.json` is never torn: every rewrite goes through a temporary file and a rename.
- A run is closed once: the first closing stays in `run.json`.
- The bytes reserved for a run never exceed `max_run_bytes`; past it writers return `ErrTruncated` and `run.json` says `truncated`.
- Each chunk begins with its stream's header and holds whole records; a record larger than the chunk size gets a chunk to itself.
- The `run.json` writers return their errors; the collectors report theirs through `warn` and stop only the stream that failed.

## Tests

- T1 and T2 next to the sources: the run and `run.json` (`run_test.go`), chunks and budget (`chunk_test.go`), reading runs (`store_test.go`), seeds, specs and copied files (`files_test.go`), and each collector against a fake of its port (`pcap_test.go`, `logs_test.go`, `media_test.go`, `sampler_test.go`).
- `fixture_test.go` pins the on-disk format against the Python SDK's fixture. Real captures and logs run in the session's integration tests (`//go:build integration`).
