# orchestration/observer

## Purpose

`backend/orchestration/observer` records executions of a scenario. A recorded deploy (one that asks to be recorded, or any deploy of a scenario with an `actor` node) opens a run, a directory under the scenario's `observed/` tree, and the run's collectors write into it what happened while the scenario ran: the frames of every wired link, the CAN frames, the containers' logs, the twin's signal values, the files copied into each container before it started, the files copied out of it at teardown, and the events written to `run.json`. The package sits in the orchestration layer. The orchestrator (`orchestration`) opens and closes runs and serves the recorded ones to the API; the session (`orchestration/session`) drives the collectors; the model proxy (`orchestration/observer/modelproxy`) finds a scenario's open run through the orchestrator (`CurrentRun`). The package imports [`domain/capture`](../domain/capture.md) for the capture port and [`domain/medium/canbus`](../domain/medium/canbus.md) for the CAN frame size, and writes pcap files with `gopacket/pcapgo`.

Heracles records runs, not episodes: what an episode is, and how it went, belongs to the external controller that drives deploys through the API.

A run has no size limit: what bounds it is the free space of the disk, which the [session](session.md#the-disk-of-the-run) watches. What a collector could not record is told in the run's notes.

## Data model

```mermaid
classDiagram
    class Run {
        +string ID
        +string Dir
        -int64 chunkBytes
        -Record record
        +Close(reason, now)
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
        -string stream
        -int seq
        -int64 size
        -int lost
        -write(rec)
        -miss(err)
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
```

| Type | Role |
| :--- | :--- |
| `Run` | One execution: its timestamp id, its directory and `run.json`, rewritten whole on every change. |
| `Record` | The content of `run.json`, with the shapes it holds: `Source`, `RunStart`, `NodeExit`, `ConditioningChange`, `LinkConditioning`, `Closing` with its `CloseReason`. |
| `chunkWriter` | One append-only stream written as numbered chunk files, each begun with the stream's header; records are written whole. It counts the records it could not write and tells them. |
| `Captures` | The packet captures of a run: one pcap stream per link endpoint, fed by the capture of its cable. |
| `LogFollowers` | One live copy of each node's container log. |
| `MediaRecorder` | The CAN frames of every bus, through a bounded queue and one writer goroutine. |
| `Sampler` | The signals stream: one JSON line per tick. |
| `RunInfo`, `FileInfo` | What `ReadRun`, `ListRuns` and `ListFiles` return about a recorded run (its `Record`, or why it could not be read, and its size) and its files. `ArchiveRun` returns a reader of the whole run as a gzip-compressed tar. |
| `Source`, `RunStart`, `NodeExit`, `NodeAction`, `Pause`, `ConditioningChange`, `LinkConditioning`, `Closing` | The entries of `run.json`, the fields of `Record`. |
| `SignalSample` | A signal's value in a line of the signals stream. |

A run directory holds:

| Path | Written by |
| :--- | :--- |
| `run.json` | `Open`, `Close`, `Note`, `RecordStart`, `RecordNodeExit`, `StartNodeAction`, `EndNodeAction`, `StartPause`, `EndPause`, and `RecordConditioning`. |
| `pcap/<node>/<iface>-NNNNNN.pcap` | `Captures`: Ethernet frames, nanosecond timestamps. |
| `can/<bus>/<sender>-NNNNNN.pcap` | `MediaRecorder`: link type 227 (SocketCAN), identifier in network byte order. |
| `logs/<node>/<node>-NNNNNN.log` | `LogFollowers`. |
| `signals-NNNNNN.jsonl` | `Sampler`: `time`, `monotonic_ns`, and `values` with a `SignalSample` per signal id: its value and `seq`, the number of writes that produced it. The values of a line are of one instant. |
| `seeds/<node>/<container path>` | `RecordSeed`: the exact bytes of each file copied into the container before it started (a bind with `:copy`). |
| `specs/<name>` | `RecordSpec`: the files the deploy compiled under `var/specs/`. |
| `files/<node>/<container path>` | `CollectFiles`: the regular files and directories copied out of the node's last container, as the scenario stops. |
| `resets/<node>/<n>/<container path>` | `CollectFiles`: the same, out of the container the node's n-th reset replaced (`ResetDir`). |
| `model/<node>/` | The [model proxy](observer/modelproxy.md): the index of an actor's model calls and their bodies. |

`FormatVersion`, written into `run.json`, versions this layout for readers outside the backend, such as the Python SDK. A field added to `run.json` or to a stream's lines, which an older reader ignores, needs no new version; a renamed or reshaped file does. `TestObservedRunFixture` compares a recorded run with the fixture under `sdk/python/tests/fixtures/observed/`, so a format change fails until the fixture is regenerated with `-update`.

## Data flows

### Life of a run

```mermaid
sequenceDiagram
    participant O as orchestration
    participant R as Run
    participant S as orchestration/session
    participant C as collectors
    O->>R: Open(scenarioDir, scenario, source, now, chunkBytes)
    O->>S: session built with the run
    O->>O: register the scenario with its run
    S->>C: NewCaptures, NewLogFollowers, NewMediaRecorder
    S->>C: Captures.Start, StartSignalSampler, Follow
    C->>R: chunks, and a note for what they could not write
    S->>R: RecordStart, RecordSeed, RecordSpec, RecordNodeExit, RecordConditioning
    S->>R: StartNodeAction, EndNodeAction, StartPause, EndPause
    S->>R: CollectFiles at a reset and at teardown
    S->>C: stop and close every collector
    O->>R: Close(reason, now)
    O->>O: forget the scenario
```

`Open` claims the first free id under `observed/`: the UTC second of the deploy, with `-2`, `-3`, ... for a deploy within the same second, using `os.Mkdir` as the atomic check; when `run.json` cannot be written it takes the directory away again. An open run also holds 1 MiB of the disk, in a file that is never part of it, and gives it back for the closing: a teardown that fills the disk must not leave the run without its end. Only an orderly teardown writes a closing, with the reason `destroy`, `shutdown` or `failed`, so a run without one was cut short by a crash. The closing carries the size of the run's other files, which are complete by then, so a closed run is listed without measuring it. Only the first `Close` counts: it writes the closing; a later `Close` changes nothing and returns nil.

### Writing a stream

```mermaid
flowchart TD
    W["chunkWriter.write(rec)"] --> F{"chunk would grow past the chunk size?"}
    F -- yes --> X[close the chunk]
    F -- no --> O
    X --> O{"chunk open?"}
    O -- no --> N["create the next free chunk, write its header"]
    O -- yes --> A[append the record]
    N --> A
    A -- fails --> T["cut the chunk back to the record before, count the record as missing"]
    N -- fails --> T2["remove the chunk, count the record as missing"]
```

A write fails when the disk is full, or when the disk itself does. The chunk then ends with the last whole record, so it still reads, and the stream goes on with the next record: once there is space it records again. The writer tells its owner when the first record goes missing, and at its close how many did and between which moments. A stream reopened later, such as the log of a node that was reset, continues the chunk numbering instead of overwriting.

The collectors tell what they could not record through the `tell` callback they are given: the session makes each a scenario warning and a note in `run.json`. Observation never stops the scenario. A note that cannot be written stays in memory, and the next rewrite of `run.json` carries it.

### What the operator did

`node_actions` lists every stop, start and reset of a single node, with its interval and, when it failed, its error: `StartNodeAction` writes it as it begins and `EndNodeAction` completes it, so one a crash cut short is there with no end; `node_exits` only the containers that stopped on their own. `pauses` holds the intervals the nodes were frozen in: `StartPause` writes the beginning before any node freezes and `EndPause` the end once every one is thawed, so everything a pause may have touched lies within it. One with an error failed and was undone, with only some of the nodes frozen meanwhile. One with a `reason` is the observer's own, on [a disk nearly full](session.md#the-disk-of-the-run). One with no end goes on, or is the one the run ended in. Neither is among the `notes`, which tell what the observer could not collect and, with their time, the faults that took a node off a medium or its egress.

### Collectors

- **Captures.** `Start` opens each target through the `capture.Opener`: what the interface receives and what it transmits, before the link's conditioning, in the order the kernel handled them. The capture opens before the cable carries anything and lasts as long as it, so a change of conditioning does not touch it; an endpoint cabled again goes on in the same stream. The last recording goroutine of a stream closes its pcap. A source that ends with frames discarded by the kernel, read too late, tells their number and its endpoint. Every stop reads out the frames already received before it closes the socket ([packetcap](../adapters/packetcap.md#stopping)); `StopLinks` does so for both ends of the links of a node that ended, and returns when they are written.
- **Logs.** `Follow` ends the node's previous follower, then copies the container's log from the stream the session's opener returns. Following the same container again (a restart keeps its log) skips the bytes already written or told as missing; a new container starts from its first byte. Lines longer than the reader's buffer are written in pieces, so a guest that never writes a newline does not grow the backend's memory. `Drain` waits until the log of a container that stopped is written whole, before the container is removed, and tells when it gave up. A log that breaks before its container stops is told.
- **CAN.** The buses call `CANFrame` from their relay loops, so it never blocks: a record arriving at a full queue is dropped and counted, and `Close` tells the count. Bus and sender names are path-escaped.
- **Signals.** The sampler reads the wall clock and `CLOCK_MONOTONIC` together on every tick, so a line can be placed against `RunStart` exactly even when the wall clock is slewed. A tick whose clock or values cannot be recorded is a missing record. A paused scenario gives nothing to sample, since its signals stand still.
- **Seeds and specs.** The first version of a path wins; the same bytes again change nothing, different bytes are noted in `run.json` and the first copy is kept.
- **Copied files.** `CollectFiles` extracts a container's tar copy of a path into the directory it is given (`FilesDir` or `ResetDir`) at the same path. Entry names are cleaned as rooted paths, so none leaves the copied path's parent; links and devices are skipped. A name that is not UTF-8, which the API cannot carry, is written with each such byte as `%XX`, and noted; one that becomes the name of another file is not written, and counted. A file that cannot be written whole is removed and keeps no other out: the error counts what is missing.

### Reading recorded runs

`ListRuns` returns a scenario's runs, in no order. An entry of `observed/` without a `run.json` is not a run; one whose `run.json` cannot be read or parsed is, with the reason in `LoadError` and the start its id tells, so it can be seen, downloaded and deleted. `ReadRun` returns one run's `RunInfo`. The size of a closed run is the one its closing holds; that of any other, and of one whose closing holds none, is measured, and a note says so when it cannot be. `ReadRunFiles` returns a run with its files, listed once, and the size they sum to.

`walkRun` says which files a run has, for the size, the listing and the archive: every regular file but the temporary one `run.json` is rewritten through. `ListFiles` lists them, directory by directory in name order. `OpenFile` opens one of them by that path, from any byte on, for a reader that follows a file that grows. Every path resolves through an `os.Root` opened on the run directory, so none leaves the run, and a link or a directory is no file of it.

`ArchiveRun` streams a whole run as a tar compressed with gzip at its fastest level, under run-relative paths. The archive is written as it is read, never held in memory, and closing the reader early stops it. A run still being written archives as a snapshot: each file is cut at the size it had when the archive reached it. A file that is gone, as when the run is deleted meanwhile, or that shrinks while it is copied fails the archive, so a partial one never looks whole. `DeleteRun` removes a run and returns the bytes it held.

## Boundaries

- Configuration: the package receives its values as parameters. The orchestrator passes the size of a stream's files to `Open`; the session passes `signal_sample_interval` and `media_queue_records`, both in [`[observer]`](../../../config-reference.md#observer).
- Logging: `Open`, `Close`, `Note`, the `Record*` functions, `CollectFiles` and the readers of recorded runs take a `ctx` first and trace their outcome at TRACE through the logger it carries ([logging](../logging.md)); the log followers trace through the `ctx` given to `NewLogFollowers`. The streaming collectors report problems to their `tell` callback instead, and the package logs nothing above TRACE.
- Host resources: the scenario's `observed/` tree, with directories `0750` and files `0600`; the packet sockets the `capture.Opener` opens inside node namespaces; the containers' log streams and tar copies, through the functions the session passes in.

## Invariants and errors

- A run id is a single path element. `ReadRun`, `ListFiles`, `OpenFile`, `ArchiveRun` and `DeleteRun` return `ErrRunNotFound` for any other id and for a missing run, and `ReadRun` for a directory without a `run.json`; `OpenFile` returns `ErrFileNotFound` for a path that is not a regular file of the run. Any other failure to open keeps its cause.
- `run.json` is never torn: every rewrite goes through a temporary file and a rename.
- A run is closed once: the first closing stays in `run.json`.
- A full disk leaves every file of a run readable: `run.json` as it last was, each stream with whole records, no copied file cut short.
- Nothing is lost in silence: a record, a capture, a log or a file that is missing has a note.
- Each chunk begins with its stream's header and holds whole records; a record larger than the chunk size gets a chunk to itself.
- The `run.json` writers return their errors; the collectors tell theirs through `tell` and go on.

## Tests

- T1 and T2 next to the sources: the run and `run.json` (`run_test.go`), chunks (`chunk_test.go`), a full disk, which a limit on the size of the process's files stands for (`fulldisk_test.go`), reading runs (`store_test.go`), seeds, specs and copied files (`files_test.go`), and each collector against a fake of its port (`pcap_test.go`, `logs_test.go`, `media_test.go`, `sampler_test.go`).
- `fixture_test.go` pins the on-disk format against the Python SDK's fixture. Real captures and logs run in the session's integration tests (`//go:build integration`).
