# domain/medium/wifi

## Purpose

`domain/medium/wifi` is the simulated Wi-Fi medium, in the domain layer. `BuildPlan` derives from
the scenario's nodes and links the simulated radios and the pairs of radios each wireless link
joins; `Manager` realises that plan on `mac80211_hwsim` radios and their `hostapd` and
`wpa_supplicant` daemons. `orchestration` builds both and gives the host's hwsim module to one
scenario at a time, through the [`medium`](../medium.md) `Claims`; `orchestration/session`
drives the `Manager` through the [`domain/medium`](../medium.md) roles. The package reaches the
host only through two ports, `Driver` (satisfied by [`adapters/dot11`](../../adapters/dot11.md))
and `Links` (satisfied by [`adapters/netlink`](../../adapters/netlink.md)), and reads the
authored model from [`schema`](../../schema.md).

hwsim delivers every frame between its radios: the medium reproduces the 802.11 protocol
(association, security, mesh, monitor mode), not a radio channel. A radio that names a host
port (`schema.Radio.Port`) is a real card and belongs to the `hardware` medium, not to this one.

The per-function reference is in the package's Go documentation
(`go doc heracles/backend/domain/medium/wifi`).

## Data model

```mermaid
classDiagram
    class Plan {
        +List~RadioSpec~ Radios
    }
    class RadioSpec {
        +string Node
        +string MAC
        +string Name
        +string IfaceMAC
        +Radio Radio
        +string Address
        +string Gateway
        +List~string~ Routes
    }
    class Manager {
        +Active() bool
        +Prepare(ctx) error
        +Attach(ctx, netnsByNode, report) Fault[]
        +DetachNode(ctx, node, netnsByNode) Fault[]
        +Teardown(ctx) error
    }
    class Driver {
        <<interface>>
        +Load(ctx, n) error
        +FindRadios(ctx, macs) map
        +PlaceRadio(ctx, radio, netnsPath, iface) error
        +StartAP(ctx, node, netnsPath, iface, cfg) Stop, error
        +Unload(ctx) error
    }
    class Links {
        <<interface>>
        +AssignAddress(ctx, spec) error
    }
    class Ledger
    Plan *-- RadioSpec
    Manager *-- Plan
    Manager *-- Ledger
    Manager o-- Driver
    Manager o-- Links
```

| Type | Role |
| :--- | :--- |
| `Plan` | A scenario's simulated radios, in hwsim load order. |
| `RadioSpec` | One simulated wireless interface: its node, its hwsim MAC (`02:00:00:00:<index>:00`, the identity that finds it on the host), the interface name and effective MAC, the authored `schema.Radio`, and its address, gateway and routes. |
| `Manager` | Applies a `Plan` to the host and records on a `medium.Ledger` the radios it placed and how to stop every daemon, tagged with the node and the interface. |
| `Driver`, `Links` | The ports to the 802.11 adapter (module, radios, daemons) and to the netlink adapter (address). |

## Data flows

### Building the plan

```mermaid
flowchart TD
    A["nodes"] --> B["for each node, each interface"]
    B --> C{"simulated radio?"}
    C -- "no: wired, or real card" --> B
    C -- yes --> D["RadioSpec with hwsimMAC of its index, address, gateway if in subnet"]
    D --> B
```

`BuildPlan` is pure: it does no I/O and does not log. Every simulated radio gets a `RadioSpec`,
whether or not a link references it, so an unlinked monitor radio is still placed. A radio takes
the node's gateway and routes (`schema.Node.GatewayRoutes`) only when its address lies in the
gateway's subnet and it is not a monitor. Which station joins which access point is decided on the air,
by SSID and security; `scenario.DeployProblems` reports a link whose radios cannot associate.

### Deploying the radios

```mermaid
sequenceDiagram
    participant S as orchestration/session
    participant M as Manager
    participant D as Driver
    participant L as Links
    S->>M: Prepare(ctx)
    M->>D: Load(n radios)
    Note over S: nodes are deployed
    S->>M: Attach(ctx, netnsByNode, report)
    M->>M: the radios of nodes that run, not placed yet
    M->>D: FindRadios, by MAC
    loop each of them
        M->>D: PlaceRadio, under the authored name
        opt mesh radio
            M->>D: SetMeshPoint
        end
        M->>L: AssignAddress
        M->>D: StartAP, StartStation, SetMonitor or JoinMesh
        M->>M: ledger records the radio and the daemon's Stop
    end
```

`Prepare` loads hwsim with one radio per `RadioSpec`, before the nodes exist. `Attach` finds each
host radio by its hwsim MAC, places it in its node's namespace under the authored name, addresses
it, and starts the daemon of its
role; it then reports the radio to the caller's `report` (`radio <node>:<iface> started as <role>`). A node that is not in `netnsByNode` does not run: its radios
stay on the host, and a station whose access point is one of them keeps looking for it. A mesh radio becomes a mesh point while still down, so `wpa_supplicant` never cycles the link
and drops its routes. A radio that
fails is the fault of its node, and the others are placed all the same.

### A node that ends and comes back

`DetachNode(ctx, node, ...)` serves a node that was stopped or has exited: it stops the node's daemons. They are
host processes in the node's namespace, which would otherwise keep the access point on the air and the
namespace alive; once they are gone the kernel destroys the namespace and returns its radios to the host. The
next `Attach` places the node's radios in its new namespace, as at the deploy, and leaves alone the radios
already placed. The kernel returns a radio some time after the namespace dies, so `FindRadios` waits for it.
A daemon that would not stop stays on the ledger, for the next `DetachNode` or `Teardown`
to try again.

### Teardown

`Teardown` releases the ledger, stopping every daemon newest first, then unloads hwsim if
`Prepare` loaded it, which destroys the radios. Both steps run even if the context is cancelled, every step is attempted, and
the first error is returned.

## Boundaries

- **Configuration.** The package reads no configuration: the
  [`[wireless]`](../../../../config-reference.md#wireless) keys configure the `dot11` adapter.
- **Host resources**, all through the ports: the `mac80211_hwsim` kernel module, the hwsim wiphys
  moved into node network namespaces, their interface names, MACs, addresses and routes, and one
  `hostapd` or `wpa_supplicant` process per radio that has a daemon.
- **Logging.** The package does not log: every failure is returned
  to the session, which logs it; the adapters trace each host call.

## Invariants and errors

- The radios of a `Plan` are in hwsim load order, and `RadioSpec.MAC` is the MAC hwsim gives the
  radio at that index.
- With an empty plan, `Active` is false and every `Manager` method is a no-op.
- `Attach` finds the host radios before moving any; each failure is a `medium.Fault` of the radio's node,
  whose error names the node and the radio.
- A radio is tried once until its node is detached, also when it was not found or a step of its `Attach` failed.
- `Teardown` is best-effort and not cancelled by its context.
- A `Manager` is driven by one goroutine at a time.

## Tests

- T1 and T2, in `plan_test.go` and `manager_test.go`: the plan derivation, and
  the `Manager` against a fake `Driver` and `Links` that records the resulting host state, with
  every failing step and the teardown after it.
- T4, in `manager_integration_test.go` (`//go:build integration`, root, `mac80211_hwsim`, `iw`,
  `hostapd`, `wpa_supplicant`): an access point and a station on real hwsim radios associate in
  each security mode.
