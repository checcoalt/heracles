# schema

## Purpose

`backend/schema` is the data model of a validated Heracles scenario: the types a scenario is made of (nodes, interfaces, links, buses, network-device rules, dynamic routing, radios, canvas layout and annotations), the shared library entries (node types, protocol types), and the closed string enums those types use. Next to the types it holds their small predicates, the deterministic MAC of an interface, and the extraction of secret fields. It is a leaf of the backend: it imports only the Go standard library, performs no I/O and does not log (its callers log, see [logging](logging.md)). `domain/scenario` validates a descriptor into these types; every other layer reads them directly: `schema/render`, the domain mediums, capture and deployment, the orchestration session, management and model proxy, the API conversion, the `netlink`, `nftables` and `dot11` adapters, and `config`, which bounds its CAN default by `MaxCANBitrate`.


## Data model

```mermaid
classDiagram
    class Scenario {
        ID, Name, Description, Icon
        Topology
        +HasActor() bool
    }
    class Topology {
        Types, Nodes, Links, Buses
        Layout, BusLayout, Annotations
    }
    class Node {
        ID, Name, Type
        Runtime Runtime
        Gateway, Resolver
        Actor bool
        +Interface(name) Interface
        +EffectiveMAC(iface) string
        +GatewayRoutes(address, nodes) routes
        +HoldsHostHardware() bool
        +RunsNodeRunner() bool
        +ReadSignals() string[]
        +WrittenSignals() string[]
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
        Name
        Members Endpoint[]
        Bitrate
        +Member(node) Endpoint, bool
    }
    class NetworkDeviceConfig {
        Mode NetworkMode
        Vlans, Mirrors, Routes, NAT, Dnat
        ForwardAllow, RateLimit
        VPN VpnConfig
        Routing RoutingConfig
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
| `Node` | One node: its `ID`, stable within its topology and kept across a rename (empty in a node type's body), its `Name`, which every reference (links, buses, layout, annotations, signal bindings) uses, its `Type` and the fields it `Configured` itself (the others hold the type's defaults), runtime, image source, per-runtime spec (`Plant`, `Controller`, `VMSource`, `OpenPLCSource`, `HardwareSpec`, `ProxyConfig`, `DNSConfig`), interfaces, container posture (`Resources`, `ContainerSecurity`, `Egress`) and, for an AI actor, its `ModelProvider` chain. |
| `Bind`, `BindMode` | A file of the scenario or a folder of the host a node gets, where, and what it may do with it: read it (`ro`), change a copy of its own (`copy`) or write it in place (`rw`). `ParseBinds` reads and checks the entries of `scenario.yaml` and of the wire, `BindEntries` writes them. |
| `FileUse` | What a file is to the node that names it: its code, the source of a bind or a vm image. `Node.EachFile` visits every field that names a file, the one list of them, and `Topology.RenameFile` makes them follow a renamed file or folder. |
| `Interface` | One interface of a node, sole owner of its name, address and MAC, whether or not a link plugs into it; a `Radio` makes it wireless, and a radio with a `Port` is a real host radio; `CAN` makes it a CAN interface, which has none of address, MAC and radio. |
| `Link`, `Endpoint`, `Conditioning` | A cable between two declared interfaces, named by node and interface, with per-direction delay, jitter, loss, corruption and rate, whose limits `Conditioning.Validate` checks for the YAML, the API and the netlink adapter. `Wireless` is set by validation, never authored. |
| `Bus` | A CAN bus: a cable with an `Endpoint` on a CAN interface of each member, one per node, and its bitrate. |
| `NetworkDeviceConfig`, `RoutingConfig` | A `network` node's behavior: its mode (switch, router or firewall), VLANs, mirrors, NAT, allow rules, rate limits, WireGuard, and the FRR protocols (OSPF, BGP, RIP, IS-IS) and VRRP. |
| `NodeType` | A reusable node body, of the shared library or carried by a scenario. On a type listed from the library, `Custom` marks the user's own, `Revision` is what an update must name and `LoadError` why it cannot be used. |
| `ProtocolType`, `ProtocolRole`, `FieldSpec` | A protocol library entry: the label, the roles, the settings with their kind, range, pattern and default, which the editor renders and `domain/scenario` checks, and the format of a signal's address. |
| `Annotation`, `AnnotationAnchor` | A canvas-only drawing (arrow, boundary, zone, subnet label, text, image); it drives nothing at deploy. The kinds share one struct, each using the fields named for it: `Dashed` styles an arrow or a zone, `Alt` is an image's text alternative, `Locked` marks any drawing the editor must not move or edit, and `StartAnchor` and `EndAnchor` attach an arrow's ends to a side (`AnchorSide`: `top`, `right`, `bottom`, `left`) of a node, nil for a free point. |

Every closed enum is a named `string` type with its constants. Most have a `Valid()` method; the others are checked by the rule of `domain/scenario` that reads them, case by case. The empty string is never valid, so an optional field decides at the caller what empty means. `Runtime` has one catalog-only value, `bus`; `NodeRuntimes` returns the others, the runtimes a node may declare.

A `VMSource` describes how its guest is launched by traits rather than by guest OS: `Boot` (`disk` or `kernel`, with `KernelArgs` and an optional `Initrd`, a file named like `Disk`, for a kernel boot), `Firmware` of a disk boot (`bios` or `uefi`), `DiskBus` (`virtio` or `sata`), `Display` (`serial` or `graphical`), `Accel` (`kvm` or `emulated`), `Arch` (`x86_64` or `i386`) and an optional `CPUModel`. An empty trait means its default, the first value of each pair (`DefaultVMBoot` and its siblings); `WithDefaults` fills them, and `EffectiveCPUModel` returns `CPUModel` or `DefaultCPUModel(accel, arch)`: `host` under KVM, `qemu32,+nx,+pae` on emulated i386, `qemu64` on emulated x86_64.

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

The hash walks the names as UTF-16 code units. The first byte `02` makes the address locally administered and unicast.

### Routes through a node's gateway

```mermaid
flowchart TD
    A["GatewayRoutes(address, nodes)"] --> B{"gateway in the subnet of address?"}
    B -- no --> C["nil, false: no gateway route"]
    B -- yes --> D{"egress granted (internet or allowlist), or a proxy?"}
    D -- no --> E["nil, true: the gateway is the default route"]
    D -- yes --> F["subnets of every node's addressed interfaces, sorted and deduplicated"]
    F --> G[drop the subnets the node is on itself]
    G --> H{any left?}
    H -- yes --> I["routes, true"]
    H -- no --> C
```

A node granted egress, and a proxy, whose upstream is outside, reach beyond the scenario through their management network, which must keep the default route. The scenario gateway of such a node therefore carries only the scenario subnets it cannot reach directly, so a proxy answers clients of other networks. The ethernet, wifi and hardware mediums use the result to configure each interface on the gateway's subnet.

### Secrets

A secret is a struct field tagged `secret:"value"` (the field is replaced whole), `secret:"env"` (each `KEY=VALUE` entry whose key `SecretEnvName` accepts keeps its key: a name part such as `KEY`, `PASS` or `PSK`, or a word such as `PASSWORD`, `SECRET` or `TOKEN` anywhere in it, in any case) or `secret:"config"` (`ProtocolBinding.Config`, for the keys its protocol marks secret). The tagged fields are `Node.Env`, `ModelProvider.APIKey`, `VpnConfig.PrivateKey`, the OSPF, RIP/IS-IS and BGP keys and passwords, `RadioSecurity.Passphrase`, and the RADIUS secret, password and client key of `EnterpriseSecurity`. A protocol descriptor marks a config field `Secret` (the MQTT and OPC UA `password` and `users`); `SecretConfigKeysOf` collects those keys per protocol, and the caller passes them to `ExtractSecrets`, because the schema does not know the protocol library.

`ExtractSecrets`, `FillSecrets` and `UnsetSecrets` serve the scenario store; each takes any value, such as a descriptor or a node. `ExtractSecrets` walks its argument by reflection, replaces every non-empty secret by the placeholder and returns the values by path, for example `Nodes[Name=ap].Interfaces[Name=wlan0].Radio.Security.Passphrase`, `Nodes[Name=n].Env[TOKEN#0]` or `Nodes[Name=n].Protocols[mqtt/broker#0].Config[users]`; a path names a list entry by its `Name`, `Address` or `ID`, a protocol binding by its protocol, its role and its occurrence among them, and any other entry by its position. A provider key whose struct sets `ExportKey`, and a secret already the placeholder, stay. `FillSecrets` puts stored values back in place of placeholders, and `UnsetSecrets` lists the placeholders left, which deploy refuses.

### Published ports

`Node.PublishedPorts` holds `hostPort:containerPort[/proto]` rules. `ParsePublishedPort` is the one reader of that syntax: both ports are decimal numbers in 1..65535 (no sign, no range, no address), and `proto` is `tcp` or `udp`, `tcp` when omitted, as Docker reads it. It returns a `PublishedPort` (`HostPort`, `ContainerPort`, `Proto` of type `PortProto`). `ParsePort` reads a port alone. `domain/scenario` validates every rule through it and checks that no two rules open the same host port; `domain/deployment.HostBindings` turns the rules into the host bindings a deploy opens.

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
    API -- "proto conversion" --> SCH
```

- **Configuration:** none. `schema` reads no `config.toml` key; the bitrate of a CAN bus that authors none is `DefaultCANBitrate`, the same on every host.
- **Host resources:** none. No files, processes, network or environment.

## Invariants and errors

- The types carry the shape that `domain/scenario` validated; `schema` itself checks only enum membership (`Valid`). Field comments state the invariants validation establishes, such as an `Endpoint` naming a declared interface or a `Gateway` inside one of the node's subnets.
- `Valid` is case-sensitive and closed, and `NodeRuntimes` returns a fresh slice on each call.
- `DerivedMAC` is deterministic and always locally administered unicast.
- `ExtractSecrets` and `FillSecrets` change their argument alone, never a value that shares its lists or maps; `FillSecrets` never replaces a value that is not the placeholder.
- `ParsePublishedPort` returns an error naming the rule for a missing `:`, an unknown protocol or a port outside 1..65535.
- No other function returns an error.

## Tests

Tier 1 only, in `backend/schema/*_test.go` next to the sources: every predicate, the editor's MAC vectors, gateway routes, the extraction round trip, and an enum test that parses the package's own declarations so every constant is checked against its type's `Valid`. The package has no adapter, wire or host boundary; its callers' tests (`schema/render`, `domain/scenario`, `api`, `orchestration/management`) exercise it as a collaborator.
