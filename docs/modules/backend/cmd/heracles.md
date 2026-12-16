# cmd/heracles

## Purpose

`backend/cmd/heracles` is the backend's composition root and the `heracles` binary. It is the only package that builds the concrete host adapters (Docker, netlink, nftables, dot11, SocketCAN, packet capture, host probe) and injects them downward. It loads the configuration through [config](../config.md), checks the host with [diagnostics](../orchestration/diagnostics.md), wires the [orchestration](../orchestration.md) services, mounts the [api](../api.md) handlers of the [proto](../../proto.md) contract on one HTTP server, and serves until SIGINT or SIGTERM. Then it tears down every running scenario. Nothing calls it. Its startup output follows [CLI output conventions](../../../cli-output.md); once the configuration is loaded, its operational lines go through [logging](../logging.md).

The working directory is the framework root: the checkout, or the container's `WORKDIR`. Its `config.toml` seeds or migrates the operator's configuration.

## Data model

```mermaid
classDiagram
    class options {
        configPath string
        migrate bool
    }
    class hostAdapters {
        deployer docker.Client
        linker netlink.Client
        probe host.Probe
        radio dot11.Client
        canMedium socketcan.Client
        egress deployment.HostBoundary
        capture packetcap.Client
        +ports() orchestration.Adapters
        +Close()
    }
    class services {
        orch Orchestrator
        library management.Library
        vcs vcs.Service
        editing editing.Service
        diag diagnostics.Service
        hostUsage hostusage.Service
        modelProxy Handler
        +Close()
    }
    class gitHubIntegration {
        auth githubauth.Service
        policy api.OriginPolicy
        repos Repositories
        gitHTTP http.Client
        origins list
    }
    class gitOpener {
        http http.Client
        +Open, Init, Inspect, OpenSource, Replicate
        +Remote(url, token) Remote
    }
    class streamScope {
        ctx context.Context
        +End()
        +WrapStreamingHandler()
        +Wrap(http.Handler)
    }
    class listening {
        servers list
        listeners list
        +address() string
        +Close()
    }
    class printedError {
        error
    }
    class usageError {
        error
    }
    services --> gitHubIntegration
    listening ..> streamScope : handlers bound to
    services ..> gitOpener : version control and sources
    hostAdapters ..> services : ports
```

| Type | Role |
| :--- | :--- |
| `options` | The two command-line flags. |
| `hostAdapters` | The host adapters, built once; `ports` hands them to the orchestrator as `orchestration.Adapters`, `Close` releases the Docker client. |
| `services` | The orchestration services the API serves. `modelProxy` is nil unless enabled. `Close` stops the management library's background work. |
| `gitHubIntegration` | The GitHub authorization service; the GitHub clients and the browser exposure policy exist only when the integration is ready. |
| `gitOpener`, `gitRemote` | The [gitstore](../adapters/gitstore.md) adapter as the `domain/vcs` `Opener`: the one place where the adapter's store becomes the domain's `Store` and `Reader`. |
| `streamScope` | The stream lifetime: a Connect interceptor and a WebSocket wrapper that end every stream when shutdown starts, while unary calls keep their request context. |
| `listening` | The API server, and the model proxy's when enabled, with their listeners already bound. |
| `printedError` | A stage's error, already printed as its `[FAIL]` line. |
| `usageError` | A refused command line; `finish` exits 2 for it. |

The function-level reference is generated from the package's doc comments.

## Data flows

### Startup

```mermaid
flowchart TD
    F[parseFlags] -->|"-h"| H["usage, exit 0"]
    F -->|error| U["finish: exit 2"]
    F --> B["banner, [WARN] if root"]
    B --> P["stage: Preparing configuration"]
    P --> L["stage: Loading configuration (.env, then config.toml)"]
    L --> W["stage: Wiring host adapters (nftables probe)"]
    W --> V["stage: Verifying environment"]
    V --> S["stage: Starting control plane (services, then listeners)"]
    S --> G["GitHub integration line"]
    G --> R["reconcile stale state"]
    R --> SV[serve]
    P & L & W & V & S -->|"[FAIL] printed"| X["finish: exit 1"]
    R -->|error| X
```

`run` walks the stages in a fixed order; each one goes through `stage`, which opens it with the step marker and closes it with `[OK]` or `[FAIL]`. "Preparing configuration" resolves the file: `-config` is used as given (migrated only with `-migrate-config`), otherwise the home's `config.toml` is created or migrated from the framework root's. "Loading configuration" first applies the `.env` next to the file, then loads and validates; an explicit file that lacks required keys gets an error naming them and the `-migrate-config` command. "Wiring host adapters" ends with the nftables probe, so a host that cannot filter egress fails startup instead of deploying unfiltered. "Verifying environment" prints every diagnostics check and fails only on a `GroupCore` check in error; other warnings gate the node kinds that need them. "Starting control plane" builds the services (below) and binds every listener; its `[OK]` line names the bound address, so it prints only once the port is held, and a failure there closes the services it built. Before serving, the containers and scenario networks a previous run of this home labelled, and this home's firewall table, are removed: a container sweep that fails stops startup, the other two only warn.

### Several instances on one host

Each instance has a home id, `deployment.HomeID` of its scenarios directory (8 hex digits, see [deployment](../domain/deployment.md)); `buildAdapters` computes it once, names the nftables table after it and passes it to the sweep, and the orchestrator derives the same id from the same configuration for every deploy. The startup sweep (`reconcileStaleState`) is per home, so instances of different homes on one host (two `HERACLES_HOME`s, or the e2e suite's backend next to a developer's) never destroy each other's scenarios:

| Step | Removes | On failure |
| :--- | :--- | :--- |
| Containers | every container labelled `heracles.home=<this home>` | startup fails |
| Networks | every network labelled `heracles.network` and `heracles.home=<this home>` | warning |
| Own firewall table | `heracles-<this home>` in every family (`Reset`) | warning |
| Census | nothing: counts every home's containers and networks (`HomeCensus`) | warning; the next two steps are skipped |
| Legacy resources | nothing: one warning counts the Heracles containers and networks without a home label, with how to remove them | none |
| Stale firewall tables | each other home's table, legacy `heracles` included, that still holds a Heracles rule while its home owns no container or network (`DropStale`) | warning |

Legacy resources come from a binary older than the home label. Whether such a binary still runs and owns them cannot be known, so no instance removes them on its own: the warning names the count, and the operator removes them on the Docker page (Heracles resources of no home) or with `docker rm -f` and `docker network rm` once no older instance runs. Their firewall table is a different matter: rules on subnets no live network holds any more would filter whichever new network the daemon hands those subnets to, so a legacy or other-home table is dropped as soon as its home owns no container or network on the host.

### Wiring the services

`buildServices` creates one source coordinator, shared by every surface so per-scenario work never interleaves. It then builds, in order: the orchestrator over the host ports, the GitHub integration, the editing sessions, version control (installed in the orchestrator, which records each deploy's source provenance through it), the tutorial catalog, the management library (which reads the vm library's free space through the host probe), and the [model proxy](../orchestration/observer/modelproxy.md) when `observer.model_proxy.enabled`. `newServerHandler` mounts every Connect service with `api.HandlerOptions` plus the `streamScope` interceptor, the shell and display WebSockets wrapped by the same scope and the static frontend on one mux. CORS wraps the mux; while the GitHub integration is ready, the origin policy wraps both, so it judges every request, preflights included.

### Serving and shutdown

```mermaid
sequenceDiagram
    participant OS as signal
    participant Run as run
    participant Srv as serve
    participant GH as githubauth.Service
    participant HTTP as http.Server
    participant Orch as Orchestrator
    Run->>Srv: serve(ctx)
    Srv->>HTTP: Serve on the bound listeners
    OS-->>Srv: SIGINT or SIGTERM ends ctx
    Srv->>Srv: streamScope.End ends every stream and WebSocket
    Srv->>GH: Shutdown
    Srv->>HTTP: Shutdown, unary requests drain within api.shutdown_timeout
    Srv-->>Run: error or nil
    Run->>Run: stop signal capture
    Run->>Orch: Shutdown within orchestration.teardown_timeout
    Run->>Run: close library, then Docker client
```

The listeners are bound in the startup stage, so an address in use is a startup error. The API server speaks HTTP/1.1 and unencrypted HTTP/2, so gRPC clients such as the Python SDK reach the same handlers; the model proxy, when enabled, runs its own server with read and idle timeouts and no CORS. When shutdown starts, `serve` ends the stream scope first: every server stream (events, logs, build and deploy progress, downloads and exports) and every node WebSocket sees its context cancelled, as a client disconnect would (a deployed scenario runs on its own context and is left to the teardown), so a Ctrl-C with only streams open exits at once. Unary requests keep their own context and drain, so an in-flight commit or import finishes within `api.shutdown_timeout`. The model proxy has no streams in the scope: its requests drain within the same deadline. The [orchestration](../orchestration.md) root refuses a deploy that arrives once its `Shutdown` has started, so no scenario is registered behind the teardown. After the servers stop, the signal capture is released, so a second signal during the teardown kills the process. The teardown runs on a context that keeps the startup logger but not the signal's cancellation.

## Boundaries

```mermaid
flowchart LR
    subgraph cmd["cmd/heracles"]
        run[run]
    end
    subgraph adapters[adapters]
        docker
        netlink
        nftables
        others["dot11, socketcan, packetcap, host"]
        gitstore
        github
    end
    subgraph orchestration[orchestration]
        orch[Orchestrator]
        svcs["management, vcs, editing, diagnostics, hostusage, githubauth, modelproxy"]
    end
    subgraph api[api]
        handlers["Connect and WebSocket handlers"]
    end
    run --> adapters
    run --> orchestration
    run --> handlers
    handlers --> orchestration
    orchestration --> adapters
```

**Flags.** `-config path` names an explicit `config.toml`. `-migrate-config`, only with `-config`, adds the keys the file lacks from the framework root's `config.toml`, keeping a backup. `-h` prints the usage. Positional arguments are refused.

**Environment.** `HERACLES_HOME` overrides the home (`~/.heracles`). `NO_COLOR` turns the startup colors off. The `.env` next to the configuration sets each `KEY=VALUE` (optionally `export`-prefixed, the value optionally quoted) not already in the environment, so variables survive `sudo`'s reset. The Docker client reads the standard Docker variables (`DOCKER_HOST`, ...); with `github.use_environment_proxy`, the GitHub clients follow the standard proxy variables.

**Configuration.** The [configuration reference](../../../config-reference.md) describes every key. The binary reads `[logging]` for the root logger, `[api]` (`address`, `read_header_timeout`, `idle_timeout`, `shutdown_timeout`, `cors_origin`, `allowed_origins`), `[observer.model_proxy]` (`enabled`, `listen` and its timeouts and limits), `orchestration.teardown_timeout`, `deployment.stop_timeout`, `ethernet.netem_limit`, `[wireless]`, `[diagnostics]`, `[hardware]`, `[paths]`, `host_usage.sample_window`, `[github]` and `management.export_chunk_bytes`; the services it builds read the rest.

**Host resources.** The TCP listeners of the API and the model proxy; the Docker daemon (containers and networks a previous run of this home labelled); the host's nftables ruleset (probed at startup, this home's table reset, gone homes' tables dropped); the home directory (created or migrated `config.toml`, with a backup); the process environment (set from `.env`).

**Exit codes.** 0 after `-h` or a clean shutdown; 2 for a refused command line (an unknown flag, a positional argument, `-migrate-config` without `-config`); 1 on any other error. An error is printed once, on standard output like the stages: a stage's error is its `[FAIL]` line, any other one (a usage error, a stale container sweep, a serve or teardown failure) is printed as one `[FAIL]` line by `finish`, with each further line of a joined error as a continuation line.

## Invariants and errors

- No request is served before the environment is verified, the services are built and the previous run's containers are removed.
- The host adapters and the GitHub clients are built only here, once per process.
- Work no request drives (diagnostics, the sweep, the teardown) runs under a context carrying the `cmd/heracles` logger; the adapters log on the logger their context carries.
- Shutdown order: streams ended, GitHub sessions ended, unary requests drained, scenarios torn down, library closed, Docker client closed.
- A deploy that reaches the orchestrator after its `Shutdown` started is refused, never left running.
- A startup that fails after the services exist shuts the GitHub service and the library down and releases the listeners.
- A teardown error is joined with a serve error, never dropped.
- A malformed `.env` fails startup naming its file and line, never the line's content.
- Startup output is ASCII and follows the CLI conventions; colors only on a terminal without `NO_COLOR`.

## Tests

T1 tests sit next to each file (`startup_test.go`, `preflight_test.go`, `banner_test.go`, `dotenv_test.go`, `services_test.go`, `server_test.go`, `github_test.go`); `services_test.go` runs the startup sweep on a fake daemon holding this home's, another home's and legacy containers and networks, and checks only this home's go, one warning counts the legacy ones and the live homes reach `DropStale`. T3 tests drive the real handler chain over HTTP: gRPC over unencrypted HTTP/2, the origin policy on real routes, shutdown ending an open stream at once while a unary request drains, and `remote_test.go`'s whole GitHub remote flow against an in-process Git server. `main.go`, whose `run` needs Docker and netfilter beyond the configuration stages, is excluded from coverage (`go_coverage_exclude`, see [Quality gate](../../../quality.md)); it holds only wiring, and the pure helpers live in measured files.
