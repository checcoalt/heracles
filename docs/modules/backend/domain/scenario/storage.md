# domain/scenario/storage

## Purpose

`backend/domain/scenario/storage` keeps scenarios on disk. It owns the scenario directory layout (`src/`, the exportable source, and `.heracles/`, the local metadata area that is never exported, versioned or deployed), the node-type library directories and the reading of the protocol library. It sits in the domain layer. Its callers are the orchestration services: `orchestration/sources`, which holds the per-scenario lock and computes source revisions, `orchestration/management` (authoring, files, node types, import and export), `orchestration/vcs` (version control) and the orchestrator (deploys from a snapshot). It calls [`domain/scenario`](../scenario.md) for the descriptor grammar and validation, and [`domain/vcs`](../vcs.md) for blob ids, tree entries and journaled branch moves. It takes no locks: every caller serializes access through `orchestration/sources`.


## Data model

```mermaid
classDiagram
    class Repository {
        -root
        -nodeTypesDir
        -customNodeTypesDir
        -protocols
        +Load(ctx, id) Scenario
        +SaveTopology(ctx, id, topology)
        +Create(ctx, id, name, description, icon, template)
        +Import(ctx, id, archive, limits) ignored names
        +Duplicate(ctx, snapshot, id, name)
        +ScanSource(ctx, id) SourceEntry list
        +ReadFile(ctx, id, path, maxBytes) text
        +WriteFile(ctx, id, path, content, maxBytes)
        +DownloadFile(ctx, id, path) ReadCloser
        +DeleteFile(ctx, id, path)
        +MakeDirectory(ctx, id, path)
        +RenameFile(ctx, id, from, to)
        +CreateSnapshot(ctx, id, state) Snapshot
        +ExportSnapshot(ctx, snapshot, includeSecrets) ReadCloser
        +BeginSourceReplacement(ctx, id, binding, refs, stores)
        +Delete(ctx, id) name
        +ListTrash(ctx) TrashedScenario list
        +RestoreTrashed(ctx, name, id)
        +PurgeTrashed(ctx, name)
        +RecoverLocal(ctx, id, stores)
    }
    class SourceState {
        +Instance
        +Entries
        +Damage
        +Check()
        +Revision(epoch) string
        +Changes(next) paths
        +ModTime() time
    }
    class SourceEntry {
        +Path
        +Stamp
    }
    class Snapshot {
        +SrcDir() string
        +WorkingFiles(ctx, cache) WorkingFile list
        +Changed(ctx) paths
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
    }
    Repository ..> SourceState : scans
    SourceState *-- SourceEntry
    Repository ..> Snapshot : creates
    Repository ..> SourceReplacement : begins
    Repository ..> ImportStaging : creates
    SourceReplacement ..> Binding : installs
    ImportStaging ..> Binding : writes
    Binding *-- RemoteRepository
```

| Type | Role |
| :--- | :--- |
| `Repository` | The scenarios root, the node-type library and the protocol descriptors: ids, descriptors, files, types, snapshots, archives, the Git area. |
| `Stamp`, `SourceEntry` | Metadata fingerprints (inode, size, modification time, mode) of each `src/` entry. |
| `SourceState` | Everything a source revision depends on, and why the scenario's interrupted writes could not be recovered (`Damage`), if they could not; `Revision` digests it without reading any file, and `ModTime` dates it by the newest regular file of `src/` (the zero time for a tree with no file). |
| `Snapshot` | A hard-link copy of `src/` with a copy of the stored secrets, read by a deploy, an export or a duplicate. |
| `Binding`, `RemoteRepository`, `RemoteState` | A linked scenario's `.heracles/git/binding.json` and `remote.json`: path in the repository, branches, the GitHub repository by its numeric id, when a fetch last succeeded and when a later one failed. |
| `LinkStaging`, `ImportStaging`, `GitArea` | Directories assembled outside the lock and published in one rename. Both hold a `GitArea`, the future `git/`: its repository and the packfile downloaded for it. A fetch downloads into a directory of its own (`NewFetchPack`). |
| `SourceReplacement` | A journaled swap of `src/` with a committed tree, together with the binding and branch moves. |
| `TrashedScenario` | A deleted scenario, or an unlinked one as it was, in the trash: the entry's name, the id it had and when it was deleted. |

A scenario directory holds:

```text
<id>/
  src/                 scenario.yaml, nodes/, files/
  .heracles/
    instance.json      the instance identity
    secrets.json       secrets kept out of src/, by path, mode 0600
    pki/               OPC UA certificates and keys a deploy issued (PKIRel)
    tmp/               staged atomic writes
    snapshots/         snapshots for deploys and exports
    git/               repository.git/, binding.json, remote.json,
                       branch-secrets.json, transactions/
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
    R->>D: Scenario(), CheckDefaults
    D-->>R: validated or error
    R->>D: ExtractSecrets
    R->>R: write the changed src/nodes/*.yaml
    R->>R: write secrets.json (0600), the secrets on disk included
    R->>R: write src/scenario.yaml (on failure, put secrets.json back)
    R->>R: write secrets.json without what is not used
    R->>R: remove the unnamed types
    C->>R: Load(ctx, id)
    R->>D: read descriptor, FillSecrets from secrets.json
    R->>D: Scenario()
    R-->>C: schema.Scenario
```

`scenario.yaml` does not name the scenario's id, which is its directory's name: an `id` in it is an unknown field, and refused.

A save is validated exactly as a load will read it back, then written; a refused one leaves every file as it was. `SaveMetadata` writes the description and the icon in `scenario.yaml` and nothing else: the descriptor must decode, but the topology is not validated and the secrets are not touched. Each file is replaced whole, by staging and rename, but the set is not: a save that fails halfway may leave new types beside the old descriptor, or types no node names, which the next save settles. `secrets.json` is written before `scenario.yaml`, with the secrets of both descriptors, and is put back as it was when `scenario.yaml` cannot be written, so the old descriptor keeps its own secrets. A process killed between the two writes, or a store that cannot be put back, leaves the old descriptor beside the secrets of both: a secret whose path both descriptors use, as when its value changes or two nodes swap names, then has the new value, and the old one is lost. Loading reads the scenario's own directory only: `scenario.yaml` and the descriptors of its node types in `src/nodes/`, one `<type id>.yaml` each; a file that is no `.yaml` is ignored, and a `src/nodes` that is no directory is refused. A save writes the types whose file would change before `scenario.yaml`, and removes those no node names after it. The node-type library (`ListTypes`, `CreateType`, `UpdateType`, `DeleteType`) serves the editor, which sends the type of each node it places: changing the library leaves every scenario as it is.

### The node-type library

The built-in catalog holds `<category>/<id>.yaml`, the custom directory the user's `<id>.yaml`; any other file is no type. `typeFiles` lists both, for `ListTypes` and for the check of `CreateType` that an id is free. `ListTypes` returns every type sorted by id, `Custom` marking the user's. A type that cannot be used keeps its place in the list, with the reason in `LoadError` and no node, so it hides no other: its id is not a valid one, its file does not decode, or it is the user's and its id is a built-in type's, which stays the only type of that id. `UpdateType` refuses that id too (`ErrTypeExists`), and `DeleteType` removes the user's file, never a built-in one. `TypeFile` returns the path and the text of a user's file as it is, valid or not. The revision of a type is a digest of its file: `CreateType` and `UpdateType` return it, and `UpdateType` and `DeleteType` refuse any other than the current one (`ErrTypeStale`). A missing catalog is an error, a missing custom directory holds no type, and a file deleted while the library is listed is left out.

### Secrets out of the source

No write of a topology, and no scenario created, copied, imported or checked out, leaves a node's secret in `src/`: `scenario.yaml` carries `schema.RedactedSecret` in its place and `.heracles/secrets.json` the value, keyed by the secret's path in the topology. `SaveTopology`, `Create`, `Import`, `Duplicate`, `ImportStaging.Publish`, `SealSource`, which a link to a repository calls, and `SourceReplacement.Seal`, for a switch or an update of the branch, seal the descriptor.

In a linked scenario the store is the one of the branch checked out; `.heracles/git/branch-secrets.json` (`0600`) holds those of the other branches, by name. Replacing the sources puts the store aside for the branch it leaves and installs the one of the branch it enters, or a copy of the first when that branch has none. A new branch starts with a copy too (`KeepBranchSecrets`). The clear values a commit holds go to the store of its branch as it is checked out. A save drops the values its topology does not use, except in a linked scenario, where the commit of the branch can still name them, and an unlink keeps the store of the branch checked out.

A node type is a shared template and its values are public, in the library as in a scenario's `src/nodes/`: a password that is a type's default is exported in clear. Only what a node configures is a secret of the node, sealed and stored.

A provider key marked `export_key: true` is the one secret of a node kept in `src/`. The protocol library says which binding settings are secrets. `ReadProtocols` reads the descriptor of every known protocol once, at startup, where a missing or invalid one is an error; the repository is built with the result and gives it to its callers (`Protocols`).

`Load` and `LoadSnapshot` put the stored values back before they validate, so a hand-edited store cannot inject what a save refuses. A secret this host does not hold, as in an imported or cloned scenario, stays the placeholder, and `scenario.DeployProblems` keeps the scenario from deploying until it is entered again.

What leaves the host is sealed on the fly, whatever `src/` holds. `ExportSnapshot` and `PublishedFiles`, which a commit preparation records, seal a copy of the descriptor, so a source still holding clear secrets (written by hand) never leaves in clear. When the caller asks for the secrets, they put every stored value back in that copy instead. `RecordedDescriptor` answers what is left to commit: given the descriptor a branch holds, it returns those very bytes while both seal to the same bytes and every value the committed one holds in clear is the stored one; otherwise the sealed one. A comment or a layout that differs is therefore a change.

A descriptor holding clear values, written by hand, loads as it is, and the first save of its topology moves them to the store.

### Revisions and snapshots

`ScanSource` gives `orchestration/sources` the `SourceState` it digests into a revision; no authored file is opened, so a scenario that does not load keeps a revision and can still be fixed or removed. `SourceState.Changes` names a changed `src/` entry by its path. `CreateSnapshot` reproduces that state under `.heracles/snapshots/`, with a copy of `secrets.json`, hard-linking each source file (copying where linking fails) and checking every entry still matches its stamp, so a change between the scan and the snapshot fails with `ErrSourceUnstable`. Heracles writes by rename, so later edits do not reach the snapshot; an outside in-place edit does, and `Snapshot.Changed` reports it from metadata. `LoadSnapshot` loads the snapshot as `Load` loads the live tree, and `ExportSnapshot` streams it as a gzip'd tar, sealed as above, failing the stream with `ErrSourceUnstable` if a file changes while it is read. The archive keeps each file's permissions and time, and not its owner. Topology and secrets are of one moment, whatever is saved while the snapshot is read. `Snapshot.Remove` warns of a snapshot it cannot remove.

### New scenarios

```mermaid
flowchart TD
    A["CheckFree: id valid and free"] --> B["newStaging: a .staging- directory"]
    B --> C{"what fills it"}
    C -->|"Create, empty"| D["a descriptor with the name, description and icon"]
    C -->|"Create, template"| E["copyTree of the template, renamed"]
    C -->|Duplicate| G["copyTree of the snapshot, renamed, and its secrets"]
    C -->|Import| F["extractArchive through an os.Root at src/, bounded in bytes, entries, file size and path length"]
    D --> H["sealDir: validate as Load would, move clear secrets to secrets.json"]
    E --> H
    G --> H
    F --> H
    H --> I["write a fresh instance.json"]
    I --> J["rename into place"]
    H -->|invalid| K["discard the staging"]
```

`Create`, `Duplicate` and `Import` differ only in what fills the staging directory; `assemble` does the rest, so a scenario appears whole or not at all, and every way in accepts the same content: a source that `Scenario()` validates. What only blocks a deploy, such as a wrong setting in a protocol binding, is accepted and listed by `scenario.DeployProblems`.

`copyTree` copies files instead of linking them, with their permissions, verifies each one against its fingerprint (`ErrSourceUnstable`) and stops with its context. A copy of a template and a duplicate have a new name and keep the description and icon. A duplicate stays on the host, so it keeps the stored secrets too, which it reads from the snapshot; it has no repository link, no history and no runtime state. It has no OPC UA keys either: it is another scenario, whose nodes the devices that trust the first one must not take for its own, so its first deploy issues its own.

`Import` refuses an archive that is corrupted (the gzip checksum is read to its end), holds an entry outside `src/`, a link or a special file, has no `src/scenario.yaml` or exceeds its limits. A file is executable when its entry is. It leaves out the `._` files macOS adds to an archive, and returns their names.

No scenario id starts with a dot, so the prefix is enough to tell a staging directory from a scenario. `RecoverStaging`, which runs at startup, removes the ones an interrupted run left and what is left of a purge ([trash](#trash)), with a `WARN` for one it cannot remove. The same scan logs one `WARN` for each directory that holds a descriptor under a name that is no valid id: `IDs` leaves it out, since no operation accepts that id, until it is renamed on the host.

### What a source holds

`src/` holds only files and directories. A link, wherever it leads, and a special file (a FIFO, a socket, a device) are refused with one message, `vcs.NotSource`, that names the entry and says what is allowed: `SourceState.Check` applies it to what a scan found, a change made by hand and a `src/` that is itself a link included, and to a template, `extractArchive` to an archive's entries, and `vcs.CheckPortability` to a Git tree. An ignored entry (`.gitignore`) counts too.

The scan records such an entry, so the scenario keeps a revision: it is listed with the reason, can be deleted, and comes back from the trash as it was. Everything else that observes its sources refuses it with `ErrInvalidSource`, whose message says to remove the entry from the scenario's folder on the host. `DownloadFile` alone runs without the scan: it streams any regular file, follows a link that stays inside `src/` and refuses one that leaves it.

### The files of a scenario

The file methods take a path as `scenario.yaml` writes it, relative to `src/` and under `src/files/` (`files/plc/pid.py`); `filesPath` refuses any other, `files` itself included, with `ErrUnsafePath`. A path that something is created at must also pass `vcs.PathProblem`, the rule of a commit; an entry whose name does not pass it can be read, renamed and deleted. Every operation goes through an `os.Root` on `src/`.

Only a regular file is read (`openRegular`, which opens without blocking, so a FIFO is refused rather than waited for). `ReadFile` returns text that `WriteFile` could store back: a file that is not UTF-8, or is over the limit of a write, is `ErrNotEditable`, and `DownloadFile` streams its bytes. A write keeps the executable bit of the file it replaces; a new file has none. `MakeDirectory`, `RenameFile` and `WriteFile` create the missing parents, and remove them again when they fail.

`RenameFile` moves the entry, then points at its new path every field of the topology that names it or a file under it (`schema.Topology.RenameFile`), through `SaveTopology`. A file nobody names leaves `scenario.yaml` as it is. When the topology cannot be written the entry goes back, and so do the bytes of `scenario.yaml` and of the type files. The scenario must load: one whose nodes cannot be read is refused with `ErrInvalidSource`, before anything moves.

### Journaled transactions and recovery

`SourceReplacement` swaps `src/` with a tree staged from a commit, staged under `.heracles/git/transactions/replace-sources-<random>/`. Just before `src/` moves aside, it writes there a journal with the binding and the branch moves; a failure after that is `ErrHalfApplied`. The staged secrets move in with `src/`. The journal goes first at the end, so old sources that cannot be removed are logged as a `WARN` and are never replayed. On a process's first access to a scenario, `RecoverLocal` empties `tmp/`, where links are assembled and downloads land, and `snapshots/`, then takes each transaction: one without a journal, or whose `src/` never moved, is dropped, any other is rolled forward. A journal it cannot resolve is `ErrRecoveryNeeded` and stays in place: the scenario is then listed with the reason, and can only be deleted or unlinked. `RecoverTransactions` replays only the journals, so snapshots in use are left alone.

### Trash

`Delete` moves a scenario's directory, whole, to `trash/` beside the scenarios root, in one rename: sources, secrets, OPC UA keys, Git area and recorded runs. The entry's name is the scenario's id, the UTC time and a random suffix, so the trash needs no index. A replacing import deletes the scenario it replaces the same way, and brings it back when the new one cannot be published. `RestoreTrashed` moves an entry back under any free id, with the identity it had. `PurgeTrashed` removes it for good: it first renames the entry to a name that is no entry's (`.purged-`), so of a restore and a purge of one entry only the first succeeds, and one half removed is neither listed nor restored; `RecoverStaging` removes what a failed or interrupted purge left. `Unlink` keeps the scenario and gives the trash a copy of its sources, secrets and identity (an entry of the sources that is no file or directory is hard-linked), then moves the Git area into it: restored, that entry is the linked scenario, without its recorded runs and with OPC UA keys of its own, since the ones issued stay with the scenario. A process killed before the last move leaves the scenario linked, and an entry without a Git area. Nothing empties the trash on its own.

## Boundaries

- **Configuration**: the package reads no configuration itself. Its callers pass the [`[paths]`](../../../../config-reference.md#paths) directories (`scenarios_dir`, `node_types_dir`, `custom_node_types_dir`, `protocol_types_dir`), the [`[management]`](../../../../config-reference.md#management) limit `max_file_bytes` and the [`[vcs]`](../../../../config-reference.md#vcs) limits of a scenario's source (`subtree_max_*`).
- **Host resources**: the scenarios root, the trash beside it, the two node-type directories and the protocol descriptors. Sources are written world-readable (`0644`, directories `0750`); `secrets.json` and `branch-secrets.json` are `0600`.
- **Logging**: every public `Repository` method that does I/O, except `PublishedFiles` and `RecordedDescriptor`, takes a `ctx` first, and so do `ReadProtocols`, the I/O methods of `Snapshot`, `SourceReplacement.Seal` and `Commit`, and the free function `UnchangedFile`. Each traces at TRACE through the logger that `ctx` carries (`logging.Trace`), with the scenario id and the principal values; the package has no logger of its own. `RecoverStaging`, `Snapshot.Remove` and the end of a source replacement also warn, as above.

## Invariants and errors

- Every single-file write is atomic: staged in `.heracles/tmp/` (or beside the target) and renamed. Replacing the sources goes through a journal.
- `src/` is the only exported part; `.heracles/` never reaches an export or a commit.
- An export or a commit carries no node's secret in clear unless its caller asks for the stored values.
- A scenario id must pass `scenario.ValidID`: 1 to 48 lowercase letters, digits and hyphens, starting with a letter or a digit. The file API accepts only paths of entries under `src/files/`, and resolves each one through an `os.Root` on `src/`, so a link put there since the last scan does not lead it outside `src/`. Both refusals fail with `ErrUnsafePath`.
- No operation places a link or a special file in `src/`, except a restore from the trash, which brings a scenario back as it was deleted. Sources that hold one are only listed, deleted and downloaded file by file.
- `EnsureInstance` writes a fresh `instance.json` over a missing or malformed one, under the scenario lock.
- Typed errors: `ErrExists`, `ErrScenarioNotFound` (the scenario's directory or descriptor does not exist; a missing type file is not one), `ErrSourceUnstable` (the source changed while it was read), `ErrInvalidSource` (the source on disk does not decode or validate, with the stored secrets in place, or holds a link or a special file), `ErrInvalidID`, `ErrHalfApplied` (a replay completes the source replacement), `ErrRecoveryNeeded` (an operator must, or the Git area is damaged: a binding missing from it, malformed, with an unknown field or of another instance), `ErrNotLinked`, `ErrAlreadyLinked`, `ErrIgnoredCollision`, `ErrNotInTrash`, the file errors (`ErrFileNotFound`, `ErrNotEditable` for a read of a file that is not UTF-8 or is over the limit of a write, `ErrDirNotEmpty`, `ErrFileExists`, `ErrUnsafePath`) and the node-type errors (`ErrTypeExists`, `ErrTypeNotFound`, `ErrTypeStale`). What a caller asked to store and is refused (a topology, a type body or an archive that does not validate, a description over 280 characters, a size over its limit, a name a commit would refuse, a path that does not fit the tree) is `scenario.ErrInvalidContent`; a failure of the host keeps its own error.

## Tests

T1 and T2 tests sit next to the code (`*_test.go`) and run over temporary directories with the repository's real node-type library: load and save round trips, revisions and snapshots, archives and their refusals (`archive*_test.go`), what every new scenario and every deletion keeps (`lifecycle_test.go`), the Git area, transactions and their replay (`git*_test.go`) and the trash (`trash_test.go`). `orchestration/sources` covers the package together with the lock coordinator.
