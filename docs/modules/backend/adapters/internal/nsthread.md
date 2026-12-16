# adapters/internal/nsthread

## Purpose

`backend/adapters/internal/nsthread` runs code inside a Linux network namespace without letting the switch reach any other goroutine. A namespace belongs to an OS thread, not to a goroutine, so every call runs on a dedicated goroutine locked to its own thread, and that thread goes back to the Go scheduler only once it is back in its original namespace. It sits in the adapter layer and is internal to it: `adapters/packetcap`, `adapters/socketcan` and `adapters/dot11` call `In` to open sockets or start daemons in a node's namespace, and `adapters/netlink` calls `New` for the scratch namespace where veth pairs are born. It calls only `vishvananda/netns` and `x/sys/unix` (`setns(2)`, `unshare(2)` and opens of namespace files), the Go runtime, and `backend/logging`. It traces entering and leaving a namespace, and creating one, at `TRACE` on the logger the context carries; it returns wrapped errors, and its callers log the outcome (see [logging](../../logging.md)).

The API reference is generated from the package's doc comments.

## Data model

The package defines no type. Its two entry points take a namespace path or nothing, and hand out a `netns.NsHandle`, the open file descriptor of a namespace.

```mermaid
classDiagram
    class nsthread {
        <<package>>
        +In(ctx, path, fn) error
        +New(ctx) NsHandle
        -onLockedThread(enter, fn) error
    }
    class NsHandle {
        <<vishvananda/netns>>
        file descriptor of a namespace
        +IsOpen() bool
        +Close() error
    }
    nsthread ..> NsHandle : opens and creates
```

| Item | Role |
| :--- | :--- |
| `In` | Runs a caller's function inside the namespace at a path, such as `/proc/<pid>/ns/net` of a node. |
| `New` | Creates an empty namespace and returns its handle, leaving no thread inside it. |
| `onLockedThread` | The shared core: enter, run, switch back, on a fresh locked thread. |
| `netns.NsHandle` | The namespace handle; the caller of `New` owns it and closes it. |

## Data flows

### Switching a thread

Both entry points go through `onLockedThread`. `In` passes an enter step that opens the target path and calls `setns(2)`; `New` passes one that calls `unshare(CLONE_NEWNET)`, which moves the thread only when it succeeds, and an `fn` that takes a handle to the new namespace; a failure to take the handle still switches the thread back.

```mermaid
flowchart TD
    start["new goroutine, LockOSThread"] --> origin{"open the thread's current namespace"}
    origin -- fails --> unlock1["UnlockOSThread"] --> e1["return the open error"]
    origin -- ok --> enter{"enter"}
    enter -- fails --> unlock2["UnlockOSThread"] --> e2["return enter's error, fn not run"]
    enter -- ok --> fn["run fn"]
    fn --> restore{"setns back to the origin"}
    restore -- ok --> unlock3["UnlockOSThread"] --> e3["return fn's error"]
    restore -- fails --> keep["thread stays locked and exits with its goroutine"] --> e4["return fn's error joined to the restore error"]
```

The caller blocks until the goroutine reports. A thread that could not be switched back is never unlocked: when its goroutine returns, the Go runtime terminates the thread instead of reusing it, so no other goroutine ever runs inside a node's namespace by accident.

### Creating a namespace

`New` keeps the handle its `fn` step opened and returns it. If the run fails after the handle was opened, it closes the handle and returns `netns.None()`, so the caller never holds a descriptor on error. Callers use the handle directly, for example `adapters/netlink` opens a netlink handle on it, or reach the namespace through `/proc/self/fd/<handle>` with `In`.

## Boundaries

- **Configuration keys:** none.
- **Host resources:** namespace files under `/proc` (the path given to `In`, the current thread's `/proc/<pid>/task/<tid>/ns/net`), one file descriptor per open handle, one OS thread per call, which the runtime discards when it cannot be switched back.
- **Privileges:** `setns(2)` and `unshare(CLONE_NEWNET)` need `CAP_SYS_ADMIN`; without it `In` and `New` fail with `EPERM` before `fn` runs.

## Invariants and errors

- `fn` runs only after the thread has entered the target namespace; a failed open or enter returns its error and `fn` never runs.
- The calling goroutine and its thread never change namespace.
- A thread returns to the scheduler only in its original namespace.
- A restore failure is joined to `fn`'s error with `errors.Join`; whenever `In` returns an error, the caller releases whatever `fn` created (socket, handle, process), because it may live on a discarded thread or in the wrong namespace.
- Errors wrap the underlying errno: `open netns`, `enter netns`, `create netns`, `open current netns`, `restore netns`.
- A panic in `fn` is not recovered: it happens on the dedicated goroutine and ends the process.

## Tests

- T1, `nsthread_test.go`: missing path, refused enter and create, an unopenable current namespace (`RLIMIT_NOFILE` lowered to force `EMFILE`) and a refused restore. The cases that rely on lacking `CAP_SYS_ADMIN` skip as root.
- T4, `nsthread_integration_test.go` (`//go:build integration`, root): `New`, then `In` inside the new namespace, `fn`'s error returned alone, and the caller's namespace unchanged.
- The success paths (enter, restore, a created handle) need root and run only in the T4 test.
