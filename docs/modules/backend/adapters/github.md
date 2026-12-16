# adapters/github

## Purpose

`backend/adapters/github` is the backend's HTTP client of GitHub. It sits in the adapters layer and
holds no domain logic: it runs the device flow of a GitHub App (device code, polling, token refresh,
authenticated user), reads repositories, recursive trees and pull requests over the REST API, opens pull
requests, and builds the guarded `http.Client` that Git traffic uses. `domain/github` re-exports its
types and errors and defines the ports the `Client` implements; `orchestration/githubauth` drives the
device flow, `orchestration/vcs` the repository and pull request calls, and `adapters/gitstore` sends
fetches and pushes through the Git client. `cmd/heracles` constructs both clients. Besides the standard
library it imports only [`backend/logging`](../logging.md).

Every endpoint is a constant: callers pass owner, repository and branch names, which are validated and
path-escaped, never a URL. Credentials reach only `github.com` and `api.github.com`, over verified
TLS 1.2 or later, and no redirect is ever followed.

## Data model

```mermaid
classDiagram
    class Client {
        +RequestDeviceCode(ctx) DeviceAuthorization
        +PollAccessToken(ctx, deviceCode) Token
        +RefreshAccessToken(ctx, refreshToken) Token
        +AuthenticatedUser(ctx, token) User
        +GetRepository(ctx, token, owner, name) Repository
        +GetTree(ctx, token, owner, name, branch, maxBytes) Tree
        +ListPullRequests(ctx, token, owner, name, q, limits) PullRequestList
        +CreatePullRequest(ctx, token, owner, name, req, limits) PullRequest
    }
    class Options {
        +ClientID
        +RequestTimeout
        +MaxResponseBytes
        +UseEnvironmentProxy
    }
    class gitHostGuard {
        +RoundTrip(req) Response
    }
    class DeviceAuthorization {
        +DeviceCode
        +UserCode
        +ExpiresIn
        +Interval
    }
    class Token {
        +AccessToken
        +RefreshToken
        +ExpiresIn
        +RefreshTokenExpiresIn
    }
    class RepositoryRef {
        +ID
        +Owner
        +Name
    }
    class Repository {
        +DefaultBranch
        +Fork
        +CanPull
        +CanPush
    }
    class PullRequest {
        +Number
        +State
        +Merged
        +HTMLURL
    }
    class PullRequestRef {
        +Branch
        +SHA
    }
    class PullRequestLimits {
        +PageSize
        +MaxPages
        +MaxBytes
        +MaxMessageBytes
    }
    Options ..> Client : New
    Client ..> DeviceAuthorization
    Client ..> Token
    Client ..> Repository
    Client ..> PullRequest
    Client ..> PullRequestLimits
    Repository *-- RepositoryRef : identity
    Repository o-- RepositoryRef : Parent, Source
    PullRequest *-- PullRequestRef : Head, Base
    PullRequestRef o-- RepositoryRef
```

| Type | Role |
| :--- | :--- |
| `Client` | Device flow, user, repository, tree and pull request calls; built by `New` from `Options`. |
| `DeviceAuthorization`, `Token`, `User` | A started device flow, an access token with its optional refresh token and expiries, the authenticated user's public identity. |
| `Repository`, `RepositoryRef` | A repository's identity with its stable numeric id, its fork network, its state, and the user's pull and push permissions. |
| `Tree`, `TreeEntry` | A branch's recursive tree listing, and whether GitHub truncated it. |
| `PullRequest`, `PullRequestRef`, `PullRequestList` | A validated pull request, its head and base sides, and one listing with its truncation flag. |
| `PullRequestQuery`, `NewPullRequest`, `PullRequestLimits` | What a listing selects, what a creation sends, and the page and byte bounds of both. |
| `SlowDownError`, `RateLimitError`, `OAuthError`, `ValidationError` | Typed errors that carry a value: a new polling interval, a wait, an uninterpreted OAuth code, GitHub's 422 reasons. |
| `gitHostGuard` | The `http.RoundTripper` of the Git client: it refuses every request that is not HTTPS to `github.com`. |

Every response is decoded into pointer fields and validated before a value is returned: logins,
repository names, branch names, commit SHAs and opaque tokens must match their expected shape, durations
must fit a `time.Duration`, and titles and display names are reduced to printable characters. Web
addresses are derived from validated values (`ProfileURL` from the login, a pull request's `HTMLURL`
from its base repository and number), not copied from the response.

## Data flows

### Device flow

```mermaid
sequenceDiagram
    participant A as orchestration/githubauth
    participant C as Client
    participant G as GitHub
    A->>C: RequestDeviceCode
    C->>G: "POST github.com/login/device/code"
    G-->>C: device code, user code, verification URI
    C-->>A: DeviceAuthorization
    loop every Interval
        A->>C: PollAccessToken
        C->>G: "POST github.com/login/oauth/access_token"
        G-->>C: token or OAuth error
        C-->>A: "Token, ErrAuthorizationPending or SlowDownError"
    end
    A->>C: AuthenticatedUser
    C->>G: "GET api.github.com/user"
    C-->>A: User
```

The client asks once per call; the polling loop, its interval and its retries belong to
`orchestration/githubauth`. A device code response naming any verification page other than
`VerificationURI` is refused. OAuth error codes map to sentinel errors (`ErrAuthorizationPending`,
`ErrExpiredToken`, `ErrAccessDenied`, `ErrBadRefreshToken` and others); an unknown code becomes an
`*OAuthError`, and GitHub's error description is never decoded. `RefreshAccessToken` follows the same
path with the refresh grant.

### REST call and outcome classification

```mermaid
flowchart TD
    V["validate names and limits"] -->|invalid| E0["typed error, nothing sent"]
    V --> S["send with the bearer token"]
    S -->|"no connection obtained"| NS["ErrUnavailable and ErrNotSent"]
    S -->|"failed after a write was sent"| OU["ErrOutcomeUnknown"]
    S -->|"failed otherwise"| UN["ErrUnavailable"]
    S -->|"3xx"| MV["ErrInvalidResponse and ErrMoved"]
    S --> R{status}
    R -->|"429, or 403 with rate-limit headers"| RL["RateLimitError"]
    R -->|expected| B["read the body within the limit and decode it"]
    R -->|"401, 403, 404, 422"| T["ErrUnauthorized, ErrForbidden, ErrNotFound, ValidationError"]
    R -->|"5xx"| SE["ErrUnavailable, or ErrOutcomeUnknown for a write"]
```

Every REST call goes through one path. Reads (`GetRepository`, `GetTree`, `ListPullRequests`,
`AuthenticatedUser`) treat a server error as `ErrUnavailable`. `CreatePullRequest` is a write: once the
request was written in full, a lost answer, a server error, an unexpected 2xx, or an unreadable or invalid
201 becomes `ErrOutcomeUnknown`, because the pull request may exist. A rate limit carries its wait, taken
from `Retry-After`, from `X-RateLimit-Reset` when no requests remain, or else GitHub's prescribed minute.
A cancelled context returns the context's own error.

### Pull request listing

`ListPullRequests` asks for every state of one head and base pair and follows the `Link: rel="next"`
pages up to `MaxPages`, setting `Truncated` when GitHub announced more. A next link is followed only when
it is HTTPS to `api.github.com`, without userinfo, on the same listing path or on GitHub's
`/repositories/{id}/pulls` form; any other link is `ErrInvalidResponse`. A failure on any page fails the
whole listing.

### Git client

`NewGitHTTPClient` returns the client `adapters/gitstore` uses for fetch and push. Its transport is
wrapped by `gitHostGuard`, which closes the request body and returns `ErrGitHostRefused` before anything
is sent when the scheme is not HTTPS, the host is not exactly `github.com`, or the URL carries userinfo.
A redirect is refused with `ErrMoved`. `GitURL` builds the one Git URL shape the backend uses.

## Boundaries

- **Configuration.** The package reads no configuration itself. `cmd/heracles` fills `Options` from
  `github.client_id`, `github.request_timeout`, `github.max_response_bytes` and
  `github.use_environment_proxy`, and the Git client's response-header timeout from
  `github.remote_operation_timeout`; `orchestration/vcs` passes `github.listing_max_bytes` to `GetTree`
  and builds `PullRequestLimits` from the `pull_request_*` keys and `remote_message_max_bytes`. See
  [`[github]`](../../../config-reference.md#github).
- **Network.** HTTPS to `github.com` and `api.github.com` only, with Go's default transport settings and
  TLS 1.2 as the floor. The environment's proxy is used only when `use_environment_proxy` is set.
- **Logging.** Each call is traced at `TRACE`; a transport failure, an uncertain write, a refused Git
  request and a truncated listing are logged at `DEBUG`. Records go to the logger the context carries
  (the API request's, or the GitHub authorization's background logger), else to `slog.Default` (see
  [logging](../logging.md)). Tokens, device codes, the client ID and response bodies are never logged.

## Invariants and errors

- A credential is sent only in a header or a form body, never in a URL, and only to the two GitHub hosts.
- Names, branches and limits are validated before any request; a refusal (`ErrInvalidRepositoryName`,
  `ErrInvalidBranchName`, invalid limits) sends nothing.
- At most the configured number of bytes is read from a response; a longer one is `ErrInvalidResponse`.
- Error messages never carry a token, a device code, the client ID, or GitHub's own error text; only
  `ValidationError` keeps GitHub's reasons, reduced to printable ASCII within `MaxMessageBytes`.
- A failure caused by GitHub's answer or by the transport matches a sentinel with `errors.Is` or a typed
  error with `errors.As`; the transient ones are `ErrUnavailable` and `*RateLimitError`, and `ErrNotSent`
  marks a request GitHub never received.

## Tests

T1 and T2 tests in the package run the real client over fake transports (`fakeTransport`, `net.Pipe`
connections, an `httptest` TLS server for the certificate refusal); no test reaches GitHub. They cover
every status and OAuth outcome, response validation, limits, redirects, pagination links, the Git host
guard, and the certain or uncertain outcome of a write.
