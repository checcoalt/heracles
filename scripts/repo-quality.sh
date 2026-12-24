#!/usr/bin/env bash
# Repo-wide quality gate: no emoji, secret scanning (gitleaks), the local denylist
# of lab data that must never be published, shell scripts (shellcheck), the paths
# cited in comments and pages, and the documentation check (every page in the manifest, every link and anchor resolving).
#
# Usage:
#   bash scripts/repo-quality.sh [--fast]
#     --fast  pre-push mode: history checks cover only the commits since the diff base

set -euo pipefail

# shellcheck source=scripts/utils.sh
source "$(dirname "$0")/utils.sh"

FAST=0
while [[ $# -gt 0 ]]; do
    case "$1" in
        --fast) FAST=1; shift ;;
        --help | -h) sed -n '2,8p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
        *) echo "Unknown argument: $1. Use --help for usage." >&2; exit 1 ;;
    esac
done

cd "$REPO_ROOT"
BASE="$(_diff_base)"

# Commit range scanned by history checks: all history, or since the diff base in fast mode.
HISTORY_RANGE="--all"
[[ "$FAST" -eq 1 && -n "$BASE" ]] && HISTORY_RANGE="${BASE}..HEAD"

# _record records the outcome of check $1 from exit status $2, with detail $3 when it passed.
_record() {
    if [[ "$2" -eq 0 ]]; then _pass "$1" "$3"; else _fail "$1"; fi
}

_log_section "Repo-Wide Quality Gate"

# No emoji or pictographic characters in tracked and new text files.
_log_check "No emoji"
emoji='[\x{1F000}-\x{1FAFF}\x{2600}-\x{26FF}\x{2700}-\x{27BF}\x{FE0F}\x{20E3}]'
hits="$(git grep -n -I -P --untracked "$emoji" -- ':!tools/*/go.sum' | cut -d: -f1,2 || true)"
rc=0
[[ -n "$hits" ]] && rc=1 && _log_warn "Emoji found at:" && _indent "$hits"
_record "No emoji" "$rc" "none found"

# Secret scanning over the git history.
_log_check "Secrets (gitleaks)"
rc=0
_run_quiet _go_tool gitleaks git --no-banner --redact --exit-code 1 --log-opts="$HISTORY_RANGE" . || rc=$?
_record "Secrets (gitleaks)" "$rc" "history ${HISTORY_RANGE}"

# Local denylist: literal values of lab data (hostnames, user names, passwords) kept
# in .git/info/denylist, outside the repository, one per line. Matches are reported
# by location only, never by value.
_log_check "Local denylist"
denylist="$(git rev-parse --path-format=absolute --git-path info/denylist)"
patterns="$(mktemp)"
[[ -f "$denylist" ]] && grep -v -e '^[[:space:]]*#' -e '^[[:space:]]*$' "$denylist" > "$patterns" || true
if [[ ! -s "$patterns" ]]; then
    _skip "Local denylist" "no entries in ${denylist}"
else
    found="$(git grep -n -I -i -F --untracked -f "$patterns" | cut -d: -f1,2 || true)"
    commits=""
    while IFS= read -r value; do
        # shellcheck disable=SC2086
        commits+="$(git log $HISTORY_RANGE --format=%h -S"$value" --)"$'\n'
    done < "$patterns"
    commits="$(sort -u <<< "$commits" | grep -v '^$' || true)"
    rc=0
    [[ -n "$found" ]] && rc=1 && _log_warn "Denylisted value in files at:" && _indent "$found"
    [[ -n "$commits" ]] && rc=1 && _log_warn "Denylisted value added or removed in commits:" && _indent "$commits"
    _record "Local denylist" "$rc" "$(wc -l < "$patterns") entries, files and history ${HISTORY_RANGE}"
fi
rm -f "$patterns"

# Shell scripts.
_log_check "Shell scripts (shellcheck)"
if ! _is_installed shellcheck; then
    _fail "Shell scripts (shellcheck)" "shellcheck is not installed"
else
    want="$(_config_get tools shellcheck)"
    have="$(shellcheck --version | awk '/^version:/ { print $2 }')"
    [[ "$have" != "$want" ]] && _log_warn "shellcheck ${have} installed, ${want} pinned in quality.toml"
    mapfile -t scripts < <(git ls-files --cached --others --exclude-standard -- '*.sh' .githooks)
    rc=0
    _run_quiet shellcheck -x "${scripts[@]}" || rc=$?
    _record "Shell scripts (shellcheck)" "$rc" "${#scripts[@]} scripts"
fi

# Paths cited in comments and pages.
_log_check "Cited paths"
rc=0
_run_quiet python3 scripts/check-cited-paths.py || rc=$?
_record "Cited paths" "$rc" "every one exists"

# Documentation: the renderer's own check fails on a page missing from docs/docs.json, a
# broken link or anchor, a missing image and markdown the renderer does not support.
_log_check "Documentation (docs:check)"
if ! _is_installed npm || [[ ! -d "${REPO_ROOT}/frontend/node_modules" ]]; then
    _fail "Documentation (docs:check)" "needs npm and 'npm ci' in frontend/"
elif want="$(node -p "require('${REPO_ROOT}/frontend/package.json').devEngines.packageManager.version")" &&
    [[ "$(npm --version)" != "$want" ]]; then
    # npm refuses to run in frontend/ under another version, so say which one is needed.
    _fail "Documentation (docs:check)" "npm $(npm --version) found, frontend/ needs npm ${want}: npm install -g npm@${want}"
else
    rc=0
    _run_quiet npm --prefix "${REPO_ROOT}/frontend" run --silent docs:check || rc=$?
    _record "Documentation (docs:check)" "$rc" "pages and links resolve"
fi

_summary "Repo-Wide Summary"
