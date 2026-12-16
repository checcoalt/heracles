# orchestration/diagnostics

## Purpose

`backend/orchestration/diagnostics` answers whether this host can run Heracles scenarios, and which node kinds it can run. It is an orchestration service that acts on the host, not on a scenario. It runs twelve readiness checks and returns one `Result` per check. Two callers use it: `cmd/heracles` runs every check at startup and refuses to start on a core error, and the API's `DiagnosticsService` (`api/diagnostics_handler.go`) serves `RunAll` and `RunOne` to the GUI. The service does no host I/O itself. It reads the host through two ports that `cmd/heracles` injects: `DockerProbe`, implemented by the [docker adapter](../adapters/docker.md), and `HostProbe`, implemented by the [host adapter](../adapters/host.md). It also reads the KVM and tun device paths from [domain/deployment](../domain/deployment.md).

## Data model

```mermaid
classDiagram
    class Service {
        -cfg Config
        -checks list of check
        +RunAll(ctx) list of Result
        +RunOne(ctx, id) Result, bool
    }
    class check {
        id
        label
        group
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
        +Group Group
        +Scope string
        +Disk DiskFigures, optional
    }
    class DiskFigures {
        +Used uint64
        +Total uint64
        +Threshold uint64
    }
    class DockerProbe {
        <<interface>>
        Ping, ServerInfo, ImageExists, SelfMounts
    }
    class HostProbe {
        <<interface>>
        capabilities, storage, modules, devices, KVM, clock, routes
    }
    Service *-- check
    Service --> DockerProbe
    Service --> HostProbe
    check ..> outcome : run returns
    check ..> Result : result builds
    Result o-- DiskFigures : disk_space only
```

| Type | Role |
| :--- | :--- |
| `Service` | Holds the `Config`, the two probes and the checks in a fixed order. |
| `check` | One registered check: the fixed part of its `Result` (`id`, `label`, `group`, `scope`) and the function that decides the rest. |
| `outcome` | What a check decides: status, detail and fix hint, and the disk figures when the check read them. |
| `Result` | What callers see: the registered fields joined with the outcome. |
| `DiskFigures` | The sizes behind `disk_space`, in bytes: `Used`, `Total` and `Threshold` (`min_free_bytes`). `Result.Disk` is nil on every other check, and on `disk_space` when the filesystem could not be read. |
| `Status` | `ok`, `warning`, `error` or `info`. |
| `Group` | `core` (needed by every scenario), `capabilities` (needed by some node kinds) or `images`. The GUI groups its sections by it. |
| `Config` | Image tags, the API address, the scenario and VM directories, module and binary names, the hardware inventory and the free-space threshold, all from `config.toml`. |
| `DockerProbe`, `HostProbe` | The ports to the Docker daemon and to the host's facts. Every `HostProbe` method takes a `ctx`. |

The checks, in the order `RunAll` returns them:

| ID | Group | Scope | Error | Warning |
| :--- | :--- | :--- | :--- | :--- |
| `docker` | core | | daemon unreachable or permission denied; rootless daemon | user-namespace remap; version and isolation mode unreadable |
| `net_admin` | core | | a link capability not effective, or the mask unreadable | |
| `storage` | core | | a directory not writable | |
| `disk_space` | core | | | free space below `min_free_bytes`, or unreadable |
| `home_path` | core | | in a container, a directory not mounted at the same path the daemon sees | mounts not inspectable |
| `network_modules` | core | | a module the kernel lacks | module tree unreadable |
| `clock` | core | | | clock not synchronized, or unreadable |
| `kvm` | capabilities | vm nodes | | no working KVM, or no tun device |
| `can` | capabilities | can scenarios | | a CAN module missing or unreadable |
| `wireless` | capabilities | wifi scenarios | | hwsim module or a binary missing; a capability not permitted |
| `hardware` | capabilities | hardware nodes | a declared port carries a default route or holds the control plane's address | an entry absent or unreadable; a guard that could not run |
| `images` | images | informational | an image not inspectable | |

The `hardware` check reports `info` when no port or device is declared. The `images` check reports `info` whether the images are present or absent, because the deployer builds the missing ones.

## Data flows

### Running the checks

```mermaid
sequenceDiagram
    participant C as caller
    participant S as Service
    participant K as check
    participant P as DockerProbe or HostProbe
    C->>S: RunAll(ctx)
    par one goroutine per check
        S->>K: result(ctx)
        K->>P: probe calls with ctx
        P-->>K: facts or errors
        K-->>S: Result
    end
    S-->>C: results in registration order
```

`RunAll` starts every check in its own goroutine and waits for all of them. Each goroutine writes its own slot, so the results come back in registration order whatever the completion order. `RunOne` runs the single check with that id, and reports `false` for an unknown id. `KVMUsable` answers only whether vm nodes will find a working KVM, with the `kvm` check's own judgment of the device and without the tun device; the management library reports it with the VM image listing. A probe error never fails a call: it becomes the `Result`'s status and detail.

### Disk figures

`disk_space` reads the filesystem holding `scenarios_dir` with one `HostProbe.DiskUsage` call, which returns its size and the bytes an unprivileged writer can still use. The check compares the free bytes with `min_free_bytes`, and attaches the figures to its `Result` whether it passes or warns, so the GUI can draw a usage bar with its threshold: `Used` is the size minus those free bytes (blocks reserved to root count as used), `Total` the size, `Threshold` the configured minimum. The free space is `Total - Used`, and the check warns when it is below `Threshold`. When the filesystem cannot be read the check warns and carries no figures.

### Check texts

Labels, details, fix hints and scopes are plain ASCII: the GUI and the startup preflight print them as they come. A sentence joins two clauses with a colon, a comma or a full stop, never with a typographic dash; the test helper `runCases` fails on any non-ASCII character in a result.

### Telling "absent" from "could not check"

Every check that probes for something keeps two lists: what the host lacks, and what it could not read, each with the probe's error. A module, device or port that cannot be read is never reported as missing, because that would point the operator at a command that lists it. For the network modules, a missing module is a core error while an unreadable module tree is only a warning, since a module built into the kernel may be present unseen.

### The KVM check

```mermaid
flowchart TD
    O["OpenKVM(KVMDevice)"] -->|ok| U[usable]
    O -->|not exist| NP[not present]
    O -->|"ENODEV or ENXIO"| NH["no hypervisor: describe the CPU flags"]
    O -->|"EACCES or EPERM"| F["fallback: CPU flags and vendor modules"]
    O -->|other| NU[not usable]
    F -->|"vmx or svm, and one module available"| UO["usable, not opened"]
    F -->|"no flags, or flags unreadable"| W1[warning]
    F -->|"no module available, or modules unreadable"| W2[warning]
    U --> T{"tun device present?"}
    UO --> T
    T -->|yes| OK[ok]
    T -->|"no, or unreadable"| W3[warning]
```

The check first tries to open the KVM device and create an empty VM through it. The device file can exist with no hypervisor behind it, for example in a VM without nested virtualization, and only an open shows that. When this process may not open the device, the check falls back to the CPU flags and the vendor modules, and logs that fallback at `DEBUG`. QEMU, OVMF and dnsmasq are never looked for on the host, because they live in the `qemu-runner` image.

### Capabilities

`net_admin` reads the effective mask: the backend itself needs `CAP_NET_ADMIN`, `CAP_SYS_PTRACE`, `CAP_SYS_ADMIN` and `CAP_NET_RAW` to wire and capture links, and the detail names each missing one by the operation it blocks. `wireless` reads the permitted mask instead, because the dot11 adapter raises `CAP_NET_ADMIN` and `CAP_NET_RAW` into the ambient set of hostapd and wpa_supplicant, and `CAP_SYS_MODULE` into modprobe's, and it can raise only what it holds permitted. The fix hint is the `setcap` grant, never a root run.

### The hardware check

The check reads two guards once: the interfaces carrying a default route, and the interface holding the host of `api.address`. Then it sorts every declared port, in name order, as reserved to the host, missing (neither an interface nor a radio) or unreadable, and every declared device as missing or unreadable. A reserved port is an error and outranks every other problem. A guard that could not be read is a warning of its own, so an unreadable routing table never yields a green result. The same guards run again in the [hardware medium](../domain/medium/hardware.md) at `Prepare` and `Attach`, where they block the deploy; this check only reports. A radio is checked by its wiphy name only: the check does not resolve which interface the radio carries, so the default-route guard does not apply to it here.

### The home path check

When the backend runs in a container, every node bind source under the scenario and VM directories is resolved by the Docker daemon on the host. The check finds the longest mount destination covering each directory and requires its daemon-side source to be the same path. A named volume, or a bind mounted at another target, would make the daemon create empty directories in place of the real files.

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
    PF --> S
    DH --> S
    S -->|DockerProbe| D
    S -->|HostProbe| H
```

- **Configuration.** `cmd/heracles` maps the keys into `Config`: the images from [`[deployment]`](../../../config-reference.md#deployment), `address` from [`[api]`](../../../config-reference.md#api), `scenarios_dir` and `vm_dir` from [`[paths]`](../../../config-reference.md#paths), the module and binary lists and `min_free_bytes` from [`[diagnostics]`](../../../config-reference.md#diagnostics), and `ports` and `devices` from [`[hardware]`](../../../config-reference.md#hardware).
- **Host resources.** None directly. Through the probes, the checks read the host and the Docker daemon. Two probes have side effects: `EnsureWritable` creates a missing directory, and `OpenKVM` creates and drops an empty VM.
- **Logging.** The service logs only the KVM fallback, at `DEBUG`, through the logger in `ctx`. The probes trace at `TRACE` through the same logger (see [logging](../logging.md)). The callers print or return the results.

## Invariants and errors

- `RunAll` returns exactly one `Result` per registered check, in registration order; `ID`, `Label`, `Group` and `Scope` come from the registration.
- A check never returns an error: a probe failure becomes the status and the detail, with the probe's error text.
- Startup fails only on an `error` in the `core` group; `hardware` and `images` can report `error` without blocking it.
- Declared hardware entries are listed in name order, so the detail is the same on every run.
- An unknown id in `RunOne` returns `false` and a zero `Result`.
- `Result.Disk` is set only by `disk_space`, and only when the filesystem was read; `Used` never exceeds `Total`.
- Every text of a `Result` is ASCII.

## Tests

T1 tests in `diagnostics_test.go` drive every check through scripted `fakeDocker` and `fakeHost` probes, one table per check, and cover every statement. The real probes are tested in their adapters; `cmd/heracles/main_test.go` checks that a core error fails the startup preflight.
