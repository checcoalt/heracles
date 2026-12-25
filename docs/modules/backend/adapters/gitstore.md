# adapters/gitstore

## Purpose

`backend/adapters/gitstore` is the backend's only access to Git storage. It wraps `go-git/go-git/v5` behind plain Go values (hex ids, a small `Mode` enum, flat slices), so no go-git type leaves the package, and everything runs in-process: no `git` binary, hook, filter or transport helper is ever executed. It covers three jobs: a scenario's private bare repository (blobs, trees, commits, branches, remote-tracking references, diffs and history queries), the read-only opening and replication of a local repository, and Git's smart HTTP protocol towards GitHub (fetch and push, with limits enforced while bytes arrive). It sits in the adapter layer. `domain/vcs` re-exports its types and declares the `Store` and `Remote` interfaces that `*Store` and `*Remote` satisfy; `cmd/heracles` wires the constructors into that domain's opener; `orchestration/vcs` and `domain/scenario/storage` drive it through those interfaces. It calls go-git and [logging](../logging.md).

The subpackage `gitstoretest` is test support, described under [Tests](#tests).

## Data model

```mermaid
classDiagram
    class Store {
        -repo Repository
        -storage filesystem.Storage
        -log Logger
        +Branch(name) string
        +UpdateBranch(name, old, new) error
        +WriteBlob(r, size) string
        +ReplaceSubtree(base, prefix, files) string
        +WriteCommit(tree, parents, author, message) string
        +ListTree(commit, prefix) TreeEntry[]
        +Log(commit, published, limit) CommitInfo[]
        +ChangedFiles(ctx, from, to) int
        +ApplyRefMoves(moves) error
        +Relation(a, b) Relation
        +InstallPack(path) error
        +VerifyComplete(tips, known) error
    }
    class Remote {
        -client HTTPClient
        -url string
        -token string
        +Branches(ctx, limits) Ref[]
        +Fetch(ctx, branches, haves, dest, limits) FetchReport
        +Push(ctx, store, branch, commit, limits) error
    }
    class operation {
        -transport Transport
        -auth BasicAuth
        -budget byteBudget
        -fail(ctx, err) error
    }
    class copier {
        -src Store
        -dest Store
        -limits ReplicationLimits
        -copyHistory(head) error
    }
    class TransferLimits {
        +MaxBytes int64
        +MaxPushBytes int64
        +MaxObjects int64
        +MaxObjectBytes int64
        +MaxMessageBytes int64
    }
    class TreeEntry {
        +Path string
        +Mode Mode
        +Hash string
        +Size int64
    }
    class IgnoreMatcher {
        +Match(path, isDir) bool
    }
    Remote ..> operation : one per call
    Remote ..> Store : Push reads
    Remote ..> TransferLimits
    copier o-- Store : source and replica
    Store ..> TreeEntry : lists and builds trees
    Store ..> IgnoreMatcher : IgnoreFiles feeds
```

| Type | Role |
| :--- | :--- |
| `Store` | One repository opened through go-git: the private bare store (`Init`, `Open`) or a local source opened read-only by `Inspect`, `ListPaths` and `Replicate`. Not safe for concurrent writers; the caller serializes access. |
| `TreeEntry`, `Mode` | A file of a listed tree or of one being built, and the four non-directory modes (file, executable, symlink, submodule). |
| `CommitInfo`, `Signature`, `Ref` | A commit's metadata, its author, and a branch with its commit. Git does not say how a commit's text is encoded: bytes that are not UTF-8 are replaced. |
| `RefMove`, `Relation` | One compare-and-set branch move (the record the scenario journal serializes), and how two histories differ. |
| `Change` | One path's difference: kind, modes, sizes, blob ids, and once rendered its patch or the reason it has none (`PatchBinary`, `PatchTooLarge`). |
| `FilePatch`, `PatchLimits` | One change's unified diff from the two contents alone, within a size per file, a size per patch and a time; it reads no store, so a working file is compared with its committed blob without writing it as an object. |
| `IgnoreFile`, `IgnoreMatcher` | A `.gitignore` and its bytes, and the matcher built from a set of them. |
| `Remote`, `TransferLimits`, `FetchReport` | One GitHub repository reached with one token; the limits of one remote operation; what a fetch received. |
| `PushRejectedError` | A push the remote received and refused, with its printable reason. |
| `ReplicationLimits`, `SourceInfo` | The bounds of a replication, and the description of a local source. |

`HashBlob` and `HashTree` compute the ids `WriteBlob` and `ReplaceSubtree` would store, without writing anything.

## Data flows

### Commit into the private store

```mermaid
sequenceDiagram
    participant C as caller
    participant S as Store
    participant D as objects on disk
    C->>S: WriteBlob(reader, size) per file
    S->>D: temp file, renamed to its loose path once complete
    C->>S: ReplaceSubtree(base tree, prefix, files)
    S->>D: subtree, then every tree up to a new root
    C->>S: WriteCommit(tree, parents, author, message)
    S->>D: commit object
    C->>S: UpdateBranch(name, old, new)
    S->>D: compare-and-set of refs/heads/name
```

Objects are written first and no branch names them until the final compare-and-set, which fails with `ErrRefChanged` when the branch moved meanwhile. `WriteBlob` requires exactly `size` bytes and leaves nothing behind otherwise. `ReplaceSubtree` keeps every entry outside the prefix, drops directories left empty, and refuses an unclean path or prefix, any spelling of `.git` (`.GIT`, `.git.`, `git~1`), modes other than file and executable, blobs the store lacks, and a non-directory on the prefix.

### Fetch from GitHub

```mermaid
flowchart TD
    adv["upload-pack advertisement"] --> heads["map requested branches to advertised heads"]
    heads --> wants{"any head the store lacks?"}
    wants -- no --> done["report heads, no pack"]
    wants -- yes --> req["want and have request, no thin pack, no shallow"]
    req --> scan["scan the pack into dest as it arrives"]
    scan --> limit{"count, object size or delta target over a limit?"}
    limit -- yes --> drop["remove dest, ErrLimitExceeded"]
    limit -- no --> pack["cut after the checksum"]
```

Every response byte, the advertisement included, counts against `MaxBytes`, and the pack is scanned object by object, so an oversized one is refused part-way rather than after download. `Fetch` writes nothing but the new file at `dest`, and an error of that file is returned as it is, never as a failure of the remote. An empty repository has no branches: `Branches` lists none and `Fetch` reports no head. The caller then calls `InstallPack`, which indexes it into the store, and `VerifyComplete`, which walks from the new tips back to commits already known and fails with `ErrIncompleteHistory` on any missing object.

### Push to GitHub

```mermaid
flowchart TD
    adv["receive-pack advertisement"] --> there{"branch at the commit already?"}
    there -- yes --> same["done, nothing sent"]
    there -- no --> ff{"branch absent, or the commit descends from its head?"}
    ff -- no --> ahead["ErrRemoteAhead, nothing sent"]
    ff -- yes --> pack["pack of what the advertised heads lack, within MaxPushBytes"]
    pack --> send["send one non-forced command"]
    send --> answer{"answer"}
    answer -- "report ok" --> ok["pushed"]
    answer -- "report refusal" --> rejected["PushRejectedError"]
    answer -- "failure before the request was written, or a 4xx" --> certain["mapped sentinel, branch did not move"]
    answer -- "failure after the request was written, or no report" --> unknown["ErrOutcomeUnknown"]
```

A push sends one command and never deletes a branch. A remote head the store does not hold counts as commits the local branch lacks. The command names the head it replaces, so a branch that moves in between is refused by the server. An HTTP trace records whether the request was written in full: only then can the remote have applied it, so only then is a failure `ErrOutcomeUnknown`. Every other error means the remote branch did not move.

### Replicate a local repository

`Replicate` opens the source read-only, resolves the requested branch, initializes a new bare store at a destination that must not exist, and copies each commit after its trees and blobs, every shared object once; only then does it create the branch. Each object is charged against `ReplicationLimits` from its header before it is inflated. A limit, a cancelled context or a missing object stops the copy and removes the destination. `Inspect` and `ListPaths` apply the same layout checks without copying. `Inspect` gives a head only when `HEAD` names a branch that exists. `ListPaths` reads trees alone, so it also lists a partial clone, which `Replicate` refuses.

### Read a history

`Log` lists commits by commit time, the newest first, so those a merge brought come where they were made and not after the whole history of the first parent. It marks each commit that a commit of `published`, the heads of the remote-tracking references, reaches, and says whether older ones remain. `Relation` counts over the whole graph; `Unpublished` walks the published history once and stops each branch's walk at it.

## Boundaries

- **Configuration.** The package reads no configuration; callers pass limits as values. They come from [`[vcs]`](../../../config-reference.md#vcs) (`import_max_bytes`, `import_max_objects`, `diff_max_bytes`, `diff_max_file_bytes`, `diff_timeout`, and `subtree_max_bytes` for ignore files) and [`[github]`](../../../config-reference.md#github) (`fetch_max_bytes`, `fetch_max_objects`, `object_max_bytes`, `push_max_bytes`, `remote_message_max_bytes`).
- **Host resources.** Bare repositories on disk; pack files under a caller's staging directory; read-only access to local source repositories; HTTPS connections through the caller's `http.Client`, whose transport decides where requests go.
- **Credentials.** A `Remote` sends its token only as the HTTP Basic password (user `x-access-token`) of requests to its own URL and refuses every redirect (`ErrRemoteMoved`). The token and server bodies never reach an error or a log line: a transport failure is reduced to its sentinel and a short kind.
- **Logging.** Operations trace their outcome at `TRACE`. `Remote` methods, `ChangedFiles`, `Replicate`, `Inspect`, `ListPaths` and the constructors log on the context's logger; the other `Store` methods take no context and log on the logger of the context the store was opened with (`Init`, `Open`), for its whole life. `DEBUG` marks a fetch skipped because every head is local, a push skipped because the branch is there, and a move `ApplyRefMoves` finds already done.

## Invariants and errors

- A branch only advances by compare-and-set (`UpdateBranch`, `ApplyRefMoves`); a remote-tracking reference records an observation and moves unconditionally.
- `CreateBranch` refuses a name that is taken or that clashes with one (`ErrRefExists`): Git stores branches as paths, so `feature` and `feature/x` exclude each other.
- A tree built here never holds an unclean path, a `.git` component in any spelling, a symlink or a submodule.
- A source with a `.git` file, a `commondir`, alternates, a shallow file, a symlink in `HEAD`, `packed-refs`, `objects/` or `refs/`, a format version above 1, or an extension go-git does not know (an object format, `worktreeConfig`, which `git sparse-checkout` sets) is `ErrUnsupportedRepository`; a working tree's files are never read.
- Errors wrap a package sentinel callers can match: `ErrNotRepository`, `ErrRefNotFound`, `ErrRefExists`, `ErrRefChanged`, `ErrPathNotFound`, `ErrNotDirectory` (a file lies at the path or on the way), `ErrObjectNotFound`, `ErrIncompleteHistory` (from any history walk that meets a missing commit), `ErrLimitExceeded`, and the remote ones (`ErrRemoteUnauthorized`, `ErrRemoteForbidden`, `ErrRemoteNotFound`, `ErrRemoteMoved`, `ErrRemoteUnavailable`, `ErrRemoteProtocol`, `ErrRemoteAhead`, `ErrOutcomeUnknown`). A cancelled context surfaces as the context's own error.

## Tests

Tiers 1 and 2 run without privilege against real repositories in the test's temporary directory: `store_test.go`, `refs_test.go`, `history_test.go`, `filepatch_test.go` and `logging_test.go` for the store, replication and logging; `remote_test.go` and `remote_internal_test.go` for fetch, push, limits and failure mapping. Remote tests use `gitstoretest`, an in-process smart HTTP server that answers like GitHub (Basic token authentication, a receive-pack advertisement only for a writer, a compare-and-set of each pushed command) and injects failures: a read-only token, a refusal, a redirect, 503 answers, a push that hangs before or after it is applied, a missing report, a pack that never ends. `orchestration/vcs` and `cmd/heracles` tests reuse it.
