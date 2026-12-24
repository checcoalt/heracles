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

SDK_DIR="${REPO_ROOT}/sdk/python"
PROTO_DIR="${REPO_ROOT}/proto"
OUT_DIR="$(realpath -m "${1:-${SDK_DIR}/src}")"

# Start from an empty package, so a removed .proto leaves no stale module
rm -rf "${OUT_DIR:?}/heracles/v1"
mkdir -p "${OUT_DIR}/heracles/v1"

# grpcio-tools finds the well-known types (google/protobuf/*.proto) by itself
cd "$SDK_DIR"
uv run --quiet --frozen python -m grpc_tools.protoc -I "$PROTO_DIR" \
    --python_out="$OUT_DIR" --pyi_out="$OUT_DIR" --grpc_python_out="$OUT_DIR" \
    "$PROTO_DIR"/heracles/v1/*.proto
