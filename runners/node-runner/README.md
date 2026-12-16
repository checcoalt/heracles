# node-runner

The program inside every `plant` and `controller` node's container, and the
library the `openplc-runner` image's bridge plugin runs. It reads the spec the
backend compiles for the node, runs the node's runtime on the scenario's step
grid, serves and polls its protocol stacks, and exchanges signal values with the
field bus.

The module page is `docs/modules/runners/node-runner.md`.

## Tests

```bash
cd runners/node-runner
uv sync                      # the dev environment, Python 3.13 or later
.venv/bin/python -m pytest
```

Some tests need host tools and skip without them: `gcc` (the FMU fixture and the
OpenPLC image reader), `mosquitto` (the MQTT broker role) and `pyiec61850`
(GOOSE and MMS, built only in the image). The quality gate is
`bash scripts/python-quality.sh` from the repository root.

## Image

`docker build -t heracles/node-runner runners/node-runner` builds the image on
free-threaded CPython 3.14t. The backend builds it on demand from
`[deployment] runner_image` and `runner_context` in `config.toml`.
