#!/usr/bin/env bash
# TypeScript quality gate for frontend/: formatting (prettier), lint (eslint), types
# (tsc), dead code (knip), import rules (dependency-cruiser), styles (stylelint),
# design tokens that resolve, duplication (jscpd), vulnerabilities (npm audit), and
# tests (vitest) with line and branch coverage checked for the app, every top-level
# folder of src/ and the lines changed against the diff base.
# Every tool runs from frontend/node_modules, pinned by package.json and
# package-lock.json; npm must be the version devEngines names.
#
# Usage:
#   bash scripts/typescript-quality.sh [--fix] [--fast]
#     --fix   rewrite formatting with prettier, then check
#     --fast  pre-push mode: npm audit is skipped

set -euo pipefail

# shellcheck source=scripts/utils.sh
source "$(dirname "$0")/utils.sh"

LINE_FLOOR="$(_config_get quality typescript_line_coverage)"
BRANCH_FLOOR="$(_config_get quality typescript_branch_coverage)"
FOLDER_LINE_FLOORS="$(_config_get quality typescript_folder_line_coverage)"
FOLDER_BRANCH_FLOORS="$(_config_get quality typescript_folder_branch_coverage)"
DIFF_FLOOR="$(_config_get quality typescript_diff_coverage)"
COVERAGE_EXCLUDE="$(_config_get quality typescript_coverage_exclude)"
DUPLICATION_CEILING="$(_config_get quality typescript_duplication_ceiling)"
WARNING_CEILING="$(_config_get quality typescript_warning_ceiling)"
AUDIT_LEVEL="$(_config_get quality typescript_audit_level)"
FRONTEND="${REPO_ROOT}/frontend"

FIX=0
FAST=0
while [[ $# -gt 0 ]]; do
    case "$1" in
        --fix) FIX=1; shift ;;
        --fast) FAST=1; shift ;;
        --help | -h) sed -n '2,13p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
        *) echo "Unknown argument: $1. Use --help for usage." >&2; exit 1 ;;
    esac
done

_require node npm python3
# The lockfile is written by one npm version; another one rewrites it differently.
want="$(node -p "require('${FRONTEND}/package.json').devEngines.packageManager.version")"
have="$(npm --version)"
if [[ "$have" != "$want" ]]; then
    _log_failed "npm" "npm ${have} found, ${want} required by frontend/package.json"
    _log_more "npm install -g npm@${want}"
    exit 1
fi
if [[ ! -d "${FRONTEND}/node_modules" ]]; then
    _log_failed "node_modules" "run 'npm ci' in frontend/ first"
    exit 1
fi

BASE="$(_diff_base)"
REL="frontend"
REPORT_DIR="${REPO_ROOT}/target/coverage/typescript"

# _bin runs a tool from frontend/node_modules/.bin.
#   _bin <tool> [args...]
_bin() {
    local tool="$1"
    shift
    "${FRONTEND}/node_modules/.bin/${tool}" "$@"
}

# _folder_floor prints the floor of folder $2 in the name=pct list $1, or $3 when unlisted.
_folder_floor() {
    local floor
    floor="$(tr ',' '\n' <<< "$1" | awk -F= -v f="$2" '$1 == f { print $2 }')"
    printf '%s' "${floor:-$3}"
}

# _duplication runs jscpd on src/ under the ceiling and records the measured share.
_duplication() {
    local label="Duplication (jscpd)" out="${REPO_ROOT}/target/jscpd" pct
    _log_check "$label"
    rm -rf "$out"
    if (cd "$FRONTEND" && _run_quiet _bin jscpd src --threshold "$DUPLICATION_CEILING" --reporters json --output "$out"); then
        pct="$(node -p "require('${out}/jscpd-report.json').statistics.total.percentage.toFixed(2)")"
        _pass "$label" "${pct}% <= ${DUPLICATION_CEILING}%"
    else
        _fail "$label" "above ${DUPLICATION_CEILING}%"
    fi
}

# _audit runs npm audit, reported as skipped when npm is offline and audits nothing.
_audit() {
    local label="Vulnerabilities (npm audit)"
    if [[ "$FAST" -eq 1 ]]; then
        _skip "$label" "fast mode"
    elif [[ "$(cd "$FRONTEND" && npm config get offline)" == "true" ]]; then
        _skip "$label" "npm is in offline mode"
    else
        _step "$FRONTEND" "$label" npm audit --audit-level="$AUDIT_LEVEL"
    fi
}

# _tests runs vitest with v8 coverage of src/ into the report dir, minus the
# tests, stories, generated bindings and the typescript_coverage_exclude globs.
_tests() {
    local args=(--coverage.enabled --coverage.provider=v8 --coverage.reporter=json
        "--coverage.reportsDirectory=${REPORT_DIR}" '--coverage.include=src/**/*.{ts,tsx}'
        '--coverage.exclude=**/*.test.{ts,tsx}' '--coverage.exclude=**/*.stories.tsx'
        '--coverage.exclude=**/*.d.ts' '--coverage.exclude=src/api/generated/**'
        '--coverage.exclude=src/test/**')
    local glob
    while IFS= read -r glob; do
        [[ -n "$glob" ]] && args+=("--coverage.exclude=${glob}")
    done < <(tr ',' '\n' <<< "$COVERAGE_EXCLUDE")
    _bin vitest run "${args[@]}"
}

# _check_coverage enforces the floors on the istanbul report the tests wrote.
_check_coverage() {
    local report folder lines branches low=""
    report="$(python3 "${REPO_ROOT}/scripts/coverage.py" typescript "${REPORT_DIR}/coverage-final.json" "$FRONTEND" "$BASE")"
    _floor "Coverage: lines" "$(_figure "$report" LINES)" "$LINE_FLOOR"
    _floor "Coverage: branches" "$(_figure "$report" BRANCHES)" "$BRANCH_FLOOR"
    while read -r _ folder lines branches; do
        if _below "$lines" "$(_folder_floor "$FOLDER_LINE_FLOORS" "$folder" "$LINE_FLOOR")"; then
            low+="${folder} lines ${lines}% "
        fi
        if _below "$branches" "$(_folder_floor "$FOLDER_BRANCH_FLOORS" "$folder" "$BRANCH_FLOOR")"; then
            low+="${folder} branches ${branches}% "
        fi
    done < <(grep '^GROUP' <<< "$report")
    if [[ -z "$low" ]]; then
        _pass "Coverage: folders" "every folder of src/ at or above its floor"
    else
        _fail "Coverage: folders" "below their floor: ${low% }"
    fi
    _check_changed_lines "$report" "$DIFF_FLOOR"
}

_log_section "TypeScript Quality Gate" "$REL"

# tokens.css is generated from tokens/ and ignored by git; the checks below read it.
_step "$FRONTEND" "Token build (style-dictionary)" npm run --silent tokens
if [[ "$FIX" -eq 1 ]]; then
    (cd "$FRONTEND" && _bin prettier --write --log-level warn .) || true
fi
_step "$FRONTEND" "Formatting (prettier)" _bin prettier --check .
# Warnings are the testing-library findings that predate its rules: a ratchet ceiling.
_step "$FRONTEND" "Lint (eslint, ceiling ${WARNING_CEILING} warnings)" _bin eslint . --max-warnings "$WARNING_CEILING"
_step "$FRONTEND" "Types (tsc)" _bin tsc -b --force
# The frontend's own scripts carry the paths and configs of these three.
_step "$FRONTEND" "Dead code (knip)" npm run --silent knip
_step "$FRONTEND" "Import rules (dependency-cruiser)" npm run --silent deps
_step "$FRONTEND" "Styles (stylelint)" npm run --silent lint:css
_step "$FRONTEND" "Design tokens" python3 "${REPO_ROOT}/scripts/check-design-tokens.py" "$FRONTEND"
_duplication
_audit

rm -rf "$REPORT_DIR"
_log_check "Tests"
if (cd "$FRONTEND" && _run_quiet _tests); then
    _pass "Tests"
    _check_coverage
else
    _fail "Tests"
fi

_summary "TypeScript Quality Gate Summary"
