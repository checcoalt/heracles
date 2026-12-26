# runners/openplc-runner

## Purpose

`runners/openplc-runner` builds `heracles/openplc-runner`, the image every `openplc` node runs: the
upstream OpenPLC Runtime v4, pinned by digest, with the Heracles bridge loaded as one of its Python
plugins. The runtime runs the author's IEC 61131-3 program unchanged; the bridge runs the
node-runner's protocol stacks and field-bus client (`runners/node-runner/src/runner/openplc.py`)
over the PLC's image table, so an openplc node speaks the same protocols and joins the same field
bus as a `controller` node. The image also carries the OpenPLC Editor, whose headless CLI compiles
an Editor project into the program the runtime runs. The backend's
[`domain/deployment`](../backend/domain/deployment.md) builds the image, starts the containers,
mounts each node's spec, provisions the program through the runtime's REST API, and runs the
one-shot compile containers. The folder holds five files: the `Dockerfile`, the plugin entry points
`heracles_bridge.py`, the native reader `image_read.c`, the build-time source patcher
`patch_runtime.py` and the Docker health check `healthcheck.py`.

## Data model

```mermaid
classDiagram
    class heracles_bridge {
        +init(capsule) bool
        +start_loop() int
        +stop_loop() bool
        +cleanup()
        -_bridge: Bridge
    }
    class Bridge {
        <<runner.openplc>>
        +start()
        +stop()
        -_write_health(running)
    }
    class BufferAccessTable {
        <<runner.openplc>>
        +read(address) int
        +write(address, raw)
    }
    class NativeImageReader {
        <<runner.openplc>>
        +read(args, address) int
    }
    class heracles_image_read {
        <<image_read.c>>
        lock, unlock, table, count, index, width, result
    }
    class HealthRecord {
        <<JSON file>>
        running: bool
        at: monotonic seconds
        max_age: seconds
        error: string
    }
    class healthcheck {
        +has_bridge(spec_path) bool
        +bridge_healthy(health_path, now) bool
        +api_healthy(url) bool
        +main() int
    }
    heracles_bridge --> Bridge : builds and drives
    Bridge --> BufferAccessTable : reads and writes the image
    BufferAccessTable --> NativeImageReader : reads
    NativeImageReader --> heracles_image_read : ctypes
    Bridge --> HealthRecord : writes
    healthcheck --> HealthRecord : reads
```

| Item | Role |
| :--- | :--- |
| `heracles_bridge.py` | The four entry points the runtime calls on a Python plugin. It builds `runner.openplc.Bridge` over the runtime's `SafeBufferAccess` and translates its errors into the return values the runtime checks. |
| `image_read.c` | `heracles_image_read`: takes the runtime's image lock, copies one located cell of 1, 2, 4 or 8 bytes, releases the lock. Built into `/usr/local/lib/libheracles_image_read.so`. |
| `patch_runtime.py` | Edits the runtime's source tree at image build: the plugin list, the two places that disable plugins on an upload, and the scan watchdog. |
| `healthcheck.py` | The image's `HEALTHCHECK`: exit 0 when healthy, 1 otherwise. |
| Health record | `/run/heracles-bridge-health.json`, written atomically by the bridge and read by the health check. |

## Data flows

### Image build

```mermaid
flowchart LR
    subgraph lock["lock: UV_IMAGE"]
        L1["uv export of node-runner/uv.lock, with hashes"]
    end
    subgraph iec["iec61850-builder: pinned runtime"]
        I1["node-runner/iec61850/build.sh: libiec61850 and pyiec61850"]
    end
    subgraph editor["editor: DEBIAN_IMAGE"]
        E1["curl the Editor AppImage, sha256 check, unpack"]
    end
    subgraph final["final: pinned runtime"]
        F1["Electron libraries, /opt/openplc-editor"]
        F2["venvs/heracles_bridge: pip --require-hashes, runner package"]
        F3["pyiec61850, libiec61850, ldconfig"]
        F4["cc image_read.c"]
        F5["heracles_bridge.py, patch_runtime.py, cmake --build plc_main"]
        F6["healthcheck.py, HEALTHCHECK"]
        F1 --> F2 --> F3 --> F4 --> F5 --> F6
    end
    L1 --> F2
    I1 --> F3
    E1 --> F1
```

The build context is `runners/` as a whole, so the bridge installs the very node-runner source and
locked dependencies every other simulated node runs; `runners/.dockerignore` keeps the other
runners and tooling output out. The bridge's virtual environment lives on the runtime's own
interpreter, because the runtime loads plugins into its own process; the `runner` package is
copied into the venv's `site-packages`, the only directory of the venv the runtime puts on
`sys.path`. pyiec61850 is a compiled extension, so it is built on the runtime image, against the
same interpreter. That interpreter has the GIL, unlike the node-runner image's free-threaded one;
moving the bridge off it would mean rebuilding the runtime against a free-threaded libpython, a
step deferred until the end-to-end measurements show the GIL matters there. The Editor is fetched by a `RUN` rather than `ADD <url>`: the backend's builder
re-downloads a remote `ADD` source on every build to compute its cache key, while a `RUN` is cached
by its text, which pins the URL and the digest. The C helper is compiled with
`-Wall -Wextra -Werror`.

### PLC lifecycle and the bridge

```mermaid
sequenceDiagram
    participant R as OpenPLC runtime
    participant P as heracles_bridge
    participant B as runner.openplc.Bridge
    participant H as health record
    R->>P: init(capsule)
    alt no spec at /heracles/spec.json
        P-->>R: True, bridge idle
    else spec mounted
        P->>B: Bridge(BufferAccessTable(SafeBufferAccess), spec, HEALTH_PATH)
        P-->>R: True, or False on bad buffers or spec
    end
    R->>P: start_loop()
    P->>B: start()
    B-->>P: returns at the node's first step
    P-->>R: 0, or 1 on a failed assembly
    loop every step, at most once a second
        B->>H: running, at, max_age
    end
    R->>P: stop_loop() on PLC stop or program upload
    P->>B: stop()
    B->>H: running false
    P-->>R: True
    R->>P: cleanup() on unload
```

The runtime starts the PLC's scan on the thread that called `start_loop`, right after it returns.
The program it has built stays in the container: when the container starts again, the runtime loads it and
starts it by itself (`plc_main` ends its boot with the transition to running).
Since `Bridge.start` returns only at the node's first step on the scenario's start grid, the PLC's
first scan follows the scenario's common start instant. The scan itself stays OpenPLC's: the
bridge's own loop only syncs the field bus and the protocol stacks with the image table, every
`openplc.step` of the node, or `deployment.openplc_step` by default. The bridge's documented
errors (a bad spec, unusable buffers, a failed assembly) never propagate into the runtime: they
become return values and a line on the runtime's standard error, prefixed `heracles_bridge:`.

### Reading the image table

```mermaid
sequenceDiagram
    participant T as bridge thread
    participant N as NativeImageReader
    participant C as heracles_image_read
    participant R as runtime image lock
    T->>N: read(runtime_args, address)
    N->>N: bounds check of index and bit against buffer_size
    N->>C: lock, unlock, table, count, index, width
    C->>R: lock()
    C->>C: table[index], NULL means unmapped
    C->>C: copy the cell, zero-extended to 64 bits
    C->>R: unlock()
    C-->>N: 0 or -1
    N-->>T: raw value, or OpenPLCError
```

The runtime's PLC tasks wait on the same image lock. Locking from Python and unlocking in a later
Python call would leave the lock held while the interpreter switches to another thread, stalling
the PLC's scan; one C call holds it only for the pointer lookup and the copy. `NativeImageReader`
validates the address against the runtime's `buffer_size` before the call (a bit address indexes
eight pointers per byte); the C function rejects a NULL callback, table or result, an index past
`count` and a width other than 1, 2, 4 or 8 without taking the lock. Writes go through the
runtime's own `SafeBufferAccess`. A value from the field bus or from a client stops at the limits of
the variable's IEC type, as an analog module's does, and a `REAL` overflows to infinity; an
`openplc point failed` line says when that starts and `openplc point recovered` when it ends.

### Patching the runtime

`patch_runtime.py` runs once, in the runtime's working directory, before `plc_main` is rebuilt.
Every edit names the exact upstream text it replaces and exits non-zero unless that text occurs
exactly once, so an upstream change fails the image build instead of producing a half-patched
runtime. The plugin list is checked the same way: it must hold the three plugins to remove and must
not already name the bridge.

| Edit | Upstream file | Why |
| :--- | :--- | :--- |
| Remove the `modbus_slave`, `modbus_master` and `opcua` plugins; append the bridge, enabled, with an empty `heracles_bridge.json` | `plugins_default.conf` | The runtime loads every Python plugin into one interpreter, where their pinned libraries (a different pymodbus) would replace the bridge's. Heracles serves every protocol through the bridge. |
| Skip the bridge when disabling plugins on a program upload | `webserver/plugin_config_model.py`, `webserver/plcapp_management.py` | The runtime disables every plugin whose configuration the uploaded project does not carry, and an Editor project never carries the bridge's. |
| Time a stuck scan on the monotonic clock | `core/src/plc_app/plc_state_manager.cpp` | Upstream counts dispatcher ticks; after the host pauses the process (a paused virtual CPU), the dispatcher replays the missed ticks at once and stops a healthy PLC. The stop message reports the scan's age, the limit, the dispatcher's lateness and the worker's state. |
| Record each worker's progress stage in a new `phase` field | `plc_state_manager.h`, `plc_state_manager.cpp` | Ten stages of the worker loop, reported by the watchdog's stop message. |

### Health check

```mermaid
flowchart TD
    A["spec at /heracles/spec.json with an openplc block?"] -->|yes| B["health record exists?"]
    A -->|no| F["GET https://127.0.0.1:8443/api/version, certificate not verified"]
    B -->|no| U["exit 1"]
    B -->|yes| C["running, no error, age between 0 and max_age?"]
    C -->|yes| H["exit 0"]
    C -->|no| U
    F -->|200| H
    F -->|other status or unreachable| U
```

A node whose spec configures the bridge is healthy only while the bridge keeps exchanging I/O: the
bridge refreshes the record after a successful step, at most once a second, with `max_age` set to
five steps and at least two seconds, and writes `running: false` when its run ends. Both sides use
`time.monotonic()`, the host-wide monotonic clock. A stopped PLC (by an upload, or by the operator)
therefore reads as unhealthy until it runs again. A bare runtime, with no spec mounted, is healthy
while its REST API answers 200. A spec or record that cannot be read or parsed makes the check
exit 1, never a traceback. Docker runs the check every 2 s, with a 3 s timeout, 2 retries and a
120 s start period; the backend reports the result through the container's state.

## Boundaries

```mermaid
flowchart TB
    subgraph backend
        DEP["domain/deployment: build, run, provision, compile"]
    end
    subgraph image["heracles/openplc-runner container"]
        RT["OpenPLC runtime: plc_main, REST API on 8443"]
        BR["heracles_bridge plugin"]
        NR["runner package: Bridge, protocol stacks, field-bus client"]
        IR["libheracles_image_read.so"]
        ED["OpenPLC Editor CLI"]
        HC["healthcheck.py"]
    end
    DEP -->|"spec at /heracles/spec.json"| BR
    DEP -->|"create user, upload, start over HTTPS"| RT
    DEP -->|"one-shot: runner.openplc_compile"| ED
    RT --> BR --> NR --> IR
    NR -->|"field bus, protocol traffic"| OUT["scenario network and host front"]
    HC --> RT
```

- **Configuration.** The image reads no `config.toml` key itself. The backend builds it from
  `[deployment.images.openplc]` and passes `openplc_step` into each node's spec; see [`[deployment]`](../../config-reference.md#deployment).
- **Contract with the backend.** The spec path (`/heracles/spec.json`), the REST API's port
  (8443), the bridge venv's interpreter (`/workdir/venvs/heracles_bridge/bin/python`) and the
  Editor's path (`/opt/openplc-editor/open-plc-editor`) are fixed in the image and mirrored by
  `backend/domain/deployment` and `runner.openplc_compile`.
- **Contract with the runtime.** The plugin list format, the plugin entry points and their return
  values, the `shared` package (`SafeBufferAccess`, `safe_extract_runtime_args_from_capsule`), the
  plugin arguments' `image_lock`, `image_unlock`, `buffer_size` and cell tables, and the source
  lines `patch_runtime.py` edits all belong to the pinned runtime.
- **What the bridge exposes.** Only the located variables the spec's `io` map names, through the
  protocol bindings of its spec. The backend derives that map from the program (every supported
  located variable, under its name in lower case, typed `address:TYPE`) unless the node
  authors its own; a Modbus binding with `register_map: openplc` serves them at
  OpenPLC's own Modbus addresses. The runtime's REST API stays reachable on the scenario
  network, as upstream ships it.
- **Host resources.** None directly: the container runs as root with the capabilities the backend
  grants an openplc node. Inside it the image writes `/run/heracles-bridge-health.json` and logs to
  the runtime's standard error.

### Pinned upstream and licenses

| Component | Pin | License |
| :--- | :--- | :--- |
| OpenPLC Runtime | `ghcr.io/autonomy-logic/openplc-runtime:v4.3.0`, by digest | GPLv3 |
| OpenPLC Editor | `v4.3.2` release AppImage, by sha256 | the license shipped with the release |
| libiec61850, mbedtls | `v1.6.1`, `v3.6.0`, by tag and commit, built by `runners/node-runner/iec61850/build.sh` | GPLv3; Apache 2.0 or GPLv2+ |
| uv (lock stage), Debian (editor stage) | `python3.13-bookworm-slim` and `bookworm-slim`, by index digest | not shipped in the final image |

Every pin of the `Dockerfile` is an `ARG` with the pinned default (`OPENPLC_RUNTIME`, `UV_IMAGE`,
`DEBIAN_IMAGE`, `OPENPLC_EDITOR_VERSION`, `OPENPLC_EDITOR_SHA256`, and `LIBIEC61850_VERSION`,
`LIBIEC61850_COMMIT`, `MBEDTLS_VERSION`, `MBEDTLS_COMMIT`, which `build.sh` reads from its
environment). An entry in `[deployment.images.openplc.build_args]` (see
[`[deployment]`](../../config-reference.md#deployment)) overrides one of them when the backend builds
the image. `backend/domain/deployment/buildargs_test.go` checks `build.sh`'s own fallbacks against the
`Dockerfile`.

The runtime refuses programs built by a different toolchain (v4.1 replaced MatIEC with STruC++), so
a scenario's compiled `program.zip` is tied to this runtime; v4.3.0 runs what Editor v4.3 compiles,
which is why the two are pinned together and bumped together.

The image combines Heracles code (AGPLv3) with GPLv3 components: the bridge and the `runner`
package run inside the runtime's process, and `patch_runtime.py` modifies the runtime's source
before rebuilding it. Section 13 of both licenses allows this combination; each part keeps its own
license. Heracles publishes the `Dockerfile` and the patch script, not the image: every host builds
its own. Whoever distributes a built image distributes GPLv3 binaries, including a modified
`plc_main`, and must offer their corresponding source. The image already holds the runtime's
source tree, patched, next to the build.

## Invariants and errors

- A changed upstream fails the image build: every source edit and the plugin list check exit
  non-zero with the file and the missing text.
- The bridge's documented errors never raise into the runtime: `init` answers False, `start_loop`
  answers 1, and the reason is printed to standard error. Without a spec, the bridge stays idle
  and the runtime runs as upstream ships it.
- The bridge stays enabled across program uploads, and restarts with every PLC start.
- The image lock is held only inside `heracles_image_read`, and is always released once taken; an
  invalid argument never takes it, an unmapped cell leaves the result unchanged.
- The health check exits only 0 or 1.

## Tests

T1 and T2 tests live with the node-runner, in `runners/node-runner/tests/`:
`test_openplc_patch_runtime.py` (every edit and every refusal, against a stand-in upstream tree),
`test_openplc_native_read.py` (`image_read.c` compiled with the image's flags, called directly and
through `NativeImageReader`), `test_openplc_plugin.py` (the entry points against a stub `shared`
package) and `test_openplc_healthcheck.py` (the health record the real `Bridge` writes, and a
self-signed HTTPS stand-in for the REST API). The image build and the patched `plc_main` are
exercised only by the backend's openplc integration tests, which need Docker.
