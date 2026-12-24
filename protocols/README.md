# Heracles Protocol Library (`protocols/`)

The shared library of industrial protocols the framework speaks, one descriptor per protocol. A node's `protocols:`
binding names a protocol by its id, which is the descriptor's file name without `.yaml`.

## What a descriptor is for

It is the single source of a protocol's roles and settings:

- **The editor** draws a binding from it: the roles to choose from and one control per setting.
- **The backend** checks a binding against it: a wrong role, an unknown setting or a wrong value is refused on a save,
  a missing required setting before a deploy (see [`domain/scenario`](../docs/modules/backend/domain/scenario.md)).

What a descriptor cannot say stays in code: the syntax of signal addresses and the rules that tie settings together
are in `backend/domain/scenario/protocol.go`, and the wire stack in `runners/node-runner/src/runner/protocols/`. A new
setting needs its line here and its use in the runner. A new protocol also needs its entry in `knownProtocols` and in
the runner's dispatch (`runners/node-runner/src/runner/node.py`). The `runtime` block only tells the reader which class
implements the protocol.

### Shape

```yaml
id: <string> # must match the filename
ui:
  icon: <string> # Lucide icon name or "si:" plus a brand slug, free string
  label: <string> # display name

runtime:
  module: <string> # dotted path under runners/node-runner/src/runner/protocols, documentation only
  class: <string> # class name, documentation only

roles: # the roles this protocol offers a node
  - id: <string> # e.g. "client", "server"
    label: <string>
    description: <string> # optional

config: # the settings of a binding
  - <field spec> # see "Field spec" below

signals: # how a signal is addressed
  label: <string> # e.g. "Registers", "Tags"
  address:
    template: <string> # the form of an address, shown by the editor
    pattern: <string> # regex the composed address must match
  fields: # the parts of the address
    - <field spec>
```

### Field spec

A field spec describes one setting, or one part of a signal's address:

```yaml
key: <string>              # the key in the binding's config
label: <string>
kind: string | integer | float | boolean | enum | duration
      | can_bus            # a CAN bus the node is on
      | bus_member         # another node on the bus the can_bus setting names
unit: <string>              # optional, such as "ms": shown beside the value
default: <string>            # a quoted string, whatever the kind; the editor starts a
                             #   required setting from it
required: <bool>              # a deploy needs it
secret: <bool>               # a credential: kept out of the source, never shown
roles: [<role id>, ...]     # optional; omitted means the field applies to every role

# numeric constraints (kind: integer | float)
min: <number>
max: <number>
step: <number>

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
| [`opcua`](opcua.yaml) | asyncua (`runners/node-runner/src/runner/protocols/opcua.py`) | server, client | OPC-UA address-space variable nodes, addressed by NodeId string (`ns=2;s=Tag`), typed with the OPC UA built-in types and directional; dotted identifiers are served in folders; the client subscribes (or polls) and writes on change. Secured by default (Basic256Sha256, SignAndEncrypt) over a scenario PKI the backend issues into `src/pki`. |
| [`mqtt`](mqtt.yaml) | mosquitto, paho-mqtt, pysparkplug (`runners/node-runner/src/runner/protocols/mqtt.py`) | broker, client | MQTT 3.1.1 and 5: an embedded broker, or a client exchanging points as plain or JSON payloads (a topic per point, published on change, retained) or as Sparkplug B metrics (edge node with births, data, deaths, commands and rebirth; or host application with STATE). |
| [`dnp3`](dnp3.yaml) | dnp3py (`runners/node-runner/src/runner/protocols/dnp3_stack.py`) | outstation, master | DNP3 over TCP: binary/analog inputs and outputs and counters, analogs as scaled int32; the outstation raises class 1/2/3 events and takes CROB and analog commands (direct or select-before-operate); the master runs integrity and event polls and commands its outputs on change. |
| [`canopen`](canopen.yaml) | canopen (`runners/node-runner/src/runner/protocols/canopen_stack.py`) | slave, master | CANopen SDO: Object Dictionary entries over a scenario CAN bus (authored with `bus`/`target`, resolved by the backend), each `input` or master-writable `output`. |
| [`goose`](goose.yaml) | libiec61850 (`runners/node-runner/src/runner/protocols/goose.py`) | publisher, subscriber | IEC 61850 GOOSE, positional mode: layer-2 multicast of a typed dataset (`goose:<position>:<type>`, with bool/real/int and IEC 61850's dbpos, quality and timestamp), 802.1Q tagged, with real stNum/sqNum and TAL retransmission behaviour. |
| [`mms`](mms.yaml) | libiec61850 (`runners/node-runner/src/runner/protocols/mms.py`) | client | IEC 61850 MMS, the SCADA-to-IED path: reads an IED's data attributes by object reference under a functional constraint (ST, MX, ...) and writes its settings (SP) on change. |
| [`goose_icd`](goose_icd.yaml) | libiec61850 (`runners/node-runner/src/runner/protocols/goose.py`) | publisher, subscriber | IEC 61850 against a supplied data model (a `.cfg` generated from an ICD/CID): the publisher serves it over MMS and publishes its GOOSE; the subscriber receives a publisher's control block, resolved from the publisher's model (data set, APPID, MAC, VLAN, member types). Signals are object references (`goose_icd:IED1LD0/XCBR1.Pos.stVal`). |
