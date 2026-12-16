# config

## Purpose

`backend/config` turns `config.toml`, the single source of every configurable value of the backend, into the typed `AppConfig`, and keeps that file in a state the backend can start from. It reads and validates the file, writes it back atomically, prepares the user data home on first run, migrates an older file by adding the keys a newer version requires, and applies the dotted-path edits of the Settings page. It is a leaf of the backend: it imports only [`schema`](schema.md) (for the CAN bitrate bound), the Go standard library, a TOML library and `golang.org/x/sys/unix` for file locking. The composition root (`cmd/heracles`) resolves, migrates and loads the file at startup and passes the values to every constructor. `orchestration` applies `PutConfig` edits through `SetPath`, `SetListPath`, `RemovePath`, `Validate` and `Save`. `api` and `orchestration/githubauth` read the API exposure helpers. No other layer imports the package: domain and adapters receive plain values.

Every key, its default and its bounds are listed in the [configuration reference](../../config-reference.md). The API reference is generated from the package's doc comments.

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
        +Other 13 sections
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
    class Migration {
        +Path string
        +Added string[]
        +Replaced string[]
        +Backup string
        +Applied() bool
    }
    class canonicalKey {
        -table string
        -key string
    }
    class configLock {
        -path string
        -file File
    }
    AppConfig *-- API
    AppConfig *-- Observer
    Observer *-- ModelProxy
    API ..> exactOrigin : parseOrigin
    Migration ..> canonicalKey : lists added keys
```

Every section is a plain struct whose fields carry the `toml` tag of their key, plus an unexported `validate` method. The diagram shows only the sections with behavior of their own.

| Type | Role |
| :--- | :--- |
| `AppConfig` | The whole file: one field per top-level table, 20 sections. |
| Section types (`Paths`, `Deployment`, `UI`, ...) | One table each. Durations are `time.Duration`, addresses `netip.Addr`, inventories `map[string]string`, build arguments one such map per framework image (`BuildArgs`). |
| `exactOrigin` | One browser origin in the canonical form a browser sends in its `Origin` header; the unit of the API exposure checks. |
| `Migration` | What a migration did: the keys added, the lines rewritten and the backup kept. |
| `canonicalKey` | A key of the canonical `config.toml` (a value in a plain table), the unit a migration adds. |
| `configLock` | The exclusive advisory lock on `<config.toml>.lock`, held by every writer. |
| `target` | Where a dotted path lands for `SetPath`: a settable field, or an entry of a map. |

## Data flows

### Loading and validating

```mermaid
flowchart LR
    A["Load(path)"] --> B[read the file]
    B --> C["Parse(data)"]
    C --> D[TOML decode into AppConfig]
    D --> E["Validate(cfg)"]
    E --> F{"each section's validate, in order"}
    F -- first error --> G["error naming table.key"]
    F -- none --> H[AppConfig]
```

Decoding ignores tables and keys the structs do not model, so a file written by an earlier version still loads when it holds tables this one dropped. `Validate` runs every section's rules and returns the first failure; each message starts with `config:` and names the key. Shared rules (`required`, `nonEmpty`, `positive`, `atLeastMillisecond`) keep the messages uniform. Sections with an `enabled` switch (`observer.model_proxy`, `github`) are checked only when enabled.

### Saving

```mermaid
sequenceDiagram
    participant C as caller
    participant S as Save
    participant L as lockConfig
    participant FS as filesystem
    C->>S: Save(path, cfg)
    S->>S: Validate(cfg)
    S->>L: lock path.lock, without waiting
    alt another writer holds it
        L-->>C: errConfigBusy
    end
    S->>FS: encode header and cfg to a temp file in the same directory, sync
    S->>FS: rename over path, keeping its mode or 0600 for a new file
    S->>L: close the sidecar, releasing the lock
```

`Save` writes the whole document: hand-written comments and unmodelled sections in the file are lost, which is why every key is documented in the reference instead of in the file. The lock resolves symlinks first, so aliases of one file share one lock and a symlinked config keeps its link.

### Bootstrapping the home

```mermaid
flowchart TD
    A["Bootstrap(frameworkRoot, home)"] --> B[create home, take the lock]
    B --> C["homeConfig: canonical config.toml with the home layout"]
    C --> D{"home/config.toml exists?"}
    D -- yes --> E["migrate it, missing keys taking the home values"]
    D -- no --> F["create scenarios, nodes/custom, vm, repository roots, recovery dir"]
    F --> G["copy custom-node-examples into nodes/custom"]
    G --> H[write config.toml]
    E --> I[return path and Migration]
    H --> I
```

`Home` picks the data root: `$HERACLES_HOME`, else `~/.heracles`. `homeConfig` is the single description of a home's layout: scenarios, custom node types, VM images and uploads move under the home, and a relative repository root, recovery directory or wireless work directory is resolved into it. Every other path, read-only framework content included, keeps the canonical value, relative to the working directory. A symlink among the examples fails the bootstrap, and an example never overwrites a file the home already has, so a home whose `config.toml` was deleted keeps its own node types.

### Migrating an older file

```mermaid
flowchart TD
    A["Migrate(path, canonical)"] --> B[take the lock, read the file]
    B --> C[read the canonical keys and their lines]
    C --> D["rename retired _ms keys to durations"]
    D --> E["replace old defaults: empty GitHub client ID, upstream OpenPLC image, unresolved home directories"]
    E --> F[insert each missing key at the end of its table]
    F --> G{anything changed?}
    G -- no --> H[return, nothing written]
    G -- yes --> I{"candidate parses, validates and lacks nothing?"}
    I -- no --> J[error, nothing written]
    I -- yes --> K[write and verify a backup]
    K --> L{file unchanged since read?}
    L -- no --> M[remove backup, error]
    L -- yes --> N[rename the candidate into place]
```

The migration edits the document as text, so the user's values, comments, foreign tables (a table this version no longer models included) and line endings survive. Which keys exist is read from the canonical file, never listed in code. A key already present is never replaced, even when its value is invalid; that stays a validation error naming the key. The only rewrites are the retired keys and the three old defaults above. `MissingKeys` exposes the same comparison without writing, for the startup message that suggests `-migrate-config`.

### Editing by dotted path

`SetPath(cfg, "logging.level", "debug")` walks `cfg` by `toml` tag and parses the value to the leaf's type: string, bool, integer, duration or IP address. A map entry takes the rest of the path as its key (`hardware.ports.uplink-a`), added when missing. `SetListPath` sets a list of strings or durations; `RemovePath` deletes a map entry. Each edit replaces the touched map or slice with a fresh copy, so `PutConfig` can edit a shallow copy of the saved configuration without aliasing it.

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
        LD["Home, Bootstrap, Migrate, MissingKeys, Load"]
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
- **Host resources:** the configuration file and its sidecar `<config.toml>.lock` (created `0600`, never removed), temporary files next to it, `<config.toml>.bak-<UTC time>` backups, and on first run the home's directories and the copied example node types.
- **Logging:** none. The package runs before the logger exists, since the logger is built from the loaded configuration. Callers report the outcome: the startup stages print the migration, and the `api` handler logs `PutConfig`.

## Invariants and errors

- A configuration `Parse`, `Load` or `Save` accepts has passed `Validate`; a file `Save` or `Migrate` writes is replaced atomically, never left half written.
- One Heracles writer at a time: `Save`, `Migrate` and `Bootstrap` hold the sidecar lock for the whole read, modify and write. A second writer fails at once with an error wrapping `errConfigBusy`. The lock is advisory; editors that ignore it are detected by the final comparison of `Migrate` only.
- A migration writes nothing unless its result validates and lacks no canonical key, keeps a verified backup before replacing the file, and refuses (`errConfigChanged`) when the file changed since it was read. A table defined only by its nested tables' headers gets a header of its own; one defined inline or by dotted keys is refused rather than guessed at.
- A new file is created `0600`; an existing file keeps its mode, and so does its backup.
- `SetPath` and its siblings change nothing on a malformed value; `PutConfig` discards its copy on any error.
- `GitHubExposureProblems` returns an empty list exactly when `api.address` binds a loopback IP literal, `api.allowed_origins` is a non-empty list of loopback origins, and `api.cors_origin` is empty or one of them.

## Tests

T1 tests sit next to the sources (`backend/config/*_test.go`): every validation rule with the key it must name, every UI timing, decoding of every value kind, a full save and load round trip of the repository `config.toml`, `SetPath` edits and aliasing, origin parsing. `required_test.go` removes each canonical key in turn and checks the refusal names it. T2 tests run the real filesystem in temporary directories: bootstrap, migration (every canonical key on its own, backups, concurrent change), and the lock across goroutines, symlinked aliases and a second process. There are no T3 or T4 tests of the package itself; `cmd/heracles` tests exercise it at startup.
