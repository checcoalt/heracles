# adapters/gitstore

## Purpose

`backend/adapters/gitstore` is the backend's only access to Git storage. It wraps `go-git/go-git/v5` behind plain Go values (hex ids, a small `Mode` enum, flat slices), so no go-git type leaves the package, and everything runs in-process: no `git` binary, hook, filter or transport helper is ever executed. It covers three jobs: a scenario's private bare repository (blobs, trees, commits, branches, remote-tracking references, diffs and history queries), the read-only opening and replication of a local repository, and Git's smart HTTP protocol towards GitHub (fetch and push, with limits enforced while bytes arrive). It sits in the adapter layer. `domain/vcs` re-exports its types and declares the `Reader`, `Store` and `Remote` interfaces that `*Store` and `*Remote` satisfy; `cmd/heracles` wires the constructors into that domain's opener; `orchestration/vcs` and `domain/scenario/storage` drive it through those interfaces. It calls go-git and [logging](../logging.md).

The API reference is generated from the package's doc comments. The subpackage `gitstoretest` is test support, described under [Tests](#tests).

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
        +DiffTrees(ctx, from, to, prefix, opts) Diff
        +ApplyRefMoves(moves) error
        +Relation(a, b, limit) Relation
        +InstallPack(path) error
        +VerifyComplete(tips, known) error
    }
    class Remote {
        -client HTTPClient
        -url string
        -token string
        +Branches(ctx, limits) Ref[]
        +PushBranches(ctx, limits) Ref[]
        +Fetch(ctx, branches, haves, dest, limits) FetchReport
        +Push(ctx, store, update, limits) error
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
        -copyHistory(head, seen) error
    }
    class TransferLimits {
        +MaxBytes int64
        +MaxObjects int64
        +MaxObjectBytes int64
        +MaxMessageBytes int64
    }
    class FileSpec {
        +Path string
        +Mode Mode
        +Hash string
    }
    class Diff {
        +Changes Change[]
        +Patch string
        +Truncated bool
    }
    class IgnoreMatcher {
        +Match(path, isDir) bool
    }
    Remote ..> operation : one per call
    Remote ..> Store : Push reads
    Remote ..> TransferLimits
    copier o-- Store : source and replica
    Store ..> FileSpec : builds trees from
    Store ..> Diff : DiffTrees
    Store ..> IgnoreMatcher : IgnoreFiles feeds
```

| Type | Role |
| :--- | :--- |
| `Store` | One repository opened through go-git: the private bare store (`Init`, `Open`) or a local source opened read-only (`OpenSource`). Not safe for concurrent writers; the caller serializes access. |
| `TreeEntry`, `FileSpec`, `Mode` | A listed tree entry, a blob to place in a tree being built, and the four non-directory modes (file, executable, symlink, submodule). |
| `CommitInfo`, `Signature`, `Ref` | A commit's metadata, its author or committer, and a branch with its commit. |
| `RefMove`, `Relation` | One compare-and-set branch move (the record the scenario journal serializes), and how two histories differ. |
| `Diff`, `Change`, `DiffOptions` | A tree comparison: every changed path, a bounded unified patch, and the bounds and rename settings. |
| `FilePatch` | One change's unified diff from the two contents alone, in the same format and within the same size limit as `DiffTrees`; it reads no store, so a working file is compared with its committed blob without writing it as an object. |
| `IgnoreFile`, `IgnoreMatcher` | A `.gitignore` and its bytes, and the matcher built from a set of them. |
| `Remote`, `TransferLimits`, `FetchReport`, `RefUpdate` | One GitHub repository reached with one token; the limits of one remote operation; what a fetch received; the single branch update a push sends. |
| `PushRejectedError` | A push the remote received and refused, with its printable reason. |
| `ReplicationLimits`, `ReplicationReport`, `SourceInfo` | The bounds and outcome of a replication, and the description of a local source. |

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
    limit -- no --> pack["cut after the checksum, report objects and bytes"]
```

Every response byte, the advertisement included, counts against `MaxBytes`, and the pack is scanned object by object, so an oversized one is refused part-way rather than after download. `Fetch` writes nothing but the new file at `dest`. The caller then calls `InstallPack`, which indexes it into the store, and `VerifyComplete`, which walks from the new tips back to commits already known and fails with `ErrIncompleteHistory` on any missing object.

### Push to GitHub

```mermaid
flowchart TD
    adv["receive-pack advertisement"] --> old{"remote head equals update.Old?"}
    old -- no --> changed["ErrRemoteChanged, nothing sent"]
    old -- yes --> ff{"update.New descends from update.Old?"}
    ff -- no --> nff["ErrNotFastForward, nothing sent"]
    ff -- yes --> pack["pack of what the advertised heads lack, within MaxBytes"]
    pack --> send["send one non-forced command"]
    send --> answer{"answer"}
    answer -- "report ok" --> ok["pushed"]
    answer -- "report refusal" --> rejected["PushRejectedError"]
    answer -- "failure before the request was written, or a 4xx" --> certain["mapped sentinel, branch did not move"]
    answer -- "failure after the request was written, or no report" --> unknown["ErrOutcomeUnknown"]
```

A push sends one command and never deletes a branch. An HTTP trace records whether the request was written in full: only then can the remote have applied it, so only then is a failure `ErrOutcomeUnknown`. Every other error means the remote branch did not move.

### Replicate a local repository

`Replicate` opens the source read-only, resolves every requested branch, initializes a new bare store at a destination that must not exist, and copies each commit after its trees and blobs, every shared object once; only then does it point the branches and `HEAD`. Each object is charged against `ReplicationLimits` from its header before it is inflated. A limit, a cancelled context or a missing object stops the copy and removes the destination. `Inspect` and `OpenSource` apply the same layout checks without copying.

## Boundaries

- **Configuration.** The package reads no configuration; callers pass limits as values. They come from [`[vcs]`](../../../config-reference.md#vcs) (`import_max_bytes`, `import_max_objects`, `diff_max_bytes`, `diff_max_file_bytes`, and `subtree_max_bytes` for ignore files) and [`[github]`](../../../config-reference.md#github) (`fetch_max_bytes`, `fetch_max_objects`, `object_max_bytes`, `push_max_bytes`, `remote_message_max_bytes`, and the pull request diff and rename keys).
- **Host resources.** Bare repositories on disk; pack files under a caller's staging directory; read-only access to local source repositories; HTTPS connections through the caller's `http.Client`, whose transport decides where requests go.
- **Credentials.** A `Remote` sends its token only as the HTTP Basic password (user `x-access-token`) of requests to its own URL and refuses every redirect (`ErrRemoteMoved`). The token and server bodies never reach an error or a log line: a transport failure is reduced to its sentinel and a short kind.
- **Logging.** Operations trace their outcome at `TRACE`. `Remote` methods, `DiffTrees`, `Replicate`, `Inspect` and the constructors log on the context's logger; the other `Store` methods take no context and log on the logger of the context the store was opened with (`Init`, `Open`, `OpenSource`), for its whole life. `DEBUG` marks a fetch skipped because every head is local, a move `ApplyRefMoves` finds already done, and a truncated diff patch.

## Invariants and errors

- A branch only advances by compare-and-set (`UpdateBranch`, `ApplyRefMoves`); a remote-tracking reference records an observation and moves unconditionally.
- A tree built here never holds an unclean path, a `.git` component in any spelling, a symlink or a submodule.
- A source with a `.git` file, a `commondir`, alternates, a shallow file, a symlink in `HEAD`, `packed-refs`, `objects/` or `refs/`, a format version above 1, or a non-SHA-1 object format is `ErrUnsupportedRepository`; a working tree's files are never read.
- Errors wrap a package sentinel callers can match: `ErrNotRepository`, `ErrRefNotFound`, `ErrRefExists`, `ErrRefChanged`, `ErrPathNotFound`, `ErrObjectNotFound`, `ErrIncompleteHistory` (from any history walk that meets a missing commit), `ErrLimitExceeded`, and the remote ones (`ErrRemoteUnauthorized`, `ErrRemoteForbidden`, `ErrRemoteNotFound`, `ErrRemoteMoved`, `ErrRemoteUnavailable`, `ErrRemoteProtocol`, `ErrRemoteChanged`, `ErrNotFastForward`, `ErrOutcomeUnknown`). A cancelled context surfaces as the context's own error.

## Tests

Tiers 1 and 2 run without privilege against real repositories in the test's temporary directory: `store_test.go`, `refs_test.go` and `logging_test.go` for the store, replication and logging; `remote_test.go` and `remote_internal_test.go` for fetch, push, limits and failure mapping. Remote tests use `gitstoretest`, an in-process smart HTTP server that answers like GitHub (Basic token authentication, a receive-pack advertisement only for a writer, a compare-and-set of each pushed command) and injects failures: a read-only token, a refusal, a redirect, 503 answers, a push that hangs before or after it is applied, a missing report, a pack that never ends. `orchestration/vcs` and `cmd/heracles` tests reuse it.
