# orchestration/registry

## Purpose

`backend/orchestration/registry` records which scenarios are running, keyed by scenario id. It belongs to the orchestration layer: beside the Go standard library it imports only [`observer`](observer.md), for the run an entry names. It does no I/O, starts no goroutine and does not log. Its only caller is the orchestrator (`backend/orchestration/orchestrator.go`), which registers a scenario when its session starts, looks it up to stop or address it, and removes it once the teardown is over. The registry is generic over the session type, so it knows nothing about sessions themselves.

## Data model

```mermaid
classDiagram
    class Registry~S~ {
        -mu Mutex
        -run map of id to RunningScenario
        +Add(id, rs) bool
        +Get(id) RunningScenario
        +IsRunning(id) bool
        +Remove(id)
        +Entries() RunningScenario[]
    }
    class RunningScenario~S~ {
        +Session S
        +Run observer.Run
        +Cancel CancelCauseFunc
        +Done channel
    }
    Registry o-- "0..*" RunningScenario : by scenario id
```

| Type | Role |
| :--- | :--- |
| `Registry[S]` | Mutex-guarded map from scenario id to its running entry; at most one entry per id. |
| `RunningScenario[S]` | One live scenario: its session, the observer run it is recorded in (nil when it is not), the `context.CancelCauseFunc` that stops it, and a `Done` channel its owner closes once the run has returned. |

The registry stores the entry pointer as given: it never calls `Cancel` and never closes `Done`. Both belong to the orchestrator.

## Data flows

### Lifecycle of an entry

```mermaid
sequenceDiagram
    participant O as Orchestrator
    participant R as Registry
    participant G as Run goroutine
    O->>R: IsRunning(id)
    R-->>O: false
    O->>R: Add(id, rs)
    R-->>O: true
    O->>G: start the session
    O->>R: Get(id)
    R-->>O: rs
    O->>G: rs.Cancel(cause)
    G->>R: Remove(id)
    G->>G: close(rs.Done)
```

A deploy checks `IsRunning` and then calls `Add` under the scenario's source lock, so the two steps cannot interleave with another deploy of the same id. `Add` refuses an id that is already present and keeps the existing entry. A stop or a command looks the entry up with `Get` and cancels it. The run goroutine removes the entry once every claim is freed, and only then closes `Done`, so a waiter on `Done` finds the id free for a new deploy.

### Shutdown

The orchestrator takes every entry with one `Entries` call, cancels each, then waits on each `Done`. An entry whose run ends after the snapshot is still cancelled harmlessly: cancelling an ended context is a no-op, and its `Done` is already closed.

## Boundaries

- **Config keys:** none.
- **Host resources:** none; the state lives in memory and is lost when the process exits.

## Invariants and errors

- At most one entry per id: `Add` returns `false` for a duplicate and leaves the current entry in place.
- Every method is safe for concurrent use; each holds the mutex for a single map operation.
- `Get` returns `nil` and `IsRunning` returns `false` for an id that is not running; `Remove` of such an id is a no-op.
- `Entries` returns a snapshot of the entries sorted by id, `nil` when nothing runs; the entries are the pointers given to `Add`.
- No method returns an error. `Add` expects a non-nil entry.

## Tests

Tier 1 only, in `backend/orchestration/registry/registry_test.go`: add, duplicate and re-add, lookup of present and absent ids, remove, sorted entries, and concurrent use under `-race`. The registry's part in deploy, stop and shutdown is exercised by the orchestrator's tests.
