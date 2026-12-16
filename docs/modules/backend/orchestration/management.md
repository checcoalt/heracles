# orchestration/management

## Purpose

`backend/orchestration/management` is the authoring surface: it creates, edits, imports, exports and deletes scenarios, manages the files under a scenario's `src/files/`, and serves the shared libraries (node types, protocol descriptors, VM disk images) and the tutorial catalog. It sits in the orchestration layer, beside the lifecycle surface `Control`, and shares with it only the per-scenario locks of [`sources`](sources.md) and a `RunningChecker`. Its caller is `api` (the Connect `ManagementService` and `TutorialService` handlers); `cmd/heracles` builds it. It calls the [`sources`](sources.md) coordinator around every access to a scenario's files, the [`storage`](../domain/scenario/storage.md) repository and type watcher, the pure decoders of [`domain/scenario`](../domain/scenario.md) and [`domain/openplc`](../domain/openplc.md), the [`domain/tutorial`](../domain/tutorial.md) catalog, and three collaborators behind interfaces: the version-control service as `RemovalGuard`, and the orchestrator as `RunningChecker` and `OpenPLCCompiler`.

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
        -watcher TypeWatcher
        -typeEvents EventBus
        -closed bool
        +Close() error
    }
    class uploads {
        -sessions map
        -limits ManagementConfig
        -now func
        +register(ctx, id, session)
        +get(ctx, id) uploadSession
        +take(ctx, id) uploadSession
    }
    class uploadSession {
        -kind UploadKind
        -target string
        -path string
        -file File
        -size int64
        -lastUsed Time
        +append(ctx, offset, chunk, limit) int64
        +discard() error
    }
    class vmLibrary {
        -dir string
        -maxBytes int64
        -detected vmImageCache
        +list(ctx) VMImage[]
        +checkNew(ctx, name)
        +storeStaged(ctx, path, name)
        +remove(ctx, name)
    }
    class RemovalGuard {
        <<interface>>
        +GuardRemoval(ctx, id, revision, token, requester, reason) string
    }
    class RunningChecker {
        <<interface>>
        +IsRunning(id) bool
    }
    class OpenPLCCompiler {
        <<interface>>
        +CompileOpenPLCProject(ctx, project) bytes
    }
    class DiskProbe {
        <<interface>>
        +DiskUsage(ctx, path) total, free
    }
    class KVMProbe {
        <<interface>>
        +KVMUsable(ctx) bool
    }
    class VMImageListing {
        +Images VMImage[]
        +FreeBytes uint64
        +MaxUploadBytes int64
        +TotalBytes uint64
        +Folder string
        +KVMUsable bool
    }
    class VMImage {
        +Name string
        +SizeBytes int64
        +ModifiedAt Time
        +UsedBy VMImageUser[]
        +Info vmimage.Info
        +Unreadable bool
    }
    class vmImageCache {
        -entries map name to detection
        +get(name, size, modified) Info, bool
        +put(name, size, modified, info)
        +retain(listed)
    }
    class VMImageUser {
        +Kind VMImageUserKind
        +ID string
        +Name string
    }
    VMImageListing *-- VMImage
    VMImage *-- VMImageUser
    Library ..> DiskProbe
    Library ..> KVMProbe
    Library *-- vmImageCache
    Management <|.. Library
    Library *-- uploads
    uploads o-- "0..max_upload_sessions" uploadSession
    Library ..> vmLibrary : builds from cfg
    Library ..> RemovalGuard
    Library ..> RunningChecker
    Library ..> OpenPLCCompiler
```

| Type | Role |
| :--- | :--- |
| `Management` | The authoring surface `api` depends on; `Library` is its only implementation, and the api tests use a fake. |
| `Library` | Holds the configuration, the shared source coordinator, the upload registry, the tutorial catalog and the node-type watcher started on first use. |
| `uploads`, `uploadSession` | The in-memory registry of open upload sessions under the `[management]` limits; a session is one staged file and the bytes received so far. |
| `UploadKind` | What a session's payload becomes on commit: a scenario import or a VM image. |
| `vmLibrary` | The `vm/` image library: its directory, the largest image it stores and the cache of what its images are. |
| `vmImageCache` | What each image is, by name, valid while the file keeps its size and modification time. In memory, guarded by a mutex, owned by the `Library`. |
| `VMImageListing` | What `ListVMImages` returns: the images, the library's folder as configured, the size and free space of its filesystem, the upload size limit and whether the host can run vm nodes under KVM. |
| `VMImage` | One image of the library: file name, size, modification time, its users, what its first bytes say (the embedded [`vmimage.Info`](../domain/vmimage.md): format, roles, problem, fix) and whether it could not be read. |
| `VMImageInspection` | What `InspectVMImage` returns for a file not uploaded yet: the `vmimage.Info` of its first bytes, and for its name the problem `BeginUpload` would refuse it with (empty when the name is valid and free) and whether that problem is a taken name. |
| `VMImageUser`, `VMImageUserKind` | One shared node type or scenario whose vm nodes name the image as disk or USB image: kind, id and display name. |
| `RemovalGuard`, `RunningChecker`, `OpenPLCCompiler`, `DiskProbe`, `KVMProbe` | The collaborators a delete, an OpenPLC variable listing and the VM image listing need, kept behind interfaces so the package does not import their owners (the host adapter's `Probe` is the `DiskProbe`, the [diagnostics](diagnostics.md) service is the `KVMProbe`). |

The exported errors (`ErrScenarioExists`, `ErrNodeTypeNotFound`, `ErrScenarioFileNotFound`, `ErrUploadOffset`, `ErrVMImageExists`, ...) are the sentinels `api` maps to Connect codes with `errors.Is`; several re-export the storage, tutorial (`ErrTemplateNotFound`, `ErrChapterNotFound`), openplc and deployment ones. `TutorialChapterImages(ctx, slug)` hands a chapter's slug to the catalog's `ChapterImages`, which reads the images the chapter cites. The per-function reference is in the doc comments of `backend/orchestration/management`.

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
        C->>L: restore placeholders from the stored topology
        C->>R: SaveTopology(ctx, id, topology)
        R-->>C: written
        C-->>L: new revision
    end
    L-->>API: revision or error
```

Every scenario operation is one coordinator call around one repository call. Reads (`GetTopology`, `GetScenarioFile`, `ListScenarioFiles`, `DownloadScenarioFile`) go through `Read`, writes through `Mutate` with a scope naming what they may change (the descriptor, or paths under `src/files/`), `CreateScenario` and an import through `Create`, `Delete` through `Remove`, and `Export` through `Snapshot`, whose archive streams after the lock is released and is deleted when the reader closes; it carries the scenario's secrets only when the caller asks for them. Node-type writes go through `UpdateCatalog`, because every scenario resolves its types against the library. The file operations map the storage file errors to this package's sentinels. `SecretKeysIn` reads the binding config keys the protocol library marks secret; the composition root hands it to the repository (`storage.WithSecretKeys`), so protocol credentials join the other secrets in the scenario's local metadata, out of `src/`.

### Upload sessions

```mermaid
flowchart TD
    B["BeginUpload(kind, target)"] --> T{target valid and free?}
    T -- no --> R1[refuse, nothing staged]
    T -- yes --> S[create staged file under upload_dir]
    S --> G{fewer than max_upload_sessions open?}
    G -- no --> R2["discard staging, ErrTooManyUploads"]
    G -- yes --> A["AppendUpload(offset, chunk)"]
    A --> O{at the current offset and within the caps?}
    O -- no --> R3[refuse, session unchanged]
    O -- yes --> W[write chunk, truncate back on failure]
    W --> A
    W --> C[CommitUpload]
    C --> K{kind}
    K -- VM image --> V[link staged file into vm_dir, or copy across filesystems]
    K -- scenario import --> I["Create(id): storage Import under the new id's lock"]
    V --> D[staged file removed, session ended]
    I --> D
```

A browser cannot stream a request body, so a large upload is a session of unary calls staged on disk. The target is checked at `BeginUpload`, so an upload that could never commit fails before any byte is sent; it is checked again at commit, where a scenario created meanwhile makes the import fail with `ErrScenarioExists`. A chunk is accepted only at the current offset and within `upload_chunk_bytes`, and the payload only within `vm_image_max_bytes` or `import_max_bytes`. A commit ends the session whether it succeeds or not. Every registry access first sweeps the sessions idle for longer than `upload_ttl`, and the staged files a previous process left once they are as old.

### Duplicating a scenario

```mermaid
sequenceDiagram
    participant L as Library
    participant C as sources.Coordinator
    participant R as storage.Repository
    L->>R: CheckImportTarget(new id)
    L->>C: SnapshotAt(source, expected)
    C-->>L: snapshot, source lock released
    L->>C: Create(new id)
    C->>R: Duplicate(snapshot, new id, name)
    R-->>C: published in one rename
    C-->>L: the copy's first revision
    L->>R: remove the snapshot
```

`DuplicateScenario` copies a scenario's sources under a new id and name. It reads a snapshot taken at the expected revision, as `Export` does, so the source may be running and a stale revision writes nothing. The source's lock is released before the new id's is taken, so two duplicates never wait on each other. The copy is what an export without secrets publishes: the descriptor and the scenario's own node types sealed, no stored value. It has a fresh instance identity, no link to a repository, no history and no runtime state, and it goes on referencing the shared node types instead of holding the copies the snapshot inlined. A taken id is `ErrScenarioExists`, an invalid one the refusal `CreateScenario` gives, an unknown source `fs.ErrNotExist`.

### Deleting a scenario

```mermaid
flowchart TD
    D["Delete(id, expected, token, session)"] --> L["Remove: lock id, check expected revision"]
    L --> RUN{registered in the runtime?}
    RUN -- yes --> E1[ErrScenarioRunning]
    RUN -- no --> G[RemovalGuard.GuardRemoval]
    G -- refused --> E2[guard's error, nothing removed]
    G -- accepted --> X[Repository.Delete]
    X --> OUT[return the recovery archive name, empty when none]
```

The running check and the guard run under the scenario's lock, so neither a deploy nor another writer can interleave. The guard refuses while another editing session or unsaved work is open and, for a scenario linked to a repository, writes a verified recovery archive first. Nothing on GitHub is touched.

### Watching the node-type library

The first `WatchNodeTypes` starts one `storage.TypeWatcher` and an [`EventBus`](events.md) that fans its events out; later calls only subscribe. Each subscriber receives the shared library's changes and the local type changes of its own scenario, until its context ends or the `Library` closes. After `Close`, a new watch is refused.

### Watching a scenario's saves

`WatchScenario(ctx, id, emit)` relays a [`sources`](sources.md) `Watcher` to `emit`: the current revision first, then one change per write that went through the coordinator (a topology, metadata or file write, a version-control operation, a library write that moved the revision), each with the areas it touched, coalesced while `emit` runs. It returns `sources.ErrScenarioRemoved` once the scenario is deleted, the context's error once it ends, and `emit`'s error as it is, and frees the watcher on every path. The bounds (16 watchers per scenario, 256 in all) are the coordinator's.

### Node ids

A node's `id` stays as the client sent it; a node without one is written with its name as id by `PutTopology` (`domain/scenario`), so a later rename keeps it. `DuplicateScenario` copies the descriptor, ids included: ids are unique per topology, not across scenarios. A node type's body never carries an id: `encodeType` drops the one a placed node sends, so `CreateNodeType`, `UpdateNodeType` and `RenderNodeType` ignore it.

### Rendering a node type

`RenderNodeType` returns the YAML `CreateNodeType` or `UpdateNodeType` would store for an id and a node, and writes nothing. It runs the save's own steps: `encodeType` restores the placeholders and renders the body, and `storage.RenderType` validates it and, for an existing custom type, carries its package catalog as an update keeps it. A definition a save refuses fails with the same error. The answer renders the node as it was sent, so a secret sent as the placeholder stays the placeholder and no stored value is returned. It takes no library lock, and does not check that the id is free or that a revision is current.

### Listing the VM images

`ListVMImages` reads the images of `vm_dir` (name, size, modification time), then looks for their users: the shared node types, built-in and custom, whose `vm` block names an image as `disk` or `usb_image`, and the scenarios whose nodes do once resolved against their types, so a node that overrides its type's `vm` block counts for the image it really boots. Each scenario is loaded once per call, under its source lock, as `ControlService.List` loads it; one that does not load is left out with a WARN line. A name under `files/` is the scenario's own file and matches no library image. An empty library skips the search. The listing also carries the library's folder as `vm_dir` names it, the size and free space of its filesystem, read through the `DiskProbe` (`DiskUsage`, the same call the `disk_space` readiness check makes), `vm_image_max_bytes`, and whether the host can run vm nodes under KVM.

For each image the listing says what the file is. It opens the file through an `os.Root` on `vm_dir`, reads at most its first 64 KiB (`vmimage.HeaderBytes`) and hands them to [`vmimage.Detect`](../domain/vmimage.md), which returns the format, the roles the file can fill, and a problem sentence with its fix when a role is missing. The whole image is never read.

```mermaid
flowchart TD
    A[directory entry] --> B{a link?}
    B -- yes --> C{resolves inside vm_dir?}
    C -- no --> U1[unreadable: link]
    C -- yes --> D
    B -- no --> D{regular file?}
    D -- no --> U2[unreadable: not a regular file]
    D -- yes --> E{cached at this size and time?}
    E -- yes --> R[cached Info]
    E -- no --> F[open under the root, read up to 64 KiB]
    F -- error --> U3[unreadable: cannot read]
    F --> G[vmimage.Detect]
    G --> H[cache by name, size, time]
    H --> R
```

A file the backend cannot judge never fails the listing. A link that dangles or leaves `vm_dir`, a pipe or another special file, and a file this process may not open are listed with `Unreadable` set, the format `Unknown` and a sentence saying what to do; an empty file and a header cut short come back from `Detect` as `Unknown` with their own sentence. A directory is still not an image.

The cache keeps one detection per image name with the size and modification time it was read at. A later listing reuses it without opening the file; an image whose size or time changed is read again, and one that left the directory loses its entry at the end of the listing. An unreadable outcome is not cached, because fixing a permission changes neither size nor time. A link is keyed by its target's size and time. The cache has no configuration key and is lost at restart. A file rewritten in place with the same size within the filesystem's time resolution keeps its old answer until its time moves.

The KVM answer comes from `KVMProbe`, the diagnostics service's `KVMUsable`: the judgment of the `kvm` readiness check on the KVM device, without the tun device. It runs on every listing and is not cached: it opens `/dev/kvm`, checks the API version and creates and drops an empty VM, or reads the CPU flags and the module list when the device cannot be opened.

### Judging a file before its upload

`InspectVMImage(name, header)` gives a client's upload preview the backend's own verdict. `header` is the file's first bytes, at most 64 KiB (`vmimage.HeaderBytes`): more fails with `ErrVMImageHeaderTooLong`. They go to `vmimage.Detect`, so the verdict is the one `ListVMImages` will show once the file is stored. `name` goes through the check `BeginUpload` runs for a vm image target (`checkNew`): a name that is empty, not a bare file name, starting with `.` or already an image's comes back in `NameProblem`, in the words of `BeginUpload`'s error, with `NameTaken` set for the last case, so the preview shows the verdict and the name's problem together. The only I/O is the `Lstat` of that name in the library; nothing is written and no upload session is opened. A library that cannot be looked into is an error.

### The image files of a scenario's vm nodes

`NodeVMImage(srcDir, name)` answers the orchestrator's check before a deploy ([orchestration](../orchestration.md), "Check before deploy"): what is the file a vm node names as `disk` or `usb_image`. A name under `files/` (`deployment.VMFilesPrefix`) is looked up under `srcDir`, the scenario's `src/` or a deploy's snapshot of it; any other name in the library. The file is opened as the listing opens it, through an `os.Root` on that folder, and only its first 64 KiB are read; a library image's detection comes from and goes to the listing's cache, while a scenario's own file is read on each call. A name with no file behind it is `ErrVMImageNotFound` (a library folder that does not exist holds no image). A directory, a link or a path that leaves the folder, and a file the server may not read come back `Unreadable` with the listing's sentences, never as an error.

### OpenPLC variables and the protocol library

`ListOpenPLCVariables` downloads the file under the scenario's lock, refuses one larger than `max_file_bytes`, compiles it through the `OpenPLCCompiler` when it is an Editor project, and lists the located variables of the resulting program. `ListNodeSignals` loads the scenario under its lock and reads one node's signals from its code at rest with `nodesignals.Of` over the scenario's `src/` (see [nodesignals](../domain/nodesignals.md)), compiling an Editor project the same way; a node the scenario lacks is `ErrNodeNotInScenario`, code that does not say (no constants, a malformed literal, an unreadable FMU or program, a legacy list that disagrees) is `ErrNodeSignals` wrapping why. `ListProtocolTypes` reads `protocol_types_dir` through an `os.Root` and decodes each `*.yaml` with `scenario.DecodeProtocolType`, sorted by id; a missing directory is an empty library, and one invalid descriptor fails the listing.

## Boundaries

- `config.toml`: [`[paths]`](../../../config-reference.md#paths) `scenarios_dir`, `node_types_dir`, `custom_node_types_dir` (the type watcher), `protocol_types_dir` and `vm_dir`; [`[management]`](../../../config-reference.md#management) `import_max_bytes`, `max_file_bytes`, `vm_image_max_bytes`, `upload_dir`, `upload_chunk_bytes`, `upload_ttl` and `max_upload_sessions`; [`[vcs]`](../../../config-reference.md#vcs) `subtree_max_files` (the entry cap of an import); [`[orchestration]`](../../../config-reference.md#orchestration) `event_buffer_size` (the type watcher and its bus).
- Host resources: the staged files under `upload_dir` (mode 0600), the images under `vm_dir` (published by hard link, mode 0644 so the QEMU process in the vm container can read them), the protocol descriptor directory, and one fsnotify watcher over the node-type directories. The scenario directories are reached only through `storage`.
- Logging: the package traces its own I/O at TRACE through the context logger, logs at DEBUG an expired upload session, a removed orphan, a cross-filesystem image copy, a VM image it cannot read and a VM image link it does not follow, and at WARN a staged file it cannot remove, a snapshot a duplicate cannot remove and a scenario the VM image listing cannot load. The api handlers log each request's outcome.

## Invariants and errors

- No read returns content mixed from two revisions, and no write succeeds against a revision other than the current one.
- A VM image is never visible under its name until complete, and an existing image is never overwritten.
- A duplicate appears only once complete, never overwrites a scenario, and never holds a stored secret of its source.
- `RenderNodeType` writes nothing and never returns a stored secret.
- A VM image name is a bare file name not starting with `.`; a directory under `vm_dir` is never listed or deleted as an image.
- The listing reads at most `vmimage.HeaderBytes` of an image, only through the `os.Root` of `vm_dir`: a link out of the library is never followed, and a special file is never opened for reading.
- An image that cannot be read or judged is one `Unreadable` or `Unknown` entry; the other images are listed normally.
- The detection cache is safe under concurrent listings and holds no entry for an image that is not listed.
- At most `max_upload_sessions` sessions are open; a session's staged file is removed on commit, abort or expiry.
- A failed chunk write is rolled back so the client can retry the same offset; a failed rollback is joined to the returned error.
- A missing scenario fails with `fs.ErrNotExist`, and a file path leaving `src/files/`, lexically or through a symlink, with `ErrScenarioFileUnsafe`, which `api` reports as an invalid argument.

## Tests

Tier 2 next to the sources, against a real `Library` over temporary directories with a real coordinator and repository and fake collaborators: one file per area (`management_test.go`, `duplicate_test.go` for duplicates and node-type rendering, `uploads_test.go` with an injected clock, `vmimages_test.go` (with the detection of each kind of file a library can hold, the cache and concurrent listings under the race detector), `protocoltypes_test.go`, `library_test.go`, `openplc_test.go`, `tutorials_test.go`), and `consistency_test.go` for revisions, stale writers, exports during writes and cancelled contexts, and `watch_test.go` for node ids through a save, a rename and a duplicate, and for `WatchScenario` over real writes and a delete. `tutorials_test.go` drives the tutorial surface over a fixture catalog, and loads the repository's `tutorials/` against the real `nodes/` library, requiring at least one chapter, every image a chapter cites served by `TutorialChapterImages` and every template it embeds loadable. The wire boundary is tested in `api`.

`vminspect_test.go` covers `InspectVMImage` (the verdict equals the header's detection, the name's problem is word for word `BeginUpload`'s error, the 64 KiB limit, nothing written) and `NodeVMImage` (library and `files/` names, missing files, a directory, links out of the folder, a file without permission, and the listing's cache).
