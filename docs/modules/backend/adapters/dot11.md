# adapters/dot11

## Purpose

`backend/adapters/dot11` is the host's 802.11 driver. It loads the `mac80211_hwsim` kernel module with one simulated radio per wireless interface of a scenario, discovers the radios, moves a whole radio (a wiphy) into a node's network namespace under the name its node gives it, and validates, renders, starts and stops the `hostapd` and `wpa_supplicant` daemons that run on it. It also puts a radio in monitor or mesh point mode. It sits in the adapter layer. `domain/medium/wifi` drives it for the simulated radios and `domain/medium/hardware` for a real card lent to a node: `hostapd` cannot tell a simulated wiphy from a real one, so one driver serves both. `domain/scenario` reuses its frequency check. It calls the host binaries `modprobe`, `iw`, `hostapd` and `wpa_supplicant` (no Go SDK drives them), generic netlink and rtnetlink through `vishvananda/netlink`, and [`adapters/internal/nsthread`](internal/nsthread.md) to act inside a namespace. Addressing a moved radio's interface belongs to `adapters/netlink`, and so does the interface-name check it reuses (`ValidateIfaceName`).

Every public method takes a `context.Context` and traces its outcome at `TRACE` on the logger the context carries; a daemon that has to be killed after ignoring `SIGTERM` is a `DEBUG` line. Errors are returned wrapped, and the callers log the outcome (see [logging](../logging.md)).

## Data model

```mermaid
classDiagram
    class Client {
        -opts Options
        +Reset(ctx) error
        +Load(ctx, n) error
        +Unload(ctx) error
        +DiscoverRadios(ctx) Radio list
        +FindRadios(ctx, macs) Radio map
        +PlaceRadio(ctx, radio, netnsPath, iface) error
        +StartAP(ctx, node, netnsPath, iface, cfg) Stop, error
        +StartStation(ctx, node, netnsPath, iface, cfg) Stop, error
        +JoinMesh(ctx, node, netnsPath, iface, cfg) Stop, error
        +SetMonitor(ctx, netnsPath, iface, freqMHz) error
        +SetMeshPoint(ctx, netnsPath, iface) error
    }
    class daemon {
        -proc Process
        -reaped channel
        -dir string
        -stopTimeout Duration
        -stop() escalated, error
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
    Client ..> daemon : starts
    Client ..> Radio : discovers and moves
    HostapdConfig *-- Security
    StationConfig *-- Security
    MeshConfig *-- Security
    Security o-- EnterpriseSecurity : enterprise modes only
```

| Type | Role |
| :--- | :--- |
| `Options`, `Client` | The driver, built once by `cmd/heracles` with the work dir, the module name, the daemon timings and the wait for a moved radio. |
| `Radio` | A wiphy as seen in sysfs: its name (`phy3`), its index (its identity in nl80211, kept across a namespace move), its first interface and its permanent MAC. |
| `HostapdConfig`, `StationConfig`, `MeshConfig` | What an access point announces and accepts, the network a station joins, the 802.11s mesh a radio joins. |
| `Security`, `SecurityMode`, `EnterpriseSecurity`, `EAPMethod` | Authentication and encryption: `open`, `wep`, `wpa2-psk`, `wpa3-sae`, `wpa2-enterprise`, `wpa3-enterprise`; the enterprise block carries the RADIUS server for the access point and the EAP method and credentials (`tls`, `peap-mschapv2`, `ttls-mschapv2`) for the station. |
| `daemon`, `Stop` | A running daemon, and the function its start returns to end it. The caller keeps the `Stop`; the client tracks nothing, so equal node and interface names in two scenarios never meet. |

The configuration types mirror the scenario's radio model; `domain/medium` converts the authored values (`AccessPoint`, `Security`), and the security mode names are the scenario's own spellings.

## Data flows

### Starting a daemon

```mermaid
flowchart TD
    A["StartAP, StartStation or JoinMesh"] --> D["create a fresh dir under work_dir"]
    D --> E["validate the config, write ACL or EAP files, render and write the config"]
    E -- error --> R["remove the daemon's dir"]
    E --> F["fork the daemon from a thread inside the node namespace"]
    F -- error --> R
    F --> G{"alive after daemon_start_grace?"}
    G -- "no: exited" --> R2["error quoting the daemon log tail"] --> R
    G -- yes --> H["return its Stop"]
    R --> X[error]
```

The daemon's dir holds the rendered config, the MAC allow or deny list, the EAP certificates and key, and the daemon's log, all owner-only. A daemon is a child process with an empty environment, its own process group, `SIGKILL` if the backend dies, and `CAP_NET_ADMIN` and `CAP_NET_RAW` raised into its ambient set: a capability set on the `heracles` binary is not inherited across `exec`. A daemon that exits within the start grace rejected its config, and the error quotes the printable tail of its log. For a 5 GHz access point the error adds that the host's Wi-Fi country must be set (`iw reg set`): without one the kernel forbids transmitting there. The driver never sets it, because it applies to every radio of the host.

The `Stop` sends `SIGTERM`, kills the daemon after `daemon_stop_timeout`, waits until it is reaped, then removes its dir. It is safe to call again: a daemon already gone is no error. `Reset`, called once at startup, removes the dirs a crashed run left.

### Placing a radio in a node

```mermaid
sequenceDiagram
    participant W as domain/medium/wifi
    participant D as dot11.Client
    participant K as kernel
    participant N as adapters/netlink
    W->>D: Load(n)
    D->>K: refuse if mac80211_hwsim is resident, then modprobe radios=n
    W->>D: FindRadios(macs)
    D->>K: read /sys/class/ieee80211, until every one is there
    W->>D: PlaceRadio(radio, /proc/pid/ns/net, iface)
    D->>K: iw phy set netns pid
    D->>K: nl80211 GET_INTERFACE dump inside the namespace, polled
    D->>K: rename the interface to iface
    W->>N: address the interface
    W->>D: StartAP, StartStation, JoinMesh or SetMonitor
```

`Load` refuses a module that is already loaded, because `modprobe` would keep the resident radio count and succeed. When `modprobe` fails, or its context ends, `Load` removes the module, whatever became of the context. The kernel returns a radio to the host some time after the namespace it was in dies, so `FindRadios` looks again for the ones missing until the same wait as for a moved radio runs out, and then returns the others with an error naming those. `iw` addresses a namespace only by PID, so `PlaceRadio` accepts only a `/proc/<pid>/ns/net` path. When a wiphy moves, the kernel renames any of its interfaces whose name is already taken in the target namespace, so the interface is found by wiphy index, through an nl80211 dump issued from a thread inside that namespace; none found yet is retried until the wait runs out, more than one is refused.

### Monitor and mesh point modes

`SetMonitor` and `SetMeshPoint` run on a thread inside the namespace, with `iw` as a child there and the link state changed through a netlink handle opened on that thread. Monitor mode follows the only order the kernel accepts: link down (mac80211 does not retype a running interface to monitor), type monitor, link up, then the frequency (a wiphy takes a monitor channel only once a monitor interface runs). A mesh radio is typed while down, before it is addressed: `wpa_supplicant` would otherwise switch a station interface to mesh point by cycling the link, which drops the routes through it, the default route included.

## Boundaries

- **Configuration:** the caller passes the [`[wireless]`](../../../config-reference.md#wireless) keys `work_dir`, `daemon_stop_timeout`, `daemon_start_grace`, `daemon_log_tail_bytes`, `radio_rename_timeout` and `radio_rename_poll_interval`, and the [`[diagnostics]`](../../../config-reference.md#diagnostics) key `hwsim_module`. 
- **Host resources:** the `mac80211_hwsim` module (host-global: one wifi scenario at a time); wiphys moved between namespaces; `hostapd` and `wpa_supplicant` processes; `/sys/module` and `/sys/class/ieee80211`; files under `work_dir`.
- **Capabilities:** `iw` gets `CAP_NET_ADMIN` and `modprobe` gets `CAP_SYS_MODULE` in their ambient set only when the backend holds them, so a missing grant fails the command with its own error.

## Invariants and errors

- Every daemon has its own dir under `work_dir`; a node or interface name that holds a path separator is refused.
- An access point and a station of the same security mode use the same key management: `WPA-EAP-SHA256` for `wpa3-enterprise`, `WPA-EAP` for `wpa2-enterprise`.
- Every value written into a daemon config is validated first: interface and bridge names, SSID and mesh ID of 1 to 32 bytes without newline, carriage return, NUL or double quote, passphrases by mode (WEP 5 or 13 characters, WPA 8 to 63, printable ASCII), MAC-48 lists, RADIUS `host:port`, and an enterprise block present exactly for enterprise modes.
- Accepted frequencies are whole MHz: 2412 to 2472 MHz in 5 MHz steps and 2484 MHz (channels 1 to 14), and 5160 to 5885 MHz in 5 MHz steps. A mesh is open or SAE; `wpa2-psk` also renders SAE.
- A failed start and a stopped daemon leave no dir, so no secrets. Only a backend killed while a daemon runs leaves one behind, until the next start.
- A failed `Stop` can be called again.

## Tests

T1 tests sit next to the code (`*_test.go`): renderers and validation for every mode and rejection, the channel table, sysfs discovery over an in-memory file system, nl80211 message parsing, the monitor and mesh sequences over recorded operations, daemons that are shell processes, and the client's cleanup on failure. T4 tests (`client_integration_test.go`, build tag `integration`) need root. With the daemons installed, `hostapd` and `wpa_supplicant` accept the rendered `wpa3-enterprise` configs. With the `mac80211_hwsim` module too: load, placement with a name collision, access point, MAC allowlist, monitor, mesh point, a station with the wrong passphrase, and a two-radio mesh. `client.go` holds the host calls and is excluded from the coverage measure.
