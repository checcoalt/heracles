# domain/vcs

## Purpose

`backend/domain/vcs` is the domain's view of a scenario's version control. It declares the Git store contract (`Reader`, `Store`, `Remote`, `StoreOpener`, `Opener`) that the composition root satisfies with [gitstore](../adapters/gitstore.md), re-exports that adapter's plain types, sentinels and hash functions under domain names, and holds the rules that need no repository: branch names, scenario paths inside a repository, portability of a scenario's `src/` subtree, working-tree comparison, commit authors, and remote freshness and history relations. It sits in the domain layer and does no I/O of its own: only `ApplyRefMovesAt` reaches a store, through the opener its caller passes. `orchestration/vcs` drives every user-facing Git operation through it, `domain/scenario/storage` uses its rules and replays branch moves during recovery, the orchestrator obtains each deploy's `Provenance` through `orchestration/vcs`, and `cmd/heracles` adapts `gitstore` to `Opener`. It imports `gitstore` and `golang.org/x/text/unicode/norm`.


## Data model

```mermaid
classDiagram
    class Opener {
        <<interface>>
        +Inspect(ctx, path) SourceInfo
        +OpenSource(ctx, path) Reader
        +Replicate(ctx, src, dest, branch, limits) head
        +Init(ctx, path) Store
        +Remote(url, token) Remote
    }
    class StoreOpener {
        <<interface>>
        +Open(ctx, path) Store
    }
    class Reader {
        <<interface>>
        +Branches() Ref[]
        +Commit(hash) CommitInfo
        +ListTree(hash, prefix) TreeEntry[]
        +IgnoreFiles(hash, prefix, maxBytes) IgnoreFile[]
        +OpenBlob(hash) ReadCloser
    }
    class Store {
        <<interface>>
        +WriteBlob(r, size) string
        +ReplaceSubtree(base, prefix, files) string
        +WriteCommit(tree, parents, author, message) string
        +ApplyRefMoves(moves) error
        +SetRemoteRef(name, hash) error
        +Relation(a, b, limit) Relation
        +InstallPack(path) error
    }
    class Remote {
        <<interface>>
        +Branches(ctx, limits) Ref[]
        +Fetch(ctx, branches, haves, dest, limits) FetchReport
        +Push(ctx, store, update, limits) error
    }
    class SubtreeLimits {
        +MaxFiles int
        +MaxFileBytes int64
        +MaxTotalBytes int64
        +MaxPathBytes int
    }
    class Author {
        +Name string
        +Email string
    }
    class Provenance {
        +Tree string
        +Commit string
        +Clean bool
    }
    Opener --|> StoreOpener
    StoreOpener ..> Store : opens
    Store --|> Reader
    Opener ..> Reader : OpenSource
    Opener ..> Remote : Remote
    Remote ..> Store : Push reads
```

| Type | Role |
| :--- | :--- |
| `Opener`, `StoreOpener` | The factory injected by `cmd/heracles`: open or create a scenario's private bare store, inspect, open or replicate a local repository, reach a remote. `StoreOpener` is the slice recovery needs. |
| `Reader`, `Store` | A repository read-only (a local source) and a scenario's writable private store. Branches move only by compare-and-set (`UpdateBranch`, `ApplyRefMoves`). |
| `Remote` | One remote repository reached with one token: list branches, fetch a pack, push one non-forced update. |
| `TreeEntry`, `WorkingFile`, `Change`, `FileSpec` | A listed file, the same shape read from the working tree, one path's difference, and a blob to place in a tree being built; aliases of the adapter's types. |
| `SubtreeLimits` | The bounds of a scenario subtree being imported, applied or committed. |
| `Author` | A commit author as a request or the configuration supplies it. |
| `Freshness`, `RelationKind` | How far a scenario's remote state can be trusted, and how a local head relates to a target (same, ahead, behind, diverged). |
| `Provenance` | The sources one deploy ran: the tree id of the snapshot's `src/`, the branch head, and whether the two agree. |

`RootScenarioPath` (`.`) names a scenario whose `src/` sits at the repository root; `SrcPrefix` resolves its `src/` against it. `BaseRemote` and `PublicationRemote` are the two remote-tracking namespaces, and `RemoteRefName` builds a name inside them.

## Data flows

### Portability check

```mermaid
flowchart TD
    start["CheckPortability(entries, limits)"] --> count{"more than MaxFiles?"}
    count -- yes --> limit["ErrUnsupportedContent and ErrLimitExceeded"]
    count -- no --> entry["next entry"]
    entry --> mode{"regular or executable file?"}
    mode -- no --> refuse["ErrUnsupportedContent"]
    mode -- yes --> size{"file, running total or path over its limit?"}
    size -- yes --> limit
    size -- no --> path{"clean relative UTF-8 path, no dot segment, no .git spelling, every component portable?"}
    path -- no --> refuse
    path -- yes --> fold{"path or a parent folds onto an earlier one?"}
    fold -- yes --> refuse
    fold -- no --> more{"more entries?"}
    more -- yes --> entry
    more -- no --> ok["nil"]
```

`orchestration/vcs` runs this check on every subtree it imports, links, switches to or commits, so one rule set covers every direction a scenario's `src/` travels. An entry that is no file is refused with `NotSource`, the message `domain/scenario/storage` gives for one on disk, and a path with `PathProblem`, which storage also asks before it makes a file, so a name a commit would refuse is refused when it is chosen. A component is portable when ext4, APFS and NTFS all accept it: at most 255 bytes, valid UTF-8, no control character or `\:*?"<>|`, no trailing dot or space, no Windows device name. Folding is NFC then lower case, so two names a case- or normalization-insensitive filesystem would merge, or a file and a directory that would, are refused. Only the size and count bounds also wrap `ErrLimitExceeded`.

### Scenario discovery in a repository

`ScenarioPaths` takes a whole-tree listing and returns every directory holding `src/scenario.yaml`: the root first, then the others in listing order. A directory that fails `ValidateScenarioPath` is skipped, and so is a scenario lying inside another one's `src/`, so two linked scenarios never own overlapping sources. `orchestration/vcs` uses it to list the scenarios of a local or remote repository before import.

### Working-tree status and commit

```mermaid
sequenceDiagram
    participant O as orchestration/vcs
    participant V as domain/vcs
    participant S as Store
    Note over O: Status
    O->>S: ListTree(head, SrcPrefix(path))
    S-->>O: committed entries
    O->>V: Compare(working, committed)
    V-->>O: added, modified, deleted, sorted
    Note over O: PrepareCommit
    O->>V: CheckPortability(working, limits)
    O->>S: WriteBlob per file, ReplaceSubtree
    Note over O: Commit
    O->>V: ResolveAuthor(request, configured)
    O->>S: WriteCommit, UpdateBranch
```

`Compare` matches paths: an entry is modified when its blob id or mode differs, and a path present on one side only is added or deleted. `ResolveAuthor` takes the request's author when both fields are set, the configured one when the request names none, and refuses a partial author with `ErrAuthorRequired`; a control character, `<` or `>` in either field is `ErrInvalidAuthor`, since both are written verbatim into the commit header. `ToFileSpecs` turns the working listing into the specs `ReplaceSubtree` and `HashTree` take.

### Remote state

`RemoteFreshness` classifies a scenario's remote state from when it was last verified: `Unverifiable` when the last attempt failed, `Unknown` when it was never verified, `Stale` past the threshold, else `Current`. `Classify` reads a `Relation` computed with the local head first: no commits on either side is `Same`, only local commits `Ahead`, only target commits `Behind` (a fast-forward), both `Diverged`.

### Recovery of branch moves

`ApplyRefMovesAt` opens the store at a path through the `StoreOpener` it receives, with the caller's context, applies a journal's `RefMove` list by compare-and-set, and closes the store. `domain/scenario/storage` calls it when it replays an interrupted transaction, so recovery moves branches through the same injected adapter as every other operation.

## Boundaries

```mermaid
flowchart LR
    subgraph orchestration
        ovcs["orchestration/vcs"]
    end
    subgraph domain
        vcs["domain/vcs"]
        storage["domain/scenario/storage"]
    end
    subgraph adapters
        gitstore["adapters/gitstore"]
    end
    cmd["cmd/heracles"] -- "adapts gitstore to Opener" --> vcs
    ovcs -- "rules and store contract" --> vcs
    storage -- "rules, ApplyRefMovesAt" --> vcs
    vcs -- "types, sentinels, hashes" --> gitstore
```

- **Configuration.** The package reads no configuration; callers pass the values. They come from [`[vcs]`](../../../config-reference.md#vcs) (`subtree_max_files`, `subtree_max_file_bytes`, `subtree_max_bytes` and `subtree_max_path_bytes` for `SubtreeLimits`, `branch_name_max_bytes` for `ValidateBranchName`, `author_name` and `author_email` for `ResolveAuthor`) and [`[github]`](../../../config-reference.md#github) (`remote_stale_after` for `RemoteFreshness`).
- **Host resources.** None directly. `ApplyRefMovesAt` opens a bare repository on disk through the opener it is given.
- **Logging.** None. The rules are pure, and the store operations behind the interfaces trace in the adapter.

## Invariants and errors

- A branch name accepted by `ValidateBranchName` passes git's `check-ref-format --branch` rules, does not start with `refs/` and fits the configured length; a refusal wraps `ErrInvalidBranchName`.
- A scenario path is `.` or a clean relative slash path that every supported filesystem accepts; `""` is never the root. A refusal wraps `ErrInvalidScenarioPath`.
- A subtree accepted by `CheckPortability` holds only regular and executable files, can be checked out on ext4, APFS and NTFS without two entries merging, and can be hashed and stored by the adapter's tree builder; a refusal wraps `ErrUnsupportedContent`.
- `IsLFSPointer` recognises a Git LFS pointer from its first `LFSProbeBytes` bytes, so `domain/scenario/storage` refuses a pointer with `ErrUnsupportedContent` when it stages a subtree, instead of importing it as the file's content.
- The adapter's sentinels (`ErrRefChanged`, `ErrLimitExceeded`, `ErrOutcomeUnknown`, and the rest) are re-exported unchanged, so `errors.Is` matches either name.

## Tests

Tier 1 only, in `vcs_test.go`: table-driven cases for every rule, each portability refusal checked for its own reason and for whether it is a configured limit, the limit and freshness boundaries, hash ids against `git hash-object` and `git mktree`, and `ApplyRefMovesAt` over a fake opener. Tier 2 coverage of the store contract with the real adapter lives in the `orchestration/vcs` and `domain/scenario/storage` tests.
