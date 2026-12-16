#!/usr/bin/env bash
# Proto quality gate: buf lint, buf format, generated-code drift and breaking
# changes for the contract under proto/.
# buf and the Go protoc plugins run at the versions pinned in tools/<name>/go.mod.
#
#   bash scripts/proto-quality.sh [--fix]
#     --fix   rewrite the .proto sources with buf format and regenerate the bindings
#
# Drift covers the Go code under proto/gen and the Python SDK's bindings under
# sdk/python/src/heracles/v1. Breaking compares against the diff base (QUALITY_BASE,
# default origin/main) and is skipped when that ref has no proto/ yet.
set -euo pipefail

# shellcheck source=scripts/utils.sh
source "$(dirname "$0")/utils.sh"

FIX=0
while [[ $# -gt 0 ]]; do
    case "$1" in
        --fix) FIX=1; shift ;;
        --help | -h) sed -n '2,11p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
        *) echo "Unknown argument: $1. Use --help for usage." >&2; exit 1 ;;
    esac
done

PROTO_DIR="${REPO_ROOT}/proto"
if [[ ! -f "${PROTO_DIR}/buf.yaml" ]]; then
    _log_info "No proto/buf.yaml found."
    exit 0
fi
if ! _is_installed go; then
    _log_failed "go" "the Go toolchain is required"
    exit 1
fi

PASSED=()
FAILED=()
SKIPPED=()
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

# _go_template writes a buf.gen.yaml that runs only the Go plugins of
# proto/buf.gen.yaml into $1, so drift never needs the frontend's plugin.
_go_template() {
    cat > "${WORK}/buf.gen.go.yaml" <<EOF
version: v2
managed:
  enabled: true
  override:
    - file_option: go_package_prefix
      value: heracles/proto/gen
plugins:
  - local: protoc-gen-go
    out: $1
    opt: paths=source_relative
  - local: protoc-gen-connect-go
    out: $1
    opt: paths=source_relative
EOF
}

# _step runs one check in proto/ and records its outcome under label $1.
#   _step <label> <command...>
_step() {
    local label="$1"
    shift
    _log_check "$label"
    if (cd "$PROTO_DIR" && _run_quiet "$@"); then
        _log_pass "$label" "clean"
        PASSED+=("proto: ${label}")
    else
        _log_failed "$label"
        FAILED+=("proto: ${label}")
    fi
}

# _drift regenerates the Go code into the work dir and compares it with proto/gen.
_drift() {
    _go_tool buf generate --template "${WORK}/buf.gen.go.yaml" &&
        diff -ruN "${PROTO_DIR}/gen" "${WORK}/gen"
}

# _python_drift regenerates the SDK's bindings into the work dir and compares them.
_python_drift() {
    bash "${REPO_ROOT}/scripts/gen-python-sdk.sh" "${WORK}/py" >/dev/null &&
        diff -ruN -x __pycache__ "${REPO_ROOT}/sdk/python/src/heracles/v1" "${WORK}/py/heracles/v1"
}

_log_section "Proto Quality Gate" "proto"
_plugins
_go_template "${WORK}/gen"

if [[ "$FIX" -eq 1 ]]; then
    (cd "$PROTO_DIR" && _go_tool buf format -w)
    _go_template "gen"
    (cd "$PROTO_DIR" && _go_tool buf generate --template "${WORK}/buf.gen.go.yaml")
    _go_template "${WORK}/gen"
    bash "${REPO_ROOT}/scripts/gen-python-sdk.sh" >/dev/null
fi

_step "Lint (buf lint)" _go_tool buf lint
_step "Formatting (buf format)" _go_tool buf format --diff --exit-code
_step "Generated code drift" _drift
if [[ -d "${REPO_ROOT}/sdk/python" ]]; then
    _step "Python bindings drift" _python_drift
fi

BASE="$(_diff_base)"
if [[ -z "$BASE" ]]; then
    _log_skip "Breaking changes (buf breaking)" "no diff base"
    SKIPPED+=("proto: breaking changes (no diff base)")
elif ! git -C "$REPO_ROOT" cat-file -e "${BASE}:proto/buf.yaml" 2>/dev/null; then
    _log_skip "Breaking changes (buf breaking)" "${BASE} has no proto/ yet"
    SKIPPED+=("proto: breaking changes (${BASE} has no proto/)")
else
    _step "Breaking changes (buf breaking)" _go_tool buf breaking --against "${REPO_ROOT}/.git#ref=${BASE},subdir=proto"
fi

_summary "Proto Quality Gate Summary" PASSED SKIPPED FAILED
