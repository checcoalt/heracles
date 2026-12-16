# orchestration/editing

## Purpose

`backend/orchestration/editing` records the editing sessions that browser tabs hold on a scenario, so that a deletion or a Git unlink is refused while a tab may hold unsaved work. It sits in the orchestration layer. The `EditingService` handler in `backend/api` calls it for the tab's side (open, report, heartbeat, close, release), and `orchestration/vcs` calls it for the removal's side (`Sessions`, `RefuseRemoval`). It stores the record through [`domain/scenario/storage`](../domain/scenario/storage.md) and serializes every record change on the scenario lock of [`orchestration/sources`](sources.md), the same lock a removal holds while it checks the sessions.

## Data model

```mermaid
classDiagram
    class Service {
        -Coordinator sources
        -func now
        -Time started
        -map scenarios
        +Open(ctx, id, req) generation
        +Update(ctx, id, session, sequence, work) generation
        +Touch(ctx, id, session)
        +Close(ctx, id, session)
        +Release(ctx, id, session, generation)
        +Sessions(ctx, id, instance, requester) Session[]
    }
    class memory {
        -string instance
        -map seen
        -map released
    }
    class Session {
        +EditingSession record
        +bool Reachable
        +Time LastSeen
        +bool Requester
        +Blocks() bool
    }
    class EditingSession {
        +string ID
        +string ClientID
        +Time OpenedAt
        +uint64 Sequence
        +uint64 Generation
        +EditingWork Work
    }
    class EditingWork {
        +EditingBuffer[] Buffers
        +EditingCanvasState Canvas
        +Clean() bool
    }
    Service *-- memory : one per scenario
    Service ..> Session : builds
    Session *-- EditingSession
    EditingSession *-- EditingWork
```

| Type | Role |
| :--- | :--- |
| `Service` | Owns the in-memory side, one `memory` per scenario. Safe for concurrent use. |
| `memory` | What was heard of one scenario instance's sessions: when each recorded session was last heard (`seen`) and which sessions another tab released (`released`). It belongs to an instance identity, so a replaced scenario starts with an empty one. |
| `Session` | One session as a removal sees it: the recorded part plus reachability, the last heartbeat, and whether it belongs to the caller. |
| `OpenRequest` | A tab's registration: its session id, its browser's client id, and the work it holds. |
| `Work`, `Buffer`, `SessionRecord`, state constants | Aliases of the `storage` record types (`EditingWork`, `EditingBuffer`, `EditingSession`, the buffer and canvas states), so `backend/api` can name them without importing the domain layer. |
| `Err*` sentinels | The refusals: `ErrInvalidSession`, `ErrSessionUnknown`, `ErrSessionReleased`, `ErrSessionLive`, `ErrSessionStale`, `ErrEditingInProgress`. `backend/api` maps each to a Connect code and an `EditingReason`. |

The record (`.heracles/editing.json`) belongs to the scenario's instance identity: a scenario deleted and re-created under the same id starts with no session. Two counters travel with each session. `Sequence` is the tab's own report counter and lets the service drop late reports. `Generation` grows with every registration and applied report, and a release must name the generation it was shown.

## Data flows

### Registration and reports

```mermaid
sequenceDiagram
    participant A as api EditingHandler
    participant S as editing Service
    participant C as sources Coordinator
    participant R as storage Repository
    A->>S: Open or Update
    S->>S: validate id and work
    S->>C: Read with a record callback
    C->>R: EnsureInstance, ReadEditingSessions
    S->>S: the callback changes the sessions
    C->>R: WriteEditingSessions, only when changed
    S->>S: update the memory, then drop entries of sessions no longer recorded
    C-->>S: done, lock released
    S-->>A: generation
```

Every record change runs under the scenario lock through `sources.Coordinator.Read`, and so does the memory change that goes with it, after the write succeeds: memory follows the record in the same order, and a failed write changes neither. `Open` replaces any earlier record of the same tab one generation later, with its sequence back at zero. `Update` applies a report only when its sequence is newer than the last applied one; an older or equal one leaves the record as it is and returns the current generation. `Close` drops the session and is a no-op for an unknown one; with no session left the record file is removed. A malformed id or work is refused with `ErrInvalidSession` before the lock is taken.

### Heartbeat

`Touch` reads the record without the scenario lock, so a heartbeat never waits behind a long operation on the scenario. It reads the instance identity with the read-only `storage.Repository.Instance`, so it writes nothing to the scenario (a missing identity means no session), and it only updates `seen`. A heartbeat that raced a `Close` or `Release` may leave an entry for a session no longer recorded; the next record change drops it. A session not in the record is refused as `ErrSessionReleased` when another tab released it, `ErrSessionUnknown` otherwise, so the tab learns it lost the session.

### Reachability and release

```mermaid
flowchart TD
    Q["Release(id, session, generation)"] --> F{recorded?}
    F -- no --> U[ErrSessionReleased or ErrSessionUnknown]
    F -- yes --> H{"heard within unreachable_after?"}
    H -- yes --> L[ErrSessionLive]
    H -- no --> G{generation matches?}
    G -- no --> T[ErrSessionStale]
    G -- yes --> D[drop the session, mark it released]
```

A session is reachable while the time since it was last heard is below `editing.unreachable_after`. When this process has not heard it, the silence counts from the later of its opening and the process start, so a restart never makes a session unreachable early. Silence never drops a session on its own: only `Release`, at the generation the caller was shown, does.

### Removal check

`orchestration/vcs` holds the scenario lock, calls `Sessions` with the requester's session id, and passes the result to `RefuseRemoval`. A session blocks a removal unless it is the requester's own and its work is clean (no buffer, canvas saved). `RefuseRemoval` returns `ErrEditingInProgress` with the number of blocking sessions, how many hold unsaved work and how many are unreachable, or nil. `Sessions` takes no lock itself.

### Limits

Fixed bounds, refused with `ErrInvalidSession` before anything is recorded: `MaxSessions` (64 sessions per scenario; a tab already recorded may still reopen), `MaxBuffers` (256 buffers per report), `MaxBufferPathBytes` (4096 bytes per buffer path) and `MaxClientIDBytes` (128 bytes per client id). A session id is 8 to 64 characters from `[A-Za-z0-9_-]` (`storage.ValidEditingSessionID`). At most `MaxSessions` releases are remembered per scenario; past that, an older released tab reads as unknown.

## Boundaries

- **Configuration:** `unreachable_after` in [`[editing]`](../../../config-reference.md#editing). The client's heartbeat period, `editing_heartbeat` in [`[ui]`](../../../config-reference.md#ui), is read by the web client; the loader requires it to be shorter.
- **Host resources:** `.heracles/editing.json` under each scenario directory, through `storage`. A record change creates `.heracles/instance.json` when it is missing (`storage.EnsureInstance`); a heartbeat never writes.
- **Logging:** nothing at INFO; `backend/api` logs each request. The service logs two decisions at DEBUG through the context's logger: a tab reopening its session, and a report ignored as older. The storage calls trace at TRACE.

## Invariants and errors

- A record change and the removal check never interleave: both run under the scenario lock.
- An unreadable record fails every operation; it is never read as "no session" and never overwritten.
- A missing scenario fails with an error matching `fs.ErrNotExist`, and nothing is created for it.
- Reachability lives only in memory: after a restart every recorded session is reachable for one `unreachable_after`.
- Memory is bounded: it holds the recorded sessions of the current instance, plus the remembered releases. An operation that finds the scenario gone drops its memory; a scenario removed and never contacted again keeps its few entries until the process ends.
- A refused operation leaves the record unchanged.

## Tests

T2 tests in `service_test.go` run the service over a real `storage.Repository` and `sources.Coordinator` in a temp directory, with a controllable clock: registration, reports by sequence, reopen, close, every refusal and limit, the release rules, a failed write, the memory kept per instance and pruned, a race of release and reopen, a restart, a replaced scenario, a registration racing a removal, an unreadable record, and the `RefuseRemoval` text. The wire mapping is tested in `backend/api`.
