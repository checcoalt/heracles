# Heracles Python SDK

Python client of the Heracles control-plane API, for **experiment controllers**:
the scripts that decide what an episode is, run it (deploy, play, judge,
tear down) and score the outcome. Heracles records every deploy as a run;
the SDK gives typed actions on scenarios and typed readers of the runs, and
stops there: reward functions, policies, learning and the episode loop are
the controller's code.

```python
import heracles

with heracles.connect("127.0.0.1:8080") as h:
    scenario = h.scenario("plant-demo")
    scenario.put_file("files/attacker/policy.json", b'{"strategy": 2}')

    with scenario.episode() as ep:  # deploys; tears down on exit, whatever happens
        level_now = ep.signal("level").value

    run = ep.run  # read from the backend on demand
    outside = run.signals().time_out_of_bounds("level", -0.9, 0.9)
    seeded = run.seeds()["attacker"]["/home/agent/policy.json"]
```

The backend serves gRPC over plain-text HTTP/2 on its `api.address` and has
no authentication: run the controller on the backend's host. Unary calls have
a 30 s deadline and Deploy, Destroy, node resets and vm snapshots 10 minutes, set by
`connect(..., call_timeout=, lifecycle_timeout=)`; downloads have none.

| Module | What it holds |
| :--- | :--- |
| `client.py` | `Heracles` and `heracles.connect`: the connection and its deadlines, scenario handles, every scenario's runs |
| `connection.py` | The stubs and deadlines every handle calls through; `CALL_TIMEOUT` (30 s), `LIFECYCLE_TIMEOUT` (600 s) |
| `scenario.py` | `Scenario`, `Status`, `Problem`, `NodeSignal`: revision, status, `check`, `node_signals`, `put_file`, `episode`, runs |
| `episode.py` | `Episode` and `Snapshot`: one deploy as a context manager; live signals, node logs, link conditioning, pause and resume, node reset, vm snapshots, stop |
| `run.py` | `Run` and its records (`RunInfo`, `Source`, `Start`, `NodeExit`, `NodeAction`, `Pause`, `FileInfo`, `Pruned`): files, streams, downloads, typed readers |
| `signals.py` | `SignalSample` and `SignalSeries` |
| `conditioning.py` | `Conditioning` and `ConditioningChange` |
| `errors.py` | `HeraclesError` and its subclasses |
| `v1/` | gRPC bindings generated from `proto/` by `scripts/gen-python-sdk.sh`; never edited by hand |

`examples/controller.py` is an illustrative episode loop;
`examples/rl_controller.py` seeds a policy into an experimenter-provided agent,
scores each run from its recorded signals and captures, and persists the
updated policy between episodes.

The full description is in `docs/modules/sdk/python.md`.

## Development

```bash
uv sync --frozen
uv run --frozen pytest
```
