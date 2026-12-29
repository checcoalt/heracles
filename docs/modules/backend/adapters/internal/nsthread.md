# adapters/internal/nsthread

## Purpose

`backend/adapters/internal/nsthread` opens the network namespaces of the nodes and runs code inside one without letting the switch reach any other goroutine. A namespace belongs to an OS thread, not to a goroutine, so every call runs on a dedicated goroutine locked to its own thread, and that thread goes back to the Go scheduler only once it is back in its original namespace. It sits in the adapter layer and is internal to it: `adapters/packetcap`, `adapters/socketcan` and `adapters/dot11` call `In` to open sockets or start daemons in a node's namespace, and `adapters/netlink` to turn off a device's carrier. `adapters/netlink` and `adapters/socketcan` also call `Open`, for a netlink handle in a namespace. It calls only `vishvananda/netns` and `x/sys/unix` (`setns(2)` and opens of namespace files), the Go runtime, and `backend/logging`. It traces entering and leaving a namespace at `TRACE` on the logger the context carries; it returns wrapped errors, and its callers log the outcome (see [logging](../../logging.md)).


## Data model

The package defines no type.

| Item | Role |
| :--- | :--- |
| `Open` | Opens the namespace at a path; every access to a node's namespace goes through it. |
| `In` | Runs a caller's function inside the namespace at a path, such as `/proc/<pid>/ns/net` of a node. |
| `onLockedThread` | Its core: enter, run, switch back, on a fresh locked thread. |

## Data flows

### Opening a namespace

On a host with AppArmor, Docker's `docker-default` profile lets Heracles read a process only when that process runs under the same profile. The first process of a container is unconfined for an instant, until it executes the entrypoint, and in that instant the open is refused with `EACCES`, whatever the capabilities. `Open` tries again every 10 ms, for one second or until its context ends, then returns the refusal. Any other error is returned at once.

### Switching a thread

`In` opens the target path and gives `onLockedThread` an enter step that calls `setns(2)`.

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

## Boundaries

- **Configuration keys:** none.
- **Host resources:** namespace files under `/proc` (the path given to `Open` or `In`, the current thread's `/proc/<pid>/task/<tid>/ns/net`), one file descriptor per open handle, one OS thread per call, which the runtime discards when it cannot be switched back.
- **Privileges:** opening another process's namespace needs `CAP_SYS_PTRACE`; without it `Open` fails with `EACCES` after its wait. `setns(2)` needs `CAP_SYS_ADMIN`; without it `In` fails with `EPERM` before `fn` runs.

## Invariants and errors

- `fn` runs only after the thread has entered the target namespace; a failed open or enter returns its error and `fn` never runs.
- The calling goroutine and its thread never change namespace.
- A thread returns to the scheduler only in its original namespace.
- A restore failure is joined to `fn`'s error with `errors.Join`; whenever `In` returns an error, the caller releases whatever `fn` created (socket, handle, process), because it may live on a discarded thread or in the wrong namespace.
- Errors wrap the underlying errno: `open netns`, `enter netns`, `open current netns`, `restore netns`.
- A panic in `fn` is not recovered: it happens on the dedicated goroutine and ends the process.

## Tests

- T1, `nsthread_test.go`: an open refused and then granted, refused for good, and refused with an ended context; missing path, refused enter, an unopenable current namespace (`RLIMIT_NOFILE` lowered to force `EMFILE`) and a refused restore. The cases that rely on lacking root's capabilities skip as root.
- T4, `nsthread_integration_test.go` (`//go:build integration`, root): `In` inside another namespace, `fn`'s error returned alone, and the caller's namespace unchanged.
- The success paths (enter, restore) need root and run only in the T4 test.
