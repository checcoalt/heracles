# orchestration/vcs

## Purpose

`backend/orchestration/vcs` is the version-control service of scenarios. It imports a scenario from a local Git repository or from GitHub, links an existing scenario to one, reports its status and history, creates and switches branches, prepares and records commits, fetches, fast-forwards, pushes, opens pull requests, guards the removal of a scenario, and computes the source provenance a deploy records. It belongs to the orchestration layer. `api` serves it through the `VersionControl` interface, [`orchestration/management`](management.md) deletes a scenario through `GuardRemoval`, and the orchestrator calls `SnapshotProvenance` during a deploy. Below it, every access to a scenario's sources and private Git storage goes through the scenario lock of [`orchestration/sources`](sources.md) and the files of [`domain/scenario/storage`](../domain/scenario/storage.md); Git operations go through the `Opener`, `Store` and `Remote` interfaces of [`domain/vcs`](../domain/vcs.md), which [`adapters/gitstore`](../adapters/gitstore.md) implements; GitHub's REST API goes through [`domain/github`](../domain/github.md).

## Data model

```mermaid
classDiagram
    class Service {
        -cfg AppConfig
        -logger Logger
        -runtime Runtime
        -sources Coordinator
        -opener Opener
        -repos Repositories
        -preparations map of id to preparation
        -caches map of id to BlobCache
        -histories map of id to cachedHistory
        -relations map of key to cachedRelation
        -publishing map of id to bool
        +Status(ctx, id) Status
        +DiffFile(ctx, id, path) Change
        +PrepareCommit(ctx, id, rev, binding, includeSecrets) Preparation
        +Commit(ctx, id, prepID, message) CommitInfo
        +CreateBranch(ctx, id, binding, name) Binding
        +SwitchBranch(ctx, id, rev, binding, name) BindingResult
        +FetchRemote(ctx, auth, id)
        +Push(ctx, auth, id, binding, head)
        +UpdateBranch(ctx, id, rev, binding, source) UpdateResult
        +InspectRemoval(ctx, id) RemovalReport
        +GuardRemoval(ctx, id, remove)
        +UnlinkScenario(ctx, id, rev)
        +SnapshotProvenance(ctx, id, revision, snap) Provenance
    }
    class preparation {
        -id string
        -binding string
        -branch string
        -parent string
        -tree string
        -expires Time
        -committed CommitInfo
    }
    class recorded {
        -files WorkingFile[]
        -descriptor bytes
        -committed TreeEntry[]
    }
    class Binding {
        +Instance string
        +Path string
        +BaseBranch string
        +WorkBranch string
        +Remote RemoteRepository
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
    Service o-- "0..1 per scenario" preparation
    Service ..> Binding : reads and writes through storage
    Service ..> recorded : what a commit records
    Service ..> Opener
    Service ..> RemoteAuthorization : remote operations
```

| Type | Role |
| :--- | :--- |
| `Service` | The only implementation of `VersionControl`. Holds in memory, per scenario, the commit preparation, a blob cache, the last history read, the latest comparison with each branch of GitHub, and which scenarios have a push or a pull request creation on the wire. |
| `Binding` | `storage.Binding`: where a linked scenario lives in its repository (`Path`, `"."` for the root), its base branch, its selected work branch (none means the base), the one GitHub repository it fetches from and pushes to (none for a local link), and a `State` token that changes on every write. |
| `recorded` | The versioned files as a commit records them, beside the ones the head holds. `recordedFiles` is the one place that says it, for the status, `DiffFile`, `PrepareCommit`, the clean check of a switch or an update, a deploy's provenance and the comparison of a link. |
| `preparation` | A prepared commit: the branch, its head, the files to record, and the commit once the branch moved. A scenario has one, which a new one replaces. It lives in memory only, so none survives a restart. |
| `Status`, `RemoteStatus` | The state at one revision: heads, changes of the sources against the selected head, the branches, the selected one's newest commits, and what was last fetched from GitHub with its freshness: how many commits separate the selected branch from the base branch there and from its own copy, which is absent while GitHub does not have the branch. No network is involved. |
| `RemovalReport` | What of a scenario exists nowhere else, for the confirmation of a delete, a replacement or an unlink. |
| `RemoteAuthorization` | One browser session's GitHub authorization (`githubauth.Grant`): its context ends with the authorization, and a 401 gets one forced refresh. |
| `Runtime` | The narrow view of the orchestrator: whether a scenario is deployed, for source replacements, and the commit author as last saved in the configuration. |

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

The long work, replication or download, runs before the scenario lock, in a staging that recovery removes if the process stops. Import and link build the history the same way, from a `historySource`: `localHistory` replicates a local repository, `remoteHistory` fetches from GitHub. An import stages `src/` from the head it returned, so sources and history come from one commit. The head becomes the tracking reference `origin/<branch>`, for a local repository too, so the commits made since are the ones no other copy has. A link to a path the branch already holds requires a subtree that passes the portability check and the scenario as a commit records it (`ErrLinkAmbiguous`); a path where a file lies is refused (`ErrInvalidScenarioPath`). Both take the clear secrets of the descriptor out into the store, the only change a link makes to the sources, and a link is allowed while the scenario is deployed: a deploy runs from its own snapshot. An import into an existing id needs an `ImportReplacement` with the reviewed revision; the previous instance moves to the trash first, through `GuardRemoval`.

### What a commit records

A commit records the versioned files, those the repository's `.gitignore` files admit and those already committed, byte for byte, but for `scenario.yaml`. A commit without secrets holds it sealed, a placeholder for every authored secret, even one the working copy still holds in clear; a commit with secrets holds it with the values the scenario stores. Whoever asks what is left to commit gets the form the branch holds: the descriptor is clean when the committed one equals its sealed or its revealed form (`storage.RecordedDescriptor`), and a password changed after a commit with secrets is a change. `PrepareCommit` records the form it is asked for: without secrets over a branch that holds them, it takes them out of the next commit, not out of the history. A descriptor that does not decode counts as the file it is, so it hides no other change.

### Prepare and commit

```mermaid
sequenceDiagram
    participant C as Client
    participant V as Service
    participant L as sources lock
    participant G as Store
    C->>V: PrepareCommit(id, revision, binding, includeSecrets)
    V->>L: ReadAt the client's revision
    L->>V: recorded files, compared with the head's
    V->>G: write the missing blobs, scenario.yaml apart
    V->>G: without the lock, render each change's patch
    V-->>C: Preparation with id, branch and changes
    C->>V: Commit(id, prepID, message)
    V->>L: Hold
    L->>V: preparation current, binding unchanged
    V->>G: write scenario.yaml, the tree and the commit, move the branch from the prepared head
    V-->>C: CommitInfo
```

The commit records the files the client reviewed, whatever happens to `src/` meanwhile: a later edit is an uncommitted change. `PrepareCommit` keeps in memory a `scenario.yaml` whose recorded bytes are not those of the file, and `Commit` writes it: a review with secrets that is given up leaves none of them in the Git area, and a commit without secrets writes none there. The patches are rendered from those bytes and the stored objects, within `vcs.diff_max_bytes`, `management.max_file_bytes` and `vcs.diff_timeout`: a file that does not fit says so (`too-large`) and hides no other, and the commit does not depend on it.

The author is the configured one, read as last saved: `ErrAuthorRequired` while the name or the email is empty. The commit is recorded on the preparation the moment the branch moves, so a retry after a lost answer returns it rather than writing a second one. When the store reports an error although it moved the branch, the retry is refused with `ErrHeadChanged`, and the commit is in the history. A replaced, expired or unknown preparation is `ErrPreparationExpired`; the client prepares again.

### Branches and updates

`CreateBranch` starts at the selected head and touches only the Git area, so it needs the binding the client saw and no revision. The new branch starts with the secrets of the one it leaves. A name another branch has or clashes with is refused: Git stores branches as paths, so `feature` and `feature/x` exclude each other (`ErrBranchExists`).

`SwitchBranch` and `UpdateBranch` replace `src/` with another commit's scenario subtree. Under the scenario lock they check that no deploy runs, that revision and binding are the ones the client saw, and that the sources are clean against the selected head. The subtree is staged, the local files the repository's `.gitignore` excludes are carried over (`ErrIgnoredCollision` when the target has one in the same place; an empty folder is not carried, as Git records none), and the staged scenario must be valid. Its clear secrets go to the store of the branch entered, and [each branch has its own](../domain/scenario/storage.md#secrets-out-of-the-source). Then `storage.SourceReplacement` swaps `src/` and the secrets, moves the branches and writes the binding as one journaled transaction: once started, it completes, by this call or by the next process's recovery.

`UpdateBranch` brings into the selected branch a branch of GitHub, as last fetched: its own copy there, or the base branch. It only moves forward. A source with nothing new changes nothing, whatever the state of the sources; one that lacks commits of the selected branch is `ErrDiverged`, told before anything about uncommitted changes, which would not help; only a real move asks for clean sources and no deploy. No other local branch follows: the local base branch is updated when it is the one selected.

### Push

```mermaid
sequenceDiagram
    participant V as Service
    participant L as sources lock
    participant H as GitHub
    V->>V: mark the scenario as publishing
    V->>L: Hold: binding, and the head is the one reviewed
    V->>H: confirm the repository id, push one non-forced update
    H-->>V: published, there already, refused, or unknown
    V->>L: Hold: move the tracking reference of a published push
```

A push sends the commit whose history the user reviewed, never one made since (`ErrHeadChanged`). GitHub's branch must be an ancestor of it, else the push is `ErrRemoteAhead` and the user fetches and updates; a branch that is there already is a success. An outcome that may have reached GitHub is `ErrPushUncertain` and leaves no record, because the same push again settles it.

### Pull request

A pull request proposes the work branch to the base branch of the same repository. `PreviewPullRequest` reads the work branch's commit and the pair's open pull request from GitHub; without one it counts, on the local objects, what a new one would hold against the base branch as last fetched, so a base that moved on GitHub does not block it. What the user can solve is in `Blocked`: commits not pushed, commits only GitHub has, nothing to propose. `CreatePullRequest` needs the work branch at the commit previewed, here and on GitHub, and leaves every other rule to GitHub. When GitHub refuses, it looks for an open pull request of the pair and returns that one: this settles a creation whose answer was lost (`ErrPullRequestUncertain`), and one opened elsewhere. One closed or merged after an uncertain creation is seen only on GitHub.

### Fetch

`FetchRemote` reads under the lock which local branches there are, downloads what GitHub has of all of them as one packfile without the lock, then, under the lock, installs and verifies it before moving any remote-tracking reference (`origin/<branch>`); the reference of a branch GitHub does not have is removed, and one that changed during the download, as a push does, stays as it is. One fetch therefore says the truth about every branch, and `remote.json` holds one time for all: when the last fetch succeeded, and when a later one failed. Only a failure of GitHub's is recorded. A page closed, an authorization ended or a disk that refuses the download say nothing of GitHub and leave the last verification as it was.

### Removal guard

```mermaid
flowchart TD
    A["GuardRemoval(id, remove)"] --> R{deployed}
    R -- yes --> X1[ErrDeployActive]
    R -- no --> E{a push or a pull request being sent}
    E -- yes --> X4[ErrRemoteOperationPending]
    E -- no --> L[clear what the last run left on the host]
    L -- error --> X5[that error]
    L --> OK["run remove, then forget the scenario's caches and preparations"]
```

A delete and a replacing import remove through `GuardRemoval`, under the scenario's lock. It reads nothing of the scenario, so a damaged one can be deleted, but has the orchestrator clear the containers its last run left (`Runtime.ClearLeftovers`), and fails when it cannot. Both ask for no more than a current revision, since the trash keeps everything: `InspectRemoval` is what their confirmation shows, and an unlink's.

`InspectRemoval` reports the uncommitted changes, the commits of each branch that have no other copy, and whether a push or a pull request is being sent. It answers for sources that hold a link or a special file too, so such a scenario can be deleted; the entry itself is not among the uncommitted changes. Its unpublished count per branch is the commits no remote-tracking reference reaches: those neither GitHub nor the local repository linked has. A deleted or replaced scenario goes to the [trash](../domain/scenario/storage.md#trash) with its history.

### Unlink

`UnlinkScenario` needs the current revision and nothing more, since nothing is lost: the scenario keeps its sources, secrets and runs, and the trash gets it as it was, still linked. It is allowed while the scenario is deployed, and refused only while a push or a pull request is being sent. It opens neither the binding nor the repository, so it also works when they are damaged, or when a journal in them cannot be replayed; a linked scenario whose repository is missing is `ErrRepositoryMissing` for every other operation, one whose binding or repository cannot be read is `ErrRecoveryNeeded`, and `InspectRemoval` reports both as `StorageDamaged`.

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

- **Config keys:** every key of [`[vcs]`](../../../config-reference.md#vcs) (repository roots, commit author, limits, timeouts, preparation TTL, history page size) and, for remote operations, the transfer and timeout keys of [`[github]`](../../../config-reference.md#github).
- **Host resources:** the scenario's `src/` and `.heracles/git/` (bare repository, `binding.json`, `remote.json`, `branch-secrets.json`, `transactions/`), and `.heracles/tmp/` for links and downloads in progress, through storage and the Git adapter; local repositories under `vcs.local_repository_roots`, read only; HTTPS to GitHub through the adapters.
- **Logging:** the `api` handlers log each request's outcome. The service logs WARN for a record it could not write or a search that failed, and TRACE for its network and source-replacement steps. Lines go to the context's logger, else to the one passed to `New`, tagged `orchestration/vcs`. The stores it opens trace on the same context's logger (see [`logging`](../logging.md)).

## Invariants and errors

- Sources and Git storage are read and written only under the scenario lock, and no lock is held during a network call: an operation re-checks its preconditions under the lock after the network. A push reads immutable objects without it.
- A remote operation runs in `onGitHub`: it ends with its authorization or at `remote_operation_timeout`, which is `ErrRemoteUnavailable`, and its failure is translated once, there. It confirms the repository's numeric id before fetching or pushing, so a name now held by another repository never receives the scenario's data.
- A source replacement is all or nothing across `src/`, secrets, branches and binding; an interrupted one is completed at once, or by recovery.
- An operation that wrote says so: what touches only the Git area runs under `Coordinator.Hold`, which reports its outcome whatever changed in `src/` meanwhile.
- At most one push or pull request creation per scenario is on the wire; another one and a removal are refused meanwhile (`ErrRemoteOperationPending`).
- Every refusal is a sentinel in `errors.go` that `api` maps to a structured reason (`ErrBindingChanged`, `ErrDirtySources`, `ErrPushUncertain`, `ErrRemoteOperationPending`, and so on). Revision errors of `orchestration/sources` pass through unchanged.

## Tests

T1 and T2 tests in `backend/orchestration/vcs/`, run with `-race`, against a real `Service` over the real `gitstore` adapter, a `gitstoretest` Git server and a REST double of GitHub: local import, link and commits, branches and `.gitignore`, root-level scenarios, remote import, fetch, update, push, pull requests, removal, provenance, and what a commit records (`recorded_test.go`). `errors_test.go` and `remotefailure_test.go` cover the error mappings. The wire boundary is tested in `api`.
