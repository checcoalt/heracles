# domain/openplc

## Purpose

`backend/domain/openplc` knows two things about OpenPLC Runtime v4: what a program archive holds, and which IEC 61131-3 located-variable addresses an `openplc` node's `io` map may use. It sits in the domain layer and is pure: it reads archives handed in as bytes, touches no filesystem, imports only the Go standard library, and does not log (its callers log, see [logging](../logging.md)). Four callers use it: `domain/scenario` validates a legacy `io` map of an openplc node whenever it validates a scenario, [nodesignals](nodesignals.md) derives the node's signals and `io` map from the program's variables (`ProgramVariables`), `domain/deployment` decides whether a node's archive must be compiled before provisioning, and `orchestration/management` lists a program's variables for the editor, which `api` returns over the wire.

The API reference is generated from the package's doc comments.

## Data model

```mermaid
classDiagram
    class ArchiveKind {
        <<enumeration>>
        Compiled
        Project
    }
    class Variable {
        +string Name
        +string Address
        +string Type
        +string Reason
        +Supported() bool
    }
    class Area {
        <<byte>>
        I input
        Q output
        M memory
    }
    class ErrNotProgram {
        <<error>>
    }
    Variable ..> Area : address checked by ValidateAddress
```

| Type | Role |
| :--- | :--- |
| `ArchiveKind` | What an archive holds: `Compiled`, a program the OpenPLC Editor v4.3 compiled (it carries `configuration.cpp`), or `Project`, an Editor project the framework compiles first (it carries `project.json`). |
| `Variable` | One located variable of a compiled program: its name, its address, its IEC type in upper case (empty when the program does not state it) and `Reason`, why the Heracles bridge cannot map it; `Supported()` is true when `Reason` is empty. |
| `Area` | The area of a located variable: `I`, `Q` or `M`. Only `AreaOutput` is exported, because callers only need to tell outputs apart. |
| `ErrNotProgram` | The sentinel every archive failure wraps: not a zip, neither marker file, a file that cannot be read, is too large or is malformed. |

## Data flows

### Classifying an archive

```mermaid
sequenceDiagram
    participant C as deployment or management
    participant O as openplc
    participant X as Editor compiler
    C->>O: ClassifyArchive(data)
    O-->>C: Compiled, Project or ErrNotProgram
    alt Project
        C->>X: compile the project
        X-->>C: compiled program archive
    end
```

`ClassifyArchive` opens the archive and looks for a regular file named `configuration.cpp` or `project.json`, at the root or under one top folder; folder entries and deeper files do not count. A compiled program wins when both are present. It decompresses nothing, so its cost is bounded by the archive's central directory. The compiler is the caller's: `domain/deployment` runs it in a throwaway container, and `orchestration/management` calls the compiler it is given.

### Listing a program's variables

```mermaid
flowchart TD
    A["open the zip"] --> B["read configuration.cpp, capped"]
    B -->|missing| E["ErrNotProgram"]
    B --> C["read debug-map.json, capped, if present"]
    C --> D["map each leaf's last path segment to its type"]
    D --> F["scan configuration.cpp for comments of the form NAME AT address"]
    F --> G["type each variable, then ask ValidateAddress about address:type"]
    G --> H["list in declaration order"]
```

`ProgramVariables` takes the located variables from the comments the compiler writes beside the `locatedVars` table of `configuration.cpp`, and their types from the leaves of `debug-map.json`, keyed by the last segment of each leaf path, in upper case, the first leaf winning. Each file is read up to `maxFileBytes` once decompressed, so a zip bomb cannot exhaust memory; `orchestration/management` passes `management.max_file_bytes`. A variable is supported when its address, typed with its own type, passes `ValidateAddress`; otherwise `Reason` carries the validation error, or says the program does not state the type.

### Validating an address

`ValidateAddress` accepts `%<I|Q|M><X|B|W|D|L><n>[.<bit>][:<type>]` and returns the area. On top of the grammar it requires:

| Rule | Example refused |
| :--- | :--- |
| The index fits an `int`. | `%ID99999999999999999999` |
| A type suffix is one the size holds: `X` BOOL; `B` BYTE, SINT, USINT; `W` INT, UINT, WORD; `D` REAL, DINT, UDINT, DWORD; `L` LREAL, LINT, ULINT, LWORD. | `%MD1:BOOL` |
| The memory area has no bytes. | `%MB0` |
| A bit address carries a bit from 0 to 7, and no other size carries one. | `%IX0`, `%IX0.8`, `%IW0.1` |

The guest side applies the same grammar and the same rules on types, memory bytes and bits in `runners/node-runner/src/runner/openplc.py` (`parse_address`), and the frontend in `frontend/src/domain/openplc.ts`. `domain/scenario` also uses the returned area to refuse a field-bus input mapped to an output, which the program overwrites every scan.

## Boundaries

```mermaid
flowchart LR
    subgraph api
        H["management handler"]
    end
    subgraph orchestration
        M["management library"]
    end
    subgraph domain
        S["scenario validation"]
        D["deployment provisioning"]
        O["openplc"]
    end
    H --> M
    M -->|"ClassifyArchive, ProgramVariables"| O
    D -->|ClassifyArchive| O
    S -->|ValidateAddress| O
```

- **Configuration:** the package reads no `config.toml` key. Its only limit, `maxFileBytes`, is a parameter; the management library fills it from [`[management] max_file_bytes`](../../../config-reference.md#management).
- **Host resources:** none. The archive's bytes are read by the caller, the node's `OpenPLCSource` comes from [`schema`](../schema.md).

## Invariants and errors

- Every archive failure wraps `ErrNotProgram`, so callers map it with `errors.Is` (the API turns it into `InvalidArgument`).
- No file is decompressed past `maxFileBytes`; an oversized file is an error, never a truncated read.
- `ClassifyArchive` and `ProgramVariables` look at the root and one folder down only, and only at regular files.
- A variable without a type, or whose typed address the bridge cannot hold, is still listed, with `Reason` set: the list never hides a declared variable.
- `ValidateAddress` returns an error naming the address and the rule it breaks; the area it returns is meaningful only when the error is nil.

## Tests

Tier 1 only, next to the sources: `address_test.go` covers every size, area and refusal of the grammar; `program_test.go` builds archives in memory and covers classification, variable listing with and without a debug map, and every refusal (not a zip, missing or misplaced files, folder entries, oversized, malformed, unsupported compression, corrupt checksum). The package has no I/O, so tiers 2 to 4 belong to its callers.
