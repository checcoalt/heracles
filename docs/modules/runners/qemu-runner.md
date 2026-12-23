# runners/qemu-runner

## Purpose

`runners/qemu-runner` is the launcher that runs a `vm` node's guest under QEMU inside the node's
container, and the `heracles/qemu-runner` image that carries it. It is guest-side Python: the
backend never imports it. [`domain/deployment`](../backend/domain/deployment.md) builds the
image, writes the node's VM spec, mounts it with the disk, and starts the container with the
launcher as its main process; it later runs two short commands of this package inside the
container, the readiness probe and the console lookup. The launcher drives `ip`, `dnsmasq` and
QEMU as subprocesses, the sanctioned exception to the no-CLI-wrapper rule: none of them has a
Python API. It uses only the Python standard library.

## Data model

```mermaid
classDiagram
    class VMSpec {
        name, disk
        cpu, memory_mib
        firmware, nic
        boot, disk_bus, display
        accel, arch, cpu_model
        kernel_args, initrd
        usb_image, dns
    }
    class Interface {
        iface
        address, host_address
        mac, gateway
    }
    class Ready {
        port
    }
    class Plan {
        setup
        dnsmasq
        qemu
    }
    VMSpec "1" *-- "1..*" Interface : interfaces
    VMSpec *-- Ready : ready
    VMSpec ..> Plan : rendered by plan
```

| Type | Role |
| :--- | :--- |
| `spec.VMSpec` | The validated spec of one guest: what to boot, with how much, and with which interfaces. Built only by `spec.load`, which checks every field. |
| `spec.Interface` | One wired interface of the node, cabled or not: the container interface `iface`, the guest's IPv4 `address` and `mac`, the container-side `host_address` on the same subnet, and the optional `gateway`. |
| `spec.Ready` | The readiness check: a TCP `port` on the guest, or 0 for the DHCP lease. |
| `launch.Plan` | Every command line of a boot, rendered from the spec without touching the host: the `ip` setup, the `dnsmasq` command, the QEMU command. |
| `log.ConsoleFormatter` | The launcher's log line, in the backend's console format. |

The spec is the JSON that `backend/domain/deployment/vmspec.go` writes; `spec.py` is its only
reader. Every spec value that reaches a command line is validated there: interface names follow
the backend's grammar and fit 15 characters, MACs are colon-hex MAC-48, addresses are IPv4 CIDR
with the bridge address and gateway on the guest's subnet, interface names are unique, and the
disk and USB image are absolute paths, the CPU model is a model name with properties and the
kernel command line printable ASCII. No spec value can therefore add an option to `ip`,
`dnsmasq` or QEMU; file names keep their commas, doubled into QEMU's escape.

## Data flows

### Boot

```mermaid
flowchart TD
    A["load the spec"] -->|invalid| X1["ERROR line, exit 1"]
    A --> B["stop signals end the launcher"]
    B --> C["clear the previous boot's lease and console record"]
    C --> D["wait for every scenario interface"]
    D -->|"30 s without it"| X2["ERROR line, exit 1"]
    D --> E["bridge vmbr i: interface plus tap vmtap i, bridge address"]
    E --> F["UEFI vars copy, /dev/kvm to the qemu user"]
    F --> G["start dnsmasq"]
    G --> H["drop to the qemu user, start QEMU"]
    H --> I["log QEMU output, wait for the console pty"]
    I -->|"no pty in 10 s, or a stop signal"| X3["terminate QEMU, exit"]
    I --> J["open and serve the console, forward stop signals to QEMU"]
    J --> K["publish the console record"]
    K --> L["wait for QEMU, exit with its status"]
```

The container starts before the backend puts the scenario's interfaces into it, so the launcher waits
for each one. The setup runs as root with only the container's capabilities; the launcher then
becomes the unprivileged `qemu` user for good, so QEMU never runs as root and the launcher keeps
no capability while it supervises it. Every line QEMU prints is logged with the component `qemu`,
including its announcement of the serial pty. A failure or a stop signal before the console is
served terminates QEMU; after that, `SIGTERM` and `SIGINT` are forwarded to QEMU, and the
launcher exits with QEMU's status (128 plus the signal number when QEMU was killed).

### Network

```mermaid
flowchart LR
    subgraph container["vm node's container"]
        V["eth1, from the backend"] --- BR["bridge vmbr0, host_address"]
        BR --- T["tap vmtap0, owned by qemu"]
        D["dnsmasq: DHCP only"] -. serves .- BR
    end
    P["peer node"] -. "when cabled" .- V
    T --- G["guest NIC, spec MAC"]
```

Each interface is one segment, with the link's other node on it when a cable is in. The guest's IP
is never set on the container's interface: dnsmasq
hands it to the guest by a single-address reservation on its MAC, with option 3 (router) set to
the gateway on the one interface whose subnet holds it and empty elsewhere, and option 6 set to
the node's resolver when it has one. dnsmasq's DNS server is off. The bridge also reaches the
link peer, so dnsmasq ignores every MAC without a reservation (`--dhcp-ignore=tag:!known`): it
stays authoritative for the guest and never answers, or NAKs, a DHCP client on the peer side. The
bridge holds `host_address`, the free address the backend picked on the subnet, so the container
can reach the guest.

The bridge serves the guest with or without a cable: when `eth1` has no carrier, the tap still gives
the bridge one, so the guest boots, takes its address and becomes ready on its own. The guest's NIC
is plugged into the tap, so its link stays up even while the node's interface has no cable; the
guest sees a silent segment, not a pulled cable. When a cable comes or goes while the guest runs, the
backend replaces `eth1` and joins the new one to the same bridge.

### Readiness

```mermaid
sequenceDiagram
    participant B as backend WaitReady
    participant R as python -m qemu_runner.ready
    participant G as guest
    loop every readiness_interval until readiness_timeout
        B->>R: docker exec with the spec path
        alt the spec sets ready.port
            R->>G: TCP connect to each guest address, 1 s each
        else no port
            R->>R: look for a guest address in the dnsmasq lease file
        end
        R-->>B: exit 0 ready, 1 not yet, 2 spec unreadable
    end
```

The probe needs nothing from the guest beyond DHCP or the service it already runs. Exit 2 is
fatal: the backend stops polling and reports the probe's output.

### Console, display and QMP

```mermaid
sequenceDiagram
    participant S as backend session
    participant L as python -m qemu_runner.console
    participant C as console socket
    participant Q as QEMU serial pty
    S->>L: docker exec
    L-->>S: socket path, exit 0
    S->>C: docker exec socat onto the socket
    Q-->>C: guest output, to every client and to stdout
    C->>Q: client input
```

A pty hands each byte to one reader only, so one launcher thread owns the serial pty, mirrors it
to the container's stdout, and broadcasts it over `/run/qemu-runner/console.sock` to at most 8
clients; a client that cannot take a chunk at once is dropped rather than stalling the others.
The lookup exits 0 only once the socket is listening, which is also how the backend tells a vm
node's container apart. QEMU itself serves VNC on the container's loopback (`127.0.0.1:5900`) and
QMP on `/run/qemu-runner/qmp.sock`; the backend bridges onto both with `socat` in the same way.
The QMP client and the `savevm` and `loadvm` checkpoints are described in
[`domain/deployment/qmp`](../backend/domain/deployment/qmp.md).

## The QEMU command line

The spec carries the launch traits explicitly; the backend resolves their defaults. Each trait
shapes its own arguments, and they combine freely:

| Trait | Values | Arguments |
| :--- | :--- | :--- |
| `arch` | `x86_64`, `i386` | the binary, `qemu-system-<arch>` |
| `accel` | `kvm`, `emulated` | `-enable-kvm` under KVM, nothing under TCG |
| `cpu_model` | a QEMU `-cpu` value | `-cpu <cpu_model>` (the backend's default: `host` under KVM, `qemu32,+nx,+pae` on emulated i386, `qemu64` on emulated x86_64) |
| `boot` | `disk`, `kernel` | disk: `-smp cpu`, the firmware and the disk; kernel: `-machine q35`, `-smp cpu` only above one core, `-no-reboot`, `-kernel disk`, no firmware and no disk |
| `kernel_args` | printable ASCII, optional, kernel boot only | `-append <kernel_args>` |
| `initrd` | an absolute path in the container, optional, kernel boot only | `-initrd <initrd>`, after `-kernel` and `-append`; the path is the whole argument, as it is |
| `disk_bus` | `virtio`, `sata` | `if=virtio`, or the disk on an `ich9-ahci` controller; must stay `virtio` on a kernel boot |
| `display` | `serial`, `graphical` | graphical adds a VGA adapter and a `usb-tablet` on the xhci bus, so a VNC click lands under the cursor |

The spec validation refuses an unknown value, a missing trait, `kernel_args` or `initrd` without a
kernel boot, `sata` with one, an `initrd` that is not an absolute path, a `cpu_model` that is not a model name followed by `+flag`, `-flag` or
`key=value` properties (or is `help`), and a kernel command line that is not printable ASCII of
at most 2048 characters. The old guest `kind` maps to traits in the backend, and the argv of each
old kind is unchanged byte for byte: `tests/legacy_kind_argv.json` holds the argv rendered
before the traits and `test_qemu_argv_of_each_legacy_kind_is_unchanged` checks it.

Every guest also gets `-nodefaults` (no device the launcher did not add), QEMU's seccomp sandbox
(no spawning, no privilege changes, no obsolete or resource-control syscalls), one NIC per
interface on its tap with the spec's MAC (`e1000` or `virtio-net-pci`), `virtio-rng-pci`, the
serial console on a pty, VNC and QMP. UEFI guests boot from the OVMF code image and a per-boot
copy of the variable store. The disk and the optional raw USB image are opened with
`snapshot=on`: guest writes go to an ephemeral overlay and the files are never modified.

## Boundaries

```mermaid
flowchart LR
    subgraph host["backend"]
        DEP["domain/deployment: image, spec, mounts, readiness, lookups"]
        SES["orchestration/session: console, display, QMP"]
    end
    subgraph ctr["vm node's container"]
        LA["launcher, PID 1"]
        DN["dnsmasq"]
        QE["QEMU, as qemu"]
        PR["ready and console commands"]
    end
    DEP -->|"spec.json, disk, devices, caps"| LA
    LA --> DN
    LA --> QE
    DEP -->|"docker exec"| PR
    SES -->|"docker exec socat"| QE
```

- **Configuration.** The launcher reads no `config.toml` key; its timeouts and limits are
  constants. The backend's keys that concern it are `qemu_image`, `qemu_context`,
  `readiness_timeout`, `readiness_interval` and `stop_timeout` in
  [`[deployment]`](../../config-reference.md#deployment).
- **Inputs from the backend.** The spec at `/heracles/spec.json`, the disk or kernel at
  `/vm/<name>`, the USB image at `/vm/usb/<name>` and a kernel boot's initrd at
  `/vm/initrd/<name>`, all mounted read-only; the devices `/dev/kvm` and `/dev/net/tun`; the
  capabilities `NET_ADMIN`, `NET_RAW`, `NET_BIND_SERVICE`, `SETUID`, `SETGID` and `CHOWN`.
- **Container state.** The bridges and taps, the mode and owner of `/dev/kvm`, and
  `/run/qemu-runner/`: the lease file, the console socket and its record, the QMP socket and the
  UEFI variable store. A restarted container keeps its filesystem, so the launcher clears the
  previous lease and console record before anything else.
- **Output.** The launcher's own lines and QEMU's go to stderr in the format of
  [CLI output](../../cli-output.md#console-log), colored only on a terminal without `NO_COLOR`;
  the guest's serial console goes to stdout as it is.
- **The image.** `debian:bookworm-slim` with free-threaded CPython 3.14t from
  python-build-standalone (picked by `uname -m`, x86_64 or aarch64, and checked by sha256),
  `qemu-system-x86`, `dnsmasq`, `iproute2`, `ovmf` and `socat` from Debian, the package installed
  by `uv` from `uv.lock` (no runtime dependency), and the `qemu` user (uid 1000). Every build
  input is an ARG of the `Dockerfile` with a pinned default; Debian packages are not pinned, since
  the base image digest fixes the release and apt's signatures their integrity. The build fails if
  the launcher's modules turn the GIL on, and the `booting vm` line reports `gil_enabled`, next
  to `boot`, `arch` and `accel`. On an arm64 host the image builds the same way (not tested
  there), but a KVM guest cannot boot: the guests are x86 and an arm64 KVM cannot run them. Only
  a guest with `accel: emulated` runs there, under QEMU's TCG (untested). The entry point is `python -m qemu_runner`, run as root for the setup
  phase.

## Invariants and errors

- QEMU never runs as root, and the launcher holds no capability once QEMU starts.
- No spec value reaches a command line unvalidated; the disk and USB image are never written.
- The console record exists only while its socket listens, and never survives into a new boot.
- A stop signal always ends the container promptly: before the console is served it ends the
  launcher (terminating QEMU), after it it reaches QEMU.
- Exit codes: 2 for wrong arguments, 1 when the spec cannot be loaded or the guest cannot start
  (one `ERROR` line with the cause), 128 plus the signal for a stop during the boot, otherwise
  QEMU's status.

## Tests

T1 and T2 tests live in `runners/qemu-runner/tests/`, one file per module, with shared spec
builders in `conftest.py`. They render plans, run the console server over real ptys and Unix
sockets, and supervise real child processes; the root-only steps (`ip`, `chown`, `setuid`) are
replaced with recorders. `test_dhcp_integration.py` (T4, opt-in with
`HERACLES_INTEGRATION_TESTS=1`, no root or KVM) runs the real dnsmasq on a bridge inside
`unshare -rn` and checks it offers the guest its address and stays silent to the link peer.
Booting a real guest (T4) is covered from the backend:
`TestBootVMReachable` in `backend/domain/deployment/deployment_integration_test.go` (root, KVM and
a disk named by `HERACLES_VM_ITEST_DISK`) and the vm cases of `e2e/`.
