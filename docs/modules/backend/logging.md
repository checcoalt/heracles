# logging

## Purpose

`backend/logging` builds the backend's structured `log/slog` logger and provides the helpers every layer uses to scope it. It is a cross-cutting leaf: it imports only the Go standard library, so any backend package may import it. The composition root (`cmd/heracles`) builds the process-wide root logger from the [`[logging]` section](../../config-reference.md#logging) of `config.toml`. The orchestration layer wraps it once per deploy and build, so that what it logs is also that scenario's events. Adapters, domain, orchestration and the agent tag their lines with a component, read the caller's logger from the context, and log per-function `TRACE` lines. The `cmd/heracles` startup preflight also reuses the package's color codes and terminal check. The package writes to stdout and reads the `NO_COLOR` environment variable.


## Data model

```mermaid
classDiagram
    class Handler {
        <<interface>>
        +Enabled(ctx, level) bool
        +Handle(ctx, record) error
        +WithAttrs(attrs) Handler
        +WithGroup(name) Handler
    }
    class colorHandler {
        -opts HandlerOptions
        -w Writer
        -mu Mutex
        -attrs []Attr
    }
    class Logger {
        <<stdlib>>
    }
    class ctxKey {
        <<context key>>
    }
    Handler <|.. colorHandler
    Logger --> Handler
    ctxKey ..> Logger : carries
```

| Type | Role |
| :--- | :--- |
| `LevelTrace` | `slog.Level(-8)`, one tier below `DEBUG`: the level of per-function passage lines, printed as `TRACE`. |
| `colorHandler` | Console handler: one colorized line per record, with lower-trust text quoted. Bound attributes share the parent's writer and lock. |
| `ctxKey` | Unexported key under which `IntoContext` stores a logger and `FromContext` finds it. |
| `Color*` constants | The console palette's ANSI codes, shared by `colorHandler` and the `cmd/heracles` preflight, and equal to the palette variables of `scripts/utils.sh`. |
| `FormatBytes` | A number of bytes for a message, in the largest binary unit that keeps it at least 1 (`1.5 GiB`). |

## Data flows

### Building a logger

```mermaid
flowchart TD
    A["New(level, format, color)"] --> B{level known?}
    B -- no --> C[use info]
    B -- yes --> D[use level]
    C --> E["handler options - level, source at debug and below, TRACE name"]
    D --> E
    E --> F{"color, format not json, NO_COLOR unset?"}
    F -- yes --> G[colorHandler on stdout]
    F -- no --> H["Text or JSON handler on stdout"]
    G --> L[slog.Logger]
    H --> L
    L --> M{level was unknown?}
    M -- yes --> N[log a warning naming it]
```

`New` is called once, at startup, for the root logger. The orchestrator wraps it for each deploy and build ([events](orchestration/events.md#logging-a-record-as-an-event)), so that the records from `INFO` up are the scenario's events, whatever the console's level. `json` selects the JSON encoding; any other format is text.

### Scoping and tracing a call

```mermaid
sequenceDiagram
    participant S as orchestration session
    participant A as adapter
    participant L as logging
    participant H as handler
    S->>L: WithComponent and WithScenario on the session logger
    S->>L: IntoContext(ctx, sessionLogger)
    S->>A: operation(ctx)
    A->>L: Trace(ctx, adapterLogger, msg, args)
    L->>L: FromContext picks ctx logger, else adapterLogger, else slog.Default
    alt TRACE disabled
        L-->>A: return after one Enabled check
    else TRACE enabled
        L->>H: Handle(record with the caller's program counter)
    end
```

An adapter keeps its own default logger, built at startup, and passes it as the fallback. When a session has put its logger on the context, the adapter's lines go to the console as that session's and, from `INFO` up, to its events instead. `Trace` builds the record itself so that the source column names the caller, not `trace.go`. When `TRACE` is off, the call costs a single `Enabled` check, which matters on hot paths such as per-packet code.

### Rendering a console line

`colorHandler.Handle` writes `HH:MM:SS.mmm LEVEL [component] file:line func msg key=val ...`. The time is dim. The level is dim (`TRACE`), cyan (`DEBUG`), green (`INFO`), yellow (`WARN`) or red (`ERROR`), the colors of the matching tags in the [CLI output conventions](../../cli-output.md). The component sits in its own magenta column. The first bound `component` wins over later bound ones, and a `component` passed with the record wins over all of them. The source column appears only when source recording is on (levels `debug` and `trace`). The message, the component and every value (an `error` included) are rendered with `fmt.Sprint`. They are Go-quoted when they contain a space, a quote, `=`, a non-printable rune or invalid UTF-8, so text coming from a guest cannot drive the operator's terminal. Groups are not prefixed on the console.

## Boundaries

- **Configuration:** the caller passes the [`[logging]`](../../config-reference.md#logging) keys `level` and `format` to `New`; color follows standard output (`ColorsEnabled`). The package does not read `config.toml` itself, and it does not use `io_snapshot_interval` (that key goes to the node runner).
- **Environment:** a non-empty `NO_COLOR` disables color in `New` and in `ColorsEnabled`.
- **Host resources:** writes to the process's stdout. `ColorsEnabled` runs `Stat` on the writer it is given.
- **Level conventions:** which layer logs at which level is set out in the [CLI output conventions](../../cli-output.md).

## Invariants and errors

- `New` always returns a usable logger. An unknown level becomes `info`, and the logger's first line is a warning naming the level it rejected.
- `FromContext` never returns nil.
- With color on, stdout gets color only when `NO_COLOR` is unset and the format is not `json`.
- `slog.Logger` discards a write error.
- `ColorsEnabled` returns true only for an `*os.File` on a character device (a terminal, or a device such as `/dev/null`).
- A second `WithComponent` on the same chain adds a second `component` attribute rather than replacing the first.

## Tests

T1 tests sit next to the sources (`backend/logging/*_test.go`) and cover every function: level filtering, format and color selection, exact console lines, quoting, the source column and the context lookup order. `TestPaletteMatchesShellHelpers` reads `scripts/utils.sh` and checks that its palette holds the same codes as the `Color*` constants. The package touches no host state beyond stdout, so it has no T2 to T4 tests of its own. Its callers' tests exercise it with real writers.
