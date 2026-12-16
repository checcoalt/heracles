# orchestration/hostusage

## Purpose

`backend/orchestration/hostusage` samples the host's CPU and memory usage for the resource usage panel of the web client. It sits in the orchestration layer and concerns the host, not a scenario: it holds no scenario state and takes no part in the scenario lifecycle. The `HostUsageService` handler in `backend/api` calls it once per request. It reaches the [host adapter](../adapters/host.md) only through the [`domain/hostprobe`](../domain/hostprobe.md) port, and `cmd/heracles` injects the adapter's `Probe` as the implementation.

## Data model

```mermaid
classDiagram
    class Service {
        -Config cfg
        -Prober probe
        +Sample(ctx) Usage
    }
    class Config {
        +Duration SampleWindow
    }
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
    Service *-- Config
    Service o-- Prober
    Service ..> Usage
```

| Type | Role |
| :--- | :--- |
| `Service` | Holds the configured window and the probe; `Sample` is its only operation. |
| `Config` | The sample window, read from `config.toml`. |
| `Usage`, `CPUCore` | Aliases of the `domain/hostprobe` aliases, which name the host adapter's types. `backend/api` names them through this package, since it may not import the domain layer. |

## Data flows

```mermaid
sequenceDiagram
    participant A as api HostUsageHandler
    participant S as hostusage Service
    participant P as hostprobe.Prober
    A->>S: Sample(ctx)
    S->>P: Usage(ctx, SampleWindow)
    P-->>S: Usage, or an error
    S-->>A: Usage, or a wrapped error
```

`Sample` passes the caller's context and the configured window straight to the probe, and blocks while the probe measures the CPU delta over that window. On success it returns the probe's snapshot unchanged; on failure it returns a zero `Usage` and the probe's error wrapped with `sample host usage:`. The package logs nothing: the probe traces each sample at `TRACE`, and the API handler logs the failed requests.

## Boundaries

- **Configuration:** `sample_window` in [`[host_usage]`](../../../config-reference.md#host_usage), copied into `Config` by `cmd/heracles`. The panel's polling period, `host_usage_poll_interval` in `[ui]`, is read by the web client, not here.
- **Host resources:** none directly. The adapter behind the port reads `/proc/stat` and `/proc/meminfo`.

## Invariants and errors

- One call to `Sample` is one probe call: no caching, no retry.
- A failure never returns a partial snapshot, so an error cannot pass for an idle host.
- The probe's error stays in the chain, so a cancelled context is still recognisable with `errors.Is(err, context.Canceled)`.
- A non-positive window is refused by the probe; the configuration loader already rejects it at startup.

## Tests

T1 tests in `hostusage_test.go` drive the service with a fake `Prober`: the window and the snapshot passed through, a probe error and a cancelled context. The real sampling is tested in `backend/adapters/host`, and the API mapping in `backend/api`.
