# Quality gate

The quality gate is a set of scripts under `scripts/` that every change must pass. The same scripts run in
three places: by hand, in the `pre-push` hook (fast mode), and in CI (full, strict mode).

| Script | Checks |
| :--- | :--- |
| `scripts/go-quality.sh` | formatting, `go mod tidy`, lint and SAST, vulnerabilities, race-enabled tests, coverage |
| `scripts/python-quality.sh` | formatting, lint and SAST, types, dead code, vulnerabilities, import contracts, tests, coverage |
| `scripts/proto-quality.sh` | `buf lint`, `buf format`, generated-code drift, breaking changes |
| `scripts/repo-quality.sh` | no emoji, secrets in history, local denylist, shell scripts, documentation site |

## Go

```mermaid
flowchart LR
    fmt["Formatting<br/>gofmt, goimports"] --> tidy["go mod tidy -diff"]
    tidy --> lint["golangci-lint<br/>lint + gosec"]
    lint --> vuln["govulncheck"]
    vuln --> test["go test -race"]
    test --> cov["Coverage floors"]
```

- **Lint.** `backend/.golangci.yml` enables, on top of the standard linters: `gosec` (SAST), `unparam`
  (unused parameters), `perfsprint` (avoidable formatting and concatenation), `sloglint` (structured
  logs: key-value pairs, `snake_case` keys, constant messages), `revive`, `gocritic`, `errorlint`,
  `bodyclose`, `noctx`, `copyloopvar`, and `depguard`. `depguard` enforces the top-down layering of the
  backend.
- **Coverage.** Statement coverage has three floors, set in `quality.toml`:
  - the whole module;
  - **every package**, so a weak package cannot hide behind a strong average;
  - **the statements added or changed** against the diff base (`QUALITY_BASE`, default `origin/main`),
    so new code comes with its tests.

  Files that only run on a real host with privileges or a daemon go in `go_coverage_exclude`. The Go
  toolchain measures statements only; branch coverage is not reported.

## Python

Each directory with a `pyproject.toml` is a project: today `runners/node-runner`,
`runners/qemu-runner`, `runners/openplc-runner` and `sdk/python`.

- **Lint and SAST.** `ruff` with the rules set in each project's `pyproject.toml`, including the
  `S` rules (bandit). A rule silenced on one line carries its reason (`# noqa: S603 -- ...`).
- **Types.** `mypy` in strict mode, in the project's own environment.
- **Dead code.** `vulture`.
- **Vulnerabilities.** `pip-audit` on the project's locked dependencies.
- **Import contracts.** `import-linter`, when the project declares contracts.
- **Coverage.** Line and branch coverage of the project, line coverage of every package directory,
  and the lines added or changed against the diff base, with the floors in `quality.toml`.
  `runners/openplc-runner` has no environment of its own: its files run inside the OpenPLC runtime,
  and `runners/node-runner`'s tests measure them.

## Proto

The contract under `proto/` is the module `heracles/proto`. Its generated Go code (`proto/gen`) is
committed and skipped by the Go gate (`go_module_exclude` in `quality.toml`); the proto gate checks it
instead:

- **Lint and format.** `buf lint` with the rules in `proto/buf.yaml`, and `buf format`.
- **Drift.** The gate regenerates the Go code with the pinned plugins, and the Python SDK's bindings
  with `scripts/gen-python-sdk.sh` (grpcio-tools from the SDK's lock), into a temporary directory, and
  fails if they differ from `proto/gen` or `sdk/python/src/heracles/v1`: a `.proto` change must come
  with its regenerated code.
- **Breaking changes.** `buf breaking` compares the contract with the diff base under the `FILE` rules,
  so a change never breaks a client built against the published contract. It is skipped while the base
  has no `proto/`.

## Repository

- **No emoji** in tracked text files.
- **Secrets.** `gitleaks` scans the git history.
- **Local denylist.** `.git/info/denylist` lists literal values that must never be published, such as
  lab host names, user names and passwords, one per line. The file lives outside the repository and is
  never committed. The gate searches the files and the history for these values, and reports matches by
  location and commit only, never by value. When the file is absent or empty, the check is skipped.
- **Shell scripts.** `shellcheck` analyzes every script.
- **Documentation.** `npm run docs:check` in `frontend/`, the documentation renderer's own check, fails
  on a page missing from the manifest `docs/docs.json`, a link to a missing page, heading or repository
  file, a missing image, and markdown the renderer does not support. The same renderer serves the
  in-app documentation and builds the public site, so what passes the check is what readers see.

## Tool versions

Go tools are pinned per tool in `tools/<name>/go.mod` and run with `go tool`, so the gate gives the same
result on every machine until a pinned version is bumped:

| Tool | Module |
| :--- | :--- |
| golangci-lint | `tools/golangci-lint/go.mod` |
| govulncheck | `tools/govulncheck/go.mod` |
| gitleaks | `tools/gitleaks/go.mod` |
| buf | `tools/buf/go.mod` |
| protoc-gen-go | `tools/protoc-gen-go/go.mod` |
| protoc-gen-connect-go | `tools/protoc-gen-connect-go/go.mod` |
| ruff, vulture, pip-audit, mypy (projects without an environment) | `tools/python/uv.lock` |

Each Go tool has its own module, because the tools' dependency graphs conflict when they share one.
The Python tools that need no project environment share one locked uv project; `mypy`, `pytest` and
`import-linter` run in each project's environment, pinned by its `uv.lock`.
`shellcheck` is pinned in the `[tools]` section of `quality.toml`; the documentation check runs from the
frontend's locked dependencies. Dependabot
proposes version bumps for the tool modules, the backend and proto modules, the Python projects, the
runner images' base images and the CI actions.

## Running it

```bash
bash scripts/go-quality.sh           # full Go gate
bash scripts/go-quality.sh --fix     # rewrite formatting, then check
bash scripts/go-quality.sh --fast    # pre-push mode
bash scripts/python-quality.sh       # full Python gate
bash scripts/python-quality.sh --dir runners/qemu-runner   # one project
bash scripts/proto-quality.sh        # proto gate
bash scripts/proto-quality.sh --fix  # buf format and regenerate proto/gen, then check
bash scripts/repo-quality.sh         # full repo-wide gate
```

- **Fast mode** (`--fast`):
  - lint reports only issues introduced since the diff base;
  - tests run without the race detector;
  - `govulncheck` and `pip-audit` are skipped;
  - history checks cover only the new commits.
- **Strict mode** (`HERACLES_QUALITY_STRICT=1`) turns a check skipped for a missing tool into a failure.
- **The hook.** `git config core.hooksPath .githooks` enables the `pre-push` hook. It runs the fast gates
  for the parts of the repository that the pushed commits touch. CI runs the full gates in strict mode
  on every push to `main` and on every pull request.
- **Output.** Every gate prints in the shared style of the [CLI output conventions](cli-output.md): one
  tag per outcome, a `>` line per step in progress, and a closing summary with the counts and the tagged
  list of checks.
