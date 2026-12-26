# domain/nodesignals

## Purpose

`backend/domain/nodesignals` reads a node's signals from its code instead of the scenario file: a Python plant's `SENSORS` and `ACTUATORS` constants, a controller's `INPUTS` and `OUTPUTS`, an FMU plant's input and output variables, and an OpenPLC program's located variables. It never runs the code. It sits in the domain layer, beside [scenario](scenario.md), whose validated `schema.Scenario` it completes: `Resolve` writes the signals it reads into the nodes, the only place a scenario's signals are named, so the deploy rules of `scenario.DeployProblems` and the runner spec of [deployment](deployment.md) see what the code declares. `orchestration` resolves a scenario in `CheckScenario` and in a deploy, and `orchestration/management` lists the nodes' signals for the editor (`ListNodeSignals`), which `api` returns over the wire.

`ReadCode` is the one place the package touches the filesystem: it reads the files the nodes name under a scenario's `src/` directory (or a deploy snapshot's) at one moment, logging each at TRACE, and compiles nothing. `Of` and `Resolve` work on the `Code` it returns, so a caller holds the scenario's lock for the reads alone and an OpenPLC project compiles after the lock is released.

## Data model

```mermaid
classDiagram
    class Signal {
        +string Name
        +Direction Direction
        +string Address
        +string Type
        +string Source
    }
    class Direction {
        <<enumeration>>
        Input
        Output
        Memory
    }
    class Code {
        -map files
        -int64 maxBytes
        -program(ctx, archive) bytes
    }
    class ScriptError {
        +string File
        +int Line
        +string Reason
    }
    Signal --> Direction
```

| Type | Role |
| :--- | :--- |
| `Signal` | One signal: its name, its direction seen from the node, an OpenPLC variable's address, its type when the code states one (IEC for OpenPLC, FMI for an FMU), and the `src/`-relative file it was read from (`AuthoredSource`, `scenario.yaml`, for a list still authored in the scenario file). |
| `Direction` | `Input` (read from the field bus: an actuator, a controller input, an OpenPLC `%I` variable), `Output` (published: a sensor, a controller output, a `%Q` variable) or `Memory` (an OpenPLC `%M` variable, reached by the protocol bindings only). |
| `Code` | The files the nodes declare their signals in, each with its content or why it could not be read: confined to `src/` by `os.Root` and up to `management.node_code_max_bytes`. It also carries the function that turns an OpenPLC archive into its program (`deployment.OpenPLCCompiler.Program`). |
| `ScriptError` | A script whose constants cannot be read, with the file and the 1-based line. |
| `FMUVariable` | One input or output scalar variable of an FMI 2.0 model description. |
| `ErrConstantMissing`, `ErrNotFMU` | A script that does not assign a constant, an FMU a plant cannot run: its description cannot be read, is of another FMI version than 2.x, or has an input or output of a type no signal has (a String). |

## Data flows

### What each runtime's signals come from

| Node | Outputs | Inputs |
| :--- | :--- | :--- |
| plant, script | `SENSORS` | `ACTUATORS` |
| plant, FMU | variables with `causality="output"` | variables with `causality="input"` |
| plant, device | the authored `sensors` (the firmware holds them) | the authored `actuators` |
| controller | `OUTPUTS` | `INPUTS` |
| openplc | supported `%Q` variables | supported `%I` variables |

An OpenPLC variable's signal name is its name in lower case (`PLCSignalName`): IEC 61131-3 identifiers ignore case and the compiler records them in upper case, so `level AT %ID0 : REAL` in the program is signal `level`. `Of` returns only the variables the bridge can map, and leaves out an input that a binding of the node writes, of any runtime, since the node does not take it from the field bus; `Resolve` also reads the others, to report the ones something needs.

### Reading the constants

`ScriptConstants` reads only the lines that assign a constant at column zero, so what the rest of the script holds never matters. It accepts exactly one form per constant:

```python
SENSORS = ("level", "flow")          # a parenthesized tuple, trailing comma allowed
ACTUATORS = ["inflow"]               # or a list
INPUTS: tuple[str, ...] = ("level",)  # an annotation is skipped
OUTPUTS = ()                         # empty is allowed
```

The elements are plain string literals (no prefix, `u` or `r`); adjacent literals concatenate as in Python, and escapes decode as Python decodes them except `\N{...}`, which is refused. Everything else is a `ScriptError` naming the file and the line: an f-string or bytes element, a name, number or call, a bare tuple (`"a", "b"`), a parenthesized string without its trailing comma (`("a")` is a string), a set, a comprehension, code after the literal on its line, and a second assignment (refused, not last-wins, naming the first line). A constant never assigned at column zero is `ErrConstantMissing`: an indented assignment and an annotation without a value do not count. A script that changes a constant after assigning it (`SENSORS += ...`) is refused by `node-runner` at start, since the constant no longer equals the wiring. An assignment at column zero inside a triple-quoted string is read as one.

### Lists in the scenario file

The code is the one source of a script's or an FMU's signals: a scenario file that lists `sensors` or `actuators` for such a plant, or `inputs` or `outputs` for a controller, is refused. A device plant lists its own. An openplc node's authored `io` map, with its `inputs` and `outputs`, defines the node's signals and is written back as it was read, and its program is read all the same, so one that is missing or cannot run is found: it renames the program's variables to the scenario's signal names (often dotted, which a Structured Text identifier cannot hold), so dropping it would cut the wires that use those names.

### Resolve

```mermaid
flowchart TD
    A["Resolve(sc, code)"] --> B["each node's signals, from its code"]
    B -->|"code does not say"| P["problem on the node, no field-bus signal"]
    B -->|"host failure"| X["error"]
    B -->|"plant or controller"| D["write Sensors and Actuators, or Inputs and Outputs"]
    D -->|"plant with no signal"| P2["plant_without_io"]
    B -->|"openplc without an io map, after the other nodes"| F["io map: every supported variable, address:TYPE"]
    F --> G["field-bus inputs and outputs: supported %I and %Q another node names"]
    F -->|"unsupported or unknown, needed"| P3["openplc_variable_unsupported"]
    B -->|"openplc with an io map, other"| H["unchanged"]
    D --> U["once every node's code says: signal_unwritten for what a node reads and none writes"]
    G --> U
    H --> U
```

The field bus holds the signals the code names:

- every one a plant, a controller or an authored `io` map declares;
- an OpenPLC program's `%I` and `%Q` variables whose name one of those declares, or that one program writes (`%Q`) and the program of another node reads (`%I`). An `%I` that a binding of its own node writes stays off the bus, since the binding is its writer.

A program's local points are therefore not on the bus: a push button, a lamp, an output no other node reads, which is neither recorded nor listed by `ReadSignals`. Every supported variable is in the `io` map, where the protocol bindings reach it. `%M` variables never join the field bus.

The problems, each on the node, with an empty field but for `signal_name_invalid` and `signal_unwritten`, whose field is the signal:

| Code | Section | When |
| :--- | :--- | :--- |
| `script_signals_missing` | `plant` for a plant, `general` for a controller | The script or FMU does not exist or cannot be read, a constant is missing or malformed (the message names the file and line), or the FMU is not one `node-runner` takes: FMI 2.x, with a description that can be read, whose inputs and outputs are Real, Integer, Enumeration or Boolean. |
| `plant_without_io` | `plant` | The plant's code declares no sensor and no actuator. |
| `openplc_program_unusable` | `general` | The program does not exist or cannot be read, is neither an Editor project nor a program it compiled, or is a project that does not compile, whose message carries the compiler's own lines, or gives no result within `deployment.openplc_compile_timeout`. |
| `openplc_variable_unsupported` | `signals` | A variable the bridge cannot map whose name is on the field bus or bound by a protocol. |
| `openplc_variable_unsupported` | `protocols` | A binding names something that is not a located variable of the program. |
| `signal_name_invalid` | `signals` | A name on the field bus is empty or has whitespace, a control character, `=` or a character outside ASCII, which the lines of the [bus](medium/signalloop.md) cannot carry. |
| `signal_unwritten` | `signals` | The node reads a signal from the field bus and no node writes it, so its value stays at 0, as when a name is mistyped on either side or a plant runs without its controller. It is a warning: a deploy goes on. It is looked for only when every node's code says its signals, since the writer could be the one that does not; an input the node's own binding writes is `input_also_protocol_fed` instead. |

One function (`codeProblem`) tells a fault of the node's code from a failure of the host, for `Of` and `Resolve` alike. `Of` returns the first as an error that is the node's `scenario.Problem`; a failure of the host (a Docker daemon that cannot be reached, a cancelled call, a source directory that cannot be opened) is the error of the whole call, never a node's problem.

## Boundaries

- Imports `schema`, `domain/scenario` (for `Problem` and its codes), `domain/openplc` and `logging`; it never imports orchestration or api.
- No code runs: the assignments of a script are read as text, an FMU's `modelDescription.xml` is read with `encoding/xml` in strict mode, which reads no DTD and expands no external entity, and an OpenPLC program's variables come from `openplc.ProgramVariables`. The model description is capped at 64 MiB decompressed, as node-runner caps it.
- `node-runner` checks the other side at start: a script's constants, as it runs them, must equal the wiring the backend read, and a plant's `outputs()` must return exactly `SENSORS` (see [node-runner](../../runners/node-runner.md)).

## Invariants and errors

- `Resolve` leaves a node whose code does not say with no field-bus signal, so the field-bus rules judge nothing nobody could read, and reports it. It changes no node of another runtime, and no openplc node with an authored `io` map whose program can run.
- The signal lists `Resolve` writes are in declaration order.
- A deployed scenario has at most one writer for each signal; one no node writes is read at 0.
- Problems name the node and the file, and a `ScriptError` the line; a host failure names the node.

## Tests

Tier 1, in `backend/domain/nodesignals/*_test.go`: the accepted forms and every refusal of the constant reader (comments, continuations, trailing commas, every quoting and prefix, reassignment, CRLF, escapes, valid Python elsewhere in the script), FMI 2.0 descriptions and every FMU refused (FMI 3.0, a String output, an external entity), each runtime's signals, whatever lists the scenario file holds, each fault of a node's code as its problem, a host failure as none, `Resolve` over a scenario with one node per problem, the signals on the field bus and the problems of each combination of plants, controllers and OpenPLC nodes (`TestFieldBus`), and `ReadCode` over a temporary directory (confinement, the size cap, nothing compiled). `orchestration/management`'s `TestShippedCatalogLoads` loads every shipped tutorial template.
