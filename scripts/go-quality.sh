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

TOTAL_FLOOR="$(_config_get quality go_total_coverage 80.0)"
PACKAGE_FLOOR="$(_config_get quality go_package_coverage 80.0)"
DIFF_FLOOR="$(_config_get quality go_diff_coverage 80.0)"
COVERAGE_EXCLUDE="$(_config_get quality go_coverage_exclude "")"
MODULE_EXCLUDE="$(_config_get quality go_module_exclude "")"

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

if ! _is_installed go; then
    _log_failed "go" "the Go toolchain is required"
    exit 1
fi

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
PASSED=()
FAILED=()
SKIPPED=()
REPORT_DIR="${REPO_ROOT}/target/coverage/go"
mkdir -p "$REPORT_DIR"

# _step runs one check in module dir $1 and records its outcome under label $2.
#   _step <module-dir> <label> <command...>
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

# _changed_lines prints "path start end" for every line range added or changed
# under module dir $1 against BASE, working tree included. Paths are module-relative.
_changed_lines() {
    local dir="$1"
    git -C "$dir" diff -U0 --relative --no-color "$BASE" -- '*.go' ':!*_test.go' | awk '
        /^\+\+\+ / { file = substr($2, 3); next }
        /^@@ / {
            split($3, r, ",")
            start = substr(r[1], 2); count = (r[2] == "" ? 1 : r[2])
            if (count > 0) print file, start, start + count - 1
        }'
    # Untracked Go files count as entirely new.
    git -C "$dir" ls-files --others --exclude-standard -- '*.go' ':!*_test.go' | while IFS= read -r f; do
        echo "$f 1 999999"
    done
}

# _coverage_report reads a cover profile and prints, for module path $2 and
# changed-line file $3, lines "TOTAL pct", "PACKAGE pkg pct" and "DIFF covered total".
# Excluded files are dropped first; a block repeated in the profile counts once.
_coverage_report() {
    local profile="$1" modpath="$2" changed="$3"
    awk -v modpath="$modpath" -v exclude="$COVERAGE_EXCLUDE" '
        BEGIN { n = split(exclude, ex, ","); for (i = 1; i <= n; i++) { gsub(/ /, "", ex[i]); if (ex[i] != "") skip[ex[i]] = 1 } }
        FILENAME == ARGV[1] { ranges[$1] = ranges[$1] " " $2 "-" $3; next }
        FNR == 1 { next }
        {
            split($1, loc, ":"); file = substr(loc[1], length(modpath) + 2)
            if (file in skip) next
            key = $1
            if (!(key in stmts)) { stmts[key] = $2; fileof[key] = file }
            if ($3 > 0) hit[key] = 1
        }
        END {
            for (key in stmts) {
                file = fileof[key]; pkg = file; sub(/\/[^\/]*$/, "", pkg); if (pkg == file) pkg = "."
                s = stmts[key]; c = (key in hit) ? s : 0
                total += s; covered += c; ps[pkg] += s; pc[pkg] += c
                split(key, loc, ":"); split(loc[2], pos, ","); split(pos[1], a, "."); split(pos[2], b, ".")
                if (file in ranges) {
                    m = split(ranges[file], rs, " ")
                    for (i = 1; i <= m; i++) {
                        split(rs[i], lr, "-")
                        if (a[1] <= lr[2] + 0 && b[1] >= lr[1] + 0) { dt += s; dc += c; break }
                    }
                }
            }
            printf "TOTAL %.1f\n", (total ? 100 * covered / total : 100)
            for (pkg in ps) if (ps[pkg] > 0) printf "PACKAGE %s %.1f\n", pkg, 100 * pc[pkg] / ps[pkg]
            printf "DIFF %d %d\n", dc, dt
        }' "$changed" "$profile"
}

# _check_coverage enforces the three floors on module dir $1 with profile $2.
_check_coverage() {
    local dir="$1" profile="$2" modpath changed report
    modpath="$(cd "$dir" && go list -m)"
    changed="$(mktemp)"
    [[ -n "$BASE" ]] && _changed_lines "$dir" > "$changed"
    report="$(_coverage_report "$profile" "$modpath" "$changed")"
    rm -f "$changed"

    local total low dcov dtot
    total="$(awk '$1 == "TOTAL" { print $2 }' <<< "$report")"
    low="$(awk -v f="$PACKAGE_FLOOR" '$1 == "PACKAGE" && $3 < f { printf "%s (%s%%) ", $2, $3 }' <<< "$report")"
    read -r _ dcov dtot < <(grep '^DIFF' <<< "$report")

    if awk -v t="$total" -v f="$TOTAL_FLOOR" 'BEGIN { exit !(t >= f) }'; then
        _log_pass "Coverage: module" "${total}% >= ${TOTAL_FLOOR}%"
        PASSED+=("${REL}: coverage module ${total}%")
    else
        _log_failed "Coverage: module ${total}% < ${TOTAL_FLOOR}%"
        FAILED+=("${REL}: coverage module ${total}%")
    fi
    if [[ -z "$low" ]]; then
        _log_pass "Coverage: packages" "every package >= ${PACKAGE_FLOOR}%"
        PASSED+=("${REL}: coverage per package")
    else
        _log_failed "Coverage: packages below ${PACKAGE_FLOOR}%: ${low}"
        FAILED+=("${REL}: coverage per package: ${low}")
    fi
    if [[ -z "$BASE" ]]; then
        _log_skip "Coverage: changed lines" "diff base ${QUALITY_BASE:-origin/main} not found"
        SKIPPED+=("${REL}: coverage changed lines (no diff base)")
    elif [[ "$dtot" -eq 0 ]]; then
        _log_pass "Coverage: changed lines" "no changed statements against ${BASE}"
        PASSED+=("${REL}: coverage changed lines (none)")
    else
        local dpct
        dpct="$(awk -v c="$dcov" -v t="$dtot" 'BEGIN { printf "%.1f", 100 * c / t }')"
        if awk -v p="$dpct" -v f="$DIFF_FLOOR" 'BEGIN { exit !(p >= f) }'; then
            _log_pass "Coverage: changed lines" "${dpct}% of ${dtot} statements >= ${DIFF_FLOOR}%"
            PASSED+=("${REL}: coverage changed lines ${dpct}%")
        else
            _log_failed "Coverage: changed lines ${dpct}% of ${dtot} statements < ${DIFF_FLOOR}%"
            FAILED+=("${REL}: coverage changed lines ${dpct}%")
        fi
    fi
}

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
        _log_skip "Vulnerabilities" "fast mode"
        SKIPPED+=("${REL}: govulncheck (fast mode)")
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
        _log_pass "Tests" "all passed"
        PASSED+=("${REL}: tests")
        _check_coverage "$dir" "$profile"
    else
        _log_failed "Tests"
        FAILED+=("${REL}: tests")
    fi
done

_summary "Go Quality Gate Summary" PASSED SKIPPED FAILED
