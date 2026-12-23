# schema

## Purpose

`backend/schema` is the data model of a validated Heracles scenario: the types a scenario is made of (nodes, interfaces, links, buses, network-device rules, dynamic routing, radios, canvas layout and annotations), the shared library entries (node types, protocol types), and the closed string enums those types use. Next to the types it holds their small predicates, the deterministic MAC of an interface, and the redaction and restoration of secret fields. It is a leaf of the backend: it imports only the Go standard library, performs no I/O and does not log (its callers log, see [logging](logging.md)). `domain/scenario` validates a descriptor into these types; every other layer reads them directly: `schema/render`, the domain mediums, capture and deployment, the orchestration session, management and model proxy, the API conversion, and `config`, which bounds its CAN default by `MaxCANBitrate`.


## Data model

```mermaid
classDiagram
    class Scenario {
        ID, Name, Description, Icon
        +HasActor() bool
        +Topology() Topology
    }
    class Topology {
        Signals, Nodes, Links, Buses
        Layout, BusLayout, Annotations
    }
    class Node {
        ID, Name, Type
        Runtime Runtime
        Gateway, Resolver
        Actor bool
        +Interface(name) Interface
        +EffectiveMAC(iface) string
        +GatewayRoutes(nodes) routes
        +HoldsHostHardware() bool
        +RunsNodeRunner() bool
    }
    class Interface {
        Name, Address, MAC
        +Wireless() bool
        +RealRadio() bool
    }
    class Radio {
        Port, Role, SSID
        Security RadioSecurity
    }
    class Link {
        A, B Endpoint
        AToB, BToA Conditioning
        Wireless bool
        +Kind() LinkKind
        +Conditioned() bool
    }
    class Endpoint {
        Node, Iface
    }
    class Bus {
        Name, Kind, Members
        CAN CANBus
    }
    class NetworkDeviceConfig {
        Vlans, Mirrors, Routes, NAT, Dnat
        ForwardAllow, RateLimit, Firewall
        VPN VpnConfig
        Routing RoutingConfig
        +Bridges() bool
        +RunsFRR() bool
    }
    class Runtime {
        <<enum>>
        +Valid() bool
        +RunsInContainer() bool
        +RunsProtocols() bool
    }
    Scenario ..> Topology : editable part
    Scenario *-- Node
    Scenario *-- Link
    Scenario *-- Bus
    Node *-- Interface
    Interface o-- Radio : wireless only
    Node --> Runtime
    Node o-- NetworkDeviceConfig : network nodes
    Link *-- Endpoint
    Endpoint ..> Interface : names
```

| Type | Role |
| :--- | :--- |
| `Scenario` | A validated scenario: identity and metadata plus its topology fields. |
| `Topology` | The editable part of a scenario, what the editor reads and writes back. |
| `Node` | One node: its `ID`, stable within its topology and kept across a rename (empty in a node type's body), its `Name`, which every reference (links, buses, layout, annotations, signal bindings) uses, runtime, image source, per-runtime spec (`Plant`, `Controller`, `VMSource`, `OpenPLCSource`, `HardwareSpec`, `ProxyConfig`, `DNSConfig`), interfaces, container posture (`Resources`, `ContainerSecurity`, `Egress`) and, for an AI actor, its `ModelProvider` chain. |
| `Interface` | One interface of a node, sole owner of its name, address and MAC, whether or not a link plugs into it; a `Radio` makes it wireless, and a radio with a `Port` is a real host radio. |
| `Link`, `Endpoint`, `Conditioning` | A cable between two declared interfaces, named by node and interface, with per-direction delay, jitter, loss, corruption and rate. `Wireless` is set by validation, never authored. |
| `Bus`, `CANBus` | A shared medium joining several nodes; the only kind is CAN. |
| `NetworkDeviceConfig`, `RoutingConfig` | A `network` node's behavior: bridge or router, VLANs, mirrors, NAT, firewall, rate limits, WireGuard, and the FRR protocols (OSPF, OSPFv3, BGP, RIP, RIPng, IS-IS) and VRRP. |
| `NodeType`, `PackageCatalog` | A reusable node body of the shared library, with its revision and suggested packages. |
| `ProtocolType`, `FieldSpec`, `SignalSchema` | A protocol library entry: roles, config fields and the per-signal table the editor renders. |
| `Annotation`, `AnnotationAnchor` | A canvas-only drawing (arrow, boundary, zone, subnet label, text, image, shape); it drives nothing at deploy. The kinds share one struct, each using the fields named for it: `Dashed` styles an arrow, a zone or a shape, `Alt` is an image's text alternative, `Locked` marks any drawing the editor must not move or edit, and `StartAnchor` and `EndAnchor` attach an arrow's ends to a side (`AnchorSide`: `top`, `right`, `bottom`, `left`) of a node, nil for a free point. |

Every closed enum is a named `string` type with its constants and a `Valid()` method; the empty string is never valid, so an optional field decides at the caller what empty means. `Runtime` has one catalog-only value, `bus`; `NodeRuntimes` returns the others, the runtimes a node may declare.

A `VMSource` describes how its guest is launched by traits rather than by guest OS: `Boot` (`disk` or `kernel`, with `KernelArgs` and an optional `Initrd`, a file named like `Disk`, for a kernel boot), `DiskBus` (`virtio` or `sata`), `Display` (`serial` or `graphical`), `Accel` (`kvm` or `emulated`), `Arch` (`x86_64` or `i386`) and an optional `CPUModel`. An empty trait means its default, the first value of each pair (`DefaultVMBoot` and its siblings); `WithDefaults` fills them, and `EffectiveCPUModel` returns `CPUModel` or `DefaultCPUModel(accel, arch)`: `host` under KVM, `qemu32,+nx,+pae` on emulated i386, `qemu64` on emulated x86_64.

## Data flows

### Effective MAC of an interface

```mermaid
flowchart TD
    A["EffectiveMAC(iface)"] --> B{MAC authored?}
    B -- yes --> C[authored MAC]
    B -- no --> D{real radio?}
    D -- yes --> E["empty: the card keeps its own MAC"]
    D -- no --> F["DerivedMAC(node, iface)"]
    F --> G["02 + 3 bytes of FNV-1a over node NUL iface + 2 bytes of FNV-1a over the same seed and 0xff"]
```

The hash walks the names as UTF-16 code units, as JavaScript strings do, so the editor (`frontend/src/domain/mac.ts`) shows the MAC the deploy applies. The first byte `02` makes the address locally administered and unicast. Both sides test against the same vectors.

### Routes through a node's gateway

```mermaid
flowchart TD
    A["GatewayRoutes(nodes)"] --> B{Gateway set?}
    B -- no --> C["nil, false: no gateway route"]
    B -- yes --> D{"egress granted (internet or allowlist)?"}
    D -- no --> E["nil, true: the gateway is the default route"]
    D -- yes --> F["subnets of every node's addressed interfaces, sorted and deduplicated"]
    F --> G[drop the subnets the node is on itself]
    G --> H{any left?}
    H -- yes --> I["routes, true"]
    H -- no --> C
```

A node granted egress reaches beyond the scenario through its management network, which must keep the default route. Its scenario gateway therefore carries only the scenario subnets it cannot reach directly. The ethernet, wifi and hardware mediums use the result to configure each interface on the gateway's subnet.

### Redacting and restoring secrets

```mermaid
sequenceDiagram
    participant A as api
    participant S as schema
    participant G as client
    participant M as orchestration/management
    A->>S: RedactSecrets(topology, SecretConfigKeysOf(protocol types))
    S-->>A: deep copy, secrets replaced by [REDACTED]
    A->>G: redacted topology
    G->>M: edited topology, placeholders kept
    M->>S: RestoreSecrets(next, current)
    S-->>M: placeholders replaced by current values, or error
    M->>M: validate and save
```

A secret is a struct field tagged `secret:"value"` (the field is replaced whole), `secret:"env"` (each `KEY=VALUE` entry whose key `SecretEnvName` accepts keeps its key: a name part such as `KEY`, `PASS` or `PSK`, or a word such as `PASSWORD`, `SECRET` or `TOKEN` anywhere in it, in any case) or `secret:"config"` (`ProtocolBinding.Config`, whose values are hidden for the keys its protocol marks secret). The tagged fields are `Node.Env`, `ModelProvider.APIKey`, `VpnConfig.PrivateKey`, the OSPF, OSPFv3, RIP/IS-IS and BGP keys and passwords, `RadioSecurity.Passphrase`, and the RADIUS secret, password and client key of `EnterpriseSecurity`. A protocol descriptor marks a config field `Secret` (the MQTT and OPC UA `password` and `users`); `SecretConfigKeysOf` collects those keys per protocol, and the caller passes them to `RedactSecrets`, because the schema does not know the protocol library. `RedactSecrets` copies its argument through JSON and walks the copy by reflection, through pointers, slices, maps and structs; empty secrets stay empty. `RestoreSecrets` walks the proposed topology alongside the current one, matching a list entry by the first of `ID`, `Name` and `Address` it sets, a protocol binding by the same occurrence of its protocol and role, and by position otherwise. A binding config placeholder is restored from the same key of the matched binding, whatever the key. A repeated env key is matched occurrence by occurrence.

`ExtractSecrets`, `FillSecrets` and `UnsetSecrets` serve the scenario store; each takes any value, a topology or a node type's node. `ExtractSecrets` returns a copy with every non-empty secret replaced by the placeholder and the values by path, for example `Nodes[Name=ap].Interfaces[Name=wlan0].Radio.Security.Passphrase`, `Nodes[Name=n].Env[TOKEN#0]` or `Nodes[Name=n].Protocols[mqtt/broker#0].Config[users]`; a path names a list entry by its `Name`, `Address` or `ID`, or as `RestoreSecrets` matches it. A provider key whose struct sets `ExportKey`, and a secret already the placeholder, stay. `FillSecrets` puts stored values back in place of placeholders, and `UnsetSecrets` lists the placeholders left, which deploy refuses.

### Published ports

`Node.PublishedPorts` holds `hostPort:containerPort[/proto]` rules. `ParsePublishedPort` is the one reader of that syntax: both ports are decimal numbers in 1..65535 (no sign, no range, no address), and `proto` is `tcp` or `udp`, `tcp` when omitted, as Docker reads it. It returns a `PublishedPort` (`HostPort`, `ContainerPort`, `Proto` of type `PortProto`). `domain/scenario` validates every rule through it and checks that no two rules open the same host port; `domain/deployment.HostBindings` turns the rules into the host bindings a deploy opens.

## Boundaries

```mermaid
flowchart LR
    subgraph domain
        SC[domain/scenario]
        MED["mediums, capture, deployment"]
    end
    subgraph leaves
        SCH[schema]
        R[schema/render]
        CFG[config]
    end
    subgraph upper["orchestration, api"]
        O[orchestration]
        API[api]
    end
    SC -- "validates into" --> SCH
    R --> SCH
    CFG -- "MaxCANBitrate" --> SCH
    MED --> SCH
    O --> SCH
    API -- "proto conversion, redact" --> SCH
```

- **Configuration:** none. `schema` reads no `config.toml` key; a value that depends on the host, such as the bitrate of a CAN bus with no `CAN` block, is filled in by the callers.
- **Host resources:** none. No files, processes, network or environment.

## Invariants and errors

- The types carry the shape that `domain/scenario` validated; `schema` itself checks only enum membership (`Valid`). Field comments state the invariants validation establishes, such as an `Endpoint` naming a declared interface or a `Gateway` inside one of the node's subnets.
- `Valid` is case-sensitive and closed, and `NodeRuntimes` returns a fresh slice on each call.
- `DerivedMAC` is deterministic and always locally administered unicast.
- `ExtractSecrets` never changes its argument; `FillSecrets` never replaces a value that is not the placeholder.
- `RedactSecrets` never changes its argument. It fails only when JSON cannot copy the value (a channel, a function, a NaN or infinite float).
- `RestoreSecrets` never writes a placeholder back: a placeholder with no current value (a new node, a renamed entry other than a node with an id, a new env key, one more occurrence of a key than the current env has) is an error naming its path, for example `topology.Nodes[0].Interfaces[0].Radio.Security.Passphrase`.
- `ParsePublishedPort` returns an error naming the rule for a missing `:`, an unknown protocol or a port outside 1..65535.
- No other function returns an error.

## Tests

Tier 1 only, in `backend/schema/*_test.go` next to the sources: every predicate, the editor's MAC vectors, gateway routes, the redaction round trip and its errors, and an enum test that parses the package's own declarations so every constant is checked against its type's `Valid`. The package has no adapter, wire or host boundary; its callers' tests (`schema/render`, `domain/scenario`, `api`, `orchestration/management`) exercise it as a collaborator.
