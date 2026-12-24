#!/usr/bin/env bash
# Proto quality gate: buf lint, buf format, generated-code drift and breaking
# changes for the contract under proto/.
# buf and the Go protoc plugins run at the versions pinned in tools/<name>/go.mod.
#
#   bash scripts/proto-quality.sh [--fix]
#     --fix   rewrite the .proto sources with buf format and regenerate the bindings
#
# Drift covers the Go code under proto/gen, the TypeScript bindings under
# frontend/src/api/generated (their plugin runs from frontend/node_modules) and the
# Python SDK's under sdk/python/src/heracles/v1. Breaking compares against the latest release, the last
# v* tag behind HEAD that is no pre-release, and is skipped until there is one.
set -euo pipefail

# shellcheck source=scripts/utils.sh
source "$(dirname "$0")/utils.sh"

FIX=0
while [[ $# -gt 0 ]]; do
    case "$1" in
        --fix) FIX=1; shift ;;
        --help | -h) sed -n '2,12p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
        *) echo "Unknown argument: $1. Use --help for usage." >&2; exit 1 ;;
    esac
done

PROTO_DIR="${REPO_ROOT}/proto"
GENERATED="${REPO_ROOT}/frontend/src/api/generated"
REL="proto"
_require go node uv
if [[ ! -d "${REPO_ROOT}/frontend/node_modules" ]]; then
    _log_failed "node_modules" "run 'npm ci' in frontend/ first"
    exit 1
fi

WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT

# _plugins puts the pinned Go plugins on PATH under the names buf looks for.
_plugins() {
    local name
    mkdir -p "${WORK}/bin"
    for name in protoc-gen-go protoc-gen-connect-go; do
        ln -sf "$(go -C "${REPO_ROOT}/tools/${name}" tool -n "$name")" "${WORK}/bin/${name}"
    done
    PATH="${WORK}/bin:${PATH}"
}

# _drift regenerates the Go and TypeScript code into the work dir and compares it.
_drift() {
    _go_tool buf generate -o "${WORK}/out" &&
        diff -ruN "${PROTO_DIR}/gen" "${WORK}/out/gen" &&
        diff -ruN "$GENERATED" "${WORK}/frontend/src/api/generated"
}

# _python_drift regenerates the SDK's bindings into the work dir and compares them.
_python_drift() {
    bash "${REPO_ROOT}/scripts/gen-python-sdk.sh" "${WORK}/py" >/dev/null &&
        diff -ruN -x __pycache__ "${REPO_ROOT}/sdk/python/src/heracles/v1" "${WORK}/py/heracles/v1"
}

_log_section "Proto Quality Gate" "proto"
_plugins

if [[ "$FIX" -eq 1 ]]; then
    (cd "$PROTO_DIR" && _go_tool buf format -w)
    (cd "$PROTO_DIR" && _go_tool buf generate)
    bash "${REPO_ROOT}/scripts/gen-python-sdk.sh" >/dev/null
fi

_step "$PROTO_DIR" "Lint (buf lint)" _go_tool buf lint
_step "$PROTO_DIR" "Formatting (buf format)" _go_tool buf format --diff --exit-code
_step "$PROTO_DIR" "Generated code drift" _drift
_step "$PROTO_DIR" "Python bindings drift" _python_drift

RELEASE="$(git -C "$REPO_ROOT" describe --tags --abbrev=0 --match 'v*' --exclude '*-*' 2>/dev/null || true)"
if [[ -z "$RELEASE" ]]; then
    _skip "Breaking changes (buf breaking)" "no release yet"
else
    _step "$PROTO_DIR" "Breaking changes (buf breaking)" _go_tool buf breaking --against "${REPO_ROOT}/.git#tag=${RELEASE},subdir=proto"
fi

_summary "Proto Quality Gate Summary"
