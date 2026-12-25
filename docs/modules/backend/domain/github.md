# domain/github

## Purpose

`backend/domain/github` is the domain's view of GitHub. It declares the two ports that [adapters/github](../adapters/github.md) implements, `Provider` (the device flow of a GitHub App) and `Repositories` (repositories, trees and pull requests), re-exports the types, constants and errors that cross them, and holds the rules that need no client: credential expiry, device-flow polling, which failures are transient, and which refusal of a push is a branch protection. It sits in the domain layer and is pure: it performs no I/O, keeps no state and does not log (its callers log, see [logging](../logging.md)). Its callers are `orchestration/githubauth` (authorization and credential refresh) and `orchestration/vcs` (remote repositories, push and pull requests); `cmd/heracles` injects the adapter's client into both. The only Heracles package it imports is `adapters/github`.


## Data model

```mermaid
classDiagram
    class Provider {
        <<interface>>
        +RequestDeviceCode(ctx) DeviceAuthorization
        +PollAccessToken(ctx, deviceCode) Token
        +RefreshAccessToken(ctx, refreshToken) Token
        +AuthenticatedUser(ctx, accessToken) User
    }
    class Repositories {
        <<interface>>
        +GetRepository(ctx, token, owner, name) Repository
        +GetTree(ctx, token, owner, name, branch) Tree
        +OpenPullRequests(ctx, token, owner, name, q) PullRequest[]
        +CreatePullRequest(ctx, token, owner, name, req) PullRequest
    }
    class Token {
        +string AccessToken
        +string RefreshToken
        +Duration ExpiresIn
        +Duration RefreshTokenExpiresIn
    }
    class Credentials {
        +string AccessToken
        +string RefreshToken
        +Time AccessExpiresAt
        +Time RefreshExpiresAt
        +AccessExpired(now) bool
        +NeedsRefresh(now, margin) bool
        +CanRefresh(now) bool
    }
    class Repository {
        +RepositoryRef
        +string DefaultBranch
    }
    class PullRequest {
        +int Number
        +string HTMLURL
        +int64 HeadRepositoryID
    }
    class Client {
        <<external>>
    }
    Client ..|> Provider
    Client ..|> Repositories
    Provider ..> Token : returns
    Token ..> Credentials : NewCredentials
    Repositories ..> Repository : returns
    Repositories ..> PullRequest : returns
```

| Type | Role |
| :--- | :--- |
| `Provider` | The device-flow port: start a flow, poll once for the token, refresh a token pair, read the authenticated user. Every method is one request, with no retry and no redirect. |
| `Repositories` | The REST port read with a user's access token: a repository, the files of a branch, the open pull requests of one head/base pair, and pull-request creation. |
| `Credentials` | A token pair with absolute expiries, built by `NewCredentials` from a `Token` received at a given instant. A zero expiry means GitHub named none; an empty `RefreshToken` means the pair cannot be refreshed. |
| `Token`, `User`, `DeviceAuthorization`, `Repository`, `RepositoryRef`, `Tree`, `PullRequest`, ... | Aliases of the adapter's types. The adapter owns them; the domain makes them nameable by the layers above, which never import adapters. |
| `ErrUnavailable`, `ErrOutcomeUnknown`, ... | Aliases of the adapter's sentinel errors, so callers match failures on domain names. `ErrRateLimited` and `SlowDownIncrement` are not re-exported: only this package's rules read them. |

## Data flows

### Device-flow polling

```mermaid
flowchart TD
    poll["Provider.PollAccessToken"] --> res{result}
    res -->|token| done["NewCredentials(now, token)"]
    res -->|ErrAuthorizationPending| wait1["wait the interval"]
    res -->|SlowDownError| slow["interval = NextPollInterval(interval, slowDown)"]
    res -->|"Transient(err)"| retry["wait RetryWait(err, floor)"]
    res -->|other error| fail["attempt fails"]
    wait1 --> poll
    slow --> poll
    retry --> poll
```

`orchestration/githubauth` drives the loop; this package supplies the decisions. `NextPollInterval` adds the protocol's increment to the current interval, or takes the interval GitHub named when that is longer. `Transient` separates failures that leave the outcome unknown or temporarily refused (network failure, timeout, server error, rate limit) from definitive ones, and `RetryWait` returns the longer of the caller's floor and the wait a rate limit asks for.

### Credential refresh

```mermaid
flowchart TD
    start["credentials at now"] --> need{"NeedsRefresh(now, margin)"}
    need -->|no| use["use AccessToken"]
    need -->|yes| can{"CanRefresh(now)"}
    can -->|no| exp{"AccessExpired(now)"}
    exp -->|no| use
    exp -->|yes| reauth["re-authorization required"]
    can -->|yes| refresh["Provider.RefreshAccessToken"]
    refresh -->|token| replace["NewCredentials(now, token)"]
    refresh -->|"Transient(err)"| later["keep the pair, retry after RetryWait"]
    refresh -->|other error| reauth
```

A token with no named expiry never needs a proactive refresh, and a refresh token with no named expiry stays usable. A transient failure may have consumed the refresh token: GitHub then rejects it at the next refresh.

### Refused pushes

When GitHub refuses a push, `ProtectedBranchRefusal` tells the refusal of branch protection or of a repository ruleset from any other rejection by its text, case-insensitively.

## Boundaries

- Configuration: none. The callers pass configured values (refresh margin, retry floor) as parameters.
- Host resources: none.
- `GitURL` and `InstallationURL` delegate to the adapter, so the layers above reach its URLs without importing it.

## Invariants and errors

- Every function is deterministic: time enters only as an explicit `now`.
- `NewCredentials` drops a refresh expiry that comes without a refresh token, and keeps a zero expiry when GitHub named none.
- `GitURL` fails with `ErrInvalidRepositoryName`; no other function returns an error.

## Tests

Tier-1 table-driven tests in `backend/domain/github/github_test.go` cover every function: expiry boundaries, polling intervals, the transient classification, URLs and the protected-branch refusal. The package has no T2 to T4 tier of its own: its callers' tests drive the rules through fakes of the two ports (`orchestration/githubauth/githubauthtest` for `Provider`).
