# orchestration/hostusage

## Purpose

`backend/orchestration/hostusage` samples the host's CPU, memory and scenarios disk for the resource usage panels of the web client. It sits in the orchestration layer and concerns the host, not a scenario: it holds no scenario state and takes no part in the scenario lifecycle. The `HostUsageService` handler in `backend/api` calls it once per request. It reads the host through its `Probe` port, and `cmd/heracles` injects the [host adapter](../adapters/host.md)'s `Probe` as the implementation.

## Data model

```mermaid
classDiagram
    class Service {
        -Config cfg
        -Probe probe
        +Sample(ctx) Usage
    }
    class Config {
        +Duration SampleWindow
        +string ScenariosDir
        +uint64 MinFreeBytes
    }
    class Probe {
        <<interface>>
        +CPU(ctx, window) percent, cores
        +Memory(ctx) used, total
        +DiskUsage(ctx, path) total, free
    }
    class Usage {
        +float64 CPUPercent
        +CPUCore[] CPUCores
        +uint64 MemUsedBytes
        +uint64 MemTotalBytes
        +Disk Disk, optional
    }
    class CPUCore {
        +int Index
        +float64 Percent
    }
    class Disk {
        +uint64 Total
        +uint64 Free
        +uint64 MinFree
    }
    Service *-- Config
    Service o-- Probe
    Service ..> Usage
    Usage *-- CPUCore
    Usage o-- Disk
```

| Type | Role |
| :--- | :--- |
| `Service` | Holds the settings and the probe; `Sample` is its only operation. |
| `Config` | The sample window, the scenarios directory and the free-space threshold, read from `config.toml`. |
| `Usage` | One snapshot. `CPUPercent` is the share of the whole host: 100 means every core busy. |
| `CPUCore` | One core's share, with the core's own number: an offline core leaves a gap. |
| `Disk` | The filesystem of the scenarios directory: its size, what an unprivileged writer can still use, and the threshold below which the `disk_space` [check](diagnostics.md) warns. Nil when it cannot be read. |

## Data flows

```mermaid
sequenceDiagram
    participant A as api HostUsageHandler
    participant S as hostusage Service
    participant P as Probe
    A->>S: Sample(ctx)
    S->>P: CPU(ctx, SampleWindow)
    S->>P: Memory(ctx)
    S->>P: DiskUsage(ctx, ScenariosDir)
    S-->>A: Usage, or a wrapped error
```

`Sample` blocks while the probe measures the CPU over the configured window, then reads memory and disk, and orders the cores by number. A CPU or memory failure returns a zero `Usage` and the probe's error, wrapped. A disk that cannot be read only leaves `Disk` nil, with a `DEBUG` line: CPU and memory are still known, and the `disk_space` check says why. The probe traces each reading at `TRACE`, and the API handler logs the failed requests.

## Boundaries

- **Configuration:** `sample_window` in [`[host_usage]`](../../../config-reference.md#host_usage), `scenarios_dir` in [`[paths]`](../../../config-reference.md#paths) and `min_free_bytes` in [`[diagnostics]`](../../../config-reference.md#diagnostics), copied into `Config` by `cmd/heracles`. How often a panel samples is the web client's choice.
- **Host resources:** none directly. The adapter behind the port reads `/proc/stat` and `/proc/meminfo`, and calls `statfs`.

## Invariants and errors

- One call to `Sample` is one reading of each figure: no caching, no retry.
- A failure never returns a partial snapshot, so an error cannot pass for an idle host.
- The probe's error stays in the chain, so a cancelled context is still recognisable with `errors.Is(err, context.Canceled)`.
- The configuration loader accepts only a positive window.

## Tests

T1 tests in `hostusage_test.go` drive the service with a fake `Probe`: the joined snapshot with its cores in order, a disk that cannot be read, a CPU and a memory error, and a cancelled context. The real sampling is tested in `backend/adapters/host`, and the API mapping in `backend/api`.
