# adapters/host

## Purpose

`backend/adapters/host` reads facts about the machine the backend runs on: process capabilities, directory writability, filesystem size and free space, executables on `PATH`, kernel modules, network interfaces, 802.11 radios, character devices, KVM, CPU virtualization flags, clock synchronization, default routes, and CPU and memory usage. It sits in the adapter layer and holds no domain logic. `orchestration/diagnostics` calls it through its `HostProbe` port for the host readiness checks, `domain/medium/hardware` through its `Host` port for the guards that refuse to lend the host's uplink or control-plane interface, and `orchestration/hostusage` through `domain/hostprobe` for the usage panel; `cmd/heracles` builds the one `Probe`. It calls only the standard library, `golang.org/x/sys/unix` and `backend/logging`. Every probe takes a `ctx` and traces its answer at `TRACE` through the logger that `ctx` carries (see [logging](../logging.md)); errors are returned wrapped, and callers log the outcome.


## Data model

```mermaid
classDiagram
    class Probe {
        -paths paths
        -addrs func
        +Capabilities(ctx) effective, permitted, error
        +EnsureWritable(ctx, path) error
        +DiskUsage(ctx, path) total, free, error
        +LookPath(ctx, name) string, bool
        +ModuleAvailable(ctx, name) bool, error
        +InterfaceExists(ctx, name) bool, error
        +RadioExists(ctx, name) bool, error
        +DeviceExists(ctx, path) bool, error
        +InterfaceForAddress(ctx, ip) string, error
        +DefaultRouteInterfaces(ctx) list, error
        +OpenKVM(ctx, path) error
        +VirtualizationExtensions(ctx) bool, error
        +ClockSynchronized(ctx) bool, error
        +Usage(ctx, window) Usage, error
    }
    class paths {
        kernel files and directories read
    }
    class Usage {
        +CPUPercent float64
        +CPUCores list of CPUCore
        +MemUsedBytes uint64
        +MemTotalBytes uint64
    }
    class CPUCore {
        +Index int
        +Percent float64
    }
    class cpuSample {
        -busy uint64
        -idle uint64
    }
    Probe *-- paths
    Probe ..> Usage : returns
    Usage *-- CPUCore
    Probe ..> cpuSample : reads twice
```

| Type | Role |
| :--- | :--- |
| `Probe` | The adapter. Stateless apart from where it reads: `New` points it at the real kernel files, tests point it at fixtures. |
| `paths` | The kernel interfaces read: `/proc/self/status`, `/proc/sys/kernel/osrelease`, `/lib/modules`, `/sys/module`, `/proc/cpuinfo`, `/sys/class/net`, `/sys/class/ieee80211`, `/proc/net/route`, `/proc/net/ipv6_route`, `/proc/stat`, `/proc/meminfo`. |
| `Usage`, `CPUCore` | A host-wide CPU and memory snapshot; `domain/hostprobe` aliases both, so the adapter owns the type. |
| `cpuSample` | One core's cumulative busy and idle ticks from `/proc/stat`. |

Every file-backed probe has the same shape: open the kernel file, hand it to a pure parser that reads an `io.Reader`, close it. The parsers hold the format knowledge, and the tests drive them with strings.

## Data flows

### Kernel module availability

```mermaid
flowchart TD
    start["ModuleAvailable(name)"] --> valid{"single path component?"}
    valid -- no --> e1["error: invalid module name"]
    valid -- yes --> loaded{"loaded under /sys/module?"}
    loaded -- yes --> yes1["true"]
    loaded -- no --> tree{"/lib/modules/release exists?"}
    tree -- no --> e2["error: no module index for this kernel"]
    tree -- yes --> dep{"listed in modules.dep?"}
    dep -- yes --> yes2["true"]
    dep -- no --> builtin{"listed in modules.builtin?"}
    builtin -- yes --> yes3["true"]
    builtin -- no --> no["false"]
```

The question is whether the kernel has the module or can load it, not whether it is loaded now; `-` and `_` in names are equal, as in kmod. A kernel without a module tree (some container and VM setups) is an error rather than `false`, because a built-in module may then be present without any index naming it. A missing index file counts as empty; any other read failure is an error.

### Default route interfaces

`DefaultRouteInterfaces` parses `/proc/net/route` and `/proc/net/ipv6_route` and keeps the interface of every route to `0.0.0.0/0` or `::/0` whose flags are up and not reject, so the kernel's reject default on `lo` is skipped. The IPv4 interfaces come first, then the IPv6 ones not already listed. A missing IPv6 table means the host has no IPv6 and adds nothing; a missing IPv4 table, or any read failure, is an error, so the hardware guard never reads an unreadable host as one without an uplink.

### Usage sampling

```mermaid
sequenceDiagram
    participant C as hostusage
    participant P as Probe
    participant K as proc files
    C->>P: Usage(ctx, window)
    P->>K: read /proc/stat
    P->>P: wait window or ctx end
    P->>K: read /proc/stat
    P->>P: per-core busy share of the tick delta
    P->>K: read /proc/meminfo
    P-->>C: Usage
```

Each core's ticks split into busy (user, nice, system, irq, softirq, steal) and idle (idle, iowait). A core missing from one read, or whose busy counter went back, is skipped; a decreasing idle counter counts as no idle time. Used memory is `MemTotal - MemAvailable`. Parsing stops after the per-core block, so the long `intr` line that follows never fails the read.

### KVM

`OpenKVM` opens the device read-write, checks that `KVM_GET_API_VERSION` returns 12, then creates and closes an empty VM with `KVM_CREATE_VM`. A `/dev/kvm` node can exist with no hypervisor behind it, and only this sequence tells. An open failure is returned as an `*fs.PathError` carrying the errno, so diagnostics can tell an absent node, a node with no hypervisor and a node this process may not open apart.

### Host ports

`PortProber.PortInUse(ctx, network, addr)` tells whether a TCP or UDP port is held on this host: it binds `addr` (a TCP listener or a UDP socket) and closes it at once, and reads `EADDRINUSE` as in use. An IPv4 address or `0.0.0.0` binds IPv4 only, `::` binds dual-stack and any other IPv6 address IPv6 only, as Docker does; an IPv4-mapped address binds as its IPv4 address. Linux refuses a bind on a port a socket of the same protocol holds on an overlapping address, so `0.0.0.0` finds a listener on `127.0.0.1` and the other way round. TCP binds with `SO_REUSEADDR`, like every Go listener, so a closed connection in `TIME_WAIT` does not read as in use. Every other bind error (an address the host does not have, a privileged port without `CAP_NET_BIND_SERVICE`) is returned. The probe sees the sockets of its own network namespace: the host's when the binary runs with `--network host`, as `docker-run.sh` starts it. A port Docker publishes through its userland proxy, for any instance, is a socket and reads as in use; a port published only by NAT rules, with the proxy disabled, holds no socket and is not seen. A TRACE line records each answer.

## Boundaries

- **Configuration keys:** none read directly. The callers pass values from `config.toml`: module names and binaries in [`[diagnostics]`](../../../config-reference.md#diagnostics) and the window in [`[host_usage]`](../../../config-reference.md#host_usage).
- **Host resources:** read-only access to the files in `paths`, `statfs`, `adjtimex(2)` with no modes set, and the interface list. Three probes have side effects: `EnsureWritable` creates the directory it checks and a probe file it removes at once, `OpenKVM` creates and drops an empty VM, and `PortInUse` binds the port it checks and closes it at once.
- **Privileges:** none required. A process that may not open `/dev/kvm` gets the open's `EACCES` or `EPERM` back.

## Invariants and errors

- Interface, radio and module names must be a single path component (no `/`, not `.` or `..`); anything else is an error before any file is touched.
- "Cannot tell" is never folded into "absent": a stat or read failure other than not-exist is returned as an error, so the guards fail closed.
- `InterfaceForAddress` resolves an unspecified, loopback or malformed address to no interface, and errors when the interface addresses cannot be read.
- `Usage` rejects a non-positive window and returns the context's error when it ends during the window.
- Errors wrap the underlying one with the path involved, so `errors.Is(err, fs.ErrNotExist)` and errno checks work on them.

## Tests

- T1, next to each source file: table-driven tests of every parser over strings and failing readers, and of every probe over fixture files and directories, including the stat, open and read error branches.
- `ports_test.go` binds real loopback sockets: a held TCP or UDP port reads as in use through its address, `0.0.0.0` and its IPv4-mapped form, the other protocol stays free, a free port is not held after two probes, and an unknown network or an address the host lacks is an error.
- Real-host checks in the same files: capability masks (effective within permitted), the loopback address, default-route interfaces that exist, the usage shape, the `adjtimex` state, and `/dev/kvm` when this process can open it (skipped otherwise).
- No T4 test: the package needs no root. The statements left unmeasured are the KVM branches past a successful open, `adjtimex` and interface-listing failures, and the second `/proc/stat` read failing.
