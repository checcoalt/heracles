# domain/nodesignals

## Purpose

`backend/domain/nodesignals` reads a node's signals from its code instead of the scenario file: a Python plant's `SENSORS` and `ACTUATORS` constants, a controller's `INPUTS` and `OUTPUTS`, an FMU plant's input and output variables, and an OpenPLC program's located variables. It never runs the code. It sits in the domain layer, beside [scenario](scenario.md), whose validated `schema.Scenario` it completes: `Resolve` writes the signals it reads into the nodes, so the deploy rules of `scenario.DeployProblems` and the runner spec of [deployment](deployment.md) see them as before. Three callers use it: `orchestration` resolves a scenario before `CheckScenario` and before a deploy, and `orchestration/management` lists one node's signals for the editor (`ListNodeSignals`), which `api` returns over the wire.

The package reads files only through the `Sources` interface; `DirSources` implements it over a scenario's `src/` directory (or a deploy snapshot's) and is the one place it touches the filesystem, logging each read at TRACE.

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
    class Sources {
        <<interface>>
        +ReadFile(ctx, rel) bytes
        +OpenPLCVariables(ctx, rel) Variable list
    }
    class DirSources {
        +string Dir
        +int64 MaxBytes
        +Compile(ctx, project) bytes
    }
    class ScriptError {
        +string File
        +int Line
        +string Reason
    }
    Signal --> Direction
    DirSources ..|> Sources
```

| Type | Role |
| :--- | :--- |
| `Signal` | One signal: its name, its direction seen from the node, an OpenPLC variable's address, its type when the code states one (IEC for OpenPLC, FMI for an FMU), and the `src/`-relative file it was read from (`LegacySource`, `scenario.yaml`, for a list still authored in the scenario file). |
| `Direction` | `Input` (read from the field bus: an actuator, a controller input, an OpenPLC `%I` variable), `Output` (published: a sensor, a controller output, a `%Q` variable) or `Memory` (an OpenPLC `%M` variable, reached by the protocol bindings only). |
| `Sources`, `DirSources` | Where the code is read: a file under `src/`, size-capped and confined by `os.Root`, and an OpenPLC program's variables, an Editor project compiled first by `Compile`. |
| `ScriptError` | A script whose constants cannot be read, with the file and the 1-based line. |
| `FMUVariable` | One input or output scalar variable of an FMI 2.0 or 3.0 model description. |
| `ErrConstantMissing`, `ErrLegacyConflict`, `ErrNotFMU` | A script that does not assign a constant, a legacy list that disagrees with the code, an FMU whose description cannot be read. |

## Data flows

### What each runtime's signals come from

| Node | Outputs | Inputs |
| :--- | :--- | :--- |
| plant, script | `SENSORS` | `ACTUATORS` |
| plant, FMU | variables with `causality="output"` | variables with `causality="input"` |
| plant, device | the authored `sensors` (the firmware holds them) | the authored `actuators` |
| controller | `OUTPUTS` | `INPUTS` |
| openplc | supported `%Q` variables | supported `%I` variables |

An OpenPLC variable's signal name is its name in lower case (`PLCSignalName`): IEC 61131-3 identifiers ignore case and the compiler records them in upper case, so `level AT %ID0 : REAL` in the program is signal `level`. `Of` returns only the variables the bridge can map; `Resolve` also reads the others, to report the ones something needs.

### Reading the constants

`ScriptConstants` tokenizes the script with a small lexer for the subset of Python it needs: names, numbers, operators, comments, explicit (`\`) and implicit (bracket) line continuations, every string quoting (single, double, triple) and prefix, and f-strings, whose replacement fields it skips with their nested strings. It then accepts exactly one form per constant:

```python
SENSORS = ("level", "flow")          # a parenthesized tuple, trailing comma allowed
ACTUATORS = ["inflow"]               # or a list
INPUTS: tuple[str, ...] = ("level",)  # an annotation is skipped
OUTPUTS = ()                         # empty is allowed
```

The elements are plain string literals (no prefix, `u` or `r`); adjacent literals concatenate as in Python, and escapes decode as Python decodes them except `\N{...}`, which is refused. Everything else is a `ScriptError` naming the file and the line: an f-string or bytes element, a name, number or call, a bare tuple (`"a", "b"`), a parenthesized string without its trailing comma (`("a")` is a string), a set, a comprehension, code after the literal on its line, an assignment in an indented block, an augmented, unpacked or mutating use of the name at the start of a line (`SENSORS += ...`, `SENSORS, X = ...`, `SENSORS.append(...)`), an annotation without a value, and a second assignment (reassignment is refused, not last-wins, naming the first line). A constant never assigned is `ErrConstantMissing`. Look-alikes inside strings, docstrings and comments are never read.

### Legacy lists

A scenario file written before this package may still carry the lists. A script plant's `sensors`/`actuators` and a controller's `inputs`/`outputs` are accepted on read: they stand in for a script that declares neither constant, they must equal the constants (as sets) when both exist (otherwise `ErrLegacyConflict`), and a save never writes them back. An FMU plant's legacy lists are only compared. An openplc node's legacy `io` map, with its `inputs` and `outputs`, keeps defining the node's signals exactly as before and is written back as it was read: it renames the program's variables to the scenario's signal names (often dotted, which a Structured Text identifier cannot hold), so dropping it would cut the wires that use those names.

### Resolve

```mermaid
flowchart TD
    A["Resolve(sc, sources)"] --> B{"node runtime"}
    B -->|"plant or controller"| C["Of: constants, FMU or legacy lists"]
    C -->|"code does not say"| P["problem on the node"]
    C --> D["write Sensors and Actuators, or Inputs and Outputs"]
    B -->|"openplc without a legacy io map"| E["program variables"]
    E --> F["io map: every supported variable, address:TYPE"]
    F --> G["field-bus inputs and outputs: supported %I and %Q whose name is a declared signal"]
    E -->|"unsupported or unknown, needed"| P
    B -->|"other"| H["unchanged"]
```

An OpenPLC variable joins the field bus only when the scenario declares its name as a signal, so a program's local points (a push button a protocol binding writes) are not forced onto the bus; every supported variable is in the `io` map, where the protocol bindings reach it. `%M` variables never join the field bus. Before this package an `%M` address could be listed as a field-bus input or output; it now serves the bindings only.

The problems, each on the node with an empty field:

| Code | Section | When |
| :--- | :--- | :--- |
| `script_signals_missing` | `plant` for a plant, `general` for a controller | The script or FMU does not exist, a constant is missing or malformed (the message names the file and line), or the FMU's description cannot be read. |
| `script_signals_conflict` | as above | A legacy list in the scenario file differs from the code. |
| `openplc_variable_unsupported` | `signals` | A variable the bridge cannot map whose name is a declared signal or bound by a protocol. |
| `openplc_variable_unsupported` | `protocols` | A binding names something that is not a located variable of the program. |

A failure of the host, not of the code (a file that cannot be read for another reason, a program that is not an archive or does not compile) is `Resolve`'s error.

## Boundaries

- Imports `schema`, `domain/scenario` (for `Problem` and its codes), `domain/openplc` and `logging`; it never imports orchestration or api.
- No code runs: a script is tokenized, an FMU's `modelDescription.xml` is read with `encoding/xml` in strict mode, which reads no DTD and expands no external entity, and an OpenPLC program's variables come from `openplc.ProgramVariables`. The model description is capped at 64 MiB decompressed, as node-runner caps it.
- `node-runner` checks the other side at start: a script's constants, as it runs them, must equal the wiring the backend read, and a plant's `outputs()` must return exactly `SENSORS` (see [node-runner](../../runners/node-runner.md)).

## Invariants and errors

- `Resolve` leaves a node whose code does not say as it was and reports it; it changes no node of another runtime, and no openplc node with a legacy `io` map.
- The signal lists `Resolve` writes are in declaration order; legacy lists are compared as sets.
- Errors name the node and the file; a `ScriptError` also the line.

## Tests

Tier 1, in `backend/domain/nodesignals/*_test.go`: the accepted forms and every refusal of the constant reader (comments, continuations, trailing commas, every quoting and prefix, f-strings with nested quotes, reassignment, indentation, CRLF, escapes), FMI 2.0 and 3.0 descriptions and every unreadable FMU (an external entity included), each runtime's signals and the legacy rules, `Resolve` over a scenario with one node per problem, and `DirSources` over a temporary directory (confinement, the size cap, a compiled program and a project). `orchestration/management`'s `TestShippedTemplatesLoad` resolves every shipped tutorial template from its own code.
