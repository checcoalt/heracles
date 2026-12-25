# orchestration/events

## Purpose

`backend/orchestration/events` defines the events a deploy or a build tells, the bus that keeps them for whoever follows, the file format of the deploy log, and a `log/slog` logger that publishes its records as events. It sits in the orchestration layer and imports only the Go standard library. The orchestrator makes one bus per deploy and one per build, and wraps the scenario's logger with `NewEventLogger`, so that everything the session and the domain log at `INFO` or above is an event. The API layer turns each `Event` into its wire message. The package opens no file and does not log.

## Data model

```mermaid
classDiagram
    class Event {
        +Time Time
        +Level slog.Level
        +Component string
        +Message string
        +Attrs []Attr
    }
    class Attr {
        +Key string
        +Value string
    }
    class EventBus {
        -log WriteCloser
        -events []Event
        -closed bool
        +Publish(e) error
        +Follow(ctx, from, until) channel
        +Len() int
        +Close() error
    }
    class eventHandler {
        -next Handler
        -publish func
        -bound []Attr
        -component string
        -group string
    }
    Event *-- Attr
    EventBus o-- "0..*" Event : keeps, in order
    eventHandler ..> Event : makes
```

| Type | Role |
| :--- | :--- |
| `Event` | One entry: its time, level (`INFO`, `WARN` or `ERROR`, or one between), component, bare message and attributes. |
| `Attr` | One attribute, its key qualified by its groups and its value rendered as text. |
| `EventBus` | The events of one deploy or build, in memory and, for a deploy, in its log. |
| `eventHandler` | The unexported `slog.Handler` behind `NewEventLogger`: it publishes each record of level `INFO` or above, then hands the record to the wrapped handler if that one takes its level. |

## Data flows

### Publish and follow

```mermaid
sequenceDiagram
    participant P as publisher
    participant B as EventBus
    participant L as deploy log
    participant F1 as follower from 0
    participant F2 as follower that comes later
    P->>B: Publish(e1)
    B->>L: one line of JSON
    B->>F1: e1
    P->>B: Publish(e2)
    B->>L: one line of JSON
    F2->>B: Follow(ctx, 0, nil)
    B->>F2: e1, e2
    B->>F1: e2
    P->>B: Close()
    B-->>F1: channel closed
    B-->>F2: channel closed
```

The bus is a list that only grows: `Follow` reads it from an index on, first what is there, then what comes, at its own pace. A follower therefore never misses an event, however slow it is, and the publisher never waits for one. `until` ends a stream early without losing anything: the events published before it closed are still delivered. `Len` is the index of the next event, for a follower that wants only what happens from there on. The events of a deploy stay in memory until its scenario has stopped and its last follower has ended; the bus sets no limit, so what is logged at `INFO` or above must not grow with what a node sends: a source a node can trigger at will, such as a request the signal bus refuses, warns once.

### Logging a record as an event

```mermaid
flowchart TD
    A["log call on the event logger"] --> B{"INFO or above?"}
    B -- yes --> C["collect: component, bound attributes, record attributes"]
    C --> D["publish an Event"]
    B -- no --> E
    D --> E{"wrapped handler takes the level?"}
    E -- yes --> F["wrapped handler writes the record"]
    E -- no --> Z["nothing more"]
```

What is published does not depend on the console's level. `Message` is the record's message alone; the attributes go to `Attrs`, in the order they were bound and logged. They follow the `slog` rules: values are resolved, so a `slog.LogValuer` shows its logged form; groups, from `WithGroup` or from a group attribute, become dotted keys such as `req.id`; empty attributes are dropped. The `scenario_id` attribute is left out, since a bus belongs to one scenario. A `component` attribute outside any group fills `Component` instead of `Attrs`, by the console handler's rule: the first bound component is the event's, a later bound one stays an ordinary attribute, and a record's own wins over the bound one. The text of the message and of the values is made valid UTF-8, as every stream needs. The wrapped handler receives the record unchanged.

The orchestrator binds `component=orchestration` over the event logger, so the scenario's own lines carry it in `Component`, and the console's carry it once. Adapters and domain packages log through the logger the context carries, which is this one: their lines carry the same component, never a second one.

### The deploy log

A bus made with a log writes each event to it as one line of JSON, as it is published:

```json
{"time":"2026-12-25T21:06:17.398048687+01:00","level":"INFO","component":"orchestration","message":"node plc1 started"}
```

`attrs`, a list of `key` and `value` pairs in order, is there when the event has attributes. `ReadLog` gives the events back, equal to the ones followed. It leaves out a last line that has no end yet, which is being written or was cut short by a crash; any other line that is no event is an error naming the line. The first write that fails is returned by `Publish`, which gives the log up: the followers go on getting every event.

### On the wire

`api.toProtoEvent` sends the fields as they are (`Event` in `proto/heracles/v1/control.proto`), `level` as `EVENT_LEVEL_INFO`, `EVENT_LEVEL_WARN` or `EVENT_LEVEL_ERROR`; one between two counts as the lower. The Build, Deploy, Destroy and Events streams and the download of the deploy log carry the same message, so the editor's Deploy tab and the Deploy log drawer show the same lines.

The interface renders an event as `HH:MM:SS.mmm LEVEL [component] msg k=v`: the time in the browser's zone, the level padded to five characters, the component in brackets and omitted when empty, then the attributes. A message or value holding a space, a quote, an `=` or a control character is shown quoted, so no event can inject terminal escapes into a copied or downloaded log.

## Boundaries

- **Callers:** `orchestration` (the buses, the event logger, the deploy log), `orchestration/registry` (the bus of a running scenario) and `api`, which maps an `Event` onto the wire's.
- **Configuration:** none.
- **Host resources:** none; the caller opens the log file and hands it over.

## Invariants and errors

- A follower gets every event from the index it asked for to the end, in order, or up to the moment its context ends or `until` closes.
- `Publish` never waits for a follower. After `Close` it does nothing.
- `Close` closes the log once, returns its failure, and ends every follower once it has read what is there; a second call does nothing.
- A record below `INFO` is never published.
- `Handle` publishes before delegating, and returns the errors of both.

## Tests

T1 unit tests in `eventbus_test.go` and `eventlog_test.go`, in the package directory: replay, slow and late followers, `until`, a log that fails, reading back a log; event fields (level, component, attributes and their groups), levels, delegation and error propagation for the logger. The session and orchestrator tests exercise the package with its real callers.
