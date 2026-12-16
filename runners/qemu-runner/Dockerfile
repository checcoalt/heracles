# The heracles/qemu-runner image: the program of every `vm` node's container.
# The backend runs it as `python -m qemu_runner <spec-path>`, with the spec and
# the disk mounted, /dev/kvm and /dev/net/tun granted, and a fixed set of
# capabilities (deployment's vmCaps). The launcher boots the disk under QEMU.
#
# The interpreter is free-threaded CPython 3.14t from python-build-standalone, the
# same pinned build as the node-runner image. Every build input is pinned by an ARG
# below, which the backend's build args can override. x86_64 and aarch64 hosts build the
# same way; aarch64 is not tested on an arm64 host. Debian packages are not pinned: the
# base image digest fixes the release and apt's signatures their integrity.

ARG UV_IMAGE=ghcr.io/astral-sh/uv:bookworm-slim@sha256:22334efe746f1b69217d455049b484d7b8cacfb2d5f42555580b62415a98e0a3
ARG DEBIAN_IMAGE=debian:bookworm-slim@sha256:e67eeead736ff7bbe258ef088bff683635c561b1fcfefad0806c1df4ab49ce0e

# Python: fetch the interpreter and check it by sha256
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

# Builder: install the locked (empty) runtime dependencies, then the package
FROM python AS builder

ENV UV_PYTHON=/opt/python/bin/python3.14t \
    UV_PYTHON_DOWNLOADS=never \
    UV_COMPILE_BYTECODE=1 \
    UV_LINK_MODE=copy \
    UV_HTTP_TIMEOUT=300

WORKDIR /app

COPY pyproject.toml uv.lock ./
RUN uv sync --frozen --no-install-project --no-dev

COPY src ./src
RUN uv sync --frozen --no-dev

FROM ${DEBIAN_IMAGE}

# QEMU, the DHCP server, the ip tools, the UEFI firmware, and socat for the
# backend's console, display and QMP bridges
RUN apt-get update \
    && apt-get install --yes --no-install-recommends \
        qemu-system-x86 \
        dnsmasq \
        iproute2 \
        ovmf \
        socat \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /app

COPY --from=python /opt/python /opt/python
COPY --from=builder /app/.venv /app/.venv
COPY --from=builder /app/src /app/src

ENV PATH="/app/.venv/bin:$PATH"

# Fail the build if the launcher's modules turn the GIL back on
RUN python -c "import sys, qemu_runner.__main__, qemu_runner.console, qemu_runner.ready; \
sys.exit('GIL enabled' if sys._is_gil_enabled() else 0)"

# The unprivileged user the launcher becomes before it starts QEMU
RUN useradd --uid 1000 --user-group --create-home qemu

# The setup phase needs root (bridge, tap, dnsmasq, /dev/kvm); the launcher then
# drops to the qemu user, so QEMU never runs as root.
# nosemgrep: dockerfile.security.missing-user-entrypoint.missing-user-entrypoint -- root is needed for setup; the launcher drops to the qemu user before starting QEMU.
ENTRYPOINT ["python", "-m", "qemu_runner"]
