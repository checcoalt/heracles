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

# _print_ascii_banner prints the Heracles art and tagline, byte for byte what
# backend/cmd/heracles/banner.go's printBanner prints. Entry points only
# (installer, doctor, docker-run); the quality gates do not print it.
_print_ascii_banner() {
    printf '\n%b' "$HEADER"
    cat <<'EOF'
888    888                                   888
888    888                                   888
888    888                                   888
8888888888  .d88b.  888d888 8888b.   .d8888b 888  .d88b.  .d8888b
888    888 d8P  Y8b 888P"      "88b d88P"    888 d8P  Y8b 88K
888    888 88888888 888    .d888888 888      888 88888888 "Y8888b.
888    888 Y8b.     888    888  888 Y88b.    888 Y8b.          X88
888    888  "Y8888  888    "Y888888  "Y8888P 888  "Y8888   88888P'
EOF
    printf '%b\n%b%s%b\n\n' "$RESET" "$DIM" "Cyber-Physical Experimentation Framework" "$RESET"
}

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

# _go_tool runs a Go tool at the version pinned in tools/<name>/go.mod, from the
# current directory; `go tool -n` builds it once into the Go cache and prints its path.
#   _go_tool <name> [args...]
_go_tool() {
    local name="$1" bin
    shift
    bin="$(go -C "${REPO_ROOT}/tools/${name}" tool -n "$name")" || return 1
    "$bin" "$@"
}

# _config_get reads a scalar "key = value" from a [section] of quality.toml,
# stripping quotes and inline comments; it prints the default when absent.
#   _config_get <section> <key> [default]
_config_get() {
    local section="$1" key="$2" default="${3:-}"
    local file="${QUALITY_TOML:-${REPO_ROOT}/quality.toml}"
    [[ -f "$file" ]] || { printf '%s' "$default"; return; }
    local value
    value="$(awk -v section="$section" -v key="$key" '
        /^[[:space:]]*\[/ {
            in_section = ($0 ~ "^[[:space:]]*\\[" section "\\][[:space:]]*$")
            next
        }
        in_section {
            line = $0
            sub(/#.*/, "", line)
            if (line ~ "^[[:space:]]*" key "[[:space:]]*=") {
                sub(/^[^=]*=[[:space:]]*/, "", line)
                gsub(/^[[:space:]]+|[[:space:]]+$/, "", line)
                gsub(/^"|"$/, "", line)
                print line
                exit
            }
        }
    ' "$file")"
    printf '%s' "${value:-$default}"
}

# _enforce_strict_skips folds tool-missing skips into failures under
# HERACLES_QUALITY_STRICT=1, so a machine without the toolchain never passes green.
#   _enforce_strict_skips <missing-array-name> <failed-array-name>
_enforce_strict_skips() {
    [[ "${HERACLES_QUALITY_STRICT:-0}" == "1" ]] || return 0
    local -n _missing_ref="$1" _failed_ref="$2"
    [[ ${#_missing_ref[@]} -eq 0 ]] && return 0
    _log_warn "Strict mode: ${#_missing_ref[@]} check(s) skipped for missing tools count as failures."
    local entry
    for entry in "${_missing_ref[@]}"; do
        _failed_ref+=("${entry} (tool not installed)")
    done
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

# _summary closes a gate: a header, the counts, then every check tagged
# [OK], [SKIP] or [FAIL]. It returns 1 when any check failed.
#   _summary <title> <passed-array-name> <skipped-array-name> <failed-array-name>
_summary() {
    local -n _passed="$2" _skipped="$3" _failed="$4"
    _log_section "$1"
    printf '  %d passed, %d skipped, %d failed\n' "${#_passed[@]}" "${#_skipped[@]}" "${#_failed[@]}"
    local item
    for item in "${_passed[@]}"; do _log_line "[OK]" "$GREEN" "$item"; done
    for item in "${_skipped[@]}"; do _log_line "[SKIP]" "$DIM_YELLOW" "$item"; done
    for item in "${_failed[@]}"; do _log_line "[FAIL]" "$RED" "$item"; done
    [[ ${#_failed[@]} -eq 0 ]]
}

# _diff_base prints the ref that fast and diff checks compare against: QUALITY_BASE
# when set, else origin/main. It prints nothing when that ref does not exist.
_diff_base() {
    local base="${QUALITY_BASE:-origin/main}"
    git -C "$REPO_ROOT" rev-parse --verify --quiet "${base}^{commit}" >/dev/null && printf '%s' "$base"
}

# _indent prints each line of $1 as a continuation of the warning above it.
_indent() {
    local line
    while IFS= read -r line; do _log_more "$line"; done <<< "$1"
}
