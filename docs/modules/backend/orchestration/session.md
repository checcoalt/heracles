# orchestration/session

## Purpose

`backend/orchestration/session` runs one deployed scenario from start to teardown. It brings up the scenario's media and nodes in order, keeps the scenario running until it is stopped or a medium fails, and then tears everything down. While the scenario runs, it serves operations on single nodes (restart, rebuild, stop, logs, exec, shell, display, VM snapshots) and on the whole scenario (pause, resume, link conditioning, status and diagnostics). The package sits in the orchestration layer. The orchestrator (`orchestration`) builds one `Session` per running scenario and drives it on behalf of the API. The session calls the domain: [`domain/deployment`](../domain/deployment.md) for the containers, the media managers ([`ethernet`](../domain/medium/ethernet.md), [`wifi`](../domain/medium/wifi.md), [`hardware`](../domain/medium/hardware.md), [`canbus`](../domain/medium/canbus.md), [`signalloop`](../domain/medium/signalloop.md)) for the links, and [`qmp`](../domain/deployment/qmp.md) for VM snapshots. It records what happens into an [observer](observer.md) run, and tells it through its logger, whose records are the scenario's [events](events.md).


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
        +State() Phase, error
        +LeftBehind() error
        +Up() chan
    }
    class mediumEntry {
        +string Name
        +string LeftBehind
        +string AttachMsg
        +wirer
    }
    class background {
        -chan ended
        -error err
        +failed() error
    }
    class Config {
        +Scenario
        +Prepare(ctx) Prepared
        +PKIDir
        +Deployer
        +Linker
        +Logger
    }
    class Prepared {
        +Scenario
        +WifiMgr
        +HardwareMgr
        +Run
    }
    Session *-- mediumEntry
    Session ..> background : signal bus, disk watch
    Session ..> Config : New
    Config ..> Prepared : Prepare gives
    Session --> DeploymentManager : mgr
    Session --> EthernetManager : ethernetMgr
    Session --> ObserverRun : run
```

| Type | Role |
| :--- | :--- |
| `Session` | One scenario's lifecycle, its phase, and the node operations. |
| `Config` | Everything `New` needs: the declared scenario, the step that prepares it, the domain ports, the directories it reads from, the logger and the timing settings. |
| `Prepared` | What the preparation gives: the scenario with its nodes' signals, the managers of its radios and of the hardware it borrows, and its observer run. |
| `Phase` | `starting`, `running`, `pausing`, `paused`, `stopping`, `stopped`, `failed`. `State` returns the phase and, when it is `failed`, why, the text of the error event; `Phase` and `Failure` return one of the two. `LeftBehind` returns what the teardown could not undo. |
| `ErrDockerUnreachable`, `ErrDockerRefused`, `DockerError` | The sentinels of an operation that failed because the Docker daemon could not be reached at all, and of one the daemon refused in the resource's present state, and the one helper that puts them over such an error (`deployment.DaemonUnreachable`, `deployment.DaemonRefused`), once; nil and any other error pass unchanged. The orchestrator applies it to what its public methods return. |
| `mediumEntry` | One medium in attach and teardown order, with the name used in events and errors and the manager that attaches it and tears it down. |
| `background` | Work that lasts as long as the session: the signal bus, whose stop ends the scenario, and the watch of the run's disk. |
| `SpaceConfig` | How the disk of the run is watched: how to read its free space, the two thresholds and the interval. |
| `Status`, `NodeMetrics`, `SignalDiagnostics`, `Summary` | Snapshots returned to the API. `Summarize` fills a `Summary` from the descriptor; its `Revision`, `GitHubRepository`, `Phase` (that of the scenario's session; without one `stopped`, or `failed` while its last run is recorded as failed), `Failure` (why the phase is `failed`, in one line) and `UpdatedAt` (when the sources last changed, zero when unknown) are set by the orchestrator, which owns the sources and the live sessions. |
| `NodeTypeCount` | A `Summary`'s breakdown of its nodes by library node type (with the category of the type's first node, empty for a type without one), most numerous first, ties by name. `Summarize` computes it from the resolved scenario at each listing; it is never stored. |

Two locks protect the state. `mu` guards the phase and the deployment state (`mgr`, `ethernetMgr`, the exit generations) for short reads. `ops` serialises the long operations (node operations, VM snapshots, pause, resume, link conditioning and teardown), because each of them rewires shared media state over several calls, or needs the node to stay as it is meanwhile.

## Data flows

### Start

```mermaid
flowchart TD
    A["Run(ctx)"] --> P["Prepare: check the scenario, claim the host, open the run"]
    P --> B[start the signal bus]
    B --> C[prepare wifi radios, check host hardware]
    C --> D["deploy nodes (deployment.Manager)"]
    D --> E[follow logs, watch container exits]
    E --> F["attach media: wifi, links, hardware, CAN"]
    F --> G[start captures and signal sampling]
    G --> I[wait for VM guests, provision OpenPLC]
    I --> J[set the simulated nodes' start instant]
    J --> K[phase running, supervise]
    P -- error or stop --> R[teardown]
    C -- error --> R
    D -- error --> R
    F -- error --> R
    I -- error --> R
    J -- error --> R
    R --> X["phase failed, or stopped when a stop cut the startup short"]
```

Each step emits an event, so the interface shows the deploy's progress. The domain steps report finer progress through a `report` callback, which the session turns into `INFO` events: `deployment.Manager.Deploy` reports the network, each image it builds or pulls and each started node, and each medium's `Attach` reports every link, uncabled interface, radio, host resource and CAN bus it wires. `Up` closes when the scenario runs. The media are wired between the nodes that run: one that has exited stays without its interfaces, its exit a warning, and the scenario comes up without it. The guests of the vm nodes are awaited together. The start instant is set by the signal bus once every simulated node is ready, or once `[signal] start_timeout` expires; late nodes join the instant's grid when they become ready.

### Supervise and teardown

```mermaid
sequenceDiagram
    participant O as orchestrator
    participant S as Session
    participant R as signal bus
    participant D as deployment.Manager
    O->>S: cancel the Run ctx
    R-->>S: or the signal bus stops
    S->>S: decide why the run ends
    S->>S: cancel the run ctx
    S->>S: phase stopping, under ops
    S->>S: stop captures and sampler
    S->>D: copy observed files out
    S->>S: tear media down
    S->>D: remove containers
    S->>R: wait for the signal bus
    S->>S: phase stopped or failed
```

A run ends when the orchestrator cancels its context, when the signal bus stops, when a scenario on a full disk [cannot be paused](#the-disk-of-the-run) or when the startup fails. Why it ended is decided once, as the end begins, by what ended it: a stop asked for while a failed scenario is being torn down, or as a failure of its own ends it, changes neither its failure nor its run's close reason, and a stop that cuts the startup short is a stop, not a failure. `Run` returns the cause its context was cancelled with, nil for a scenario that broke by itself. The run context is cancelled first, so a node operation in flight gives up the `ops` lock that the teardown waits for.

The teardown is the same for a startup that failed, one that was stopped and a scenario that ran. It undoes what was brought up, tries every step and joins the errors; when the scenario had come up, the observed files (the files copied into the nodes and, for an `actor` node, its workspace) are first copied out within `[orchestration] evidence_timeout`. What it could not undo is `LeftBehind`. The session ends `stopped`, or `failed` when it broke or left something behind.

### Node operations

`RestartNode` restarts a container in place. `RemoveNode` rebuilds a container from the session's definition, then waits for a VM guest or loads and starts an OpenPLC node's program, as the deploy does. `StopNode` disconnects a node's links and then stops its container. Each operation, like a pause and a resume, runs under `ops`. A client that left before its turn came is refused; once the operation has begun, only the scenario's stop cancels it, so a client that disconnects halfway never leaves a node stopped or half wired. They refuse a scenario that is not running, an unknown node, and a node that holds host hardware or is linked to one. A restarted or rebuilt container gets a fresh network namespace, so the node is rewired: its interfaces and links are recreated through the new namespace and the links' captures restart, its radios are reapplied, and its CAN buses are rebuilt. Every medium is tried, and the errors are joined.

An interface follows its node and a cable needs both of its nodes. When a node stops, exits or loses its container, its neighbours keep their interfaces with no cable in them (up, addressed, no carrier). When a node comes back, the links to its running neighbours are wired, and the others stay out until those neighbours are restarted; a CAN bus likewise comes up between its running members. A restart or rebuild that starts no container puts the old one, if it is still there, back under watch.

Before stopping a node, the session marks the stop as its own (`quietExit`), so the exit watcher does not report it as a node exit.

### Pause and resume

`Pause` freezes every running container through `deployment.Manager.PauseAll` (Docker's `pause`, the cgroup freezer), and `Resume` thaws them. A frozen container keeps its network namespace, so the links, radios, CAN interfaces, lent ports and captures stay in place, and the exit watchers and log followers stay open: a frozen container still counts as running. While the scenario is paused the nodes send nothing and the signals, which stand still, are not sampled; what a real device on a lent port sends is still captured, unless the disk is [under its reserve](#the-disk-of-the-run). The run notes the moment of each pause, with the observer's reason when it has one, and of each resume, so a reader can tell the frozen interval apart. A container that had already exited is not paused. Stopping a paused scenario thaws each container before stopping and removing it.

### The disk of the run

A run has no size limit: it may take the disk down to a reserve, `[observer] min_free_bytes`. While a recorded session lives, `watchSpace` reads the free space of the disk that holds the run's directory, which may be another than the scenario's, every `space_check_interval`, the first time as soon as the run is opened, so a deploy on a disk already short says so among its first events.

```mermaid
flowchart TD
    C["read the free space"] --> L{"how much?"}
    L -->|"under [diagnostics] min_free_bytes"| W1["warning, once"]
    L -->|"under twice the reserve"| W2["warning, once more"]
    L -->|"under the reserve, running"| P["Pause"]
    L -->|"under the reserve, paused by the user"| E["captures end until the resume"]
    P -- done --> T["captures end; reason in the status, an event and the pause's note"]
    P -- fails --> S["the scenario is stopped, its run closed"]
```

The frozen nodes write nothing, so nothing of theirs goes unrecorded: the user frees space and resumes, or stops the scenario, whose teardown writes into the reserve. Two things do not stop with the nodes. Their network stays up, so a real device could go on filling the disk: under the reserve the captures of a paused scenario end, whoever paused it, and start again before the nodes do, and the run of a scenario with host hardware notes that what the devices send meanwhile is missing. A model's answer already on its way to an actor is recorded to its end. `Resume` refuses with `ErrNoSpace` while the space is under the reserve, whoever paused the scenario. `Status` gives the reason as `PauseReason`.

When the pause fails, the session stops the scenario. The reserve is still there, so the files are copied out and the run is closed, complete up to its end and with the reason; going on would lose records without end, and trying again would freeze and thaw the nodes at every check. A free space that cannot be read is a warning, and the scenario goes on. A disk that another program fills faster than the check sees leaves the run readable, with what is missing [in its notes](observer.md#writing-a-stream).

### Exits

A watcher waits on every container. When a container stops without the session having caused it, the session disconnects the node's links, whose other ends stay uncabled, records the exit in the observer run and emits a warning. It waits for the operation under way, such as a snapshot, but the exit is recorded with the moment it happened. A per-node generation counter keeps a watcher from an earlier container silent.

### Reaching into a node

`Logs` and `Metrics` read a node's container, stopped or not. `Shell`, `Display` and the snapshot calls run a command in it, which Docker refuses while the container is stopped or frozen by a pause. The session asks Docker rather than its own state, so there is one answer and no race: `ErrNodeNotRunning`, for a container that refuses the command as for one that is gone.

| Call | On a vm | On any other node |
| :--- | :--- | :--- |
| `Shell` | the guest's serial console, never a shell in the launcher's container | bash, or `sh` where there is none |
| `Display` | the guest's framebuffer, over QEMU's VNC server; `ErrNoDisplay` for a vm whose `display` is `serial` | `ErrNotAVMNode` |
| `Snapshot`, `RestoreSnapshot`, `ListSnapshots` | the guest's checkpoints, over QMP | `ErrNotAVMNode` |

A guest that does not serve yet what a call needs is `ErrVMNotReady`. `Shell` and `Display` probe the socket once (`deployment.Bridge.Reachable`) and answer at once, since the client can ask again; the snapshot calls wait.

### VM snapshots

```mermaid
sequenceDiagram
    participant A as caller
    participant S as Session
    participant D as Deployer
    participant Q as qmp.Client
    A->>S: Snapshot(ctx, node, name)
    S->>S: check the name, take ops
    loop until QEMU greets, within vm_monitor_timeout
        S->>D: open an exec stream onto the QMP socket
        S->>Q: negotiate
    end
    S->>Q: savevm name
    Q-->>S: reply or error
    S->>D: close the stream
```

A snapshot call is a change to the running scenario like a restart or a pause: it runs under `ops`, so the node is not paused, restarted or stopped meanwhile and QEMU, which serves one monitor client at a time, never has two. A client that left before its turn is refused; one that leaves later ends a listing, but not a snapshot or a restore, since QEMU cannot interrupt a `savevm` or a `loadvm`. Only the scenario's stop does, or `vm_snapshot_timeout`, with a deadline error that names it.

The QMP client blocks on its stream, so the session enforces every bound by closing the exec stream. The bridge runs as the `qemu` user, who owns the socket (`deployment.QMPBridge`), without a TTY, so socat exits when the stream closes and never keeps the monitor after its call. A monitor that is not up yet, or that connects and stays silent, as behind another client, gives no greeting (`qmp.ErrNoGreeting`): the session opens a new bridge every 250 ms until `vm_monitor_timeout`, then fails with `ErrVMNotReady` over the last `qmp` error, which holds socat's complaint.

`Snapshot` refuses a name QEMU would misread (`ErrInvalidSnapshotName`) before it takes its turn. `RestoreSnapshot` answers `ErrSnapshotNotFound` for a name the guest does not hold, and leaves the guest running. When the `loadvm` itself fails, or gives no answer within the limit, the guest may be stopped or half restored inside a container that still runs, so the session stops the node and the error says so: its state is then what it looks like, and a start boots the guest anew. A node linked to host hardware is stopped too, although `StopNode` refuses it: its port cannot follow a new namespace, so only a new deploy starts it again, as the error says. `ListSnapshots` returns the guest's snapshots newest first (`SnapshotInfo` aliases `qmp.SnapshotInfo`). The snapshots live in the disks' temporary overlay, so a node restart, a rebuild or a redeploy starts with none.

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
    - [`[deployment]`](../../../config-reference.md#deployment) `readiness_timeout`, `readiness_interval`, `vm_monitor_timeout` and `vm_snapshot_timeout`;
    - [`[signal]`](../../../config-reference.md#signal) `max_connections`, `start_margin` and `start_timeout`;
    - [`[can]`](../../../config-reference.md#can) `default_bitrate`, `tx_queue_frames` and `restart`;
    - [`[observer]`](../../../config-reference.md#observer) `signal_sample_interval`, `actor_workspace`, `media_queue_records`, `min_free_bytes` and `space_check_interval`;
    - [`[diagnostics]`](../../../config-reference.md#diagnostics) `min_free_bytes`;
    - [`[orchestration]`](../../../config-reference.md#orchestration) `evidence_timeout`;
    - [`[paths]`](../../../config-reference.md#paths) `vm_dir`.
- **Host resources.** Under the scenario's directory, the session creates `var/bus/signal/` (the signal bus socket) and `var/specs/` (the compiled node specs). Containers, namespaces, links, radios, CAN interfaces and lent ports are created through the domain managers; the session never calls an adapter directly.
- **Logging.** The session's logger, whose records from `INFO` up are the scenario's events, travels in the context of every operation. `Emit` logs progress and problems on it.

## Invariants and errors

- Long operations never interleave: node operations, VM snapshots, pause, resume, link conditioning and teardown hold `ops` for their whole duration.
- Media are attached and torn down in the order wifi, links, hardware, CAN. A teardown tries every medium and joins all their errors, each named by its medium.
- A startup that fails or is stopped is always torn down, and a failure's text is the cause, followed by what the teardown left behind.
- A failure is marked by `DockerError` before its message is built, so when the Docker daemon could not be reached the error event and `Failure` start with "the docker daemon cannot be reached" and `Failure` is `ErrDockerUnreachable`. A rebuilt node's error event is marked the same way.
- An exit the session caused (stop, restart, rebuild, teardown) is never reported as a node exit. A pause causes none.
- `Status` returns an error when Docker cannot tell the containers' states: a node is `gone` only when Docker says it has no container. It gives a node's uptime only while its container runs.
- Operations return `ErrNotRunning`, `ErrNotPaused`, `ErrNoSpace`, `ErrNodeNotFound`, `ErrNodeNotRunning` (a node that is stopped, paused or without a container), `ErrHardwareNode`, `ErrNotAVMNode`, `ErrNoDisplay`, `ErrVMNotReady`, `ErrInvalidSnapshotName`, `ErrSnapshotNotFound`, `ErrSignalNotFound`, `ErrLinkNotFound`, `ErrLinkNotWired` (a link whose cable is out because one of its nodes is down) or `ErrInvalidConditioning`, wrapped with the scenario and the node, for the API to map.
- A problem in the observer (a capture, a log, a copied file) is a warning and a note in the run, never a scenario failure.

## Tests

- T1 and T2 next to the sources, against fakes of the deployer, the linker, the CAN medium and a QMP guest (`test_fakes_test.go`): the startup and the teardown (`session_*_test.go`), node operations (`node_ops_test.go`, and `node_lifecycle_test.go` for interfaces and buses with a neighbour down, a client that leaves, and an OpenPLC rebuild), access and snapshots (`access_test.go`), diagnostics (`diagnostics_test.go`), observation into a real observer run (`observe_test.go`) and a disk that fills up (`space_test.go`).
- T3 lives in the `*_integration_test.go` files (`//go:build integration`): they deploy real scenarios on Docker and need a privileged host.
