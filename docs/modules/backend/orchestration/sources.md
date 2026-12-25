# orchestration/sources

## Purpose

`backend/orchestration/sources` serializes every access to a scenario's source tree, issues the source revisions that guard it, and streams each scenario's revisions to its watchers. It belongs to the orchestration layer. Its callers are the other orchestration services: the orchestrator (scenario listing, build, deploy), `orchestration/management` (authoring, files, node types) and `orchestration/vcs` (version control). The composition root builds one `Coordinator` per process through `orchestration.NewSourceCoordinator` and hands it to all of them. Below it, the coordinator calls [`domain/scenario/storage`](../domain/scenario/storage.md) to fingerprint, snapshot and recover the tree, passing it a `vcs.StoreOpener` from [`domain/vcs`](../domain/vcs.md) for the branch moves a recovery replays. It owns no file layout: storage does.

## Data model

```mermaid
classDiagram
    class Coordinator {
        -repo Repository
        -epoch string
        -states map of id to state
        +Read(ctx, id, fn) revision
        +ReadState(ctx, id, fn) revision
        +ReadAt(ctx, id, expected, fn) revision
        +Access(ctx, id, fn)
        +Mutate(ctx, id, expected, scope, fn) revision
        +Create(ctx, id, fn)
        +Remove(ctx, id, expected, fn)
        +Hold(ctx, id, fn)
        +HoldAt(ctx, id, expected, fn)
        +Snapshot(ctx, id, fn) revision
        +SnapshotAt(ctx, id, expected, fn) revision
        +Watch(ctx, id) Watcher
        +Repo() Repository
    }
    class Watcher {
        -pending string
        -removed bool
        -sent string
        +Next(ctx) revision
        +Close()
    }
    class state {
        -lock channel
        -recovered bool
        -observed bool
        -pending bool
        -instance string
        -holder string
        -refs int
    }
    class Scope {
        -paths string[]
        -all bool
    }
    class SourceState {
        +Instance string
        +Entries SourceEntry[]
        +Damage error
        +Revision(epoch) string
        +Changes(next) string[]
    }
    Coordinator o-- "0..*" state : by scenario id
    Coordinator ..> SourceState : observes
    Coordinator ..> Scope : Mutate checks
    Coordinator o-- "0..*" Watcher : by scenario id
```

| Type | Role |
| :--- | :--- |
| `Coordinator` | One per process. Holds a lock per scenario and the random epoch mixed into every revision. |
| `state` | One scenario's record: its lock, the operation holding it, whether its local area was recovered in this process, whether a transaction replay is pending, and a cache of the instance identity. A record is dropped once no operation holds or waits for it, unless the scenario was observed (and not removed since) or has a pending replay, so only scenarios that exist keep one. |
| `Scope` | What a mutation may change: `Paths(...)` (the paths with their ancestors and descendants), `Descriptor()` (`scenario.yaml` and `nodes/`), `All()` (anything). |
| `Watcher` | One client following one scenario's revisions. It holds the revision observed last, so a slow reader never blocks a writer and never falls behind: it skips to the latest. |
| `storage.SourceState` | Defined by storage: the instance identity and the `lstat` fingerprint of every `src/` entry. `Revision(epoch)` digests it into the opaque revision string; `Changes` names what differs between two observations. |

A revision is valid only for the process that issued it: a restart draws a new epoch, so every revision a client holds becomes stale.

## Data flows

### Coordinated read and write

```mermaid
sequenceDiagram
    participant S as Service
    participant C as Coordinator
    participant R as storage.Repository
    S->>C: Mutate(ctx, id, expected, scope, fn)
    C->>C: lock the scenario
    C->>R: observe (recover on first access, scan, instance)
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
    C->>C: release the lock
```

Every operation on the sources follows this shape. `Read` and `ReadAt` observe before and after `fn`, fail with `ErrSourceUnstable` on any difference, and return the revision `fn` read at; an error of `fn` is returned as it is, without the second observation. `ReadState` is `Read` whose `fn` also receives the observed `storage.SourceState`, so a caller that needs more than the revision (the scenario listing dates the sources with `SourceState.ModTime`, the file listing is their entries under `files/`) pays no second scan. `Access` only takes the lock and recovers the scenario, for a read that needs no revision and checks what it reads by itself: the download of one file, which a change to another does not refuse. `Mutate` compares the two observations through its `Scope`: its own write is expected, anything else comes from a writer outside Heracles, so the write stays applied and the caller is told to reload. It is told the same when the sources cannot be read after its write. `Hold` and `HoldAt` are for what a scenario keeps beside its sources, its Git area: they observe once, `HoldAt` at an expected revision, and `fn`'s outcome is the operation's, whatever changed in `src/` meanwhile. `Create` takes the lock without a revision check, because `fn` must itself refuse an existing id, and observes nothing: the new scenario's first revision comes with its first read. `Remove` checks the revision and drops the cached identity once `fn` has deleted the scenario. No filesystem watcher is involved: each access re-reads the tree's metadata, and no authored file is opened.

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
    G -- ok --> H[return the revision, the caller owns the snapshot]
```

The snapshot is handed to `fn` while the scenario is still locked, so the orchestrator registers its deploy before a delete can check whether the scenario runs. `Snapshot` is the same flow without the revision check (an export, a duplicate).

### Recovery

`New` removes, once, before any operation, what an earlier run left half created in the scenarios root or half purged in the trash, and warns of the directories whose name is no scenario id (storage's `RecoverStaging`). The first coordinated access of a scenario in a process runs storage's `RecoverLocal`, which removes staged writes and snapshots a previous run left behind and recovers the version-control area. When an operation's `fn` reports `storage.ErrHalfApplied` (a journaled transaction stopped half-way), the coordinator replays the scenario's journals at once, still under the lock and also for a caller that went away, and never the first-access sweep, since a snapshot may be in use. The replay completes the transaction, so the operation succeeds. If it fails, the operation fails with `storage.ErrRecoveryNeeded`, and every later access replays first. While a recovery fails, its error is the observed state's `Damage`: the scenario still has a revision, which `ReadState` gives, `Remove` takes for a deletion and `HoldAt` for an unlink, and every other operation is refused with it.

### Watching a scenario's revisions

```mermaid
sequenceDiagram
    participant W as Watcher client
    participant C as Coordinator
    participant M as Writer
    W->>C: Watch(ctx, id)
    C->>C: register the watcher, lock, observe
    W->>C: Next(ctx)
    C-->>W: the current revision
    M->>C: Mutate(ctx, id, expected, scope, fn)
    C->>C: observe before and after fn
    C->>C: give the revision to each watcher, wake it
    W->>C: Next(ctx)
    C-->>W: the latest revision
```

Every observation of a scenario's sources, by any operation, publishes its revision to the scenario's watchers, under the lock and so in order. `Watch` registers the watcher and reads the sources once, which gives it the current revision. `Mutate` observes after `fn` whatever its outcome, so a write refused with `ErrExternalChange` and what a failed `fn` left are published too, and a change made outside Heracles is as soon as an operation finds it. `Next` never returns the revision it returned last. `Remove` ends the scenario's watchers: their `Next` fails with `ErrScenarioRemoved`, which wraps `fs.ErrNotExist`. A watcher ends with its context; the caller runs `Close`, idempotent, to forget it.

## Boundaries

- **Config keys:** the coordinator receives `orchestration.source_lock_warn_after` (see [`[orchestration]`](../../../config-reference.md#orchestration)), the wait after which a `WARN` names the operation holding the lock. Its caller builds the repository from the [`[paths]`](../../../config-reference.md#paths) directories.
- **Host resources:** the scenarios root, through storage only. It reads the metadata of `src/`, and creates and removes snapshots under each scenario's `.heracles/snapshots/`.
- **Logging:** WARN for a slow lock wait and for a replayed half-applied transaction, DEBUG for a pending replay retried, TRACE for each lock, observation and snapshot. Lines go to the context's logger, with the one passed to `New` as fallback (see [`logging`](../logging.md)).

## Invariants and errors

- At most one lock per scenario id at any time: a record is dropped only when nothing holds or waits for it. A scenario that was observed keeps its record, and with it its first-access recovery, until it is removed. The revision check and the write it guards share one critical section, so two writers holding the same revision cannot both succeed.
- A revision covers the epoch, the instance identity and the metadata of every `src/` entry. A removed and re-created scenario gets a new instance identity, so an old revision never becomes valid again.
- A scenario whose descriptor does not decode still has a revision, so it can be fixed or removed. So does one whose recovery fails, and one whose `src/` holds a link or a special file, but `Read`, `ReadAt`, `Mutate`, `Snapshot` and `SnapshotAt` refuse them before `fn` runs (`storage.SourceState.Check`), with the recovery's error or with `storage.ErrInvalidSource`, naming the entry. `Remove` takes them, and the `fn` of `ReadState` decides. `Access` refuses the first alone.
- `ErrRevisionRequired`: a revision-pinned call (`ReadAt`, `Mutate`, `Remove`, `SnapshotAt`) without a revision. `ErrStaleRevision`: the revision is not current, and nothing ran. `ErrSourceUnstable`: the tree changed while a read or a snapshot observed it. `ErrExternalChange`: the write was applied, but something outside its scope changed too, or the sources cannot be read after it.
- `ErrScenarioRemoved`: the watched scenario was deleted.
- An error from `fn` or from storage, and a cancelled context, are returned as they are. The lock is released on every path, a panic in `fn` included.

## Tests

Tier 1 and 2 tests in `backend/orchestration/sources/`, run under `-race`. `scope_test.go` checks each scope's rule over hand-built source states. `coordinator_test.go` runs the coordinator over a real `storage.Repository` in temporary directories: revisions, stale and missing revisions, outside changes, snapshots, recovery, cancellation and slow-wait warnings. `watch_test.go` checks the first revision, one per write, coalescing, a failed or out-of-scope write and an outside change still reported, removal, cancellation, and a burst of writes a silent watcher never blocks. The callers' tests exercise the coordinator from each service.
