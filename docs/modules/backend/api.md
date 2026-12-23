# api

## Purpose

`backend/api` is the backend's network boundary (L4). It serves the Connect services of the
[`proto`](../proto.md) contract (`ControlService`, `ManagementService`, `TutorialService`,
`DiagnosticsService`, `HostUsageService`, `VersionControlService`, `EditingService` and
`GitHubService`), the two node WebSockets (shell and display), the built frontend, and the origin policy of the GitHub integration. A handler validates
the request, calls the orchestration service behind it and encodes the answer; it holds no lifecycle
logic. Its callers are the browser GUI, the Python SDK and any Connect or gRPC client; `cmd/heracles`
builds the handlers and mounts them on one HTTP server. It calls
[`orchestration`](orchestration.md) (`Control` and `Management`) and the
[`diagnostics`](orchestration/diagnostics.md), [`hostusage`](orchestration/hostusage.md),
[`editing`](orchestration/editing.md), [`vcs`](orchestration/vcs.md) and
[`githubauth`](orchestration/githubauth.md) services. It imports no `domain` or adapter package.

## Data model

```mermaid
classDiagram
    class ControlHandler {
        control Control
        chunkBytes int
        Deploy / Events / Logs (streams)
        CheckScenario
        Snapshot / RestoreSnapshot / ListSnapshots
        GetConfig / PutConfig
    }
    class ManagementHandler {
        mgmt Management
        chunkBytes int
        GetTopology / PutTopology
        WatchScenario (stream)
        ListNodeTypes / CreateNodeType / RenderNodeType
        Export / BeginUpload / AppendUpload
        CreateScenario / DuplicateScenario
    }
    class requestLogging {
        logger
        lastID
        WrapUnary()
        WrapStreamingHandler()
    }
    class OriginPolicy {
        origins
        hosts
        Wrap(next)
    }
    class nodeSocket {
        ShellOpener / DisplayOpener
        origins
        ServeHTTP()
    }
    requestLogging ..> ControlHandler : wraps
    requestLogging ..> ManagementHandler : wraps
    OriginPolicy ..> nodeSocket : wraps
```

| Type | Role |
| :--- | :--- |
| `ControlHandler` | `ControlService`: lifecycle, observation, node actions, VM snapshots, Docker resources, observer runs, configuration. |
| `ManagementHandler` | `ManagementService`: scenarios (create, duplicate, delete), topology (a node's `id` crosses both ways as it is), the stream of a scenario's saves (`WatchScenario`: each change's revision and its areas in enum order; a deletion NotFound, too many watchers ResourceExhausted, a failed send or the client's cancellation returned as they are), node and protocol types, the YAML preview of a node type, scenario files, chunked import and VM image uploads, the VM image listing (each image's format, usable roles, problem and fix, its users; the library's folder, disk size, free space and KVM answer), export. |
| `TutorialHandler` | `TutorialService`: the tutorial catalog, the images a chapter's Markdown cites (`GetChapterImages`: the handler passes the slug and copies what the library read; an unknown chapter is NotFound) and its scenario templates. |
| `VersionControlHandler`, `EditingHandler`, `GitHubHandler` | Version control, editing sessions and the GitHub session; a remote operation resolves the caller's GitHub authorization from the session cookie and CSRF header. |
| `DiagnosticsHandler`, `HostUsageHandler` | Host readiness checks and CPU and memory samples. |
| `requestLogging` | The interceptor `HandlerOptions` installs: a request logger in the context, one outcome line per failure. |
| `OriginPolicy` | The provenance policy in force on every route while the GitHub integration is active. |
| shell and display handlers | The node WebSockets (`/ws/scenarios/{scenario_id}/nodes/{node}/shell` and `.../display`). |

Each handler depends on an interface (`orchestration.Control`, `orchestration.Management`,
`ShellOpener`, ...) and is tested against a fake of it. The `convert_*.go` and
`topology_convert.go` files map `schema` types to `heraclesv1` messages and back: each enum has one
hand-written map, its inverse derived by `invert`. An arrow annotation's anchor is refused when
its `AnchorSide` is UNSPECIFIED; its node name is not checked here, since a save drops an anchor on
an absent node (see [domain/scenario](domain/scenario.md)). A `CheckResult` carries `disk`
(`DiskFigures`) only when the diagnostics result has figures, each saturated at the wire's int64.
The vm launch traits (`VmBoot`, `VmDiskBus`,
`VmDisplay`, `VmAccel`, `VmArch`) read UNSPECIFIED as the empty value, which validation defaults,
and refuse any other value outside their map; an empty trait goes out as UNSPECIFIED.
A node's empty repeated field (cmd, env, binds, published ports, seed files, protocols, interfaces,
model providers) arrives as an unset list, and an empty `url` as an unset url, since neither has
presence on the wire: the node then inherits its type's value, and the wire cannot clear one.

## Data flows

### A unary request

```mermaid
sequenceDiagram
    participant C as Client
    participant L as requestLogging
    participant H as Handler
    participant S as Orchestration service
    C->>L: request (at most the read limit)
    L->>L: request logger with request_id and procedure into ctx
    L->>H: call
    H->>H: validate ids and names
    H->>S: operation(ctx, ...)
    S-->>H: result or sentinel error
    H-->>L: response, or the error mapped to a Connect code
    L->>L: failure logged once (ERROR, WARN or DEBUG)
    L-->>C: response
```

Connect refuses a request message past the read limit with ResourceExhausted before any handler
runs. The services below log through the context's logger, so their `TRACE`, `DEBUG` and `WARN` lines
carry the request's `request_id` and `procedure`. A handler maps an error by sentinel, never by its
text: a source conflict carries a `SourceConflict` detail, a version-control refusal a
`VersionControlError`, a GitHub refusal a `GitHubError`, an editing refusal an `EditingError`,
a Docker daemon the backend could not reach Unavailable with a `DependencyUnavailable` detail;
a client's own cancellation is Canceled, a deadline DeadlineExceeded, a deploy that arrives after
shutdown began Unavailable, a snapshot call on a vm whose QMP monitor is not up yet
(`orchestration.ErrVMNotReady`, most often right after a deploy) or held by another client
(`orchestration.ErrVMMonitorBusy`) Unavailable without a detail, so the caller may retry, and an unknown error Internal.
A change that succeeds is logged at `INFO` by its handler, with the values it touched, unless the
running scenario's session already logs it (deploy, destroy, pause, resume, node rebuild, link
conditioning); a read that succeeds is not logged.

### Secrets on the wire

```mermaid
flowchart LR
    R["GetTopology / ListNodeTypes / GetTemplate"] --> P["ListProtocolTypes"]
    P -->|fails| I["Internal: nothing sent"]
    P --> X["schema.RedactSecrets"] --> W["wire: secrets as [REDACTED]"]
    U["PutTopology / CreateNodeType / UpdateNodeType"] --> M["management: placeholder present?"]
    M -->|no| S["save"]
    M -->|yes| K["restore from stored value or the node's type"]
    K -->|no value| E["InvalidArgument"]
    K --> S
```

Authored secrets are write-only on the wire. Every read of authored nodes replaces each secret
`schema` tags (wireless and 802.1X secrets, routing and WireGuard keys, actor provider keys, node
`Env` values whose name `schema.SecretEnvName` accepts, such as `TOKEN` or `DB_PASSWORD`) and each
protocol config field its descriptor marks `secret` with
`schema.RedactedSecret`. A read whose protocol library cannot be listed fails rather than answer
unredacted. A write that sends the placeholder back keeps the stored value, a new value replaces it
and an empty value clears it; `orchestration/management` restores the placeholders under the
write's lock, from the stored topology, where a node is found by its id (by its name
when it is sent without one), or, for a node new to it, from the node's type. A placeholder
that stands for no stored value is refused. `storage` keeps every secret but an `export_key`
provider key in the scenario's local metadata, out of `src/`. `Export` and `PrepareCommit` (so
`Commit` and `Push` too) carry the placeholders, even for a source still holding clear values,
unless the request sets `include_secrets`, which puts the stored values back in the archive or the
commit. `DuplicateScenario` gives the copy the same placeholders and none of the stored values.
`RenderNodeType` answers the YAML a save would store, except that a secret sent as the placeholder
stays the placeholder, so a preview never returns a stored value. A wireless security mode the backend does not know, UNSPECIFIED
included, is InvalidArgument, so a radio meant to be protected is never stored open.

### Streams and downloads

`relay` forwards a channel (build, deploy and destroy progress, runtime events, node-type changes)
until it closes or the client goes away. `Build`, `Deploy` and `Destroy` go through `relayProgress`,
which relays the `orchestration.Progress`'s events and then ends the stream with the Progress's
`Err`, mapped by `mapControlError`: Unavailable with the `DependencyUnavailable` detail when the
operation ended because the Docker daemon could not be reached, after the events of that failure.
Any other failed build, deploy or destroy still ends its stream cleanly, its error event being the
report. `forwardLogs` sends a node's log line by line, splitting a
line longer than the frame size. `sendChunks` sends a download (deploy log, observer file, observer run archive, export,
scenario file) in frames of `management.export_chunk_bytes`, at least one, so an empty file still
carries its revision; a read failure is mapped like any error, a send failure ends the stream as it
is. `WatchModelExchanges` turns each step of an actor's model call into one `ModelExchangeEvent`.
`DownloadObservedRun` identifies the run like `DownloadObservedFile` and streams the gzip-compressed
tar `orchestration` builds; an unknown scenario or run is NotFound, and a failure while archiving
reaches the client as the stream's error.

`List` answers each `Summary` with the session `phase` (`stopped` for a scenario with no session,
where `Status` answers an empty phase), `failure` and `updated_at`, left unset when the time is
unknown. A scenario with no session whose last deploy failed is listed as `failed`, from the record
`orchestration` keeps in its `var/`, until a new build or deploy of it starts; `Status` is not
affected. `failure` is the one-line reason of the `failed` phase, copied as it is and empty in any
other phase.
`ListDockerResources` carries, next to each resource's flags, the `scenario_id` (and for a container
the `node`) its Heracles labels name, empty without them, and for a container, a volume and a
network the `home_id` of its `heracles.home` label with `this_home`, true when that home is the
answering instance's: a Heracles resource with `this_home` false belongs to another instance on the
same host, or is legacy when its `home_id` is empty.
Every Control RPC maps `orchestration.ErrDockerUnreachable` to Unavailable with a
`DependencyUnavailable` detail whose `dependency` is `DEPENDENCY_DOCKER` (`dependencyError`,
called by `mapControlError`, attached as the `SourceConflict` detail is): the Docker RPCs
(`ListDockerResources`, `PruneDocker`, `RemoveDockerContainer`, `RemoveDockerImage`,
`RemoveDockerVolume`, `RemoveDockerNetwork`), `CheckScenario`, a `Deploy` refused before it starts,
and the RPCs on a running scenario (`Pause`, `Resume`, `Logs`, `Metrics`, `LinkDiagnostics`,
`ConditionLink`, `RestartNode`, `StopNode`, `RemoveNode`, `Snapshot`, `RestoreSnapshot`,
`ListSnapshots`); the `Build`, `Deploy` and `Destroy` streams end with it (see Streams and
downloads). `mapManagementError` calls `dependencyError` too, for the Management RPCs that compile
an OpenPLC project in a container. The node WebSockets (shell, display) carry no Connect detail:
their `error` frame holds the error's text, which starts with "the docker daemon cannot be
reached". The detail is what tells
"the backend is up, its Docker daemon is not" from an Unavailable that carries none: a proxy in
front of a backend that is down, or a backend shutting down. Every other Docker failure keeps its
code: Internal for a daemon's refusal, Canceled and DeadlineExceeded for the request's context.
`InspectVMImage` passes the name and the header to Management and answers with a `VMImage` holding
the verdict (name, format, format text, virtual size, uses, problem, fix; no size, modification
time, users or unreadable flag, since no file is stored), next to `name_problem` and `name_taken`.
A header longer than a verdict reads (`ErrVMImageHeaderTooLong`) is InvalidArgument; a library that
cannot be looked into is Internal.

### Node WebSockets

The shell bridges JSON frames (`input`, `resize`, `output`, `error`, `closed`) to a node's
interactive shell; the display relays raw RFB bytes to a VM's framebuffer. Each accepts pages of the
server's own host, of `api.cors_origin` and of `api.allowed_origins`, each origin matching only
itself. The session runs under a context logger tagged with the scenario and node. A session that
cannot open is reported to the client (an `error` frame, or a policy-violation close whose reason
fits the frame) and logged at `ERROR` only when the backend is at fault.

## Boundaries

- **Configuration.** `HandlerOptions` reads `management.upload_chunk_bytes` and
  `management.max_file_bytes`; the download frame size is `management.export_chunk_bytes`
  ([`[management]`](../../config-reference.md#management)). The node WebSockets read
  `api.cors_origin` and `api.allowed_origins` ([`[api]`](../../config-reference.md#api)) and the
  `[shell]` and `[display]` buffer sizes. The static site serves `paths.frontend_dist_dir`
  ([`[paths]`](../../config-reference.md#paths)).
- **Fixed bounds.** A request message is read up to the largest of 16 MiB,
  `management.upload_chunk_bytes` and `management.max_file_bytes`, plus 64 KiB. A WebSocket close
  reason is cut to 123 bytes.
- **Host resources.** None directly: every host effect goes through the orchestration services. The
  static site reads files under `paths.frontend_dist_dir`.
- **Security.** The API has no authentication. The WebSocket origin check stops a foreign page in
  the operator's browser, not a client that reaches the port. While the GitHub integration is
  active, `OriginPolicy` refuses any request whose `Host` or `Origin` is not an allowed origin and
  any cross-site or same-site request without `Origin`, and `NoStore` marks `GitHubService` answers
  uncacheable.

## Invariants and errors

- A request id, scenario id or node name is trimmed; an empty one is InvalidArgument, as is a
  snapshot name with a space or control character, a leading quote, or only digits (QEMU would
  match an all-digit name against snapshot ids).
- An authored secret never leaves in a read; a placeholder is never stored.
- Every failed request is logged once: `ERROR` for Internal, Unknown, Unavailable and DataLoss,
  `WARN` for a refusal, `DEBUG` when the client went away or polled a scenario that is not running.
  A GitHub refusal is logged by its reason, never by its message.
- `Status` of a scenario that is not running is an empty snapshot, not an error.
- `CheckScenario` sends every problem in the order the service returns it, each target kind on
  its `PROBLEM_TARGET_KIND_*` value (an unknown kind as UNSPECIFIED); an unknown scenario is
  NotFound. `ListSnapshots` keeps the service's order (newest first), sends each date as a
  `Timestamp`, and maps errors as `Snapshot`: a scenario not running or an unknown node
  NotFound, a node that is not a vm FailedPrecondition.
- `ListNodeSignals` sends a node's signals in the service's order, each direction on its
  `SIGNAL_DIRECTION_*` value; a node the scenario lacks is NotFound, code that does not declare
  its signals (or declares them in a form the backend cannot read) FailedPrecondition.
- `ConditionLink` on a link whose cable is out because one of its nodes is down is
  FailedPrecondition; on an endpoint with no wired link, NotFound.
- A configuration edit that is refused is InvalidArgument; only a failure to save the validated
  file is Internal.

## Tests

T1 and T3 tests live beside the code in `backend/api/*_test.go`. Most drive a handler over a real
Connect client and an `httptest` server against fakes of the orchestration interfaces: error
mapping, redaction, the read limit, the request logging, the streams and the WebSockets. The full stack (T4) is exercised by `e2e/`.
