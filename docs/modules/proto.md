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
        +PutConfig(PutConfigRequest) PutConfigResponse
    }
    class ManagementService {
        +GetTopology(GetTopologyRequest) Topology
        +PutTopology(PutTopologyRequest) PutTopologyResponse
        +WatchScenario(WatchScenarioRequest) ScenarioChangedEvent
        +AppendUpload(AppendUploadRequest) AppendUploadResponse
        +Export(ExportRequest) ExportResponse
    }
    class Event {
        EventKind kind
        string scenario
        string message
        Timestamp time
        EventLevel level
        string component
        EventAttr[] attrs
    }
    class Topology {
        Node[] nodes
        Link[] links
        Signal[] signals
        Bus[] buses
        map layout
        Annotation[] annotations
        string revision
    }
    class Node {
        string id
        string name
        Runtime runtime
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
| `management.proto` | `ManagementService` | A scenario's sources at rest: archives in and out, chunked uploads, the topology, the stream of a scenario's saves (`WatchScenario`), the files under `src/files/`, the signals a node's code declares (`ListNodeSignals`, each a `NodeSignal` with a `SignalDirection`), and the shared node-type, protocol and VM image libraries (`ListVMImages`, and `InspectVMImage` for the verdict on a file before its upload). Defines source revisions and the `SourceConflict` error detail. |
| `topology.proto` | none | The scenario model: `Topology`, `Node`, `Link`, `Interface`, `Radio`, `Signal`, `Bus`, the canvas layout and annotations. It mirrors [schema](backend/schema.md) field by field. |
| `vcs.proto` | `VersionControlService` | A scenario's private Git storage: import, link, status, branches, commits, and with a GitHub remote fetch, pull, push and pull requests. Error detail `VersionControlError`. |
| `github.proto` | `GitHubService` | The browser session's GitHub authorization through a GitHub App's device flow. Error detail `GitHubError`. |
| `editing.proto` | `EditingService` | Editing sessions that keep a scenario with unsaved work from being deleted or unlinked elsewhere. Error detail `EditingError`. |
| `tutorial.proto` | `TutorialService` | The tutorial catalog, the images its chapters cite and its scenario templates. |
| `diagnostics.proto` | `DiagnosticsService` | The host readiness checks. A `CheckResult` carries `disk` (`DiskFigures`: `used_bytes`, `total_bytes`, `threshold_bytes`) on the `disk_space` check when the filesystem was read, and leaves it unset otherwise. |
| `hostusage.proto` | `HostUsageService` | Host-wide CPU and memory usage. |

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

`proto/buf.gen.yaml` runs three local plugins. Managed mode sets each file's Go import path from the prefix `heracles/proto/gen`, so the `.proto` files carry no `go_package` option. The TypeScript plugin writes into the frontend's own tree, where its `node_modules` resolve, and runs from `frontend/node_modules`, so `npm ci` in `frontend/` comes first. The Python bindings come from `grpcio-tools`, which ships the well-known types itself; the script empties `heracles/v1/` before it writes, so a removed file leaves nothing behind. `make proto` runs both steps. All three outputs are committed, so building and testing never need `buf`.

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

The browser uses the Connect protocol over HTTP (`@connectrpc/connect-web`); the Python SDK uses gRPC over a plain HTTP/2 channel; the Go clients use the generated Connect clients. All reach the same handlers. A refusal that a client must tell apart carries a typed error detail named by an enum (`SourceConflictReason`, `VersionControlReason`, `GitHubErrorReason`, `EditingReason`, `Dependency`), so no client parses an error message. Every mutation of a scenario's sources carries the revision the client last saw; the rules are in the header of `management.proto`.

### Node ids and a scenario's saves

A `Node` has an `id` (field 38) besides its `name`, so a client merging concurrent edits of a topology matches a renamed node by id. A client generates it when it creates a node (1 to 128 characters among letters, digits, `_`, `.` and `-`, not starting with `.`); a node saved without one reads with its name as id, and the next `PutTopology` writes it, so it survives a later rename. Ids are unique per topology, a repeated one is INVALID_ARGUMENT naming it; every reference (links, buses, layout, annotations, signal bindings) still names the node. A node type's body has none.

`WatchScenario` streams `ScenarioChangedEvent`s: first the current `revision` with no `parts`, then one per change made through the backend, with the `ScenarioSourcePart`s it touched (`DESCRIPTOR` for the topology or the metadata, `FILES`, `NODE_TYPES` for the scenario's own or a shared type it uses, `OTHER`), so a client reads only what it shows. A slow client gets one merged event with the latest revision, never a closed stream. A scenario takes 16 watchers and the backend 256 (RESOURCE_EXHAUSTED past either); an unknown or deleted scenario ends the stream with NOT_FOUND.

### Lifecycle events

`Build`, `Deploy`, `Destroy` and `Events` all stream the same `Event`. `backend/api` fills it from [events](backend/orchestration/events.md): `kind` is the severity; `message` is plain text, with neither the attributes nor color codes; `level`, `component` and `attrs` carry the structure of the log record the event came from, the attributes in order. A name between two levels maps to the lower one, and an event no log record produced has `EVENT_LEVEL_UNSPECIFIED`. The Python SDK quotes a failed deploy's last event as its message followed by ` key=value` attributes.

### Problems before deploy

`CheckScenario` answers with every problem that keeps a scenario from deploying, in one list: an empty list means it may deploy. Each `ScenarioProblem` has a stable snake_case `code` (one per rule, listed in [domain/scenario](backend/domain/scenario.md)), a `target` (`ProblemTarget`: a `ProblemTargetKind`, a `name` and an optional `field`), the configuration `section` it is fixed in (`general`, `interfaces`, `signals`, `plant`, `protocols`, `secrets`, `bus`, `container`, or empty) and two sentences written by the backend, `message` and `remedy`. A client chooses its action from the target kind alone: `PROBLEM_TARGET_KIND_IMAGE` means building the images, `PROBLEM_TARGET_KIND_NODE` and `PROBLEM_TARGET_KIND_BUS` the node's or bus's configuration at `section` and `field`, `PROBLEM_TARGET_KIND_SCENARIO` the scenario's signals. Codes serve tests and future special cases; no client copies a rule. A vm node's image files are part of the check: `vm_image_missing`, `vm_image_unreadable`, `vm_disk_unusable`, `vm_kernel_unusable` and `vm_usb_image_unusable` target the node in the `general` section, with `vm.disk`, `vm.usb_image` or `vm.initrd` as the field (an initrd is any file, so only the first two codes apply to it).

### VM images before and after an upload

`ListVMImages` describes each stored image with a `VMImage`: its `VMImageFormat` (read from its first bytes; `VM_IMAGE_FORMAT_LINUX_KERNEL` = 12 is a Linux bzImage), what a vm node can use it as (`VMImageRole`), and a `problem` sentence with its `VMImageFix`. `InspectVMImage` gives the same verdict for a file that is not uploaded yet: the request carries the name the upload would get and the file's first bytes (`header`, at most 65536, the whole file when it is shorter; more is INVALID_ARGUMENT), and the response a `VMImage` with only the verdict's fields set, plus `name_problem` (why `BeginUpload` would refuse the name, empty when it would not) and `name_taken`. A name that is invalid or taken is an answer, not an error, so a preview shows both at once.

### A dependency that cannot be reached

`ListDockerResources` names, for each container, volume and network, the home of the Heracles instance that created it (`home_id`) and whether that is the answering instance (`this_home`), so a client can tell its own resources from another instance's on the same daemon and from legacy ones (`is_heracles` with an empty `home_id`). `PruneDocker` reaches the whole host, other instances included, but never a running container nor a network or volume in use.

Every `ControlService` RPC that goes through the Docker daemon (the Docker RPCs, `CheckScenario`, and the RPCs on a running scenario: pause, resume, logs, metrics, link diagnostics and conditioning, the node and snapshot RPCs), and the `ManagementService` RPCs that compile an OpenPLC project, answer UNAVAILABLE with a `DependencyUnavailable` detail (`dependency` = `DEPENDENCY_DOCKER`) when the backend could not reach the Docker daemon. `Build`, `Deploy` and `Destroy` are streams: they deliver the events of the failure, whose error event names Docker first (a deploy's or a destroy's message starts with "the docker daemon cannot be reached", a build's `error` attribute does), then end with that same UNAVAILABLE and detail; a build, deploy or destroy that fails for any other reason ends its stream without an error, as before. The daemon is unreachable when the socket is missing or refuses the connection, its permissions keep the backend out, or the daemon's host does not answer the connection. An UNAVAILABLE without the detail did not come from this cause: it is a proxy that could not reach the backend, or a backend shutting down. Any other Docker failure keeps its own code.

### VM snapshots

`Snapshot` and `RestoreSnapshot` save and load a running vm node's guest state by name; `ListSnapshots` returns its snapshots newest first, each a `SnapshotInfo` with the `name`, the `taken` time and the saved guest state's `size_bytes` (0 when QEMU reports none). The snapshots live in the temporary overlay QEMU opens over the disk, so they last as long as the node's QEMU process. `Snapshot` with a name that already exists replaces that snapshot. Both calls refuse a name made only of digits as `InvalidArgument`, because QEMU would also match it against snapshot ids.

## Versioning and compatibility

- **One package, `heracles.v1`.** Every change is additive. A new field takes the next free number; a removed field or enum value leaves `reserved` behind, both its number and its name, and its number is never reused. For example, `CanConfig` reserves field 3 (`restart_ms`), and its duration `restart` is field 4; `AppConfig` reserves field 12 for the section of an optional extension this repository does not ship, so a build carrying it keeps its number; `VmSource` reserves field 2 (`kind`, the guest OS), replaced by the launch traits `boot` (9, `VmBoot`), `kernel_args` (10), `disk_bus` (11, `VmDiskBus`), `display` (12, `VmDisplay`), `accel` (13, `VmAccel`), `cpu_model` (14) and `arch` (15, `VmArch`), whose `_UNSPECIFIED` value means the default. The `VmKind` enum is gone: an old client loses the field.
- **Enums** start with an `_UNSPECIFIED` value at 0, so an unset field is never mistaken for a real value.
- **Lint.** `proto/buf.yaml` applies buf's `STANDARD` rules, except `RPC_RESPONSE_STANDARD_NAME` and `RPC_REQUEST_RESPONSE_UNIQUE`: the four lifecycle streams share `Event`.
- **Breaking changes.** `buf breaking` runs with the `FILE` rules against the `main` branch, so a change that would break a deployed client (a renumbered or retyped field, a removed or renamed element) fails.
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
- **Configuration:** the contract reads none. `GetConfig` and `PutConfig` carry `config.toml` itself, as `AppConfig`, plus, in `DeploymentConfig.build_args`, each framework image's `ARG`s with their Dockerfile default, effective value and override state; see [Reading and editing at run time](../config-reference.md#reading-and-editing-at-run-time).
- **Host resources:** none.
- **Secrets:** no message of `GitHubService` or `VersionControlService` carries a GitHub token or device code. The scenario model carries the secrets an author writes (protocol credentials, wireless passphrases and RADIUS secrets, routing keys, WireGuard private keys, a model provider's `api_key`) because the editor is where they are authored; [schema](backend/schema.md) marks them. Reads return them as the `[REDACTED]` placeholder, and `ExportRequest` and `PrepareCommitRequest` carry them in clear only when their `include_secrets` is set. A `ModelProvider`'s `base_url` must be https or loopback http unless its `allow_insecure_http` (field 6) is set, in which case the key travels in clear.

## Invariants and errors

- A field number, once released, is never reassigned; removed fields stay `reserved` by number and name.
- Every enum has a zero `_UNSPECIFIED` value.
- The committed Go, TypeScript and Python bindings match the `.proto` files.
- Errors travel as Connect or gRPC status codes. A refusal a client acts on carries a typed detail: `SourceConflict`, `VersionControlError`, `GitHubError`, `EditingError` or `DependencyUnavailable`.

## Tests

The module has no tests of its own: its bindings are generated, and the Go gate excludes the module. The wire is tested through its users: T3 handler tests in `backend/api` (`*_handler_test.go`, through the generated Connect clients), the SDK's tests against a fake gRPC server in `sdk/python/tests/`, and the end-to-end suite in `e2e/` against the compiled binary.
