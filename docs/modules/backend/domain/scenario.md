# domain/scenario

## Purpose

`backend/domain/scenario` owns the grammar of `scenario.yaml` and of node-type files, and every rule a scenario must satisfy before it is saved or deployed. It sits in the domain layer and turns authored YAML into the validated types of [`schema`](../schema.md), and those types back into YAML. Its callers are `domain/scenario/storage`, which reads and writes the files, the protocol library's included; `orchestration/management`, which encodes node types for the editor; the orchestrator, which runs the deploy-only checks; and `domain/deployment`, which resolves name targets to addresses. It calls only `schema`, the address rules of [`domain/openplc`](openplc.md), and the name and channel checks of [`adapters/netlink`](../adapters/netlink.md) and [`adapters/dot11`](../adapters/dot11.md). It is pure: it does no I/O and does not log, and its callers log the outcome.


## Data model

```mermaid
classDiagram
    class Descriptor {
        -rawScenario raw
        -Types types
        +Marshal() bytes
        +SetMetadata(description, icon)
        +Rename(name)
        +SetTopology(topology)
        +FillSecrets(secrets) int
        +Scenario() Scenario
    }
    class rawScenario {
        +validate() Scenario
    }
    class placedNode {
        -configured keys
        resolve(types) rawNode
    }
    class rawNode {
        +validate() Node
    }
    class protocolMeta {
        parseAddress(addr)
        feeds(role, addr)
        checkBinding(role, config, signals)
    }
    class Scenario {
        <<schema>>
    }
    Descriptor *-- rawScenario
    rawScenario *-- "many" placedNode
    placedNode *-- rawNode
    Descriptor *-- "many" rawNode : types
    rawScenario ..> Scenario : validates into
    rawNode ..> protocolMeta : checks bindings with
```

| Type | Role |
| :--- | :--- |
| `Descriptor` | A decoded `scenario.yaml`: what storage reads, edits and writes back without touching the grammar. |
| `placedNode` | A node of `scenario.yaml`: the fields it configures, and which they are. |
| `Types` | The node type descriptors of the scenario, by id: the defaults of the nodes that name them. |
| `raw*` types | The on-disk mirror of each `schema` type whose two shapes differ; a type written exactly as the schema holds it is an alias, and its `yaml:` tags are on the schema type. |
| `protocolMeta` | One entry of `knownProtocols` per protocol a binding may name (`modbus_tcp`, `ethernet_ip`, `opcua`, `canopen`, `goose`, `goose_icd`, `mms`, `dnp3`, `mqtt`): what its descriptor cannot say: its address syntax, which points it writes into the node's data table, and the rules that tie settings or signals together (a username needs a password, two points may not overlap). It mirrors the runner's protocol stacks. |

Decoding refuses unknown keys everywhere, custom unmarshalers included (`image` also accepts a bare string). A `raw*` type's `validate` method returns its `schema` counterpart, and a `validate*` function checks a type both share; either names the offending field in its error. `encode.go` holds the reverse conversions.

## Data flows

### Load: decode and validate

```mermaid
flowchart TD
    A["DecodeDescriptor(bytes, types)"] --> F["Scenario(): rawScenario.validate"]
    F --> R["each node over its type"]
    R --> G["signals, nodes, links, buses"]
    G --> I["layout and annotations"]
    I --> J["schema.Scenario"]
```

A node in `scenario.yaml` names its type in `type:` and holds only the fields it configures. Any other field has the default of the type, whose descriptor the scenario carries in `src/nodes/<type>.yaml`. The rule is one: a key present in the node is the node's, whole and even when it is empty (`env: []` is no variable, `resources: null` no limit); an absent key is the type's. Nothing is merged inside a field. `ui`, `category` and the `mode` of `network_device` belong to the type and a node may not set them: a node that configures its `network_device` writes it without a mode and has the one of its type. A node without a type has no defaults and sets everything itself; one naming a type the scenario has no descriptor of does not load. `schema.Node` is the whole node, and `Configured` lists the keys it set. The whole node passes its rules in a fixed order: identity (a Docker-safe name, a known runtime), host access (binds, published ports), command and image, the block its runtime requires, protocol bindings, interfaces and gateway, and posture (resources, security, egress, actor, resolver). `cmd`, `env` and `security.user` apply to every image alike, over what its Dockerfile sets. A node's `id` is checked after its rules: a node without one takes its name, then the id must match the id rule and be unique among the nodes (`duplicate node id "x"` otherwise). Links are checked against the validated nodes: each end names an interface its node declares, on two different nodes. An interface with no link is fine: it belongs to the node, and deploys without a cable. Whether the two ends fit each other is a deploy rule (below).

### The image of a node

A node of runtime `image` brings its image: a `ref`, a `build` or `packages`, which need a `base`. Every other
runtime runs an image of Heracles, and a node of one that names an `image` is refused at save, except that a plant or
a controller may add `packages`, with no `base`. `cmd` replaces the default command of the image of an `image` node, and
no other node takes one.

### Network devices

A node of runtime `network` requires a `network_device`, and runs the script generated from it; `custom_lines` adds
shell lines to that script. A `network_device` has a required `mode`, and nothing else implies it. Each mode takes its own settings; any other is
refused at save by an error that names the setting and the mode (`a switch takes no nat`):

| Setting | `switch` | `router` | `firewall` |
| :--- | :--- | :--- | :--- |
| `vlans`, `stp`, `mirrors`, `rate_limit`, `custom_lines` | yes | yes | yes |
| `addresses` of a VLAN trunk, `routes`, `routing` (the protocols and VRRP), `nat`, `dnat`, `vpn` | no | yes | yes |
| `forward_allow`, `log_drops` | no | no | yes |

A switch joins its links into one layer-2 segment. A router routes between them and forwards everything. A firewall is a
router that drops what no `forward_allow` rule accepts, but for the return traffic of accepted connections.

The `allowed_ips` of a `vpn` peer are IPv4 addresses and prefixes, separated by commas. A /0 is refused at save:
`wg-quick` routes one through a sysctl, and a container's `/proc/sys` is read-only. `0.0.0.0/1, 128.0.0.0/1` sends
everything through the tunnel instead. When the peer's `endpoint` is not on a subnet of the node, that includes the
tunnel's own packets, unless `routes` has a more specific route to the endpoint.

### Files and folders of a node

`binds` lists the files and folders a node gets, each `source:containerPath[:mode]`. A relative source is a file of
the scenario (`files/app.conf`), an absolute one a path on the host, which `[deployment] bind_mount_allowlist` must
allow. The mode says what the node may do with it:

| Mode | Source | What the node gets |
| :--- | :--- | :--- |
| none, or `:ro` | a scenario file or a host folder | The source, read-only. |
| `:copy` | a scenario file | Its own copy, made before it starts: it may change it, a restart keeps the changes, and each deploy starts again from the scenario's file. |
| `:rw` | a host folder | The source itself: what the node writes stays on the host after the scenario stops. |

```yaml
binds:
  - files/telegraf.conf:/etc/telegraf/telegraf.conf
  - files/notebook.md:/home/agent/notebook.md:copy
  - /srv/captures:/captures:rw
```

`schema.ParseBinds` is the one parser. It refuses `:rw` on a scenario file and `:copy` on a host folder, a path with
`..`, a container path that is relative, the root, or taken by another bind of the node, a copy placed inside a host
folder of the node, which it would be written into, and, for a scenario file, a container path that ends with `/`. A `:copy` needs a writable root filesystem, so it is refused beside
`security.readonly_rootfs`. A source is a single file of the scenario, never one of its folders: like a file that is
missing, a folder is a problem of the deploy.

`env`, `binds`, `published_ports`, `security` and `egress` reach only software running in the node's container. A `vm`,
whose guest sees none of them, and a `hardware` node, whose container is an empty envelope, are refused each one that is
set. `resources` and a `resolver` are refused on a `hardware` node alone: the first limit QEMU, and a guest gets the
second by DHCP. `cmd` is an `image` node's alone, since every other runtime brings its own command.

### Save: write a topology back

`SetTopology` writes, for every node, its id (its name when it had none, so a later rename keeps the id), its name, its type and the fields listed in `Configured`, empty ones included. The client says what is configured: `CheckDefaults` refuses a node that carries in any other field another value than its type's, or a network device in another mode, which the file could not hold, and reads an unset one as the type's. The types become those the nodes name: one the topology carries replaces the scenario's, one it does not carry stays, and one no node names is dropped. A type file is written from its values, so comments written in it by hand are not kept. The layout entries and arrow anchors of absent nodes and buses are dropped too. Storage validates the result before it commits the file, so a save never stores a scenario that does not load.

### Canvas annotations

The `annotations` list of `scenario.yaml` is the canvas drawing layer. Every kind is one flat mapping that uses the keys named for it, and every key is omitted when unset:

| Key | Kinds | Meaning |
| :--- | :--- | :--- |
| `id`, `kind` | all | The drawing's id and its kind: `arrow`, `boundary`, `zone`, `subnetLabel`, `text` or `image`. |
| `x`, `y`, `w`, `h` | zone, subnetLabel, text, image | Position and size. |
| `x1`, `y1`, `x2`, `y2` | arrow, boundary | Start and end points. |
| `bend_x`, `bend_y` | arrow, boundary | The bend offset from the straight midpoint. |
| `color` | all but image | A free string the editor interprets; the backend stores it unchecked. |
| `label`, `sublabel`, `text`, `protocol` | per kind | The captions: `label` on a boundary, zone or subnetLabel, `sublabel` on a subnetLabel, `text` on a text, `protocol` on an arrow. |
| `dashed` | arrow, zone | A dashed shaft or outline. |
| `double_headed` | arrow | An arrowhead at both ends. |
| `path`, `alt` | image | The picture, relative to `src/` like every file `scenario.yaml` names (`files/panel.png`), and its text alternative. |
| `start_anchor`, `end_anchor` | arrow | `{node: <node name>, side: top \| right \| bottom \| left}`: the end follows that side of the node in the editor. |
| `locked` | all | The editor must not move or edit the drawing; the backend only stores it. |

Validation rejects an unknown `kind` and an anchor whose `node` is not a node of the scenario or whose `side` is not one of the four. Texts and `color` have no rule and no length limit. An anchored arrow keeps `x1`, `y1`, `x2`, `y2` as its last drawn position, so a reader that ignores anchors still draws it.

Anchors follow the rule of the layout entries, not the rule of links. On a save, `SetTopology` drops an anchor whose node is not in the topology being written, and that end becomes a free point where it was last drawn: deleting a node never fails a save because an arrow pointed at it. Nothing in the backend renames a node (a client writes the whole topology), so a client that renames a node rewrites the anchors with it, or loses them at the next save. A descriptor edited by hand that anchors an arrow to a missing node does not load.

`start_anchor`, `end_anchor`, `locked` and `alt` are optional: a descriptor that uses none of them is written back byte for byte.

### Deploy readiness

A save refuses only what could not be written and read back: an invalid or repeated name, an unknown type, value or reference, a field out of its shape. An unfinished scenario is saved (a plant with no signals yet, a bus with one member, a client binding with no host), and so is one whose nodes, links or buses conflict with each other: each is written one at a time, and the conflict is a deploy problem. The same holds for a scenario that is imported or copied. `DeployProblems` runs the rules that matter only when the scenario runs and returns every problem found, not just the first, so an editor can list them all: no secret is still `schema.RedactedSecret` (a value this host does not hold); no field-bus signal has two publishing nodes, and no field-bus input is also written by the node's own protocol bindings; every bus joins at least two CAN interfaces, each on that bus alone; every protocol binding agrees with its protocol's descriptor (`protocols/*.yaml`), so its role is one the protocol offers, each setting is one the role has, with a value of the right kind, in range, among the options and matching the pattern (the problem never quotes a secret), it has every setting its role requires, and the assemblies of an EtherNet/IP one differ; every CANopen binding names a CAN interface of its node that a bus joins, no two slaves of a bus have one node id, and a master polls ids that slaves of its bus have; no two published ports open the same host port and protocol (every node binds the one publish address, so Docker could start only the first); no interface has a name its node's container already has, and no setting of a network device or of a protocol binding names an interface the node lacks (below); no two interfaces have the same MAC, authored or derived; every link joins two wired interfaces, each with that cable alone, or two radios that associate (an access point and a station, or two mesh radios on one channel, simulated, on one SSID and security scheme, without link conditions), and an end opposite one with an address has one too, unless it is a port of a switch or of a hardware node; the addresses of the nodes let them talk (below); every resolver and DNS record designates an address of the scenario, and a resolver naming a node a dns node. `orchestration` runs it for the check before a deploy and for the deploy, with the rules other packages own.

A protocol's descriptor owns the defaults of its settings. A setting is either required or has a default, never both, and one with neither may stay unset. `WithProtocolDefaults` writes the defaults into the bindings that leave them out, an empty value counting as none; `orchestration` calls it on its copy of the nodes before the check and the deploy, so the rules, the OPC UA certificates and the runner's spec all read the values the node runs with, and `scenario.yaml` keeps only what the author set.

Each `Problem` carries a stable `Code`, a `Target` (kind, name, optional field), the configuration `Section` it is fixed in, a one-sentence `Message` naming the target (followed by the compiler's lines, for an OpenPLC project that does not compile) and a one-sentence `Remedy`. The texts live next to each rule, so clients never copy one. Its `Severity` follows from the code: `SeverityError`, which a deploy is refused for, or `SeverityWarning`, for the rules in `warningCodes` (`signal_unwritten`, `canopen_node_id_unknown` and the four on addresses: `address_not_host`, `address_duplicate`, `subnets_unjoined`, `gateway_unknown`), which a deploy goes on with. The codes, one per rule:

| Code | Target | Section | Field |
| :--- | :--- | :--- | :--- |
| `secret_unset` | the node | `secrets` | the secret's path within the node, as `schema.UnsetSecrets` names it, such as `Env[TOKEN#0]` |
| `input_also_protocol_fed` | the node | `signals` | the signal id |
| `signal_two_writers` | the second publishing node | `signals` | the signal id |
| `bus_too_few_members` | the bus | `bus` | |
| `protocol_setting_invalid` | the node | `protocols` | |
| `protocol_setting_missing` | the node | `protocols` | the setting's key, such as `host` |
| `canopen_interface_off_bus` | the node | `protocols` | the interface, one that is not CAN or that no bus joins |
| `canopen_node_id_duplicate` | the later slave | `protocols` | `node_id` |
| `canopen_node_id_unknown` | the master | `protocols` | |
| `vm_image_missing` | the node | `general` | `vm.disk`, `vm.usb_image` or `vm.initrd` |
| `vm_image_unreadable` | the node | `general` | `vm.disk`, `vm.usb_image` or `vm.initrd` |
| `vm_disk_unusable` | the node | `general` | `vm.disk` |
| `vm_kernel_unusable` | the node | `general` | `vm.disk` |
| `vm_usb_image_unusable` | the node | `general` | `vm.usb_image` |
| `host_port_duplicate` | the node of the later rule | `container` | the host port and protocol, such as `8086/tcp` |
| `host_port_taken` | the node | `container` | the binding, such as `127.0.0.1:8086/tcp` |
| `interface_name_reserved` | the node | `interfaces` | the interface name, such as `eth0` |
| `interface_unknown` | the node | `network`, or `protocols` for a CANopen or GOOSE binding | the missing interface name |
| `mac_duplicate` | the node of the later interface | `interfaces` | the interface name |
| `interface_two_links` | the node | `interfaces` | the wired interface with a second cable, or the CAN interface on a second bus |
| `link_medium_mismatch` | the end of a link that is a radio or a CAN interface, or the member of a bus that is not a CAN interface | `interfaces` | the interface name |
| `radio_mismatch` | the end of the link to change | `interfaces` | the interface name |
| `link_address_missing` | the end without an address | `interfaces` | the interface name |
| `address_not_host` | the node | `interfaces` | the interface name |
| `address_duplicate` | the node of the later interface | `interfaces` | the interface name |
| `subnets_unjoined` | the first node of the later subnet | `interfaces` | the interface name |
| `gateway_unknown`, `gateway_refused` | the node | `interfaces` | `gateway` |
| `name_target_unresolved` | the node | `interfaces` for a resolver, `dns` for a record | `resolver`, or the record's name |
| `vm_network_unusable` | the node | `interfaces` | |
| `node_file_unusable` | the node | `container` for a bind, `protocols` for a GOOSE model or a trusted OPC UA certificate | the file, a path under `src/` |
| `bind_refused` | the node | `container` | the bind |
| `actor_without_model_proxy` | the node | `actor` | |
| `hardware_missing` | the node | `general` | the port, radio or device name the inventory lacks |
| `hardware_taken` | the node | `general` | the host's port, radio or device |
| `script_signals_missing` | the node | `plant` for a plant, `general` for a controller | |
| `plant_without_io` | the node | `plant` | |
| `signal_name_invalid` | the node | `signals` | the signal id |
| `signal_unwritten` | the node that reads it | `signals` | the signal id |
| `openplc_program_unusable` | the node | `general` | |
| `openplc_variable_unsupported` | the node | `signals`, or `protocols` for a binding | |

Some rules need more than the descriptor, and run where it is known. `orchestration` builds the five `vm_image_*` and `vm_*_unusable` problems (`VMImageMissingProblem`, `VMImageUnreadableProblem`, `VMImageUnusableProblem`) from the files a vm node names, passing the use (`VMImageDisk`, `VMImageKernel`, `VMImageUSB`, `VMImageInitrd`), the file's format text and the remedy, and `host_port_taken` (`HostPortTakenProblem`) from the running scenarios and a probe of the host, passing the binding and who holds it (`scenario "x", node "y"`, or another program on the host). `hardware_missing` and `hardware_taken` (`HardwareMissingProblem`, `HardwareTakenProblem`) come from the [hardware](medium/hardware.md) plan, from the claims of the running scenarios and, for a hardware-in-the-loop device, from [deployment](deployment.md); so do `bind_refused`, `actor_without_model_proxy`, `vm_network_unusable` and `node_file_unusable`; the last six from [nodesignals](nodesignals.md), which reads the nodes' code. The package itself does no I/O. A node's signals are read from its code, not authored: before `DeployProblems` runs, `nodesignals.Resolve` fills in a plant's sensors and actuators, a controller's inputs and outputs and an openplc node's `io` map from the scripts, FMUs and programs, so the field-bus rules check what the code declares. Problems come in rule order, then scenario order. A published port rule is parsed when the scenario is validated (`schema.ParsePublishedPort`), so a node holds `schema.PublishedPort` values and no rule reads the text again. A CANopen binding whose bus is unset or unknown still has its master target checked for presence and self-reference.

### Interfaces a node has without declaring them

`containerIfaces` is the one list of them: `lo`, `eth0` (Docker's management interface), `br0` on a switch, `wg0` with a WireGuard tunnel, a VLAN's sub-interface such as `eth1.10` for each address of a trunk, `vrrp4-<vrid>` for each VRRP instance, `hw0` and `hwbr0` on a hardware node, and the bridge an access point's radio names, which hostapd makes. A declared interface may not have one of these names (`interface_name_reserved`). The settings of a network device that name an interface (`vlans`, `mirrors`, `nat`, `forward_allow`, `rate_limit`, and the interfaces of OSPF, RIP, IS-IS and VRRP), and the `iface` of a `goose` or `goose_icd` binding, may name a declared one or one of these; any other is `interface_unknown`, once per name, with the settings that name it. A name that appears in the node's `custom_lines` is not judged, since they may create it.

### Conflicts of addresses

Linux accepts the first four, and an experiment may want one, so they are warnings. It takes no route through the last, so that is an error.

| Code | When |
| :--- | :--- |
| `address_not_host` | An interface has the network or broadcast address of its subnet, a multicast or loopback address, or `0.0.0.0`. |
| `address_duplicate` | Two interfaces have one address on the same segment. |
| `subnets_unjoined` | A segment has another subnet than its first one, and no node has an address on it in both. Subnets that overlap are not two. It is said once for each subnet. |
| `gateway_unknown` | No other node on the segment has the gateway's address, as its own or by VRRP. |
| `gateway_refused` | A node's gateway is the broadcast address of its interface's subnet. |

A segment is the interfaces that links, wired or wireless, and switches join; a switch with VLAN rules or `custom_lines` joins none. `subnets_unjoined` and `gateway_unknown` say nothing of a segment with an interface that may lead to what the scenario does not describe: one of a hardware node, a real radio or one its node bridges, one of a network node with a VLAN rule, `custom_lines` or a command of its own, and, on any other node, one without a cable or an address. The address of a VLAN's sub-interface is not judged.

### Node types and the protocol library

`DecodeType` turns the file of a type into its node: the file may not carry a name or a node `id`, and neither has the node. The node takes the category its library folder gives it when the file names none, so a node placed from it is complete. `ValidateTypeBody` applies the type id rule (`CheckTypeID`, whose refusal states it: a lowercase letter, then lowercase letters, digits, `_` and `-`, at most 63 characters; the types of a scenario are held to it too) and the same decode, so an accepted body always loads; its refusals are `ErrInvalidContent`. `EncodeType` writes a node back as a type body, without its id, name and type reference. `DecodeProtocolType(data, id)` decodes the descriptor of one protocol, rejecting unknown fields (an `id` too: the file name gives it), a repeated setting, a pattern that does not compile and a default its own setting refuses. `ProtocolIDs` lists the protocols a binding may name, whose descriptors `storage.ReadProtocols` reads.

## Boundaries

- `config.toml`: none.
- Host resources: none. The package touches no filesystem, network or process.
- Values shared with other layers: the protocol ids, roles and config keys exported in `protocol.go` (CANopen, GOOSE, OPC UA, Modbus, MQTT, MMS) are the spellings `domain/deployment` and the runners read.

## Invariants and errors

- A `schema.Scenario` returned by `Scenario` satisfies every save-time rule; no other layer validates it again, and `DeployProblems` only adds the deploy-time rules. Two of its nodes may still conflict: only a scenario without problems is deployed.
- Encoding is the inverse of validation: a validated scenario written by `SetTopology` and `Marshal` decodes to the same value.
- An arrow anchor in a loaded scenario names one of its nodes and a known side.
- A scenario id is 1 to 48 lowercase letters, digits and hyphens, starting with a letter or a digit (`ValidID`). It is the name of the scenario's directory; `scenario.yaml` does not hold it.
- A description is at most 280 characters when it is written (`SetMetadata`); a longer one in a file loads.
- A node name is a Docker object name: a letter or digit, then letters, digits, `_`, `.` and `-`. Deploy derives container names and host paths from it without sanitising.
- A node id is 1 to 128 characters among letters, digits, `_`, `.` and `-`, not starting with `.` (a client generates it, a UUID or a nanoid fits), unique among the scenario's nodes; a missing one is the node's name. The bound covers every deployable name, whose container hostname Linux limits to 64 bytes. An id is identity only: links, buses, layout, annotations and signal bindings name the node, and deploy never reads the id.
- Scenario networks are IPv4 only: interface, routing, firewall and VPN addresses, name targets and upstreams refuse IPv6 and an IPv4 address in IPv6 form.
- Values that land verbatim in generated files are refused at save: interface names the kernel would not accept, non-canonical prefixes, routing secrets that are not one `frr.conf` token, WireGuard values with a line break, MACs outside colon-hex.
- A radio's settings are what `hostapd` and `wpa_supplicant` take, since the [dot11](../adapters/dot11.md) adapter writes them as they are. An SSID or mesh ID has 1 to 32 bytes; a RADIUS secret, an identity and a password have 1 to 253; none holds a newline, carriage return, NUL or double quote. A WEP key has 5 or 13 characters and a WPA passphrase 8 to 63, all printable ASCII without a double quote. A mesh is open or `wpa3-sae`. The frequency is one the adapter has a channel for (`dot11.ValidateFrequency`); a station has none, since it follows its access point's channel, and one set on it is refused.
- An access point's `bridge` names a bridge: `br0` on a switch, one the node's own commands make, or a new one that `hostapd` makes, with only the radio in it. The name of an interface the node declares, or of one `containerIfaces` lists that is no bridge (`eth0`, `lo`, `wg0`, a VLAN's sub-interface, a VRRP instance), is refused: `hostapd` would start and leave the radio out of any bridge.
- `schema.RedactedSecret` passes save-time validation in place of a secret (a WEP key, an MQTT or OPC UA user list): it stands for a value the store keeps out of `src/`, validated once filled (`FillSecrets`, before `Scenario`). The raw types carry the `secret` tags of the schema's, so a secret has the same path in a descriptor and in a topology. A provider `api_key` is accepted in clear without `export_key` too: the store takes it out of `src/` on write.
- `DecodeType` refuses a type that sets a name, an id or a provider's `api_key`: a type is a shared template with public values, and a key belongs on each node that uses it.
- Every failure is an error naming the offending element (node, interface, link index, field); the first failure ends save-time validation. Deploy-time rules collect every problem instead. Errors name a secret's field or position, never its value.
- A `vm` block names its launch traits (`boot`, `firmware`, `kernel_args`, `disk_bus`, `display`, `accel`, `cpu_model`, `arch`), each optional with its default. A save leaves the defaults out. A kernel boot may name an `initrd`, a file under the same name rules as `disk` (relative, no `..`; `files/` for one of the scenario's own files): validation refuses it with any other boot. It has no "unusable" problem, because any file can be an initrd (`VMImageInitrd`). Validation also refuses `kernel_args` without `boot: kernel`, a `disk_bus` on a kernel boot (it attaches no disk), a kernel command line that is not printable ASCII of at most 2048 bytes, and a `cpu_model` that is not a QEMU model name followed by `+flag`, `-flag` or `key=value` properties, or is `help`: both reach QEMU's command line.
- Signal lists are read from the code (see [nodesignals](nodesignals.md)). `sensors` and `actuators` on a script or FMU plant, and `inputs` and `outputs` on a controller, are refused; a device plant lists its own, and an openplc node's `io` map, `inputs` and `outputs` are written back as read, since they rename the program's variables. An openplc binding is checked against the `io` map only when the node has one; without it the names are the program's variables, checked by `nodesignals`. An openplc `step` needs no `io` map.
- Map-keyed blocks (protocol signals, DNS records, the OpenPLC `io` map) are checked in key order, so the same input always reports the same error.

## Tests

Tier 1 and tier 2, next to the sources: one table per grammar area (`parse_*_test.go`, `validate_*_test.go`, `routing*_test.go`, `protocol*_test.go`), the `Descriptor` API with a full encode-decode round trip and nodes that outlive their type (`descriptor_api_test.go`), node ids: the default, the rule, uniqueness and a rename after a save (`nodeid_test.go`), and the deploy rules, one case per problem code plus one scenario breaking several rules at once (`problems_test.go`), each conflict between nodes read as a scenario and reported (`problems_conflicts_test.go`), and binding settings against the shipped descriptors (`bindingsettings_test.go`). `routing*_test.go` also renders the parsed routing block through `schema/render`, and `protocoltype_test.go` reads the repository's `protocols/` library. The package has no host boundary, so no tier 4 test. `annotation_compat_test.go` holds a descriptor without arrow anchors, `locked` and `alt`, and checks it loads and is written back byte for byte.
