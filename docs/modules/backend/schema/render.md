# schema/render

## Purpose

`backend/schema/render` turns validated [`schema`](../schema.md) values into the text a `network`, `proxy` or `dns` node runs: the `/bin/sh` entrypoint of a network node (bridge, VLANs, mirrors, NAT, firewall, rate limits, WireGuard, and the FRR configuration it embeds), the `socat` script of a proxy node and the `dnsmasq` script of a dns node. It is a leaf of the backend: it imports only `schema` and the Go standard library, performs no I/O, never fails and does not log (its callers log, see [logging](../logging.md)). `domain/deployment` writes its output into the scenario's spec directory and runs it as the node's command or entrypoint; `api` returns the network script to the editor's preview (`PreviewNetworkScript`) without deploying anything.


## Data model

The package defines no exported type: its inputs are `schema` types and its outputs are strings. Internally, each script is a list of lines built by one function per section.

```mermaid
classDiagram
    class NetworkDeviceConfig {
        <<schema>>
        Vlans, STP, Mirrors
        Router, Firewall, Routes, NAT, Dnat
        ForwardAllow, LogDrops, RateLimit
        VPN, Routing, CustomLines
        +Bridges() bool
        +RunsFRR() bool
    }
    class RoutingConfig {
        <<schema>>
        RouterID
        OSPF, OSPF6, BGP, RIP, RIPng, ISIS
        VRRP
    }
    class ProxyConfig {
        <<schema>>
        Upstream, Ports
    }
    class ipFamily {
        v6
        frr, afi, iproute
        iptables, icmp
    }
    class vrrpMacvlan {
        parent, name, mac
        addrs
    }
    class render {
        <<package>>
        +NetworkScript(config) string
        +ProxyScript(config, upstreamIP) string
        +DNSScript(addresses) string
    }
    NetworkDeviceConfig o-- RoutingConfig
    render ..> NetworkDeviceConfig : reads
    render ..> ProxyConfig : reads
    render ..> ipFamily : per address family
    render ..> vrrpMacvlan : per VRRP family
```

| Type | Role |
| :--- | :--- |
| `schema.NetworkDeviceConfig` | The structured behavior of a network node; `Bridges` decides switch or router, `RunsFRR` whether FRR starts. |
| `schema.RoutingConfig` | The FRR protocols and VRRP instances, rendered into `frr.conf`. |
| `schema.ProxyConfig` | A proxy's upstream and ports; the upstream address arrives separately, already resolved by the deployer. |
| `ipFamily` | One address family's keyword in each tool the renderers drive (FRR, iproute2, iptables); `ipFamilies` lists IPv4 then IPv6. |
| `vrrpMacvlan` | The macvlan carrying one family of a VRRP instance, with the virtual MAC of RFC 5798 (`00:00:5e:00:01:<vrid>` for IPv4, `00:00:5e:00:02:<vrid>` for IPv6). |

## Data flows

### Network script

```mermaid
flowchart TD
    A["NetworkScript(config)"] --> H["set -e"]
    H --> B{"Bridges()?"}
    B -- yes --> BR["br0 with STP and VLAN filtering, port loop"]
    B -- no --> M
    BR --> M[mirror loop]
    M --> N["NAT masquerade, DNAT and hairpin"]
    N --> V["VLAN sub-interface loop, routers only"]
    V --> VR[VRRP macvlan loop]
    VR --> F{"RunsFRR()?"}
    F -- yes --> FR["enable daemons, write frr.conf, start FRR"]
    F -- no --> FW
    FR --> FW["FORWARD chain, iptables and ip6tables"]
    FW --> RL[rate-limit loop]
    RL --> VPN["wg0.conf and wg-quick up"]
    VPN --> C[custom lines]
    C --> S[exec sleep infinity]
```

Each section renders nothing when its fields are empty, so an empty config is a plain switch. The order follows the dependencies between sections: the loops creating the VLAN sub-interfaces and the VRRP macvlans, which may stack on them, start before FRR, whose routes and VRRP instances use them. The custom lines come last, before the sleep that keeps the container alive. Authored values that reach a command line pass through `shQuote` and stay one shell word. The `frr.conf` and `wg0.conf` contents go through quoted heredocs, which the shell does not expand.

### Applying configuration as links appear

```mermaid
flowchart TD
    T["every second, in the background"] --> E{"interfaces present?"}
    E -- no --> T
    E -- yes --> K{"instance key already applied?"}
    K -- yes --> T
    K -- no --> R["delete own filter, add it again"]
    R --> OK{all steps succeeded?}
    OK -- yes --> REC[record the key]
    OK -- no --> T
    REC --> T
```

The deployer wires a node's links after its container starts, so the bridge ports, the VLAN sub-interfaces, the VRRP macvlans, the mirrors and the rate limits are applied by background loops. A bridge port and a `tc` rule are applied once per interface instance: the loop remembers the key it last applied in a shell variable, so a recreated interface is configured again while an operator's later change stays. The key is the inode of the interface's `/sys/class/net` entry, which every instance gets anew; a recreated interface may take back the `ifindex` of the old one. The state lives in the loop's memory rather than under `/run`, which would survive a `docker restart` while the kernel state does not. Every step is chained with `&&`, so a failure leaves the key unrecorded for the next tick instead of ending the script under `set -e`. A sub-interface or macvlan is created when its parent exists and it does not, and deleted again if one of its steps fails.

### FRR

`frrBlock` fails the script when the image has no FRR, enables in `/etc/frr/daemons` the daemons the configured protocols need (zebra and staticd always run), writes `frr.conf`, starts FRR and follows its log onto the script's output. `frr.conf` holds the static routes for `staticd`, then the shared filters and one section per protocol. Every `redistribute connected` goes through the route map `HERACLES-CONNECTED`, which keeps Docker's management subnet on `eth0` out of the routing domain. BGP neighbors are activated only in their own address family, with exact-match prefix lists. When a static route is a default route, Docker's default via `eth0` is removed first in that family, because the kernel route would otherwise outrank the one from `staticd`.

### Deploy and preview

```mermaid
sequenceDiagram
    participant D as domain/deployment
    participant A as api
    participant R as schema/render
    participant N as node container
    D->>R: NetworkScript, ProxyScript or DNSScript
    R-->>D: script text
    D->>D: write it under the scenario's spec directory
    D->>N: mount it and run it with /bin/sh
    A->>R: NetworkScript(config) for PreviewNetworkScript
    R-->>A: script text, returned to the editor
```

A proxy script runs one `socat` listener per port, each dialing the upstream address the deployer resolved, never the name. A dns script runs `dnsmasq` in the foreground, authoritative only (no upstream, no `/etc/hosts`), logging every query, with one host record per name in name order; every other name gets NXDOMAIN.

## Boundaries

- **Callers:** `domain/deployment` (`stageNetworkScript`, `stageProxyScript`, `stageDNSScript`) and `api` (`PreviewNetworkScript`). The preview renders a config that has not been validated; its output is only shown, never run.
- **Configuration:** none. The package reads no `config.toml` key.
- **Host resources:** none. The scripts it renders act inside the node's container: interfaces and `br0`, `tc` filters, `iptables` and `ip6tables` chains, `/etc/frr`, `/etc/wireguard`. IP forwarding is not set by the script, since `/proc/sys` is read-only in the container: `domain/deployment` sets it through the container's sysctls.

## Invariants and errors

- Every function is total and deterministic: the same input renders the same text, and map inputs are rendered in sorted order.
- An authored value that reaches a shell command line is single-quoted; values written into `frr.conf` and `wg0.conf` rely on `domain/scenario` validation to be single tokens without line breaks.
- DNAT rewrites only traffic addressed to the node itself (`-m addrtype --dst-type LOCAL`), and each forward's hairpin masquerade matches only its own destination.
- The FORWARD chain is default-drop in both families as soon as `Firewall`, `ForwardAllow` or `LogDrops` is set; an allow rule renders only in the family of its addresses, in both when it names none.
- Mirrors take the lowest `tc` priorities and end in `continue`, so a rate limit on the same port still sees the packet. A policer's burst is one second of traffic in bytes, at least one Ethernet frame (1514 bytes).
- A node with both NAT and a VPN is masqueraded once, by the NAT rule: `wg0.conf` has no `PostUp` or `PostDown`.
- Nothing returns an error. A script that cannot apply (an image without FRR, a step the kernel refuses) fails or retries inside the container, where its output reaches the node's log.

## Tests

Tier 1 only, in `backend/schema/render/*_test.go`, one test file per source file: exact output for each section, a golden `frr.conf` for a router authoring every protocol (`testdata/full_frr.conf`), the section order, and quoting of hostile values. The package has no adapter, wire or host boundary; `domain/deployment` and `domain/scenario` call it in their own tests, and the integration-tagged topology tests of `orchestration/session` check the scripts it renders for full scenario topologies.
