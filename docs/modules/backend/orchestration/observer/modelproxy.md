# observer/modelproxy

## Purpose

`backend/orchestration/observer/modelproxy` records the model calls of `actor` nodes. Heracles ships no attacker or defender agents: an experimenter runs their own agent in an `actor` node, and that agent calls this OpenAI-compatible reverse proxy instead of a model provider. The proxy authenticates the actor by an identity token, writes the request it sends and the response bytes it relays into the open observer run of the actor's scenario, and forwards the call to the active provider of the chain the actor declares in the scenario, with that provider's key and model. Providers are external to Heracles, one or more per actor, tried in order. The package sits in the orchestration layer. The orchestrator owns its `Registry`, the deployment issues and revokes tokens through it, and the composition root (`cmd/heracles`) serves the `Proxy` on its own listener. The recorded calls are read back as files of the run; the web interface shows them as a conversation. It writes through [`observer`](../observer.md) runs and imports [`schema`](../../schema.md) for `ModelProvider` and [`logging`](../../logging.md).

## Data model

```mermaid
classDiagram
    class Registry {
        Issue(scenario, node, providers) token
        Revoke(scenario)
    }
    class route {
        caller Caller
        upstreams []upstream
        active int
        failures int
        current()
        report(index, outcome, threshold)
    }
    class upstream {
        ModelProvider
        base URL
    }
    class Proxy {
        cfg Config
        ServeHTTP(w, r)
    }
    class recorder {
        open(caller, provider, method, uri) exchange
    }
    class exchange {
        meta record
        broken bool
        cut bool
        teeResponse(status, type, body)
        endRelay(actorLeft) outcome
        close()
    }
    Registry "1" o-- "*" route : token
    route "1" *-- "1..*" upstream
    Proxy --> Registry : authenticates
    Proxy --> recorder
    recorder ..> exchange : opens
```

| Type | Role |
| :--- | :--- |
| `Caller` | The scenario id and node name of an actor; both are single path elements, since they name record directories. |
| `Registry` | Maps each 256-bit random token to its route; one live token per caller. |
| `route` | A caller's provider chain and its failover state: the active provider and its consecutive failures. It only moves forward. |
| `Proxy` | The `http.Handler` that authenticates, records and forwards. |
| `exchange` | One call being recorded: its index `record`, its two body files, whether a record write failed, and whether its response was cut. |

A run stores, under `model/<node>/`, an append-only `exchanges.jsonl` index (one line per finished exchange: id, provider, method, URI, times, status, content type, byte counts, first error) and the bodies `<id>.request` and `<id>.response`. Ids start with the UTC start time, so they sort in arrival order. Files are created with mode `0600`, directories `0750`. The request is stored as it goes upstream, with the provider's model set and so encoded again, before it is sent; the response byte for byte as it comes back.

## Data flows

### A model call

```mermaid
sequenceDiagram
    participant A as actor node
    participant P as Proxy
    participant R as Registry
    participant E as exchange
    participant U as provider
    A->>P: POST /chat/completions, Bearer token
    P->>R: route of token
    alt unknown token, path outside the allowlist, too many calls, body too large
        P-->>A: 401, 404, 503 or 413, nothing recorded
    end
    P->>E: open record in the scenario's run
    alt no open run, files not creatable
        P-->>A: 500, nothing forwarded
    end
    P->>P: write the request, model set, to the request file
    P->>U: request with the provider's key and model
    U-->>P: status and body
    P->>R: count an error status toward failover
    P-->>A: body, teed to the response file chunk by chunk
    P->>R: count a success, or a body the provider cut
    P->>E: close: index line
```

After authentication the call must fit the bounds on calls in flight: at most 8 per caller and 32 in total. A call past either is refused with 503 and `Retry-After: 1`, before it is read, recorded or forwarded; it is not queued, because a slot can stay held for a whole stream, and OpenAI-compatible clients retry 503. With the default `max_request_bytes` of 8 MiB, the request bodies held in memory stay under 256 MiB. The proxy reads the request body whole (up to `max_request_bytes`) and replaces its top-level `model` with the active provider's. The record is opened before anything goes upstream, and every byte is written to the record before it is relayed: a byte that cannot be recorded (a full disk, another write failure) is not relayed, and the call fails. The request path maps one to one onto the provider's base URL (`/chat/completions` reaches `<base>/chat/completions`). The answer is asked for uncompressed (`Accept-Encoding: identity`), so the recorded body reads as it is. The identity token is removed and the provider's key, if any, sent as a bearer token; the reverse proxy does not follow redirects, so the key goes only to the base URL's host. A streamed (SSE) response is flushed to the actor as each chunk arrives.

### Failover

```mermaid
flowchart TD
    S[upstream outcome] --> K{kind}
    K -->|"401, 402, 403, 429, 5xx, transport error, body cut by the provider"| F[failures + 1]
    K -->|"other 4xx, call cancelled by the actor"| N[no change]
    K -->|"2xx, 3xx, relayed whole or until the actor left"| Z[failures = 0]
    F --> T{"failures >= failover_errors and a next provider exists"}
    T -->|yes| M[move to the next provider, failures = 0]
    T -->|no| X[stay]
```

Only the active provider's outcomes count: a reply from a provider already left behind is ignored. The last provider of a chain is never left. An error status counts as soon as it arrives, any other once its body has been relayed. An answer its actor leaves before the end is a success, recorded without an error, since clients close a stream at its last event. A call its actor gives up before the reply says nothing of the provider, even when the actor gave up because the provider was slow: it is recorded as failed and does not count. A call whose record broke while it was relayed is the proxy's failure, not the provider's: it is answered 500, or cut when the answer has begun, and does not count. A deploy, which issues a new token, and a node's reset, which keeps the one it has, start again from the first provider.

## Boundaries

```mermaid
flowchart LR
    subgraph guest["scenario network"]
        A[actor node]
    end
    subgraph orch["orchestration"]
        O[Orchestrator] --> Reg[Registry]
        P[Proxy] --> Reg
        P --> Run["observer.Run"]
    end
    subgraph dom["domain"]
        D["deployment"] -->|"Issue, Revoke"| Reg
    end
    A -->|"OPENAI_BASE_URL, OPENAI_API_KEY"| P
    P --> Prov["external providers"]
```

- **Config:** `[observer.model_proxy]` in the [configuration reference](../../../../config-reference.md). The package reads `allowed_paths`, `failover_errors` and `max_request_bytes` (through `Config`); `listen` and the timeouts are applied by the composition root's server.
- **Wiring:** [`domain/deployment`](../../domain/deployment.md) puts each actor's token into its environment (`OPENAI_API_KEY`, with `OPENAI_BASE_URL` pointing at the proxy on the scenario's gateway), restricts the actor's egress to the proxy's port, and revokes the scenario's tokens at teardown.
- **Host resources:** the listening socket (served by `cmd/heracles`), outbound HTTP(S) connections to the providers from the host's network (`localhost` included), and files under the run directory.

## Invariants and errors

- Provider keys leave the proxy only in the `Authorization` header sent to their own provider: the actor holds only its identity token, and the proxy writes no key into a record, a log line or an error. A provider's own reply is recorded and relayed as it is.
- No byte is forwarded or relayed unrecorded; a call that cannot be recorded is refused (500), and the run's notes say so once.
- A full disk leaves the record readable: a request that does not fit leaves no file, a response ends with the last bytes relayed and its index line says what cut it, and an index line that does not fit is taken away and noted in the run.
- A caller name that is not a single path element, an empty chain, or a base URL that `schema.ModelProvider.CheckBaseURL` refuses is refused at `Issue`. A base URL must be https, or http to a loopback host; a provider with `allow_insecure_http` may use plain http to any host (a model server on the LAN), and its key and calls then travel in clear on that network. Scenario validation applies the same rule, so such a scenario is refused when it is read; the GUI's Model providers dialog applies it too and sets the opt-in per provider.
- A response has no size limit: the proxy streams it and holds no copy.
- Errors are answered with a status: 401 unknown token, 404 path not allowed, 503 too many calls in flight, 413 body too large or unreadable, 500 not recordable, 502 provider unreachable; a provider's own status is relayed as is.

## Tests

T1 tests sit next to each file (`identity_test.go`, `route_test.go`, `record_test.go`): table tests of the registry's refusals, the failover state machine and record failures. `proxy_test.go` drives the `Proxy` over `httptest` servers (T2), including a T3 round trip where a client of the OpenAI `/chat/completions` dialect streams a completion through the proxy and receives the upstream's stream byte for byte.
