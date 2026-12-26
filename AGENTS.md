# Heracles: instructions for coding agents

Heracles builds, runs and observes cyber-physical scenarios: simulated processes, real and emulated controllers,
industrial protocols, networks and virtual machines, deployed as containers on one Linux host.

## Layout

- `backend/`: the control plane, in Go. Layers: `api`, `orchestration`, `domain`, `adapters`, with `schema`, `config`
  and `logging` beside them
- `proto/`: the wire contract and its generated Go code
- `frontend/`: the web interface, in React and TypeScript
- `runners/`: the images and Python programs that run inside the nodes
- `sdk/python/`: the client for experiment controllers
- `nodes/`, `protocols/`, `custom-node-examples/`: the libraries of node types and protocols, as YAML
- `tutorials/`: the tutorial catalog
- `e2e/`: tests that drive the real binary through its public API
- `docs/`: the documentation the app and the site show; `docs/modules/` mirrors the code, one page per module
- `scripts/`, `tools/`: the quality gate and its pinned tools
- `config.toml`: every configurable value, with its default

## Commands

- Run it: `bash scripts/docker-run.sh --build` (`docs/install.md`)
- Gate, full: `bash scripts/go-quality.sh`, and likewise `python-`, `typescript-`, `proto-` and `repo-quality.sh`
- Gate, fast, as the `pre-push` hook runs it: the same scripts with `--fast`
- Format, and regenerate the bindings: `--fix`
- One Go test: `cd backend && go test -run TestName ./path/to/package`
- One frontend test: `cd frontend && npx vitest run src/path/to/file.test.ts`
- One Python test: `cd runners/node-runner && uv run pytest tests/test_file.py -k name`

`docs/quality.md` describes the checks, the thresholds and the test tiers.

## Development rules

- **D1 Data model first.** Every field is read by someone; one source of truth per fact (no field derivable from
  others or mirroring state owned elsewhere); operations are where the data is; symmetric operations exist in pairs
  (add/remove, encode/decode, apply/teardown); invariants are established by construction or validation and enforced
  on every path that creates or mutates a value; names are consistent with each other and with the domain vocabulary;
  types mirrored across layers line up and have one owner.
- **D2 The public API reads like pseudocode.** Entry points are short control flow whose steps are calls to well-named
  helpers at one level of abstraction; extract blocks beyond roughly 30-40 lines or more than one phase; no vague
  names (`do`, `handle`, `process`, `util`); guard clauses instead of deep nesting; no one-line wrappers that only add
  indirection.
- **D3 Two kinds of comments.** A doc comment on every type and function (what it does, inputs, output, errors; a few
  lines) and one-or-two-line block comments before non-trivial blocks, so the comments alone give the outline.
  Rationale and theory go to `docs/`; history goes to the commit message. Docs are changed to match the code, never
  the reverse.
- **D4 Simplicity.** No abstraction, option struct, interface or extension point without a current caller; use the
  standard library or the wrapped system's SDK instead of reimplementing or calling its command line; one path with a
  parameter instead of two near-copies; optimize only where input size or call frequency makes it matter, and say
  which.
- **D5 Errors.** Never swallowed; wrapped with context when propagated; errors caused by external input are returned
  as values, never crashes; invariant violations fail fast at the boundary where they enter.
- **D6 Tests complete by behavior.** Every type and function has tests for the happy path, boundaries, error branches
  and no-op inputs, at the tiers of `docs/quality.md`. A higher tier does not compensate for a missing lower one.
  Assertions check behavior, not that a mock was called. Exceptions only through the mechanisms the gate enforces. New
  code arrives with its tests, and a bug fix starts from a failing one.
- **D7 Logging by kind of code.** Pure code does not log; its callers log the outcome. Code that does I/O logs at
  trace level per operation. Info and error are logged once, at the public entry point that owns the outcome; debug
  only at internal decision points that change what happens next. Structured fields carrying the values handled; no
  prints or ad hoc loggers; secrets never logged. `docs/cli-output.md` says which layer logs at which level.
- **D8 Security.** Validate input where it crosses a trust boundary (path traversal, injection, deserialization,
  resource exhaustion); least privilege; secrets never in code, logs or untrusted environments, and stored with
  correct permissions; code that runs untrusted payloads constrains what they can reach. `SECURITY.md` states what
  Heracles protects and what it does not.
- **D9 Concurrency and resources.** Shared state has one owner and documented synchronization; every blocking or
  network call has cancellation and a timeout; resources are released on every path, including errors.
- **D10 Dependencies.** Prefer the standard library and dependencies already present; a new dependency needs a reason
  (license, maintenance, size, alternatives) in its commit message.
- **D11 Compatibility.** Changes to public APIs, configuration and data formats are explicit. Until the first release
  nothing is kept for old clients or files: what is removed leaves no deprecated name, alias or fallback behind.
- **D12 Structure.** Respect the layers and their import rules; no hidden inputs (package-level mutable state, side
  channels); one responsibility per type and file; no dead code.
- **D13 Done means done.** The quality gate passes, and `docs/` is updated in the same change.

## Writing changes

- Trace a concept end to end (YAML, `backend/schema`, `proto/`, `backend/api`, `frontend/src/api`, the interface, the
  runner's spec) and change every layer it crosses. Removing a concept removes all of it.
- Search for an existing helper before writing a new one.
- Do not edit files the task does not need, and do not rewrite working code on the way.
- Do not add options, fallbacks, compatibility shims or abstractions nobody uses yet (D4).
- Validate at the boundary. Inside, do not guard against states the types exclude, and never hide an error (D5).
- Do not write comments that repeat the code or describe the edit (D3).
- Tests, doc comments and error handling required by D3, D5 and D6 are part of the change, not extras.
- Never edit generated code: change its source and run the gate with `--fix`.

## Project specifics

- **Layers.** Imports go down only: `api` translates, `orchestration` coordinates, `domain` decides, `adapters` touch
  the host; every layer uses `schema`, a leaf. `backend/.golangci.yml` and `frontend/.dependency-cruiser.cjs` enforce
  it. The SDK reaches the backend only through its public API.
- **Configuration.** What a user has a reason to change (image tags, paths, limits, a slow host's timeouts) lives in
  `config.toml`; any other value is a named constant beside its use, with a doc comment. Gate thresholds live in
  `quality.toml`, not in the code.
- **Privileges.** A privileged child process needs its own capability grant (the ambient set, as in
  `backend/adapters/dot11`): a file capability on the binary is not inherited.
- **Test tiers.** T1 to T4, defined in `docs/quality.md`. A test that touches the host always tears down what it made.
- **Documentation.** `docs/` describes the present: never history, never what is missing or planned. A new page goes
  in `docs/docs.json`.
- **Style.** ASCII only, no emoji; symbols in the interface are icons. Terminal output follows `docs/cli-output.md`.
- **Language.** Code, comments, commit messages and documentation are in English.

## Commits

- Conventional Commits, one purpose per change. The message says why; the code says what.

## Safety

- Never read aloud or print credentials or the values of `.git/info/denylist`.
- Never bypass the hooks (`--no-verify`) or weaken the gate unless the user asks.
- Never commit, push or create a remote without being asked.
