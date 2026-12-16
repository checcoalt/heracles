# domain/scenario/storage

## Purpose

`backend/domain/scenario/storage` keeps scenarios on disk. It owns the scenario directory layout (`src/`, the exportable source, and `.heracles/`, the local metadata area that is never exported, versioned or deployed) and the node-type library directories. It sits in the domain layer. Its callers are the orchestration services: `orchestration/sources`, which holds the per-scenario lock and computes source revisions, `orchestration/management` (authoring, files, node types, import and export), `orchestration/vcs` (version control) and the orchestrator (deploys from a snapshot). It calls [`domain/scenario`](../scenario.md) for the descriptor grammar and validation, and [`domain/vcs`](../vcs.md) for blob ids, tree entries and journaled branch moves. It takes no locks: every caller serializes access through `orchestration/sources`.

The API reference is generated from the package's doc comments.

## Data model

```mermaid
classDiagram
    class Repository {
        -root
        -nodeTypesDir
        -customNodeTypesDir
        +Load(ctx, id) Scenario
        +SaveTopology(ctx, id, topology)
        +Create(ctx, id, name, description, icon, template)
        +Import(ctx, id, archive, maxBytes, maxEntries)
        +Duplicate(ctx, snapshot, id, name)
        +RenderType(ctx, id, body) bytes
        +ScanSource(ctx, id) SourceEntry list
        +CreateSnapshot(ctx, id, state) Snapshot
        +MaterializeTypes(ctx, id) ids
        +BeginSourceReplacement(ctx, id, binding, refs, stores)
        +WriteRecovery(ctx, id, dir, info, now) path
        +RecoverLocal(ctx, id, stores)
    }
    class SourceState {
        +Instance
        +Entries
        +Dependencies
        +Revision(epoch) string
        +Changes(next) paths
        +ModTime() time
    }
    class SourceEntry {
        +Path
        +Kind
        +Stamp
        +Target
    }
    class Snapshot {
        +SrcDir() string
        +WorkingFiles(ctx) WorkingFile list
        +Changed(ctx) paths
        +Export(ctx) ReadCloser
        +Remove(ctx)
    }
    class Binding {
        +Path
        +BaseBranch
        +WorkBranch
        +State
        +Remote
        +SelectedBranch() string
    }
    class SourceReplacement {
        +SrcDir() string
        +Commit(ctx)
        +Abort()
    }
    class ImportStaging {
        +SrcDir() string
        +RepositoryDir() string
        +Publish(ctx, repo, id, binding, remote)
        +ExtractRecovery(ctx, path)
    }
    class TypeWatcher {
        +Events() TypeChangedEvent channel
        +Close()
    }
    Repository ..> SourceState : scans
    SourceState *-- SourceEntry
    SourceState *-- TypeDependency
    Repository ..> Snapshot : creates
    Repository ..> SourceReplacement : begins
    Repository ..> ImportStaging : creates
    SourceReplacement ..> Binding : installs
    ImportStaging ..> Binding : writes
    Binding *-- Remote
```

| Type | Role |
| :--- | :--- |
| `Repository` | The scenarios root and the node-type library: ids, descriptors, files, types, snapshots, archives, the Git area. |
| `Stamp`, `SourceEntry`, `TypeDependency` | Metadata fingerprints (inode, size, modification time, mode) of each `src/` entry and of each shared type the descriptor references. |
| `SourceState` | Everything a source revision depends on; `Revision` digests it without reading any file, and `ModTime` dates it by the newest regular file of `src/` (the zero time for a tree with no file). |
| `Snapshot` | A hard-link copy of `src/` with the shared types inlined into `src/nodes/`, read by a deploy or an export. |
| `Binding`, `Remote`, `RemoteState` | A linked scenario's `.heracles/git/binding.json` and `remote.json`: path in the repository, branches, GitHub identity, pending push or pull request. |
| `LinkStaging`, `ImportStaging`, `Incoming` | Marked directories assembled outside the lock and published in one rename or exchange. |
| `SourceReplacement` | A journaled swap of `src/` with a committed tree, together with the binding and branch moves. |
| `RecoveryManifest` | The first entry of a recovery archive: every other entry with its type, mode, size and SHA-256. |
| `EditingSession` | One browser tab's recorded editing session, in `.heracles/editing.json`. |
| `TypeWatcher` | An fsnotify watcher that reports node-type files written in the library or in a scenario's `src/nodes/`. |

A scenario directory holds:

```text
<id>/
  src/                 scenario.yaml, nodes/, files/
  .heracles/
    instance.json      the instance identity
    secrets.json       secrets kept out of src/, by file and path, mode 0600
    editing.json       editing sessions
    tmp/               staged atomic writes
    snapshots/         snapshots for deploys and exports
    git/               repository.git/, binding.json, remote.json,
                       transactions/, preparations/, incoming/
```

## Data flows

### Loading and saving a scenario

```mermaid
sequenceDiagram
    participant C as Caller
    participant R as Repository
    participant D as scenario.Descriptor
    C->>R: SaveTopology(ctx, id, topology)
    R->>D: read descriptor, SetTopology(real values)
    R->>D: Resolve(type loader, stored type secrets filled)
    D-->>R: validated or error
    R->>R: ExtractSecrets, keep what the node inherits from its type
    R->>R: write secrets.json (0600)
    R->>R: stage in .heracles/tmp, rename onto src/scenario.yaml
    C->>R: Load(ctx, id)
    R->>D: Resolve(type loader, stored type secrets filled)
    R->>R: schema.FillSecrets from secrets.json
    R->>D: Resolve again when a value was filled
    R-->>C: schema.Scenario
```

The type loader resolves a `type:` reference local-first: the scenario's `src/nodes/<id>.yaml`, then the built-in catalog (one level of category folders), then the custom directory. A save is validated exactly as a load will read it back, then written by staging and rename. A node with no type, or whose type no longer loads, fails both: the save is refused and the file on disk is left as it was, so a deleted library type is reported, never silently copied into the scenario.

### Secrets out of the source

No write leaves an authored secret in `src/`: the file carries `schema.RedactedSecret` in its place and `.heracles/secrets.json` the value, keyed by the `src/`-relative file (`scenario.yaml`, `nodes/<id>.yaml`) and then by the secret's path in that file's model. Sealing is done by:

- `SaveTopology` and `SaveMetadata`, for the descriptor;
- `Create`, `Import` and `Duplicate`, for the descriptor and every type in `src/nodes/`;
- `MaterializeTypes`, for each type it copies in.

A provider key marked `export_key: true` is the one secret kept in `src/`. A secret that a node takes unchanged from its type is not written over the type: the type file, or the shared library, keeps providing it. Which protocol binding config keys are secrets comes from `WithSecretKeys`, set by the composition root, since `storage` does not read the protocol library; when that reader fails, the write fails.

`Load` and `LoadSnapshot` put the stored values back, the scenario's own types first, and validate the result again, so a hand-edited store cannot inject what a save refuses. A secret this host does not hold, as in an imported or cloned scenario, stays the placeholder, and `scenario.ValidateDeployReady` refuses the deploy until it is entered again.

What leaves the host is sealed on the fly, whatever `src/` holds. `ExportSnapshot` and `PublishedFiles`, which a commit preparation records, seal a copy of the descriptor and the scenario's types, so a source still holding clear secrets (written before the store, or checked out from a repository that held them) never leaves in clear. When the caller asks for the secrets, they put every stored value back in that copy instead. A type file in `src/nodes/` that is a symbolic link and holds a secret cannot be rewritten, and fails the seal.

A scenario from before the store keeps working: its clear values load as they are, and the legacy `.heracles/model-keys.json` is still read. The first save moves the descriptor's secrets to the store and removes the legacy file. Earlier commits keep what they held.

### Revisions and snapshots

`ScanSource`, `DescriptorTypes` and `TypeDependencies` give `orchestration/sources` the `SourceState` it digests into a revision; no authored file is opened. A type id that fails `scenario.ValidID`, or a `src/nodes` that is not a directory, resolves to no local file instead of failing, so a broken scenario keeps a revision and can still be fixed or removed. `SourceState.Changes` names a changed `src/` entry by its path and a changed dependency by `DependencyChangePrefix` (`/type:`) plus its id; no `src/`-relative path starts with `/`, so the two never collide. `CreateSnapshot` reproduces that state under `.heracles/snapshots/`, hard-linking each file (copying where linking fails) and checking every entry still matches its stamp, so a change between the scan and the snapshot fails with `ErrSourceUnstable`. Heracles writes by rename, so later edits do not reach the snapshot; an outside in-place edit does, and `Snapshot.Changed` reports it from metadata. `LoadSnapshot` loads the snapshot as `Load` loads the live tree, and `ExportSnapshot` streams it as a gzip'd tar, sealed as above, failing the stream if a file changes while it is read.

`Duplicate` copies a snapshot of another scenario under a new id and name with the bytes an export without secrets publishes (`publishedFiles`, the sealing path of `ExportSnapshot`), so the copy holds the placeholders and no stored value. It copies files instead of linking them, verifies each one against the fingerprint the snapshot recorded (`ErrSourceUnstable`), keeps only symlinks that resolve inside `src/`, and leaves out the shared node types the snapshot inlined, which the copy goes on referencing. Nothing of the source's `.heracles/` is copied: the copy has a fresh `instance.json`, no secrets, no repository link and no history. It is staged and published like `Create` (below).

`RenderType` returns the bytes `CreateType` or `UpdateType` would write for a body, validated as they validate it and, when the id names a custom type, carrying that type's package catalog as `UpdateType` keeps it; it writes nothing.

### Create and import

```mermaid
flowchart TD
    A["CheckImportTarget: id valid and free"] --> B["newStaging: marked .create- or .import- directory"]
    B --> C{"source"}
    C -->|empty| D["empty src/ and a fresh descriptor"]
    C -->|template| E["copySource through an os.Root, files and directories only"]
    C -->|archive| F["extractArchive through an os.Root at src/, bounded in bytes and entries"]
    F --> G["refuse symlinks that do not resolve inside src/"]
    D --> H["validate as Load would"]
    E --> H
    G --> H
    H --> I["write a fresh instance.json"]
    I --> S["seal the descriptor and src/nodes/ into secrets.json"]
    S --> J["re-check the id, rename into place"]
    H -->|invalid| K["discard the staging"]
```

A staging directory carries a marker naming itself, so `RecoverStaging` removes only directories Heracles created. An imported archive may hold only `src/` entries: files, directories and symlinks whose target resolves inside `src/`.

### Journaled transactions and recovery

`MaterializeTypes` copies the shared types a scenario references into its `src/nodes/`, and `SourceReplacement` swaps `src/` with a tree staged from a commit. Both write a journal under `.heracles/git/transactions/<op>-<random>/`, in state `prepared` and then `publishing`. On a process's first access to a scenario, `RecoverLocal` empties `tmp/` and `snapshots/`, removes link stagings, stale preparations and incoming downloads, then replays each journal: a `prepared` one is dropped, a `publishing` one is rolled forward. A journal it cannot resolve is `ErrRecoveryNeeded` and stays in place. `RecoverTransactions` replays only the journals, so snapshots in use are left alone.

### Recovery archives

Before a linked scenario is deleted, unlinked or replaced, `WriteRecovery` writes a gzip'd tar to a directory outside the scenarios root: a manifest first, then `src/`, the bare repository, `binding.json` and `remote.json`. The archive is written to a temporary file, synced, renamed and read back in full against its manifest before the caller removes anything. `ImportStaging.ExtractRecovery` verifies the archive entry by entry while it restores it into a new staging, and refuses a symlink whose target resolves outside the restored `src/`. Any damage that changes what the archive decodes to, an entry whose compressed bytes do not decode included, is `ErrRecoveryCorrupt`; a flipped bit inside a redundant part of the deflate encoding decodes to the same bytes under a valid checksum, and the archive still extracts.

## Boundaries

- **Configuration**: the package reads no configuration itself. Its callers pass the [`[paths]`](../../../../config-reference.md#paths) directories (`scenarios_dir`, `node_types_dir`, `custom_node_types_dir`), the [`[management]`](../../../../config-reference.md#management) limits (`import_max_bytes`, `max_file_bytes`), the [`[vcs]`](../../../../config-reference.md#vcs) limits (`subtree_max_files`) and `recovery_dir`, and the watcher's buffer size (`orchestration.event_buffer_size`, at least one).
- **Host resources**: the scenarios root, the two node-type directories and the recovery directory. Sources are written world-readable (`0644`, directories `0750`); `secrets.json` is `0600`. A replacing import exchanges two directories with `renameat2(RENAME_EXCHANGE)`. The type watcher holds inotify watches.
- **Logging**: every `Repository` method that does I/O takes a `ctx` first, and so do the I/O methods of `Snapshot`, `SourceReplacement.Commit`, `ImportStaging.ExtractRecovery` and the free functions `ListRecoveries`, `RecoveryPath` and `UnchangedFile`. Each traces at TRACE through the logger that `ctx` carries (`logging.Trace`), with the scenario id and the principal values; the package has no logger of its own. The type watcher, which outlives any request, logs through the logger it is given: a watcher error at WARN, a dropped event at DEBUG.

## Invariants and errors

- Every single-file write is atomic: staged in `.heracles/tmp/` (or beside the target) and renamed. Multi-file changes go through a journal.
- `src/` is the only exported part; `.heracles/` never reaches an export, a commit or a deploy.
- An export or a commit carries no clear secret unless its caller asks for the stored values. The custom types in `custom_node_types_dir` stay as they are, secrets included: they are local, an export does not carry them, and a commit carries a referenced one only as the sealed copy `MaterializeTypes` writes into `src/nodes/`.
- A scenario id must pass `scenario.ValidID`. The file API accepts only paths under `src/files/`, and resolves each one through an `os.Root` on `src/`, so no symlink leads it outside `src/`. Both refusals, a path that leaves `src/files/` lexically and one that `os.Root` finds escaping through a symlink, fail with `ErrUnsafePath`.
- Import, templates, duplicates, checkouts and recovery restores never place a symlink whose target resolves outside `src/`.
- `EnsureInstance` creates a missing or malformed `instance.json`; `Instance` only reads it, and reports a missing or malformed identity as none, so a caller that must not write (the editing heartbeat) can use it without the scenario lock.
- Typed errors: `ErrExists`, `ErrSourceUnstable` (the source changed while it was read), `ErrRecoveryNeeded`, `ErrNotLinked`, `ErrAlreadyLinked`, `ErrIgnoredCollision`, `ErrRecoveryCorrupt`, the file errors (`ErrFileNotFound`, `ErrDirNotEmpty`, `ErrFileExists`, `ErrUnsafePath`) and the node-type errors (`ErrTypeExists`, `ErrTypeNotFound`, `ErrTypeRevisionRequired`, `ErrTypeStale`).

## Tests

T1 and T2 tests sit next to the code (`*_test.go`) and run over temporary directories with the repository's real node-type library: load and save round trips, revisions and snapshots, archives and their refusals (`archive*_test.go`), the Git area, transactions and their replay (`git*_test.go`), recovery archives and every kind of damage (`recovery_test.go`), and the watcher (`typewatch_test.go`). `orchestration/sources` covers the package together with the lock coordinator.
