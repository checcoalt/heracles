#!/usr/bin/env bash
# Generates the Python bindings of the contract under proto/ into the SDK as the
# heracles.v1 package: messages, their type stubs and the gRPC service stubs. It uses
# grpcio-tools from the SDK's locked environment, so it works offline.
# scripts/proto-quality.sh runs it into a temporary directory to check for drift.
#
#   bash scripts/gen-python-sdk.sh [OUT_DIR]
#     OUT_DIR defaults to sdk/python/src; heracles/v1/ is replaced under it

set -euo pipefail

# shellcheck source=scripts/utils.sh
source "$(dirname "$0")/utils.sh"

ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
SDK_DIR="${ROOT_DIR}/sdk/python"
PROTO_DIR="${ROOT_DIR}/proto"
OUT_DIR="$(realpath -m "${1:-${SDK_DIR}/src}")"

# Start from an empty package, so a removed .proto leaves no stale module
rm -rf "${OUT_DIR:?}/heracles/v1"
mkdir -p "${OUT_DIR}/heracles/v1"

# grpcio-tools ships the well-known types (google/protobuf/*.proto) itself
cd "$SDK_DIR"
wkt_dir="$(uv run --quiet --frozen python -c 'import grpc_tools, os; print(os.path.join(os.path.dirname(grpc_tools.__file__), "_proto"))')"
if ! uv run --quiet --frozen python -m grpc_tools.protoc \
        -I "$PROTO_DIR" -I "$wkt_dir" \
        --python_out="$OUT_DIR" --pyi_out="$OUT_DIR" --grpc_python_out="$OUT_DIR" \
        "$PROTO_DIR"/heracles/v1/*.proto; then
    _log_fail "Python SDK generation" "grpc_tools.protoc failed"
    exit 1
fi
