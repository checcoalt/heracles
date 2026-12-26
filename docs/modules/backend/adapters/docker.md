# adapters/docker

## Purpose

`backend/adapters/docker` is the backend's only handle to the host's Docker daemon, through the official Go SDK (`github.com/moby/moby/client`). It sits in the adapters layer and holds no domain logic: it builds images, deploys, stops, restarts and removes node containers, manages a scenario's bridge network, runs one-shot commands and interactive shells inside a container, streams logs and metrics, and lists, prunes and removes the host's Docker resources. `domain/deployment` drives it through its `Deployer` port and builds every `ContainerSpec`; `orchestration` reaches it through narrow ports for diagnostics and the Docker Manager; `cmd/heracles` constructs the `Client` and uses it to sweep the containers and networks a crashed run of its home left behind, and to count every home's. Besides the SDK it imports only [`backend/logging`](../logging.md).


## Data model

```mermaid
classDiagram
    class Client {
        api APIClient
        stopSecs int
        +Deploy(ctx, spec) id
        +Stop, Restart, Remove(ctx, id)
        +Pause, Unpause(ctx, id)
        +RemoveByLabels(ctx, labels) count
        +RemoveNetworksByLabels(ctx, labels) count
        +LiveHomes(ctx) set
        +Build(ctx, spec)
        +EnsureImage(ctx, ref, always)
        +EnsureNetwork(ctx, name, labels) id, subnet
        +Exec(ctx, id, argv) code, output
        +OpenShell(ctx, id, argv) ShellSession
        +OpenBridge(ctx, id, user, argv) stream
        +Logs(ctx, id, follow, tail) stream
        +Inspect, Stats(ctx, id)
        +HostInventory(ctx)
        +Prune(ctx, kind)
        +RemoveResource(ctx, kind, id)
    }
    class ContainerSpec {
        Name, Hostname, Labels, Image
        Entrypoint, Cmd, Env, User
        Binds, Devices, Files
        CapAdd, CapDrop, SecurityOpt, Sysctls
        PublishedPorts, PublishAddress
        NanoCPUs, MemoryBytes, PidsLimit
        NetworkName, DNS, ExtraHosts
        +Validate() error
    }
    class ContainerFile {
        Path
        Content
        Mode
    }
    class BuildSpec {
        Tag
        ContextDir, DockerfilePath
        Dockerfile, Files
        Args
        Output
        +Validate() error
    }
    class ShellSession {
        <<interface>>
        Read, Write, Close
        +Resize(ctx, rows, cols)
    }
    class ContainerState {
        State
        Uptime
        Health
        ExitCode
        IP
    }
    class HostInventory {
        Containers, Images
        Volumes, Networks
        BuildCacheRecords
        a DiskSpace per kind
    }
    Client ..> ContainerSpec : Deploy
    ContainerSpec *-- ContainerFile
    Client ..> BuildSpec : Build
    Client ..> ShellSession : OpenShell
    Client ..> ContainerState : Inspect
    Client ..> HostInventory : HostInventory
```

| Type | Role |
| :--- | :--- |
| `Client` | Wraps the SDK client and the stop grace period (whole seconds, rounded up from the duration given to `New`). Every method logs on the logger its context carries. |
| `ContainerSpec` | One container to deploy: plain data, every field supplied by the caller. `Validate` checks names, image, user syntax, `hostPath:containerPath[:ro]` binds, `hostPath:containerPath` devices, copied file paths, non-empty list entries, non-negative limits and published ports. |
| `ContainerFile` | A file copied into a created container before it starts, owned by the container's user. |
| `BuildSpec` | One image build: either an on-disk context directory or an inline Dockerfile with extra files, never both, the build arguments passed to the daemon (`Args`, by `ARG` name), and an optional `Output` that receives each line of build output. |
| `ShellSession` | An open TTY exec: reads give terminal output, writes go to stdin, and closing it ends the shell. |
| `ContainerState`, `ContainerMetrics` | Observed snapshots of one container: lifecycle, uptime while it runs, health, exit code and IP; CPU, the host's cores and memory. |
| `Network` | A scenario's network: its id, IPv4 subnet, gateway and bridge interface. |
| `HostInventory`, `DiskSpace`, `PruneResult` | Every container, image, volume and network on the host, with its size and whether it is in use, plus the home and the scenario (and, for a container, the node) its labels name; the total and the reclaimable space of each kind; what a prune reclaimed. |
| `ResourceKind` | The kind of host resource `Prune` and `RemoveResource` act on: containers, images, build cache, volumes or networks. |

The labels `heracles.home`, `heracles.scenario`, `heracles.node` and `heracles.image` (`HomeLabel`, `ScenarioLabel`, `NodeLabel`, `ImageLabel`) mark what Heracles creates, so a later process can recognise and sweep it. A container carries `heracles.home`, `heracles.scenario` and `heracles.node`; a scenario network carries `heracles.home` and `heracles.scenario`. `heracles.home` holds the id of the Heracles instance (one per home, `deployment.HomeID`) that created the resource: several instances may share one daemon, and each sweeps only its own. Images carry only `heracles.image`: every home shares the framework images. The callers set the labels.

## Data flows

### Deploying a container

```mermaid
flowchart TD
    A["Deploy(spec)"] --> B{"spec.Validate"}
    B -- invalid --> X["return the error"]
    B -- valid --> C["EnsureImage: pull only if missing"]
    C -- fails --> X
    C --> D["ContainerCreate"]
    D -- fails --> X
    D --> E["copy Files as one tar at the root"]
    E --> F["ContainerStart"]
    E -- fails --> R["force-remove the container"]
    F -- fails --> R
    R --> X
    F --> G["return the container id"]
```

Nothing reaches the daemon for an invalid spec. A bind goes to the daemon as a mount: a host path that does not exist fails the create, and the start of a container already made, instead of becoming an empty folder. A container whose files cannot be copied, or that does not start, is removed on a context that ignores cancellation, so its name is free for the next deploy; a failed removal is joined to the start error. Published ports bind only to `PublishAddress`.

### Building an image

`Build` packs the build context into an in-memory tar and sends it to the daemon. An inline build is first written into a temporary directory, refusing any file path that would leave it. An on-disk context honours its `.dockerignore` by Docker's own rules: a pattern is anchored at the context root and takes everything under a directory it matches, `**` stands for any number of directories, `!` lets back in what an earlier line excludes, the last matching line decides, and the ignore file and the Dockerfile are always sent. Only regular files are packed; symlinks are skipped. Each line of the daemon's build output is handed to the spec's `Output`, when set, and traced with the image tag; a failed step is returned with the last 15 lines.

### Running commands and shells

```mermaid
sequenceDiagram
    participant Caller
    participant Client
    participant Daemon as Docker daemon
    Caller->>Client: Exec(ctx, id, argv)
    Client->>Daemon: ExecCreate, ExecAttach
    Daemon-->>Client: multiplexed stdout and stderr
    Note over Client: ctx ending closes the connection
    loop until the exec is not running
        Client->>Daemon: ExecInspect
    end
    Client-->>Caller: exit code, combined output
```

`Exec` keeps at most the last 64 KiB of the combined output, the part its callers read a probe's verdict from (its last lines); a longer output starts with a line `[exec output truncated: N earlier bytes dropped]`, cut on a whole UTF-8 rune. It then polls `ExecInspect` every 10 ms until the daemon has recorded the exit, because the output can end first. The hijacked connection ignores the context once attached, so `Exec` closes it itself when `ctx` ends. The context of `OpenShell` and `OpenBridge` covers only the opening: the session stays open until the caller closes it, even after that context ends.

`OpenBridge` is for byte bridges such as socat: it runs the exec without a TTY, as the given user (a name or `uid[:gid]` known in the container) or as the image's default user when it is empty. Reads give the process's stdout with its frames stripped, and end with what it wrote to stderr as their error, when it wrote any, so a complaint never mixes with the bytes. Its `Close` half-closes the connection first (`CloseWrite`); the daemon closes the process's stdin when the client's input ends, so the bridge reads EOF and exits, then the connection closes.

`OpenShell` runs the exec with a TTY. Such a process outlives its connection and Docker cannot kill an exec, so a second exec ends it:

```mermaid
sequenceDiagram
    participant Client
    participant Shell as shell exec (TTY)
    participant Hangup as hangup exec (no TTY)
    Client->>Shell: create, attach
    Client->>Client: ExecInspect until it has a process id
    Client->>Hangup: OpenBridge, naming the shell's process
    Note over Client,Shell: the session
    Client->>Hangup: Close ends its stdin
    Hangup->>Shell: SIGHUP
    Shell--xShell: ends, and the kernel hangs up its foreground program
```

The hangup exec is a `/bin/sh` that waits for the end of its stdin and then sends `SIGHUP` to the shell, what a closed terminal does: the shell and its foreground program end, bash hands the signal to its background jobs, and a program started with `nohup` or `setsid` survives. It runs in the container as the shell's own user, so the backend needs no capability over the container's processes, and it also sees the backend die or, once thawed, a container that was paused when the session closed. The daemon reports the shell's process id on the host; the one inside the container is the last on the `NSpid` line of `/proc/<pid>/status`. A shell that did not start, for example in an image without `/bin/sh`, is an error with its exit code and the daemon's words.

### Logs, state and metrics

`Logs` returns a plain stream of a container's stdout and stderr, stripped of the daemon's frame headers by a goroutine; closing the reader, the end of the copy or the end of `ctx` closes the daemon stream. `Stats` takes one daemon sample that includes the previous one, so CPU usage is a real delta, and gives the figures of `docker stats`: CPU as a percentage of one core (two full cores are 200) and memory without the inactive file cache, which the kernel can reclaim. `Inspect` gives a container's state, its uptime (zero unless it is running: the daemon keeps the start time of one that ended), address, the image reference it was created from and, while it runs, its network namespace as `/proc/<pid>/ns/net`; for a container the daemon does not have it returns the SDK's not-found error, by which `deployment.ContainerGone` tells it from a daemon that cannot answer. `SelfMounts` finds the container this process runs in from the `/etc/hostname`, `/etc/hosts` or `/etc/resolv.conf` mounts in `/proc/self/mountinfo`, and maps that container's mount destinations to host paths.

### Networks and host resources

`EnsureNetwork` adopts an existing network of the given name only when it is a bridge with an IPv4 subnet and gateway, creates a missing one with the caller's labels, and returns it as the daemon made it (`Network`): its id, its subnet, the host's address there and the name of the host's bridge interface, `br-` and the first 12 characters of the id. The bridge is created with `com.docker.network.bridge.enable_icc=false`, so Docker drops every packet between two of its containers from the moment each one starts; an adopted network keeps the options and the labels it has. `RemoveByLabels` and `RemoveNetworksByLabels` remove every resource carrying all the given labels (an empty value matches any value: the daemon ANDs repeated `label` filter terms), continue past failures and return the count with the first error. `LiveHomes` lists the containers and networks carrying `heracles.home` and returns the homes they name. 

`HostInventory` combines one `DiskUsage` call with the network list. Each container and network names the home of its `heracles.home` label and the scenario of its `heracles.scenario` label, and a container the node of its `heracles.node` label, each empty without the label; an image is Heracles' when it carries `heracles.image`. A volume names no owner: Heracles creates none by name, only the anonymous ones its images declare. The totals are the daemon's, which counts a layer several images share once; only the containers' reclaimable space is summed here, because `Prune` keeps the stopped containers of scenarios.

"In use" is what makes the daemon refuse a removal, and the same on the listing, in a removal and in a prune: an image or a volume is in use when a container, running or stopped, has it; a network only when a live container (running, paused or restarting) is attached, since a stopped one holds no endpoint. The network list names no container, so its use is read from the containers' side.

`Prune` removes, across the whole host and whoever made them, the stopped containers, the networks no live container is attached to, the images or volumes no container uses, or the unused build cache. It leaves out every container and network that carries `heracles.home`, with the daemon's own `label!` filter, so there is no moment between a look and a removal: a scenario keeps the containers of its stopped nodes, which a restart starts again, and its network from the moment it is created, before any container joins it. What a crashed run left is the startup sweep's to remove, not a prune's.

`RemoveResource` removes one resource, and one already gone counts as removed for every kind. A container goes in any state. Any removal of a container takes its anonymous volumes along, since nothing would ever mount them again; named volumes stay. An image goes with all its tags and with the untagged parents only it needs. The daemon removes an image with several tags only when forced, and force would also take one a stopped container uses, so `RemoveResource` forces only when it finds no container of that image.

### Telling an unreachable daemon from a refusal

`DaemonUnreachable(err)` reports whether an error of any `Client` method means the daemon could not be reached at all. It is the SDK's own classification (`client.IsErrConnectionFailed`), which survives the adapter's `%w` wrapping:

| Failure | Unreachable |
| :--- | :--- |
| The socket does not exist | yes |
| The socket exists and nobody listens on it, or a TCP host refuses the connection | yes |
| The socket's permissions keep this process out | yes |
| The daemon's host does not resolve, or does not answer the connection in time | yes |
| The daemon's TLS setup rejects the client | yes |
| The daemon answered with an error (not found, conflict, a 500) | no |
| The daemon accepted the request and never answered: the call ends with the caller's context error | no |

Apart from the rollback of a failed `Deploy`, the adapter sets no deadline of its own, so a daemon that hangs behind a connected socket shows up as the caller's cancellation or deadline, never as unreachable.

`Refused(err)` reports whether the daemon answered that it will not do what was asked in the resource's present state: a conflict (an image or a volume in use, a prune while another one runs) or a forbidden request (a network in use, one of the daemon's own networks).

## Boundaries

```mermaid
flowchart LR
    subgraph callers["Callers"]
        DEP["domain/deployment"]
        ORC["orchestration"]
        CMD["cmd/heracles"]
    end
    subgraph adapter["adapters/docker"]
        CL["Client"]
    end
    subgraph host["Host"]
        D["Docker daemon"]
        P["/proc/self/mountinfo, /proc/PID/status"]
        T["temporary build directories"]
    end
    DEP --> CL
    ORC --> CL
    CMD --> CL
    CL -->|"SDK, DOCKER_HOST"| D
    CL --> P
    CL --> T
```

- **Configuration.** The package reads no configuration itself. `cmd/heracles` passes `deployment.stop_timeout` to `New`; `domain/deployment` fills `PublishAddress` from `deployment.published_port_address` and the `always` flag of `EnsureImage` from `deployment.pull_always` (see [`[deployment]`](../../../config-reference.md#deployment)). The daemon address comes from the standard Docker environment (`DOCKER_HOST` and related variables).
- **Host resources.** Containers, images, networks and volumes on the daemon; one temporary directory per inline build, removed afterwards; `/proc/self/mountinfo`, and the `/proc/<pid>/status` of the shells it opens.
- **Logging.** Each operation is traced at `TRACE` on the logger the context carries (see [logging](../logging.md)), a started container, a created network and each build output line included. The deploy progress shown to the user comes from the callers: build output through `BuildSpec.Output`, the rest from [deployment](../domain/deployment.md). Failures are returned, never logged here.

## Invariants and errors

- An invalid `ContainerSpec` or `BuildSpec` never reaches the daemon.
- `Deploy` leaves no container behind on failure, unless the rollback removal itself fails, which is reported with the original error. The removal goes on after the caller's context has ended, for at most the stop grace period, so a daemon that hangs does not hold the caller.
- `Stop`, `Remove`, `RemoveNetwork` and `RemoveResource` treat a resource already gone as done, so a repeated teardown converges.
- A `Wait` cancelled by its caller returns the context's cause, not a daemon error.
- `Pause` freezes a container through its cgroup freezer and `Unpause` thaws it. A frozen container keeps its network namespace and still counts as running, so a `Wait` on it does not return. `Stop` and `Remove` work on a frozen container: the daemon thaws it once the signal is queued.
- An existing network is adopted only if it is a bridge with an IPv4 subnet and gateway.
- `CopyFrom` returns guest-controlled tar content: callers must extract it as untrusted.
- `Exec` holds and returns at most 64 KiB of a command's output, whatever the guest prints.
- Every daemon error is wrapped with the operation and the container, image or network it concerned.

## Tests

T1 tests cover the pure helpers (`spec_test.go`, `buildcontext_test.go`, `files_test.go`, `state_test.go`, `stats_test.go`, `network_test.go`, `host_test.go`, `selfmounts_test.go`). T2 tests in `client_fake_test.go` run every `Client` method against `fakeAPI`, the scripted daemon in `fake_test.go`. `unreachable_test.go` (T2) checks `DaemonUnreachable` on the errors the real SDK client returns with no daemon behind it (a missing socket, a socket nobody listens on, a refused TCP connection, a socket this process may not open), on a server that answers 500 and on one that never answers, and through each Docker Manager call, and `Refused` on the statuses 409 and 403 the daemon answers. A T4 test against a real daemon, `client_integration_test.go`, sits behind the `integration` build tag and removes its container in a `defer`.
