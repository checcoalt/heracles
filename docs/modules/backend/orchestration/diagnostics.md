# orchestration/diagnostics

## Purpose

`backend/orchestration/diagnostics` answers whether this host can run Heracles scenarios, and which node kinds it can run. It is an orchestration service that acts on the host, not on a scenario. It runs fourteen readiness checks and returns one `Result` per check. Two callers use it: `cmd/heracles` runs every check at startup and refuses to start on an error, and the API's `DiagnosticsService` (`api/diagnostics_handler.go`) serves `RunAll` to the GUI. The service does no host I/O itself. It reads the host through three ports that `cmd/heracles` injects: `DockerProbe`, implemented by the [docker adapter](../adapters/docker.md); `DeviceProbe`, implemented by [domain/deployment](../domain/deployment.md), which asks the Docker daemon about a device; and `HostProbe`, implemented by the [host adapter](../adapters/host.md). It takes the KVM and tun device paths from `domain/deployment`, and the rule on which ports the host keeps from the [hardware medium](../domain/medium/hardware.md).

## Data model

```mermaid
classDiagram
    class Service {
        -cfg Config
        -checks list of check
        -kvmMissing
        +RunAll(ctx) list of Result
        +KVMUsable() bool
    }
    class check {
        id
        label
        scope
        run(ctx) outcome
    }
    class outcome {
        status
        detail
        fixHint
    }
    class Result {
        +ID string
        +Label string
        +Status Status
        +Detail string
        +FixHint string
        +Scope string
    }
    class DockerProbe {
        <<interface>>
        ServerInfo, ImageExists, SelfMounts
    }
    class DeviceProbe {
        <<interface>>
        Present, Group
    }
    class HostProbe {
        <<interface>>
        capabilities, storage, modules, ports, clock, routes
    }
    Service *-- check
    Service --> DockerProbe
    Service --> DeviceProbe
    Service --> HostProbe
    check ..> outcome : run returns
    check ..> Result : result builds
```

| Type | Role |
| :--- | :--- |
| `Service` | Holds the `Config`, the probes, the checks in a fixed order and the last verdict of the `kvm` check. |
| `check` | One registered check: the fixed part of its `Result` (`id`, `label`, `scope`) and the function that decides the rest. |
| `outcome` | What a check decides: status, detail and fix hint. `failed` builds one from a list of `problem`s, each a text with a remedy of its own. |
| `Result` | What callers see: the registered fields joined with the outcome. |
| `Status` | What the outcome blocks. `error`: no scenario deploys. `warning`: the scenarios the scope names cannot start or, with no scope, scenarios run but something is wrong. `info`: nothing, such as a fact that could not be verified. `ok`: nothing, the prerequisite is there. |
| `Config` | Image tags, the API address, the scenario and VM directories, the simulated-radio module, the hardware inventory, the free-space threshold and the budget of a check, all from `config.toml`. |
| `DockerProbe`, `DeviceProbe`, `HostProbe` | The ports to the Docker daemon, to the devices it opens for the nodes, and to the host's facts. Every method takes a `ctx`. |

The checks, in the order `RunAll` returns them:

| ID | Scope | Error | Warning |
| :--- | :--- | :--- | :--- |
| `docker` | | daemon not answering or permission denied; rootless daemon | user-namespace remap |
| `net_admin` | | a link capability not effective, or the mask unreadable | |
| `storage` | | the scenarios directory missing or not writable | |
| `disk_space` | | | free space below `min_free_bytes`, or unreadable |
| `home_path` | | in a container, the scenarios directory not mounted at the same path the daemon sees | mounts not inspectable |
| `network_modules` | | a module the kernel lacks | module tree unreadable |
| `clock` | | | clock not synchronized, or unreadable |
| `vm_storage` | vm nodes | | the VM image library missing, not writable or, in a container, not at the path the daemon sees |
| `tun` | vm nodes | | no `/dev/net/tun` where the Docker daemon runs |
| `kvm` | KVM-accelerated vm nodes | | no `/dev/kvm` where the Docker daemon runs |
| `can` | can scenarios | | a CAN module missing or unreadable |
| `wireless` | wifi scenarios | | hwsim module missing, unreadable or already loaded; a program missing; `CAP_SYS_MODULE` not permitted |
| `hardware` | hardware nodes | | a declared entry the deploy would refuse, or that could not be checked |
| `images` | | | an image not inspectable |

`tun`, `kvm` and `hardware` report `info` while a device is not verified, and `hardware` when nothing is declared. `images` reports `info` whether the images are present or absent, because the deployer builds the missing ones.

## Data flows

### Running the checks

```mermaid
sequenceDiagram
    participant C as caller
    participant S as Service
    participant K as check
    participant P as a probe
    C->>S: RunAll(ctx)
    par one goroutine per check
        S->>K: result(ctx, check_timeout)
        K->>P: probe calls with ctx
        P-->>K: facts or errors
        K-->>S: Result
    end
    S-->>C: results in registration order
```

`RunAll` starts every check in its own goroutine and waits for all of them. Each goroutine writes its own slot, so the results come back in registration order whatever the completion order. Each check runs within `check_timeout`: a daemon that accepts a request and never answers costs its own check that budget, and the check reports it. `KVMUsable` answers from the last run of the `kvm` check that could tell, at startup or from the GUI, and starts no container; before there is one it is true, so a device not verified yet is not denied. The management library reports it with the VM image listing. A probe error never fails a call: it becomes the `Result`'s status and detail.

### Check texts

Labels, details, fix hints and scopes are plain ASCII: the GUI and the startup preflight print them as they come. A sentence joins two clauses with a colon, a comma or a full stop, never with a typographic dash; the test helper `runCases` fails on any non-ASCII character in a result.

### Telling "absent" from "could not check"

A module, port or device that cannot be read is never reported as missing, because that would point the operator at a remedy for another problem: the text says "could not check", with the probe's error, and carries its own remedy, if there is one. For the network modules, a missing module is an error while an unreadable module tree is only a warning, since a module built into the kernel may be present unseen.

### Devices

```mermaid
flowchart TD
    I{"image that uses the device present?"} -->|"no, or unreadable"| NV["info: not verified"]
    I -->|yes| C["one-shot container maps the device"]
    C -->|"stat finds it"| OK[ok]
    C -->|"the daemon refuses it, or stat fails"| W["warning, with the error"]
    C -->|"budget of the check over"| NV
```

The Docker daemon hands a node its devices, and its `/dev` may differ from this process's, for example when the control plane runs in a container. So `tun` and `kvm` look for their device from a one-shot container of the `qemu-runner` image, and `hardware` reads the group of each declared device from one of the `node-runner` image, as a deploy does. No check opens a device: an open could reset the board behind a serial line, and on a host with nested virtualization it could disturb the hypervisor. A device that is present may therefore still not work: a vm node then fails at its deploy. Until the first deploy builds the image there is no container to look from, and the device is reported as not verified, as it is when the check runs out of time; `hardware` names those devices beside the ones with a problem. Without `/dev/net/tun` no vm node starts; without `/dev/kvm` one with `accel: emulated` still does. QEMU, OVMF and dnsmasq are never looked for on the host, because they live in the `qemu-runner` image.

### Capabilities

`net_admin` reads the effective mask: the backend itself needs `CAP_NET_ADMIN`, `CAP_SYS_PTRACE`, `CAP_SYS_ADMIN` and `CAP_NET_RAW` to wire and capture links, and the detail names each missing one by the operation it blocks. `wireless` reads the permitted mask for `CAP_SYS_MODULE`, which the dot11 adapter raises into modprobe's ambient set: it can raise only what it holds permitted. The fix hint is the `setcap` grant, never a root run, followed by a restart: a process keeps the capabilities it started with. `FileGrant` is the one list of them, which the root warning of `cmd/heracles` prints too.

### The wireless check

A deploy loads `mac80211_hwsim` itself, with the number of radios it needs, and refuses a module that is already there. So a loaded module is a warning: while a wifi scenario runs, another one cannot start, and with none running the module was left behind by something else and must be unloaded.

### The hardware check

A declared port is judged by the rule the deploy applies, `hardware.Reserved`: the host keeps the interfaces that carry a default route and the one that holds the control plane's address. For a radio, the interface is the one its wiphy carries. The check lists, in name order, each port that the host keeps, lacks or cannot tell about, then each device no node could be given. When the rule itself cannot be read, that is the problem reported, so an unreadable routing table never yields a green result. The [hardware medium](../domain/medium/hardware.md) applies the rule again at `Prepare` and `Attach`, where it refuses the deploy; this check only reports.

### The home path check

When the backend runs in a container, every node bind source under the scenarios directory is resolved by the Docker daemon on the host. The check finds the longest mount destination covering the directory and requires its daemon-side source to be the same path. `vm_storage` applies the same rule to the VM image library, as a warning. A named volume, or a bind mounted at another target, would leave the daemon without the real files, and no node that mounts one would start.

## Boundaries

```mermaid
flowchart LR
    subgraph cmd["cmd/heracles"]
        PF["startup preflight"]
    end
    subgraph api["api"]
        DH["DiagnosticsService"]
    end
    subgraph orch["orchestration/diagnostics"]
        S[Service]
    end
    subgraph adapters["adapters"]
        D["docker.Client"]
        H["host.Probe"]
    end
    subgraph dom["domain/deployment"]
        DP["DeviceProbe"]
    end
    PF --> S
    DH --> S
    S -->|DockerProbe| D
    S -->|DeviceProbe| DP
    DP --> D
    S -->|HostProbe| H
```

- **Configuration.** `cmd/heracles` maps the keys into `Config`: the images from [`[deployment]`](../../../config-reference.md#deployment), `address` from [`[api]`](../../../config-reference.md#api), `scenarios_dir` and `vm_dir` from [`[paths]`](../../../config-reference.md#paths), `hwsim_module`, `min_free_bytes` and `check_timeout` from [`[diagnostics]`](../../../config-reference.md#diagnostics), and `ports` and `devices` from [`[hardware]`](../../../config-reference.md#hardware). The kernel modules of the links and the programs of the radios are constants of this package: the code that uses them is fixed too.
- **Host resources.** Through the probes, the checks read the host and the Docker daemon, and change neither: a directory that is missing is reported, not created (`cmd/heracles` creates the configured ones before the checks). The device probes start one-shot containers and remove them.
- **Logging.** The service logs nothing. The probes trace at `TRACE` through the logger in `ctx` (see [logging](../logging.md)). The callers print or return the results.

## Invariants and errors

- `RunAll` returns exactly one `Result` per registered check, in registration order; `ID`, `Label` and `Scope` come from the registration.
- A check never returns an error: a probe failure becomes the status and the detail, with the probe's error text.
- An `error` always means that no scenario can be deployed, and it alone fails the startup.
- Declared hardware entries are listed in name order, so the detail is the same on every run.
- Every check ends within `check_timeout`, plus the removal of a probe's container.
- Every text of a `Result` is ASCII.

## Tests

T1 tests in `diagnostics_test.go` drive every check through scripted `fakeDocker`, `fakeDevices` and `fakeHost` probes, one table per check. The real probes are tested in their adapters; `cmd/heracles/preflight_test.go` checks that an error fails the startup preflight and prints its remedy.
