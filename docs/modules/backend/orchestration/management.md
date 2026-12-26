# orchestration/management

## Purpose

`backend/orchestration/management` is the authoring surface: it creates, edits, imports, exports and deletes scenarios, manages the files under a scenario's `src/files/`, and serves the shared libraries (node types, protocol descriptors, VM disk images) and the tutorial catalog. It sits in the orchestration layer, beside the lifecycle surface `Control`, and shares with it only the per-scenario locks of [`sources`](sources.md). Its caller is `api` (the Connect `ManagementService` and `TutorialService` handlers); `cmd/heracles` builds it. It calls the [`sources`](sources.md) coordinator around every access to a scenario's files, the [`storage`](../domain/scenario/storage.md) repository, the pure decoders of [`domain/scenario`](../domain/scenario.md) and [`domain/openplc`](../domain/openplc.md), the [`domain/tutorial`](../domain/tutorial.md) catalog, and its collaborators behind interfaces, among them the version-control service as `RemovalGuard` and the orchestrator as `OpenPLCCompiler`.

Every read of a scenario's sources returns the revision its content belongs to; every write requires the revision the caller last saw and returns the one it produced.

## Data model

```mermaid
classDiagram
    class Management {
        <<interface>>
    }
    class Library {
        -cfg AppConfig
        -sources Coordinator
        -uploads uploads
        -tutorials Catalog
    }
    class uploads {
        -sessions map
        -limits ManagementConfig
        +open(ctx, dir, size, commit) id
        +find(id) uploadSession
        +take(id) uploadSession
    }
    class uploadSession {
        -file File
        -size int64
        -received int64
        -commit commitFunc
        -expiry Timer
        +append(offset, chunk, limit)
        +discard(ctx)
    }
    class vmLibrary {
        -dir string
        -maxBytes int64
        +list(ctx) VMImage[]
        +checkNew(ctx, name)
        +publish(ctx, path, name)
        +remove(ctx, name)
    }
    class RemovalGuard {
        <<interface>>
        +GuardRemoval(ctx, id, remove)
    }
    class OpenPLCCompiler {
        <<interface>>
        +OpenPLCProgram(ctx, archive) bytes
    }
    class DiskProbe {
        <<interface>>
        +DiskUsage(ctx, path) total, free
    }
    class VMImageListing {
        +Images VMImage[]
        +FreeBytes uint64
        +MaxUploadBytes int64
        +TotalBytes uint64
        +Folder string
    }
    class VMImage {
        +Name string
        +SizeBytes int64
        +ModifiedAt Time
        +Info vmimage.Info
        +Unreadable bool
    }
    class VMImageUser {
        +Kind VMImageUserKind
        +ID string
        +Name string
        +Images string[]
        +LoadError string
    }
    VMImageListing *-- VMImage
    VMImageUser ..> VMImage : Images names
    Library ..> DiskProbe
    Management <|.. Library
    Library *-- uploads
    uploads o-- "0..max_upload_sessions" uploadSession
    Library ..> vmLibrary : builds from cfg
    Library ..> RemovalGuard
    Library ..> OpenPLCCompiler
```

| Type | Role |
| :--- | :--- |
| `Management` | The authoring surface `api` depends on; `Library` is its only implementation, and the api tests use a fake. |
| `Library` | Holds the configuration, the shared source coordinator, the upload registry and the tutorial catalog. |
| `uploads`, `uploadSession` | The in-memory registry of open upload sessions under the `[management]` limits; a session is one staged file, the size it will have, the bytes received so far, what its commit does and the timer that ends it. |
| `vmLibrary` | The `vm/` image library: its directory and the largest image it stores. |
| `VMImageListing` | What `ListVMImages` returns: the images, the library's folder as configured, the size and free space of its filesystem and the upload size limit. |
| `VMImage` | One image of the library: its name and what the file is (the embedded [`vmimage.File`](../domain/vmimage.md): size, modification time, format, roles, problem, fix, and whether it could not be read). |
| `VMImageUser`, `VMImageUserKind` | What `ListVMImageUsers` returns: one shared node type or scenario, its kind, id and display name, and the images its vm nodes name as disk, USB image or initrd; or `LoadError`, why it could not be read. |
| `RemovalGuard`, `OpenPLCCompiler`, `DiskProbe` | The collaborators a delete, a signal listing, an upload and the VM image listing need, kept behind interfaces so the package does not import their owners (the host adapter's `Probe` is the `DiskProbe`). |

The exported errors (`ErrScenarioExists`, `ErrNodeTypeNotFound`, `ErrScenarioFileNotFound`, `ErrUploadOffset`, `ErrVMImageExists`, ...) are the sentinels `api` maps to Connect codes with `errors.Is`; several, the file and node type errors among them, re-export the storage, tutorial (`ErrTemplateNotFound`, `ErrChapterNotFound`) and vmimage ones. `TutorialChapter(slug)` returns a chapter of the catalog with its text and images. The per-function reference is in the doc comments of `backend/orchestration/management`.

## Data flows

### A source write

```mermaid
sequenceDiagram
    participant API as api handler
    participant L as Library
    participant C as sources.Coordinator
    participant R as storage.Repository
    API->>L: PutTopology(ctx, id, expected, topology)
    L->>C: Mutate(ctx, id, expected, Descriptor scope, write)
    C->>C: lock scenario, compare expected with current revision
    alt revision missing or stale
        C-->>L: ErrRevisionRequired or ErrStaleRevision
    else current
        C->>R: SaveTopology(ctx, id, topology)
        R-->>C: written
        C-->>L: new revision
    end
    L-->>API: revision or error
```

Every scenario operation is one coordinator call around one repository call. Reads (`GetScenario`, `GetScenarioFile`) go through `Read`, `ListScenarioFiles` through `ReadState`, whose entries it filters, `DownloadScenarioFile`, which returns no revision, through `Access`, and writes through `Mutate` with a scope naming what they may change (the descriptor, or paths under `src/files/`; both for `RenameScenarioFile`, since the nodes that name a file follow it), `CreateScenario` and an import through `Create`, `Delete` through `Remove`, and `Export` through `Snapshot`, whose archive streams after the lock is released and is deleted when the reader closes; it carries the scenario's secrets only when the caller asks for them. Node-type writes take a lock of their own: a scenario never reads the library, so no scenario operation waits for them. The paths of the file operations are relative to `src/`, as `scenario.yaml` writes them, and the listing carries `max_file_bytes`, the largest file `PutScenarioFile` takes and `GetScenarioFile` reads. Protocol credentials join the other secrets in the scenario's local metadata, out of `src/`.

### Upload sessions

```mermaid
flowchart TD
    B["BeginImport(id, size) or BeginVMImageUpload(name, size)"] --> T{"target valid and free, size within its limit and the free space?"}
    T -- no --> R1[refuse, nothing staged]
    T -- yes --> G{fewer than max_upload_sessions open?}
    G -- no --> R2[ErrTooManyUploads]
    G -- yes --> S[create the staged file]
    S --> A["AppendUpload(offset, chunk)"]
    A --> O{at the current offset, within the chunk limit and the size, and written?}
    O -- no --> E[session ended, staged file removed]
    O -- yes --> A
    O -- yes --> C[CommitUpload]
    C --> K{whole?}
    K -- no --> E
    K -- "VM image" --> V[hard link to its name in vm_dir]
    K -- archive --> I["Create(id): storage Import under the new id's lock"]
    V --> E
    I --> E
```

A browser cannot stream a request body, so a large upload is a session of unary calls staged on disk: an archive in `upload_dir`, a disk image beside its library in `vm_dir`, under a hidden name (`.upload-`) the listing leaves out, so its commit is one link. The begin call takes the payload's exact size, so an upload that could never commit fails before any byte is sent: a target that is not valid or is taken, an image over `vm_image_max_bytes` or an archive over `import_max_bytes` (`ErrInvalidContent`), a disk without room (`ErrNoSpace`). The target is checked again at commit, where a scenario created meanwhile makes the import fail with `ErrScenarioExists`.

An upload that fails starts again: a chunk that is refused or cannot be written, a commit, whatever its outcome, and an abort each end the session and delete its bytes. So does a timer once the session has been idle for `upload_ttl`. One lock guards the registry and its sessions, so chunks are written one at a time; a commit runs outside it. Sessions live in memory: `NewLibrary` deletes what an earlier run staged in either directory.

What an archive may unpack to has the limits of any scenario's source, `[vcs]` `subtree_max_*`; in an archive, folders count as files. `CommitUpload` returns the names of the entries the import left out.

### Duplicating a scenario

```mermaid
sequenceDiagram
    participant L as Library
    participant C as sources.Coordinator
    participant R as storage.Repository
    L->>R: CheckFree(new id)
    L->>C: Snapshot(source)
    C-->>L: snapshot, source lock released
    L->>C: Create(new id)
    C->>R: Duplicate(snapshot, new id, name)
    R-->>C: published in one rename
    L->>L: remove the snapshot
```

`DuplicateScenario` copies a scenario, as it is at that moment, under a new id and name. It reads a snapshot, as `Export` does, so the source may be running. The source's lock is released before the new id's is taken, so two duplicates never wait on each other. The copy keeps the description, the icon and the stored secrets. It has a fresh instance identity, no link to a repository, no history and no runtime state. A taken id is `ErrScenarioExists`, an invalid one `ErrInvalidScenarioID`, an unknown source `fs.ErrNotExist`.

### Deleting a scenario

```mermaid
flowchart TD
    D["Delete(id, expected)"] --> L["Remove: lock id, check expected revision"]
    L --> G[RemovalGuard.GuardRemoval]
    G -- "deployed, or sending a push" --> E2[guard's error, nothing removed]
    G -- accepted --> X[Repository.Delete]
    X --> OUT[in the trash]
```

The guard runs under the scenario's lock, so neither a deploy nor another writer can interleave. The [version-control service](vcs.md#removal-guard) refuses a scenario that is deployed or is sending a push or a pull request. Nothing of the scenario is read, so one that does not load, or whose repository or journal is damaged, is deleted like any other. An open editor of the scenario learns of the deletion from its watch, and keeps what is on screen. Nothing on GitHub is touched. The scenario moves to the [trash](../domain/scenario/storage.md#trash): `ListTrash` lists it, `RestoreFromTrash` brings it back whole under a free id, taking that id's lock, and `PurgeFromTrash` removes it for good.

### Watching a scenario's saves

`WatchScenario(ctx, id, emit)` relays a [`sources`](sources.md) `Watcher` to `emit`: the current revision first, then the one after each write that went through the coordinator (a topology, metadata or file write, a version-control operation), the latest alone when several come while `emit` runs. It returns `sources.ErrScenarioRemoved` once the scenario is deleted, the context's error once it ends, and `emit`'s error as it is, and frees the watcher on every path.

### Node ids

A node's `id` stays as the client sent it; a node without one is written with its name as id by `PutTopology` (`domain/scenario`), so a later rename keeps it. `DuplicateScenario` copies the descriptor, ids included: ids are unique per topology, not across scenarios. A node type's body never carries an id: `scenario.EncodeType` drops the one a placed node sends, so `CreateNodeType` and `UpdateNodeType` ignore it.

### The user's node types

`CreateNodeType` and `UpdateNodeType` render the node with `scenario.EncodeType` and store the text under the library's lock; each returns the revision of what it wrote, which the next `UpdateNodeType` or `DeleteNodeType` must carry. The file is written whole, so comments and key order put in it by hand do not survive an update. `NodeTypeFile` returns the path and the text of a type's file as it is on disk, valid or not. All of them reach only the user's own types: a built-in id is `ErrNodeTypeNotFound`, or `ErrNodeTypeExists` where it would be taken.

A type may name files of a scenario (`files/plant.py`), as the built-in `plant` and `plc` do: the path is a convention each scenario that uses the type meets with a file of its own, and the [check before a deploy](../orchestration.md) reports one that does not.

### Listing the VM images

`ListVMImages` reads the images of `vm_dir`. For each it says what the file is, as [`vmimage.Read`](../domain/vmimage.md) judges it: its size and modification time, the format, the roles the file can fill, and a problem sentence with its fix when a role is missing. At most the first 64 KiB of an image are read. The listing also carries the library's folder as `vm_dir` names it, the size and free space of its filesystem, read through the `DiskProbe` (`DiskUsage`, the same call the `disk_space` readiness check makes), and `vm_image_max_bytes`. A folder that cannot be read, a missing one included, is a failure of the host.

A file the backend cannot judge never fails the listing. A link that dangles or leaves `vm_dir`, a pipe or another special file, and a file this process may not open are listed with `Unreadable` set, the format `Unknown` and a sentence saying what to do; an empty file and a header cut short come back from `Detect` as `Unknown` with their own sentence. A directory is not an image.

### Who uses the VM images

`ListVMImageUsers` returns the shared node types, built-in and custom, and then the scenarios whose vm nodes name an image as `disk`, `usb_image` or `initrd`, each with those names. It is a call of its own because it loads every scenario, each once and under its source lock, while a picker of images needs none of that. A type that cannot be used and a scenario that does not load are listed with the reason: they may use any image, so a client calls an image unused only when there are none of them. A name under `files/` is the scenario's own file, never an image of the library. The scenarios are read as they are saved, without the trash, so an image that a running scenario mounts and its saved sources do not name has no user.

`DeleteVMImage` removes any image the listing shows, by its exact name; every other name is `ErrVMImageNotFound`. It does not look for users.

### Node signals and the protocol library

`ListNodeSignals` returns, for every node of a scenario or for the one it is given, the signals its code declares or the problem that keeps it from saying (see [nodesignals](../domain/nodesignals.md)). The scenario is loaded and the code read under its lock; an OpenPLC Editor project is compiled through the `OpenPLCCompiler` after the lock is released, so a save never waits for it. A node the scenario lacks is `ErrNodeNotInScenario`, and a failure of the host, such as a Docker daemon the compile cannot reach, fails the call. `NetworkScript` returns the script a deploy runs on a network node with a given device configuration, from the deploy's own renderer ([render](../schema/render.md)): the configuration is checked as a save checks it, a refusal being `ErrInvalidContent`, and each secret field is `[REDACTED]` in the script, while the custom lines are as written. `ProtocolTypes` returns the protocol descriptors the [repository](../domain/scenario/storage.md) was built with, sorted by id.

## Boundaries

- `config.toml`: [`[paths]`](../../../config-reference.md#paths) `scenarios_dir`, `node_types_dir`, `custom_node_types_dir` and `vm_dir`; [`[management]`](../../../config-reference.md#management) `import_max_bytes`, `max_file_bytes`, `node_code_max_bytes`, `vm_image_max_bytes`, `upload_dir`, `upload_chunk_bytes`, `upload_ttl` and `max_upload_sessions`; [`[vcs]`](../../../config-reference.md#vcs) `subtree_max_*` (the limits of an import).
- Host resources: the staged files under `upload_dir` and `vm_dir` (mode 0600) and the images under `vm_dir` (published by hard link, mode 0644 so the QEMU process in the vm container can read them). The scenario directories are reached only through `storage`.
- Logging: the package traces its own I/O at TRACE through the context logger, logs at DEBUG an expired upload session, and at WARN a staged file it cannot remove. The api handlers log each request's outcome.

## Invariants and errors

- No read returns content mixed from two revisions, and no write succeeds against a revision other than the current one.
- A VM image is never visible under its name until complete, and an existing image is never overwritten.
- A duplicate appears only once complete and never overwrites a scenario.
- An image is known to be unused only when every node type and every scenario was read: `ListVMImageUsers` lists one that does not load, with the reason.
- An upload gives an image a bare file name of at most 255 bytes, not starting with `.`, with no slash, backslash or control character and no space at its ends; `DeleteVMImage` takes any name the listing shows. A directory under `vm_dir` is never listed or deleted as an image.
- An image that cannot be read or judged is one `Unreadable` or `Unknown` entry; the other images are listed normally.
- At most `max_upload_sessions` sessions are open; a session's staged file is removed when the session ends, or at the next start.
- A missing scenario fails with `fs.ErrNotExist`, and a path that names no entry of `src/files/` with `ErrScenarioFileUnsafe`, which `api` reports as an invalid argument.
- What a caller asked to store and is refused (a definition or an archive that does not validate, an invalid image name, a chunk or a payload over its limit) is `ErrInvalidContent`; a failure of the host carries no sentinel of this package.

## Tests

Tier 2 next to the sources, against a real `Library` over temporary directories with a real coordinator and repository and fake collaborators: one file per area (`management_test.go`, `duplicate_test.go` for duplicates, `uploads_test.go`, whose expiry runs on a synthetic clock, `vmimages_test.go` (with the detection of each kind of file a library can hold, and concurrent listings), `protocoltypes_test.go`, `secrets_test.go`, `signals_test.go`, `tutorials_test.go`), and `consistency_test.go` for revisions, stale writers, exports during writes and cancelled contexts, and `watch_test.go` for node ids through a save, a rename and a duplicate, and for `WatchScenario` over real writes and a delete. `tutorials_test.go` drives the tutorial surface over a fixture catalog, and loads the repository's `tutorials/` against the real `nodes/` library, requiring at least one chapter, every image a chapter cites served by `TutorialChapterImages` and every template it embeds loadable. The wire boundary is tested in `api`.
