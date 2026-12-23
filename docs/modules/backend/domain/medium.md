# domain/medium

## Purpose

`domain/medium` is the contract shared by the scenario's media, in the domain layer. It defines
the optional roles a medium's `Manager` can play (`Runner`, `Attacher`, `Teardowner`,
`GuestMounter`), the `Ledger` on which a `Manager` records the host resources it acquired,
the `Claims` that keep an exclusive host resource to one scenario at a time, and one helper the media
share: the conversion of an authored radio into the
[`dot11`](../adapters/dot11.md) adapter's configuration. It
holds no logic of a single medium. The five medium packages under it (`signalloop`, `canbus`,
`ethernet`, `wifi`, `hardware`) implement the roles; `orchestration/session` drives them. The
package imports only [`schema`](../schema.md) and `adapters/dot11`, does no I/O of its own and
does not log.

## Data model

```mermaid
classDiagram
    class Runner {
        <<interface>>
        +Run(ctx) error
    }
    class Attacher {
        <<interface>>
        +Attach(ctx, netnsByNode, report) error
    }
    class Teardowner {
        <<interface>>
        +Teardown(ctx) error
    }
    class GuestMounter {
        <<interface>>
        +GuestMounts(node) List~Mount~
    }
    class Mount {
        +string HostPath
        +string ContainerPath
    }
    class Ledger {
        +Add(r Resource)
        +ReleaseAll(ctx) error
        +ReleaseMatching(ctx, match) error
        +Holds(match) bool
    }
    class Resource {
        +any Tag
        +Release(ctx) error
    }
    class Claims {
        +Take(scenario, claims) error
        +Release(scenario)
    }
    class Claim {
        +string Resource
        +bool Exclusive
    }
    Ledger *-- Resource
    Claims *-- Claim
    GuestMounter ..> Mount
```

| Type | Role |
| :--- | :--- |
| `Runner` | A `Manager` with a front that lives as long as the scenario: `Run` blocks until its context is cancelled, or returns the front's own failure. |
| `Attacher` | A `Manager` that wires nodes once they exist, given every node's network namespace path. After a failure the caller calls `Teardown`. |
| `Teardowner` | A `Manager` holding host resources that outlive a cancelled context; `Teardown` releases them best-effort. |
| `GuestMounter` | A `Manager` that bind-mounts its guest-side surface (a socket or a directory) into some node containers. |
| `Mount` | One bind mount: the `Manager`'s host path and the fixed path the guest-side runner expects. |
| `Resource` | One acquired host resource: the `Release` that undoes it, and an optional `Tag` for selective release. |
| `Ledger` | The ordered record of a `Manager`'s `Resource`s, safe for concurrent use; the zero value is ready. |
| `Claims`, `Claim` | The host resources each scenario holds in this process: the simulated radios, real ports, real radios. `Take` records a scenario's claims all or none, and fails with `ErrHostBusy` when another scenario holds one of them and either side is exclusive. Separate backend processes are not coordinated. |

The roles are satisfied structurally. The media implement them as follows:

| Medium | `Runner` | `Attacher` | `Teardowner` | `GuestMounter` |
| :--- | :---: | :---: | :---: | :---: |
| `signalloop` | yes | | | yes |
| `canbus` | | yes | yes | |
| `ethernet` | | yes | yes | |
| `wifi` | | yes | yes | |
| `hardware` | | yes | yes | |

`orchestration/session/media.go` pins this table with compile-time assertions, so a changed
signature breaks the build instead of silently skipping a medium. The `Prepare` steps of `wifi`
and `hardware` are not a role: the session calls them directly, before the nodes are deployed.

## Data flows

### Lifecycle of a medium

```mermaid
sequenceDiagram
    participant S as orchestration/session
    participant M as Manager
    participant L as Ledger
    participant A as adapter
    S->>M: GuestMounts(node), once per node
    S->>M: Attach(runCtx, netnsByNode, report)
    M->>A: acquire a host resource
    M->>L: Add(Resource)
    S->>M: Run(runCtx), in its own goroutine
    S->>M: Teardown(ctx)
    M->>L: ReleaseAll(ctx)
    L->>A: each Release, newest first
```

The session asks every `GuestMounter` for its mounts while it builds the node containers. Once
the nodes exist it calls `Attach` on each `Attacher`, with a context that carries the session
logger down to the adapters' TRACE lines and a `report` function: each Manager reports there every
resource it wires (a link, a radio, a claimed host resource, a CAN bus), and the session publishes
each line as an info event of the deploy. A nil `report` discards them. It starts `signalloop`'s `Run` before the nodes are
deployed and `canbus`'s after its buses are attached. At teardown, or when a startup step fails,
it calls `Teardown` on each `Teardowner` and reports, without stopping, every error it gets
back.

### Releasing resources

```mermaid
flowchart TD
    start["ReleaseAll(ctx) or ReleaseMatching(ctx, match)"] --> detach["drop ctx's cancellation, keep its values"]
    detach --> loop{"next resource, newest first"}
    loop -- none left --> done["return the first error"]
    loop -- "ReleaseMatching: tag does not match" --> keep["keep it on the ledger"]
    loop -- selected --> rel["call Release"]
    rel -- ok --> drop["forget it"]
    rel -- error --> note["remember the first error"]
    note --> which{"which call?"}
    which -- ReleaseAll --> drop
    which -- ReleaseMatching --> keep
    keep --> loop
    drop --> loop
```

Both calls try every selected resource, newest first, and return the first error. `ReleaseAll`
empties the ledger, failures included, so a second teardown is a no-op. `ReleaseMatching`
releases only the resources whose `Tag` satisfies the predicate, for example the links of one
rebuilt node, and keeps the others and its own failures in acquisition order, so a later call
retries them. `Holds` tells whether a tracked resource satisfies the predicate. A `Release` always runs with the caller's context values but never its
cancellation, so a cancelled operation still frees the host.

## Boundaries

- **Callers:** the five media (`domain/medium/*`), which implement the roles and use the
  `Ledger` and the radio helpers, and `orchestration/session`, which drives the roles.
- **Callees:** [`schema`](../schema.md) for `Node`, `Radio` and `RadioSecurity`, and the
  [`dot11`](../adapters/dot11.md) adapter's configuration types.
- **Configuration:** none. The package reads no key of
  [`config.toml`](../../../config-reference.md).
- **Host resources:** none directly. The `Release` functions a `Manager` stores on the `Ledger`
  touch the host; the `Ledger` only orders and calls them.

## Invariants and errors

- A `Resource` always has a `Release`: `Ledger.Add` panics otherwise, at acquisition rather than
  at teardown.
- Resources are released in reverse acquisition order, best-effort; the first error is returned
  and none stops the others.
- A failed release is retried by a later `ReleaseMatching`, but forgotten by `ReleaseAll`.
- `AccessPoint` and `Security` copy every authored field. A security mode the adapter does not
  know reaches it unchanged and is refused there, never downgraded to an open network.

## Tests

T1 only, table-driven, next to the sources: `ledger_test.go` (order, best-effort errors,
selective release and retry, cancellation dropped on release, concurrent `Add`, the panic),
and `radio_test.go`. The roles are exercised through the media's own tests and
the session's.
