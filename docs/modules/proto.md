# proto

## Purpose

`proto/` is the Heracles contract: the protobuf package `heracles.v1`, which declares every service the backend serves and every message that crosses its network boundary. It sits between the backend and its clients. `backend/api` implements the services; the web frontend, the Python controller SDK and the end-to-end suite call them. The `.proto` files are the only source: the Go, TypeScript and Python bindings are generated from them and never edited by hand. The Go bindings form their own module, `heracles/proto`, which depends only on the protobuf runtime and Connect, so a Go client can import it without the backend.

## Data model

Nine services share one package. Each file holds one service and its messages, except `topology.proto`, which holds only the scenario model the others reuse. The diagram shows a few methods of three services; `Deploy`, `Events`, `Export` and `Chat` stream their responses.

```mermaid
classDiagram
    class ControlService {
        +Deploy(DeployRequest) Event
        +Events(EventsRequest) Event
        +Status(StatusRequest) StatusResponse
        +ListObservedRuns(ListObservedRunsRequest) ListObservedRunsResponse
        +GetObservedRun(GetObservedRunRequest) GetObservedRunResponse
        +PutConfig(PutConfigRequest) PutConfigResponse
    }
    class ManagementService {
        +GetScenario(GetScenarioRequest) GetScenarioResponse
        +PutTopology(PutTopologyRequest) PutTopologyResponse
        +WatchScenario(WatchScenarioRequest) ScenarioChangedEvent
        +AppendUpload(AppendUploadRequest) AppendUploadResponse
        +Export(ExportRequest) ExportResponse
    }
    class Event {
        Timestamp time
        EventLevel level
        string component
        string message
        EventAttr[] attrs
    }
    class Topology {
        Node[] nodes
        Link[] links
        Bus[] buses
        map layout
        Annotation[] annotations
    }
    class Node {
        string id
        string name
        string runtime
        Interface[] interfaces
        ProtocolBinding[] protocols
        ModelProvider[] model_providers
    }
    class Link {
        Endpoint a
        Endpoint b
        LinkConditioning a_to_b
        LinkConditioning b_to_a
    }
    ControlService ..> Event : streams
    ManagementService ..> Topology : reads and replaces
    Topology *-- Node
    Topology *-- Link
    Link ..> Node : endpoints name
```

| File | Service | Role |
| :--- | :--- | :--- |
| `control.proto` | `ControlService` | A scenario's lifecycle (build, deploy, pause, resume, destroy), its events, status, logs, metrics and live diagnostics; the check before deploy (`CheckScenario`); node operations and VM snapshots (save, restore, list); the host's Docker resources, with the `DependencyUnavailable` error detail for a Docker daemon that cannot be reached; the observer's runs; the backend configuration (`AppConfig`, one message per `config.toml` section). |
| `management.proto` | `ManagementService` | A scenario's sources at rest: archives in and out, chunked uploads, a scenario's metadata and topology, the stream of a scenario's saves (`WatchScenario`), the files under `src/files/`, the signals a node's code declares (`ListNodeSignals`, each a `NodeSignal` with a `SignalDirection`), the script a deploy would run on a network node (`RenderNetworkScript`), and the shared node-type, protocol and VM image libraries (`ListVMImages`, `ListVMImageUsers`, and `InspectVMImage` for the verdict on a file before its upload; `GetNodeTypeFile` for the file of one of the user's types). Defines source revisions and the `SourceConflict` error detail. |
| `topology.proto` | none | The scenario model: `Scenario` (what `GetScenario` and `GetTemplate` return), `Topology`, `Node`, `Link`, `Interface`, `Radio`, `Bus`, the canvas layout and annotations. It mirrors [schema](backend/schema.md) field by field. |
| `vcs.proto` | `VersionControlService` | A scenario's private Git storage: import, link, unlink, status with the branches and the history, commits, and with a GitHub repository fetch, update of a branch, push and pull requests. Error detail `VersionControlError`. |
| `github.proto` | `GitHubService` | The browser session's GitHub authorization through a GitHub App's device flow. Error detail `GitHubError`. |
| `tutorial.proto` | `TutorialService` | The tutorial catalog, each chapter with the images it cites, and its scenario templates. |
| `diagnostics.proto` | `DiagnosticsService` | The host readiness checks. A `CheckResult`'s `status` (`CheckStatus`) and `scope` say what the outcome blocks. |
| `hostusage.proto` | `HostUsageService` | Host-wide CPU and memory usage, and the size, free space and threshold of the disk that holds the scenarios. |

Each message and field carries its own comment in the `.proto` files; the generated bindings repeat them.

## Data flows

### Generating the bindings

```mermaid
flowchart LR
    P["proto/heracles/v1/*.proto"] --> B["buf generate, run in proto/"]
    B --> G1["protoc-gen-go and protoc-gen-connect-go"]
    B --> G2["protoc-gen-es, from frontend/node_modules"]
    G1 --> O1["proto/gen/heracles/v1: messages and heraclesv1connect"]
    G2 --> O2["frontend/src/api/generated/heracles/v1: *_pb.ts"]
    P --> S["scripts/gen-python-sdk.sh"]
    S --> T["grpcio-tools in the SDK's uv environment"]
    T --> O3["sdk/python/src/heracles/v1: *_pb2.py, *_pb2.pyi, *_pb2_grpc.py"]
```

`proto/buf.gen.yaml` runs three local plugins. Managed mode sets each file's Go import path from the prefix `heracles/proto/gen`, so the `.proto` files carry no `go_package` option. The TypeScript plugin writes into the frontend's own tree, where its `node_modules` resolve, and runs from `frontend/node_modules`, so `npm ci` in `frontend/` comes first. The Python bindings come from `grpcio-tools`, which ships the well-known types itself; the script empties `heracles/v1/` before it writes, so a removed file leaves nothing behind. `scripts/proto-quality.sh --fix` runs both steps. All three outputs are committed, so building and testing never need `buf`.

### A call and its error detail

```mermaid
sequenceDiagram
    participant C as Client
    participant H as backend/api handler
    participant O as orchestration
    C->>H: PutTopologyRequest with expected_revision
    H->>O: replace the topology at that revision
    alt revision is current
        O-->>H: new revision
        H-->>C: PutTopologyResponse with revision
    else revision is stale
        O-->>H: conflict
        H-->>C: ABORTED with a SourceConflict detail, STALE_REVISION
    end
```

The browser uses the Connect protocol over HTTP (`@connectrpc/connect-web`); the Python SDK uses gRPC over a plain HTTP/2 channel; the Go clients use the generated Connect clients. All reach the same handlers. A refusal that a client must tell apart carries a typed error detail named by an enum (`SourceConflictReason`, `VersionControlReason`, `GitHubErrorReason`, `Dependency`), so no client parses an error message. Every mutation of a scenario's sources carries the revision the client last saw; the rules are in the header of `management.proto`.

### Node ids and a scenario's saves

A `Node` in a topology carries every value it runs with; `configured` names the fields it sets itself, and the others are the defaults of its `type`, whose descriptor is in `Topology.types`. A client that changes a field adds it to `configured`: a save refuses, with INVALID_ARGUMENT, another value than the type's in any other field, and reads an unset one as the type's. A node has an `id` (field 38) besides its `name`, so a client merging concurrent edits of a topology matches a renamed node by id. A client generates it when it creates a node (1 to 128 characters among letters, digits, `_`, `.` and `-`, not starting with `.`); a node without one, as in a `scenario.yaml` written by hand, takes its name as id, and a `PutTopology` writes it, so it survives a later rename. Ids are unique per topology, a repeated one is INVALID_ARGUMENT naming it; every reference (links, buses, layout, annotations, signal bindings) still names the node. A node type's body has none.

`PutTopology` refuses only what could not be written and read back: an invalid or repeated name, an unknown type, value or reference, a field out of its shape. Conflicts between nodes, such as one MAC on two of them, and a wrong setting in a protocol binding are saved, and `CheckScenario` lists them with everything else that blocks a deploy.

`WatchScenario` streams `ScenarioChangedEvent`s: the current `revision`, then the one after each change made through the backend. A client that finds a revision it did not make reads again what it shows. A slow client gets one event with the latest revision, never a closed stream; an unknown or deleted scenario ends the stream with NOT_FOUND. A browser opens six HTTP/1.1 connections per host for all its tabs, so the web client holds this stream and the logs it follows only while its page is visible.

### A scenario's events

`Build`, `Deploy`, `Destroy`, `Events` and `DownloadDeployLog` all stream the same `Event`. `backend/api` fills it from [events](backend/orchestration/events.md): its `time`, its `level` (`INFO`, `WARN` or `ERROR`), the `component` that told it, a `message` that is plain text, with neither the attributes nor color codes, and its `attrs` in order. A stream never leaves an event out. `Deploy` and `Events` start at the first event of the deploy, so a client that reconnects to `Events` gets the whole run again; `DownloadDeployLog` gives the same list once more after the scenario has stopped. The web client holds `Events` only while its page is visible.

`Build`, `Deploy` and `Destroy` end with the error the operation failed with, after its events, so a stream that ends cleanly needs no reading to know how it went.

### Phase

`Phase` is the lifecycle stage of a scenario, the same in `List` and `Status`. `PHASE_STOPPED` is a scenario that is not deployed, and `PHASE_FAILED` one whose last run failed, with why in `failure`; it lasts until the next deploy. `PHASE_UNSPECIFIED` is never sent.

### Problems before deploy

`CheckScenario` answers with every problem of a scenario in one list: the errors `Deploy` refuses it for, then the warnings it goes on with. Without an error it may deploy. The backend compiles an OpenPLC Editor project it does not remember before it answers. Each `ScenarioProblem` has a stable snake_case `code` (one per rule, listed in [domain/scenario](backend/domain/scenario.md)), a `target` (`ProblemTarget`: a `ProblemTargetKind`, a `name` and an optional `field`), the configuration `section` it is fixed in (`general`, `interfaces`, `signals`, `plant`, `protocols`, `secrets`, `bus`, `container`, `actor`, `dns` or `network`), two sentences written by the backend, `message` and `remedy`, and a `severity`, `PROBLEM_SEVERITY_ERROR` or `PROBLEM_SEVERITY_WARNING`. A client leads to the fix from the target alone: the configuration of the node (`PROBLEM_TARGET_KIND_NODE`) or of the bus (`PROBLEM_TARGET_KIND_BUS`) at `section` and `field`. Codes serve tests and future special cases; no client copies a rule. A vm node's image files are part of the check: `vm_image_missing`, `vm_image_unreadable`, `vm_disk_unusable`, `vm_kernel_unusable` and `vm_usb_image_unusable` target the node in the `general` section, with `vm.disk`, `vm.usb_image` or `vm.initrd` as the field (an initrd is any file, so only the first two codes apply to it).

### Uploads

An archive to import and a disk image go through a session of unary calls, since a browser cannot stream a request: `BeginUpload` takes the target and the exact size and refuses what could never be stored, `AppendUpload` sends the slices in order, `CommitUpload` hands the payload to its target and names the files an import left out (`ignored_files`). A slice that is refused, or a commit that fails, ends the session, and the upload starts again.

### VM images before and after an upload

`ListVMImages` describes each stored image with a `VMImage`, whose `VMImageVerdict` says what its first bytes show: its `VMImageFormat` (`VM_IMAGE_FORMAT_LINUX_KERNEL` = 12 is a Linux bzImage), what a vm node can use it as (`VMImageRole`), and a `problem` sentence with its `VMImageFix`. `InspectVMImage` gives the same `VMImageVerdict` for a file that is not uploaded yet, from its first bytes alone (`header`, the first 65536 or the whole file when it is shorter; bytes after those are not looked at). The name of a new image is judged by `BeginUpload`, before any byte is sent.

`ListVMImageUsers` lists the node types and scenarios that name images, each a `VMImageUser` with the names in `images`. One that does not load is listed with `load_error`: while there is one, no image is known to be unused.

### A dependency that cannot be reached

`ListDockerResources` marks each container and network a Heracles instance made (`is_heracles`) and names its scenario only when it is this instance's, so a client never takes another instance's resource on the same daemon for its own. `PruneDocker` reaches the whole host but keeps the containers and networks of scenarios, stopped nodes included, whichever instance runs them, and refuses the images while this instance builds or deploys a scenario; `RemoveDockerResource` removes one resource of any kind but the build cache.

Every `ControlService` RPC that goes through the Docker daemon (the Docker RPCs, `CheckScenario` when it compiles an OpenPLC project, `Status`, and the RPCs on a running scenario: pause, resume, logs, metrics, link conditioning, the node and snapshot RPCs), and the `ManagementService` RPCs that compile an OpenPLC project, answer UNAVAILABLE with a `DependencyUnavailable` detail (`dependency` = `DEPENDENCY_DOCKER`) when the backend could not reach the Docker daemon. `Build`, `Deploy` and `Destroy` are streams: they deliver the events of the failure, whose error event names Docker first (a deploy's or a destroy's message starts with "the docker daemon cannot be reached", a build's `error` attribute does), then end with that same UNAVAILABLE and detail. The daemon is unreachable when the socket is missing or refuses the connection, its permissions keep the backend out, or the daemon's host does not answer the connection. An UNAVAILABLE without the detail did not come from this cause: it is a proxy that could not reach the backend, or a backend shutting down. Any other Docker failure keeps its own code.

### Node logs and metrics

`Logs` streams a node's log as the node wrote it, in slices of bytes (`LogsResponse.chunk`) cut anywhere: a client that wants lines joins the slices, splits them at each newline and decodes UTF-8 across the cuts. `Metrics` gives the figures of `docker stats`: `cpu_percent` is a percentage of one core, up to 100 times `online_cpus`, and `mem_bytes` leaves out the file cache the kernel can reclaim. How long a node has been running (`uptime_seconds`) comes with its `state` in `Status`, and is 0 in any state but `running`. Both calls answer `FailedPrecondition` for a node whose container is gone.

### VM snapshots

`Snapshot` and `RestoreSnapshot` save and load a running vm node's guest state by name; `ListSnapshots` returns its snapshots newest first, each a `SnapshotInfo` with the `name`, the `taken` time and the saved guest state's `size_bytes`. The snapshots live in the temporary overlay QEMU opens over the disk, so they last as long as the node's QEMU process. `Snapshot` with a name that already exists replaces that snapshot. It refuses as `InvalidArgument` a name QEMU would misread: more than one word, a leading quote, or only digits, which QEMU takes for a snapshot's id. `RestoreSnapshot` answers `NotFound` for a name the guest does not hold; when the load fails or QEMU gives no answer in time, the error says so and the node is stopped, until `RestartNode` or `ResetNode`. `Snapshot` and `RestoreSnapshot` go on when their client leaves, `ListSnapshots` ends with it. The three calls take their turn with the scenario's other changes, answer `Unavailable` for a guest that is still booting and `FailedPrecondition` for a node that is not a vm, is stopped or is paused.

## Versioning and compatibility

- **One package, `heracles.v1`.** Every element of the contract is in use: a call, a field or an enum value nothing serves is removed, with nothing left in its place.
- **Closed sets.** A value a scenario holds (runtime, firmware, radio role, capability) is the string `scenario.yaml` writes: its field lists the values and scenario validation refuses any other. What the backend alone answers (reasons, outcomes, event levels) is an enum, which starts with an `_UNSPECIFIED` value at 0, so an unset field is never mistaken for a real value.
- **Lint.** `proto/buf.yaml` applies buf's `STANDARD` rules, except `RPC_RESPONSE_STANDARD_NAME` and `RPC_REQUEST_RESPONSE_UNIQUE`: the four lifecycle streams share `Event`.
- **Breaking changes.** `buf breaking` runs with the `FILE` rules against the latest release, the last `v*` tag, so a change that would break a released client (a renumbered or retyped field, a removed or renamed element) fails.
- **Drift.** The committed bindings must equal what the current `.proto` files generate, for each of the three languages.

`scripts/proto-quality.sh` runs the lint, format, drift and breaking checks; the quality gates are described in [quality](../quality.md).

## Boundaries

```mermaid
flowchart TB
    subgraph contract["proto/"]
        PF[".proto files"]
        GO["heracles/proto Go module"]
    end
    subgraph server["backend"]
        API["backend/api handlers"]
        CMD["backend/cmd/heracles mux"]
    end
    subgraph clients["clients"]
        FE["frontend/src/api"]
        SDK["sdk/python"]
        E2E["e2e"]
    end
    PF --> GO
    GO --> API
    GO --> CMD
    GO --> E2E
    PF --> FE
    PF --> SDK
```

- **Callers:** `backend/api` implements the handlers and translates to `orchestration`; `backend/cmd/heracles` mounts them on one HTTP mux. `frontend/src/api` is the browser's only use of the bindings; `sdk/python` wraps them in typed handles; `e2e` drives the compiled binary through the Go clients.
- **Configuration:** the contract reads none. `GetConfig` and `PutConfig` both answer a `ConfigView`: every key as saved and as running, as dotted keys and their values, and the `ARG`s each framework image's Dockerfile declares, with their defaults; see [Reading and editing at run time](../config-reference.md#reading-and-editing-at-run-time).
- **Host resources:** none.
- **Secrets:** no message of `GitHubService` or `VersionControlService` carries a GitHub token or device code. The scenario model carries the secrets an author writes (protocol credentials, wireless passphrases and RADIUS secrets, routing keys, WireGuard private keys, a model provider's `api_key`) because the editor is where they are authored; [schema](backend/schema.md) marks them. `GetScenario` returns them with the other fields, and `ExportRequest` and `PrepareCommitRequest` carry them in clear only when their `include_secrets` is set. A `ModelProvider`'s `base_url` must be https or loopback http unless its `allow_insecure_http` (field 6) is set, in which case the key travels in clear.

## Invariants and errors

- Every enum has a zero `_UNSPECIFIED` value.
- The committed Go, TypeScript and Python bindings match the `.proto` files.
- Errors travel as Connect or gRPC status codes. A refusal a client acts on carries a typed detail: `SourceConflict`, `VersionControlError`, `GitHubError` or `DependencyUnavailable`.

## Tests

The module has no tests of its own: its bindings are generated, and the Go gate excludes the module. The wire is tested through its users: T3 handler tests in `backend/api` (`*_handler_test.go`, through the generated Connect clients), the SDK's tests against a fake gRPC server in `sdk/python/tests/`, and the end-to-end suite in `e2e/` against the compiled binary.
