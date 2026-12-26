# orchestration

## Purpose

`backend/orchestration` is the root package of the orchestration layer (L3). Its `Orchestrator` implements `Control`, the surface the `api` layer serves: build, deploy and tear down scenarios, address the running ones, read their observer runs and deploy logs, manage the host's Docker resources, and read or save `config.toml`. The composition root (`cmd/heracles`) builds it once with the host ports collected in `Adapters` and the process's source coordinator. It runs each scenario as one [`session`](orchestration/session.md), tracks the running ones in its [`registry`](orchestration/registry.md), opens their [observer](orchestration/observer.md) runs, and reaches the host only through the ports that `domain` defines ([`deployment`](domain/deployment.md), [`ethernet`](domain/medium/ethernet.md), [`wifi`](domain/medium/wifi.md), [`hardware`](domain/medium/hardware.md), [`canbus`](domain/medium/canbus.md), [`capture`](domain/capture.md)). It also re-exports the sentinel errors and types of its subpackages, so `api` needs only this package.

## Data model

```mermaid
classDiagram
    class Control {
        <<interface>>
        +Build(ctx, id) Progress
        +Deploy(ctx, id, rev, record) Progress
        +CheckScenario(ctx, id) ScenarioProblem[]
        +ListSnapshots(ctx, id, node) SnapshotInfo[]
        +Destroy(ctx, id) Progress
        +Status(ctx, id) Status
        +Events(ctx, id) Event stream
        +ListObservedRuns(ctx, id) ObservedRun[]
        +GetObservedRun(ctx, id, run) ObservedRun, FileInfo[]
        +DownloadDeployLog(ctx, id) Event[]
        +PutConfig(ctx, updates, lists, removals) ConfigView, error
    }
    class Orchestrator {
        -cfg AppConfig
        -savedCfg AppConfig
        -registry Registry
        -sources Coordinator
        -claims medium Claims
        -actors modelproxy Registry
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
        +PortProbe
        +Disk
    }
    class RunningScenario {
        +Session
        +Events
        +Cancel
        +Done
    }
    class SourceProvenance {
        <<interface>>
        +SnapshotProvenance(ctx, id, revision, snap) Provenance
    }
    Orchestrator ..|> Control
    Orchestrator --> Adapters : built from
    Orchestrator o-- "0..*" RunningScenario : registry
    Orchestrator --> SourceProvenance
```

| Type | Role |
| :--- | :--- |
| `Control` | The interface `api` drives: lifecycle, node operations, observation, Docker resources, configuration. |
| `Orchestrator` | Implements `Control`. Owns the registry, the claims on what a scenario takes whole on the host (published ports, simulated radios, real ports and radios, hardware-in-the-loop devices) and, when the model proxy is enabled, the actor identity registry. |
| `Adapters` | The host ports the composition root injects; a nil port disables what needs it. |
| `SourceProvenance` | Identifies the sources a deploy snapshotted (tree, commit, clean). The version-control service installs it with `UseSourceProvenance` before the first deploy. |
| `ConfigView`, `FrameworkBuildArgs` | The saved configuration (as read at boot, or as `PutConfig` last wrote it) next to the running one (fixed at boot, with the commit author as saved, which `CommitAuthor` gives to `orchestration/vcs`), and the build arguments each framework image's Dockerfile declares. `PutConfig` answers the same view, and refuses an edit of `[paths]` that would stop the next start. An override naming no `ARG` is refused by the build. |
| `ObservedRun`, `ObservedRunRef` | An observer run as listed, with whether a running scenario still writes it; and the scenario and run id that name one. |
| `DockerInventory`, `PruneResult`, `DockerResourceKind` | The host's Docker resources, a prune's outcome and the kinds of resource, as the deployment domain names them. `ListDockerResources` clears the scenario and the node of a resource of another home, whose ids may repeat this one's. `PruneDocker` refuses the images with `ErrDeployInProgress` while this instance builds a scenario or a deploy's startup runs, since an image just built or pulled has no container yet; a build or a startup that begins during a prune of the images waits for its end, or for its own stop. |

A type or an error of `management`, `sources`, `session`, `events` or `observer` keeps its own name: `api` imports the package that owns it. `NodeSignal` and the other aliases name the domain's types, so `api` never imports the domain.

## Data flows

### Deploy

```mermaid
sequenceDiagram
    participant A as api
    participant O as Orchestrator
    participant C as sources.Coordinator
    participant G as Run goroutine
    participant S as Session
    A->>O: Deploy(id, revision, record)
    O->>C: SnapshotAt(id, revision)
    C->>O: register(snapshot), under the source lock
    O->>O: start var/deploy.log, registry.Add
    O->>G: start runUntilTeardown
    O-->>A: the events from the first, until the startup ends
    G->>S: Run(runCtx)
    S->>O: prepare, the first step
    O->>O: remove what an earlier run left, drop the failure record
    O->>O: compile and read the nodes' code, check, claim
    O->>O: issue the OPC UA PKI, open the observer run
    O-->>S: what the session runs with
    S->>S: deploy, wire, wait until ready
```

The scenario's source lock is held only while the sources are snapshotted and the session registered, so a save never waits for a compile, and a concurrent delete either finishes first or finds the scenario running. Everything else is the session's startup, in the background: its events stream, and `Destroy` stops it, from the first moment. The session reads only the snapshot, and the snapshot belongs to it once registered.

`prepare` first removes the containers an earlier run left, which would hold the names and the ports this one needs, and only then gives back what that run held and drops the record of its failure: a deploy that cannot, or is stopped meanwhile, leaves both. It then refuses the scenario for any error of [the check before a deploy](#check-before-deploy), and opens the observer run last, so a refused deploy leaves none. The run's provenance is computed outside the source lock; when the sources change in that moment, the run records the tree it ran and a note in place of the commit.

A deploy that is refused, fails or is stopped goes through the same teardown as a scenario that ran, then leaves the registry, and its stream ends.

### Teardown

```mermaid
flowchart TD
    R["Session.Run returns"] --> F{"failed?"}
    F -- yes --> REC["record the failure"]
    F -- no --> CL
    REC --> CL["close the observer run, if any, with its reason"]
    CL --> W["release the claims, unless something was left on the host"]
    W --> SN["remove the source snapshot"]
    SN --> RG["registry.Remove"]
    RG --> D["close Done"]
    D --> EV["close the events and the deploy log"]
```

`Session.Run` returns after a `Destroy`, a `Shutdown`, a failed startup or the loss of the signal bus, with why it ended, decided once when the end began. The run's close reason follows from it: `destroy`, `shutdown`, or `failed` for a scenario that broke by itself. A teardown that leaves something on the host, such as a container Docker did not remove, makes the scenario `failed` with that reason ([the failure record](#failure-record)) and ends the `Destroy` with it; the scenario keeps its claims, since a container left still holds its ports, until its next deploy, or its removal, clears it. A container Docker had to kill, but removed, is a `WARN`. The events close last, so a client that has read them to the end finds the id free for a new deploy. Failures to close the run or remove the snapshot are logged at `WARN`.

### Build

`Build` reads the descriptor as it is saved, then builds or pulls the images in the background and streams the events until it ends. It runs under the request's context, so a client that goes away cancels it. It writes no file and changes nothing the scenario keeps: neither the deploy log nor the failure of its last run.

`Build`, `Deploy` and `Destroy` return a `Progress`: the `Events` channel and, once it has closed, `Err()`, the failure the operation ended with, whatever it is, or nil. For a deploy that is why the startup failed, a refusal included; nil for one that a `Destroy` cut short, and for a scenario that came up and failed later. For a destroy it is what the teardown left on the host, never the failure the scenario was being torn down for. `NewProgress` builds one from a channel and an outcome function.

### Check before deploy

`CheckScenario` returns every problem of a scenario: the errors, which `Deploy` refuses it for, joined under `ErrNotDeployable`, then the warnings, which a deploy goes on with, each a `WARN` in its events and deploy log. A problem's [severity](domain/scenario.md#deploy-readiness) comes from its rule. Both call `deployProblems`, one on the current sources, the other on the deploy's snapshot. What the rules need of the files is read first (`readNodeFiles`): the nodes' code (`nodesignals.ReadCode`), the headers of the vm nodes' image files, and whether the other files they name are there. The check reads them under the scenario's lock, with the secrets this host holds filled in as a deploy would, and applies the rules after the lock is released, since an OpenPLC Editor project is compiled then, unless the compiler remembers its result: a save never waits for a compile. The errors, then the warnings, are in this order:

1. the nodes' code's problems, from `nodesignals.Resolve`, which also fills in the signals the next rules check;
2. the descriptor's, from `scenario.DeployProblems`;
3. the nodes' files': the vm nodes' images (below), and the scenario files of their binds, the GOOSE models and the trusted OPC UA certificates that are missing (`deployment.FileProblems`);
4. what a node cannot have on this host, from `deployment.HostProblems`: a bind of a host folder outside the allowlist, an actor while the model proxy is off, a hardware-in-the-loop device missing, a vm whose guest cannot get its network;
5. the hardware's: a port or a real radio the host's inventory lacks or two nodes claim (`hardware.BuildPlan`), and a port, a real radio, a device or the simulated radios another scenario holds;
6. the published host ports already taken (below).

An image that is not on the host is no problem, since a deploy builds or pulls the images it needs. The check changes no source and logs one `DEBUG` line with the problem count. An unknown scenario fails with `ErrScenarioNotFound`; a failure of the host, such as a Docker daemon the compile cannot reach, fails the check.

A deploy claims what it takes in the same step that finds who holds it (`medium.Claims.Take`), all of it or nothing, so of two deploys that need one resource exactly one is refused, with the problem the check would show. The check asks the same record without claiming (`Conflicts`). `hostplan.go` derives the claims from the scenario: its real ports and radios, its devices by their path on the host, so two inventory names of one device are one resource, the simulated radios, and its published ports.

The vm image rule (`vmimagecheck.go`) asks [`vmimage.Read`](domain/vmimage.md), for each vm node in order, what the file it names is: its `disk`, which must be a disk QEMU boots, or a kernel when the node's `boot` is `kernel`, then its `usb_image`, which must be a file that can be a USB stick, then its `initrd`, which may be any file: it is checked for existing and being readable, never for its format. A name under `files/` (`deployment.VMFilesPrefix`) is looked up in the scenario's `src/`, or the deploy's snapshot of it, any other name in `[paths] vm_dir`. A file that does not exist is `vm_image_missing`, one that cannot be read `vm_image_unreadable` with the reason as its remedy, and one whose format lacks the role `vm_disk_unusable`, `vm_kernel_unusable` or `vm_usb_image_unusable`, with `vmimage.Info.Remedy` as its remedy. Each targets the node, with `vm.disk`, `vm.usb_image` or `vm.initrd` as the field, in the `general` section. A folder that cannot be opened fails the check or the deploy.

The host port rule turns the nodes' published ports into host bindings with `deployment.HostBindings`, all on `[deployment] published_port_address`, and reports each one that is taken as `host_port_taken` (target the node, field the binding such as `127.0.0.1:8086/tcp`, section `container`). A binding another scenario of this instance holds is named with that scenario; one no scenario holds is probed on the host through `Adapters.PortProbe` (`adapters/host.PortProber` in the composition root), and a port in use there is held by "another program on the host". A binding the scenario itself holds is neither reported nor probed, so checking a running scenario does not find its own ports. A probe that fails (an address the host does not have, a privileged port without the capability) is logged at `WARN` and the port reads as free: Docker still reports it when it cannot bind; a probe cut short by the context fails the check. Two nodes of one scenario on the same host port are `host_port_duplicate`, a rule of `scenario.DeployProblems`.

`ScenarioProblem`, `ProblemTarget`, `ProblemTargetKind` with its `ProblemTarget*` kinds and `ProblemSeverity` with its values alias the domain's types, so the api layer never imports the domain.

### Event streams

Every stream follows the bus of the deploy or the build ([events](orchestration/events.md#publish-and-follow)), which keeps all its events, so none is lost to a slow client. `Deploy` starts at the first event and ends when the startup does; `Destroy` starts at the teardown's and ends with it; `Events` starts at the deploy's first and ends when the scenario has stopped. Every stream stops when the caller's context ends; a deploy and a teardown go on without it.

### Scenario logger and deploy log

What the session, the domain and the adapters log through the context's logger at `INFO` or above is an event, whatever `[logging] level` says of the console. The logger binds the component `orchestration`. The deploy's progress lines (network, images, nodes, links, radios, host resources, CAN buses) come from the domain's `report` callbacks.

The bus of a deploy also writes each event to `var/deploy.log`, one line of JSON each, until the scenario has stopped, so `DownloadDeployLog` gives the same events the streams did, the teardown's included, after the scenario and the backend have stopped. Each deploy makes a new file, so a reader of the last one reads it whole. When the file cannot be created or written, the events go on in memory and a `WARN` says why.

### Failure record

A scenario that failed leaves the registry like any other, so nothing in memory says it failed. The orchestrator therefore writes `var/failure.json` next to the deploy log, before the scenario leaves the registry:

```json
{"reason":"deploy nodes: deploy node \"plc1\": image not found"}
```

`reason` is the session's failure, cut to its first line (what the teardown left behind follows on other lines) and to 240 bytes.

- **Written** when the session ends `failed`: its deploy failed or was refused, it broke while it ran, or its teardown left something on the host. A scenario stopped by `Destroy` or `Shutdown`, during its startup or after, is not a failure when the teardown was clean. The file is written to a temporary name and renamed. A record that cannot be written is logged at `WARN`; the failure has already reached the stream and the log.
- **Read** by `List` and `Status` for a scenario with no session. A record that cannot be read counts as absent and logs one `WARN` line; it never fails the listing.
- **Removed** when a deploy of the scenario has cleared what the last run left. Deleting the scenario, or replacing it by an import, first clears the same (`ClearLeftovers`, which asks Docker only about a scenario recorded as failed), and is refused when that fails. A daemon that is unreachable, or that takes longer than `cleanup_timeout`, does not hold the removal back: the containers that are still there go when Heracles next starts.

The record is on disk, so the failure is still there after a backend restart.

### Shutdown

`Shutdown` is final: it first marks the orchestrator closed, so a deploy that has not registered yet fails with `ErrShuttingDown` instead of starting behind the teardown. It takes every running scenario from the registry in one call, under the same lock that orders registrations, cancels them all at once, then waits for each `Done`. When its context ends first, it returns how many teardowns are still running.

### Scenario listing and host inventory

`List` reads each scenario under its source lock (`sources.ReadState`). One deleted since the listing began has no row, and one whose sources change during the read is read once more. One that does not load (an invalid node, a malformed file, a missing type file), or that changes again, is listed with the reason in `LoadError` and, when its sources can be read, the revision a deletion needs. Sources that hold a link or a special file ([storage](domain/scenario/storage.md#what-a-source-holds)) and a scenario whose interrupted writes cannot be recovered are such cases. A directory whose name is no id is not a scenario ([storage](domain/scenario/storage.md#new-scenarios)). To the others it adds to the descriptor's `Summary` what only the orchestrator knows: the revision, the GitHub remote, the phase of the scenario's session (the one `Status` reports), its `Failure`, and `UpdatedAt`, the newest modification time among the files of `src/`, taken from the state the revision was computed from. A live session always reports its own phase, and in the `failed` phase `Failure` is the first line of the message it failed with (`Session.Failure`). When the registry holds no session the phase is `stopped`, or `failed` with the recorded reason while [the failure record](#failure-record) exists. `Status` answers any scenario with the same phase and failure and, while it is deployed, its run and its nodes as their containers are; it fails with `ErrScenarioNotFound` for an id with no scenario, and when Docker cannot tell the containers' states. `ListDockerResources` passes on the adapter's inventory, including the home, scenario and node each resource's labels name and whether a volume or a network is in use. `PruneDocker` prunes the whole host, other instances' unused resources included: Docker never prunes a running container, nor a network or volume a container uses, so another instance's running scenario survives it.

### Observer runs and configuration

`ListObservedRuns` lists the runs of one scenario, or of every scenario, newest first, and `GetObservedRun` returns one with its files. Both say whether a running scenario still writes the run. They ask the registry before they read the run and again after, so a run that ends or is opened meanwhile is reported in progress, never as cut short by a crash. The listing of every scenario leaves out, with a WARN line, one whose directory it may not read. `DownloadObservedFile` opens one file of a run, from any byte on, and `DownloadObservedRun` the whole run as a gzip-compressed tar (`observer.ArchiveRun`), a snapshot when the run is in progress; the caller closes both readers. `DeleteObservedRuns` refuses the whole request when a named run is in progress, and counts one already gone as deleted.

`PutConfig` applies the edits to a copy of the saved configuration, validates it, and saves it to `config.toml`. The running process keeps its boot configuration until restart.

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

- **Config keys:** it reads, at construction and per deploy, [`[orchestration]`](../../config-reference.md#orchestration) (`evidence_timeout`, `source_lock_warn_after`), [`[deployment]`](../../config-reference.md#deployment), [`[hardware]`](../../config-reference.md#hardware), [`[wireless]`](../../config-reference.md#wireless) (`radio_rename_timeout`, `radio_rename_poll_interval`), [`[signal]`](../../config-reference.md#signal), [`[can]`](../../config-reference.md#can), [`[observer]`](../../config-reference.md#observer), [`[diagnostics]`](../../config-reference.md#diagnostics) (`min_free_bytes`), [`[observer.model_proxy]`](../../config-reference.md#observermodel_proxy) (`enabled`, `listen`), and from [`[paths]`](../../config-reference.md#paths) the scenario, node-type and VM directories. `api.address` reaches the hardware manager. The configuration is fixed at boot; `PutConfig` changes only the saved copy.
- **Host resources:** `var/deploy.log` and `var/failure.json` under each scenario directory, the OPC UA certificates a deploy issues in its `.heracles/pki/`, which leaves the sources and their revision as they are, the observer runs under `observed/`, `config.toml` on `PutConfig`, only the keys that differ from the defaults, and, through the injected ports, Docker, the host's network namespaces, radios, CAN interfaces and hardware ports. `CheckScenario` and `Deploy` probe each published host port through the injected `PortProbe`, which binds it and closes it at once.

## Invariants and errors

- At most one session per scenario id. The registry check and the registration happen under the scenario's source lock.
- What a deploy holds (its claims, its snapshot, its observer run) is released before the scenario leaves the registry, but for the claims of one whose teardown left something on the host, which its next deploy takes over.
- An operation that addresses a running scenario fails with `ErrNotRunning` when it is not running; a second deploy fails with `ErrAlreadyRunning`; a scenario that is not ready fails with `ErrNotDeployable`; a deploy once `Shutdown` has started fails with `ErrShuttingDown`.
- A build, a deploy and a listing return the context's error once it has ended; an invalid scenario id is refused before any file is touched.
- Every operation that goes through the Docker daemon and fails because the daemon could not be reached at all returns `session.ErrDockerUnreachable` over the adapter's error, as `deployment.DaemonUnreachable` tells it, and one the daemon refused in the resource's present state returns `session.ErrDockerRefused` (`deployment.DaemonRefused`); any other failure, and a context's error, pass unchanged. One helper, `session.DockerError`, marks the error where it enters a public method: the Docker Manager operations (`ListDockerResources`, `PruneDocker`, `RemoveDockerResource`), `OpenPLCProgram` (and through it a check, a deploy's preparation, and the management library's signal listing), and the operations on a running scenario (`Pause`, `Resume`, `RestartNode`, `StopNode`, `ResetNode`, `ConditionLink`, `Snapshot`, `RestoreSnapshot`, `ListSnapshots`, `Shell`, `Display`, `Logs`, `Metrics`, `Status`). `Build`, `Deploy` and `Destroy` report it as their `Progress`'s `Err`. The text of an unreachable daemon's error starts with "the docker daemon cannot be reached", so a failed session's error event, and the reason `var/failure.json` keeps, name Docker before the step that met it. The startup preflight and sweep belong to `cmd/heracles`, which fails the start naming Docker.
- `CheckScenario` fails with `ErrScenarioNotFound` for an id with no scenario. `ListSnapshots` fails like `Snapshot`, with `session`'s errors: `ErrNotRunning`, `ErrNodeNotFound`, `ErrNodeNotRunning`, `ErrNotAVMNode`, and `ErrVMNotReady` when the vm's QMP monitor did not answer within `[deployment] vm_monitor_timeout`.
- `PutConfig` returns `ErrConfigSaveFailed` for a write fault, and a plain error for an invalid edit, so the two can be told apart.

## Tests

T1 and T2 in `backend/orchestration/*_test.go`: the orchestrator runs real sessions, media managers, observer runs and source coordination over recording fakes of the host ports (Docker, netlink, dot11, socketcan). They cover deploy, the check before it and that a deploy is refused with the same list (`checkscenario_test.go`: one scenario breaking a rule of each kind, a save while the check compiles), how a run ends and what each stream tells of it (`runend_test.go`: a stop during the startup, a teardown that leaves something behind, a failure while stopping), a host port another scenario or the host holds, through a fake `PortProbe`, the claims until teardown and a redeploy after it, teardown, shutdown, streams, the deploy log, observer runs, actor identities, Docker resources and configuration. The wire boundary (T3) is in `backend/api`, and the full stack (T4) in `e2e/`.
