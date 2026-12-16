# e2e

## Purpose

`e2e/` is the end-to-end test suite, a Go module of its own (`heracles/e2e`). It builds the real `heracles` binary, starts it on a temporary home and drives it only through its public wire API: the Connect clients generated from the [proto](proto.md) contract and the shell and display WebSocket endpoints. The module depends on `heracles/proto` and never on `heracles/backend`, so the compiler keeps the tests on the client side of the boundary. It covers tiers T3 (wire round trip, state written back) and T4 (real containers, links, captures) of the testing strategy at once. Nothing imports it; it calls the binary built from [cmd/heracles](backend/cmd/heracles.md), which in turn reaches Docker, netlink and nftables on the host.

The test files carry the `e2e` build tag. Without it, `go test ./...` in the module runs only the harness's own unit tests.

## Data model

```mermaid
classDiagram
    class Server {
        BaseURL string
        Control, Management, Diagnostics
        HostUsage, Tutorial
        VersionControl, GitHub, Editing
        home string
        output syncBuffer
        +ShellURL(scenario, node) string
        +DisplayURL(scenario, node) string
        +Output() string
        +RepositoriesDir() string
        +RecoveryDir() string
        +ConfigPath() string
    }
    class options {
        github bool
        browser bool
        editing editingTimings
        home bool
        editConfig func
    }
    class Option {
        <<function>>
        WithGitHub()
        AsBrowser()
        WithEditingTimings(unreachable, heartbeat)
        FromHome(edit)
    }
    class harness {
        <<package>>
        +Start(t, opts) Server
        +Build(t, root) string
        +Run(m) int
        +RepoRoot(t) string
    }
    harness --> Server : starts
    Option --> options : sets
    harness ..> options : reads
```

| Type | Role |
| :--- | :--- |
| `Server` | One running backend process: a Connect client per service, its origin, its home, and everything it printed. |
| `Option` | Adjusts one `Start`: GitHub integration on, browser Origin on every call, short editing timings, or a start from `HERACLES_HOME` instead of `-config`. |
| `options` | What the options set; `writeConfig` turns it into the server's `config.toml`. |
| `syncBuffer` | The process's stdout and stderr, safe for concurrent writes and reads. |

Each function's contract is in its doc comment in `e2e/harness/`.

## Data flows

### Starting a server

```mermaid
sequenceDiagram
    participant T as test
    participant H as harness.Start
    participant G as go build
    participant B as heracles process
    T->>H: Start(t, opts)
    H->>G: prebuilt binary, or build backend/cmd/heracles (once per test binary)
    H->>H: new home under the OS temp dir
    H->>H: writeConfig: checkout config.toml, test keys patched
    H->>B: exec with -config, or HERACLES_HOME
    loop every 200 ms, up to 30 s
        H->>B: ControlService.Health
    end
    H-->>T: Server with connected clients
    Note over T,B: test body
    T->>H: cleanup
    H->>B: SIGTERM
    B->>B: tear down every running scenario
    B-->>H: exit 0, or killed after 90 s
    H->>H: fail t unless exit 0, log output if t failed, remove home
```

`harness.Build` starts a prebuilt binary when one is given (`HERACLES_E2E_BINARY`, or a file named like the test binary plus `.backend`); otherwise it compiles one once per test binary, and `harness.Run`, which the suite's `TestMain` calls, removes it afterwards. Each `Start` gets its own home directly under the OS temp directory (a signal socket under it must fit the 108-byte `sun_path`), its own free port on `127.0.0.1` and its own `config.toml`. A process that exits before answering `Health`, such as on a failed preflight, fails the test at once. The cleanup stops the server the way Ctrl-C does, so the backend itself tears down whatever is still deployed; a non-zero exit fails the test.

### The configuration of a test server

```mermaid
flowchart LR
    T["config.toml of the checkout"] --> P["patchConfig"]
    P -->|"storage and work dirs under home"| C["home/config.toml"]
    P -->|"api.address on a free loopback port"| C
    P -->|"github.enabled false, or true with the server's own origin"| C
    P -->|"tutorial catalog and editing timings, when asked"| C
    P -->|"FromHome edit, last"| C
```

Every other key keeps its shipped value, so the suite runs the real defaults: image tags, timeouts, the node, protocol and tutorial libraries of the checkout. `WithTutorials` points the tutorial catalog at a directory of the checkout instead: the synchronized-start and catalog tests use `e2e/testdata/tutorials`, one chapter embedding the templates they deploy, so they never depend on the catalog the checkout ships. A key the harness sets that the template lacks is an error; `harness/config_test.go` runs that check against the checkout's `config.toml` without root, so a renamed key fails the standard test pass.

### A test

Every node of a test comes from a library node type, as the backend requires: plain nodes are `linux` endpoints on `alpine:3.20`, the tank is a `plant`, the router a `router`, and the vm node a custom type the test creates. Most tests follow one shape: `createScenario` (which registers `teardownScenario`), `putTopology`, `deploy`, then stimulate and observe through the wire (Status, Logs, SignalDiagnostics, LinkDiagnostics, the shell, a run's captures), and assert on what comes back. Waits poll with a deadline (`waitFor`, `firstSample`, `waitSignal`); the one fixed wait is the capture window of `TestModbusStacksStartAtTheStart`, a span measured from the recorded start instant. `teardownScenario` destroys and deletes the scenario best effort; the server's own stop is the backstop.

## What the suite covers

| File | Covers |
| :--- | :--- |
| `control_e2e_test.go` | Deploy, Status, List and Destroy; Pause and Resume; RestartNode; Metrics; Health; NotFound from Destroy, RemoveNode and ListSnapshots on a scenario not running. |
| `control_node_e2e_test.go` | The Events subscription; StopNode; RemoveNode replacing the container; snapshot RPCs refused on a node that is not a vm. |
| `control_ops_e2e_test.go` | ListDockerResources (this home's container and network, with their home id); PruneDocker (opt-in); Logs; DownloadDeployLog; GetConfig and PutConfig. |
| `control_observed_e2e_test.go` | A deploy's observed run: listing, files, download, WatchModelExchanges refused with the model proxy off, deletion refused while live and done after Destroy. |
| `control_check_e2e_test.go` | CheckScenario on a clean scenario and on a one-member CAN bus; Deploy refused for the same problem; NotFound for an unknown scenario. |
| `control_stimulate_e2e_test.go` | LinkDiagnostics counters moved by a ping across a link; SignalDiagnostics following a plant script. |
| `control_conditioning_e2e_test.go` | A 100% loss direction at deploy: a's capture holds what it sent, b's nothing; ConditionLink lifts it and the run records the change. |
| `control_vm_e2e_test.go` | Build of a Dockerfile image; Snapshot, ListSnapshots, RestoreSnapshot and the VNC display on a vm node, under KVM or emulated. |
| `start_e2e_test.go` | Synchronized start, on the templates of `e2e/testdata/tutorials`: first steps at the recorded start instant, a restarted plant rejoining its grid, Modbus stacks starting at the start. |
| `management_e2e_test.go` | Scenario lifecycle and metadata; PutTopology round trips (empty, buses, conditioning, routing with write-only secrets); Export and import; the node type library. |
| `management_files_e2e_test.go` | Scenario files and directories; uploads; custom node types; protocol library; vm image library; ListNodeSignals reading a script's SENSORS and ACTUATORS. |
| `sources_e2e_test.go` | The source revision contract, also under the GitHub origin policy. |
| `upload_e2e_test.go` | Upload sessions: offsets, multi-chunk payloads, abort. |
| `vcs_e2e_test.go` | Local version control: import, branches, commits, removal with recovery archives, restore, unlink. |
| `editing_e2e_test.go` | Editing sessions guarding Delete and UnlinkScenario. |
| `github_e2e_test.go` | GitHub session cookie and CSRF; the origin policy on RPCs and WebSockets; the integration turned off. |
| `github_remote_e2e_test.go` | Every remote RPC refused without an authorized session, or with the integration off; fast-forwards refusing a local link. |
| `config_e2e_test.go` | Startup migration of an older home's `config.toml`; PutConfig refused while another writer holds the lock. |
| `diagnostics_e2e_test.go` | RunAll and RunCheck. |
| `hostusage_e2e_test.go` | Sample. |
| `shell_e2e_test.go`, `display_e2e_test.go` | The shell and display WebSockets, including their error paths. |
| `tutorial_catalog_e2e_test.go` | The tutorial catalog on the wire: a chapter and its embedded template, NotFound for a template no chapter embeds. |

Not covered here: the GitHub device flow and remote Git operations (they need real external services).

## Boundaries

- **Configuration:** the harness rewrites, in the [configuration](../config-reference.md) template, `[paths]` `scenarios_dir`, `custom_node_types_dir`, `vm_dir`; `[api]` `address`, and with `WithGitHub` `allowed_origins` and `cors_origin`; `[management]` `upload_dir`; `[vcs]` `local_repository_roots`, `recovery_dir`; `[wireless]` `work_dir`; `[github]` `enabled`, `client_id`; with `WithTutorials` `[paths]` `tutorials_dir`; and with `WithEditingTimings` `[ui]` `editing_heartbeat` and `[editing]` `unreachable_after`.
- **Environment variables:** `HERACLES_E2E_BINARY` names a prebuilt backend; `HERACLES_E2E_HOST_PRUNE=1` enables the prune test; the backend inherits the test's environment.
- **Host resources:** every server labels its containers and networks `heracles.home=<id>` (the first 8 hex digits of the SHA-256 of its absolute scenarios directory), names them `heracles-<home>-<scenario>-<node>` and owns the nftables table `heracles-<home>`; its startup sweep removes only its own home's leftovers. Each test's home is new, so the suite can run beside a live Heracles on the same host, and the tests look up their containers through `this_home`. Tests still run one at a time. Containers, veths, namespaces and captures belong to the server and go with its stop. The prune test, when enabled, removes every stopped container and unused network of the Docker host, whatever its home.

## Running it

The suite starts the unmodified binary, which must pass its own preflight: a reachable Docker daemon, `CAP_NET_ADMIN` and writable storage. The binary carries no file capabilities, so the suite runs as root. sudo resets `PATH`, so the harness cannot find `go` to build the backend there: build both binaries as the user, the backend next to the test binary with the `.backend` suffix, and run only the test binary with sudo:

```bash
cd e2e && go test -c -tags=e2e -o /tmp/heracles-e2e.test .
cd ../backend && go build -o /tmp/heracles-e2e.test.backend ./cmd/heracles
sudo /tmp/heracles-e2e.test -test.v -test.timeout=0
```

`HERACLES_E2E_BINARY=<path>` names another prebuilt backend instead; without either, the harness compiles one itself, which needs `go` on `PATH`. `-test.timeout=0` lifts the default 10-minute limit, which a full run can exceed. The harness finds the checkout from its compiled-in source path, so the binaries run from any directory on the machine that built them. `-test.run` selects tests as usual.

| Need | Tests | Without it |
| :--- | :--- | :--- |
| Root, Docker, the Go toolchain (or a prebuilt backend) | every test | fails at startup |
| Image pulls and builds (internet or a warm cache) | every test that deploys | fails |
| `qemu-img` on the host | `control_vm_e2e_test.go` vm tests | skips |
| KVM | none; vm tests run emulated without it | slower |
| A GitHub token | none | |

## Invariants and errors

- Every server has its own home, port and configuration; nothing of the checkout's `scenarios/` or the operator's home is touched.
- A server is always stopped with SIGTERM; a non-zero exit, or one past the 90 s stop limit, fails the test, and the backend's output is logged for every failed test.
- A key the harness patches missing from `config.toml` fails `Start`, and the harness unit tests, rather than starting a server on an unpatched configuration.
- A binary the harness compiled is removed after the run; a prebuilt one is left alone.

## Tests

The harness has T1 unit tests (`e2e/harness/*_test.go`, no build tag) for the configuration patching, options, transport and buffer; they run without root in the standard pass. The process lifecycle in `harness/server.go` and `harness/build.go` runs only under the `e2e` tag as root, which is the suite itself.
