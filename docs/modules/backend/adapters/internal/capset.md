# adapters/internal/capset

## Purpose

`backend/adapters/internal/capset` reads the Linux capabilities of the backend process. It sits in the adapter layer and is internal to it: [`adapters/host`](../host.md) reports the masks to the readiness checks, and [`adapters/dot11`](../dot11.md) keeps, among the capabilities a child process needs, those the backend may grant. It calls `capget(2)` through `x/sys/unix` and does not log.

## Data model

The package defines no type.

| Item | Role |
| :--- | :--- |
| `Process` | Returns the effective and permitted masks, bit n for capability number n. |

## Invariants and errors

- The masks are those of the calling thread. The Go runtime starts its threads with the process's capabilities and the backend never changes them, so any thread answers for the process.
- `Process` fails only when the kernel refuses `capget(2)`.

## Tests

A T1 test compares both masks with the ones `/proc/self/status` shows, whatever capabilities the test was started with.
