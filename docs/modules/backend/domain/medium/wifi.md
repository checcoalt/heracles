# domain/medium/wifi

## Purpose

`domain/medium/wifi` is the simulated Wi-Fi medium, in the domain layer. `BuildPlan` derives from
the scenario's nodes and links the simulated radios and the pairs of radios each wireless link
joins; `Manager` realises that plan on `mac80211_hwsim` radios and their `hostapd` and
`wpa_supplicant` daemons; `HostLock` gives the host's hwsim module to one scenario at a time.
`orchestration` builds the plan and the `Manager` and holds the `HostLock`; `orchestration/session`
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
        +List~Association~ Associations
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
    class Association {
        +string NodeA
        +string RadioA
        +string NodeB
        +string RadioB
    }
    class Manager {
        +Active() bool
        +Prepare(ctx) error
        +Attach(ctx, netnsByNode, report) error
        +Reapply(ctx, node, netnsPath) error
        +Teardown(ctx) error
    }
    class Driver {
        <<interface>>
        +Load(ctx, n) error
        +DiscoverRadios(ctx) List~Radio~
        +MovePhyToNetns(ctx, phy, netnsPath) error
        +StartAP(ctx, node, netnsPath, iface, cfg) error
        +StopDaemon(ctx, node, iface) error
        +Unload(ctx) error
    }
    class Links {
        <<interface>>
        +RenameIn(ctx, ref, to, wait, poll) error
        +AssignAddress(ctx, spec) error
    }
    class HostLock {
        +Claim(id) error
        +Release(id)
    }
    class Ledger
    Plan *-- RadioSpec
    Plan *-- Association
    Manager *-- Plan
    Manager *-- Ledger
    Manager o-- Driver
    Manager o-- Links
```

| Type | Role |
| :--- | :--- |
| `Plan` | The derived wireless shape of a scenario: every simulated radio in hwsim load order, and every wireless link's `Association`. |
| `RadioSpec` | One simulated wireless interface: its node, its hwsim MAC (`02:00:00:00:<index>:00`, the identity that finds it on the host), the interface name and effective MAC, the authored `schema.Radio`, and its address, gateway and routes. |
| `Association` | The two radios of one wireless link, keyed by node and interface. An ap/station link has the access point in A; a mesh link keeps the link's endpoint order. |
| `Manager` | Applies a `Plan` to the host and records a daemon stop for every placed radio on a `medium.Ledger`. |
| `Driver`, `Links` | The ports to the 802.11 adapter (module, radios, daemons) and to the netlink adapter (rename, address). |
| `RenameWait` | How long, and how often, to look for a moved radio's interface in its new namespace. |
| `HostLock` | Process-wide exclusion on hwsim: one scenario holds it, others get `ErrHostBusy`. |

## Data flows

### Building the plan

```mermaid
flowchart TD
    A["nodes, links"] --> B["for each node, each interface"]
    B --> C{"simulated radio?"}
    C -- "no: wired, or real card" --> B
    C -- yes --> D["RadioSpec with hwsimMAC of its index, address, gateway if in subnet"]
    D --> B
    B --> E["for each wireless link"]
    E --> F{"one ap and one station, or two mesh?"}
    F -- yes --> G["Association, access point in A"]
    F -- "no, or undeclared radio" --> H["error, no plan"]
```

`BuildPlan` is pure: it does no I/O and does not log. Every simulated radio gets a `RadioSpec`,
whether or not a link references it, so an unlinked monitor radio is still placed. A radio takes
the node's gateway and routes (`schema.Node.GatewayRoutes`) only when its address lies in the
gateway's subnet and it is not a monitor. The pairing check repeats the scenario validation, so a
link built elsewhere cannot mislabel a role.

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
    M->>D: DiscoverRadios
    loop each RadioSpec
        M->>M: check station has an access point, host radio and namespace exist
        M->>D: MovePhyToNetns, RadioIface
        M->>L: RenameIn to the authored name
        opt mesh radio
            M->>D: SetMeshPoint
        end
        M->>L: AssignAddress
        M->>D: StartAP, StartStation, SetMonitor or JoinMesh
        M->>M: ledger records StopDaemon
    end
```

`Prepare` loads hwsim with one radio per `RadioSpec`, before the nodes exist. `Attach` finds each
host radio by its hwsim MAC, moves it into its node's namespace, finds it there by wiphy (the
kernel may rename it), gives it the authored name and addressing, and starts the daemon of its
role; it then reports the radio to the caller's `report` (`radio <node>:<iface> started as <role>`). A mesh radio becomes a mesh point while still down, so `wpa_supplicant` never cycles the link
and drops its routes. If a radio fails, the daemons already started are stopped, newest first.

### Rebuilding one node

`Reapply(ctx, node, netnsPath)` serves a node whose container was rebuilt: it stops the node's
daemons, places the node's radios again in the new namespace and restarts them. On failure it
stops every daemon of the node again, so none of its radios is left half running. A node without
radios is a no-op. The ledger entries `Attach` recorded still stop the new daemons at `Teardown`.

### Teardown

`Teardown` releases the ledger, stopping every daemon newest first, then unloads hwsim, which
destroys the radios. Both steps run even if the context is cancelled, every step is attempted, and
the first error is returned.

## Boundaries

- **Configuration.** The package reads no configuration. `orchestration` builds its `RenameWait`
  from `radio_rename_timeout` and `radio_rename_poll_interval` in
  [`[wireless]`](../../../../config-reference.md#wireless); the other `[wireless]` keys configure
  the `dot11` adapter.
- **Host resources**, all through the ports: the `mac80211_hwsim` kernel module, the hwsim wiphys
  moved into node network namespaces, their interface names, MACs, addresses and routes, and one
  `hostapd` or `wpa_supplicant` process per radio that has a daemon.
- **Logging.** The package does not log: every failure, a failed rollback included, is returned
  to the session, which logs it; the adapters trace each host call.

## Invariants and errors

- The radios of a `Plan` are in hwsim load order, and `RadioSpec.MAC` is the MAC hwsim gives the
  radio at that index.
- With an empty plan, `Active` is false and every `Manager` method is a no-op.
- `Attach` checks a radio's preconditions (a station's access point in the plan, the host radio,
  the node's namespace) before moving it; on any failure it stops the daemons it started and
  returns an `attach wifi:` error naming the node and radio, joined with the rollback's error when
  a daemon could not be stopped.
- `Reapply` leaves the node with all its radios running or none; its errors start with
  `reapply wifi:`. A failed rollback's error is joined to the returned one.
- `Teardown` is best-effort and not cancelled by its context.
- `HostLock` holds one non-empty scenario id: `Claim` is idempotent for the owner, fails with
  `ErrHostBusy` for another scenario, and refuses an empty id; `Release` by a non-owner is a no-op.
  The lock is in-process: two backend processes on one host are not coordinated.
- A `Manager` is driven by one goroutine at a time; `HostLock` is safe for concurrent use.

## Tests

- T1 and T2, in `plan_test.go`, `manager_test.go` and `hostlock_test.go`: the plan derivation, and
  the `Manager` against a fake `Driver` and `Links` that records the resulting host state, with
  every failing step and its rollback.
- T4, in `manager_integration_test.go` (`//go:build integration`, root, `mac80211_hwsim`, `iw`,
  `hostapd`, `wpa_supplicant`): an access point and a station on real hwsim radios associate in
  each security mode.
