# api

## Purpose

`backend/api` is the backend's network boundary (L4). It serves the Connect services of the
[`proto`](../proto.md) contract (`ControlService`, `ManagementService`, `TutorialService`,
`DiagnosticsService`, `HostUsageService`, `VersionControlService` and
`GitHubService`), the two node WebSockets (shell and display), the downloads, the built frontend, and the origin policy in front of them all. A handler validates
the request, calls the orchestration service behind it and encodes the answer; it holds no lifecycle
logic. Its callers are the browser GUI, the Python SDK and any Connect or gRPC client; `cmd/heracles`
builds the handlers and mounts them on one HTTP server. It calls
[`orchestration`](orchestration.md) (`Control` and `Management`) and the
[`diagnostics`](orchestration/diagnostics.md), [`hostusage`](orchestration/hostusage.md),
[`vcs`](orchestration/vcs.md) and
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
        GetScenario / PutTopology
        WatchScenario (stream)
        ListNodeTypes / CreateNodeType / GetNodeTypeFile
        BeginUpload / AppendUpload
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
        ServeHTTP()
    }
    class downloadHandler {
        control Control
        mgmt Management
        chunkBytes int
    }
    requestLogging ..> ControlHandler : wraps
    requestLogging ..> ManagementHandler : wraps
    requestLogging ..> downloadHandler : begins requests of
    OriginPolicy ..> nodeSocket : wraps
    OriginPolicy ..> downloadHandler : wraps
```

| Type | Role |
| :--- | :--- |
| `ControlHandler` | `ControlService`: lifecycle, observation, node actions, VM snapshots, Docker resources, observer runs, configuration. |
| `ManagementHandler` | `ManagementService`: scenarios (create, duplicate, delete), topology (a node's `id` crosses both ways as it is), the stream of a scenario's saves (`WatchScenario`: the revision after each change; a deletion NotFound), node and protocol types, the file of a user's node type, scenario files, chunked import and VM image uploads, the VM image listing (each image's format, usable roles, problem and fix; the library's folder, disk size and free space) and who uses the images. |
| `TutorialHandler` | `TutorialService`: the tutorial catalog, one chapter's Markdown with the images it cites (`GetChapter`; an unknown chapter is NotFound) and its scenario templates. |
| `VersionControlHandler`, `GitHubHandler` | Version control and the GitHub session; a remote operation resolves the caller's GitHub authorization from the session cookie and CSRF header. |
| `DiagnosticsHandler`, `HostUsageHandler` | Host readiness checks and samples of CPU, memory and the scenarios' disk, whose figures stay unset when it could not be read. |
| `requestLogging` | The interceptor `HandlerOptions` installs: a request logger in the context, one outcome line per failure. |
| `OriginPolicy` | The provenance policy in force on every route. |
| shell and display handlers | The node WebSockets (`/ws/scenarios/{scenario_id}/nodes/{node}/shell` and `.../display`). |
| `downloadHandler` | The files a browser saves, each at an address under `/download/`. |

Each handler depends on an interface (`orchestration.Control`, `orchestration.Management`,
`ShellOpener`, ...) and is tested against a fake of it. The `convert_*.go` and
`topology_convert.go` files map `schema` types to `heraclesv1` messages and back. A value of a closed
set in the scenario model (a runtime, a firmware, a radio role) crosses as the string `scenario.yaml`
writes, and [domain/scenario](domain/scenario.md) refuses an unknown one, so the conversion of a
topology fails only on what the model cannot hold: a malformed bind or published port or an annotation without
a shape. A `PutTopology` without a `topology` is InvalidArgument; an empty one is saved.
A node type that cannot be used is listed with a `load_error` and no node; `custom` marks the user's own.
A node's empty repeated field (cmd, env, binds, published ports, protocols, interfaces,
model providers) arrives as an unset list and an empty `url` as an unset url: the node has none. Whether that is its
own choice or its type's default is in `configured`.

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
text, through `serviceError`: the refusals with a detail, then the service's own table of sentinels,
then the errors every service shares. A source conflict carries a `SourceConflict` detail, a
version-control refusal a `VersionControlError`, a GitHub refusal a `GitHubError`, a Docker daemon the backend could not reach Unavailable with a
`DependencyUnavailable` detail; a client's own cancellation is Canceled, a deadline DeadlineExceeded,
a deploy that arrives after shutdown began Unavailable, a call that needs something a vm does not serve yet
(`session.ErrVMNotReady`) Unavailable without a detail, so the caller may retry, a call that needs the
container of a node that is stopped, paused or gone (`session.ErrNodeNotRunning`) FailedPrecondition, an upload
session past its cap or without room on the disk ResourceExhausted, a scenario that does not exist NotFound, and an
error no sentinel names Internal, on a read as on a write.
A scenario whose source, as it is on disk, does not decode or validate
(`orchestration.ErrInvalidSource`) is FailedPrecondition, for a read and for a write that starts from
it. Content a write refuses (`management.ErrInvalidContent`: a topology, a node type or an archive
that does not validate, a size over its limit, a name or path the file system or the tree cannot
take) is InvalidArgument; a failure of the host while storing it is Internal.
A change that succeeds is logged at `INFO` by its handler, with the values it touched, unless the
running scenario's session already logs it (deploy, destroy, pause, resume, the operations on a node, link
conditioning); a read that succeeds is not logged.

### Secrets on the wire

`GetScenario` and `GetTemplate` return a scenario's secrets with its other fields, and `PutTopology`
saves what it is sent, so a secret follows the node, interface, provider or binding that holds it
through any edit. The API has no authentication, and an export with `include_secrets=true` returns the
same values: who reaches the API reads them. The GUI never shows a node's passphrases, keys or
shared secrets on screen; environment values are shown as they are.

What leaves the host is protected instead. `storage` keeps every secret but an `export_key` provider
key in the scenario's local metadata, out of `src/`. An export and `PrepareCommit` (so `Commit` and
`Push` too) carry `schema.RedactedSecret` in their place, even for a source still holding clear
values, unless the request sets `include_secrets`. A duplicate stays on the host, so
`DuplicateScenario` copies the stored values. A secret this host does not hold, as after an import, reads as `[REDACTED]` until it is
entered. A node type is a shared template: its values are public.

A wireless security mode the backend does not know, UNSPECIFIED
included, is InvalidArgument, so a radio meant to be protected is never stored open.

### Streams

`relay` forwards a channel (the events of a build, a deploy, a teardown or a running scenario)
until it closes or the client goes away. `Build`, `Deploy` and `Destroy` go through `relayProgress`,
which relays the `orchestration.Progress`'s events and then ends the stream with the Progress's `Err`,
whatever it is: Unavailable with the `DependencyUnavailable` detail when the Docker daemon could not be
reached, the code of an error this API names (a deploy refused with `ErrNotDeployable` is
FailedPrecondition), and Internal for any other. A file that is missing or a wait that is over in the
background says nothing about the request, so it is never NotFound or DeadlineExceeded there. A stream
that ends cleanly is an operation that succeeded, or a deploy that was stopped. One that its context ends,
as when the backend stops, ends with that error. `DownloadDeployLog`
sends the events of the last deploy as the other streams do.
`sendChunks` sends a file the client reads (`DownloadObservedFile`, `DownloadScenarioFile`, `Logs`)
in frames of `management.download_chunk_bytes`, each full but the last, none for an empty file; a read
failure is mapped like any error, a send failure ends the stream as it is. A log that is followed is
the exception: each frame leaves as soon as the node has written something. The bytes are the node's
own, cut anywhere, so a client that shows lines joins them.
Only `io.EOF` itself ends a file: a failure that wraps one, as a file cut short while it is archived,
is an error like any other.

`List` and `Status` answer a scenario's phase with one closed enum (`Phase`), never unspecified, and why
it failed in `failure` while the phase is `PHASE_FAILED`, for a scenario with a session as for one
without ([the failure record](orchestration.md#failure-record)). `List` leaves `updated_at` unset when
the time is unknown. A scenario that cannot be read stays
in the list, with the one-line reason in `load_error` and the fields of its descriptor empty.
`ListDockerResources` marks a container or a network `is_heracles` when an instance made it, this one
or another that shares the daemon, and names its `scenario_id` (and a container's `node`) only when it
is this instance's: ids are unique within a home, so `orchestration` clears another's.
`RemoveDockerResource` takes the kind and the id (a volume's name) and refuses the build cache with
InvalidArgument.
Every Control RPC maps `session.ErrDockerUnreachable` to Unavailable with a
`DependencyUnavailable` detail whose `dependency` is `DEPENDENCY_DOCKER` (`dependencyError`,
attached as the `SourceConflict` detail is): the Docker RPCs (`ListDockerResources`, `PruneDocker`,
`RemoveDockerResource`),
`CheckScenario`, `Status`, and the RPCs on a running scenario (`Pause`,
`Resume`, `Logs`, `Metrics`, `ConditionLink`, `RestartNode`, `StopNode`, `ResetNode`, `Snapshot`,
`RestoreSnapshot`, `ListSnapshots`); the `Build`, `Deploy` and `Destroy` streams end with it (see
Streams). The Management RPCs that compile an OpenPLC project in a container map it the
same way. The node WebSockets (shell, display) carry no Connect detail: they send the
error's text, which starts with "the docker daemon cannot be reached". The detail is what tells "the
backend is up, its Docker daemon is not" from an Unavailable that carries none: a proxy in front of a
backend that is down, or a backend shutting down. A daemon's refusal
(`session.ErrDockerRefused`), such as the removal of an image in use, is FailedPrecondition, and so is a
prune of the images during a deploy (`orchestration.ErrDeployInProgress`). Every other
Docker failure keeps its code: Internal, or Canceled and DeadlineExceeded for the request's context.
`InspectVMImage` answers with the `VMImageVerdict` of the request's header, which it hands to
`orchestration.DetectVMImage`; it reads nothing from the host and has no error of its own.
`DeleteVMImage` passes the name on untouched, since a space is part of a file's name. A node of
`CreateNodeType` or `UpdateNodeType` that does not convert is InvalidArgument naming the type.

### Downloads

What ends as a file on the user's disk is a `GET` the browser makes by itself, so no page holds the
bytes and leaving the page does not stop them.

| Address under `/download/scenarios/{scenario_id}/` | File | Name |
| :--- | :--- | :--- |
| `archive?include_secrets=true` | the scenario's export; its secrets are in clear only with the parameter | `<scenario>.tar.gz` |
| `file?path=files/...` | a file of the scenario, by its path in `src/` | its own |
| `nodes/{node}/log?tail=50` | the node's container log, whole without a positive `tail` | `<node>.log` |
| `runs/{run_id}/archive` | an observed run, as a gzip-compressed tar; a snapshot while the run is in progress | `<scenario>-<run>.tar.gz` |
| `runs/{run_id}/file?path=...` | a file of the run, by the path `GetObservedRun` gives | its own |

The ids and paths are checked, and the bytes opened, by the same functions as in the RPCs, and `sendChunks` writes them.
The answer is an attachment (`Content-Disposition`) of plain bytes that no cache keeps. A request that is refused gets one
line of text and the status of its Connect code: 400 for InvalidArgument, 404 for NotFound, 409 for
FailedPrecondition and Aborted, 503 for Unavailable, 500 for any other. A failure after the first byte
breaks the connection, so a truncated file never looks whole. A download has no time limit; it ends,
and releases its source, when the client leaves or the backend stops, also while the client does not
read. A `HEAD` gets the headers without reading the file. Failures are logged as those of an RPC, with
the route as the `procedure`.

### Node WebSockets

One handler (`socket.go`) serves both: the shell joins a terminal to a node's interactive shell or a
vm's serial console, the display a VNC client to a vm's framebuffer.

| Message | From | Holds |
| :--- | :--- | :--- |
| binary | both | the session's bytes: terminal input and output, or the RFB stream |
| text | client, shell only | the terminal's size, `{"rows": 24, "cols": 80}`, each from 1 to 65535 |
| text | server | the whole error that ended the session, right before the socket closes |

Any other text message closes the socket as a policy violation. The close code tells how the session
ended, also when the client was typing at that moment: 1000 when it ended by itself, 1013 when it could not open but may later (a vm still booting,
an unreachable Docker daemon, no answer within the opening's limit), 1008 for a request that is
refused (an unknown or stopped node, the display of a vm without one), 1011 for a fault of the backend
or a session that broke, as when its program does not read its input for `api.node_socket_timeout` after a
big paste. A client that leaves closes the session, which ends the shell and its
foreground program ([`adapters/docker`](adapters/docker.md)). `OriginPolicy` decides which pages may
open the sockets, as for every other request. The session runs under a context logger tagged with the
scenario and node, and one that cannot open is logged at `ERROR` when the backend is at fault, at `DEBUG` for a vm still
booting, whose display page asks again every moment, and at `WARN` for any other refusal.

## Boundaries

- **Configuration.** `HandlerOptions` reads `management.upload_chunk_bytes` and
  `management.max_file_bytes`; the size of a frame or a write of a file is `management.download_chunk_bytes`
  ([`[management]`](../../config-reference.md#management)). `OriginPolicy` takes
  `api.allowed_origins` ([`[api]`](../../config-reference.md#api)), and the node WebSockets
  `api.node_socket_timeout`, the limit on opening their session and on each write to it. The static site serves `paths.frontend_dist_dir`
  ([`[paths]`](../../config-reference.md#paths)).
- **Fixed bounds.** A request message is read up to the largest of 16 MiB,
  `management.upload_chunk_bytes` and `management.max_file_bytes`, plus 64 KiB. A node WebSocket takes
  and sends at most 32 KiB in one message.
- **Host resources.** None directly: every host effect goes through the orchestration services. The
  static site reads files under `paths.frontend_dist_dir`, which a browser keeps when they are named
  after their content (`/assets/`) and asks about again at every visit otherwise.
- **Security.** The API has no authentication, and its reads carry the scenario's secrets: keep
  `api.address` on loopback or a trusted network. `OriginPolicy` stops a foreign page in the operator's
  browser, not a client that reaches the port. It refuses a request whose `Host` is neither the IP
  address and port it arrived at (or `localhost`, for a loopback one) nor the host of an allowed
  origin, as when a page makes its own name resolve to this host; one whose `Origin` is neither; and
  any cross-site or same-site request without `Origin`, but for a link followed to a page of the site. A
  download is not a page, so no other site can start one. A browser tells the site of a request (`Sec-Fetch-Site`)
  only to https and loopback addresses: a download that carries neither that header nor `Origin` needs a
  `Referer` of this site or of an allowed origin, and a client that is no browser sends one of the three.
  The address is read from the connection, so it
  is right for every `api.address`. `NoStore` marks `GitHubService` answers and downloads uncacheable.

## Invariants and errors

- A request id, scenario id or node name is trimmed; an empty one is InvalidArgument, as is an
  empty snapshot name. A name `Snapshot` refuses (`session.ErrInvalidSnapshotName`) is InvalidArgument
  too, and one `RestoreSnapshot` does not find NotFound.
- An export or a commit carries no node's secret in clear unless the request asks for it.
- Every failed request is logged once: `ERROR` for Internal, Unknown, Unavailable and DataLoss,
  `WARN` for a refusal, `DEBUG` when the client went away or polled a scenario that is not running.
  A GitHub refusal is logged by its reason, never by its message.
- An error reaches the client with the host paths it names: they are what the user needs to fix a
  file, and whoever reaches the API owns the scenarios.
- `Status` of a scenario that is not running is an empty snapshot, not an error.
- `CheckScenario` sends every problem in the order the service returns it, each target kind on
  its `PROBLEM_TARGET_KIND_*` value (an unknown kind as UNSPECIFIED) and its severity on its `PROBLEM_SEVERITY_*` value; an
  unknown scenario is NotFound. `ListSnapshots` keeps the service's order (newest first), sends each date as a
  `Timestamp`, and maps errors as `Snapshot`: a scenario not running or an unknown node
  NotFound, a node that is not a vm or does not run FailedPrecondition.
- `ListNodeSignals` sends one entry per node, or the entry of the node the request names, in the
  service's order, each direction on its `SIGNAL_DIRECTION_*` value; code that does not say its
  signals is its node's `error`. A node the scenario lacks is NotFound.
- `RenderNetworkScript` takes the device configuration itself, saved or not; one a save would refuse
  is InvalidArgument, with the save's reason.
- `ConditionLink` on a link whose cable is out because one of its nodes is down, or in a phase other
  than running and paused, is FailedPrecondition; on an endpoint with no wired link, NotFound; with a
  value no link takes, InvalidArgument, naming the direction.
- A configuration edit that is refused is InvalidArgument; only a failure to save the validated
  file is Internal.

## Tests

T1 and T3 tests live beside the code in `backend/api/*_test.go`. Most drive a handler over a real
Connect client and an `httptest` server against fakes of the orchestration interfaces: error
mapping, the read limit, the request logging, the streams, the downloads and the WebSockets. The full stack (T4) is exercised by `e2e/`.
