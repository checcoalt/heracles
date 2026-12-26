# sdk/python

## Purpose

`sdk/python` is the Python client of the backend's public API, for **experiment controllers**: the scripts that decide what an episode is, deploy the scenario, let it play, judge the outcome and score it over many runs. It sits outside the backend and reaches it only through the gRPC services of [`proto`](../proto.md), the same handlers the web GUI calls over Connect ([`backend/api`](../backend/api.md)). It gives typed handles on scenarios, deploys and recorded runs, and readers of the observer's run format ([`backend/orchestration/observer`](../backend/orchestration/observer.md)). It holds no experiment logic: policies, rewards, learning and the episode loop are the controller's. Heracles ships no attacker or defender agents either; an experimenter brings them as node images and drives them from a controller.

The package is `heracles`. Its subpackage `heracles.v1` holds the messages and gRPC stubs generated from `proto/` by `scripts/gen-python-sdk.sh`; it is never edited by hand.

## Installation and connection

The SDK needs Python 3.11 or later, `grpcio` and `protobuf`. It is not on PyPI; install it from a checkout:

```bash
pip install ./sdk/python
```

`heracles.connect(target, *, call_timeout, lifecycle_timeout)` opens a client on the backend's [`api.address`](../../config-reference.md#api) (`127.0.0.1:8080` by default), over gRPC on plain-text HTTP/2. The two deadlines are described under [timeouts](#streaming-cancellation-and-timeouts). The API has no authentication: run the controller on the backend's host. A proxy named by the environment is not used.

```python
import heracles

with heracles.connect("127.0.0.1:8080") as h:
    scenario = h.scenario("plant-demo")
    scenario.put_file("files/attacker/policy.json", b'{"strategy": 2}')

    for problem in scenario.check():            # "error" stops a deploy, "warning" does not
        print(problem.severity, problem.message, problem.remedy)

    with scenario.episode() as ep:              # deploy; tear down on exit
        level_now = ep.signal("level").value

    run = ep.run
    outside = run.signals().time_out_of_bounds("level", -0.9, 0.9)
    seeded = run.seeds()["attacker"]["/home/agent/policy.json"]
```

## Data model

```mermaid
classDiagram
    class Heracles {
        +control
        +management
        +scenario(id) Scenario
        +scenarios() list
        +runs() list
        +delete_runs_older_than(when) Pruned
    }
    class Scenario {
        +id
        +revision() str
        +status() Status
        +check() list
        +node_signals(node) list
        +put_file(path, content) str
        +episode(record) Episode
        +runs() list
        +run(run_id) Run
    }
    class Episode {
        +run_id
        +run Run
        +signal(id) SignalSample
        +signals(ids) dict
        +log(node, follow, tail) lines
        +condition_link(node, iface, outbound, inbound)
        +pause()
        +resume()
        +reset_node(node)
        +snapshot(node, name)
        +restore(node, name)
        +snapshots(node) list
        +running() bool
        +stop()
    }
    class Run {
        +scenario_id
        +run_id
        +info RunInfo
        +files(prefix) list
        +stream(path)
        +read(path) bytes
        +download(dest, prefix) Path
        +signals() SignalSeries
        +seeds() dict
        +specs() dict
        +delete() Pruned
    }
    class RunInfo {
        +load_error
        +source Source
        +start Start
        +closed
        +format_version
        +node_exits
        +node_actions
        +pauses
        +conditioning_changes
    }
    class SignalSeries {
        +ids() list
        +samples(id) list
        +at(id, when) SignalSample
        +time_out_of_bounds(id, low, high) float
    }
    Heracles --> Scenario : hands out
    Scenario --> Episode : prepares
    Episode --> Run : opened
    Scenario --> Run : names
    Run --> RunInfo : lazy
    Run --> SignalSeries : parses
    RunInfo --> ConditioningChange
    ConditioningChange --> Conditioning
    SignalSeries --> SignalSample
```

| Type | Role |
| :--- | :--- |
| `Heracles` | One connection; hands out scenario handles; lists and prunes every scenario's runs. `control` and `management` are the raw generated stubs. |
| `Scenario` | A handle on one scenario id; reads nothing until asked. |
| `Status`, `Phase` | A scenario's lifecycle phase, one of six (`starting`, `running`, `paused`, `stopping`, `stopped`, `failed`) that compare equal to their words, the run it writes, empty when it is not deployed or does not record, and why the observer paused it, on a disk nearly full. |
| `Problem` | One problem of the scenario, from `Scenario.check`: rule code, target kind, name and field, section, message, remedy, and `severity`, `error` when a deploy is refused for it or `warning` when it goes on. The errors come first. |
| `NodeSignal` | One signal a node's code declares, from `Scenario.node_signals`: name, direction (`input`, `output`, `memory`), address, type, source file. |
| `Snapshot` | One saved state of a running vm node, from `Episode.snapshots`: name, time taken, size. |
| `Episode` | One deploy, as a context manager: entry deploys and waits for the running phase, exit tears down. |
| `Run` | One recorded run, read lazily: each file comes from the backend when asked for. |
| `RunInfo`, `Source`, `Start`, `NodeExit` | The run's metadata: the sources it deployed, the instant the simulated nodes took their first step, the nodes that stopped on their own, and why the record could not be read, when it could not. |
| `NodeAction`, `Pause` | A stop, a start or a reset made on one node during a run, with its interval and, when it failed, why; an interval in which the nodes were frozen, with no end when the run ended in it, with the reason of one the observer made, on a disk nearly full, and with an error when it failed and was undone. |
| `Conditioning`, `ConditioningChange` | One direction of a wired link's delay, jitter, loss, corruption and rate; a change recorded during a run. |
| `SignalSample`, `SignalSeries` | A live or recorded signal value; every recorded sample of a run. |
| `FileInfo`, `Pruned` | One file of a run; what a deletion of runs removed, one already gone included. |

## Data flows

### An episode

```mermaid
flowchart TD
    A["enter: read the revision"] --> B["Deploy stream, under the lifecycle deadline"]
    B -->|"refused before its first event"| R["EpisodeFailedError, the scenario is left alone"]
    B -->|"failure, or call lost or late"| T["Destroy, then EpisodeFailedError"]
    B -->|"stream ends"| S["Status"]
    S -->|"any other phase: another client acted"| T
    S -->|"running"| BODY["controller's block: signals, conditioning, waiting"]
    BODY --> X["exit: Destroy, NOT_FOUND tolerated"]
    B -->|"interrupt or other exception"| X2["Destroy, then re-raise"]
```

Entering an episode deploys the scenario at the revision it reads first, so a deploy never runs sources other than the ones the controller saw. The Deploy stream ends with the reason a startup failed for, once the backend has undone it, and `EpisodeFailedError` carries that reason. A deploy refused before its first event, because the scenario is already running or its sources cannot be read, leaves the scenario alone: if it runs, another client owns it. Any exit from the block tears the scenario down, which closes the run. A teardown that leaves something on the host, such as a container Docker did not remove, raises `HeraclesError` with what stayed; when the block itself raised, its exception goes on and the teardown's failure is a note on it. The next deploy of the scenario removes the containers left; a radio module or a host interface left is the operator's to clear. `stop()` tears down early and makes the exit a no-op; an episode can be entered again, and each entry is a new deploy.

`signals` reads the signals named, or every one of the scenario, in one request: the samples are of one instant, so what a node writes together is read together. `signal` reads one. A sample's `seq` is the number of writes that produced the value, 0 for a signal never written.

`condition_link` changes a wired link of the running or paused scenario seen from one endpoint (`outbound` leaves `node`'s `iface`, `inbound` arrives at it) until teardown, also when a node of the link is started again or reset. A clean `Conditioning()`, the default, lifts a direction, and `None` leaves it as it is. The run records what both directions are subjected to after each change in `RunInfo.conditioning_changes`. Losses and jitter are random and unseeded, so their effect is measured over repeated runs.

`pause()` and `resume()` freeze and thaw every node of the running scenario, and the run records the interval in `RunInfo.pauses`: an analysis leaves out what was recorded within it, also within one whose `error` says that it was undone, when only some nodes were frozen. When a node cannot be frozen `pause()` raises and the scenario runs on; when one cannot be thawed `resume()` raises and the scenario stays paused, so it can be called again. The backend pauses a recorded scenario by itself when the disk of its run is nearly full: `running()` is then false and `Scenario.status().pause_reason` says why; `resume()` succeeds once there is space.

`reset_node(node)` starts one node again from its image while the others go on, for a reset inside one deploy: the files the scenario copies into the node are made again and what the node wrote is erased. It returns once the node is up, a vm's guest or an OpenPLC program included. The run keeps the files of the container it replaced under `resets/<node>/<n>/`, and lists the reset in `RunInfo.node_actions`.

`snapshot(node, name)` saves a vm node's whole state and `restore(node, name)` returns the node to it, for a reset inside one deploy without a redeploy. A snapshot lives in QEMU's temporary overlay, so it vanishes when the node stops: it does not survive a teardown. A name must be one word, must not start with a quote, and must not be all digits (QEMU would read it as a snapshot id); a name already taken is overwritten. `restore` of a name the vm does not hold raises `NotFoundError` and leaves the vm running; if the load fails or QEMU gives no answer in time, the error says so and the node is stopped. While the vm is still booting, the backend waits up to its `deployment.vm_monitor_timeout`, then the snapshot calls (`snapshot`, `restore`, `snapshots`) raise `UnavailableError`, and a retry once the vm has booted succeeds. A snapshot or a restore goes on in the backend when the call's deadline passes.

`log(node)` yields the lines of a node's container log, stdout and stderr together, from its first or from its last `tail` ones. With `follow` it goes on as the node writes, until the node stops or the iterator is closed; it has no deadline. Bytes that are not UTF-8 are replaced, the carriage return a vm's serial console writes before a line end is dropped, and an unterminated last line comes at the end. A line that grows past `MAX_READ_BYTES` (64 MiB) without an end raises `HeraclesError`.

### Reading a run

```mermaid
sequenceDiagram
    participant C as controller
    participant R as Run
    participant B as backend
    C->>R: run.info
    R->>B: GetObservedRun
    C->>R: run.signals()
    R->>B: GetObservedRun
    loop each signals-N.jsonl
        R->>B: DownloadObservedFile, chunks
        R->>R: keep whole lines only
    end
    R-->>C: SignalSeries
```

A `Run` holds names, not data: `info` is fetched on first use (or taken from the listing that produced the handle) and `refresh()` reads it again. The typed readers `signals()`, `seeds()` and `specs()` first check `RunInfo.format_version` and raise `UnsupportedFormatError` for a layout other than the one the SDK reads, instead of misreading it. `signals()` parses the stream line by line as chunks arrive and leaves out a line still being written, so a run in progress can be read. `read()` returns a file whole up to `MAX_READ_BYTES` (64 MiB); `stream()` and `download()` have no limit, and `download()` writes each chunk to disk as it arrives, refusing, whatever the controller's OS, a listed path that is empty or absolute, holds a `..` part, a backslash or a colon (a Windows separator, drive or stream), or a Windows device name such as `NUL` or `COM1.log`.

`Heracles.delete_runs_older_than(when)` lists every scenario's runs, picks those that started before `when` and are not in progress, and deletes them by name; a run whose start is not known stays.

A recorded sample carries two clocks: `time` on the host's wall clock and `monotonic_ns` on its `CLOCK_MONOTONIC`, the clock of `RunInfo.start`. The wall clock can be slewed or set, so seconds since the start are `(monotonic_ns - start.monotonic_ns) / 1e9`. `time_out_of_bounds` counts its seconds on the monotonic clock and leaves out the run's pauses, failed ones included; their length is known on the wall clock only, so a step backwards within a pause adds to the result.

## Errors

Every failure the SDK raises is a `HeraclesError`. A gRPC status maps by code alone, because the backend reuses each code for several causes:

| Code | Class |
| :--- | :--- |
| `NOT_FOUND` | `NotFoundError` (an unknown run, file, signal, link endpoint or scenario, or a scenario that is not deployed) |
| `ALREADY_EXISTS` | `AlreadyRunningError` |
| `ABORTED` | `SourceConflictError` (the sources changed since their revision was read) |
| `FAILED_PRECONDITION` | `FailedPreconditionError` (for example deleting the run in progress, an operation the scenario's phase does not allow, or resuming a recorded scenario whose disk is still full); `node_signals` raises it too, with the reason, for a node whose code does not say its signals |
| `INVALID_ARGUMENT` | `InvalidArgumentError` |
| `UNAVAILABLE` | `UnavailableError` (the backend is unreachable or shutting down, or, for a snapshot call, a vm still booting: the error a retry loop catches) |
| `DEADLINE_EXCEEDED` | `DeadlineExceededError` (a call ran past the client's deadline) |
| `RESOURCE_EXHAUSTED` | `ResourceExhaustedError` (a backend limit) |
| any other | `HeraclesError` |

The SDK raises three classes of its own: `ScenarioNotFoundError` (a `NotFoundError`) when the listing has no such scenario, `EpisodeFailedError` when a deploy does not reach the running phase (the gRPC error, if any, is its `__cause__`), and `UnsupportedFormatError`. Calls made directly on `Heracles.control` or `Heracles.management` raise `grpc.RpcError`, untranslated.

## Streaming, cancellation and timeouts

Every call takes its deadline from the client, set once in `heracles.connect` or `Heracles`:

| Parameter | Default | Calls |
| :--- | :--- | :--- |
| `call_timeout` | `CALL_TIMEOUT`, 30 s | every unary call: listings, status, signals, conditioning, pause, resume, uploads, deletions, `check`, `node_signals` |
| `lifecycle_timeout` | `LIFECYCLE_TIMEOUT`, 600 s | Deploy and Destroy (they build images and start nodes), `reset_node` (it waits for the node to be up), `snapshot`, `restore` and `snapshots` (QEMU saves or loads the whole guest state, and a listing waits its turn) |
| none | no deadline | file downloads (`Run.stream`, `read`, `download`, the typed readers) and `Episode.log` |

`None` for either parameter means no deadline. `check` and `node_signals` compile an OpenPLC Editor project the backend does not remember, which may build an image first: give such a scenario a longer `call_timeout`. A call past its deadline raises `DeadlineExceededError`; a deploy past it fails with `EpisodeFailedError` caused by it, and is torn down. Deploy, Destroy and downloads are server streams; closing a `Run.stream` iterator early cancels the download on the backend.

## Versioning

The SDK is versioned with the repository, and `heracles.v1` is regenerated whenever `proto/` changes; `proto-quality.sh` checks it for drift. The `grpcio` and `protobuf` floors in `pyproject.toml` are the versions the generated code requires, which `tests/test_packaging.py` checks. The run format is versioned separately, by the observer's `FormatVersion`: the SDK reads version 2.

Anything the handles do not cover, such as the scenario's event stream (`Events`), is reachable through the raw stubs, with no deadline unless the caller passes one:

```python
from heracles.v1 import control_pb2

request = control_pb2.EventsRequest(scenario_id="plant-demo")
for event in h.control.Events(request, timeout=60):
    ...
```

## Boundaries

The SDK reads no configuration of its own. Backend keys that shape what it sees: [`api.address`](../../config-reference.md#api), [`management.max_file_bytes`](../../config-reference.md#management) (the largest `put_file`), [`observer.chunk_bytes`](../../config-reference.md#observer) (the size at which run streams split into numbered files) and [`observer.actor_workspace`](../../config-reference.md#observer) (what a run copies out of an `actor` node at teardown). On the controller's host it writes only where `Run.download` is told to. It does not print and does not configure logging; two decision points log at DEBUG through `logging.getLogger(__name__)`.

## Invariants and errors

- A deploy names the revision the SDK read; changed sources fail it with `SourceConflictError` inside `EpisodeFailedError`.
- Leaving an episode, by any exception or none, tears down what it deployed. Entering one tears down a scenario another client runs only when the answer to the deploy is lost or late.
- A typed reader never parses a run format it does not know.
- `read()`, the signals parser and `Episode.log` hold at most `MAX_READ_BYTES` of one file or line in memory.
- `download()` never writes outside `dest/<run_id>/`, on any OS.
- Every call but a download carries a deadline unless the client disables it.

## Tests

T1 and T3 tests in `sdk/python/tests/` run every handle over real gRPC against a scripted backend (`conftest.py`) serving the run fixture the observer's `TestObservedRunFixture` keeps in sync. `test_examples.py` runs both example controllers as scripts against it; `test_packaging.py` checks the dependency floors against the generated code. T4 against a real backend belongs to the end-to-end suite.
