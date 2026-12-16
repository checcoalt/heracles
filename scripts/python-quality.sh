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

LINE_FLOOR="$(_config_get quality python_line_coverage 80.0)"
BRANCH_FLOOR="$(_config_get quality python_branch_coverage 70.0)"
PACKAGE_FLOOR="$(_config_get quality python_package_coverage 80.0)"
DIFF_FLOOR="$(_config_get quality python_diff_coverage 80.0)"
COVERAGE_EXCLUDE="$(_config_get quality python_coverage_exclude "")"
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

if ! _is_installed uv; then
    _log_failed "uv" "uv is required (https://docs.astral.sh/uv/)"
    exit 1
fi

# Projects to check: the one requested, or every pyproject.toml outside tools/ and hidden dirs.
PROJECTS=()
if [[ -n "$CHECK_DIR" ]]; then
    [[ -f "${CHECK_DIR}/pyproject.toml" ]] || { _log_failed "${CHECK_DIR} has no pyproject.toml"; exit 1; }
    PROJECTS+=("$(cd "$CHECK_DIR" && pwd)")
else
    while IFS= read -r -d '' file; do
        PROJECTS+=("$(dirname "$file")")
    done < <(find "$REPO_ROOT" -name pyproject.toml -not -path "${REPO_ROOT}/tools/*" -not -path '*/.*' \
        -not -path '*/node_modules/*' -not -path '*/target/*' -print0 | sort -z)
fi
if [[ ${#PROJECTS[@]} -eq 0 ]]; then
    _log_info "No Python projects found."
    exit 0
fi

BASE="$(_diff_base)"
PASSED=()
FAILED=()
SKIPPED=()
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

# _step runs one check in project dir $1 and records its outcome under label $2.
#   _step <project-dir> <label> <command...>
_step() {
    local dir="$1" label="$2"
    shift 2
    _log_check "$label"
    if (cd "$dir" && _run_quiet "$@"); then
        _log_pass "$label" "clean"
        PASSED+=("${REL}: ${label}")
    else
        _log_failed "$label"
        FAILED+=("${REL}: ${label}")
    fi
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

# _floor records a coverage figure $2 against floor $3 under label $1.
_floor() {
    local label="$1" pct="$2" floor="$3"
    if awk -v p="$pct" -v f="$floor" 'BEGIN { exit !(p >= f) }'; then
        _log_pass "$label" "${pct}% >= ${floor}%"
        PASSED+=("${REL}: ${label} ${pct}%")
    else
        _log_failed "$label ${pct}% < ${floor}%"
        FAILED+=("${REL}: ${label} ${pct}%")
    fi
}

# _check_coverage enforces the four floors on project dir $1 with JSON report $2.
_check_coverage() {
    local dir="$1" json="$2" report low dcov dtot
    report="$(python3 "${REPO_ROOT}/scripts/python-coverage.py" "$json" "$dir" "$REPO_ROOT" "$COVERAGE_EXCLUDE" "$BASE")"
    _floor "Coverage: lines" "$(awk '$1 == "TOTAL_LINES" { print $2 }' <<< "$report")" "$LINE_FLOOR"
    _floor "Coverage: branches" "$(awk '$1 == "TOTAL_BRANCHES" { print $2 }' <<< "$report")" "$BRANCH_FLOOR"
    low="$(awk -v f="$PACKAGE_FLOOR" '$1 == "PACKAGE" && $3 < f { printf "%s (%s%%) ", $2, $3 }' <<< "$report")"
    if [[ -z "$low" ]]; then
        _log_pass "Coverage: packages" "every package >= ${PACKAGE_FLOOR}%"
        PASSED+=("${REL}: coverage per package")
    else
        _log_failed "Coverage: packages below ${PACKAGE_FLOOR}%: ${low}"
        FAILED+=("${REL}: coverage per package: ${low}")
    fi
    read -r _ dcov dtot < <(grep '^DIFF' <<< "$report")
    if [[ -z "$BASE" ]]; then
        _log_skip "Coverage: changed lines" "diff base ${QUALITY_BASE:-origin/main} not found"
        SKIPPED+=("${REL}: coverage changed lines (no diff base)")
    elif [[ "$dtot" -eq 0 ]]; then
        _log_pass "Coverage: changed lines" "no changed lines against ${BASE}"
        PASSED+=("${REL}: coverage changed lines (none)")
    else
        _floor "Coverage: changed lines" "$(awk -v c="$dcov" -v t="$dtot" 'BEGIN { printf "%.1f", 100 * c / t }')" "$DIFF_FLOOR"
    fi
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
        SKIPPED+=("${REL}: vulnerabilities, imports, tests (no environment)")
        continue
    fi
    if [[ "$FAST" -eq 1 ]]; then
        _log_skip "Vulnerabilities (pip-audit)" "fast mode"
        SKIPPED+=("${REL}: pip-audit (fast mode)")
    else
        _step "$dir" "Vulnerabilities (pip-audit)" _audit
    fi
    if grep -q '^\[tool\.importlinter\]' "${dir}/pyproject.toml"; then
        _step "$dir" "Import contracts (import-linter)" _env lint-imports
    else
        _log_skip "Import contracts (import-linter)" "no contracts in pyproject.toml"
        SKIPPED+=("${REL}: import contracts (none)")
    fi

    json="${REPORT_DIR}/$(basename "$dir").json"
    rm -f "$json"
    _log_check "Tests"
    if (cd "$dir" && _run_quiet _env pytest --cov --cov-branch --cov-report="json:${json}" --cov-report=); then
        _log_pass "Tests" "all passed"
        PASSED+=("${REL}: tests")
        _check_coverage "$dir" "$json"
    else
        _log_failed "Tests"
        FAILED+=("${REL}: tests")
    fi
done

_summary "Python Quality Gate Summary" PASSED SKIPPED FAILED
