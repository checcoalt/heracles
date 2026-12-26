# domain/deployment

## Purpose

`domain/deployment` runs a scenario's nodes as containers, in the domain layer. For every node it
compiles a container spec from a per-runtime profile, stages on the host the files that spec
mounts (runner and launcher specs, scripts, copies of authored files, a resolv.conf), makes the
images available, starts the containers on the scenario's management network and keeps the
scenario's host boundary (egress rules, isolated bridge ports) in step with them. It also
stops, restarts, resets, freezes and tears down those containers, waits for vm guests, and loads
OpenPLC programs. `orchestration` and `orchestration/session` call it; it reaches Docker through
its `Deployer` port (implemented by [`adapters/docker`](../adapters/docker.md)), the host firewall
and bridge through its `EgressRules` port (implemented by `HostBoundary` over
[`adapters/nftables`](../adapters/nftables.md) and [`adapters/netlink`](../adapters/netlink.md)),
and an OpenPLC runtime's REST API over HTTPS. It reads the authored model from
[`schema`](../schema.md), resolves addresses with [`domain/scenario`](scenario.md), renders
scripts with [`schema/render`](../schema/render.md), takes the medium mounts as
[`medium.Mount`](medium.md), and classifies OpenPLC archives with [`domain/openplc`](openplc.md).
The QMP client of vm snapshots lives in the sub-package [`deployment/qmp`](deployment/qmp.md).
`ConsoleBridge`, `DisplayBridge` and `QMPBridge` are each a `Bridge` into a vm node's container: the
address socat connects to and the user it runs as. `Bridge.Open` opens it without a TTY: socat reads plain
stdio (`-`), so it sees EOF and exits when the session closes, instead of holding the console (8
clients at most), the VNC server or the monitor. It returns before socat connects; `Bridge.Reachable`
tells whether something serves the address yet, by connecting and leaving. `ShellCommand` starts bash
in any other container, or `sh` in one without it. The console and display bridges run as the image's default user, the QMP bridge as `qemu`. QEMU runs as that user
and creates `qmp.sock` in `/run/qemu-runner`, which only root and the `qemu` group may enter; a
node drops every capability, `CAP_DAC_OVERRIDE` included, so a root exec would be refused with
"Permission denied". Running the bridge as the socket's owner needs no wider permission.

## Data model

```mermaid
classDiagram
    class Manager {
        -Deployer dep
        -string scenarioID
        -ManagerConfig cfg
        -container[] containers
        -string networkID
        -string networkSubnet
        -map pinned
        +Deploy(ctx, nodes, links, buses, layout, report) error
        +Stop(ctx, node) error
        +Restart(ctx, node, id, nodes) error
        +Reset(ctx, node, allNodes, links, buses, layout) string
        +PauseAll(ctx) error
        +ResumeAll(ctx) error
        +Teardown(ctx) error
        +RunningNamespaces(ctx, nodes) map
        +ContainerID(node) string
        +Sweep(ctx) error
        +BuildImages(ctx, nodes, report) error
        +WaitVMsReady(ctx, nodes, timeout, interval, report) error
        +ProvisionOpenPLCNodes(ctx, nodes, srcDir, timeout, interval, report) error
    }
    class ManagerConfig {
        +string Home
        +map Framework
        +HardwareConfig Hardware
        +LoggingConfig Logging
        +EgressRules Egress
        +HostResolver Resolver
        +ActorConfig Actor
        +Recorder Recorder
    }
    class Layout {
        +map Mounts
        +string SrcDir
        +string SpecDir
        +string VMDir
        +string PKIDir
    }
    class runtimeProfile {
        -FrameworkImageKey framework
        -string[] caps
        -string[] devices
        -map sysctls
        -stageFunc stage
    }
    class Deployer {
        <<interface>>
        +Build(ctx, spec) error
        +EnsureImage(ctx, ref, always) error
        +ImageID(ctx, ref) string
        +Deploy(ctx, spec) string
        +Inspect(ctx, id) ContainerState
        +Remove(ctx, id) error
    }
    class EgressRules {
        <<interface>>
        +ApplyScenarioRules(ctx, scenarioID, network, nodes) error
        +Teardown(ctx, scenarioID) error
        +IsolatePort(ctx, port) error
        +HostVeth(ctx, netns, ip) string
    }
    class OpenPLCCompiler {
        +Program(ctx, archive) bytes
    }
    Manager *-- ManagerConfig
    Manager ..> Layout : reads
    Manager ..> runtimeProfile : one per runtime
    Manager o-- Deployer
    Manager o-- OpenPLCCompiler
    ManagerConfig o-- EgressRules
    HostBoundary ..|> EgressRules
```

| Type | Role |
| :--- | :--- |
| `Manager` | One scenario's deployment: owns its containers (in deployment order), its network and the hostnames pinned for this deploy. |
| `ManagerConfig` | Everything a `Manager` takes from the configuration and from the orchestrator: the home id, framework images, hardware inventory, timeouts, the ports below. |
| `FrameworkImage` | One framework image: its reference, and for one Heracles builds, the context, Dockerfile and build arguments (`[deployment.images.<image>]`) it is built with. |
| `Layout` | Where one deploy's files live: the scenario source, the spec directory, the vm library, the OPC UA PKI, and the mounts each medium declared per node. |
| `runtimeProfile` | Per-runtime table (`runtimeProfiles`): the framework image, fixed capabilities, devices and sysctls, and the stage function that writes the runtime's files. |
| `Deployer` | The container lifecycle port; `adapters/docker.Client` implements it. |
| `EgressRules`, `HostBoundary` | The host boundary port and its production implementation. |
| `OpenPLCCompiler` | Gives the program an openplc node runs out of its archive (`Program`): the archive itself when the Editor compiled it, or the result of compiling an Editor project in a one-shot container of the OpenPLC image. One instance serves every signal listing, check and deploy. It remembers its last 16 results, by project content and image id, refusals included; a compile with no result within `openplc_compile_timeout` is one, and its text names the setting, and looks there before it builds the image or starts a container. Compiles run one at a time, so requests for one project that arrive together compile it once. |
| `ActorConfig`, `ActorCredentials` | Wiring of `actor` nodes to the observer's model proxy. |
| `Recorder` | Receives every copied and staged file, for the experiment observer. |

## Data flows

### Deploy

```mermaid
flowchart TD
    B[Revoke actor tokens, pin egress hostnames] --> C[Ensure the scenario network]
    C --> D[Install the subnet-wide boundary]
    D --> E[Build framework and derived images, pull registry images]
    E --> F[Compile every node's spec, stage its files]
    F -->|up to 8 at once| G["Start the node, isolate its management port"]
    G -->|all started| H[Write every node's egress grant]
    H --> I[Deployed]
```

`Deploy` prepares everything before the first container starts: hostnames in egress allowlists are
resolved once and pinned, so the firewall rule and the node's `/etc/hosts` agree; images are built
or pulled up front, so no download stalls a half-started scenario. The
framework images are built first, then the images derived from them, then the registry images are
pulled, two at a time within each group. Every node's spec is compiled in turn (`specFor`), then up
to 8 containers start at once, each one's port of the management bridge isolated right after its start. After a
failure no other start begins, the ones under way are cancelled, and `Deploy` returns once they have ended: the caller calls
`Teardown`, as it does after a run. The egress rules are written last, in one batch. A container that has
exited by then is no failure: it gets no address, no isolation and no grant, and the others run without it. One whose
network namespace is gone while Docker still calls it running is waited for, within `cleanup_timeout`.

`Sweep` removes the containers an earlier run of the scenario left on the host. The caller runs it before
it looks for the ports the scenario needs, which such a container would still hold.

`Deploy` reports its progress to the caller's `report` function, in order: the network ready with
its subnet, each image being built (`building`), each line of its build output under the
image's tag (through `BuildSpec.Output`), `built`, each registry image the daemon lacks being pulled, then `node <name> started` after
each container starts. Within a group the order is the one things happen in. The session turns these lines into its event stream.

Two functions list, for the check before a deploy, what would fail one here. `HostProblems(scenario,
cfg)` covers what does not need the files: a bind of a host folder outside `bind_mount_allowlist`, on the
denylist or overlapping Heracles' own folders (`bind_refused`), an actor while the model proxy is off (`actor_without_model_proxy`), a
hardware-in-the-loop device the inventory lacks or two nodes use, by its path on the host (`hardware_missing`,
`hardware_taken`), and a vm whose guest cannot get its network (`vm_network_unusable`): the text is the
error of `vmInterfaces`, the one rule the vm's spec is compiled by too, but for an unknown resolver,
which `scenario.DeployProblems` reports for every node. `FileProblems(srcDir, nodes)`
covers what a node names and is missing or no regular file of the scenario (`node_file_unusable`): the
scenario files of its binds, through `srcFile`, which the deploy reads them by, the model of a `goose_icd`
binding, and the `trusted` certificates of a secured OPC UA binding.

`DaemonUnreachable(err)` passes on the Docker adapter's answer to whether an error of a `Deployer`
means the daemon could not be reached at all, and `DaemonRefused(err)` on whether it refused the
request in the resource's present state, so the orchestration can tell the two from any other failure. `VMFilesPrefix` (`files/`) marks a vm disk, USB image or initrd kept under the scenario's
`src/files/` rather than in the shared library; the check before a deploy resolves a name by it as a
deploy does. `stageVM` resolves the three names the same way (`diskHostPath`: the vm library, or
the deploy's source snapshot for a `files/` name, refusing a symlink that leads out of that root)
and binds each read-only into the qemu-runner container: the disk or kernel at `/vm/<base name>`,
the USB image at `/vm/usb/<base name>`, a kernel boot's initrd at `/vm/initrd/<base name>`, in a
directory of its own so it may share the kernel's base name. The spec's `initrd` is that mount
path, which the runner passes to QEMU as `-initrd`.

### The files a node gets

`applyBinds` gives a node its [binds](scenario.md#files-and-folders-of-a-node). A host folder is mounted from
where it is, read-only unless the bind says `rw`. A scenario file is read from `Layout.SrcDir` at every deploy and
every reset of the node: one to copy goes into `ContainerSpec.Files`, with the file's permission bits and owned
by the container's user; any other is staged under `Layout.SpecDir`, world-readable, and mounted read-only.

### OPC UA certificates

`EnsureOpcuaPKI(dir, nodes, config, now)` issues what the nodes' secured OPC UA bindings need and `dir` does not
hold: a CA for the scenario, then a certificate and a key for each such node, signed by it. What is there, still
valid and paired with its key is kept, so a scenario has the same certificates from one deploy to the next. `opcuaPKIBinds` mounts them
read-only at `/heracles/pki`: the node's certificate and key, the CA in the trust folder, and beside it the
certificates the binding's `trusted` list names, which are files of the scenario.

### Compiling a node's spec

```mermaid
flowchart LR
    P[runtimeProfile] --> B["baseSpec: image, command, medium mounts, fixed grants"]
    B --> S["stage: write spec or script, binds, devices"]
    S --> G["join each opened device's group"]
    G --> N["node settings: binds, ports, limits, actor env, DNS"]
    N --> X[applySecurity]
```

The image (`imagePlan`) is the profile's framework image, with the node's packages on top when it has some, or an
image node's own: a registry reference, a Dockerfile, or packages on a base. What is built from the node is tagged by
a hash of its Dockerfile. The stage function writes
the runtime's files under `Layout.SpecDir`: the runner JSON spec for plant, controller and
openplc nodes (`compileSpec`), the qemu-runner spec and disk mounts for vm nodes
(`compileVMSpec`, which writes every launch trait explicitly, defaults and the effective CPU
model resolved, and `kernel_args` and `initrd` only when set; its interfaces are the node's wired
interfaces with an address, cabled or not, in declaration order, and `GuestBridges` names the bridge
the launcher gives each), the generated script of a network device, a proxy or a dns node (`stageScript`):
`<node>.sh`, mounted read-only at `/heracles/script.sh` and run by `/bin/sh` in place of the image's own
entrypoint. A device the node's own
unprivileged process opens (a hardware-in-the-loop serial line) has its owning gid read by a
one-shot probe container (`DeviceProbe.Group`), since the daemon's `/dev` may differ from the backend's.
`DeviceProbe.Present` only tells whether such a container can be given a device; neither opens it. The [diagnostics](../orchestration/diagnostics.md#devices)
ask both, with a probe that carries the home label only. A one-shot container is removed even when the request
was cancelled, within `cleanup_timeout` for a probe. Last,
`applySecurity` drops every capability, gives back `grantedCaps` (those the node authors, and `NET_RAW`
to one with a `goose` or `goose_icd` binding), sets `no-new-privileges` unless allowed, and applies the
process limit.

### Stop, restart, reset, pause and resume

```mermaid
sequenceDiagram
    participant S as orchestration/session
    participant M as Manager
    participant D as Deployer
    participant E as EgressRules
    S->>M: Reset(node, allNodes, ...)
    M->>M: specFor(node)
    M->>D: Remove(old id), which the session has stopped
    M->>D: Deploy(spec)
    M->>E: IsolatePort(the node's veth)
    M->>E: ApplyScenarioRules(running nodes)
    M-->>S: new id
```

A restarted or new container gets a new management veth, possibly a new address, so `Restart` and `Reset`
isolate that port and rewrite the egress rules of the whole scenario in one
replacing batch (`confine`). A node other than the target that does not run (exited, stopped, or removed from
the daemon) gets no rule, so its old address keeps no grant; its own start writes it again. A
running node whose rule cannot be made loses its grant, and is returned as a fault, and a target that does not come up is an
error. A container that cannot be confined is stopped, so no node runs without its boundary, and `Reset` returns its
id with the error. So is one whose start Docker did not confirm in time, which it may still finish. `Reset` compiles the spec first: a node whose spec cannot be made keeps its container. It uses the
hostnames the deploy pinned.
`RunningNamespaces` resolves the namespaces of the nodes that run and leaves the others out.

`PauseAll` freezes every container through `Deployer.Pause` and `ResumeAll` thaws them, all at once. A call
that fails on a container that is not in the state to leave, one that has exited, is gone, or is already
frozen or thawed, has nothing to do; any other failure is in the error, with its node. `PauseAll` also says whether any node is frozen, or may be, when Docker answered neither the call nor the question. Docker holds which
containers are frozen. A frozen container keeps its namespaces, its management port and its address, so the
boundary is not touched.

Each Docker call of these operations is bounded by `CleanupTimeout`, but for the one that makes a new container, which copies its files too.

### Teardown

`Teardown` revokes the actor tokens, then stops and removes the containers all at once, each
Docker call bounded by `CleanupTimeout`, so it takes as long as the slowest one. A node
given a command or a script, by the scenario or by Heracles, runs it under Docker's init, which ends it at once
on a stop. An image left to its own command keeps PID 1, since it may bring its own init, and so does the
runner, which ends on SIGTERM: started by an init that is not root, it would lose the `NET_RAW` of a GOOSE
node. Docker thaws a frozen container as it stops it, so its processes get the stop's grace period too. A stop that fails before a removal that succeeds is a `WARN`. If a container cannot be removed, the error says how many survive,
and the boundary and the network that confine it stay; the next deploy sweeps it and takes both over.
Only when no container is left are the egress rules removed and the network deleted.

### OpenPLC programs

`ProvisionOpenPLCNodes` reads each openplc node's program archive; an Editor project is first
compiled by `OpenPLCCompiler.Program` in a one-shot container with no network and no capability, unless
the compiler remembers the same project under the same image. Each program is then handed to its
runtime through the REST API at the container's address: wait for the API, create a framework
account with a fresh random password, log in, upload. The runtimes build their programs together,
and all are started once every build has ended. The runtime keeps the program it built in its container and
starts it by itself whenever the container starts again, so only a new container needs this.

`WaitVMsReady` waits for the guests of the vm nodes, which boot side by side. A node of either kind whose
container has exited is left out.

## Boundaries

```mermaid
flowchart TB
    subgraph orchestration
        O[Orchestrator]
        SE[session]
    end
    subgraph domain
        DEP[deployment.Manager]
        SC[scenario]
        MED[medium]
    end
    subgraph adapters
        DOC[docker.Client]
        NFT[nftables.Client]
        NL[netlink.Client]
    end
    O --> DEP
    SE --> DEP
    SE -->|GuestMounts| MED
    DEP --> SC
    DEP -->|Deployer| DOC
    DEP -->|EgressRules| NFT
    DEP -->|EgressRules| NL
    DEP -->|HTTPS| PLC[OpenPLC runtime REST API]
```

- **Configuration.** The package reads no file. The orchestrator fills `ManagerConfig` from
  [`[deployment]`](../../../config-reference.md#deployment) (`images`,
  `failure_log_lines`, `openplc_step`, `openplc_compile_timeout`, `openplc_project_max_bytes`,
  `default_pids_limit`, `bind_mount_allowlist`, `dns_blackhole`, `published_port_address`,
  `pull_always`, `cleanup_timeout`, and
  `opcua_key_bits` and `opcua_certificate_validity` for `EnsureOpcuaPKI`),
  [`[hardware]`](../../../config-reference.md#hardware) (image, idle command, devices, handshake
  timeout), [`[logging]`](../../../config-reference.md#logging) (compiled into every runner spec)
  and [`[signal]`](../../../config-reference.md#signal) (`exchange_timeout`).
- **Host resources.** Containers, images, one bridge network per scenario and one-shot probe and
  compile containers, through Docker, each named and labelled with the home id (above); nftables rules and bridge port flags, through
  `EgressRules`; files under the scenario's spec directory (`var/`) and, in `Layout.PKIDir`, the OPC UA PKI
  (the CA, and each node's certificate and key in `nodes/`); the devices of `[hardware.devices]`.
- **Logging.** The package logs at `DEBUG` a node that gets no egress grant because it does not run, and at
  `WARN` a one-shot container that cannot be removed and a container removed without a clean stop, through the logger the context carries
  (see [logging](../logging.md)). Progress of `Deploy`, `BuildImages`, `WaitVMsReady`,
  `ProvisionOpenPLCNodes` goes to the caller's `report` function; failures are returned.
  The `Recorder` receives each copied and staged file with the `ctx` of the deploy that wrote it.

### Published host ports

`HostBindings(nodes, addr)` turns the nodes' published ports into the `HostBinding`s a deploy opens: the publish address every node binds to, the host port and the protocol, each with its node (`NodeBinding`). `PortProbe` is the port orchestration probes the host through (`adapters/host.PortProber`). `DeviceClaims(nodes, inventory)` lists the devices the nodes use as [claims](medium.md) by their path on the host. The orchestration checks, claims and releases; the package does no I/O here.

### Names and labels on a shared daemon

Several Heracles instances, one per home, may share a Docker daemon (a developer's instance next to
the e2e suite's, or two `HERACLES_HOME`s). Scenario ids are unique only within one scenarios
directory, so two homes may both run `demo`. `HomeID(scenariosDir)` gives each instance a stable
id: the first 8 hex digits of the SHA-256 of the absolute, cleaned scenarios directory
(`paths.scenarios_dir`, `<home>/scenarios` for a home). It is derived, never stored, so it needs no
file in the home, and the container image, which mounts the home at its host path, gets the same id
as a native run of that home; copying a home never duplicates it. A moved home, or a changed
`paths.scenarios_dir`, gets a new id, and its old resources become another home's: the Docker page
shows them, and they can be removed there.

The id goes into every name and label:

| Resource | Name | Labels |
| :--- | :--- | :--- |
| Node container | `heracles-<home>-<scenario>-<node>` | `heracles.home`, `heracles.scenario`, `heracles.node` |
| Scenario network | `heracles-<home>-<scenario>-net` | `heracles.home`, `heracles.scenario` |
| Device probe of a deploy | `heracles-<home>-<scenario>-device-probe-<random>` | `heracles.home`, `heracles.scenario` |
| Device probe of the diagnostics | `heracles-<home>-device-probe-<random>` | `heracles.home` |
| OpenPLC compile | `heracles-<home>-openplc-compile-<random>` | `heracles.home` |

`Sweep` removes only the containers carrying both this home's and this
scenario's labels, so a deploy never removes another home's scenario of the same id; a `Manager`
with no home id refuses to sweep, since that would match every home. The Docker bridge of a
scenario network is named by the daemon after the network id (`br-<id>`), and every veth, bridge,
tap and vcan interface the media create lives inside a node's network namespace, so no kernel
interface name depends on the scenario id. The firewall rules live in the home's own nftables table
(see [adapters/nftables](../adapters/nftables.md)).

## Invariants and errors

- Every node gets every capability dropped but those its runtime needs, those it authors and the
  `NET_RAW` of a GOOSE binding, `no-new-privileges` unless it sets
  `allow_new_privileges`, and a process limit; network nodes forward, every other node has
  forwarding pinned off. IPv6 is off in every node: scenario networks are IPv4 only, and the node's
  firewall would not see it.
- A bind of a host folder must sit under `bind_mount_allowlist` and outside a fixed denylist
  (`/etc`, `/root`, `/boot`, `/sys`, `/proc`, `/dev`, `/run`, `/var/run`, `/var/lib/docker`, and
  `/`), both as written and after resolving symlinks, and one whose links cannot be followed is refused.
  It may neither be inside nor contain a folder of `OwnDirs` (the home, the scenarios directory, the
  trash), where a node could write any scenario's sources and read their passwords and keys. A
  Heracles in a container sees only its home, so there a link elsewhere on the host is not followed:
  the path is checked as written. A mounted path that does not exist fails the start of its node.
- A bind's scenario file, a script, an FMU and a vm disk must stay under their root, also through symlinks.
- The PKI's folders are open to their owner alone (`0700`), and so is the CA's key (`0600`), which no
  node mounts. A node's key is readable by any user inside its container, where the runner is unprivileged.
- Every compiled spec (runner, openplc, vm) is mounted read-only at `/heracles/spec.json`; a vm's
  disk and USB image are mounted read-only too, and QEMU keeps the guest's writes in an overlay.
- A hardware-in-the-loop device missing from the inventory fails the node.
- A node with no internet egress resolves through the DNS blackhole, when one is configured; an
  allowlist node also gets
  its pinned names in `/etc/hosts`. An `actor` node's model endpoint and token always point at
  the model proxy, whatever the node authored.
- After a failed `Deploy`, `Teardown` finds everything it started.
- A vm needs a wired interface with an address, cabled or not, an address on every linked
  interface, a free address in each subnet for its DHCP server, and a gateway on a wired subnet.
- Errors name the node and wrap the adapter's error; a container started again or reset that exits before
  getting an address is reported with its exit code and the tail of its log.

## Tests

T1 and T2 tests run against a fake `Deployer`, a fake `EgressRules` and an `httptest` OpenPLC
runtime, next to each source file (`*_test.go`). T4 tests (`*_integration_test.go`, build tag
`integration`) deploy real containers and wire real links; they need Docker and, for most, root.
`deployment_test.go` checks the home id derivation (a fixed vector, a relative path, two spellings
of one directory), the home in every name and label, the per-home sweep and the refusal of a
manager without a home. The integration tests use their own home id (`itestdeploy`), so their
sweeps never reach a running instance; `TestTwoHomesShareADaemonIntegration` deploys one scenario id
from two homes on one daemon and checks the first home's container survives the second deploy.
`hostports_test.go` covers the expansion of the published ports with the tcp default.
