# config

## Purpose

`backend/config` turns `config.toml`, the single source of every configurable value of the backend, into the typed `AppConfig`, and keeps that file in a state the backend can start from. It holds the user data home for one process, prepares it on first run, reads the home's file over the shipped defaults, validates the result, writes back only what differs from the defaults, and applies the dotted-path edits of the Settings page. It is a leaf of the backend: it imports only [`schema`](schema.md) (for the CAN bitrate bound), the Go standard library and a TOML library. The composition root (`cmd/heracles`) locks the home and opens the file at startup, and passes the values to every constructor. `orchestration` applies `PutConfig` edits through `SetPath`, `SetListPath`, `RemovePath`, `Validate`, `Paths.CheckDirectories` and `File.Save`. `api` and `orchestration/githubauth` read the API exposure helpers. No other layer imports the package: domain and adapters receive plain values.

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
        +Other sections
    }
    class API {
        +Address string
        +AllowedOrigins string[]
        +AllowedOriginSet() origins, hosts
    }
    class Deployment {
        +Images Images
        +Other 20 keys
    }
    class Images {
        +Runner Image
        +QEMU Image
        +FRR Image
        +OpenPLC Image
        +All() map
    }
    class Image {
        +Image string
        +Context string
        +Dockerfile string
        +BuildArgs map
    }
    class File {
        +Path string
        +Defaults AppConfig
        +Save(cfg)
    }
    class Lock {
        +Announce(url)
        +Close()
    }
    class Observer {
        +ChunkBytes int64
        +MinFreeBytes int64
        +SpaceCheckInterval Duration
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
    AppConfig *-- Deployment
    Deployment *-- Images
    Images *-- Image
    File o-- AppConfig : defaults
    AppConfig *-- Observer
    Observer *-- ModelProxy
    API ..> exactOrigin : parseOrigin
```

Every section is a plain struct whose fields carry the `toml` tag of their key, plus an unexported `validate` method. The diagram shows only the sections with behavior of their own.

| Type | Role |
| :--- | :--- |
| `AppConfig` | The whole configuration: one field per top-level table. |
| `File` | The `config.toml` of a home, which holds only what the user changed, with the defaults of the keys it lacks. |
| `Lock` | The hold of one process on a home: `heracles.lock`, locked with `flock`. |
| Section types (`Paths`, `Deployment`, ...) | One table each. Durations are `time.Duration`, addresses `netip.Addr`, inventories `map[string]string`. `Images` has one `Image` per framework image, build arguments included. |
| `exactOrigin` | One browser origin in the canonical form a browser sends in its `Origin` header; the unit of the API exposure checks. |
| `target` | Where a dotted path lands for `SetPath`: a settable field, or an entry of a map. |

## Data flows

### Opening a home

```mermaid
flowchart TD
    A["LockHome(home)"] -- held by another process --> X[ErrHomeInUse, naming the home]
    A --> B["Open(frameworkRoot, home)"]
    B --> C["homeDefaults: shipped config.toml with the home layout"]
    C --> D{"home/config.toml exists?"}
    D -- yes --> H
    D -- no --> F["create scenarios, nodes/custom, vm, repository roots"]
    F --> G["copy custom-node-examples, write a config.toml without keys"]
    G --> H["decode the file over the defaults"]
    H --> U{"keys AppConfig does not model?"}
    U -- yes --> E1["error naming them all"]
    U -- no --> V["Validate: each section's validate, in order"]
    V -- first error --> E2["error naming table.key"]
    V -- none --> Z["File and AppConfig"]
```

`Home` picks the data root: `$HERACLES_HOME`, else `~/.heracles`. `LockHome` comes before anything else touches it; a lock file another user owns is an error with the `chown` that fixes it. The lock is the kernel's, on an open file, so it works across containers that mount the same home and leaves with the process; `Announce` writes in that file the URL the process answers at, for the image's health check and `scripts/docker-run.sh`.

`homeDefaults` is the single description of a home's layout: scenarios, custom node types, VM images and uploads are under the home, and a relative repository root or wireless work directory is resolved into it. Every other path, read-only framework content included, keeps the shipped value, relative to the working directory. The host's ports and devices and the build arguments are cleared: only the home's file declares them. A symlink among the examples fails the first run, and an example never overwrites a file the home already has, so a home whose `config.toml` was deleted keeps its own node types.

A key the structs do not model is refused, by name and all at once, so a key misspelled or of another version never leaves its default in silence. When one of them is about an image, the error also names the `[deployment.images.<image>]` table. `Validate` runs every section's rules and returns the first failure; each message starts with `config:` and names the key. Shared rules (`required`, `positive`, `atLeastMillisecond`) keep the messages uniform. A section with an `enabled` switch is held to the same rules when it is off, but for `github.client_id`.

### Saving

```mermaid
sequenceDiagram
    participant C as caller
    participant F as File
    participant FS as filesystem
    C->>F: Save(cfg), already validated
    F->>F: keep the keys that differ from Defaults
    F->>FS: encode header and keys to a temp file in the same directory, sync
    F->>FS: rename over path, keeping its mode or 0600 for a new file
```

`Save` writes the file anew: comments in it are lost, and a value put back to its default leaves it. An emptied list is a value of its own and is written. A symlinked config keeps its link: the file it names is replaced.

`Paths.CheckDirectories` refuses the directories that would stop the next start: a catalog that is not there, or a storage directory that is not writable, or cannot be created in its parent. `PutConfig` calls it when an edit changes a path.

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
        OP[origin policy]
    end
    subgraph cfg["config"]
        LD["Home, LockHome, Open"]
        ED["SetPath, SetListPath, RemovePath, Validate, CheckDirectories, File.Save"]
        EX["AllowedOriginSet, GitHubExposureProblems"]
    end
    ST --> LD
    PC --> ED
    GA --> EX
    OP -. "allowed origins, from cmd" .- EX
    ST -. "typed values" .-> orch
```

- **Configuration keys:** the package reads every table of `config.toml`; see the [configuration reference](../../config-reference.md).
- **Environment:** `HERACLES_HOME`, and `HOME` through `os.UserHomeDir` when it is unset.
- **Host resources:** the configuration file, temporary files next to it, `heracles.lock`, and on first run the home's directories and the copied example node types.
- **Logging:** none. The package runs before the logger exists, since the logger is built from the loaded configuration. Callers report the outcome: the startup stage prints the file loaded, and the `api` handler logs `PutConfig`.

## Invariants and errors

- A configuration `Open` returns has passed `Validate`; a file `Save` writes is replaced atomically, never left half written.
- Nothing but `Save` writes an existing file, and one process at a time holds a home. `PutConfig` serializes its saves.
- `File.Defaults` never changes: `Open` decodes the file over a copy of its own.
- A new file is created `0600`; an existing file keeps its mode.
- `SetPath` and its siblings change nothing on a malformed value; `PutConfig` discards its copy on any error.
- `GitHubExposureProblems` returns an empty list exactly when `api.address` binds a loopback IP literal and every entry of `api.allowed_origins` is a loopback origin.

## Tests

T1 tests sit next to the sources (`backend/config/*_test.go`): every validation rule with the key it must name, the unknown keys, decoding of every value kind, `SetPath` edits and aliasing, origin parsing. `required_test.go` removes each key of the shipped file in turn and checks the refusal names it. T2 tests run the real filesystem in temporary directories: opening a new and an existing home, a file over its defaults, a save and load round trip of every key, saving only the changes and through a symlink, and the lock between two processes, one of them killed. There are no T3 or T4 tests of the package itself; `cmd/heracles` tests exercise it at startup.
