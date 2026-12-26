# Quality gate

The quality gate is a set of scripts under `scripts/` that every change must pass. The same scripts run in
three places: by hand, in the `pre-push` hook (fast mode), and in CI (full). A tool that is not installed
fails the gate that needs it.

| Script | Checks |
| :--- | :--- |
| `scripts/go-quality.sh` | formatting, `go mod tidy`, lint and SAST, vulnerabilities, race-enabled tests, coverage |
| `scripts/python-quality.sh` | formatting, lint and SAST, types, dead code, vulnerabilities, import contracts, tests, coverage |
| `scripts/typescript-quality.sh` | formatting, lint, types, dead code, import rules, styles, design tokens, duplication, vulnerabilities, tests, coverage |
| `scripts/proto-quality.sh` | `buf lint`, `buf format`, generated-code drift, breaking changes |
| `scripts/repo-quality.sh` | no emoji, secrets in history, local denylist, shell scripts, cited paths, documentation site |

## Test tiers

The module pages name the tier of each group of tests:

| Tier | Subject | What it covers |
| :--- | :--- | :--- |
| T1 | One function or type | every branch: the happy path, boundaries, errors, inputs that change nothing |
| T2 | One module with real collaborators | the composition and the behavior at the module's boundary: files, sockets, a fake daemon |
| T3 | The wire | the API or a protocol from the client's side: round trips, codes, streams |
| T4 | The host | Docker, network namespaces and a deployed scenario: deploy, stimulate, observe, tear down |

A higher tier does not stand in for a missing lower one. The gate runs T1 to T3. T4 needs a daemon and
privileges, so it sits behind the `integration` build tag, and behind `e2e` in the [end-to-end suite](modules/e2e.md),
and always tears down what it made.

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
  backend. The files behind the `integration` and `e2e` build tags are linted with the rest, though the
  gate does not run them.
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

## TypeScript

The frontend under `frontend/` is one project. Every tool runs from `frontend/node_modules`, pinned by
`package.json` and `package-lock.json`, and the gate refuses to run with an npm other than the version
`devEngines` names, since another version rewrites the lockfile. Run `npm ci` in `frontend/` first.

```mermaid
flowchart LR
    fmt["prettier"] --> lint["eslint"]
    lint --> tsc["tsc -b"]
    tsc --> knip["knip"]
    knip --> deps["dependency-cruiser"]
    deps --> css["stylelint"]
    css --> tokens["Design tokens"]
    tokens --> dup["jscpd"]
    dup --> audit["npm audit"]
    audit --> test["vitest"]
    test --> cov["Coverage floors"]
```

- **Lint.** `eslint` with the type-checked strict and stylistic rules of `typescript-eslint`, the React
  hooks rules, and the `testing-library` rules on tests. The `testing-library` findings that predate
  those rules are warnings under `typescript_warning_ceiling` in `quality.toml`, a ratchet lowered as
  the tests are rewritten.
- **Types.** `tsc -b --force`, which follows the project references of `tsconfig.json`.
- **Dead code.** `knip`: unused files, dependencies and exports.
- **Import rules.** `dependency-cruiser` with `.dependency-cruiser.cjs`: the layering of `src/` and no
  import cycles.
- **Styles.** `stylelint`: valid CSS in a canonical order, and colors and sizes through design tokens.
- **Design tokens.** `scripts/check-design-tokens.py` fails on a `var(--token)` that no stylesheet
  declares and no component injects, which the browser would drop without a word. A name built at run
  time, such as `var(--annotation-${color}-fg)`, passes when at least one declared token has that stem
  and suffix.
- **Duplication.** `jscpd` on `src/` (tests, stories, samples and generated code left out by
  `.jscpd.json`), under the ratchet ceiling `typescript_duplication_ceiling`.
- **Vulnerabilities.** `npm audit` fails on an advisory at `typescript_audit_level` or above.
- **Coverage.** `vitest` with V8 coverage of every file under `src/`, tests, stories, the generated
  bindings and `typescript_coverage_exclude` left out. Lines and branches have floors for the whole app
  and for every top-level folder of `src/`, and the lines added or changed against the diff base have
  their own floor, all in `quality.toml`. Each folder floor sits just below its measured value: raise
  it as coverage grows. A new folder takes the whole-app floor until it gets its own.
- **Journeys.** The Playwright journeys in `frontend/e2e` run against the app on its sample data with
  `npm run e2e`; they need the browsers Playwright downloads, so the gate leaves them out.

## Proto

The contract under `proto/` is the module `heracles/proto`. Its generated Go code (`proto/gen`) is
committed and skipped by the Go gate (`go_module_exclude` in `quality.toml`); the proto gate checks it
instead:

- **Lint and format.** `buf lint` with the rules in `proto/buf.yaml`, and `buf format`.
- **Drift.** The gate regenerates the Go code with the pinned plugins, the TypeScript bindings with the
  plugin of `frontend/node_modules` (run `npm ci` in `frontend/` first), and the Python SDK's bindings
  with `scripts/gen-python-sdk.sh` (grpcio-tools from the SDK's lock), into a temporary directory. It
  fails if they differ from `proto/gen`, `frontend/src/api/generated` or `sdk/python/src/heracles/v1`: a
  `.proto` change must come with its regenerated code.
- **Breaking changes.** `buf breaking` compares the contract with the latest release, the last `v*` tag
  behind the current commit, under the `FILE` rules, so a change never breaks a client built against a
  release. It is skipped until there is one.

## Repository

- **No emoji** in tracked text files.
- **Secrets.** `gitleaks` scans the git history. `.gitleaksignore` lists the findings that are not secrets, one by one.
- **Local denylist.** `.git/info/denylist` lists literal values that must never be published, such as
  lab host names, user names and passwords, one per line. The file lives outside the repository and is
  never committed. The gate searches the files and the history for these values, and reports matches by
  location and commit only, never by value. When the file is absent or empty, the check is skipped.
- **Shell scripts.** `shellcheck` analyzes every script.
- **Cited paths.** `scripts/check-cited-paths.py` fails on a comment, a page or a script that names a repository
  file which does not exist, so an instruction never sends its reader nowhere.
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
`shellcheck` is pinned in the `[tools]` section of `quality.toml`; the TypeScript gate and the
documentation check run from the frontend's locked dependencies. Dependabot proposes version bumps
for the tool modules, the backend, proto and `e2e` modules, the Python projects, the frontend, the runner
images' base images and the CI actions.

## Running it

```bash
bash scripts/go-quality.sh           # full Go gate
bash scripts/go-quality.sh --fix     # rewrite formatting, then check
bash scripts/go-quality.sh --fast    # pre-push mode
bash scripts/python-quality.sh       # full Python gate
bash scripts/python-quality.sh --dir runners/qemu-runner   # one project
bash scripts/typescript-quality.sh   # full TypeScript gate
bash scripts/typescript-quality.sh --fix   # rewrite formatting with prettier, then check
bash scripts/proto-quality.sh        # proto gate
bash scripts/proto-quality.sh --fix  # buf format and regenerate every binding, then check
bash scripts/repo-quality.sh         # full repo-wide gate
```

- **Fast mode** (`--fast`):
  - lint reports only issues introduced since the diff base;
  - tests run without the race detector;
  - `govulncheck`, `pip-audit` and `npm audit` are skipped;
  - history checks cover only the new commits.
- **The hook.** `git config core.hooksPath .githooks` enables the `pre-push` hook. It runs the fast gates
  that cover the paths the pushed commits change: a gate covers its own code and the files its tests
  read elsewhere, such as `nodes/`, `config.toml` and the runners' Dockerfiles for Go, `docs/` and
  `tutorials/` for TypeScript. The hook holds the map, one pattern per gate; the repo-wide gate
  always runs. CI runs the full gates on every push to `main` and on every pull request.
- **Output.** Every gate prints in the shared style of the [CLI output conventions](cli-output.md): one
  tag per outcome, a `>` line per step in progress, and a closing summary with the counts and the tagged
  list of checks.
