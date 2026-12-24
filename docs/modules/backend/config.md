# config

## Purpose

`backend/config` turns `config.toml`, the single source of every configurable value of the backend, into the typed `AppConfig`, and keeps that file in a state the backend can start from. It reads and validates the file, writes it back atomically, prepares the user data home on first run, gives a file's missing keys their defaults, and applies the dotted-path edits of the Settings page. It is a leaf of the backend: it imports only [`schema`](schema.md) (for the CAN bitrate bound), the Go standard library and a TOML library. The composition root (`cmd/heracles`) resolves and loads the file at startup and passes the values to every constructor. `orchestration` applies `PutConfig` edits through `SetPath`, `SetListPath`, `RemovePath`, `Validate` and `Save`. `api` and `orchestration/githubauth` read the API exposure helpers. No other layer imports the package: domain and adapters receive plain values.

Every key, its default and its bounds are listed in the [configuration reference](../../config-reference.md).

## Data model

```mermaid
classDiagram
    class AppConfig {
        +Paths Paths
        +API API
        +Deployment Deployment
        +Hardware Hardware
        +Logging Logging
        +Observer Observer
        +GitHub GitHub
        +Other 12 sections
    }
    class API {
        +Address string
        +CORSOrigin string
        +AllowedOrigins string[]
        +AllowedOriginSet() origins, hosts
    }
    class Observer {
        +ChunkBytes int64
        +MaxRunBytes int64
        +ModelProxy ModelProxy
    }
    class ModelProxy {
        +Enabled bool
        +Listen string
        +Port() int
    }
    class exactOrigin {
        +Scheme string
        +Host string
        +Port string
        +String() string
        +HostHeader() string
        +IsLoopback() bool
    }
    AppConfig *-- API
    AppConfig *-- Observer
    Observer *-- ModelProxy
    API ..> exactOrigin : parseOrigin
```

Every section is a plain struct whose fields carry the `toml` tag of their key, plus an unexported `validate` method. The diagram shows only the sections with behavior of their own.

| Type | Role |
| :--- | :--- |
| `AppConfig` | The whole file: one field per top-level table, 19 sections. |
| Section types (`Paths`, `Deployment`, ...) | One table each. Durations are `time.Duration`, addresses `netip.Addr`, inventories `map[string]string`, build arguments one such map per framework image (`BuildArgs`). |
| `exactOrigin` | One browser origin in the canonical form a browser sends in its `Origin` header; the unit of the API exposure checks. |
| `target` | Where a dotted path lands for `SetPath`: a settable field, or an entry of a map. |

## Data flows

### Loading and validating

```mermaid
flowchart LR
    A["LoadOver(path, defaults)"] --> B[read the file]
    B --> C[drop the default inventories]
    C --> D[TOML decode over the defaults]
    D --> E["Validate(cfg)"]
    E --> F{"each section's validate, in order"}
    F -- first error --> G["error naming table.key"]
    F -- none --> H[AppConfig]
```

`LoadOver` keeps the default of every key the file lacks, so a file written by an earlier version starts without being changed. The host's ports and devices and the build arguments are cleared from the defaults first: the decoder merges maps, and those belong to the user. `Load` and `Parse` read a complete configuration, with no defaults. Decoding ignores tables and keys the structs do not model, so a file written by an earlier version still loads when it holds tables this one dropped. `Validate` runs every section's rules and returns the first failure; each message starts with `config:` and names the key. Shared rules (`required`, `nonEmpty`, `positive`, `atLeastMillisecond`) keep the messages uniform. Sections with an `enabled` switch (`observer.model_proxy`, `github`) are checked only when enabled.

### Saving

```mermaid
sequenceDiagram
    participant C as caller
    participant S as Save
    participant FS as filesystem
    C->>S: Save(path, cfg)
    S->>S: Validate(cfg)
    S->>FS: encode header and cfg to a temp file in the same directory, sync
    S->>FS: rename over path, keeping its mode or 0600 for a new file
```

`Save` writes the whole document: hand-written comments and unmodelled sections in the file are lost, which is why every key is documented in the reference instead of in the file. A symlinked config keeps its link: the file it names is replaced.

### Bootstrapping the home

```mermaid
flowchart TD
    A["Bootstrap(frameworkRoot, home)"] --> B[create home]
    B --> C["homeConfig: canonical config.toml with the home layout"]
    C --> D{"home/config.toml exists?"}
    D -- yes --> I
    D -- no --> F["create scenarios, nodes/custom, vm, repository roots"]
    F --> G["copy custom-node-examples into nodes/custom"]
    G --> H[write config.toml]
    H --> I[return the path and the defaults]
```

`Home` picks the data root: `$HERACLES_HOME`, else `~/.heracles`. `homeConfig` is the single description of a home's layout: scenarios, custom node types, VM images and uploads move under the home, and a relative repository root or wireless work directory is resolved into it. Every other path, read-only framework content included, keeps the canonical value, relative to the working directory. A symlink among the examples fails the bootstrap, and an example never overwrites a file the home already has, so a home whose `config.toml` was deleted keeps its own node types.

### Editing by dotted path

`SetPath(cfg, "logging.level", "debug")` walks `cfg` by `toml` tag and parses the value to the leaf's type: string, bool, integer, duration or IP address. A map entry takes the rest of the path as its key (`hardware.ports.uplink-a`), added when missing. `SetListPath` sets a list; `RemovePath` deletes a map entry. Each edit replaces the touched map or slice with a fresh copy, so `PutConfig` can edit a shallow copy of the saved configuration without aliasing it. `Flatten` is the way back: every key of a configuration under its dotted path, which is what `GetConfig` sends.

## Boundaries

```mermaid
flowchart LR
    subgraph root["cmd/heracles"]
        ST[startup]
    end
    subgraph orch["orchestration"]
        PC[PutConfig]
        GA[githubauth]
    end
    subgraph api["api"]
        OP[origin policy, socket]
    end
    subgraph cfg["config"]
        LD["Home, Bootstrap, LoadOver"]
        ED["SetPath, SetListPath, RemovePath, Validate, Save"]
        EX["AllowedOriginSet, GitHubExposureProblems"]
    end
    ST --> LD
    PC --> ED
    GA --> EX
    OP --> EX
    ST -. "typed values" .-> orch
```

- **Configuration keys:** the package reads every table of `config.toml`; see the [configuration reference](../../config-reference.md).
- **Environment:** `HERACLES_HOME`, and `HOME` through `os.UserHomeDir` when it is unset.
- **Host resources:** the configuration file, temporary files next to it, and on first run the home's directories and the copied example node types.
- **Logging:** none. The package runs before the logger exists, since the logger is built from the loaded configuration. Callers report the outcome: the startup stages print the file loaded, and the `api` handler logs `PutConfig`.

## Invariants and errors

- A configuration `Parse`, `Load`, `LoadOver` or `Save` accepts has passed `Validate`; a file `Save` writes is replaced atomically, never left half written.
- Nothing but `Save` writes an existing file. `PutConfig` serializes the saves of one process; between processes the last one wins.
- An open editor reports itself every 15 seconds, a constant of the web client: `editing.unreachable_after` must be longer.
- A new file is created `0600`; an existing file keeps its mode.
- `SetPath` and its siblings change nothing on a malformed value; `PutConfig` discards its copy on any error.
- `GitHubExposureProblems` returns an empty list exactly when `api.address` binds a loopback IP literal, `api.allowed_origins` is a non-empty list of loopback origins, and `api.cors_origin` is empty or one of them.

## Tests

T1 tests sit next to the sources (`backend/config/*_test.go`): every validation rule with the key it must name, decoding of every value kind, a full save and load round trip of the repository `config.toml`, `SetPath` edits and aliasing, origin parsing. `required_test.go` removes each canonical key in turn and checks the refusal names it. T2 tests run the real filesystem in temporary directories: bootstrap, a file over its defaults, and saving through a symlink. There are no T3 or T4 tests of the package itself; `cmd/heracles` tests exercise it at startup.
