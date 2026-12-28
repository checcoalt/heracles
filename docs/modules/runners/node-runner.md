# runners/node-runner

## Purpose

`runners/node-runner` is the Python package `runner` and the `heracles/node-runner` image that
carries it. The runner is the process inside every `plant` and `controller` node's container: it
reads the spec the backend compiled for the node, runs the node's runtime (a PLC script, a plant
model, an FMU or a hardware board) on the scenario's step grid, serves or polls the node's protocol
stacks, and exchanges signal values with the other nodes through the field bus. The backend's
[`domain/deployment`](../backend/domain/deployment.md) writes the spec and starts the container with
`python -m runner /heracles/spec.json`; the field bus it talks to is the host's
[`signalloop`](../backend/domain/medium/signalloop.md) front. The `openplc-runner` image reuses the
same package as a library, for `openplc` nodes (`runner.openplc`). The runner ships no attacker or
defender logic: experimenters bring their own agents as separate nodes, and the runner only plays
the industrial device they act on.

## Data model

```mermaid
classDiagram
    class NodeSpec {
        name
        block: Plant / Controller / OpenPLC
        protocols: ProtocolBinding[]
        logging: Logging
        bus: Bus
    }
    class NodeRuntime {
        run(on_first_step)
        stop()
    }
    class Stepper {
        <<abstract>>
        dt
        step()
        close()
    }
    class BusClient {
        connect()
        wait_start(node)
        pull()
        push()
    }
    class ProtocolStack {
        <<abstract>>
        prepare()
        start()
        stop()
    }
    class IoBackend {
        <<abstract>>
        read_point(ref)
        write_point(ref, value)
        sample(ref)
        snapshot()
    }
    class ProcessMemory {
        write_sample(name, value, timestamp)
        sample(name)
    }
    NodeSpec --> NodeRuntime : assembles
    NodeRuntime --> Stepper
    NodeRuntime --> BusClient
    NodeRuntime --> "0..*" ProtocolStack
    BusClient --> IoBackend
    ProtocolStack --> IoBackend
    IoBackend <|-- ProcessMemoryBackend
    IoBackend <|-- OpenPLCBackend
    ProcessMemoryBackend --> ProcessMemory
    Stepper ..> ProcessMemory : reads inputs, writes outputs
```

| Type | Role |
| :--- | :--- |
| `NodeSpec` (`spec.py`) | The parsed spec: the node's name, exactly one runtime block, its protocol bindings, logging and bus settings. |
| `NodeRuntime` (`node.py`) | Assembles the node from its spec and runs the step loop until `stop`. |
| `Stepper` (`runtimes/stepper.py`) | One runtime's step: `PlcScan`, `PlantSim`, `FmuPlant`, `HilPlant`, or `IdleStepper` for an `openplc` node, whose PLC scans by itself. |
| `ProcessMemory` (`process_memory.py`) | The node's data table: one `PointSample` (value, timestamp, validity) per signal. |
| `IoBackend` (`protocols/backend.py`) | The seam every stack and the bus client read and write through: process memory, or the OpenPLC image table (`OpenPLCBackend`). |
| `ProtocolStack` (`protocols/base.py`) | One protocol binding, served or polled on its own thread. |
| `BusClient` (`medium.py`) | The node's side of the field bus socket. |
| `StepTiming` (`step_timing.py`) | Per-step lateness and bus timings, flushed as the `step timing` log line. |

### The spec

The backend writes the spec from `backend/domain/deployment/runnerspec.go`; `spec.py` is its reader.
It is JSON in UTF-8, with durations as integer milliseconds:

| Key | Content |
| :--- | :--- |
| `name` | The node's name. |
| `plant` | `script`, `fmu` or `device` (exactly one), `sensors`, `actuators`, `step_ms`, `handshake_timeout_ms` with a device. |
| `controller` | `script`, `inputs`, `outputs`, `step_ms`. |
| `openplc` | `io` (signal to IEC 61131-3 located variable), `inputs`, `outputs`, `step_ms`. |
| `protocols` | A list of bindings: `protocol`, `role`, `config` (string map), `signals` (signal to address). |
| `logging` | `level`, `format`, `io_snapshot_interval_ms`. |
| `bus` | `exchange_timeout_ms`. |

The spec carries exactly one of the `plant`, `controller` and `openplc` blocks, and that block is what
tells the node's kind. `spec.py` declares the spec as dataclasses and reads it from their annotations: a
key no field has, a missing field without a default or a value of another type is a `SpecError` that
names the key by its path (`plant.step_ms`, `protocols[0].role`), so a runner image that does not match
the backend fails at once. What the values may be (one plant source, a positive step, known log levels,
signal names, addresses, protocol settings) the backend checks before it writes the spec. The runner has
no default for a protocol setting: the backend writes into `config` those of the protocol's descriptor
(`protocols/*.yaml`), and one that is missing ends the node with an error that names it.

## Data flows

### Startup and the step loop

```mermaid
sequenceDiagram
    participant Main as "__main__"
    participant RT as NodeRuntime
    participant Stacks as ProtocolStacks
    participant Bus as "BusClient (signalloop front)"
    participant Step as Stepper
    Main->>Main: load spec, configure logging
    Main->>RT: NodeRuntime(spec)
    Note over RT: build stepper, bus client, stacks
    Main->>RT: run()
    RT->>Stacks: prepare()
    RT->>Bus: connect()
    RT->>Bus: SET_ALL (a simulated plant's initial sensors)
    RT->>Bus: WAIT_START node
    Bus-->>RT: START start_ns
    loop every grid instant start_ns + k*dt
        RT->>Bus: GET (pull inputs)
        RT->>Step: step()
        RT->>Bus: SET_ALL (push outputs)
        Note over RT: after the first step only
        RT->>Stacks: start()
    end
    Main->>RT: stop() on SIGTERM or SIGINT
    RT->>Bus: close()
    RT->>Step: close()
    RT->>Stacks: stop(), all together, 3 s at most
```

`main` loads the spec and configures logging from it; a usage error exits 2 and a spec
error exits 1, each with one line on stderr. `run` prepares the stacks (a slow server is built
before the start instant), connects to the bus, publishes the initial sensors of a script or FMU
plant, and blocks in `WAIT_START` until the backend sets the scenario's start instant on
CLOCK_MONOTONIC. A controller's first step therefore reads the initial sensors, not zeros, of every
plant ready by the start. The loop then runs pull, step and push on the grid `start_ns + k * dt`. The first step is the first grid instant not yet passed, so a late or restarted
node keeps the scenario's phase; an overrun skips the instants it missed instead of bursting. A node
frozen while it waits, by a pause or by the host, takes one step as soon as it wakes, that of the last
instant passed; after its first step, `step timing` counts the instants in between as `missed`, a
pause's included. Stacks
start right after the first step, so no client ever reads a value the runtime has not computed.
Every part is released however `run` ends, and a failing release is a WARN line, not an error. The
stacks stop together: one still waiting for a peer that does not answer after 3 s is named in a WARN
line and ends with the process, before the container's grace runs out. An `openplc` node, whose
process goes on, waits for all of them.

### Runtimes

- **controller:** `PlcScan` copies the inputs into the script's view, calls its `scan()` and writes
  the outputs back (`runtimes/plc.py`). A script declares its pins as `INPUTS` and `OUTPUTS`,
  tuples or lists of strings the backend reads from the source to wire the node; at start, as the
  script leaves them once run, they must equal the spec's `inputs` and `outputs`, or the node fails
  naming both. Scripts may use the function blocks of `runtimes/blocks.py`
  (`Pid`, `Pt1`, `Ramp`, `TimerOn`, `TimerOff`, `RisingEdge`, `FallingEdge`).
- **plant, script:** `PlantSim` integrates the script's `derivatives()` from `initial()` and
  publishes `outputs()` as the sensors (`runtimes/plant.py`). A state without a derivative stays
  constant; a derivative of anything `initial()` does not hold ends the node. At start the script's
  `SENSORS` and `ACTUATORS` must equal the spec's `sensors` and `actuators`, and `outputs()` must
  return exactly `SENSORS`. A script without a constant declares no signal of that kind.
- **plant, fmu:** `FmuPlant` runs an FMI 2.0 co-simulation unit through fmpy (`runtimes/fmu.py`).
  The model description (at most 64 MiB) is read with the standard library's XML parser rather
  than fmpy's reader, which imports lxml. A signal is a Real, Integer, Enumeration or Boolean
  variable and keeps its type in process memory; a String is refused at startup.
- **plant, device:** `HilPlant` writes the actuators to a real board on `/dev/heracles-hil` and
  reads its sensors back, one line exchange per step at 115200 baud, frames capped at 512 bytes
  (`runtimes/hil.py`). At startup it asks the board for its signals every 0.5 s, skipping any other
  line it prints as it starts, until it declares them or the host's `handshake_timeout` is over.

Scripts run with `exec` inside the node's container, which is the isolation boundary. A script that
raises or calls `sys.exit`, at load or mid-run, ends the node with an error that names the script
line.

### Protocols

| `protocol` | Roles | Library |
| :--- | :--- | :--- |
| `modbus_tcp` | `server`, `client` | pymodbus 3.16 |
| `ethernet_ip` | `server`, `client`; class 1 implicit I/O optional | cpppo, plus the runner's encapsulation guards and `enip_io.py` |
| `opcua` | `server`, `client`, with security policies and users | asyncua |
| `canopen` | `slave`, `master` (SDO) over SocketCAN | canopen |
| `goose`, `goose_icd` | `publisher`, `subscriber` | pyiec61850 (libiec61850 1.6.1) |
| `mms` | `client` | pyiec61850 |
| `mqtt` | `broker` (a mosquitto child process), `client` (plain, JSON or Sparkplug B) | paho-mqtt 1.6, pysparkplug |
| `dnp3` | `outstation`, `master` over TCP | dnp3py |

A server exposes the node's signals at the binding's addresses and exchanges them with the node's
data table every step of the node, as a device answers with the values of its last scan. A DNP3
outstation looks for changes, its events, every `interval` instead, and a `goose` publisher every 4
ms; a `goose_icd` one follows the step. An `output` point, which clients may write, is one variable
for the node and its clients: a client's write goes to the node, any other change of the node's own
value is served, and when both changed it the client's write stands. A client polls a peer every
`interval`, counted from the start of a cycle, and writes what it reads into the
node's data table. A cycle longer than the interval is followed by the next one after 10 ms. Each
stack owns its threads and reads its I/O through `IoBackend`, never through the step loop. Inputs
from the network are bounded in code: Modbus frames by pymodbus's PDU limits, EtherNet/IP
encapsulation at 65511 bytes per message and 4096 bytes per datagram, at most 32 class 1
connections, HIL frames at 512 bytes. A malformed frame ends that request or session, never the
node. The class 1 transmit thread survives a failing read of the data table: that cycle sends
nothing, with one WARN per run of failures, so the scanner times the connection out as it would a
stalled device. Every class 1 connection of the node shares one socket on UDP port 2222, and a
datagram belongs to the connection with its sender and connection id. The MQTT broker's output is
read from a pipe, logged at DEBUG, and only its last 64 lines are kept for its errors.

What fails in a stack is logged once, not at every cycle: one WARN with its cause when it starts and
one INFO when it recovers. The message names what failed: `modbus peer failed` for the server a
client cannot reach or has lost, with `peer` as `host:port`, or `node <id>` on CANopen; `modbus
request failed` for a request the server refuses, with its address and signals; `opcua point failed`
for a single signal. A refused point leaves the others of its client working and is tried again at
every poll. A GOOSE subscriber has no connection to lose: `goose peer failed`, with the control
block reference, means that no frame came within the time the last one announced
(`timeAllowedToLive`), plus 1 s, or within 16 s of the start. A client that starts before its server
logs both lines. Meanwhile each point keeps its last value.

A value its wire type cannot hold never stops a stack. An integer stops at its type's limit and a
32-bit float overflows to infinity, with one WARN when that starts and one INFO when it ends (DNP3
logs nothing). Protocols that carry a quality report it:

| Protocol | Value past the type's range | NaN on an integer |
| :--- | :--- | :--- |
| DNP3 | the int32 limit with `OVER_RANGE`; a counter rolls over at 32 bits | 0 with `ONLINE` clear |
| OPC UA | the limit, `Uncertain_EngineeringUnitsExceeded`; a client writes the limit | null, `Bad_OutOfRange`; a client writes nothing |
| MQTT, JSON | infinity is `null` | `null` |
| MQTT, Sparkplug B | the metric type's limit | 0 |
| Modbus, EtherNet/IP, GOOSE, MMS | the limit | 0 |

Modbus and EtherNet/IP leave this conversion to the device, and real devices differ: stopping at the
limit is Heracles's choice.

An MQTT message a client cannot decode is dropped with one WARN per point or topic, and the session
goes on. A JSON payload is `{"value": ..., "timestamp": ...}`, the timestamp being when the value
was acquired, in milliseconds since the epoch; a received one without such a timestamp dates from
its arrival. In plain and JSON a value the node's data table has never held is not published. A
Sparkplug B rebirth repeats the `bdSeq` of the session's will, and a host logs the death its edge
node announces as `mqtt edge failed`. A broker that ends by itself is one ERROR line, `mqtt broker
ended`, with its last log lines.

A DNP3 outstation keeps the changes no master has read yet, 300 events per class at most, and drops
the oldest. It says so in its answers until the buffer has room again, and a master that sees it reads
every point at once instead of waiting for its next integrity poll. A command the outstation refuses
is logged as `dnp3 command failed` with the status, and goes out again at every poll until accepted.

## Boundaries

```mermaid
flowchart LR
    subgraph host["Host: backend"]
        dep["domain/deployment"]
        front["signalloop front"]
    end
    subgraph node["Node container"]
        runner["runner"]
    end
    peers["Peer nodes on the scenario's media"]
    board["HIL board"]
    dep -- "spec.json, Cmd, SIGTERM" --> runner
    runner -- "/bus/signalloop.sock" --> front
    runner -- "protocol stacks" --> peers
    runner -- "/dev/heracles-hil" --> board
```

- **Configuration:** the runner reads no `config.toml`; the backend copies these keys into the spec:
  [`[logging]`](../../config-reference.md#logging) `level`, `format` and `io_snapshot_interval`,
  [`[signal]`](../../config-reference.md#signal) `exchange_timeout`, and
  [`[hardware]`](../../config-reference.md#hardware) `handshake_timeout`. The image is
  [`[deployment]`](../../config-reference.md#deployment) `images.runner`.
- **Host resources:** the spec file `/heracles/spec.json`, the bus socket `/bus/signalloop.sock`, an
  FMU at `/heracles/plant.fmu`, the serial board at `/dev/heracles-hil`, the OPC UA PKI under
  `/heracles/pki`, the node's network interfaces and, for `canopen`, its SocketCAN interface. GOOSE
  needs a raw socket: a node with a `goose` or `goose_icd` binding gets `CAP_NET_RAW` and runs the interpreter copy
  `/app/.venv/bin/python-goose`, which carries that file capability.
- **Logging:** stdout, one line per record, in the same text or JSON encoding as the backend's
  [`logging`](../backend/logging.md) with color off (`time=... level=INFO msg=... key=value`). Node
  logs are data: they are recorded, streamed and parsed by field, so the runner never writes ANSI
  colors, whatever the terminal; a viewer colors them from the `level` field. Levels are TRACE,
  DEBUG, INFO, WARN and ERROR; libraries log from WARN up. Every `io_snapshot_interval` the node
  logs an `io` line with every signal's value and a `step timing` line (`period_us`, `steps`,
  `missed`, `skips`, and per-step `late_us`, `read_us`, `done_us`). Startup logs `node running`
  with `gil_enabled`. A script that imports an extension without free-threading support turns the
  GIL on, and the interpreter's own warning, naming that module, reaches the log.

### The image

`Dockerfile` builds on free-threaded CPython 3.14t from python-build-standalone, downloaded for the
build host's architecture (x86_64 or aarch64, from `uname -m`) and checked by sha256, then copied
into a `debian:bookworm-slim` runtime. Every build input is an ARG with a pinned default: base
images by multi-arch index digest, the interpreter release with one hash per architecture, SWIG's
wheels by hash, the libiec61850 and mbedtls tags with the commits they must resolve to. Debian
packages are not pinned: the base image digest fixes the release, and apt's signatures their
integrity. aarch64 builds the same way but is not tested on an arm64 host. A builder stage compiles
libiec61850 and pyiec61850 against that interpreter (`iec61850/build.sh`, SWIG with `-threads` and,
on a free-threaded build, `-nogil`); another installs the locked dependencies from `uv.lock`, with a
C compiler for pycryptodome, which has no free-threaded wheel. The runtime stage adds mosquitto for
the broker role, the `python-goose` copy and the non-root user `runner` (uid 1000).

A node imports a protocol's module, and the FMU and serial ones, only when its spec uses them, so
its memory and start-up time follow what it runs.

The step loop relies on free threading: protocol libraries parse in pure Python, and with the GIL
they delay the loop's wake-up. No module a node loads may turn the GIL back on, and the build
checks it: it imports every module of the runner and fails if the GIL is on. wrapt (through python-can) and protobuf (through pysparkplug) run in pure Python
(`WRAPT_DISABLE_EXTENSIONS`, `PROTOCOL_BUFFERS_PYTHON_IMPLEMENTATION`), and lxml is never imported.
The package itself still runs on CPython 3.11 and later: 3.13 for the local tests, 3.11 inside the
OpenPLC runtime, where the bridge keeps the GIL until the end-to-end measurements show it matters.

## Invariants and errors

- A spec that does not match the contract never starts a node: the runner exits 1 with the field's
  path.
- Steps run on the grid `start_ns + k * dt` of the scenario's shared start instant, never in a burst.
- No protocol client sees a value before the first step has computed it.
- Any failure after the spec is loaded, while the node is assembled or runs, ends a plant or
  controller node with one ERROR line, `node failed`, whose `error` is the cause, and exit code 1;
  SIGTERM ends a node with 0, running or still being assembled. An error of a kind the runner does
  not expect also carries its traceback, in `trace`.
- Passwords in a binding's `config` never appear in a log line or an error.
- Memory is bounded per peer and per message by the constants above; the data table holds one
  sample per declared signal.

## Tests

T1 unit tests and T2 wire tests (real servers and clients of each library on loopback) live in
`runners/node-runner/tests/`; tests needing `gcc`, `mosquitto` or pyiec61850 skip without them. The
end-to-end tests under `e2e/` run the image inside deployed scenarios (T4).
