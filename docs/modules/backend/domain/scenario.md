# domain/scenario

## Purpose

`backend/domain/scenario` owns the grammar of `scenario.yaml` and of node-type files, and every rule a scenario must satisfy before it is saved or deployed. It sits in the domain layer and turns authored YAML into the validated types of [`schema`](../schema.md), and those types back into YAML. Its callers are `domain/scenario/storage`, which reads and writes the files and hands in a loader for node types; `orchestration/management`, which encodes node types for the editor and decodes the protocol library it reads; the orchestrator, which runs the deploy-only checks; and `domain/deployment`, which resolves name targets to addresses. It calls only `schema`, the address rules of [`domain/openplc`](openplc.md), and the name and channel checks of [`adapters/netlink`](../adapters/netlink.md) and [`adapters/dot11`](../adapters/dot11.md). It is pure: it does no I/O and does not log, and its callers log the outcome.


## Data model

```mermaid
classDiagram
    class Descriptor {
        -rawScenario raw
        +Marshal() bytes
        +TypeRefs() list
        +SetMetadata(description, icon)
        +SetIdentity(id, name, description, icon)
        +SetTopology(topology, load)
        +Resolve(load) Scenario
    }
    class TypeLoader {
        <<function>>
        id to bytes, found, error
    }
    class rawScenario {
        +resolveTypes(load) rawScenario
        +validate() Scenario
    }
    class rawNode {
        -bool resolved
        +validate() Node
    }
    class protocolMeta {
        roles
        parseAddress(addr)
        feeds(role, addr)
        checkBinding(role, config, signals)
    }
    class Scenario {
        <<schema>>
    }
    Descriptor *-- rawScenario
    rawScenario *-- "many" rawNode
    Descriptor ..> TypeLoader : loads types through
    rawScenario ..> Scenario : validates into
    rawNode ..> protocolMeta : checks bindings with
```

| Type | Role |
| :--- | :--- |
| `Descriptor` | A decoded `scenario.yaml`: what storage reads, edits and writes back without touching the grammar. |
| `TypeLoader` | Supplied by the caller: the bytes of a node-type file by id, and whether it exists. Storage decides where types live. |
| `raw*` types | The on-disk mirror of each `schema` type whose two shapes differ; a type written exactly as the schema holds it is an alias, and its `yaml:` tags are on the schema type. Overridable lists and `url` are pointers, so an explicit empty value (clear) stays distinct from an absent key (inherit the type's). |
| `protocolMeta` | One entry of `knownProtocols` per protocol a binding may name (`modbus_tcp`, `ethernet_ip`, `opcua`, `canopen`, `goose`, `goose_icd`, `mms`, `dnp3`, `mqtt`): what its descriptor cannot say: its address syntax, which points it writes into the node's data table, and the rules that tie settings or signals together (a username needs a password, two points may not overlap). It mirrors the runner's protocol stacks. |

Decoding refuses unknown keys everywhere, custom unmarshalers included (`image` and package entries also accept a bare string). Every `raw*` type has a `validate` method that returns its `schema` counterpart or an error naming the offending field; `encode.go` holds the reverse conversions.

## Data flows

### Load: decode, resolve, validate

```mermaid
flowchart TD
    A["DecodeDescriptor(bytes)"] --> B["Resolve(load)"]
    B --> C{"node has type?"}
    C -- no --> R["refuse: every node comes from a library type"]
    C -- yes --> D["load type once per id, check the id is a path element"]
    D --> E["mergeRawNode: node fields over the type, env merged by key"]
    E --> F["rawScenario.validate"]
    F --> G["signals, nodes, links, buses"]
    G --> H["cross rules: unique MACs, name targets"]
    H --> I["layout and annotations"]
    I --> J["schema.Scenario"]
```

Every node comes from a library node type, built-in or custom: a node without a `type:` reference is refused, naming the node. A node is overlaid on its type before any rule runs, so validation sees self-contained nodes. A node may not declare its own `ui` (it inherits its type's), a type may not reference another type, and a missing type fails the whole scenario. Each node then passes its rules in a fixed order: identity (a Docker-safe name, a known runtime), host access (binds, seed files, published ports), command and image, the block its runtime requires, protocol bindings, presentation, interfaces and gateway, posture (resources, security, egress, actor, resolver), and finally Dockerfile ownership for `image.build`. A node's `id` is checked after its rules: a node without one takes its name, then the id must match the id rule and be unique among the nodes (`duplicate node id "x"` otherwise). Links are checked against the validated nodes: a wired interface ends at most one cable, and none is fine (the interface belongs to the node, and deploys without a cable), and a radio link joins an access point and a station (or two mesh radios) on the same SSID, channel and security scheme.

### Save: write a topology back

```mermaid
flowchart TD
    A["SetTopology(topology, load)"] --> L{"type set and loads?"}
    L -- yes --> O["onlyOverrides: id, name, type and the fields that differ"]
    L -- no --> X["write the node in full, keeping its type reference"]
    O --> Y["drop layout entries and arrow anchors of absent nodes and buses"]
    X --> Y
    Y --> M["Marshal"]
```

Every node is written with its id, its name when it had none, so a node read from a descriptor written before ids existed keeps that id once saved, even when it is renamed later. A typed node stays a live reference to its type: only the fields that differ from the type are written, env per key. The type is first read back as a node placed from it, so another spelling of the same value (`1000ms` for `1s`) is no difference. A topology carries whole nodes: a list or `url` the node leaves empty and the type sets is written as an explicit `[]` or `""`, which clears it. A block the node lacks (`resources`, `security`, ...) and an environment variable it dropped inherit the type's. A node's `ui` is never written. A node with no type, or whose type is gone or unreadable, is written in full with whatever reference it has, so the `Resolve` that follows refuses it by name. Storage resolves the result again before it commits the file, so a save never stores a scenario that does not load.

### Canvas annotations

The `annotations` list of `scenario.yaml` is the canvas drawing layer. Every kind is one flat mapping that uses the keys named for it, and every key is omitted when unset:

| Key | Kinds | Meaning |
| :--- | :--- | :--- |
| `id`, `kind` | all | The drawing's id and its kind: `arrow`, `boundary`, `zone`, `subnetLabel`, `text`, `image` or `shape`. |
| `x`, `y`, `w`, `h` | zone, subnetLabel, text, image, shape | Position and size. |
| `x1`, `y1`, `x2`, `y2` | arrow, boundary | Start and end points. |
| `bend_x`, `bend_y` | arrow, boundary | The bend offset from the straight midpoint. |
| `color` | all but image | A free string the editor interprets; the backend stores it unchecked. |
| `label`, `sublabel`, `text`, `protocol` | per kind | The captions: `label` on a boundary, zone, subnetLabel or shape, `sublabel` on a subnetLabel, `text` on a text, `protocol` on an arrow. |
| `dashed` | arrow, zone, shape | A dashed shaft or outline. |
| `double_headed` | arrow | An arrowhead at both ends. |
| `geometry`, `filled` | shape | `rectangle`, `ellipse` or `triangle`, and a tinted interior. |
| `path`, `aspect_ratio`, `alt` | image | The photo under `src/files/`, its width over height, and its text alternative. |
| `start_anchor`, `end_anchor` | arrow | `{node: <node name>, side: top \| right \| bottom \| left}`: the end follows that side of the node in the editor. |
| `locked` | all | The editor must not move or edit the drawing; the backend only stores it. |

Validation rejects an unknown `kind`, a shape's unknown `geometry`, and an anchor whose `node` is not a node of the scenario or whose `side` is not one of the four. Texts and `color` have no rule and no length limit. An anchored arrow keeps `x1`, `y1`, `x2`, `y2` as its last drawn position, so a reader that ignores anchors still draws it.

Anchors follow the rule of the layout entries, not the rule of links. On a save, `SetTopology` drops an anchor whose node is not in the topology being written, and that end becomes a free point where it was last drawn: deleting a node never fails a save because an arrow pointed at it. Nothing in the backend renames a node (a client writes the whole topology), so a client that renames a node rewrites the anchors with it, or loses them at the next save. A descriptor edited by hand that anchors an arrow to a missing node does not load.

`start_anchor`, `end_anchor`, `locked` and `alt` came after the first format. A descriptor that uses none of them is read as before and written back byte for byte.

### Deploy readiness

Saving accepts an unfinished scenario: a plant with no signals yet, a bus with one member, a client binding with no host. What a save does refuse in a binding is a wrong value: `CheckBindings` compares the role and each setting with the protocol's descriptor (`protocols/*.yaml`) and refuses a role it does not offer, a setting the role does not have, and a value of the wrong kind, out of range, outside the options or not matching the pattern. An error never quotes a secret. `DeployProblems` runs the rules that matter only when the scenario runs and returns every problem found, not just the first, so an editor can list them all: no secret is still `schema.RedactedSecret` (a value this host does not hold); every plant has a sensor or an actuator; every field-bus name is a declared signal with one publishing node, and no field-bus input is also written by the node's own protocol bindings; every bus has at least two members; every protocol binding passes `CheckBindings` (a file may be written by hand) and has every setting its role requires; every CANopen binding names a CAN bus its node is on and, for a master, another member of it; no two published ports open the same host port and protocol (every node binds the one publish address, so Docker could start only the first); every node that speaks GOOSE has `NET_RAW`. `ValidateDeployReady`, which a deploy calls, returns the same problems joined into one error, or nil.

Each `Problem` carries a stable `Code`, a `Target` (kind, name, optional field), the configuration `Section` it is fixed in, a one-sentence `Message` naming the target and a one-sentence `Remedy`. The texts live next to each rule, so clients never copy one. The codes, one per rule:

| Code | Target | Section | Field |
| :--- | :--- | :--- | :--- |
| `secret_unset` | the node | `secrets` | the secret's path within the node, as `schema.UnsetSecrets` names it, such as `Env[TOKEN#0]` |
| `plant_without_io` | the node | `plant` | |
| `signal_undeclared` | the node | `signals` | the signal id |
| `input_also_protocol_fed` | the node | `signals` | the signal id |
| `signal_two_writers` | the second publishing node | `signals` | the signal id |
| `bus_too_few_members` | the bus | `bus` | |
| `protocol_setting_invalid` | the node | `protocols` | |
| `protocol_setting_missing` | the node | `protocols` | the setting's key, such as `port` |
| `canopen_bus_unknown` | the node | `protocols` | |
| `canopen_node_not_on_bus` | the node | `protocols` | |
| `canopen_target_self` | the node | `protocols` | |
| `canopen_target_not_on_bus` | the node | `protocols` | |
| `vm_image_missing` | the node | `general` | `vm.disk`, `vm.usb_image` or `vm.initrd` |
| `vm_image_unreadable` | the node | `general` | `vm.disk`, `vm.usb_image` or `vm.initrd` |
| `vm_disk_unusable` | the node | `general` | `vm.disk` |
| `vm_kernel_unusable` | the node | `general` | `vm.disk` |
| `vm_usb_image_unusable` | the node | `general` | `vm.usb_image` |
| `host_port_duplicate` | the node of the later rule | `container` | the host port and protocol, such as `8086/tcp` |
| `host_port_taken` | the node | `container` | the binding, such as `127.0.0.1:8086/tcp` |
| `interface_name_reserved` | the node | `interfaces` | the interface name, such as `eth0` |
| `goose_without_raw_socket` | the node | `container` | `security.cap_add` |
| `image_missing` | the image reference | none | |
| `script_signals_missing` | the node | `plant` for a plant, `general` for a controller | |
| `openplc_variable_unsupported` | the node | `signals`, or `protocols` for a binding | |

`image_missing` is built by `MissingImageProblem` for the caller that checks the host's images (`orchestration.CheckScenario`); the five `vm_*` problems by `VMImageMissingProblem`, `VMImageUnreadableProblem` and `VMImageUnusableProblem` for the same caller, which reads the files a vm node names and passes the use (`VMImageDisk`, `VMImageKernel`, `VMImageUSB`), the file's format text and the remedy; `host_port_taken` by `HostPortTakenProblem` for the same caller, which knows the running scenarios and probes the host, and passes the binding and who holds it (`scenario "x", node "y"`, or another program on the host); the last three come from [nodesignals](nodesignals.md), which reads the nodes' code; the package itself does no I/O. A node's signals are read from its code, not authored: before `DeployProblems` runs, `nodesignals.Resolve` fills in a plant's sensors and actuators, a controller's inputs and outputs and an openplc node's `io` map from the scripts, FMUs and programs, so the field-bus rules check what the code declares. Problems come in rule order (secrets, field bus, buses, CANopen, published host ports), then scenario order. A published port rule is read by `schema.ParsePublishedPort`, the one reader of its syntax. An unknown field-bus name is reported once, as undeclared, and not checked for writers; a CANopen binding whose bus is unset or unknown still has its master target checked for presence and self-reference.

### Node types and the protocol library

`DecodeType` turns a type file into a `schema.NodeType` named by its id: the file may not carry a name or a node `id`, and its node has no id. A `package_catalog`, which node types of older exports carry, is ignored. `ValidateTypeBody` applies the authored-type id rule (`ValidTypeID`) and the same decode, so an accepted body always loads. `EncodeType` writes a node back as a type body, without its id, name and type reference; `WithCategory` appends the category a library folder gives a type file, keeping the original bytes. `DecodeProtocolType(data, id)` decodes one descriptor of the protocol library, rejecting unknown fields, an invalid id and a descriptor that declares an id other than the one its file is named by; `orchestration/management` reads the directory.

## Boundaries

- `config.toml`: none.
- Host resources: none. The package touches no filesystem, network or process.
- Values shared with other layers: the protocol ids, roles and config keys exported in `protocol.go` (CANopen, GOOSE, OPC UA, Modbus, MQTT, MMS) are the spellings `domain/deployment` and the runners read.

## Invariants and errors

- A `schema.Scenario` returned by `Resolve` or `Parse` satisfies every save-time rule; no other layer validates it again, and `DeployProblems` only adds the deploy-time rules.
- Every node `Resolve` returns comes from a library node type. `Parse` checks the grammar only: it resolves no type and requires none, so stores never load a scenario through it.
- Encoding is the inverse of validation: a validated scenario written by `SetTopology` and `Marshal` decodes and resolves to the same value.
- An arrow anchor in a loaded scenario names one of its nodes and a known side.
- A node name is a Docker object name: a letter or digit, then letters, digits, `_`, `.` and `-`. Deploy derives container names and host paths from it without sanitising.
- A node id is 1 to 128 characters among letters, digits, `_`, `.` and `-`, not starting with `.` (a client generates it, a UUID or a nanoid fits), unique among the scenario's nodes; a missing one is the node's name. The bound covers every deployable name, whose container hostname Linux limits to 64 bytes. An id is identity only: links, buses, layout, annotations and signal bindings name the node, and deploy never reads the id. A type's `id` never reaches the node placed from it.
- Values that land verbatim in generated files are refused at save: interface names the kernel would not accept, non-canonical prefixes, routing secrets that are not one `frr.conf` token, WireGuard values with a line break, SSIDs that could break a daemon config line, MACs outside colon-hex.
- `schema.RedactedSecret` passes save-time validation in place of a secret (a WEP key, an MQTT or OPC UA user list): it stands for a value the store keeps out of `src/`, validated once filled. A provider `api_key` is accepted in clear without `export_key` too: the store takes it out of `src/` on write.
- `DecodeType` refuses a type that sets a name, an id or a provider's `api_key`: a type is a shared template with public values, and a key belongs on each node that uses it.
- Every failure is an error naming the offending element (node, interface, link index, field); the first failure ends save-time validation. Deploy-time rules collect every problem instead. Errors name a secret's field or position, never its value.
- A `vm` block names its launch traits (`boot`, `kernel_args`, `disk_bus`, `display`, `accel`, `cpu_model`, `arch`), each optional with its default. The legacy `kind:` (the guest OS) is still read, in scenarios and in node types alike, and maps to the traits it drove: `windows` to `disk_bus: sata` and `display: graphical`, `pfsense` to `disk_bus: sata`, `zephyr` to `boot: kernel`, `arch: i386`, `accel: emulated`, `rtems` to `boot: kernel`, `arch: i386`, `kernel_args: --console=/dev/com1`, and `linux`, `vyos`, `opnsense`, `mikrotik` to the defaults. A save writes the traits only, leaving defaults out. A block with both `kind` and a trait is refused, since which one was meant cannot be told. A kernel boot may name an `initrd`, a file under the same name rules as `disk` (relative, no `..`; `files/` for one of the scenario's own files): validation refuses it with any other boot, judged on the resolved boot, so a legacy `kind` that boots a kernel takes one. It has no "unusable" problem, because any file can be an initrd (`VMImageInitrd`). Validation also refuses `kernel_args` without `boot: kernel`, a `disk_bus` on a kernel boot (it attaches no disk), a kernel command line that is not printable ASCII of at most 2048 bytes, and a `cpu_model` that is not a QEMU model name followed by `+flag`, `-flag` or `key=value` properties, or is `help`: both reach QEMU's command line.
- Signal lists are read from the code (see [nodesignals](nodesignals.md)). A script plant's `sensors` and `actuators` and a controller's `inputs` and `outputs` are accepted on read, ignored by a deploy and never written back; a device plant keeps authoring its lists, and an openplc node's `io` map, `inputs` and `outputs` are written back as read, since they rename the program's variables. An openplc binding is checked against the `io` map only when the node has one; without it the names are the program's variables, checked by `nodesignals`. An openplc `step` no longer needs an `io` map.
- Map-keyed blocks (protocol signals, DNS records, the OpenPLC `io` map) are checked in key order, so the same input always reports the same error.

## Tests

Tier 1 and tier 2, next to the sources: one table per grammar area (`parse_*_test.go`, `validate_*_test.go`, `routing*_test.go`, `protocol*_test.go`), type resolution and merging (`resolve_test.go`, `raw_test.go`), the `Descriptor` API with a full encode-decode round trip and the refusal of a node with no loadable type (`descriptor_api_test.go`), node ids: the default, the rule, uniqueness, a rename after a save and a type that carries one (`nodeid_test.go`), and the deploy rules, one case per problem code plus one scenario breaking several rules at once (`problems_test.go`), and binding settings against the shipped descriptors (`bindingsettings_test.go`). `routing*_test.go` also renders the parsed routing block through `schema/render`, and `protocoltype_test.go` reads the repository's `protocols/` library. The package has no host boundary, so no tier 4 test. `annotation_compat_test.go` holds a descriptor written before arrow anchors, `locked` and `alt` existed, and checks it loads and is written back byte for byte.

The subpackage `scenariotest` is test support for every package whose fixtures hold nodes: one minimal library type per runtime (`fixture`, `fixture_plant`, `fixture_controller`, `fixture_vm`, `fixture_hardware`, `fixture_openplc`; the image type also serves network, proxy and dns nodes), each the smallest valid node of it. A fixture node sets its own runtime block, which replaces the type's, so it reads as it would without the reference. `WriteTypes` and `TypesDir` put the types in a library or a scenario's `src/nodes/`, `Loader` serves them as a `TypeLoader`, and `Typed` and `TypedYAML` give every untyped node of a topology or a descriptor its runtime's type.
