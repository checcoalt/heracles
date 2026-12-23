# orchestration

## Purpose

`backend/orchestration` is the root package of the orchestration layer (L3). Its `Orchestrator` implements `Control`, the surface the `api` layer serves: build, deploy and tear down scenarios, address the running ones, read their observer runs and deploy logs, manage the host's Docker resources, and read or save `config.toml`. The composition root (`cmd/heracles`) builds it once with the host ports collected in `Adapters` and the process's source coordinator. It runs each scenario as one [`session`](orchestration/session.md), tracks the running ones in its [`registry`](orchestration/registry.md), opens their [observer](orchestration/observer.md) runs, and reaches the host only through the ports that `domain` defines ([`deployment`](domain/deployment.md), [`ethernet`](domain/medium/ethernet.md), [`wifi`](domain/medium/wifi.md), [`hardware`](domain/medium/hardware.md), [`canbus`](domain/medium/canbus.md), [`capture`](domain/capture.md)). It also re-exports the sentinel errors and types of its subpackages, so `api` needs only this package.

## Data model

```mermaid
classDiagram
    class Control {
        <<interface>>
        +Build(ctx, id, rev) Progress
        +Deploy(ctx, id, rev, record) Progress
        +CheckScenario(ctx, id) ScenarioProblem[]
        +ListSnapshots(ctx, id, node) SnapshotInfo[]
        +Destroy(ctx, id) Progress
        +Status(ctx, id) Status
        +Events(ctx, id) Event stream
        +ListObservedRuns(ctx, id) ObservedRun[]
        +DownloadDeployLog(ctx, id) reader
        +PutConfig(ctx, updates, lists, removals) AppConfig
    }
    class Orchestrator {
        -cfg AppConfig
        -savedCfg AppConfig
        -registry Registry
        -runs Runs
        -sources Coordinator
        -wifiLock HostLock
        -hwClaims Claims
        -devClaims DeviceClaims
        -actors modelproxy Registry
        -exchanges Hub
        -provenance SourceProvenance
        +Shutdown(ctx) error
        +IsRunning(id) bool
        +UseSourceProvenance(p)
    }
    class Adapters {
        +Deployer
        +Linker
        +Port
        +Host
        +Radio
        +RadioLinks
        +CANMedium
        +Egress
        +Resolver
        +Capturer
    }
    class RunningScenario {
        +Session
        +Cancel
        +Done
    }
    class SourceProvenance {
        <<interface>>
        +SnapshotProvenance(ctx, id, snap) Provenance
    }
    Orchestrator ..|> Control
    Orchestrator --> Adapters : built from
    Orchestrator o-- "0..*" RunningScenario : registry
    Orchestrator --> SourceProvenance : optional
```

| Type | Role |
| :--- | :--- |
| `Control` | The interface `api` drives: lifecycle, node operations, observation, Docker resources, configuration. |
| `Orchestrator` | Implements `Control`. Owns the registry, the open observer runs, the host-wide claims (wireless stack, hardware ports, hardware-in-the-loop devices) and, when the model proxy is enabled, the actor identity registry and the live model-exchange hub. |
| `Adapters` | The host ports the composition root injects; a nil port disables what needs it. |
| `SourceProvenance` | Identifies the sources a deploy snapshotted (tree, commit, clean). The version-control service installs it with `UseSourceProvenance`; without it, runs record no provenance. |
| `ConfigView`, `ResolvedConfig` | The saved configuration (what `PutConfig` wrote) next to the running one (fixed at boot), each with its framework images' build arguments resolved against their Dockerfiles (`FrameworkBuildArgs`). `PutConfig` refuses a new override naming no `ARG` of a readable Dockerfile. |
| `ObservedRun`, `ObservedRunRef` | An observer run as listed, with whether a running scenario still writes it; and the scenario and run id that name one. |
| `DockerInventory`, `PruneResult`, `Check` | Presentation types for the host's Docker resources, a prune's outcome, and one readiness check of `Health`. |

`Summary`, `Status`, `Event` and the other aliases name the subpackages' types, so `api` never imports `session`, `events` or `observer` directly.

## Data flows

### Deploy

```mermaid
sequenceDiagram
    participant A as api
    participant O as Orchestrator
    participant C as sources.Coordinator
    participant S as Session
    participant G as Run goroutine
    A->>O: Deploy(id, revision, record)
    O->>C: SnapshotAt(id, revision)
    C->>O: startSession(snapshot), under the source lock
    O->>O: load and check deploy-ready, claim the published host ports, issue the OPC UA PKI
    O->>O: claim media: wireless stack, hardware plan
    O->>O: open the observer run, if record or an actor node
    O->>S: session.New, with a logger writing var/deploy.log
    O->>O: registry.Add, subscribe the deploy stream
    O->>G: start runUntilTeardown
    O-->>A: event stream, closed when the startup ends
    G->>S: Run(runCtx)
```

The sources are snapshotted and the session registered under the scenario's source lock, so a concurrent delete either finishes first or finds the scenario running. The session reads only the snapshot, and the snapshot belongs to it once registered. A refusal before registration (not deploy-ready, a host port taken, wireless stack busy, unknown hardware port, run that cannot be opened) frees whatever was claimed and returns the error. The stream subscribes before the first event, so the client sees every line from "observing run" (or "not recording this run") until the session reaches `running` or `failed`.

### Teardown

```mermaid
flowchart TD
    R["Session.Run returns"] --> C{"run open?"}
    C -- yes --> CL["close the run with its reason, drop it from the open runs"]
    C -- no --> W
    CL --> W["release the wireless stack and the host ports"]
    W --> SN["remove the source snapshot"]
    SN --> RG["registry.Remove"]
    RG --> D["close Done"]
```

`Session.Run` returns after a `Destroy`, a `Shutdown`, a failed startup or a fatal medium. The run's close reason comes from the cause the run context was cancelled with: destroy, shutdown, or failed when nothing cancelled it. A failed startup that nothing cancelled is recorded first (see [the failed deploy record](#failed-deploy-record)). Every claim is released before `registry.Remove`, so a redeploy admitted by the registry never meets a claim of the previous run. Failures to close the run or remove the snapshot are logged at `WARN`.

### Build

`Build` reads the descriptor at the revision the caller saw, then builds the images in the background. Progress and outcome go through the scenario logger, which writes `var/deploy.log` and publishes every record on the returned stream. The stream closes when the build ends. The build runs under the request's context, so a client that goes away stops it. A build that fails leaves its error in the log and on the stream; it never marks the scenario as failed, and starting one drops the record of a failed deploy.

`Build`, `Deploy` and `Destroy` return a `Progress`: the `Events` channel and, once it has closed, `Err()`. `Err` is `ErrDockerUnreachable` over the failure when the operation ended because the Docker daemon could not be reached, and nil otherwise: an operation that succeeded, and one that failed for any other reason, whose error event alone says so. For a deploy it reports the startup only (the session's `FailureErr` when it is a `session.StartupError`), so a scenario that came up and failed later leaves it nil; for a destroy it is the session's failure after the teardown; for a build it is the error `BuildImages` returned. `NewProgress` builds one from a channel and an outcome function, for the api layer's fakes.

### Check before deploy

`CheckScenario` loads the scenario's current sources under a coordinated read, with the secrets this host holds filled in as a deploy would, and returns every problem that keeps it from deploying: first the nodes' code's, from `nodesignals.Resolve` over the scenario's `src/` (which also fills in the signals the next rules check, compiling an OpenPLC Editor project as a deploy does), then `scenario.DeployProblems` (the same rules `Deploy` applies through `ValidateDeployReady`, after resolving the signals from the deploy's snapshot), then the vm nodes' image files (below), then the published host ports already taken (below), then one `image_missing` problem per framework image the nodes need that this host lacks. The images needed come from `deployment.FrameworkImagesFor` (the runtimes' own images and the bases node images build on); only the ones Heracles builds from a context (`[deployment]` runner, qemu, frr and openplc images with a context directory) are checked, through the Deployer's `ImageExists`, since a deploy pulls a registry image itself. The check changes nothing and logs one `DEBUG` line with the problem count. An unknown scenario fails with `ErrScenarioNotFound`; a program that cannot be read or compiled, or an image that cannot be inspected, fails the check. `Deploy` itself does not refuse a missing framework image: it still builds the framework images it needs.

The vm image rule (`vmimagecheck.go`) asks, for each vm node in order, what the file it names is: its `disk`, which must be a disk QEMU boots, or a kernel when the node's `boot` is `kernel`, then its `usb_image`, which must be a file that can be a USB stick, then its `initrd`, which may be any file: it is checked for existing and being readable, never for its format. The answer comes from the management library (`NodeVMImages`, installed with `UseVMImages` by the composition root, as the source provenance is), which reads only the file's header, through the reader and the cache of the VM image listing. A file that does not exist is `vm_image_missing`, one that cannot be read `vm_image_unreadable` with the reason as its remedy, and one whose format lacks the role `vm_disk_unusable`, `vm_kernel_unusable` or `vm_usb_image_unusable`, with `vmimage.Info.Remedy` as its remedy. Each targets the node, with `vm.disk`, `vm.usb_image` or `vm.initrd` as the field, in the `general` section. Without this rule a missing file made Docker create an empty directory at the bind's source, and a qcow2 or a vmdk named as `usb_image` reached the guest as a raw stick of the file's own bytes. `Deploy` applies the same rule on its snapshot and refuses with `ErrNotDeployable`, joining these problems to the code's and the descriptor's. Any other failure of the reader fails the check or the deploy.

The host port rule (`hostports.go`) turns the nodes' published ports into host bindings with `deployment.HostBindings`, all on `[deployment] published_port_address`, and reports each one that is taken as `host_port_taken` (target the node, field the binding such as `127.0.0.1:8086/tcp`, section `container`). A binding another running scenario of this instance holds is named with that scenario and node; one no scenario holds is probed on the host through `Adapters.PortProbe` (`adapters/host.PortProber` in the composition root), and a port in use there is held by "another program on the host". The record of who holds what is `deployment.PortClaims`: a deploy claims its bindings right after the deploy-ready check, in one step that refuses with `ErrNotDeployable` when another scenario got there first (two deploys racing past the check), and the teardown releases them before `registry.Remove`. A binding the scenario itself holds is neither reported nor probed, so checking a running scenario does not find its own ports, and a redeploy after `Destroy` meets no claim of the previous run. A probe that fails (an address the host does not have, a privileged port without the capability) is logged at `WARN` and the port reads as free: Docker still reports it when it cannot bind; a probe cut short by the context fails the check. Two nodes of one scenario on the same host port are `host_port_duplicate`, a rule of `scenario.DeployProblems`. `Deploy` applies the rule on its snapshot and joins these problems to the others.

`ScenarioProblem`, `ProblemTarget`, `ProblemTargetKind` and the `ProblemTarget*` kinds alias the domain's types, so the api layer never imports the domain.

### Event streams

`Deploy` and `Destroy` return streams that forward the session's events until a done signal (the end of the startup, or the end of the teardown), then drain what is buffered and close. `Destroy` subscribes before it cancels, so the teardown's last events reach the client. `Events` follows a running scenario until its bus closes. Every stream stops when the caller's context ends, so an abandoned stream never holds a goroutine.

### Scenario logger and deploy log

Each build and each deploy starts `var/deploy.log` afresh, opened without following a symlink and in append mode, so a build that truncates the file while a deploy still writes it leaves no hole. The scenario logger writes each record to the console and to that file, and publishes it as a structured event: `INFO` and below as info, `WARN` as warning, `ERROR` as error, with the level name, the bare message, the attributes, and the component `orchestration`, bound over the event logger so the console and `deploy.log` lines carry it once. Domain and adapter lines logged through the context carry the same component. The deploy's progress lines (network, images, nodes, links, radios, host resources, CAN buses) come from the domain's `report` callbacks, which the session emits at info. When the file cannot be created, the logger still publishes, and a `WARN` says why. [events](orchestration/events.md#on-the-wire) describes how the event travels on the wire and how the GUI renders it. `DownloadDeployLog` serves the file as it is, refusing a symlink or anything but a regular file.

### Failed deploy record

A deploy that fails tears its session down and leaves the registry, so nothing in memory says it failed. The orchestrator therefore writes `var/deploy-failure.json` next to the deploy log, before the scenario leaves the registry:

```json
{"version":1,"outcome":"failed","reason":"deploy node \"plc1\": image not found","time":"2026-12-15T09:30:00Z"}
```

| Field | Meaning |
| :--- | :--- |
| `version` | The format version, `1`. A record of another version is not read. |
| `outcome` | `failed`, the only outcome recorded. |
| `reason` | The message of the session's failed event, cut to its first line (the failure itself; what the rollback left behind follows on other lines) and to 240 bytes. |
| `time` | When the deploy failed, in UTC. |

- **Written** by `runUntilTeardown` when `Session.Run` returns a `session.StartupError` and the run context was not cancelled: a startup cut short by `Destroy` or `Shutdown` is not a failed deploy, and neither is a scenario that came up and failed later. The file is written to a temporary name and renamed, with the deploy log's mode. A record that cannot be written is logged at `WARN`; the deploy's own error has already reached the stream and the log.
- **Read** by `List` and `Status` for a scenario with no session. A record that cannot be read (corrupt, another version, not a plain file) counts as absent and logs one `WARN` line; it never fails the listing.
- **Removed** when a deploy of the scenario registers its session and when a build of it starts, which are the moments `var/deploy.log` starts afresh. A deploy refused before its session exists leaves it. `Destroy` on a scenario that is not running changes nothing, so the failure stays until a new attempt; deleting the scenario removes it with the directory.

The record is on disk, so the listing still reports the failure after a backend restart. `Status` answers a scenario with no session with an empty phase and that failure.

The reason is the text already published as the session's error event and written to `deploy.log`; it is not redacted further.

### Shutdown

`Shutdown` is final: it first marks the orchestrator closed, so a deploy that has not registered yet fails with `ErrShuttingDown` instead of starting behind the teardown. It takes every running scenario from the registry in one call, under the same lock that orders registrations, cancels them all at once, then waits for each `Done`. When its context ends first, it returns how many teardowns are still running.

### Scenario listing and host inventory

`List` reads each scenario under its source lock (`sources.ReadState`). One that does not load (a deleted node type, a malformed file, a folder whose name is no id) is listed with the reason in `LoadError` and, when its sources can be read, the revision a deletion needs. To the others it adds to the descriptor's `Summary` what only the orchestrator knows: the revision, the GitHub remote, the phase of the scenario's session (the one `Status` reports), its `Failure` and `UpdatedAt`, the newest modification time among the files of `src/`, taken from the state the revision was computed from. A live session always reports its own phase, and in the `failed` phase `Failure` is the first line of the message it failed with (`Session.Failure`). When the registry holds no session the phase is `stopped`, or `failed` with the recorded reason while [the failed deploy record](#failed-deploy-record) exists. `ListDockerResources` mirrors the adapter's inventory field by field, including the home, scenario and node each resource's labels name and whether a volume or a network is in use, and adds `ThisHome`: whether a container's, volume's or network's home is this orchestrator's (`deployment.HomeID` of the scenarios directory frozen at boot, also the `ManagerConfig.Home` of every deploy). `PruneDocker` prunes the whole host, other instances' unused resources included: Docker never prunes a running container, nor a network or volume a container uses, so another instance's running scenario survives it.

### Observer runs and configuration

`ListObservedRuns` lists the runs of one scenario, or of every scenario, newest first, and marks the one a running scenario still writes. `DownloadObservedFile` opens one file of a run and `DownloadObservedRun` the whole run as a gzip-compressed tar (`observer.ArchiveRun`), a snapshot when the run is in progress; both readers close when the request's context ends. `DeleteObservedRuns` refuses the whole request when a named run is in progress; without names, it deletes the runs older than a given time that are not in progress. `PutConfig` applies the edits to a copy of the saved configuration, validates it, and saves it to `config.toml`. The running process keeps its boot configuration until restart.

## Boundaries

```mermaid
flowchart LR
    subgraph L4["api"]
        H["ControlHandler"]
    end
    subgraph L3["orchestration"]
        O["Orchestrator"]
        S["session"]
        R["registry"]
        OB["observer"]
        SC["sources"]
        MP["observer/modelproxy"]
    end
    subgraph L2["domain"]
        D["deployment"]
        M["medium managers"]
        ST["scenario/storage"]
    end
    H --> O
    O --> S
    O --> R
    O --> OB
    O --> SC
    O --> MP
    O --> D
    O --> M
    SC --> ST
```

- **Config keys:** it reads, at construction and per deploy, [`[orchestration]`](../../config-reference.md#orchestration) (`event_buffer_size`, `evidence_timeout`, `source_lock_warn_after`), [`[logging]`](../../config-reference.md#logging), [`[deployment]`](../../config-reference.md#deployment), [`[hardware]`](../../config-reference.md#hardware), [`[wireless]`](../../config-reference.md#wireless) (`radio_rename_timeout`, `radio_rename_poll_interval`), [`[signal]`](../../config-reference.md#signal), [`[can]`](../../config-reference.md#can), [`[observer]`](../../config-reference.md#observer), [`[observer.model_proxy]`](../../config-reference.md#observermodel_proxy) (`enabled`, `listen`, `watch_buffer_events`), and from [`[paths]`](../../config-reference.md#paths) the scenario, node-type and VM directories. `api.address` reaches the hardware manager. The configuration is fixed at boot; `PutConfig` changes only the saved copy.
- **Host resources:** `var/deploy.log` and `var/deploy-failure.json` under each scenario directory, the observer runs under `observed/`, `config.toml` on `PutConfig`, and, through the injected ports, Docker, the host's network namespaces, radios, CAN interfaces and hardware ports. `CheckScenario` and `Deploy` probe each published host port through the injected `PortProbe`, which binds it and closes it at once.

## Invariants and errors

- At most one session per scenario id. The registry check and the registration happen under the scenario's source lock.
- Every claim a deploy takes (wireless stack, published host ports, snapshot, observer run) is released before the scenario leaves the registry. A deploy refused before registration releases what it claimed.
- An operation that addresses a running scenario fails with `ErrNotRunning` when it is not running; a second deploy fails with `ErrAlreadyRunning`; a scenario that is not ready fails with `ErrNotDeployable`; a deploy once `Shutdown` has started fails with `ErrShuttingDown`.
- Operations that start with I/O return the context's error once it has ended; an invalid scenario id is refused before any file is touched.
- Every operation that goes through the Docker daemon and fails because the daemon could not be reached at all returns `ErrDockerUnreachable` (an alias of `session.ErrDockerUnreachable`) over the adapter's error, as `deployment.DaemonUnreachable` tells it; a failure of a daemon that answered, and a context's error, pass unchanged. One helper, `session.DockerError`, marks the error where it enters a public method: the Docker Manager operations (`ListDockerResources`, `PruneDocker`, the four `RemoveDocker*`), `CheckScenario` (the image lookup), `CompileOpenPLCProject` (and through it a deploy refused before its session starts, a check, and the management library's compiles), and the operations on a running scenario (`Pause`, `Resume`, `RestartNode`, `StopNode`, `RemoveNode`, `ConditionLink`, `Snapshot`, `RestoreSnapshot`, `ListSnapshots`, `Shell`, `Display`, `Logs`, `Metrics`, `LinkDiagnostics`). `Build`, `Deploy` and `Destroy` report it as their `Progress`'s `Err`. The marked error's text starts with "the docker daemon cannot be reached", so a failed session's error event, and the reason `var/deploy-failure.json` keeps (its first line, cut to 240 bytes), name Docker before the step that met it. `Status` and `Health` report a container's or the daemon's state as data and return no such error; the startup preflight and sweep belong to `cmd/heracles`, which fails the start naming Docker.
- `CheckScenario` fails with `ErrScenarioNotFound` for an id with no scenario. `ListSnapshots` fails like `Snapshot`: `ErrNotRunning`, `ErrNodeNotFound`, `ErrNotAVMNode`, and `ErrVMNotReady` (an alias of `session.ErrVMNotReady`) when the vm's QMP monitor did not come up within 30 s, which right after a deploy means the vm is still booting, and `ErrVMMonitorBusy` (an alias of `session.ErrVMMonitorBusy`) when another client holds the monitor.
- `PutConfig` returns `ErrConfigSaveFailed` for a write fault, and a plain error for an invalid edit, so the two can be told apart.
- `WatchModelExchanges` fails with `ErrModelProxyDisabled`, `ErrNotRunning` or `ErrNotAnActor`, and ends with `ErrModelWatchOverflow` when the watcher falls behind.

## Tests

T1 and T2 in `backend/orchestration/*_test.go`: the orchestrator runs real sessions, media managers, observer runs and source coordination over recording fakes of the host ports (Docker, netlink, dot11, socketcan). They cover deploy, refusals (a host port another scenario or the host holds, through a fake `PortProbe`), the host port claim until teardown and a redeploy after it, teardown, shutdown, streams, the deploy log, observer runs, actor identities, Docker resources and configuration. The wire boundary (T3) is in `backend/api`, and the full stack (T4) in `e2e/`.
