# The heracles/node-runner image: the program of every plant and controller node,
# `python -m runner <spec-path>`, on free-threaded CPython 3.14t. The backend writes the
# spec, passes its path as Cmd and stops the container with SIGTERM.
#
# Stages: python fetches the interpreter (python-build-standalone, checked by sha256);
# iec61850-builder compiles libiec61850 and pyiec61850 against it; builder installs the
# locked dependencies and the package; the runtime carries the interpreter, the venv and
# the libiec61850 artifacts, with no build tooling. Every build input is pinned by an ARG
# below, which the backend's build args can override. x86_64 and aarch64 hosts build the
# same way; aarch64 is not tested on an arm64 host. Debian packages are not pinned: the
# base image digest fixes the release and apt's signatures their integrity.

ARG UV_IMAGE=ghcr.io/astral-sh/uv:bookworm-slim@sha256:22334efe746f1b69217d455049b484d7b8cacfb2d5f42555580b62415a98e0a3
ARG DEBIAN_IMAGE=debian:bookworm-slim@sha256:e67eeead736ff7bbe258ef088bff683635c561b1fcfefad0806c1df4ab49ce0e

FROM ${UV_IMAGE} AS python
ARG PYTHON_RELEASE=20261211
ARG PYTHON_VERSION=3.14.11
ARG PYTHON_SHA256_X86_64=afe99e4a0ef2e3983e7602e4e4228e8c7288f78c078cd700d5c5071fe1f7eec2
ARG PYTHON_SHA256_AARCH64=ad0a6a232da328870ce02e2aa2b8176bc74a970e0727e793a514e4f8a6ed4766
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates curl \
    && rm -rf /var/lib/apt/lists/*
# The build host's architecture picks the asset: the backend builds without BuildKit,
# so TARGETARCH is not set
RUN arch="$(uname -m)" \
    && case "$arch" in \
        x86_64) sha256="$PYTHON_SHA256_X86_64" ;; \
        aarch64) sha256="$PYTHON_SHA256_AARCH64" ;; \
        *) echo "no free-threaded interpreter pinned for architecture $arch" >&2; exit 1 ;; \
    esac \
    && asset="cpython-${PYTHON_VERSION}%2B${PYTHON_RELEASE}-${arch}-unknown-linux-gnu-freethreaded-install_only_stripped.tar.gz" \
    && curl -fsSL -o /tmp/python.tar.gz \
        "https://github.com/astral-sh/python-build-standalone/releases/download/${PYTHON_RELEASE}/${asset}" \
    && echo "$sha256  /tmp/python.tar.gz" | sha256sum -c - \
    && tar -xzf /tmp/python.tar.gz -C /opt \
    && rm /tmp/python.tar.gz \
    && /opt/python/bin/python3.14t -c "import platform, sysconfig; \
assert sysconfig.get_config_var('Py_GIL_DISABLED'), 'not free-threaded'; \
assert platform.python_version() == '${PYTHON_VERSION}', platform.python_version()"
# uv uses this interpreter and never downloads another
ENV UV_PYTHON=/opt/python/bin/python3.14t \
    UV_PYTHON_DOWNLOADS=never

FROM python AS iec61850-builder
ARG SWIG_VERSION=4.5.1
ARG SWIG_SHA256_X86_64=e0cdc78a984dac35aa78091234e5d62909741ec63df6d03b0764075248cb7845
ARG SWIG_SHA256_AARCH64=cc174e318c713fa6e813085ef4b6a6fba354ddfca53ca14d188ff956fc546dea
ARG CMAKE_VERSION=4.5.1
ARG CMAKE_SHA256_X86_64=05f9049726eea26e73392069898c454035e0e27b81a0b17bbaab92250e38fe08
ARG CMAKE_SHA256_AARCH64=6254189b778313382cc47450733602c4d9865e618a643a675277ac94f62fc300
ARG LIBIEC61850_VERSION=1.6.1
ARG LIBIEC61850_COMMIT=a13961110b8238d2d8ea577c1fb7592ba3017ad8
ARG MBEDTLS_VERSION=3.6.0
ARG MBEDTLS_COMMIT=2ca6c285a0dd3f33982dd57299012dacab1ff206
RUN apt-get update && apt-get install -y --no-install-recommends build-essential git \
    && rm -rf /var/lib/apt/lists/*
# SWIG 4.4 or later for -nogil (Debian bookworm ships 4.1) and CMake 3.30 or later, whose
# FindPython knows free-threaded builds (bookworm ships 3.25): PyPI's manylinux wheels,
# checked by hash, in a venv of their own
RUN printf 'swig==%s --hash=sha256:%s --hash=sha256:%s\ncmake==%s --hash=sha256:%s --hash=sha256:%s\n' \
        "$SWIG_VERSION" "$SWIG_SHA256_X86_64" "$SWIG_SHA256_AARCH64" \
        "$CMAKE_VERSION" "$CMAKE_SHA256_X86_64" "$CMAKE_SHA256_AARCH64" > /tmp/tools.txt \
    && uv venv /opt/tools \
    && uv pip install --python /opt/tools/bin/python --require-hashes -r /tmp/tools.txt \
    && ln -s /opt/tools/bin/swig /usr/local/bin/swig \
    && ln -s /opt/tools/bin/cmake /usr/local/bin/cmake
COPY iec61850/build.sh /tmp/iec61850-build.sh
# build.sh reads the ARGs above from the environment
RUN PYTHON=/opt/python/bin/python3.14t sh /tmp/iec61850-build.sh /opt/iec61850

FROM python AS builder
# pycryptodome (cpppo's crypto-licensing) has no free-threaded wheel and builds from source
RUN apt-get update && apt-get install -y --no-install-recommends gcc libc6-dev \
    && rm -rf /var/lib/apt/lists/*
# The interpreter's sysconfig names clang, its own build compiler: sdists use gcc here
ENV UV_COMPILE_BYTECODE=1 \
    UV_LINK_MODE=copy \
    UV_HTTP_TIMEOUT=300 \
    CC=gcc \
    LDSHARED="gcc -shared"
WORKDIR /app
# The locked dependencies first, so this layer is rebuilt only when the lockfile changes
COPY pyproject.toml uv.lock ./
RUN uv sync --frozen --no-install-project --no-dev
COPY src ./src
RUN uv sync --frozen --no-dev
# The interpreter's own pip in the venv, for nodes whose image adds pip packages to this one
RUN .venv/bin/python -m ensurepip --default-pip

FROM ${DEBIAN_IMAGE}
# The MQTT broker role runs mosquitto as a child process (a sanctioned CLI exception);
# setcap grants a GOOSE node's interpreter its capability (below). Both before the
# application, so a change to it downloads nothing
RUN apt-get update && apt-get install -y --no-install-recommends mosquitto libcap2-bin \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /app
COPY --from=python /opt/python /opt/python
COPY --from=builder /app/.venv /app/.venv
COPY --from=builder /app/src /app/src
COPY --from=iec61850-builder /opt/iec61850/python/ /app/.venv/lib/python3.14t/site-packages/
COPY --from=iec61850-builder /opt/iec61850/lib/ /usr/local/lib/
# The interpreter's lib directory joins the loader cache next to libiec61850: the GOOSE
# copy below carries a file capability, so the loader ignores LD_LIBRARY_PATH and $ORIGIN
RUN echo /opt/python/lib > /etc/ld.so.conf.d/heracles-python.conf && ldconfig
# wrapt (python-can) and protobuf (pysparkplug) in pure Python: wrapt 1.x's extension
# does not declare free-threading support and would turn the GIL back on
ENV PATH="/app/.venv/bin:$PATH" \
    WRAPT_DISABLE_EXTENSIONS=1 \
    PROTOCOL_BUFFERS_PYTHON_IMPLEMENTATION=python

# A GOOSE node needs CAP_NET_RAW for its raw socket. A non-root process gets it only from
# a file capability, and no-new-privileges refuses to exec such a file for every other
# node, so a separate copy of the interpreter carries it. The copy lives in the venv's
# bin, where it still finds the venv; the backend makes it the Entrypoint of the nodes
# with a GOOSE binding or CAP_NET_RAW of their own (gooseInterpreter in backend/domain/deployment).
RUN cp /opt/python/bin/python3.14t /app/.venv/bin/python-goose \
    && setcap cap_net_raw+eip /app/.venv/bin/python-goose \
    && apt-get purge -y --auto-remove libcap2-bin

# Fail the build if anything a node loads turns the GIL back on
RUN python -c "import importlib, pkgutil, sys; \
import can.interfaces.socketcan, google.protobuf.message, runner; \
[importlib.import_module(m.name) for m in pkgutil.walk_packages(runner.__path__, 'runner.')]; \
sys.exit('GIL enabled' if sys._is_gil_enabled() else 0)"

RUN useradd --uid 1000 --user-group --create-home runner
USER runner

ENTRYPOINT ["python", "-m", "runner"]
