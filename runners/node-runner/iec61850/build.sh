#!/bin/sh
# Build libiec61850 and its pyiec61850 bindings for one CPython and stage them in $1:
#   $1/python/  pyiec61850.py and _pyiec61850.so, for a venv's site-packages
#   $1/lib/     libiec61850.so.<version>, for /usr/local/lib plus ldconfig
#
# Inputs, from the environment (a Dockerfile's ARGs), each with its pinned default:
#   PYTHON               the interpreter to build for (python3): the node-runner image
#                        builds for its free-threaded 3.14t, openplc-runner for 3.11
#   LIBIEC61850_VERSION  tag, and LIBIEC61850_COMMIT the commit it must resolve to;
#                        v1.6.2 rejects every GOOSE frame ("Invalid PDU size")
#   MBEDTLS_VERSION      tag, and MBEDTLS_COMMIT the commit it must resolve to
set -eu

PYTHON=${PYTHON:-python3}
LIBIEC61850_VERSION=${LIBIEC61850_VERSION:-1.6.1}
LIBIEC61850_COMMIT=${LIBIEC61850_COMMIT:-a13961110b8238d2d8ea577c1fb7592ba3017ad8}
MBEDTLS_VERSION=${MBEDTLS_VERSION:-3.6.0}
MBEDTLS_COMMIT=${MBEDTLS_COMMIT:-2ca6c285a0dd3f33982dd57299012dacab1ff206}

# Clone repository $1 at tag $2 into $4, failing unless the tag resolves to commit $3
clone_pinned() {
    git clone --quiet --branch "$2" --depth 1 "$1" "$4"
    actual=$(git -C "$4" rev-parse HEAD)
    if [ "$actual" != "$3" ]; then
        echo "build.sh: $1 tag $2 is commit $actual, expected $3" >&2
        exit 1
    fi
}

out=$1
src=$(mktemp -d)
cd "$src"
clone_pinned https://github.com/mz-automation/libiec61850.git "v$LIBIEC61850_VERSION" \
    "$LIBIEC61850_COMMIT" libiec61850
cd libiec61850

# mbedtls is not vendored; without it R-GOOSE compiles out and the extension fails to import
clone_pinned https://github.com/Mbed-TLS/mbedtls.git "v$MBEDTLS_VERSION" \
    "$MBEDTLS_COMMIT" "third_party/mbedtls/mbedtls-$MBEDTLS_VERSION"

# SWIG -threads releases the GIL in every wrapper, or GooseReceiver_stop deadlocks.
# On a free-threaded interpreter -nogil (SWIG 4.4 or later) also declares that the
# module runs without the GIL, so importing it does not turn the GIL back on.
swig_flags="-threads"
python_abi=""
if [ "$("$PYTHON" -c 'import sysconfig; print(sysconfig.get_config_var("Py_GIL_DISABLED") or 0)')" = 1 ]; then
    swig_flags="-threads;-nogil"  # a CMake list: one SWIG option per element
    # FindPython (CMake 3.30 or later) accepts a free-threaded build only when asked to
    python_abi="-DPython_FIND_ABI=ANY;ANY;ANY;ON"
fi
cmake_lists=pyiec61850/CMakeLists.txt
if [ "$(grep -c '^set(CMAKE_SWIG_FLAGS "")$' "$cmake_lists")" != 1 ]; then
    echo "build.sh: $cmake_lists no longer clears CMAKE_SWIG_FLAGS on one line" >&2
    exit 1
fi
sed -i "s/^set(CMAKE_SWIG_FLAGS \"\")\$/set(CMAKE_SWIG_FLAGS \"$swig_flags\")/" "$cmake_lists"

# Point CMake at the interpreter's headers and library: its finder does not know
# the "t" suffix of a free-threaded build. Both spellings are set: pyiec61850
# uses FindPython (Python_*), older trees the legacy finder (PYTHON_*).
include_dir=$("$PYTHON" -c 'import sysconfig; print(sysconfig.get_path("include"))')
# LIBDIR is right for a distribution interpreter but is the build machine's path in a
# relocated one (python-build-standalone): then the library is under the running prefix
library=$("$PYTHON" -c 'import os, sys, sysconfig as s
name = s.get_config_var("LDLIBRARY")
paths = [os.path.join(d, name) for d in (s.get_config_var("LIBDIR") or "", os.path.join(sys.base_prefix, "lib"))]
print(next((p for p in paths if os.path.exists(p)), paths[0]))')
cmake -S . -B build -DBUILD_PYTHON_BINDINGS=ON -DCMAKE_BUILD_TYPE=Release \
    -DPYTHON_EXECUTABLE="$(command -v "$PYTHON")" \
    -DPYTHON_INCLUDE_DIR="$include_dir" \
    -DPYTHON_LIBRARY="$library" \
    -DPython_EXECUTABLE="$(command -v "$PYTHON")" \
    -DPython_INCLUDE_DIR="$include_dir" \
    -DPython_LIBRARY="$library" \
    ${python_abi:+"$python_abi"}
cmake --build build -j"$(nproc)" --target pyiec61850

mkdir -p "$out/python" "$out/lib"
cp build/pyiec61850/pyiec61850.py build/pyiec61850/_pyiec61850.so "$out/python/"
cp "build/src/libiec61850.so.$LIBIEC61850_VERSION" "$out/lib/"
rm -rf "$src"
