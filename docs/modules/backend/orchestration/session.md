# orchestration/session

## Purpose

`backend/orchestration/session` runs one deployed scenario from start to teardown. It brings up the scenario's media and nodes in order, keeps the scenario running until it is stopped or a medium fails, and then tears everything down. While the scenario runs, it serves operations on single nodes (restart, rebuild, stop, logs, exec, shell, display, VM snapshots) and on the whole scenario (pause, resume, link conditioning, status and diagnostics). The package sits in the orchestration layer. The orchestrator (`orchestration`) builds one `Session` per running scenario and drives it on behalf of the API. The session calls the domain: [`domain/deployment`](../domain/deployment.md) for the containers, the media managers ([`ethernet`](../domain/medium/ethernet.md), [`wifi`](../domain/medium/wifi.md), [`hardware`](../domain/medium/hardware.md), [`canbus`](../domain/medium/canbus.md), [`signalloop`](../domain/medium/signalloop.md)) for the links, and [`qmp`](../domain/deployment/qmp.md) for VM snapshots. It records what happens into an [observer](observer.md) run and reports progress on an [event bus](events.md).


## Data model

```mermaid
classDiagram
    class Session {
        -Phase ph
        -Mutex ops
        -Mutex mu
        -mediumEntry[] media
        -map exitGen
        +Run(ctx) error
        +RestartNode(ctx, node)
        +RemoveNode(ctx, node)
        +StopNode(ctx, node)
        +Pause(ctx)
        +Resume(ctx)
        +ConditionLink(ctx, node, iface, out, in)
        +Snapshot(ctx, node, name)
        +RestoreSnapshot(ctx, node, name)
        +ListSnapshots(ctx, node) SnapshotInfo[]
        +Status(ctx) Status
        +Events() chan
    }
    class mediumEntry {
        +string Name
        +string LeftBehind
        +string AttachMsg
        +any Manager
    }
    class runners {
        -chan results
        -int pending
        +start(ctx, media, emit)
        +next(ctx) error
        +wait() error
    }
    class Config {
        +Scenario
        +Deployer
        +Linker
        +WifiMgr
        +HardwareMgr
        +Run
        +Logging
    }
    Session *-- mediumEntry
    Session ..> runners : Run
    Session ..> Config : New
    Session --> DeploymentManager : mgr
    Session --> EthernetManager : ethernetMgr
    Session --> ObserverRun : run
```

| Type | Role |
| :--- | :--- |
| `Session` | One scenario's lifecycle, its phase, and the node operations. |
| `Config` | Everything `New` needs: the scenario, the domain ports and managers, the observer run, the logger and the timing settings. |
| `Phase` | `starting`, `running`, `pausing`, `paused`, `stopping`, `stopped`, `failed`. `Failure` returns the message of the transition into `failed`, the one the error event carries, and nothing in any other phase; `FailureErr` returns the error behind it. |
| `StartupError` | The error `Run` returns when the scenario never came up, wrapping the startup failure joined with the rollback's. The orchestrator uses it to tell a failed deploy from a scenario that failed while running. |
| `ErrDockerUnreachable`, `ErrDockerRefused`, `DockerError` | The sentinels of an operation that failed because the Docker daemon could not be reached at all, and of one the daemon refused in the resource's present state, and the one helper that puts them over such an error (`deployment.DaemonUnreachable`, `deployment.DaemonRefused`), once; nil and any other error pass unchanged. The orchestrator applies it to what its public methods return. |
| `mediumEntry` | One medium in attach and teardown order, with the name used in events and errors. Its roles (`medium.Runner`, `Attacher`, `Teardowner`) are found by type assertion. |
| `runners` | The media that run for the scenario's whole life (the signal bus); the first one to stop ends the scenario. |
| `Status`, `NodeMetrics`, `SignalDiagnostics`, `Summary` | Snapshots returned to the API. `Summarize` fills a `Summary` from the descriptor; its `Revision`, `GitHubRepository`, `Phase` (the `Phase` string of the scenario's session; without one `stopped`, or `failed` while the orchestrator's record of a failed deploy exists), `Failure` (why the phase is `failed`, in one line) and `UpdatedAt` (when the sources last changed, zero when unknown) are set by the orchestrator, which owns the sources and the live sessions. |
| `NodeTypeCount` | A `Summary`'s breakdown of its nodes by library node type (with the category of the type's first node, empty for a type without one), most numerous first, ties by name. `Summarize` computes it from the resolved scenario at each listing; it is never stored. |

Two locks protect the state. `mu` guards the phase and the deployment state (`mgr`, `ethernetMgr`, the exit generations) for short reads. `ops` serialises the long operations (node operations, pause, resume, link conditioning and teardown), because each of them rewires shared media state over several calls.

## Data flows

### Start

```mermaid
flowchart TD
    A["Run(ctx)"] --> B[start the signal bus runner]
    B --> C[prepare wifi radios, check host hardware]
    C --> D["deploy nodes (deployment.Manager)"]
    D --> E[follow logs, watch container exits]
    E --> F["attach media: wifi, links, hardware, CAN"]
    F --> G[start captures and signal sampling]
    G --> I[wait for VM guests, provision OpenPLC]
    I --> J[set the simulated nodes' start instant]
    J --> K[phase running, supervise]
    C -- error --> R[rollback]
    D -- error --> R
    F -- error --> R
    I -- error --> R
    J -- error --> R
    R --> X[phase failed]
```

Each step emits an event, so the GUI shows the deploy's progress. The domain steps report finer progress through a `report` callback, which the session turns into info events: `deployment.Manager.Deploy` reports the network, each image and each started node, and each medium's `Attach` reports every link, uncabled interface, radio, host resource and CAN bus it wires. A failure rolls back what was brought up so far: it silences the exit watchers, stops observing, tears the media down in order, then removes the containers. The returned error joins the cause with everything the rollback could not undo. The start instant is set by the signal bus once every simulated node is ready, or once `[signal] start_timeout` expires; late nodes join the instant's grid when they become ready.

### Supervise and teardown

```mermaid
sequenceDiagram
    participant O as orchestrator
    participant S as Session
    participant R as runners
    participant D as deployment.Manager
    O->>S: cancel the Run ctx
    R-->>S: or a runner stops
    S->>S: cancel the run ctx
    S->>S: phase stopping, under ops
    S->>S: stop captures and sampler
    S->>D: copy observed files out
    S->>S: tear media down
    S->>D: remove containers
    S->>R: wait for every runner
    S->>S: phase stopped or failed
```

`Run` returns when the orchestrator cancels its context or when a runner stops. The run context is cancelled first, so a node operation in flight gives up the `ops` lock that the teardown waits for. Before the containers are removed, the observed files (seed files and, for an `actor` node, its workspace) are copied out within `[orchestration] evidence_timeout`. The session ends `stopped`; it ends `failed` when a runner stopped or any teardown step failed, and `Run` then returns every error joined.

### Node operations

`RestartNode` restarts a container in place. `RemoveNode` rebuilds a container from the session's definition, then waits for a VM guest or loads and starts an OpenPLC node's program, as the deploy does. `StopNode` disconnects a node's links and then stops its container. Each operation, like a pause and a resume, runs under `ops`. A client that left before its turn came is refused; once the operation has begun, only the scenario's stop cancels it, so a client that disconnects halfway never leaves a node stopped or half wired. They refuse a scenario that is not running, an unknown node, and a node that holds host hardware or is linked to one. A restarted or rebuilt container gets a fresh network namespace, so the node is rewired: its interfaces and links are recreated through the new namespace and the links' captures restart, its radios are reapplied, and its CAN buses are rebuilt. Every medium is tried, and the errors are joined.

An interface follows its node and a cable needs both of its nodes. When a node stops, exits or loses its container, its neighbours keep their interfaces with no cable in them (up, addressed, no carrier). When a node comes back, the links to its running neighbours are wired, and the others stay out until those neighbours are restarted; a CAN bus likewise comes up between its running members. A restart or rebuild that starts no container puts the old one, if it is still there, back under watch.

Before stopping a node, the session marks the stop as its own (`quietExit`), so the exit watcher does not report it as a node exit.

### Pause and resume

`Pause` freezes every running container through `deployment.Manager.PauseAll` (Docker's `pause`, the cgroup freezer), and `Resume` thaws them. A frozen container keeps its network namespace, so the links, radios, CAN interfaces, lent ports and captures stay in place, and the exit watchers and log followers stay open: a frozen container still counts as running. While the scenario is paused, the captures record no frames, because the nodes send none, and the signal sampler keeps recording the values the nodes left on the bus. The run notes the moment of each pause and resume, so a reader can tell the frozen interval apart. A container that had already exited is not paused. Stopping a paused scenario thaws each container before stopping and removing it.

### Exits

A watcher waits on every container. When a container stops without the session having caused it, the session disconnects the node's links, whose other ends stay uncabled, records the exit in the observer run and emits a warning. A per-node generation counter keeps a watcher from an earlier container silent.

### VM snapshots

```mermaid
sequenceDiagram
    participant A as caller
    participant S as Session
    participant D as Deployer
    participant Q as qmp.Client
    A->>S: Snapshot(ctx, node, name)
    S->>D: find the QMP bridge
    loop while socat finds no socket or no listener, up to 30 s
        S->>D: open an exec stream
        S->>Q: negotiate
    end
    S->>Q: savevm name
    Note over S,D: when ctx ends, the stream is closed
    Q-->>S: reply or error
    S->>D: close the stream
```

The QMP client has no context, so the session enforces every bound by closing the exec stream. QEMU serves one monitor client at a time and queues the others without a word, so QMP calls on one node take turns (one token per node, waited for within the caller's context). A whole call, waits included, ends after 10 minutes (`qmpCallBound`, the SDK's lifecycle timeout, as a savevm of a large guest takes minutes) with a deadline error that names the bound, or earlier when the caller's context ends. A bridge that connects but receives no greeting within 10 s (`qmpGreetingWait`) fails with `ErrVMMonitorBusy`: another client holds the monitor. The bridge is opened without a TTY (`Deployer.OpenBridge`), so socat exits when the stream closes and never keeps the monitor after its call; the console and display bridges are opened the same way. The bridge runs as the `qemu` user, who owns the socket (`deployment.QMPBridge`). Right after a deploy, QEMU may not have created its QMP socket yet, or not be listening on it: socat prints its own error and exits, and `Negotiate` fails with a `qmp.GreetingError`. Only when that line says "No such file or directory" or "Connection refused" does the session open a new bridge and try again, pausing 50 ms and doubling each pause up to 1 s, for at most 30 s (`vmMonitorWait`) and never past the caller's context. If the monitor is still down at the bound, the call fails with `ErrVMNotReady` over the last `qmp` error, which quotes socat's line; if the context ends first, with the context's error. Any other failure is returned at once: a different socat line (such as "Permission denied", which no wait would cure), an empty stream, or a QMP error; the API maps those to Internal, quoting socat. `RestoreSnapshot` follows the same path with `loadvm`, and `ListSnapshots` with `query-block`, returning the guest's snapshots newest first (`SnapshotInfo` aliases `qmp.SnapshotInfo`). The snapshots live in the disks' temporary overlay, so a node restart, a rebuild or a redeploy starts with none. A node with no guest fails with `ErrNotAVMNode`.

## Boundaries

```mermaid
flowchart LR
    subgraph orchestration
        O[orchestrator] --> S[Session]
        S --> OB[observer]
        S --> EV[events bus]
    end
    subgraph domain
        S --> DEP[deployment]
        S --> MED["medium: ethernet, wifi, hardware, canbus, signalloop"]
        S --> QMP[deployment/qmp]
    end
    subgraph adapters
        DEP --> DOCKER[docker]
        MED --> NET["netlink, socketcan, dot11, host"]
    end
```

- **Configuration.** The orchestrator passes these values from `config.toml` through `Config`:
    - [`[deployment]`](../../../config-reference.md#deployment) `readiness_timeout` and `readiness_interval`;
    - [`[signal]`](../../../config-reference.md#signal) `max_connections`, `start_margin` and `start_timeout`;
    - [`[can]`](../../../config-reference.md#can) `default_bitrate`, `tx_queue_frames` and `restart`;
    - [`[observer]`](../../../config-reference.md#observer) `signal_sample_interval`, `actor_workspace` and `media_queue_records`;
    - [`[orchestration]`](../../../config-reference.md#orchestration) `evidence_timeout`;
    - [`[paths]`](../../../config-reference.md#paths) `vm_dir`.
- **Host resources.** Under the scenario's directory, the session creates `var/bus/signal/` (the signal bus socket) and `var/specs/` (the compiled node specs). Containers, namespaces, links, radios, CAN interfaces and lent ports are created through the domain managers; the session never calls an adapter directly.
- **Logging.** The session logger, which the orchestrator wraps so that each record is also published as an event, travels in the context of every operation. Progress and problems go out as events through `Emit`.

## Invariants and errors

- Long operations never interleave: node operations, pause, resume, link conditioning and teardown hold `ops` for their whole duration.
- Media are attached in the order wifi, links, hardware, CAN, and torn down in reverse. A teardown or rollback tries every medium and joins all their errors, each named by its medium.
- A startup failure always rolls back, and its error joins the cause with what the rollback left behind. The phase then becomes `failed`, and `Run` returns the error as a `StartupError`. A failure after the scenario came up (a medium that stops, a teardown, a pause or a resume) also ends in `failed` and is kept for `Failure`, but is not a `StartupError`.
- A failure the session ends in `failed` with (startup, teardown, pause, resume) is marked by `DockerError` before its message is built, so when the Docker daemon could not be reached the error event and `Failure` start with "the docker daemon cannot be reached" and `FailureErr` is `ErrDockerUnreachable`. A rebuilt node's error event is marked the same way.
- An exit the session caused (stop, restart, rebuild, teardown) is never reported as a node exit. A pause causes none.
- The event bus closes when `Run` returns; the deploy log closes after the media recordings are written.
- Operations return `ErrNotRunning`, `ErrNotPaused`, `ErrNodeNotFound`, `ErrHardwareNode`, `ErrNotAVMNode`, `ErrVMNotReady` (a vm monitor that stayed down past 30 s, for the snapshot calls), `ErrVMMonitorBusy` (a monitor held by another client), `ErrSignalNotFound`, `ErrLinkNotFound`, `ErrLinkNotWired` (a link whose cable is out because one of its nodes is down) or `ErrInvalidConditioning`, wrapped with the scenario and the node, for the API to map.
- A problem in the observer (a capture, a log, a copied file) is a warning and a note in the run, never a scenario failure.

## Tests

- T1 and T2 next to the sources, against fakes of the deployer, the linker, the CAN medium and a QMP guest (`test_fakes_test.go`): the startup, rollback and teardown (`session_*_test.go`), node operations (`node_ops_test.go`, and `node_lifecycle_test.go` for interfaces and buses with a neighbour down, a client that leaves, and an OpenPLC rebuild), access and snapshots (`access_test.go`), diagnostics (`diagnostics_test.go`) and observation into a real observer run (`observe_test.go`).
- T3 lives in the `*_integration_test.go` files (`//go:build integration`): they deploy real scenarios on Docker and need a privileged host.
