# orchestration/sources

## Purpose

`backend/orchestration/sources` serializes every access to a scenario's source tree, issues the source revisions that guard it, and streams each scenario's revisions to its watchers. It belongs to the orchestration layer. Its callers are the other orchestration services: the orchestrator (scenario listing, build, deploy), `orchestration/management` (authoring, files, node types), `orchestration/vcs` (version control) and `orchestration/editing`. The composition root builds one `Coordinator` per process through `orchestration.NewSourceCoordinator` and hands it to all of them. Below it, the coordinator calls [`domain/scenario/storage`](../domain/scenario/storage.md) to fingerprint, snapshot and recover the tree, passing it a `vcs.StoreOpener` from [`domain/vcs`](../domain/vcs.md) for the branch moves a recovery replays, and checks type ids with [`domain/scenario`](../domain/scenario.md). It owns no file layout: storage does. The API reference is generated from the package's doc comments.

## Data model

```mermaid
classDiagram
    class Coordinator {
        -repo Repository
        -epoch string
        -states map of id to state
        -catalog Weighted semaphore
        +Read(ctx, id, fn) revision
        +ReadState(ctx, id, fn) revision
        +ReadAt(ctx, id, expected, fn) revision
        +Mutate(ctx, id, expected, scope, fn) revision
        +Create(ctx, id, fn) revision
        +Remove(ctx, id, expected, fn)
        +Snapshot(ctx, id, fn) revision
        +SnapshotAt(ctx, id, expected, fn) revision
        +UpdateCatalog(ctx, fn)
        +Watch(ctx, id) Watcher, Change
        +Repo() Repository
    }
    class Watcher {
        -pending Change
        -recheck bool
        -removed bool
        -sent string
        +Next(ctx) Change
        +Close()
    }
    class Change {
        +Revision string
        +Parts Part
    }
    class state {
        -lock channel
        -recovered bool
        -observed bool
        -pending bool
        -instance string
        -descriptor SourceEntry
        -typeIDs string[]
        -holder string
        -refs int
    }
    class Scope {
        -paths string[]
        -dependencies bool
        -types set of type ids
        -all bool
    }
    class SourceState {
        +Instance string
        +Entries SourceEntry[]
        +Dependencies TypeDependency[]
        +Revision(epoch) string
        +Changes(next) string[]
    }
    Coordinator o-- "0..*" state : by scenario id
    Coordinator ..> SourceState : observes
    Coordinator ..> Scope : Mutate checks
    Coordinator o-- "0..16" Watcher : by scenario id
    Watcher ..> Change : Next returns
```

| Type | Role |
| :--- | :--- |
| `Coordinator` | One per process. Holds a lock per scenario, a catalog semaphore shared by every scenario operation, and the random epoch mixed into every revision. |
| `state` | One scenario's record: its lock, the operation holding it, whether its local area was recovered in this process, whether a transaction replay is pending, and caches of the instance identity and of the type ids the descriptor references. A record is dropped once no operation holds or waits for it, unless the scenario was observed (and not removed since) or has a pending replay, so only scenarios that exist keep one. |
| `Scope` | What a mutation may change: `Paths(...)` (the paths with their ancestors and descendants), `Descriptor()` (the descriptor and the shared types it starts or stops referencing), `Materialized(ids...)` (the local copies `nodes/<id>.yaml` and the disappearance of those types' shared dependencies), `All()` (anything). |
| `Watcher` | One client following one scenario's revisions. It holds the change published since its last `Next`, merged, so a slow reader never blocks a writer and never falls behind: it skips to the latest revision. |
| `Change` | A revision and the `Part` set changed since the previous `Change`: `PartDescriptor` (`scenario.yaml`, topology or metadata), `PartFiles` (`files/`), `PartNodeTypes` (`nodes/`, or a shared type the scenario uses), `PartOther` (anything else, or the instance identity). The first `Change` carries no parts. |
| `storage.SourceState` | Defined by storage: the instance identity and the `lstat` fingerprint of every `src/` entry and of every referenced shared type. `Revision(epoch)` digests it into the opaque revision string; `Changes` names what differs between two observations. |

A revision is valid only for the process that issued it: a restart draws a new epoch, so every revision a client holds becomes stale.

## Data flows

### Coordinated read and write

```mermaid
sequenceDiagram
    participant S as Service
    participant C as Coordinator
    participant R as storage.Repository
    S->>C: Mutate(ctx, id, expected, scope, fn)
    C->>C: lock the scenario, then one catalog unit
    C->>R: observe (recover on first access, scan, instance, type dependencies)
    R-->>C: before
    alt before.Revision is not expected
        C-->>S: ErrStaleRevision
    else revision matches
        C->>S: fn()
        C->>R: observe
        R-->>C: after
        alt a change outside the scope
            C-->>S: ErrExternalChange
        else
            C-->>S: after.Revision
        end
    end
    C->>C: release both locks
```

Every operation follows this shape. `Read` and `ReadAt` observe before and after `fn`, fail with `ErrSourceUnstable` on any difference, and return the revision `fn` read at. `ReadState` is `Read` whose `fn` also receives the observed `storage.SourceState`, so a caller that needs more than the revision (the scenario listing dates the sources with `SourceState.ModTime`) pays no second scan. `Mutate` compares the two observations through its `Scope`: its own write is expected, anything else comes from a writer outside Heracles, so the write stays applied and the caller is told to reload. `Create` takes the lock without a revision check, because `fn` must itself refuse an existing id. `Remove` checks the revision and drops the cached identity once `fn` has deleted the scenario. No filesystem watcher is involved: each access re-reads the tree's metadata, and no authored file is opened.

### Snapshot for a deploy or an export

```mermaid
flowchart TD
    A["SnapshotAt(ctx, id, expected, fn)"] --> B[lock and observe]
    B --> C{revision matches}
    C -- no --> X[ErrStaleRevision]
    C -- yes --> D[storage CreateSnapshot]
    D --> E[observe again]
    E --> F{unchanged}
    F -- no --> R[remove the snapshot, ErrSourceUnstable]
    F -- yes --> G["fn(snapshot)"]
    G -- error --> R2[remove the snapshot, return the error]
    G -- ok --> H[return the revision, fn owns the snapshot]
```

The snapshot is handed to `fn` while the scenario is still locked, so the orchestrator registers its deploy before a delete can check whether the scenario runs. `Snapshot` is the same flow without the revision check (an export). When a refused snapshot cannot be removed, that error is joined to the returned one.

### Recovery

`New` removes the `Create` and `Import` staging directories left in the scenarios root, once, before any operation. The first coordinated access of a scenario in a process runs storage's `RecoverLocal`, which removes staged writes and snapshots a previous run left behind and recovers the version-control area. When an operation's `fn` reports `storage.ErrRecoveryNeeded` (a journaled transaction left half-way), the coordinator replays the scenario's journals at once, still under the lock, and never the first-access sweep, since a snapshot may be in use. If the replay fails, its error is joined to the operation's, and every later access replays first and is refused until the replay succeeds.

### Watching a scenario's revisions

```mermaid
sequenceDiagram
    participant W as Watcher client
    participant C as Coordinator
    participant M as Writer
    W->>C: Watch(ctx, id)
    C->>C: lock, observe, register the watcher
    C-->>W: first Change (current revision)
    M->>C: Mutate(ctx, id, expected, scope, fn)
    C->>C: observe after fn, Changes(before, after)
    C->>C: merge into each watcher's pending Change, wake it
    W->>C: Next(ctx)
    C-->>W: Change (latest revision, parts since the last one)
```

`Watch` registers the watcher inside a coordinated read, so the revision it returns first and every later write are ordered by the scenario's lock: no write is missed and none is reported before the first revision. `Mutate` publishes whenever the two observations differ, including a write refused with `ErrExternalChange` (it stayed applied) and, when the scenario has a watcher, a failed `fn` that changed something before failing. The areas come from the paths `SourceState.Changes` names, so they cost nothing more. A library write (`UpdateCatalog`) does not know which scenarios use the written type: every watcher re-reads its revision on its next `Next`, under the scenario's lock, and reports `PartNodeTypes` only if the revision moved. `Next` never returns the revision it returned last. `Remove` ends the scenario's watchers: their `Next` fails with `ErrScenarioRemoved`, which wraps `fs.ErrNotExist`. A watcher ends with its context; the caller runs `Close`, idempotent, to free its slot. A scenario holds at most 16 watchers and the process 256 (`maxScenarioWatchers`, `maxWatchers`, constants); past either, `Watch` fails with `ErrTooManyWatchers`. Reads that replay a journaled transaction, and changes made outside Heracles, publish nothing: the next coordinated access reports them through its revision.

### Node-type library writes

`UpdateCatalog(ctx, fn)` takes the whole catalog semaphore, so it waits for every scenario operation in progress and excludes new ones while `fn` writes the shared library; the revisions of the scenarios that reference the written type change as a result. Scenario operations take the scenario lock first and the catalog second, while a library write takes only the catalog, so the two orders never cross. Every wait honors `ctx`: a caller whose context ends while it waits never runs `fn`.

## Boundaries

- **Config keys:** the coordinator receives `orchestration.source_lock_warn_after` (see [`[orchestration]`](../../../config-reference.md#orchestration)), the wait after which a `WARN` names the operation holding the lock. Its caller builds the repository from the [`[paths]`](../../../config-reference.md#paths) directories.
- **Host resources:** the scenarios root and the node-type library directories, through storage only. It reads the metadata of `src/` and of the shared types, and creates and removes snapshots under each scenario's `.heracles/snapshots/`.
- **Logging:** WARN for a slow lock wait and for a replayed half-applied transaction, DEBUG for a pending replay retried and for a descriptor that does not decode, TRACE for each lock, observation and snapshot. Lines go to the context's logger, with the one passed to `New` as fallback (see [`logging`](../logging.md)).

## Invariants and errors

- At most one lock per scenario id at any time: a record is dropped only when nothing holds or waits for it. A scenario that was observed keeps its record, and with it its first-access recovery, until it is removed. The revision check and the write it guards share one critical section, so two writers holding the same revision cannot both succeed.
- A revision covers the epoch, the instance identity, the metadata of every `src/` entry and every referenced shared type. A removed and re-created scenario gets a new instance identity, so an old revision never becomes valid again.
- A scenario whose descriptor does not decode, or references an invalid type id, still has a revision, so it can be fixed or removed.
- `ErrRevisionRequired`: a revision-pinned call (`ReadAt`, `Mutate`, `Remove`, `SnapshotAt`) without a revision. `ErrStaleRevision`: the revision is not current, and nothing ran. `ErrSourceUnstable`: the tree changed while a read or a snapshot observed it. `ErrExternalChange`: the write was applied, but something outside its scope changed too.
- `ErrTooManyWatchers`: a `Watch` past a bound. `ErrScenarioRemoved`: the watched scenario was deleted.
- An error from `fn` or from storage, and a cancelled context, are returned as they are. The locks are released on every path, a panic in `fn` included.

## Tests

Tier 1 and 2 tests in `backend/orchestration/sources/`, run under `-race`. `scope_test.go` checks each scope's rule over hand-built source states. `coordinator_test.go` runs the coordinator over a real `storage.Repository` in temporary directories: revisions, stale and missing revisions, outside changes, snapshots, recovery, cancellation, catalog exclusion and slow-wait warnings. `watch_test.go` checks the first change, one change per write with its area, coalescing, a failed or out-of-scope write still reported, shared-type changes, removal, the bounds, cancellation, a burst of writes a silent watcher never blocks, and the path-to-area mapping. The callers' tests exercise the coordinator from each service.
