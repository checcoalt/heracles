# orchestration/vcs

## Purpose

`backend/orchestration/vcs` is the version-control service of scenarios. It imports a scenario from a local Git repository or from GitHub, links an existing scenario to one, reports its status and history, creates and switches branches, prepares and records commits, fetches, fast-forwards, pushes, opens pull requests, guards the removal of a scenario, and computes the source provenance a deploy records. It belongs to the orchestration layer. `api` serves it through the `VersionControl` interface, [`orchestration/management`](management.md) deletes a scenario through `GuardRemoval`, and the orchestrator calls `SnapshotProvenance` during a deploy. Below it, every access to a scenario's sources and private Git storage goes through the scenario lock of [`orchestration/sources`](sources.md) and the files of [`domain/scenario/storage`](../domain/scenario/storage.md); Git operations go through the `Opener`, `Store` and `Remote` interfaces of [`domain/vcs`](../domain/vcs.md), which [`adapters/gitstore`](../adapters/gitstore.md) implements; GitHub's REST API goes through [`domain/github`](../domain/github.md).

## Data model

```mermaid
classDiagram
    class Service {
        -cfg AppConfig
        -logger Logger
        -running RunningChecker
        -sources Coordinator
        -opener Opener
        -repos Repositories
        -preparations map of id to preparation
        -caches map of id to BlobCache
        -relations map of key to cachedRelation
        -publishing map of id to publishOp
        +Status(ctx, id) Status
        +DiffFile(ctx, id, path) FileDiff
        +PrepareCommit(ctx, id, rev, binding, includeSecrets) Preparation
        +Commit(ctx, id, prepID, message, author) CommitResult
        +SwitchBranch(ctx, id, rev, binding, name) BranchResult
        +Push(ctx, auth, id, req) PushResult
        +InspectRemoval(ctx, id) RemovalReport
        +GuardRemoval(id, remove)
        +SnapshotProvenance(ctx, id, snap) Provenance
    }
    class preparation {
        -summary Preparation
        -ready bool
        -files FileSpec[]
        -committed CommitResult
    }
    class Binding {
        +Instance string
        +Path string
        +BaseBranch string
        +WorkBranch string
        +Remote Remote
        +State string
        +SelectedBranch() string
    }
    class RemoteAuthorization {
        <<interface>>
        +Context() Context
        +Token(ctx) string
        +Rejected(ctx) string
        +Err() error
    }
    class Opener {
        <<interface>>
        +Open(ctx, path) Store
        +Replicate(ctx, src, dest, branches, limits)
        +Remote(url, token) Remote
    }
    Service o-- "0..*" preparation
    Service ..> Binding : reads and writes through storage
    Service ..> Opener
    Service ..> RemoteAuthorization : remote operations
```

| Type | Role |
| :--- | :--- |
| `Service` | The only implementation of `VersionControl`. Holds in memory the commit preparations, a blob cache per scenario, the latest history comparison of each kind per scenario, and which scenarios have a push, a pull request creation or a verification on the wire. |
| `Binding` | `storage.Binding`: where a linked scenario lives in its repository (`Path`, `"."` for the root), its base branch, its selected work branch (none means the base), its GitHub identity, and a `State` token that changes on every write. |
| `preparation` | A prepared commit: the `Preparation` shown to the client, the files it stands for, and the commit recorded once the branch moved. It lives in memory only, so none survives a restart. |
| `Status`, `RemoteStatus` | The state at one revision: heads, changes of the sources against the selected head, and what was last fetched from GitHub with its freshness. No network is involved. |
| `FileDiff` | One source file's change against the selected head at one revision, with its unified diff when textual, or none when the file is as committed. It compares the file as a commit would record it (sealed, for the descriptor) and writes nothing, not even an object. |
| `RemovalReport` | What of a scenario exists nowhere else, with a token of that exact state for an unlink. |
| `RemoteAuthorization` | One browser session's GitHub authorization (`githubauth.Grant`): its context ends with the authorization, and a 401 gets one forced refresh. |
| `RunningChecker` | The narrow view of the runtime registry that removals and source replacements need. |

## Data flows

### Import and link

```mermaid
flowchart TD
    A[validate branch and scenario path] --> B[staging outside the lock]
    B --> C{source}
    C -- local repository --> D[resolve the path inside the roots, replicate]
    C -- GitHub --> E[verify the repository id, fetch into a new store]
    D --> F[check the scenario subtree at the head]
    E --> F
    F --> G["stage src/ (import) or compare with the local sources (link)"]
    G --> H[scenario lock]
    H --> I["publish: create, replace, or bind the existing scenario"]
    F -- refused --> X[discard the staging]
    G -- refused --> X
```

The long work, replication or download, runs before the scenario lock, in a staging that recovery removes if the process stops. Import and link build the history the same way, from a `historySource`: `localHistory` replicates a local repository, `remoteHistory` fetches from GitHub. An import stages `src/` from the head it returned, so sources and history come from one commit. A link to a path the branch already holds requires a subtree that passes the portability check and byte-identical sources (`ErrLinkAmbiguous`), and changes none. An import into an existing id needs an `ImportReplacement` with the reviewed revision; the previous instance moves to the trash first, through `GuardRemoval`.

### Prepare and commit

```mermaid
sequenceDiagram
    participant C as Client
    participant V as Service
    participant L as sources lock
    participant G as Store
    C->>V: PrepareCommit(id, revision, binding, includeSecrets)
    V->>V: reserve a slot, at most vcs.preparation_max
    V->>L: ReadAt the client's revision
    L->>V: list the versioned sources
    V->>G: write blobs, descriptor as published, replace the subtree, diff
    V-->>C: Preparation with id, tree and bounded diff
    C->>V: Commit(id, prepID, message, author)
    V->>L: ReadAt the preparation's revision
    L->>V: binding, head and every file's bytes unchanged
    V->>G: write the commit, note its id, move the branch
    V-->>C: CommitResult
```

The commit records exactly the bytes the client confirmed: the sources are re-hashed and compared with the files of the preparation. The descriptor is recorded as `storage.PublishedFiles` gives them: with the placeholder for every authored secret, even one the working copy still holds in clear, or, when the preparation asks for them, with the values the scenario stores. A commit with the values leaves the working copy, which holds placeholders, showing the descriptor as changed. The commit is recorded on the preparation the moment the branch moves, so a retry after a lost answer returns it rather than writing a second one. When the store reports an error although it moved the branch, the retry is refused with `ErrHeadChanged`, and the commit is in the history. A precondition that fails drops the preparation; the client prepares again.

### Branches and fast-forwards

`CreateBranch` first refuses a name another branch has or clashes with: Git stores branches as paths, so `feature` and `feature/x` exclude each other (`ErrBranchExists`).

`SwitchBranch`, `CreateBranch` from the base, `Pull` and `UpdateFromBase` replace `src/` with another commit's scenario subtree. Under the scenario lock they check that no deploy runs, that revision and binding are the ones the client saw, and that the sources are clean against the selected head. The subtree is staged, the local files the repository's `.gitignore` excludes are carried over, and the staged scenario must load. Then `storage.SourceReplacement` swaps `src/`, moves the branches and writes the binding as one journaled transaction: once started, it completes, by this call or by the next process's recovery. `Pull` and `UpdateFromBase` read only what was last fetched and move forward only; a divergence is a `DivergedError` with both heads and their merge base.

### Push

```mermaid
sequenceDiagram
    participant V as Service
    participant L as sources lock
    participant H as GitHub
    V->>V: mark the scenario as publishing
    V->>L: Read: binding and head
    V->>H: confirm the repository id, push one non-forced update
    H-->>V: published, refused, or unknown
    V->>L: Read: move the tracking refs of a published push
```

An outcome that may have reached GitHub is `ErrPushUncertain` and leaves no record, because trying again settles it. `PreviewPush` reads the remote branch: a push that arrived leaves nothing to push, and the preview then moves the tracking references; one that did not is offered again. A second push starts from the remote head its preview showed, so it never overwrites anything. `CreatePullRequest` works the same way: it first looks for an open pull request of the same pair of repositories and branches, and reuses it. A pull request closed or merged after an uncertain creation is seen only on GitHub.

### Fetch

`FetchRemote` reads under the lock which branches to ask of which repository (the base branch from the base repository, the selected branch from the publication repository), downloads one packfile per repository without the lock, then, under the lock, installs and verifies every pack before moving any remote-tracking reference (`base/<branch>`, `publication/<branch>`). A failure is recorded in `remote.json`, so the status never presents an older verification as current.

### Removal guard

```mermaid
flowchart TD
    A["GuardRemoval(id, remove)"] --> R{deployed}
    R -- yes --> X1[ErrDeployActive]
    R -- no --> E{a push or a pull request being sent}
    E -- yes --> X4[ErrRemoteOperationPending]
    E -- no --> OK["run remove, then forget the scenario's caches and preparations"]
```

A delete, a replacing import and an unlink all remove through `GuardRemoval`, under the scenario's lock. It reads nothing of the scenario, so a damaged one can be deleted. A delete and a replacement ask for no more than a current revision, since the trash keeps everything: `InspectRemoval` is what their confirmation shows. An unlink also needs the token of the current state (`ErrHistoryLossUnacknowledged` without one, `ErrRemovalStale` with another).

`InspectRemoval` computes the token from what the removal summary shows: the sources' content, the binding state, every branch and remote-tracking reference and the remote state. A scenario without Git storage has no token. It answers for sources that hold a link or a special file too, so such a scenario can be deleted; the entry itself is not among the uncommitted changes. Its unpublished count per branch is the commits no remote-tracking reference reaches; for a scenario linked to a local repository, which has none, the base head stands for the source. A deleted or replaced scenario goes to the [trash](../domain/scenario/storage.md#trash) with its history; an unlinked one keeps its sources and loses its Git storage for good.

## Boundaries

```mermaid
flowchart LR
    subgraph api
        H[vcs handlers]
    end
    subgraph orchestration
        V[orchestration/vcs]
        S[orchestration/sources]
        A[orchestration/githubauth]
        M[orchestration/management]
        O[orchestrator]
    end
    subgraph domain
        DV[domain/vcs]
        DG[domain/github]
        ST[domain/scenario/storage]
    end
    subgraph adapters
        GS[adapters/gitstore]
        GH[adapters/github]
    end
    H --> V
    M -- GuardRemoval --> V
    O -- SnapshotProvenance --> V
    V --> S
    A -. RemoteAuthorization .-> V
    V --> ST
    V --> DV
    V --> DG
    DV -. implemented by .-> GS
    DG -. implemented by .-> GH
```

- **Config keys:** every key of [`[vcs]`](../../../config-reference.md#vcs) (repository roots, limits, timeouts, preparation TTL and count, history page size) and, for remote operations, the transfer, pull request and timeout keys of [`[github]`](../../../config-reference.md#github).
- **Host resources:** the scenario's `src/` and `.heracles/git/` (bare repository, `binding.json`, `remote.json`, `transactions/`), and `.heracles/tmp/` for links and downloads in progress, through storage and the Git adapter; local repositories under `vcs.local_repository_roots`, read only; HTTPS to GitHub through the adapters.
- **Logging:** the `api` handlers log each request's outcome. The service logs DEBUG for its decisions (a dropped preparation, a reused pull request, a recorded fetch failure), WARN for a record it could not write, and TRACE for its network and source-replacement steps. Lines go to the context's logger, else to the one passed to `New`, tagged `orchestration/vcs`. The stores it opens trace on the same context's logger (see [`logging`](../logging.md)).

## Invariants and errors

- Sources and Git storage are read and written only under the scenario lock, and no lock is held during a network call: an operation re-checks its preconditions under the lock after the network. A push reads immutable objects without it.
- A remote operation ends with its authorization and confirms the repository's numeric id before fetching or pushing, so a name now held by another repository never receives the scenario's data.
- A source replacement is all or nothing across `src/`, branches and binding; an interrupted one is completed by recovery.
- At most one push or pull request creation per scenario is on the wire; another one, a change of publication and a removal are refused meanwhile (`ErrRemoteOperationPending`).
- A scenario is never unlinked without the token of its current state.
- Every refusal is a sentinel in `errors.go` that `api` maps to a structured reason (`ErrBindingChanged`, `ErrDirtySources`, `ErrPushUncertain`, `ErrRemovalStale`, and so on), plus `*RemoteRateLimitedError` and `*DivergedError`. Revision errors of `orchestration/sources` pass through unchanged.

## Tests

T1 and T2 tests in `backend/orchestration/vcs/`, run with `-race`, against a real `Service` over the real `gitstore` adapter, a `gitstoretest` Git server and a REST double of GitHub: local import, link and commits, branches and `.gitignore`, root-level scenarios, remote import, fetch, fast-forward, push, pull requests, removal, provenance. `errors_test.go` and `remotefailure_test.go` cover the error mappings. The wire boundary is tested in `api`.
