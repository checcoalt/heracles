#!/usr/bin/env bash
# shellcheck disable=SC2034
# Shared output, configuration and tool helpers for the quality-gate scripts.

# Palette: the same ANSI codes as backend/logging's Color* constants, which
# TestPaletteMatchesShellHelpers compares (docs/cli-output.md).
RESET='\033[0m'
DIM='\033[2m'
RED='\033[31m'
GREEN='\033[32m'
YELLOW='\033[33m'
MAGENTA='\033[35m'
CYAN='\033[36m'
DIM_YELLOW='\033[2;33m'
HEADER='\033[1;34m'

# Color is off when NO_COLOR is non-empty (https://no-color.org) or stdout is
# not a terminal. Blanking the variables once turns every call site plain.
if [[ -n "${NO_COLOR:-}" ]] || [[ ! -t 1 ]]; then
    RESET='' DIM='' RED='' GREEN='' YELLOW='' MAGENTA='' CYAN='' DIM_YELLOW='' HEADER=''
fi

# Repository root, so every script resolves paths the same way wherever it is started.
REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

# An outcome line carries one of five tags, [OK] [WARN] [FAIL] [SKIP] [INFO],
# padded to six columns so the text after them aligns; only the tag is
# colored. A step in progress is "> text", untagged. A label and its detail
# are joined by " - ".

# _log_section prints a section header: a blank line, then "== title (badge)".
#   _log_section <title> [badge]
_log_section() {
    printf '\n%b== %s%s%b\n' "$HEADER" "$1" "${2:+ ($2)}" "$RESET"
}

# _log_line prints one outcome line: the tag padded to six columns in color,
# then the text, then " - detail" when a detail is given.
#   _log_line <tag> <color> <text> [detail]
_log_line() {
    printf '  %b%-6s%b %s%s\n' "$2" "$1" "$RESET" "$3" "${4:+ - $4}"
}

# _log_more continues the line above it: dim, aligned with the text after the tag.
_log_more()   { printf '         %b%s%b\n' "$DIM" "$1" "$RESET"; }
# _log_step announces a step in progress, untagged.
_log_step()   { printf '  %b>%b %s\n' "$CYAN" "$RESET" "$1"; }
# _log_check announces that a check is running.
_log_check()  { _log_step "Checking $1"; }
# _log_info prints secondary information.
_log_info()   { _log_line "[INFO]" "$DIM" "$1"; }
# _log_warn prints a warning.
_log_warn()   { _log_line "[WARN]" "$YELLOW" "$1"; }
# _log_skip prints a skipped check and why.
_log_skip()   { _log_line "[SKIP]" "$DIM_YELLOW" "$1" "${2:-no reason given}"; }
# _log_pass prints a passed check with an optional detail.
_log_pass()   { _log_line "[OK]" "$GREEN" "$1" "${2:-}"; }
# _log_failed prints a failed check with an optional detail.
_log_failed() { _log_line "[FAIL]" "$RED" "$1" "${2:-}"; }

# _is_installed reports whether a command is on PATH.
_is_installed() {
    command -v "$1" &>/dev/null
}

# _require ends the gate unless every named command is on PATH.
_require() {
    local tool
    for tool in "$@"; do
        _is_installed "$tool" || { _log_failed "$tool" "not installed, and this gate needs it"; exit 1; }
    done
}

# _go_tool runs a Go tool at the version pinned in tools/<name>/go.mod, from the
# current directory; `go tool -n` builds it once into the Go cache and prints its path.
#   _go_tool <name> [args...]
_go_tool() {
    local name="$1" bin
    shift
    bin="$(go -C "${REPO_ROOT}/tools/${name}" tool -n "$name")" || return 1
    "$bin" "$@"
}

# _config_get prints a scalar "key = value" of a [section] of quality.toml, without
# quotes and inline comments; a missing key is an error.
#   _config_get <section> <key>
_config_get() {
    awk -v section="$1" -v key="$2" '
        /^[[:space:]]*\[/ {
            in_section = ($0 ~ "^[[:space:]]*\\[" section "\\][[:space:]]*$")
            next
        }
        in_section && $0 ~ "^[[:space:]]*" key "[[:space:]]*=" {
            sub(/#.*/, "")
            sub(/^[^=]*=[[:space:]]*/, "")
            gsub(/^"|"?[[:space:]]*$/, "")
            print
            found = 1
            exit
        }
        END { exit !found }
    ' "${REPO_ROOT}/quality.toml" || { _log_failed "quality.toml" "no ${2} in [${1}]" >&2; return 1; }
}

# How many lines of a running command's output a step shows on a terminal.
STEP_LOG_LINES=8

# _tail_window shows the last STEP_LOG_LINES lines of stdin, dim and indented under
# the step above, redrawn in place as lines arrive and erased at the end of input.
_tail_window() {
    local cols line shown=0 lines=()
    # Asked of the terminal itself: stdin and stderr are not it here.
    cols="$({ stty size </dev/tty; } 2>/dev/null | cut -d' ' -f2)"
    [[ "${cols:-0}" -gt 20 ]] || cols=80
    while IFS= read -r line || [[ -n "$line" ]]; do
        # One plain line per row: no escapes, no tabs, only what follows a carriage
        # return, cut at the width of the terminal so that it never wraps.
        while [[ "$line" =~ $'\033'\[[0-9\;?]*[A-Za-z] ]]; do line="${line/"${BASH_REMATCH[0]}"/}"; done
        line="${line%$'\r'}"
        line="${line##*$'\r'}"
        line="${line//$'\t'/  }"
        line="${line//[[:cntrl:]]/}"
        [[ -n "${line// /}" ]] || continue
        lines+=("${line:0:cols-10}")
        [[ ${#lines[@]} -le "$STEP_LOG_LINES" ]] || lines=("${lines[@]:1}")
        [[ "$shown" -eq 0 ]] || printf '\033[%dA' "$shown"
        for line in "${lines[@]}"; do
            printf '\033[K'
            _log_more "$line"
        done
        shown=${#lines[@]}
    done
    [[ "$shown" -eq 0 ]] || printf '\033[%dA\033[J' "$shown"
}

# _run_quiet runs a command and prints its output only when it fails. On a terminal
# the last lines show under the step while it runs, and are gone when it ends.
#   _run_quiet <command...>
_run_quiet() {
    local log rc=0
    log="$(mktemp)"
    if [[ -t 1 && -z "${NO_COLOR:-}" ]]; then
        local -
        set -o pipefail
        "$@" 2>&1 | tee "$log" | _tail_window || rc=$?
    else
        "$@" >"$log" 2>&1 || rc=$?
    fi
    [[ "$rc" -eq 0 ]] || cat "$log" >&2
    rm -f "$log"
    return "$rc"
}

# The outcomes of the running gate, and what it checks: the prefix of each outcome
# in the summary, empty for the repo-wide gate.
PASSED=()
SKIPPED=()
FAILED=()
REL=""

# _pass, _skip and _fail print a check's outcome and record it for the summary.
#   _pass <label> [detail]
_pass() { _log_pass "$@"; PASSED+=("${REL:+${REL}: }$1${2:+ - $2}"); }
_skip() { _log_skip "$@"; SKIPPED+=("${REL:+${REL}: }$1 - $2"); }
_fail() { _log_failed "$@"; FAILED+=("${REL:+${REL}: }$1${2:+ - $2}"); }

# _step runs one check in directory $1 and records its outcome under label $2.
#   _step <dir> <label> <command...>
_step() {
    local dir="$1" label="$2"
    shift 2
    _log_check "$label"
    if (cd "$dir" && _run_quiet "$@"); then _pass "$label"; else _fail "$label"; fi
}

# _below reports whether percentage $1 is under floor $2.
_below() {
    awk -v p="$1" -v f="$2" 'BEGIN { exit !(p < f) }'
}

# _floor records a coverage figure $2 against floor $3 under label $1.
_floor() {
    if _below "$2" "$3"; then _fail "$1" "${2}% < ${3}%"; else _pass "$1" "${2}% >= ${3}%"; fi
}

# _figure prints the value of figure $2 in $1, the output of scripts/coverage.py.
_figure() {
    awk -v key="$2" '$1 == key { print $2 }' <<< "$1"
}

# _check_directories holds every directory of coverage report $1 to line floor $2.
_check_directories() {
    local low
    low="$(awk -v f="$2" '$1 == "GROUP" && $3 < f { printf "%s (%s%%) ", $2, $3 }' <<< "$1")"
    if [[ -z "$low" ]]; then
        _pass "Coverage: packages" "every package >= ${2}%"
    else
        _fail "Coverage: packages" "below ${2}%: ${low% }"
    fi
}

# _check_changed_lines holds the changed lines of coverage report $1 to floor $2.
_check_changed_lines() {
    local label="Coverage: changed lines" covered total
    read -r _ covered total < <(grep '^DIFF' <<< "$1")
    if [[ -z "$BASE" ]]; then
        _skip "$label" "diff base ${QUALITY_BASE:-origin/main} not found"
    elif [[ "$total" -eq 0 ]]; then
        _pass "$label" "none against ${BASE}"
    else
        _floor "$label" "$(awk -v c="$covered" -v t="$total" 'BEGIN { printf "%.1f", 100 * c / t }')" "$2"
    fi
}

# _summary closes a gate: a header, the counts, then every check tagged
# [OK], [SKIP] or [FAIL]. It returns 1 when any check failed.
#   _summary <title>
_summary() {
    _log_section "$1"
    printf '  %d passed, %d skipped, %d failed\n' "${#PASSED[@]}" "${#SKIPPED[@]}" "${#FAILED[@]}"
    local item
    for item in "${PASSED[@]}"; do _log_line "[OK]" "$GREEN" "$item"; done
    for item in "${SKIPPED[@]}"; do _log_line "[SKIP]" "$DIM_YELLOW" "$item"; done
    for item in "${FAILED[@]}"; do _log_line "[FAIL]" "$RED" "$item"; done
    [[ ${#FAILED[@]} -eq 0 ]]
}

# _diff_base prints the ref that fast and diff checks compare against: QUALITY_BASE
# when set, else origin/main. It prints nothing when that ref does not exist.
_diff_base() {
    local base="${QUALITY_BASE:-origin/main}"
    if git -C "$REPO_ROOT" rev-parse --verify --quiet "${base}^{commit}" >/dev/null; then
        printf '%s' "$base"
    fi
}

# _indent prints each line of $1 as a continuation of the warning above it.
_indent() {
    local line
    while IFS= read -r line; do _log_more "$line"; done <<< "$1"
}
