# domain/medium

## Purpose

`domain/medium` holds what the scenario's media share, in the domain layer: the bind `Mount` one
declares, the `Ledger` on which a `Manager` records the host resources it acquired,
the `Claims` that keep an exclusive host resource to one scenario at a time, and the conversion of an authored radio into the
[`dot11`](../adapters/dot11.md) adapter's configuration. It
holds no logic of a single medium. The five medium packages under it (`signalloop`, `canbus`,
`ethernet`, `wifi`, `hardware`) use it; `orchestration/session` drives them. The
package imports only [`schema`](../schema.md) and `adapters/dot11`, does no I/O of its own and
does not log.

## Data model

```mermaid
classDiagram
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
        +Take(scenario, claims) Conflict[]
        +Conflicts(scenario, claims) Conflict[]
        +Held(resource) bool
        +Release(scenario)
    }
    class Claim {
        +string Node
        +string Resource
        +bool Exclusive
    }
    Ledger *-- Resource
    Claims *-- Claim
```

| Type | Role |
| :--- | :--- |
| `Mount` | One bind mount: the `Manager`'s host path and the fixed path the guest-side runner expects. |
| `Resource` | One acquired host resource: the `Release` that undoes it, and an optional `Tag` for selective release. |
| `Ledger` | The ordered record of a `Manager`'s `Resource`s, safe for concurrent use; the zero value is ready. |
| `Claims`, `Claim`, `Conflict` | The host resources each scenario holds in this process: the simulated radios, real ports and radios, hardware-in-the-loop devices, published ports. A claim conflicts with another scenario's on the same resource when either side is exclusive. `Take` records a scenario's claims, or none and returns every `Conflict`, the claim with the scenario that holds the resource; `Conflicts` returns them without claiming anything, for the check before a deploy; `Held` tells whether any scenario holds a resource. Separate backend processes are not coordinated. |

Four media wire nodes: the `Manager`s of `canbus`, `ethernet`, `wifi` and `hardware` have an
`Attach(ctx, netnsByNode, report)`, given the network namespace of every node that runs, and a
`Teardown(ctx)` that releases what outlives a cancelled context. The session drives them through one
interface of its own, in one order. `signalloop` has a `Run(ctx)` instead, a front that lives as long as
the scenario. The `Prepare` steps of `wifi` and `hardware` run before the nodes are deployed.

`Attach` and `DetachNode` return what they could not do as `Fault`s, each with the nodes it is about, after trying
the others, so a node's fault stays its own.

A node that does not run is not in the map `Attach` gets, and each medium goes on without it: a link to
it leaves its neighbour's interface up without a carrier, a CAN bus joins the members that run, a station
whose access point does not run stays without an association.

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
    S->>M: DetachNode(ctx, node, netnsByNode), when a node ends
    M->>L: ReleaseMatching(ctx, the node's)
    S->>M: Attach again, when it runs again
    S->>M: Teardown(ctx)
    M->>L: ReleaseAll(ctx)
    L->>A: each Release, newest first
```

The session asks `signalloop` for each node's mounts while it builds the node containers. Once
the nodes exist it calls `Attach` on each `Manager` that wires them, with a context that carries the session
logger down to the adapters' TRACE lines and a `report` function: each Manager reports there every
resource it wires (a link, a radio, a claimed host resource, a CAN bus), and the session publishes
each line as an event of the deploy. It starts `signalloop`'s `Run` before the nodes are
deployed. At teardown, that of a failed startup included, it calls `Teardown` on each and reports,
without stopping, every error it gets back.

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
node that ended, and keeps the others and its own failures in acquisition order, so a later call
retries them. `Holds` tells whether a tracked resource satisfies the predicate. A `Release` always runs with the caller's context values but never its
cancellation, so a cancelled operation still frees the host.

## Boundaries

- **Callers:** the five media (`domain/medium/*`), which use the
  `Ledger` and the radio helpers, `orchestration/session`, which drives them, and `orchestration`, which
  owns the `Claims`.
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
and `radio_test.go`. `claims_test.go` covers a refusal that
takes nothing, a scenario's own claims, sharing and release.
