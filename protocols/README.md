# Heracles Protocol Library (`protocols/`)

The shared library of **industrial protocols** the framework knows how to speak. A
node's `protocols:` binding references a protocol by id (`protocol: <id>`) with descriptor-driven GUI fields. A new descriptor alone does not implement a protocol: domain validation in `backend/domain/scenario/protocol.go`, runner dispatch and a wire stack must also support its id. Protocol bindings are validated as described in [`domain/scenario`](../docs/modules/backend/domain/scenario.md).

This document is the **living map** of the library: it lists every protocol file,
what it wraps, and why it belongs here. Keep it in sync with the files — when a
protocol is added, removed, or changes, update the table in the same change. The runner-side implementation lives in
`runners/node-runner/src/runner/protocols/`.

## What a protocol file is

A protocol file is a **descriptor**, not a codec: the wire implementation lives in
`runners/node-runner/src/runner/protocols/` (pymodbus, cpppo, ...) and is looked up by id, not by
loading anything from this file at runtime. The descriptor exists so the backend can
validate the descriptor shape (binding roles and addresses still use the domain table `knownProtocols`), and so the
frontend's node config modal can render the right input for each field (a number
box, a dropdown, a table row) without protocol-specific UI code. The `runtime` block
below is documentation for humans reading the descriptor, pointing at the Python
class that implements it — it is never imported or executed from the YAML.

The filename (without `.yaml`) is the protocol id, the same id a node's
`protocols[].protocol` binding references.

### Shape

```yaml
id: <string>              # must match the filename
ui:
  icon: <string>           # Lucide icon name or "si:" plus a brand slug, free string
  label: <string>           # display name

runtime:
  module: <string>          # dotted path under runners/node-runner/src/runner/protocols, documentation only
  class: <string>            # class name, documentation only

roles:                       # the roles this protocol offers a node
  - id: <string>              # e.g. "client", "server"
    label: <string>
    description: <string>     # optional

config:                      # per-instance scalar settings (rendered as a form)
  - <field spec>              # see "Field spec" below

signals:                     # per-instance point list (rendered as a table, one row per point)
  label: <string>              # e.g. "Registers", "Tags"
  address:
    template: <string>          # composes/parses the existing "space:offset"-style address string
    pattern: <string>            # regex the composed address must match
  fields:                       # table columns, one per structured part of the address
    - <field spec>
```

### Field spec

A field spec describes one config field or one signal-table column — the same
shape either place, so the frontend's field-to-widget mapping has a single
implementation:

```yaml
key: <string>              # key in the config/signals map this field fills
label: <string>
kind: string | integer | float | boolean | enum | duration   # picks the widget
unit: <string>              # optional, e.g. "ms", "port" — rendered as a fixed
                             #   label beside the input, not part of the editable value
default: <string>            # always a quoted YAML string, whatever kind — the
                             #   frontend parses/formats it per kind, the same way
                             #   config/signals map values are strings on the wire
required: <bool>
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

`config` fields serialize into `ProtocolBinding.config` (`map[string]string`);
`signals` fields serialize into a single `ProtocolBinding.signals` entry via
`address.template`. Neither the Go domain type nor the wire proto change: this
descriptor is additive, a validation and UI-rendering aid layered on top of the
existing string-keyed maps.

## Protocol files

| Protocol | Wraps | Roles | Purpose |
| :--- | :--- | :--- | :--- |
| [`modbus_tcp`](modbus_tcp.yaml) | pymodbus (`runners/node-runner/src/runner/protocols/modbus.py`) | server, client | Modbus TCP: holding/input registers (int16 by default; uint16, int32, uint32, float32, with a scale) and coils/discrete inputs, each `input` or client-writable `output`; the client reads in contiguous blocks and writes on change. |
| [`ethernet_ip`](ethernet_ip.yaml) | cpppo (`runners/node-runner/src/runner/protocols/ethernet_ip.py`) | server, client | EtherNet/IP CIP tags with a Symbol Object browse (pycomm3 `LogixDriver` works unmodified), typed (REAL/DINT/INT/SINT/BOOL) and directional; input tags refuse writes. With `implicit_io`, class 1 I/O: a server is also an adapter serving its tags as assemblies, a client a scanner exchanging them every RPI over UDP 2222. |
| [`opcua`](opcua.yaml) | asyncua (`runners/node-runner/src/runner/protocols/opcua.py`) | server, client | OPC-UA address-space variable nodes, addressed by NodeId string (`ns=2;s=Tag`), typed with the OPC UA built-in types and directional; dotted identifiers are served in folders; the client subscribes (or polls) and writes on change. Secured by default (Basic256Sha256, SignAndEncrypt) over a scenario PKI the backend issues into `src/pki`. |
| [`mqtt`](mqtt.yaml) | amqtt, paho-mqtt, pysparkplug (`runners/node-runner/src/runner/protocols/mqtt.py`) | broker, client | MQTT 3.1.1: an embedded broker, or a client exchanging points as plain or JSON payloads (a topic per point, published on change, retained) or as Sparkplug B metrics (edge node with births, data, deaths, commands and rebirth; or host application with STATE). |
| [`dnp3`](dnp3.yaml) | dnp3py (`runners/node-runner/src/runner/protocols/dnp3_stack.py`) | outstation, master | DNP3 over TCP: binary/analog inputs and outputs and counters, analogs as scaled int32; the outstation raises class 1/2/3 events and takes CROB and analog commands (direct or select-before-operate); the master runs integrity and event polls and commands its outputs on change. |
| [`canopen`](canopen.yaml) | canopen (`runners/node-runner/src/runner/protocols/canopen_stack.py`) | slave, master | CANopen SDO: Object Dictionary entries over a scenario CAN bus (authored with `bus`/`target`, resolved by the backend), each `input` or master-writable `output`. |
| [`goose`](goose.yaml) | libiec61850 (`runners/node-runner/src/runner/protocols/goose.py`) | publisher, subscriber | IEC 61850 GOOSE, positional mode: layer-2 multicast of a typed dataset (`goose:<position>:<type>`, with bool/real/int and IEC 61850's dbpos, quality and timestamp), 802.1Q tagged, with real stNum/sqNum and TAL retransmission behaviour. |
| [`mms`](mms.yaml) | libiec61850 (`runners/node-runner/src/runner/protocols/mms.py`) | client | IEC 61850 MMS, the SCADA-to-IED path: reads an IED's data attributes by object reference under a functional constraint (ST, MX, ...) and writes its settings (SP) on change. |
| [`goose_icd`](goose_icd.yaml) | libiec61850 (`runners/node-runner/src/runner/protocols/goose.py`) | publisher, subscriber | IEC 61850 against a supplied data model (a `.cfg` generated from an ICD/CID): the publisher serves it over MMS and publishes its GOOSE; the subscriber receives a publisher's control block, resolved from the publisher's model (data set, APPID, MAC, VLAN, member types). Signals are object references (`goose_icd:IED1LD0/XCBR1.Pos.stVal`). |
