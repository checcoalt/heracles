# Heracles Protocol Library (`protocols/`)

The shared library of industrial protocols the framework speaks, one descriptor per protocol. A node's `protocols:`
binding names a protocol by its id, which is the descriptor's file name without `.yaml`.

## What a descriptor is for

It is the single source of a protocol's roles and settings:

- **The editor** draws a binding from it: the roles to choose from and one control per setting.
- **The backend** checks a binding against it: a wrong role, an unknown setting, a wrong value or a missing required
  setting blocks a deploy, never a save (see [`domain/scenario`](../docs/modules/backend/domain/scenario.md)).

The backend reads the descriptors once, at startup, and does not start when one is missing or invalid.

What a descriptor cannot say stays in code: the syntax of signal addresses and the rules that tie settings together
are in `backend/domain/scenario/protocol.go`, and the wire stack in `runners/node-runner/src/runner/protocols/`. A new
setting needs its line here and its use in the runner. A new protocol also needs its entry in `knownProtocols` and in
the runner's dispatch (`runners/node-runner/src/runner/node.py`).

### Shape

```yaml
label: <string> # display name

roles: # the roles this protocol offers a node
  - id: <string> # e.g. "client", "server"
    label: <string>

config: # the settings of a binding
  - <field spec> # see "Field spec" below

address_format: <string> # the form of a signal's address, shown by the editor
```

The file name is the protocol's id, which the file does not repeat.

### Field spec

A field spec describes one setting:

```yaml
key: <string>              # the key in the binding's config, once per descriptor
label: <string>
kind: string | integer | float | boolean | enum
      | wired_interface    # a wired interface of the node
      | can_interface      # a CAN interface of the node
unit: <string>              # optional, such as "ms": shown beside the value
default: <string>            # a quoted string, whatever the kind, that the field itself
                             #   accepts; the editor starts a required setting from it
required: <bool>              # a deploy needs it
secret: <bool>               # a credential: kept out of the source, never shown
roles: [<role id>, ...]     # optional; omitted means the field applies to every role

# numeric constraints (kind: integer | float)
min: <number>
max: <number>

# enum constraints (kind: enum)
options:
  - value: <string>
    label: <string>

# string constraints (kind: string)
pattern: <string>            # regex
```

Every value is a string in the binding, as in the YAML of a scenario.

## Protocol files

| Protocol | Wraps | Roles | Purpose |
| :--- | :--- | :--- | :--- |
| [`modbus_tcp`](modbus_tcp.yaml) | pymodbus (`runners/node-runner/src/runner/protocols/modbus.py`) | server, client | Modbus TCP: holding/input registers (int16 by default; uint16, int32, uint32, float32, with a scale) and coils/discrete inputs, each `input` or client-writable `output`; the client reads in contiguous blocks and writes on change. |
| [`ethernet_ip`](ethernet_ip.yaml) | cpppo (`runners/node-runner/src/runner/protocols/ethernet_ip.py`) | server, client | EtherNet/IP CIP tags with a Symbol Object browse (pycomm3 `LogixDriver` works unmodified), typed (REAL/DINT/INT/SINT/BOOL) and directional; input tags refuse writes. With `implicit_io`, class 1 I/O: a server is also an adapter serving its tags as assemblies, a client a scanner exchanging them every RPI over UDP 2222. |
| [`opcua`](opcua.yaml) | asyncua (`runners/node-runner/src/runner/protocols/opcua.py`) | server, client | OPC-UA address-space variable nodes, addressed by NodeId string (`ns=2;s=Tag`), typed with the OPC UA built-in types and directional; dotted identifiers are served in folders; the client subscribes (or polls) and writes on change. Secured by default (Basic256Sha256, SignAndEncrypt) over a PKI the backend issues for the scenario, outside its sources. |
| [`mqtt`](mqtt.yaml) | mosquitto, paho-mqtt, pysparkplug (`runners/node-runner/src/runner/protocols/mqtt.py`) | broker, client | MQTT 3.1.1 and 5: an embedded broker, or a client exchanging points as plain or JSON payloads (a topic per point, published on change, retained) or as Sparkplug B metrics (edge node with births, data, deaths, commands and rebirth; or host application with STATE). |
| [`dnp3`](dnp3.yaml) | dnp3py (`runners/node-runner/src/runner/protocols/dnp3_stack.py`) | outstation, master | DNP3 over TCP: binary/analog inputs and outputs and counters, analogs as scaled int32; the outstation raises class 1/2/3 events and takes CROB and analog commands (direct or select-before-operate); the master runs integrity and event polls and commands its outputs on change. |
| [`canopen`](canopen.yaml) | canopen (`runners/node-runner/src/runner/protocols/canopen_stack.py`) | slave, master | CANopen SDO: Object Dictionary entries over a scenario CAN bus (`iface` is the node's interface on it, `node_id` is a slave's own id or that of the slave a master polls), each `input` or master-writable `output`. |
| [`goose`](goose.yaml) | libiec61850 (`runners/node-runner/src/runner/protocols/goose.py`) | publisher, subscriber | IEC 61850 GOOSE, positional mode: layer-2 multicast of a typed dataset (`goose:<position>:<type>`, with bool/real/int and IEC 61850's dbpos, quality and timestamp), 802.1Q tagged, with real stNum/sqNum and TAL retransmission behaviour. |
| [`mms`](mms.yaml) | libiec61850 (`runners/node-runner/src/runner/protocols/mms.py`) | client | IEC 61850 MMS, the SCADA-to-IED path: reads an IED's data attributes by object reference under a functional constraint (ST, MX, ...) and writes its settings (SP) on change. |
| [`goose_icd`](goose_icd.yaml) | libiec61850 (`runners/node-runner/src/runner/protocols/goose.py`) | publisher, subscriber | IEC 61850 against a supplied data model (a `.cfg` generated from an ICD/CID): the publisher serves it over MMS and publishes its GOOSE; the subscriber receives a publisher's control block, resolved from the publisher's model (data set, APPID, MAC, VLAN, member types). Signals are object references (`goose_icd:IED1LD0/XCBR1.Pos.stVal`). |
