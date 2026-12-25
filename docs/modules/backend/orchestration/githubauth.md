# orchestration/githubauth

## Purpose

`backend/orchestration/githubauth` owns the GitHub authorization of each browser session. It holds the sessions, runs the device flow of the configured GitHub App, keeps the resulting credentials and refreshes them, and hands remote operations a `Grant` that yields a valid access token. It sits in the orchestration layer. The `api` layer calls it with the session cookie and CSRF header it received (`GitHubHandler`, and the version-control handler through `Authorize`). `cmd/heracles` builds it and shuts it down. It reaches GitHub only through the `Provider` interface of [`domain/github`](../domain/github.md), which [`adapters/github`](../adapters/github.md) implements. Credentials live only in this package's memory: no method returns a token, nothing is written to disk, and a backend restart needs a new authorization.


## Data model

```mermaid
classDiagram
    class Service {
        -settings Settings
        -provider Provider
        -clock Clock
        -sessions map
        -retired map
        +OpenSession(cookies) Opened
        +StartAuthorization(cookies, csrf) Started
        +CancelAuthorization(cookies, csrf) Snapshot
        +Logout(cookies, csrf) Snapshot
        +Authorize(cookies, csrf, requireCSRF) Grant
        +Shutdown(ctx) error
    }
    class session {
        -cookie string
        -csrf string
        -lifetimeEnd Time
        -phase phase
        -attempt attempt
    }
    class phase {
        <<interface>>
        status() AuthStatus
    }
    class authorizedPhase {
        -creds Credentials
        -credVer uint64
        -account Account
        -refresh refreshOp
    }
    class attempt {
        -id string
        -status AttemptStatus
        -userCode string
        -expiresAt Time
    }
    class Grant {
        -phase authorizedPhase
        -credVer uint64
        +Context() Context
        +Token(ctx) string
        +Rejected(ctx) string
        +Err() error
        +Login() string
    }
    Service "1" o-- "*" session
    session --> phase
    phase <|.. unauthenticatedPhase
    phase <|.. authorizingPhase
    phase <|.. authorizedPhase
    phase <|.. reauthPhase
    session --> attempt
    Grant --> session
```

| Type | Role |
| :--- | :--- |
| `Service` | Owns every session and the attempt and refresh workers. |
| `session` | One browser session: its cookie, a CSRF token, one `phase` and the last `attempt`. |
| `phase` | The authorization state as a sum type: unauthenticated, authorizing (the `attempt` runs), authorized (credentials and account), or re-authorization required. An `authorizedPhase` is one login: whoever acts for it holds it, and stops once the session holds another. |
| `attempt` | One device-flow attempt, in progress or ended. The device code stays in its worker; the user code is part of every snapshot. |
| `refreshOp` | The one token refresh in flight for an authorization, shared by every caller that needs it. |
| `Grant` | One remote operation's hold on one authorization of a session. |
| `Snapshot`, `Attempt`, `Account`, `Integration` | The public views the API layer converts. They carry status, public account data and poll intervals, never a token or device code. |
| `Settings` | Limits and intervals derived from `[github]` by `SettingsFrom`. |
| `Clock`, `Timer`, `SystemClock` | The time source; tests inject the hand-driven clock of `githubauthtest`. |

## Data flows

### Device-flow authorization

```mermaid
sequenceDiagram
    participant API as api GitHubHandler
    participant S as Service
    participant W as attempt worker
    participant P as Provider
    API->>S: StartAuthorization(cookie, csrf)
    S->>S: new attempt, rotate cookie and CSRF
    S->>W: start
    S-->>API: Started with the session and its new cookie
    W->>P: RequestDeviceCode
    P-->>W: device code, user code
    W->>S: publishCode
    loop every interval until done or expired
        W->>P: PollAccessToken(device code)
    end
    W->>P: AuthenticatedUser(access token)
    W->>S: publishAuthorized
```

`StartAuthorization` starts an attempt or joins the one in progress, and in both cases rotates the session's cookie and CSRF token. The old cookie is answered with `ErrSessionRotated` for the rotation grace. It does not wait for GitHub: the attempt is requesting its code until the user code, or the failure of the request, shows in the snapshots that follow, and it can be cancelled from the start. The worker polls at GitHub's interval: it slows down on `slow_down`, waits out rate limits, and retries transient failures up to `retry_limit`. A failed device-code request ends the attempt without a retry. After a token arrives, the worker reads the user's identity and only then makes the session authorized. While an account is being connected again, the snapshots keep showing it. A logout forgets the last attempt. A result reaches the session only if its attempt is still the session's current one, so a response that arrives after a cancel, logout or new attempt is dropped.

### Access tokens and refresh

```mermaid
flowchart TD
    A["Grant.Token"] --> B{"expires within refresh_margin, or refused with a 401?"}
    B -- no --> T["use current token"]
    B -- yes --> C{"refresh token usable, and no rate limit in force?"}
    C -- yes --> F["join or start the authorization's one refresh"]
    F --> G{"outcome"}
    G -- success --> N["replace both tokens, use the new one"]
    G -- "rejected or malformed" --> R["re-authorization required"]
    G -- "transient" --> K["keep the pair, wait out a rate limit"]
    K --> D{"token refused or expired?"}
    C -- no --> D
    D -- no --> T
    D -- "yes, no refresh token" --> R
    D -- "yes, otherwise" --> E["the refresh's error, or RateLimitedError"]
```

At most one refresh runs per authorization. Concurrent callers wait for the same outcome, each only as long as its own context allows. A refresh ahead of the expiry is a precaution: when it fails, the token serves while it lasts. A failure that says nothing of the credentials never drops them, however often it repeats; a pair GitHub had consumed is rejected at the next refresh. A 401 is handled once: `Grant.Rejected` forces one refresh, unless another call has already replaced the credentials, and a second 401 drops the credentials.

### Grants

`Authorize` binds a remote operation to the session's current authorization. The grant's `Context` ends with that authorization: logout, a required re-authorization, session expiry or shutdown. Its tokens are refused once a later login of the same session has replaced the authorization. A grant never leaves the backend; the remote operations of `orchestration/vcs` consume it through their `RemoteAuthorization` interface.

### Session lifecycle

`OpenSession` resumes the session the cookie names or creates a new one. It never adopts a value the client chose. Sessions end on idle timeout, on maximum lifetime (restarted by each rotation), on eviction or on shutdown. Each session has one timer, which enforces both limits: it ends the session at its deadline, or re-arms itself when the session was used or renewed since. When the table is full, the least recently used session that is neither authorizing nor authorized is evicted. Ending a session cancels its context, and with it the session's attempt, refresh and grants.

## Boundaries

- **Configuration:** `SettingsFrom` reads the [`[github]`](../../../config-reference.md#github) section (`enabled`, `app_slug`, `request_timeout`, `retry_limit`, `retry_backoff`, `refresh_margin`, `session_idle_timeout`, `session_max_lifetime`, `max_sessions`, `session_poll_interval`, `attempt_poll_interval`). The integration is ready only when `enabled` is true and [`config`](../config.md)'s `GitHubExposureProblems` reports nothing: a loopback `api.address`, loopback `api.allowed_origins` and a matching `api.cors_origin`. Otherwise `OpenSession` reports the integration's state and creates no session, every other session operation fails with `ErrIntegrationDisabled` or `ErrInsecureConfiguration`, and the provider is never called.
- **Host resources:** none. All state is in memory; the only outside contact is GitHub, through the provider.
- **Logging:** the service's root context carries its component logger, so the provider calls made by the attempt and refresh workers log through it ([`logging`](../logging.md)). The API handler logs a start, a cancellation and a logout. The attempt's worker, which no request drives, logs its own outcome at INFO, or at WARN when the device-code request fails. Lost credentials are logged at WARN, other decisions at DEBUG. No line carries a token, device code, user code, cookie or CSRF token.

## Invariants and errors

- Credentials and device codes never leave the package. A `Snapshot` shows the attempt with its user code to whoever holds the session. The origin policy of [`api`](../api.md), in force whenever sessions exist, refuses the calls of other origins' pages.
- The origin policy does not stop a planted cookie: cookies ignore ports, so a page on another port of the host can put into the browser a session whose attempt someone else started. What protects the user is the rotation: `StartAuthorization` renews the cookie and CSRF token also when it joins an attempt, and the old cookie gets `ErrSessionRotated` for the grace and is unknown afterwards, so the authorization lands on a session the planter cannot reach. The service cannot enforce the join, because every snapshot carries the code: the web interface always calls `StartAuthorization` when its dialog opens, and shows the code only of the attempt that call returned. A code read any other way has no such protection.
- The cookie is 256 random bits. The CSRF token is 256 random bits and is compared in constant time. Every state-changing operation requires the CSRF token.
- Lock order: the service lock is taken before a session's lock, and neither is held across a provider call or a wait.
- A refresh replaces both tokens at once; only a rejection or a malformed answer drops them.
- An outcome of the authorization of one login never touches the next one's.
- Refusals are sentinel errors (`ErrSessionRequired`, `ErrCSRFInvalid`, `ErrReauthorizationRequired`, `*RateLimitedError`, and others) without provider text; the API layer maps each to a Connect code.
- `Shutdown` ends every session and waits for the workers within its context, reporting the context's error if they do not stop.

## Tests

T2 tests in `service_test.go`, `credentials_test.go` and `grant_test.go` drive a real `Service` over the hand-advanced `githubauthtest.Clock` and the scripted `githubauthtest.Provider`, and run under `-race`. `clock_test.go` covers `SystemClock`. The api and `cmd/heracles` tests reuse `githubauthtest` for the T3 wire tests.
