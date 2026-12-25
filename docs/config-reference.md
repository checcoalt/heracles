# Configuration reference (config.toml)

`config.toml` holds every configurable value of the backend: timeouts, polling intervals, image tags, paths and numeric limits. Service code contains no such literals. The [config](modules/backend/config.md) package reads the file into typed structures, validates it, and writes it back.

The file carries no per-key comments: the backend rewrites it whole when a setting is saved, and hand-written comments would not survive. This page documents every key instead. Quality-gate thresholds are not here; they live in `quality.toml` (see [Quality gate](quality.md)).

**Conventions.** Durations use Go's syntax (`"500ms"`, `"5s"`, `"1h"`). *Default* is the value in the repository's `config.toml`. *Positive* means greater than zero. A table or key the backend does not model is ignored. A validation error names the key, as `config: <table>.<key> ...`.

## How the file is found and loaded

### Which file

The `heracles` binary takes two flags:

- `-config <path>` uses that file, with no home;
- without it, the data home is `$HERACLES_HOME`, or `~/.heracles` when unset, and the file is `<home>/config.toml`.

Relative paths in the file resolve against the process's working directory, which the binary assumes is the Heracles checkout (or the container's working directory).

### First run

When `<home>/config.toml` does not exist, it is created from the checkout's `config.toml` with the home layout resolved into it:

- `paths.scenarios_dir` becomes `<home>/scenarios`, `paths.custom_node_types_dir` `<home>/nodes/custom`, `paths.vm_dir` `<home>/vm`, and `management.upload_dir` `<home>/uploads`;
- a relative entry of `vcs.local_repository_roots` and a relative `wireless.work_dir` become `<home>/<value>`; absolute ones are kept.

The scenarios, custom node types, VM and repository root directories are created empty, and the checkout's `custom-node-examples/`, when present, is copied into the custom node-type directory. The built-in node types, protocol descriptors, tutorials and frontend build keep their checkout-relative paths, so they follow the running version.

### Several instances on one host

Instances of different homes may share one host and one Docker daemon, for example two `HERACLES_HOME`s, or the e2e suite's backend next to a running one. Each instance has a home id: the first 8 hex digits of the SHA-256 of the absolute `paths.scenarios_dir` (`<home>/scenarios` for a home). No key sets it, and nothing is stored: the same home always gets the same id, natively or in the container image. It appears in:

- the `heracles.home=<id>` label of every container and scenario network the instance creates;
- their names, `heracles-<id>-<scenario>-<node>` and `heracles-<id>-<scenario>-net`, so two homes may run scenarios of the same id;
- the nftables table holding its rules, `heracles-<id>` in each family.

At startup an instance removes only its own home's containers, networks and table. Containers and networks without the label, made by an older binary, are kept with one warning that counts them; remove them on the Docker page once no older instance runs. Another home's firewall table is dropped only when that home owns no container or network on the host. Moving a home, or changing `paths.scenarios_dir`, changes the id: the old resources then show on the Docker page as another home's. Two instances must not share one scenarios directory: they would share the id and sweep each other's containers. Nor one `paths.vm_dir` or `management.upload_dir`: each deletes at startup the uploads it finds there, the other's running ones included.

Host resources that are not named per scenario are not partitioned: a hardware-in-the-loop device or host port, and the `mac80211_hwsim` radios of wireless scenarios, can serve one instance at a time.

### Keys a file lacks

A file may set only some keys. At startup the backend reads the checkout's `config.toml` first, then the chosen file over it:

- A key the file lacks takes the checkout's value; for a home, the one a new home gets, directories resolved into it. A newer version can so add keys without the file changing.
- A key the file sets replaces the default whole, a list and an empty list included. An invalid value is never replaced: that stays a validation error naming the key.
- `[hardware.ports]`, `[hardware.devices]` and `[deployment.build_args.<image>]` have no defaults: they are the user's own, and only the chosen file declares them.

The backend changes the file only when a setting is saved. It then writes the whole configuration, defaults included, to a temporary file renamed into place: a table it does not model, such as one an earlier version wrote, goes with that write. A symlinked file keeps its link; a dangling link is refused. When two processes save at the same moment the last one wins, so stop Heracles before editing the file by hand.

### `.env` file

Next to the chosen `config.toml`, the backend reads an optional `.env` file of `KEY=VALUE` lines (an `export ` prefix and one pair of surrounding quotes are allowed). It is meant for the variables the backend reads from its environment (`DOCKER_HOST`, the proxy variables with `github.use_environment_proxy`, `NO_COLOR`), especially under `sudo`, which resets the environment. A variable already in the environment is not overwritten; blank lines and lines starting with `#` are skipped; a missing file is not an error, a malformed line is.

### Reading and editing at run time

- `GetConfig` returns the saved configuration and the one the process runs with, fixed at startup but for the commit author, each as dotted keys and their values, and the build arguments the framework images' Dockerfiles declare.
- `PutConfig` takes scalar edits by dotted path (`logging.level`), list edits and entry removals. A map entry is addressed by the rest of the path (`hardware.ports.uplink-a`, dots included), and added when missing; a removal names a map entry. The result is validated, then saved atomically.
- Every key is editable this way, including those that decide what the host exposes (`api.address`, `api.cors_origin`, `api.allowed_origins`, `deployment.bind_mount_allowlist`, `deployment.dns_blackhole`, `deployment.published_port_address`, `observer.model_proxy.listen`, `vcs.local_repository_roots`, ...). The API has no authentication: whoever reaches it can widen the host's exposure.
- An edit changes the file only. Every value is fixed at startup, so it takes effect at the next start. The commit author (`vcs.author_name`, `vcs.author_email`) alone is read as saved: the next commit uses it.

## `[paths]`

Filesystem locations. All are required except `frontend_dist_dir`.

| Key | Default | Description |
| :--- | :--- | :--- |
| `scenarios_dir` | `"scenarios"` | Root of every scenario (`<id>/{src,dist,var}`). Created at startup when missing, if its parent directory exists; Heracles does not start without it. In Docker, it must be under the home, the one directory the container shares with the host. Its absolute path also gives the instance its home id (see [Several instances on one host](#several-instances-on-one-host)). |
| `node_types_dir` | `"nodes"` | Read-only catalog of built-in node types (`<category>/<id>.yaml`). It must exist. |
| `custom_node_types_dir` | `"custom-nodes"` | Writable directory of user-authored node types (`<id>.yaml`), listed with the built-in ones. A directory inside `node_types_dir` is refused. An id a built-in type has cannot be used. |
| `protocol_types_dir` | `"protocols"` | Protocol descriptors (`<id>.yaml`) a node's protocol binding references by id. Read at startup; a missing or invalid one stops the start. |
| `vm_dir` | `"vm"` | Library of disk images `vm` nodes mount. Created at startup like `scenarios_dir`; without it no `vm` node starts, and everything else does. |
| `frontend_dist_dir` | `"frontend/dist"` | Built frontend served at `/`. Empty serves no site; the API and WebSockets still run. |
| `tutorials_dir` | `"tutorials"` | Read-only tutorial catalog: chapters and the scenario templates they embed. Loaded at startup. |

## `[orchestration]`

All values positive.

| Key | Default | Description |
| :--- | :--- | :--- |
| `event_buffer_size` | `64` | Events a slow subscriber of a scenario's event stream may fall behind before newer events are dropped; the buffered ones are kept. |
| `teardown_timeout` | `"60s"` | Budget for tearing down every running scenario at exit. |
| `evidence_timeout` | `"30s"` | Budget for copying a scenario's observed files out of its containers at teardown. |
| `source_lock_warn_after` | `"5s"` | Wait for a scenario's sources (or the node-type library) after which a `WARN` names the holder. |

## `[api]`

The control-plane HTTP server.

| Key | Default | Description |
| :--- | :--- | :--- |
| `address` | `"127.0.0.1:8080"` | Listen address, `host:port`, with a port number and an IP literal or an empty host (every interface); a host name is refused. Required. The API has no authentication: binding a non-loopback address exposes it to the network. |
| `read_header_timeout` | `"5s"` | Time a client may take to send its request headers. Positive. |
| `shutdown_timeout` | `"10s"` | Grace for in-flight requests and streams at shutdown. Positive. |
| `idle_timeout` | `"120s"` | Idle keep-alive connections are closed after this. Positive. |
| `cors_origin` | `""` | The one browser origin allowed to call the API cross-origin. Empty disables CORS handling; otherwise an exact origin (below), never `*`. |
| `allowed_origins` | the local origins of ports 8080 and 5173, on `localhost` and `127.0.0.1` | Exact browser origins of a personal local installation. Effective only while the GitHub integration is enabled: the server then refuses any request whose `Host` or `Origin` is not one of them. Validated whether or not the integration is enabled. |

An **exact origin** is `http` or `https`, a host (a DNS name or an IP literal) and an optional port from 1 to 65535, and nothing else: no path (not even `/`), query, fragment, credentials, wildcard, `null`, IPv6 zone or IPv4-mapped IPv6 address. Scheme and host are compared case-insensitively and a default port is dropped.

## `[deployment]`

Node containers.

| Key | Default | Description |
| :--- | :--- | :--- |
| `runner_image` | `"heracles/node-runner:latest"` | Image of plant and controller nodes. Required. |
| `runner_context` | `"runners/node-runner"` | Build context of `runner_image`, built when the daemon lacks it. Required. |
| `qemu_image` | `"heracles/qemu-runner:latest"` | Image of `vm` nodes. Required. |
| `qemu_context` | `"runners/qemu-runner"` | Build context of `qemu_image`. Required. |
| `frr_image` | `"heracles/frr:latest"` | Base image of routing `network` nodes: FRR built without POSIX capabilities. Required. |
| `frr_context` | `"runners/frr"` | Build context of `frr_image`. Required. |
| `openplc_image` | `"heracles/openplc-runner:latest"` | Image of `openplc` nodes: OpenPLC Runtime v4 with the Heracles bridge. Always built, never pulled. Required. |
| `openplc_context` | `"runners"` | Build context of `openplc_image`. Required. |
| `openplc_dockerfile` | `"openplc-runner/Dockerfile"` | Dockerfile of `openplc_image`, a path inside `openplc_context` (no `..`, not absolute). Empty uses the context's own `Dockerfile`. |
| `openplc_step` | `"100ms"` | How often an `openplc` node's bridge syncs the field bus, unless the node sets its own step. Positive. |
| `openplc_compile_timeout` | `"120s"` | Budget of one OpenPLC Editor project compile; one with no result by then is a problem of its node. Positive. |
| `openplc_project_max_bytes` | `67108864` | Bytes an OpenPLC Editor project archive may unpack to in the compile container. Positive. |
| `opcua_key_bits` | `2048` | RSA key size of the scenario PKI behind secured OPC UA bindings. From 2048 to 4096. |
| `opcua_certificate_validity` | `"87600h"` | Validity of a certificate the scenario PKI issues. Positive. |
| `stop_timeout` | `"5s"` | Grace a container gets on `SIGTERM` before it is killed. Positive. |
| `cleanup_timeout` | `"15s"` | Budget of each Docker call of a teardown. Must exceed `stop_timeout`. |
| `readiness_timeout` | `"180s"` | Wait for a `vm` node's guest to become ready before the deploy fails. Positive. |
| `readiness_interval` | `"2s"` | Interval between readiness probes. Positive. |
| `network_attach_timeout` | `"15s"` | Wait for Docker to report a started node's address on the scenario network. Positive. |
| `network_attach_interval` | `"200ms"` | Interval between address probes. Positive. |
| `failure_log_lines` | `20` | Trailing log lines of a container that died at deploy attached to the deploy error. Positive. |
| `default_pids_limit` | `512` | Process limit of a container whose node sets no `pids_limit`. Positive. |
| `bind_mount_allowlist` | `[]` | Host path prefixes an authored bind mount may target. Empty denies every authored bind mount. Each entry absolute and not `/`. |
| `dns_blackhole` | `"192.0.2.1"` | DNS upstream of nodes without internet egress: an IPv4 address that routes nowhere (a TEST-NET address), never loopback. |
| `published_port_address` | `"127.0.0.1"` | Host address published node ports bind to. An IP address. |
| `pull_always` | `false` | Re-pull every registry image before each build or deploy; `false` uses a local copy when there is one. Images Heracles builds are never pulled. |

### `[deployment.build_args.<image>]`

Overrides of the build arguments of each framework image Heracles builds, one table per image: `frr` (`frr_image`), `openplc` (`openplc_image`), `runner` (`runner_image`) and `qemu` (`qemu_image`). The pins themselves are the `ARG` defaults of each image's Dockerfile (base images by digest, upstream versions with their commit or checksum). A key here names one of those `ARG`s and replaces its default when the image is built; nothing else. The tables are empty by default.

| Table | `ARG`s with a pinned default |
| :--- | :--- |
| `frr` | `FRR_BASE_IMAGE`, `FRR_VERSION`, `FRR_COMMIT` |
| `openplc` | `OPENPLC_RUNTIME`, `UV_IMAGE`, `DEBIAN_IMAGE`, `OPENPLC_EDITOR_VERSION`, `OPENPLC_EDITOR_SHA256`, `LIBIEC61850_VERSION`, `LIBIEC61850_COMMIT`, `MBEDTLS_VERSION`, `MBEDTLS_COMMIT` |
| `runner` | `UV_IMAGE`, `DEBIAN_IMAGE`, `PYTHON_RELEASE`, `PYTHON_VERSION`, `PYTHON_SHA256_X86_64`, `PYTHON_SHA256_AARCH64`, `SWIG_VERSION`, `SWIG_SHA256_X86_64`, `SWIG_SHA256_AARCH64`, `CMAKE_VERSION`, `CMAKE_SHA256_X86_64`, `CMAKE_SHA256_AARCH64`, `LIBIEC61850_VERSION`, `LIBIEC61850_COMMIT`, `MBEDTLS_VERSION`, `MBEDTLS_COMMIT` |
| `qemu` | `DEBIAN_IMAGE`, `PYTHON_RELEASE`, `PYTHON_VERSION`, `PYTHON_SHA256_X86_64`, `PYTHON_SHA256_AARCH64` |

- **Names** match `^[A-Z][A-Z0-9_]*$`; **values** are non-empty and on one line. A name the image's Dockerfile does not declare is refused by `PutConfig` and fails the deploy that builds the image, naming the `ARG`s it does declare.
- **Reading them.** `GetConfig` lists, per image, every `ARG` its Dockerfile declares with its default; an override is a key like any other.
- **Bumping a pin.** Set the override, deploy, and run the integration tests of the images it affects. Framework images are rebuilt at every deploy that needs them, and a changed argument invalidates Docker's cache from the first step that uses it, so the new value takes effect at the next deploy. To make it the default for everyone, change the `ARG` in the Dockerfile instead.
- **Upgrades.** A migration never adds or rewrites entries here: an upgrade's new pins reach a home unless it overrides them.

## `[wireless]`

Wireless links on `mac80211_hwsim`. All durations and sizes positive.

| Key | Default | Description |
| :--- | :--- | :--- |
| `work_dir` | `"var/wireless"` | Where the `hostapd` and `wpa_supplicant` daemons' configurations, secrets and logs are written, one subdirectory per radio. Required. Resolved into the home on first run. |
| `daemon_stop_timeout` | `"3s"` | Grace a daemon gets on `SIGTERM` before it is killed. |
| `radio_rename_timeout` | `"5s"` | Wait for a moved radio's interface to appear in its new network namespace. |
| `radio_rename_poll_interval` | `"50ms"` | Interval of that check. |
| `daemon_start_grace` | `"500ms"` | Time a started daemon must stay alive to count as started. |
| `daemon_log_tail_bytes` | `2048` | Bytes of the daemon log quoted when it fails to start. |

## `[signal]`

The analog signal medium. All values positive.

| Key | Default | Description |
| :--- | :--- | :--- |
| `max_connections` | `64` | Connections the bus socket serves at once. |
| `exchange_timeout` | `"5s"` | Budget of one node's request and reply on the bus socket. |
| `start_margin` | `"200ms"` | Delay of the simulated nodes' common first step after the last of them is ready. |
| `start_timeout` | `"60s"` | Wait for the simulated nodes to be ready; past it the start goes on without the late ones. |

## `[can]`

Host-side defaults of the CAN bus medium. A bus's bitrate is authored on the bus; this only covers a bus authored without one.

| Key | Default | Description |
| :--- | :--- | :--- |
| `default_bitrate` | `500000` | Bit rate, in bit/s, of a bus authored without one. From 1 to 1000000. |
| `tx_queue_frames` | `64` | Frames each bus member may have waiting to transmit; a frame past a full queue is dropped. Positive. |
| `restart` | `"100ms"` | How long a bus-off controller waits before it restarts, like SocketCAN's `restart-ms`. Positive; an older `restart_ms` in milliseconds is migrated. |

## `[ethernet]`

| Key | Default | Description |
| :--- | :--- | :--- |
| `netem_limit` | `1000` | Frames a conditioned direction's netem queue may hold; a frame past it is dropped. A long delay at a high rate needs a larger queue. From 1 to 4294967295. |

## `[management]`

Scenario import and export, and upload sessions. All values positive; `upload_dir` required.

| Key | Default | Description |
| :--- | :--- | :--- |
| `import_max_bytes` | `67108864` | Size of an archive uploaded to be imported. What it unpacks to has the limits of any scenario, `[vcs]` `subtree_max_*`. |
| `export_chunk_bytes` | `65536` | Size of each chunk of a streamed export. |
| `max_file_bytes` | `1048576` | Size of one scenario file written through the API, or read as text to be edited; a download has no limit. |
| `node_code_max_bytes` | `67108864` | Size of the file a node's signals are read from (its script, FMU or OpenPLC program), and of each file read out of an OpenPLC program. |
| `vm_image_max_bytes` | `17179869184` | Size of one disk image uploaded into the `vm` library. |
| `upload_dir` | `"var/uploads"` | Where an uploaded archive is staged; a disk image is staged beside the `vm` library, in `paths.vm_dir`. Files named `.upload-*` in either are deleted at startup. Moved into the home on first run. |
| `upload_chunk_bytes` | `4194304` | Largest slice one `AppendUpload` call may send; `BeginUpload` hands it to the client. |
| `upload_ttl` | `"1h"` | Idle time after which an upload session is deleted with its bytes. |
| `max_upload_sessions` | `8` | Upload sessions open at once. |

## `[vcs]`

A scenario's local version control. All limits positive.

| Key | Default | Description |
| :--- | :--- | :--- |
| `local_repository_roots` | `["repositories"]` | Directories a local Git repository may be imported or linked from; a path outside every root is refused. Empty disables local import and link. No blank entry. Relative entries move into the home on first run. |
| `author_name`, `author_email` | `""` | Author of every commit, without line breaks, control characters, `<` or `>`. While either is empty no commit is recorded: the commit review asks for it and saves it here. The next commit uses a saved value, without a restart. |
| `import_max_bytes` | `268435456` | Object bytes replicated from a source repository. |
| `import_max_objects` | `200000` | Objects replicated from a source repository. |
| `subtree_max_files` | `5000` | Files of a scenario imported from a repository or an archive, applied or committed. In an archive, folders count too. |
| `subtree_max_file_bytes` | `67108864` | Size of one file of such a scenario. |
| `subtree_max_bytes` | `268435456` | Total size of its files. |
| `subtree_max_path_bytes` | `1024` | Length of one path in it, relative to `src/`. |
| `branch_name_max_bytes` | `200` | Length of a branch name. |
| `diff_max_bytes` | `262144` | Text of the diff shown for one file, and for all the files of a commit review together. A file that does not fit is shown without its diff; the commit records it whole. |
| `diff_max_file_bytes` | `1048576` | Largest file that gets a textual diff. |
| `diff_timeout` | `"2s"` | Time spent computing that text. Past it a file rewritten from top to bottom shows as removed and added whole, and the remaining files of a review show no diff. |
| `operation_timeout` | `"120s"` | Budget of one local version-control operation. |
| `preparation_ttl` | `"15m"` | Validity of a commit preparation. A scenario has one: a new one replaces it. |
| `commit_message_max_bytes` | `65536` | Length of a commit message. |
| `history_page_size` | `50` | Commits the history of a branch lists. |

## `[github]`

The optional GitHub integration: device-flow authorization through a GitHub App, the browser sessions that carry it, and the limits of Git operations and pull requests against GitHub. No credential is configured: user tokens live only in the backend's memory. With `enabled = false` the rest of the section is not validated.

The integration runs only on a personal local installation: `api.address` must bind a loopback IP literal, `api.allowed_origins` must list loopback origins only, and `api.cors_origin` must be empty or one of them. Otherwise the integration stays unavailable and the rest of Heracles runs. While it is enabled, the frontend's Vite dev server and preview bind loopback only, on their fixed default ports.

| Key | Default | Description |
| :--- | :--- | :--- |
| `enabled` | `true` | Turns the integration and the origin policy on. |
| `client_id` | the Heracles App's public client ID | Public client ID (not the app ID) of the GitHub App. Required when enabled; at most 128 letters, digits, dots, hyphens or underscores. |
| `app_slug` | `"heracles-cps"` | The App's URL name (`github.com/apps/<slug>`), used to link its installation page. Empty offers no link. At most 34 lowercase letters, digits or hyphens. |
| `use_environment_proxy` | `false` | Route requests to GitHub through `HTTPS_PROXY`/`HTTP_PROXY`. |
| `request_timeout` | `"15s"` | Budget of one HTTP request. |
| `max_response_bytes` | `65536` | Bytes read from one response. |
| `retry_limit` | `3` | Consecutive transient failures device-flow polling and identity checks tolerate. |
| `retry_backoff` | `"2s"` | Least wait after a transient failure. |
| `refresh_margin` | `"5m"` | How long before expiry an access token is refreshed. |
| `refresh_retry_limit` | `2` | Consecutive refreshes with an uncertain outcome tolerated before a new authorization is required. |
| `session_idle_timeout` | `"2h"` | Idle time that ends a browser session. At most `session_max_lifetime`. |
| `session_max_lifetime` | `"12h"` | Lifetime of a browser session. |
| `max_sessions` | `32` | Browser sessions held at once. |
| `session_poll_interval` | `"5s"` | How often a browser tab re-reads its session while an account is connected. At least `1ms`. |
| `attempt_poll_interval` | `"2s"` | How often it re-reads during an authorization. At least `1ms`. |
| `fetch_max_bytes` | `268435456` | Bytes one remote Git operation reads from GitHub. |
| `fetch_max_objects` | `200000` | Objects a received packfile may declare. |
| `object_max_bytes` | `67108864` | Inflated size of one received object. |
| `push_max_bytes` | `268435456` | Size of the packfile one push sends. |
| `listing_max_bytes` | `8388608` | Bytes of a branch tree listing. |
| `remote_operation_timeout` | `"300s"` | Budget of one remote operation. |
| `remote_stale_after` | `"15m"` | Age after which a verified remote state is shown as possibly stale. |
| `remote_message_max_bytes` | `512` | Bytes of a server's refusal text kept in an error. |
| `pull_request_response_max_bytes` | `4194304` | Bytes of one pull request response. |
| `pull_request_max_files` | `3000` | Changed files a pull request opened from Heracles may hold. |
| `pull_request_title_max_bytes` | `256` | Length of a pull request title. |
| `pull_request_body_max_bytes` | `65536` | Length of a pull request description. |

When enabled, every numeric and duration key is positive.

## `[shell]` and `[display]`

All values positive.

| Key | Default | Description |
| :--- | :--- | :--- |
| `shell.read_buffer_bytes` | `4096` | Buffer a shell session's output is read into before forwarding. |
| `shell.max_terminal_dimension` | `1000` | Rows and columns a resize frame may ask for. |
| `display.read_buffer_bytes` | `65536` | Buffer a VM display session's framebuffer updates are read into. |

## `[diagnostics]`

Settings of the host readiness checks.

| Key | Default | Description |
| :--- | :--- | :--- |
| `hwsim_module` | `"mac80211_hwsim"` | Kernel module a wifi scenario needs. Required. |
| `min_free_bytes` | `21474836480` | Free space on the scenarios' filesystem below which the `disk_space` check warns. Positive. |
| `check_timeout` | `"15s"` | Budget of each check; one that asks about a device starts a container. Positive. |

## `[host_usage]`

| Key | Default | Description |
| :--- | :--- | :--- |
| `sample_window` | `"500ms"` | Interval between the two `/proc/stat` reads a CPU percentage is derived from. Positive. |

## `[hardware]`

The host's inventory of real network ports and devices a scenario may attach by logical name. It never travels with an exported scenario. Both maps are optional.

| Key | Default | Description |
| :--- | :--- | :--- |
| `image` | `"alpine:3.20"` | Image of a hardware node's envelope container, which only owns the network namespace the real port is moved into. Required once a port is declared. |
| `idle_cmd` | `["sleep", "infinity"]` | Command that keeps the envelope container alive; it must run on `image`. Required, without blank entries, once a port is declared. |
| `handshake_timeout` | `"5s"` | Wait for a hardware-in-the-loop board to identify itself after its serial line is opened. Positive once a device is declared. |
| `ports` | empty table | Logical port name to host interface or wiphy (`uplink-a = "enp3s0"`). A port absent from it cannot be attached. |
| `devices` | empty table | Logical device name to absolute host device path (`mcu-a = "/dev/ttyACM0"`), with the same allowlist role. |

In both maps no logical name and no value may be blank. When several entries are invalid, the first in sorted order is reported.

## `[logging]`

Shared by the backend's logger and compiled into every node's spec for the runner.

| Key | Default | Description |
| :--- | :--- | :--- |
| `level` | `"info"` | Minimum level: `trace`, `debug`, `info`, `warn` or `error`. `trace` logs every instrumented function's passage. |
| `format` | `"text"` | Line encoding: `text` (`key=value`) or `json`. |
| `color` | `true` | ANSI colors on text output. Ignored with `json`; `NO_COLOR` turns it off. |
| `io_snapshot_interval` | `"1s"` | How often a plant or controller node logs a snapshot of its I/O values. Positive. |

## `[observer]`

The experiment observer, which records a run of a deployed scenario. Always validated.

| Key | Default | Description |
| :--- | :--- | :--- |
| `chunk_bytes` | `47185920` | Size at which every append-only stream of a run (captures, logs, JSON lines) is split into numbered files. Positive. |
| `max_run_bytes` | `10737418240` | Total a run may write; past it the run is marked truncated and the simulation goes on. At least `chunk_bytes`. |
| `signal_sample_interval` | `"100ms"` | How often signal values are recorded. Positive. |
| `actor_workspace` | `"/home/agent/workspace"` | Directory inside every `actor` node copied into the run at teardown. A clean absolute path other than `/`, or empty for none. |
| `media_queue_records` | `65536` | CAN records that may wait to be written; past it a record is dropped and counted. Positive. |

## `[observer.model_proxy]`

The OpenAI-compatible reverse proxy `actor` nodes call instead of a model provider. It records every exchange into the scenario's open run and forwards it to the active provider of the chain the actor declares in the scenario; this section names no provider. With `enabled = false` the other keys are not validated.

| Key | Default | Description |
| :--- | :--- | :--- |
| `enabled` | `false` | Starts the proxy listener. |
| `listen` | `"0.0.0.0:8090"` | `host:port` with a wildcard host (`0.0.0.0`, `::` or empty), so every scenario's gateway reaches it, and a port from 1 to 65535. |
| `read_header_timeout` | `"5s"` | Wait for a request's headers. Positive. |
| `read_timeout` | `"30s"` | Budget for reading a whole request. Positive. |
| `idle_timeout` | `"120s"` | Idle keep-alive connections are closed after this. Positive. |
| `allowed_paths` | `["/chat/completions", "/completions", "/embeddings", "/models"]` | Request paths, relative to a provider's base URL, an actor may call. At least one, each a clean path starting with `/`. |
| `failover_errors` | `3` | Consecutive provider errors that move an actor to the next provider of its chain. Positive. |
| `max_request_bytes` | `8388608` | Size of an actor's request body. Positive. |
