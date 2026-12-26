#!/usr/bin/env bash
# Python quality gate, per project (a directory with pyproject.toml): formatting and
# lint with SAST (ruff, its S rules), types (mypy, strict), dead code (vulture),
# vulnerabilities (pip-audit), import contracts (import-linter), and tests with
# line and branch coverage checked for the project, every package directory and the
# lines changed against the diff base.
# ruff, vulture, pip-audit and the fallback mypy run at the versions pinned in
# tools/python/uv.lock; mypy, pytest and import-linter otherwise run in the
# project's own environment, pinned by its uv.lock.
#
# Usage:
#   bash scripts/python-quality.sh [--dir <project>] [--fix] [--fast]
#     --dir   check one project instead of all of them
#     --fix   rewrite formatting and the fixes ruff makes on its own, then check
#     --fast  pre-push mode: pip-audit is skipped

set -euo pipefail

# shellcheck source=scripts/utils.sh
source "$(dirname "$0")/utils.sh"

LINE_FLOOR="$(_config_get quality python_line_coverage)"
BRANCH_FLOOR="$(_config_get quality python_branch_coverage)"
PACKAGE_FLOOR="$(_config_get quality python_package_coverage)"
DIFF_FLOOR="$(_config_get quality python_diff_coverage)"
TOOLS="${REPO_ROOT}/tools/python"

CHECK_DIR=""
FIX=0
FAST=0
while [[ $# -gt 0 ]]; do
    case "$1" in
        --dir) CHECK_DIR="$2"; shift 2 ;;
        --fix) FIX=1; shift ;;
        --fast) FAST=1; shift ;;
        --help | -h) sed -n '2,15p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
        *) echo "Unknown argument: $1. Use --help for usage." >&2; exit 1 ;;
    esac
done

_require uv python3

# Projects to check: the one requested, or every pyproject.toml outside tools/ and hidden dirs.
PROJECTS=()
if [[ -n "$CHECK_DIR" ]]; then
    [[ -f "${CHECK_DIR}/pyproject.toml" ]] || { _log_failed "${CHECK_DIR} has no pyproject.toml"; exit 1; }
    PROJECTS+=("$(cd "$CHECK_DIR" && pwd)")
else
    while IFS= read -r -d '' file; do
        PROJECTS+=("$(dirname "$file")")
    done < <(find "$REPO_ROOT" -name pyproject.toml -not -path "${REPO_ROOT}/tools/*" -not -path "${REPO_ROOT}/.*" -not -path "${REPO_ROOT}/*/.*" \
        -not -path '*/node_modules/*' -not -path '*/target/*' -print0 | sort -z)
fi
if [[ ${#PROJECTS[@]} -eq 0 ]]; then
    _log_failed "No Python projects found."
    exit 1
fi

BASE="$(_diff_base)"
REPORT_DIR="${REPO_ROOT}/target/coverage/python"
mkdir -p "$REPORT_DIR"

# _tool runs a pinned tool from tools/python in the current directory.
_tool() {
    uv run --quiet --frozen --project "$TOOLS" "$@"
}

# _env runs a command in the current project's own locked environment.
_env() {
    uv run --quiet --frozen "$@"
}

# _audit exports the project's locked dependencies and audits them.
_audit() {
    local reqs
    reqs="$(mktemp)"
    uv export --quiet --frozen --format requirements-txt --no-emit-project --all-groups -o "$reqs" &&
        _tool pip-audit --disable-pip --require-hashes --progress-spinner off -r "$reqs"
    local rc=$?
    rm -f "$reqs"
    return "$rc"
}

for dir in "${PROJECTS[@]}"; do
    REL="${dir#"${REPO_ROOT}"/}"
    _log_section "Python Quality Gate" "${REL}"
    has_env=0
    grep -q '^\[project\]' "${dir}/pyproject.toml" && has_env=1

    if [[ "$FIX" -eq 1 ]]; then
        (cd "$dir" && _tool ruff format . && _tool ruff check --fix .) || true
    fi
    _step "$dir" "Formatting (ruff format)" _tool ruff format --check .
    _step "$dir" "Lint and SAST (ruff)" _tool ruff check .
    if [[ "$has_env" -eq 1 ]]; then
        _step "$dir" "Types (mypy)" _env mypy
    else
        _step "$dir" "Types (mypy)" _tool mypy
    fi
    _step "$dir" "Dead code (vulture)" _tool vulture

    if [[ "$has_env" -eq 0 ]]; then
        _skip "Vulnerabilities, imports, tests" "no environment"
        continue
    fi
    if [[ "$FAST" -eq 1 ]]; then
        _skip "Vulnerabilities (pip-audit)" "fast mode"
    else
        _step "$dir" "Vulnerabilities (pip-audit)" _audit
    fi
    if grep -q '^\[tool\.importlinter\]' "${dir}/pyproject.toml"; then
        _step "$dir" "Import contracts (import-linter)" _env lint-imports
    else
        _skip "Import contracts (import-linter)" "no contracts in pyproject.toml"
    fi

    json="${REPORT_DIR}/$(basename "$dir").json"
    rm -f "$json"
    _log_check "Tests"
    if (cd "$dir" && _run_quiet _env pytest --cov --cov-branch --cov-report="json:${json}" --cov-report=); then
        _pass "Tests"
        report="$(python3 "${REPO_ROOT}/scripts/coverage.py" python "$json" "$dir" "$BASE")"
        _floor "Coverage: lines" "$(_figure "$report" LINES)" "$LINE_FLOOR"
        _floor "Coverage: branches" "$(_figure "$report" BRANCHES)" "$BRANCH_FLOOR"
        _check_directories "$report" "$PACKAGE_FLOOR"
        _check_changed_lines "$report" "$DIFF_FLOOR"
    else
        _fail "Tests"
    fi
done

_summary "Python Quality Gate Summary"
