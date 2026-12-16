# domain/hostprobe

## Purpose

`backend/domain/hostprobe` is the port through which the orchestration layer reads the host's CPU and memory usage without importing `backend/adapters/host`, which the layering rules forbid. It sits in the domain layer and holds no logic and no I/O. It declares the `Prober` interface and aliases the [host adapter](../adapters/host.md)'s `Usage` and `CPUCore` types, so every layer names the same type instead of copying it field by field. `orchestration/hostusage` consumes the port for the host usage panel, and `cmd/heracles` injects the adapter's `Probe` as the implementation.

## Data model

```mermaid
classDiagram
    class Prober {
        <<interface>>
        +Usage(ctx, sampleWindow) Usage
    }
    class Usage {
        +float64 CPUPercent
        +CPUCore[] CPUCores
        +uint64 MemUsedBytes
        +uint64 MemTotalBytes
    }
    class CPUCore {
        +int Index
        +float64 Percent
    }
    class Probe {
        <<adapters/host>>
    }
    class Service {
        <<orchestration/hostusage>>
        +Sample(ctx) Usage
    }
    Usage *-- CPUCore
    Probe ..|> Prober
    Service o-- Prober
    Prober ..> Usage
```

| Type | Role |
| :--- | :--- |
| `Prober` | The port: samples host-wide CPU over a window and memory at its end. |
| `Usage` | Alias of `host.Usage`: aggregate CPU percentage, per-core breakdown ordered by index, used and total memory in bytes. |
| `CPUCore` | Alias of `host.CPUCore`: one logical core's index and busy percentage over the window. |

The adapter owns both structs; the aliases add no field and no method. A compile-time assertion in `hostprobe.go` keeps `*host.Probe` a valid `Prober`.

## Data flows

```mermaid
sequenceDiagram
    participant S as orchestration/hostusage Service
    participant P as hostprobe.Prober
    participant H as adapters/host Probe
    S->>P: Usage(ctx, sample_window)
    P->>H: same call, through the interface
    H->>H: read /proc/stat, wait the window, read it again
    H->>H: read /proc/meminfo
    H-->>S: Usage, or an error
```

The service passes the configured window and the caller's context straight through the port. The call blocks for the whole window while the adapter measures the CPU delta. The adapter traces the result at `TRACE` with the logger carried by the context, falling back to the default logger when the context carries none.

## Boundaries

- **Configuration:** the port reads none. The window is `sample_window` in [`[host_usage]`](../../../config-reference.md#host_usage), passed in by `orchestration/hostusage`.
- **Host resources:** none in this package. The implementation reads `/proc/stat` and `/proc/meminfo`.

## Invariants and errors

- `Usage` and `CPUCore` are the adapter's types, so a field added there reaches every layer with no copy to update.
- `Prober.Usage` fails on a non-positive window, a cancelled context or an unreadable source; the error goes back to the caller, which logs it.

## Tests

The package has no statements and no tests; the compile-time assertion is its only check. The adapter's sampling is tested in `backend/adapters/host`, and the port is exercised through a fake `Prober` in `backend/orchestration/hostusage`.
