# cmd/heracles

## Purpose

`backend/cmd/heracles` is the backend's composition root and the `heracles` binary. It is the only package that builds the concrete host adapters (Docker, netlink, nftables, dot11, SocketCAN, packet capture, host probe) and injects them downward. It takes the home for itself and loads the configuration through [config](../config.md), checks the host with [diagnostics](../orchestration/diagnostics.md), wires the [orchestration](../orchestration.md) services, mounts the [api](../api.md) handlers of the [proto](../../proto.md) contract on one HTTP server, and serves until SIGINT or SIGTERM. Then it tears down every running scenario. Nothing calls it. Its startup output follows [CLI output conventions](../../../cli-output.md); once the configuration is loaded, its operational lines go through [logging](../logging.md).

The working directory is the framework root: the checkout, or the container's `WORKDIR`. Its `config.toml` holds the defaults of the keys the home's lacks.

## Data model

```mermaid
classDiagram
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
        diag diagnostics.Service
        hostUsage hostusage.Service
        modelProxy Handler
        +Close()
    }
    class gitHubIntegration {
        auth githubauth.Service
        repos Repositories
        gitHTTP http.Client
    }
    class gitOpener {
        http http.Client
        +Open, Init, Inspect, ListPaths, Replicate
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
        +url() string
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
| `hostAdapters` | The host adapters, built once; `ports` hands them to the orchestrator as `orchestration.Adapters`, `Close` releases the Docker client. |
| `services` | The orchestration services the API serves. `modelProxy` is nil unless enabled. `Close` ends the GitHub sessions and their workers. |
| `gitHubIntegration` | The GitHub authorization service; the GitHub clients exist only when the integration is ready. |
| `gitOpener`, `gitRemote` | The [gitstore](../adapters/gitstore.md) adapter as the `domain/vcs` `Opener`: the one place where the adapter's store becomes the domain's `Store` and `Reader`. |
| `streamScope` | The stream lifetime: a Connect interceptor and a wrapper of the WebSockets and the downloads that end every stream when shutdown starts, while unary calls keep their request context. |
| `listening` | The API server, and the model proxy's when enabled, with their listeners already bound. `url` is where a browser on the host reaches the API; `Close` stops them at once. |
| `printedError` | A stage's error, already printed as its `[FAIL]` line. |
| `usageError` | A refused command line; `finish` exits 2 for it. |

The function-level reference is generated from the package's doc comments.

## Data flows

### Startup

```mermaid
flowchart TD
    F[checkArgs] -->|"-h"| H["usage, exit 0"]
    F -->|"any other argument"| U["finish: exit 2"]
    F --> B["banner, [WARN] if root"]
    B --> L["stage: Loading configuration (home lock, .env, config.toml)"]
    L --> W["stage: Wiring host adapters"]
    W --> V["stage: Verifying environment (checks, then the nftables probe)"]
    V --> S["stage: Starting control plane (services, then listeners)"]
    S --> G["GitHub integration line"]
    G --> R["reconcile stale state"]
    R --> A["announce the URL in the home's lock file"]
    A --> SV[serve]
    L & W & V & S -->|"[FAIL] printed"| X["finish: exit 1"]
    R -->|error| X
```

`run` walks the stages in a fixed order; each one goes through `stage`, which opens it with the step marker and closes it with `[OK]` or `[FAIL]`. "Loading configuration" first locks the home, so a second start on the same home stops here, naming it, before it touches anything; the lock is given up last, when the process ends. It then applies the home's `.env` and opens its `config.toml` over the framework root's, creating the home on the first run; the scenarios and VM directories it names are then created when they are missing and their parent exists, with a `[WARN]` for one that cannot be. "Verifying environment" prints every diagnostics check, with the remedy of each that found something, and fails on a check in error, without which no scenario could be deployed; a warning leaves the startup going. It ends with the nftables probe, so a host that cannot filter egress fails startup instead of deploying unfiltered; a missing capability is found by the checks before it, which print the grant to add. "Starting control plane" builds the services (below) and binds every listener; its `[OK]` line names the API's URL, so it prints only once the port is held, and a failure there closes the services it built. Before serving, the containers and scenario networks a previous run of this home labelled, and this home's firewall table, are removed: a container sweep that fails stops startup, the other two only warn. Last, the URL is written in the home's `heracles.lock`, where the image's health check and `scripts/docker-run.sh` read it.

### Several instances on one host

Each instance has a home id, `deployment.HomeID` of its scenarios directory (8 hex digits, see [deployment](../domain/deployment.md)); `buildAdapters` computes it once, names the nftables table after it and passes it to the sweep, and the orchestrator derives the same id from the same configuration for every deploy. The startup sweep (`reconcileStaleState`) is per home, so instances of different homes on one host (two `HERACLES_HOME`s, or the e2e suite's backend next to a developer's) never destroy each other's scenarios:

| Step | Removes | On failure |
| :--- | :--- | :--- |
| Containers | every container labelled `heracles.home=<this home>` | startup fails |
| Networks | every network labelled `heracles.home=<this home>` | warning |
| Live homes | nothing: lists the homes that own a container or a network (`LiveHomes`) | warning; the next step keeps every other home's table |
| Firewall tables | `heracles-<this home>`, and the table of each home that owns no container or network, in every family (`DropStale`) | warning |

Rules on subnets no live network holds any more would filter whichever new network the daemon hands those subnets to, so another home's table is dropped as soon as its home owns no container or network on the host.

### Wiring the services

`buildServices` creates one source coordinator, shared by every surface so per-scenario work never interleaves. Building it reads the protocol library, and a missing or invalid one fails the startup. It then builds, in order: the orchestrator over the host ports, the GitHub integration, version control (installed in the orchestrator, which records each deploy's source provenance through it), the tutorial catalog, the management library (which reads the vm library's free space through the host probe), and the [model proxy](../orchestration/observer/modelproxy.md) when `observer.model_proxy.enabled`. `newServerHandler` mounts every Connect service with `api.HandlerOptions` plus the `streamScope` interceptor, the shell and display WebSockets and the downloads wrapped by the same scope and the static frontend on one mux. The origin policy wraps the mux, so it judges every request, with or without the GitHub integration.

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
    Srv->>GH: services.Close, within api.shutdown_timeout
    Srv->>HTTP: Shutdown of the API, unary requests drain within api.shutdown_timeout
    Srv-->>Run: error or nil
    Run->>Run: stop signal capture
    Run->>Orch: Shutdown within orchestration.teardown_timeout
    Run->>HTTP: Close of the model proxy
    Run->>Run: close Docker client, give up the home
```

The listeners are bound in the startup stage, so an address in use is a startup error. The API server speaks HTTP/1.1 and unencrypted HTTP/2, so gRPC clients such as the Python SDK reach the same handlers; the model proxy, when enabled, runs its own server with read and idle timeouts. When shutdown starts, `serve` ends the stream scope first: every server stream (events, logs, build and deploy progress), every download and every node WebSocket sees its context cancelled, as a client disconnect would (a deployed scenario runs on its own context and is left to the teardown), so a Ctrl-C with only streams open exits at once. Unary requests keep their own context and drain, so an in-flight commit or import finishes within `api.shutdown_timeout`. The GitHub sessions end before that drain, since a sign-in may be waiting for GitHub's answer. The model proxy goes on serving: the actors of the running scenarios still call it, so a model call in flight does not hold the stop. It closes once the teardown has removed its callers. The [orchestration](../orchestration.md) root refuses a deploy that arrives once its `Shutdown` has started, so no scenario is registered behind the teardown. After the API stops, the signal capture is released, so a second signal during the teardown kills the process. The teardown runs on a context that keeps the startup logger but not the signal's cancellation.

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
        svcs["management, vcs, diagnostics, hostusage, githubauth, modelproxy"]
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

**Arguments.** None but `-h`, which prints the usage; any other is refused.

**Environment.** `HERACLES_HOME` overrides the home (`~/.heracles`). `NO_COLOR` turns the startup colors off. The `.env` in the home sets each `KEY=VALUE` (optionally `export`-prefixed, the value optionally quoted) not already in the environment, so variables survive `sudo`'s reset. The Docker client reads the standard Docker variables (`DOCKER_HOST`, ...); with `github.use_environment_proxy`, the GitHub clients follow the standard proxy variables.

**Configuration.** The [configuration reference](../../../config-reference.md) describes every key. The binary reads `[logging]` for the root logger, `[api]` (`address`, `read_header_timeout`, `idle_timeout`, `shutdown_timeout`, `allowed_origins`), `[observer.model_proxy]` (`enabled`, `listen` and its timeouts and limits), `orchestration.teardown_timeout`, `deployment.stop_timeout`, `ethernet.netem_limit`, `[wireless]`, `[diagnostics]`, `[hardware]`, `[paths]`, `host_usage.sample_window`, `[github]` and `management.download_chunk_bytes`; the services it builds read the rest.

**Host resources.** The TCP listeners of the API and the model proxy; the Docker daemon (containers and networks a previous run of this home labelled); the host's nftables ruleset (probed at startup, the tables of this home and of gone homes dropped); the home directory (its `heracles.lock`, held while the process runs, and its `config.toml`, created on the first run); the process environment (set from `.env`).

**Exit codes.** 0 after `-h` or a clean shutdown; 2 for a refused command line (any argument but `-h`); 1 on any other error. An error is printed once, on standard output like the stages: a stage's error is its `[FAIL]` line, any other one (a usage error, a stale container sweep, a serve or teardown failure) is printed as one `[FAIL]` line by `finish`, with each further line of a joined error as a continuation line.

## Invariants and errors

- One process at a time serves a home, and nothing in a home is read or written before it is taken.
- No request is served before the environment is verified, the services are built and the previous run's containers are removed.
- The host adapters and the GitHub clients are built only here, once per process.
- Work no request drives (diagnostics, the sweep, the teardown) runs under a context carrying the `cmd/heracles` logger; the adapters log on the logger their context carries.
- Shutdown order: streams ended, GitHub sessions ended, unary requests drained, scenarios torn down, model proxy closed, Docker client closed, home given up.
- A deploy that reaches the orchestrator after its `Shutdown` started is refused, never left running.
- A startup that fails after the services exist shuts the GitHub service down and releases the listeners.
- A teardown error is joined with a serve error, never dropped.
- A malformed `.env` fails startup naming its file and line, never the line's content.
- Startup output is ASCII and follows the CLI conventions; colors only on a terminal without `NO_COLOR`.

## Tests

T1 tests sit next to each file (`startup_test.go`, `preflight_test.go`, `banner_test.go`, `dotenv_test.go`, `services_test.go`, `server_test.go`, `github_test.go`); `services_test.go` runs the startup sweep on a fake daemon holding this home's and another home's containers and networks, and checks only this home's go and the live homes reach `DropStale`. T3 tests drive the real handler chain over HTTP: gRPC over unencrypted HTTP/2, the origin policy on real routes, shutdown ending an open stream at once while a unary request drains and the model proxy goes on answering, and `remote_test.go`'s whole GitHub remote flow against an in-process Git server. `main.go`, whose `run` needs Docker and netfilter beyond the configuration stages, is excluded from coverage (`go_coverage_exclude`, see [Quality gate](../../../quality.md)); it holds only wiring, and the pure helpers live in measured files.
