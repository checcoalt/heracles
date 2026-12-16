# orchestration/events

## Purpose

`backend/orchestration/events` defines the runtime events of a scenario, the generic bus that fans values out to subscribers, and a `log/slog` logger that publishes its records as events. It sits in the orchestration layer and imports only the Go standard library. The orchestrator creates one bus per running scenario and wraps the scenario's logger with `NewEventLogger`, so that the session's lifecycle log calls also feed the scenario's event stream. The API layer turns each `Event` into its wire message. The management service reuses the bus, with another value type, to announce node-type changes. The package does no I/O and does not log.

The API reference is generated from the package's doc comments.

## Data model

```mermaid
classDiagram
    class Event {
        +Kind EventKind
        +Scenario string
        +Message string
        +Time Time
        +Level string
        +Component string
        +Attrs []Attr
    }
    class Attr {
        +Key string
        +Value string
    }
    class EventKind {
        <<enumeration>>
        EventInfo
        EventWarning
        EventError
        +String() string
    }
    class EventBus~T~ {
        -bufferSize int
        -subs map
        -closed bool
        +Subscribe() channel and unsubscribe
        +Publish(value T)
        +Close()
    }
    class eventHandler {
        -next Handler
        -publish func
        -bound []Attr
        -component string
        -group string
    }
    Event --> EventKind
    Event *-- Attr
    EventBus ..> Event : carries for scenarios
    eventHandler ..> EventKind : maps levels to
```

| Type | Role |
| :--- | :--- |
| `Event` | One entry of a scenario's event stream: severity, scenario id, bare message, time, and, for an event a log record produced, its level name, component and attributes. |
| `Attr` | One attribute of a logged event, its key qualified by its groups and its value rendered as text. |
| `EventKind` | The severity of an event: `info`, `warning` or `error`. |
| `EventBus[T]` | Fans each published value out to the current subscribers, each with its own bounded buffer. |
| `eventHandler` | The unexported `slog.Handler` behind `NewEventLogger`: it turns each record into an `Event`, publishes it, then hands the record to the wrapped handler. |

## Data flows

### Publish and subscribe

```mermaid
sequenceDiagram
    participant P as Publisher
    participant B as EventBus
    participant S1 as Subscriber with room
    participant S2 as Subscriber with a full buffer
    P->>B: Publish(value)
    B->>S1: value buffered
    B--xS2: value dropped
    Note over B: Close closes every channel
    S1->>B: unsubscribe
    B-->>S1: channel closed
```

`Publish` never blocks: a subscriber whose buffer is full misses the value, and the values already in its buffer stay there. A subscriber sees only values published after it subscribed; there is no replay. `Subscribe` returns a receive channel and an unsubscribe function, which closes the channel and may be called more than once. After `Close`, `Publish` does nothing and `Subscribe` returns a channel that is already closed. A buffer size of zero or less becomes one.

### Logging a record as an event

```mermaid
flowchart TD
    A["log call on the event logger"] --> B{"base handler enabled for the level?"}
    B -- no --> Z["dropped: nothing published, nothing written"]
    B -- yes --> C["collect: component, bound attributes, record attributes"]
    C --> D["publish an Event: kind and level name, message, component, attributes"]
    D --> E["base handler writes the record"]
```

The level decides the kind: `error` and above give `EventError`, `warn` and above `EventWarning`, everything else `EventInfo`. `Level` keeps the level's name: `TRACE` below debug, then `DEBUG`, `INFO`, `WARN`, `ERROR`. `Message` is the record's message alone; the attributes go to `Attrs`, in the order they were bound and logged. They follow the `slog` rules: values are resolved, so a `slog.LogValuer` shows its logged form; groups, from `WithGroup` or from a group attribute, become dotted keys such as `req.id`; empty attributes are dropped. The `scenario_id` attribute is left out, since the event carries the scenario already. A `component` attribute outside any group fills `Component` instead of `Attrs`, by the console handler's rule: the first bound component is the event's, a later bound one stays an ordinary attribute, and a record's own wins over the bound one. The base handler receives the record unchanged, and its error is what `Handle` returns.

The caller's `publish` sets the scenario. In the orchestrator it publishes the event on the scenario's bus; a build streams the same events on its own channel instead. The orchestrator binds `component=orchestration` over the event logger, so the scenario's own lines carry it in `Component`, and the console and `deploy.log` lines carry it once. Adapters and domain packages log through the logger the context carries, which is this one: their lines carry the same component, never a second one. `Emit` on a session without a logger publishes straight to the bus, with no level, component or attributes.

### On the wire, and what the GUI still lacks

`api.toProtoEvent` sends the structured fields as they are: the proto `Event` (`proto/heracles/v1/control.proto`) carries the bare `message`, `level` as the `EventLevel` enum (a name between two levels, such as `INFO+2`, maps to the lower one; an event with no level maps to `EVENT_LEVEL_UNSPECIFIED`), `component`, and `attrs` as an ordered list of `EventAttr` key and value pairs. The Python SDK quotes an event in its errors as the message followed by ` key=value` attributes. The GUI still shows only the message.

- **Phase 8 (GUI):** the deploy shell and `deploy.log` viewer render each event as `HH:MM:SS LEVEL [component] msg k=v`: the time from `time` in local `HH:MM:SS`, the level padded to five characters, the component in brackets and omitted when empty, then the attributes. Colours follow the console handler of [logging](../logging.md): the time gray, the level TRACE dim, DEBUG cyan, INFO green, WARN yellow, ERROR bold red, the component magenta; a message or value holding a space, a quote, an `=` or a control character is shown quoted, so no event can inject terminal escapes. An event with no level (a session without a logger) falls back to its kind.

## Boundaries

- **Callers:** `orchestration` (one `EventBus[Event]` per session, the event logger in `sessionLogging`, the `Event` and `EventKind` aliases of the control interface), `orchestration/session` (lifecycle and deploy-progress events through the logger, or straight on the bus when the session has no logger), `orchestration/management` (an `EventBus` of node-type change events), and `api`, which maps an `Event` onto the proto `Event`, structured fields included.
- **Configuration:** none read here. Callers size every bus with `event_buffer_size` from the [`[orchestration]` section](../../../config-reference.md#orchestration).
- **Host resources:** none.

## Invariants and errors

- `Publish` never blocks; a full subscriber loses the newest values, not the buffered ones.
- A channel is closed exactly once, by its unsubscribe function or by `Close`, whichever comes first.
- A record below the base handler's level is neither published nor written.
- `Handle` always publishes before delegating, and returns the base handler's error.
- No operation returns an error of its own.

## Tests

T1 unit tests in `eventbus_test.go` and `eventlog_test.go`, in the package directory: fan-out, drops and closing for the bus; event fields (level, component, attributes and their groups), level mapping, delegation and error propagation for the logger. The session and orchestrator tests exercise the package with its real callers.
