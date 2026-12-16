# adapters/dot11

## Purpose

`backend/adapters/dot11` is the host's 802.11 driver. It loads the `mac80211_hwsim` kernel module with one simulated radio per wireless interface of a scenario, discovers the radios, moves a whole radio (a wiphy) into a node's network namespace and finds the interface it carries there, and validates, renders, starts and stops the `hostapd` and `wpa_supplicant` daemons that run on it. It also puts a radio in monitor or mesh point mode. It sits in the adapter layer. `domain/medium/wifi` drives it for the simulated radios and `domain/medium/hardware` for a real card lent to a node: `hostapd` cannot tell a simulated wiphy from a real one, so one driver serves both. `domain/scenario` reuses its frequency check. It calls the host binaries `modprobe`, `iw`, `hostapd` and `wpa_supplicant` (no Go SDK drives them), generic netlink and rtnetlink through `vishvananda/netlink`, and [`adapters/internal/nsthread`](internal/nsthread.md) to act inside a namespace. Renaming and addressing a moved radio's interface belong to `adapters/netlink`, and so does the interface-name check it reuses (`ValidateIfaceName`).

Every public method takes a `context.Context` and traces its outcome at `TRACE` on the logger the context carries; a daemon that has to be killed after ignoring `SIGTERM` is a `DEBUG` line. Errors are returned wrapped, and the callers log the outcome (see [logging](../logging.md)). The API reference is generated from the package's doc comments.

## Data model

```mermaid
classDiagram
    class Client {
        -workDir string
        -hwsimModule string
        +Load(ctx, n) error
        +Unload(ctx) error
        +DiscoverRadios(ctx) Radio list
        +MovePhyToNetns(ctx, phy, netnsPath) error
        +RadioIface(ctx, netnsPath, radio, wait, poll) string
        +StartAP(ctx, node, netnsPath, iface, cfg) error
        +StartStation(ctx, node, netnsPath, iface, cfg) error
        +JoinMesh(ctx, node, netnsPath, iface, cfg) error
        +StopDaemon(ctx, node, iface) error
        +SetMonitor(ctx, netnsPath, iface, freqMHz) error
        +SetMeshPoint(ctx, netnsPath, iface) error
    }
    class supervisor {
        -stopTimeout Duration
        -startGrace Duration
        -daemons map of key to daemon
        -reserve(key) error
        -start(key, dir, logPath, cmd, launch) error
        -stop(key) stopped, escalated, error
    }
    class daemon {
        -proc Process
        -reaped channel
        -dir string
    }
    class Radio {
        +Phy string
        +Index uint32
        +Iface string
        +MAC string
    }
    class HostapdConfig {
        +SSID string
        +FrequencyMHz float64
        +Bridge string
        +HiddenSSID bool
        +MACAllowlist string list
        +MACDenylist string list
    }
    class StationConfig {
        +SSID string
    }
    class MeshConfig {
        +MeshID string
        +FrequencyMHz float64
    }
    class Security {
        +Mode SecurityMode
        +Passphrase string
        +Pmf bool
    }
    class EnterpriseSecurity {
        +RadiusServerAddr string
        +RadiusSharedSecret string
        +EAPMethod EAPMethod
        +Identity string
        +Password string
        +ClientCert string
        +ClientKey string
        +CACert string
    }
    Client *-- supervisor
    supervisor o-- daemon
    Client ..> Radio : discovers and moves
    HostapdConfig *-- Security
    StationConfig *-- Security
    MeshConfig *-- Security
    Security o-- EnterpriseSecurity : enterprise modes only
```

| Type | Role |
| :--- | :--- |
| `Options`, `Client` | The driver, built once by `cmd/heracles` with the work dir, the module name and the daemon timings. |
| `Radio` | A wiphy as seen in sysfs: its name (`phy3`), its index (its identity in nl80211, kept across a namespace move), its first interface and its permanent MAC. |
| `HostapdConfig`, `StationConfig`, `MeshConfig` | What an access point announces and accepts, the network a station joins, the 802.11s mesh a radio joins. |
| `Security`, `SecurityMode`, `EnterpriseSecurity`, `EAPMethod` | Authentication and encryption: `open`, `wep`, `wpa2-psk`, `wpa3-sae`, `wpa2-enterprise`, `wpa3-enterprise`; the enterprise block carries the RADIUS server for the access point and the EAP method and credentials (`tls`, `peap-mschapv2`, `ttls-mschapv2`) for the station. |
| `supervisor`, `daemon` | The running daemons, keyed by `(node, iface)`. A key is reserved before any file is written and untracked only once its process is reaped. |

The configuration types mirror the scenario's radio model; `domain/medium` converts the authored values (`AccessPoint`, `Security`), and the security mode names are the scenario's own spellings.

## Data flows

### Starting a daemon

```mermaid
flowchart TD
    A["StartAP, StartStation or JoinMesh"] --> B{"node and iface are single path elements?"}
    B -- no --> X[error]
    B -- yes --> C{"reserve (node, iface)"}
    C -- taken --> X
    C -- free --> D["create work_dir/node/iface"]
    D --> E["validate the config, write ACL or EAP files, render and write the config"]
    E -- error --> R["release the key, remove the work dir"]
    E --> F["fork the daemon from a thread inside the node namespace"]
    F -- error --> R
    F --> G{"alive after daemon_start_grace?"}
    G -- "no: exited" --> R2["error quoting the daemon log tail"] --> R
    G -- yes --> H[tracked]
    R --> X
```

Each start reserves its key first, so a second daemon on the same radio is refused (`errDaemonRunning`) before any file is touched. The work dir holds the rendered config, the MAC allow or deny list, the EAP certificates and key, and the daemon's log, all owner-only. A daemon is a child process with an empty environment, its own process group, `SIGKILL` if the backend dies, and `CAP_NET_ADMIN` and `CAP_NET_RAW` raised into its ambient set: a capability set on the `heracles` binary is not inherited across `exec`. A daemon that exits within the start grace rejected its config, and the error quotes the printable tail of its log.

`StopDaemon` sends `SIGTERM`, kills the daemon after `daemon_stop_timeout`, waits until it is reaped, then removes its work dir and the node directory once empty. Stopping a radio with no daemon is a no-op.

### Placing a radio in a node

```mermaid
sequenceDiagram
    participant W as domain/medium/wifi
    participant D as dot11.Client
    participant K as kernel
    participant N as adapters/netlink
    W->>D: Load(n)
    D->>K: refuse if mac80211_hwsim is resident, then modprobe radios=n
    W->>D: DiscoverRadios
    D->>K: read /sys/class/ieee80211
    W->>D: MovePhyToNetns(phy, /proc/pid/ns/net)
    D->>K: iw phy set netns pid
    W->>D: RadioIface(netns, radio)
    D->>K: nl80211 GET_INTERFACE dump inside the namespace, polled
    D-->>W: current interface name
    W->>N: rename and address the interface
    W->>D: StartAP, StartStation, JoinMesh or SetMonitor
```

`Load` refuses a module that is already loaded, because `modprobe` would keep the resident radio count and succeed. `iw` addresses a namespace only by PID, so `MovePhyToNetns` accepts only a `/proc/<pid>/ns/net` path. When a wiphy moves, the kernel renames any of its interfaces whose name is already taken in the target namespace, so the interface is found by wiphy index, through an nl80211 dump issued from a thread inside that namespace; none found yet is retried until the wait runs out, more than one is refused.

### Monitor and mesh point modes

`SetMonitor` and `SetMeshPoint` run on a thread inside the namespace, with `iw` as a child there and the link state changed through a netlink handle opened on that thread. Monitor mode follows the only order the kernel accepts: link down (mac80211 does not retype a running interface to monitor), type monitor, link up, then the frequency (a wiphy takes a monitor channel only once a monitor interface runs). A mesh radio is typed while down, before it is addressed: `wpa_supplicant` would otherwise switch a station interface to mesh point by cycling the link, which drops the routes through it, the default route included.

## Boundaries

- **Configuration:** the caller passes the [`[wireless]`](../../../config-reference.md#wireless) keys `work_dir`, `daemon_stop_timeout`, `daemon_start_grace` and `daemon_log_tail_bytes`, and the [`[diagnostics]`](../../../config-reference.md#diagnostics) key `hwsim_module`. The callers bound `RadioIface` with `radio_rename_timeout` and `radio_rename_poll_interval`.
- **Host resources:** the `mac80211_hwsim` module (host-global: one wifi scenario at a time); wiphys moved between namespaces; `hostapd` and `wpa_supplicant` processes; `/sys/module` and `/sys/class/ieee80211`; files under `work_dir`.
- **Capabilities:** `iw` gets `CAP_NET_ADMIN` and `modprobe` gets `CAP_SYS_MODULE` in their ambient set only when the backend holds them, so a missing grant fails the command with its own error.

## Invariants and errors

- At most one daemon per `(node, iface)`; a node or interface name that is not a single path element is refused, so the work dir stays under `work_dir`.
- Every value written into a daemon config is validated first: interface and bridge names, SSID and mesh ID of 1 to 32 bytes without newline, carriage return, NUL or double quote, passphrases by mode (WEP 5 or 13 characters, WPA 8 to 63, printable ASCII), MAC-48 lists, RADIUS `host:port`, and an enterprise block present exactly for enterprise modes.
- Accepted frequencies are whole MHz: 2412 to 2472 MHz in 5 MHz steps and 2484 MHz (channels 1 to 14), and 5160 to 5885 MHz in 5 MHz steps. A mesh is open or SAE; `wpa2-psk` also renders SAE.
- A failed start leaves no work dir, no secrets and no reservation; a stopped daemon leaves no work dir. Only a backend killed while a daemon runs leaves its directory behind.
- A daemon is untracked only once reaped: a failed signal or kill keeps it tracked, so a later stop can retry.

## Tests

T1 tests sit next to the code (`*_test.go`): renderers and validation for every mode and rejection, the channel table, sysfs discovery over an in-memory file system, nl80211 message parsing, the monitor and mesh sequences over recorded operations, the supervisor with shell processes as daemons, and the client's cleanup on failure. T4 tests (`client_integration_test.go`, build tag `integration`) need root, the `mac80211_hwsim` module and the daemons: load, move, rename collision, access point, MAC allowlist, monitor, mesh point, a station with the wrong passphrase, and a two-radio mesh. `client.go` holds the host calls and is excluded from the coverage measure.
