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

LINE_FLOOR="$(_config_get quality typescript_line_coverage 80.0)"
BRANCH_FLOOR="$(_config_get quality typescript_branch_coverage 70.0)"
FOLDER_LINE_FLOORS="$(_config_get quality typescript_folder_line_coverage "")"
FOLDER_BRANCH_FLOORS="$(_config_get quality typescript_folder_branch_coverage "")"
DIFF_FLOOR="$(_config_get quality typescript_diff_coverage 80.0)"
COVERAGE_EXCLUDE="$(_config_get quality typescript_coverage_exclude "")"
DUPLICATION_CEILING="$(_config_get quality typescript_duplication_ceiling 0)"
WARNING_CEILING="$(_config_get quality typescript_warning_ceiling 0)"
AUDIT_LEVEL="$(_config_get quality typescript_audit_level high)"
FRONTEND="${REPO_ROOT}/frontend"
REL="frontend"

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

if [[ ! -f "${FRONTEND}/package.json" ]]; then
    _log_info "No frontend/package.json found."
    exit 0
fi
for tool in node npm python3; do
    if ! _is_installed "$tool"; then
        _log_failed "$tool" "$tool is required"
        exit 1
    fi
done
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
PASSED=()
FAILED=()
SKIPPED=()
REPORT_DIR="${REPO_ROOT}/target/coverage/typescript"

# _bin runs a tool from frontend/node_modules/.bin.
#   _bin <tool> [args...]
_bin() {
    local tool="$1"
    shift
    "${FRONTEND}/node_modules/.bin/${tool}" "$@"
}

# _step runs one check in frontend/ and records its outcome under label $1.
#   _step <label> <command...>
_step() {
    local label="$1"
    shift
    _log_check "$label"
    if (cd "$FRONTEND" && _run_quiet "$@"); then
        _log_pass "$label" "clean"
        PASSED+=("${REL}: ${label}")
    else
        _log_failed "$label"
        FAILED+=("${REL}: ${label}")
    fi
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

# _below reports whether percentage $1 is under floor $2.
_below() {
    awk -v p="$1" -v f="$2" 'BEGIN { exit !(p < f) }'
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
        _log_pass "$label" "${pct}% <= ${DUPLICATION_CEILING}%"
        PASSED+=("${REL}: ${label} ${pct}%")
    else
        _log_failed "$label" "above ${DUPLICATION_CEILING}%"
        FAILED+=("${REL}: ${label}")
    fi
}

# _audit runs npm audit, reported as skipped when npm is offline and audits nothing.
_audit() {
    local label="Vulnerabilities (npm audit)"
    if [[ "$FAST" -eq 1 ]]; then
        _log_skip "$label" "fast mode"
        SKIPPED+=("${REL}: npm audit (fast mode)")
    elif [[ "$(cd "$FRONTEND" && npm config get offline)" == "true" ]]; then
        _log_skip "$label" "npm is in offline mode"
        SKIPPED+=("${REL}: npm audit (offline)")
    else
        _step "$label" npm audit --audit-level="$AUDIT_LEVEL"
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
    local report folder lines branches low="" dcov dtot
    report="$(python3 "${REPO_ROOT}/scripts/typescript-coverage.py" "${REPORT_DIR}/coverage-final.json" "$FRONTEND" "$BASE")"
    _floor "Coverage: lines" "$(awk '$1 == "TOTAL_LINES" { print $2 }' <<< "$report")" "$LINE_FLOOR"
    _floor "Coverage: branches" "$(awk '$1 == "TOTAL_BRANCHES" { print $2 }' <<< "$report")" "$BRANCH_FLOOR"
    while read -r _ folder lines branches; do
        if _below "$lines" "$(_folder_floor "$FOLDER_LINE_FLOORS" "$folder" "$LINE_FLOOR")"; then
            low+="${folder} lines ${lines}% "
        fi
        if _below "$branches" "$(_folder_floor "$FOLDER_BRANCH_FLOORS" "$folder" "$BRANCH_FLOOR")"; then
            low+="${folder} branches ${branches}% "
        fi
    done < <(grep '^FOLDER' <<< "$report")
    if [[ -z "$low" ]]; then
        _log_pass "Coverage: folders" "every folder of src/ at or above its floor"
        PASSED+=("${REL}: coverage per folder")
    else
        _log_failed "Coverage: folders below their floor: ${low}"
        FAILED+=("${REL}: coverage per folder: ${low}")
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

_log_section "TypeScript Quality Gate" "$REL"

# tokens.css is generated from tokens/ and ignored by git; the checks below read it.
_step "Token build (style-dictionary)" npm run --silent tokens
if [[ "$FIX" -eq 1 ]]; then
    (cd "$FRONTEND" && _bin prettier --write --log-level warn .) || true
fi
_step "Formatting (prettier)" _bin prettier --check .
# Warnings are the testing-library findings that predate its rules: a ratchet ceiling.
_step "Lint (eslint, ceiling ${WARNING_CEILING} warnings)" _bin eslint . --max-warnings "$WARNING_CEILING"
_step "Types (tsc)" _bin tsc -b --force
# The frontend's own scripts carry the paths and configs of these three.
_step "Dead code (knip)" npm run --silent knip
_step "Import rules (dependency-cruiser)" npm run --silent deps
_step "Styles (stylelint)" npm run --silent lint:css
_step "Design tokens" python3 "${REPO_ROOT}/scripts/check-design-tokens.py" "$FRONTEND"
_duplication
_audit

rm -rf "$REPORT_DIR"
_log_check "Tests"
if (cd "$FRONTEND" && _run_quiet _tests); then
    _log_pass "Tests" "all passed"
    PASSED+=("${REL}: tests")
    _check_coverage
else
    _log_failed "Tests"
    FAILED+=("${REL}: tests")
fi

_summary "TypeScript Quality Gate Summary" PASSED SKIPPED FAILED
