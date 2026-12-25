# CLI output conventions

Every line Heracles prints for an operator follows one contract. In this repository it covers the startup preflight of the `heracles` binary, the quality-gate scripts (`scripts/utils.sh`, `scripts/go-quality.sh`, `scripts/repo-quality.sh` and the `pre-push` hook in `.githooks/`), the container launcher (`scripts/docker-run.sh`) and the backend's console log (`backend/logging`). The contract fixes one banner, one palette, one vocabulary of five tags, one step marker, one separator, one section header and one summary form. Everything printed is ASCII: no dashes other than `-`, no box drawing, no arrows, no ellipsis character, no middle dot, no curly quotes, no emoji.

The reference implementations are:

| Side | File | Elements |
| :--- | :--- | :--- |
| Bash | `scripts/utils.sh` | the palette variables, `_log_section`, `_log_line`, `_log_more`, `_log_step`, `_log_check`, `_log_pass`, `_log_failed`, `_log_warn`, `_log_skip`, `_log_info`, `_pass`, `_skip`, `_fail`, `_summary`, `_indent` |
| Go, preflight | `backend/cmd/heracles/banner.go` | `printBanner`, `printStage`, `printTagged`, `printMore`, `printCheckResult`, `printStageResult`, `stage`, `finish` |
| Go, palette | `backend/logging/color_handler.go` | the `Color*` constants, `ColorsEnabled` |
| Go, console log | `backend/logging/` | `New`, `colorHandler` |

`TestPaletteMatchesShellHelpers` ([`backend/logging`](modules/backend/logging.md)) keeps the sides in step: it checks that every palette variable in `scripts/utils.sh` holds the same ANSI code as its Go constant.

## Banner

The banner is the HERACLES art, followed by one tagline:

```text

888    888                                   888
888    888                                   888
888    888                                   888
8888888888  .d88b.  888d888 8888b.   .d8888b 888  .d88b.  .d8888b
888    888 d8P  Y8b 888P"      "88b d88P"    888 d8P  Y8b 88K
888    888 88888888 888    .d888888 888      888 88888888 "Y8888b.
888    888 Y8b.     888    888  888 Y88b.    888 Y8b.          X88
888    888  "Y8888  888    "Y888888  "Y8888P 888  "Y8888   88888P'

Cyber-Physical Experimentation Framework

```

Its bytes are a newline, the header color, the eight lines of art, the reset, a newline, the dim tagline, two newlines. Only the `heracles` binary prints it, at startup. The banner is decoration, not a log record: it never goes through `slog`.

## Palette

| Role | ANSI code | Bash variable | Go constant |
| :--- | :--- | :--- | :--- |
| Reset | `\033[0m` | `RESET` | `ColorReset` |
| `[OK]`, `INFO` log level | `\033[32m` | `GREEN` | `ColorGreen` |
| `[WARN]`, `WARN` log level | `\033[33m` | `YELLOW` | `ColorYellow` |
| `[FAIL]`, `ERROR` log level | `\033[31m` | `RED` | `ColorRed` |
| `[SKIP]` | `\033[2;33m` | `DIM_YELLOW` | none |
| `[INFO]`, continuation lines, log time, `TRACE` log level, source column | `\033[2m` | `DIM` | `ColorDim` |
| Step marker `>`, `DEBUG` log level | `\033[36m` | `CYAN` | `ColorCyan` |
| Section header | `\033[1;34m` | `HEADER` | `ColorHeader` |
| Log component | `\033[35m` | `MAGENTA` | `colorMagenta` (unexported) |

No other code is used. Only the tag, the step marker, the header and the secondary text are colored: the text after a tag is plain.

## Color rule

Color is off when `NO_COLOR` is set to a non-empty value (<https://no-color.org>) or when the output is not a terminal. A redirected, piped or logged run never carries an ANSI escape.

- **Bash.** `scripts/utils.sh` blanks every palette variable once, when it is sourced, if `NO_COLOR` is non-empty or `[[ ! -t 1 ]]`. Every call site then prints plain text with no change.
- **Go.** `logging.ColorsEnabled(w)` returns false when `NO_COLOR` is non-empty, when `w` is not an `*os.File`, or when the file is not a character device.
- **Console log.** `logging.New` follows the `color` key of the [`[logging]` section](config-reference.md#logging), overridden only by `NO_COLOR`, and has no terminal detection: the operator's choice stands. Extra writers never receive ANSI codes.

## Tags

An outcome line carries exactly one of five tags. The tag is padded to six columns and indented by two spaces, so the text after it always starts in column ten:

```text
  [OK]   Tests
  [WARN] Emoji found at:
  [FAIL] Coverage: packages - below 90%: logging (88.0%)
  [SKIP] Vulnerabilities (govulncheck) - fast mode
  [INFO] No Go modules found.
```

| Tag | Meaning |
| :--- | :--- |
| `[OK]` | The check is satisfied. |
| `[WARN]` | A problem that does not block on its own. |
| `[FAIL]` | The check failed; it fails the gate. |
| `[SKIP]` | The check did not run, with its reason. |
| `[INFO]` | A note that never blocks anything. |

A line that continues the one above it (a list of findings, a remedy) has no tag: it is indented to column ten and dim (`_log_more`; `_indent` prints a block of such lines):

```text
  [WARN] Emoji found at:
         docs/install.md:12
```

## Step marker

A step in progress has no outcome yet, so it carries no tag. It is `>` in cyan, at the same indent as the tags (`_log_step`, or `_log_check` for "Checking X"):

```text
  > Checking Tests
  [OK]   Tests
```

## Separator

A label and its detail are joined by ` - ` (space, hyphen, space), everywhere: `_log_line`'s optional detail, `_log_pass`'s and `_log_failed`'s detail, `_log_skip`'s reason.

## Section header

A section opens with a blank line, then one line in the header color: `==`, the title, and an optional badge in parentheses (`_log_section <title> [badge]`).

```text

== Go Quality Gate (backend)
```

## Summary

A gate records each outcome with `_pass`, `_skip` or `_fail`, and closes with `_summary <title>`: a section header, one line of counts, then every check tagged `[OK]`, `[SKIP]` or `[FAIL]`. It returns 1 when any check failed.

```text

== Go Quality Gate Summary
  6 passed, 1 skipped, 1 failed
  [OK]   backend: Formatting
  [SKIP] backend: Vulnerabilities (govulncheck) - fast mode
  [FAIL] backend: Tests
```

The `pre-push` hook closes with one line of its own: `[OK] pre-push - quality gates passed`, or `[FAIL] pre-push - quality gates failed:` and the failed gates.

## Bash helpers

| Helper | Prints |
| :--- | :--- |
| `_log_line <tag> <color> <text> [detail]` | The primitive: `  TAG    text - detail`. |
| `_log_pass <label> [detail]` | `[OK]`, label and detail. |
| `_log_failed <label> [detail]` | `[FAIL]`, label and detail. |
| `_log_warn <text>` | `[WARN]` and text. |
| `_log_skip <label> [reason]` | `[SKIP]`, label and reason (default `no reason given`). |
| `_log_info <text>` | `[INFO]` and text. |
| `_log_more <text>` | An untagged continuation line, dim, at column ten. |
| `_indent <lines>` | `_log_more` for each line of a block. |
| `_log_step <text>` | `> text`. `_log_check` prefixes `Checking`. |
| `_log_section <title> [badge]` | The section header. |
| `_pass`, `_skip`, `_fail` | `_log_pass`, `_log_skip` or `_log_failed`, recorded for the summary. |
| `_summary <title>` | The gate summary. |

`_run_quiet <command...>` keeps a successful command quiet. On a terminal with color, the last 8 lines of its output show dim at column ten, under the step, and are redrawn in place as new lines arrive; each is cut at the width of the terminal. They are erased when the command ends, so only the step and its outcome stay:

```text
  > Building heracles:dev from this checkout
         vite v8.4.2 building client environment for production...
         transforming...
```

When the command fails, its whole output is printed before the `[FAIL]` line. Without a terminal or color, the output is printed only on failure.

## Go preflight

`backend/cmd/heracles` prints the banner, then runs its startup in stages. `stage(w, name, fn)` opens each one with `printStage` and closes it with `printStageResult`: `[OK]` and the message `fn` returned, or `[FAIL]` and its error. Both go through `printTagged(w, tag, color, text)`, the Go counterpart of `_log_line`, which prints each further line of a multi-line text through `printMore`, the counterpart of `_log_more`. Run as root, the binary prints a `[WARN]` and the `setcap` remedy right after the banner.

An error is printed once. A stage's error is its `[FAIL]` line; any other error that ends the process (a usage error, a failure after the stages, a teardown error) is printed as one `[FAIL]` line by `finish`, which returns the exit code: 0, 2 for a refused command line, or 1 on any other error.

| Stage | Opening message | Where |
| :--- | :--- | :--- |
| Configuration file | `Preparing configuration` | `startup.go` |
| Configuration | `Loading configuration` | `startup.go` |
| Host adapters | `Wiring host adapters` (with the nftables probe) | `main.go` |
| Environment | `Verifying environment`, one `printCheckResult` per diagnostics check | `preflight.go` |
| Control plane | `Starting control plane` | `main.go` |

After the last stage, `printGitHubIntegration` (`github.go`) prints one `printCheckResult` line: `[INFO]` disabled, `[WARN]` requested but refused, `[OK]` enabled.

`printCheckResult` prints `label - detail` under the tag of the result's status, then the remedy, when there is one, on continuation lines: a failed check stops the startup, so the terminal is where its remedy is read.

| `diagnostics.Status` | Tag |
| :--- | :--- |
| `StatusOK` | `[OK]` |
| `StatusWarning` | `[WARN]` |
| `StatusError` | `[FAIL]` |
| `StatusInfo`, or an unknown status | `[INFO]` |

`diagnostics.Status` has no skip state, so the Go side never prints `[SKIP]`. `verifyEnvironment` fails startup when a check reports `StatusError`, which means that no scenario could be deployed; a warning leaves the startup going.

A startup that looks like this, without color:

```text
  > Loading configuration
  [OK]   Configuration loaded from /home/user/.heracles/config.toml
  > Verifying environment
  [OK]   Docker daemon - Docker 29.1.3, daemon reachable
  [WARN] Wireless stack - missing programs: hostapd
         On Debian or Ubuntu: sudo apt-get install iw hostapd wpasupplicant kmod
  [OK]   Environment verification passed
```

## Console log

The backend's `slog` console handler is a different domain: its levels `TRACE`, `DEBUG`, `INFO`, `WARN` and `ERROR` are a process severity, not the outcome of a check, so they are not the five tags. They share the palette:

```text
12:34:56.789 INFO  [orchestration] scenario deployed scenario_id=demo nodes=3
```

The time is dim, the level padded to five columns and colored (`TRACE` dim, `DEBUG` cyan, `INFO` green, `WARN` yellow, `ERROR` red), the component magenta in brackets, then the source column (dim, only at `debug` and `trace`), the message and the `key=value` attributes. Lower-trust text is Go-quoted, so text from a guest cannot drive the terminal. The [`backend/logging`](modules/backend/logging.md) page describes the handler in full.

Which layer logs at which level:

- `TRACE`: the passage of an instrumented function (`logging.Trace`), to verify the framework's behavior.
- `DEBUG`: internal detail that explains a decision, never needed in operation.
- `INFO` and `ERROR`: the outcome of an operation, once. A request-driven operation logs it in its API handler; the service behind it logs only `TRACE`, `DEBUG` and `WARN`. Work no request drives (deploy stages, watchers, background loops) logs its own `INFO` and `ERROR`.
- `WARN`: an anomaly the operation recovers from.
- A pure package, with no I/O, logs nothing: its caller does.

## Rules for new code

1. A new script sources `scripts/utils.sh` and prints through its helpers; it adds no tag, glyph or color of its own.
2. Color is never decided locally: use the `utils.sh` variables or `logging.ColorsEnabled`.
3. A new color is added to both palettes at once; `TestPaletteMatchesShellHelpers` fails otherwise.
4. No emoji anywhere: the no-emoji check of `scripts/repo-quality.sh` enforces it.
