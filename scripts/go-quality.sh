#!/usr/bin/env bash
# Go quality gate: formatting, module hygiene, lint (golangci-lint, gosec included),
# vulnerabilities (govulncheck), race-enabled tests, and statement coverage checked
# for the whole module, every package, and the lines changed against the diff base.
# Tools run at the versions pinned in tools/<name>/go.mod.
#
# Usage:
#   bash scripts/go-quality.sh [--dir <module>] [--fix] [--fast]
#     --dir   check one module (a directory with go.mod) instead of all of them
#     --fix   rewrite formatting before checking
#     --fast  pre-push mode: lint reports only issues new against the diff base,
#             tests run without the race detector, govulncheck is skipped

set -euo pipefail

# shellcheck source=scripts/utils.sh
source "$(dirname "$0")/utils.sh"

TOTAL_FLOOR="$(_config_get quality go_total_coverage)"
PACKAGE_FLOOR="$(_config_get quality go_package_coverage)"
DIFF_FLOOR="$(_config_get quality go_diff_coverage)"
COVERAGE_EXCLUDE="$(_config_get quality go_coverage_exclude)"
MODULE_EXCLUDE="$(_config_get quality go_module_exclude)"

CHECK_DIR=""
FIX=0
FAST=0
while [[ $# -gt 0 ]]; do
    case "$1" in
        --dir) CHECK_DIR="$2"; shift 2 ;;
        --fix) FIX=1; shift ;;
        --fast) FAST=1; shift ;;
        --help | -h) sed -n '2,13p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
        *) echo "Unknown argument: $1. Use --help for usage." >&2; exit 1 ;;
    esac
done

_require go python3

# Modules to check: the one requested, or every go.mod outside tools/ and hidden dirs.
MODULES=()
if [[ -n "$CHECK_DIR" ]]; then
    [[ -f "${CHECK_DIR}/go.mod" ]] || { _log_failed "${CHECK_DIR} has no go.mod"; exit 1; }
    MODULES+=("$(cd "$CHECK_DIR" && pwd)")
else
    while IFS= read -r -d '' mod; do
        dir="$(dirname "$mod")"
        # Generated modules (go_module_exclude) have their own gate.
        [[ ",${MODULE_EXCLUDE}," == *",${dir#"${REPO_ROOT}"/},"* ]] && continue
        MODULES+=("$dir")
    done < <(find "$REPO_ROOT" -name go.mod -not -path "${REPO_ROOT}/tools/*" -not -path '*/.*' -not -path '*/target/*' -print0)
fi
if [[ ${#MODULES[@]} -eq 0 ]]; then
    _log_info "No Go modules found."
    exit 0
fi

BASE="$(_diff_base)"
REPORT_DIR="${REPO_ROOT}/target/coverage/go"
mkdir -p "$REPORT_DIR"

for dir in "${MODULES[@]}"; do
    REL="${dir#"${REPO_ROOT}"/}"
    _log_section "Go Quality Gate" "${REL}"

    # Formatting: gofmt and goimports, as configured in the module's .golangci.yml.
    if [[ "$FIX" -eq 1 ]]; then
        (cd "$dir" && _go_tool golangci-lint fmt ./...)
    fi
    _step "$dir" "Formatting" _go_tool golangci-lint fmt --diff ./...
    _step "$dir" "Module hygiene (go mod tidy -diff)" go mod tidy -diff

    # Lint; in fast mode only issues introduced since the diff base.
    lint_args=(run ./...)
    [[ "$FAST" -eq 1 && -n "$BASE" ]] && lint_args+=("--new-from-rev=${BASE}")
    _step "$dir" "Lint and SAST (golangci-lint)" _go_tool golangci-lint "${lint_args[@]}"

    if [[ "$FAST" -eq 1 ]]; then
        _skip "Vulnerabilities (govulncheck)" "fast mode"
    else
        _step "$dir" "Vulnerabilities (govulncheck)" _go_tool govulncheck ./...
    fi

    # Tests with coverage; the race detector needs cgo and runs outside fast mode.
    profile="${REPORT_DIR}/$(basename "$dir").cover.out"
    test_args=(test ./... -coverprofile="$profile")
    if [[ "$FAST" -eq 1 ]]; then
        test_args+=(-covermode=set)
    else
        test_args+=(-race -covermode=atomic)
    fi
    _log_check "Tests"
    if (cd "$dir" && _run_quiet go "${test_args[@]}"); then
        _pass "Tests"
        report="$(python3 "${REPO_ROOT}/scripts/coverage.py" go "$profile" "$dir" "$BASE" "$COVERAGE_EXCLUDE")"
        _floor "Coverage: module" "$(_figure "$report" LINES)" "$TOTAL_FLOOR"
        _check_directories "$report" "$PACKAGE_FLOOR"
        _check_changed_lines "$report" "$DIFF_FLOOR"
    else
        _fail "Tests"
    fi
done

_summary "Go Quality Gate Summary"
