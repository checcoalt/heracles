# heracles/openplc-runner: the pinned OpenPLC Runtime v4 with the Heracles bridge
# plugin and the OpenPLC Editor CLI. Build context: runners/.

# Every pinned input is an ARG; [deployment.images.openplc.build_args] in config.toml
# overrides any of them.

# The upstream runtime, pinned by digest: it runs only programs of its own toolchain.
ARG OPENPLC_RUNTIME=ghcr.io/autonomy-logic/openplc-runtime:v4.3.0@sha256:2bd3e86d853b86124b36395a53e8ccabec445c46efbed72f46af399564602b16
# The uv image the lock is exported in, and the Debian base the Editor is unpacked on.
ARG UV_IMAGE=ghcr.io/astral-sh/uv:python3.13-bookworm-slim@sha256:531f855bda2c73cd6ef67d56b733b357cea384185b3022bd09f05e002cd144ca
ARG DEBIAN_IMAGE=debian:bookworm-slim@sha256:e67eeead736ff7bbe258ef088bff683635c561b1fcfefad0806c1df4ab49ce0e
# The OpenPLC Editor release, and the sha256 of its AppImage.
ARG OPENPLC_EDITOR_VERSION=4.3.2
ARG OPENPLC_EDITOR_SHA256=838a62b39faee56ea8d519fe316388f6e7a3222580a7aa21da3f585d948b71d5
# libiec61850 and mbedtls tags, and the commits they must resolve to, for
# node-runner/iec61850/build.sh (the same defaults as the node-runner image).
ARG LIBIEC61850_VERSION=1.6.1
ARG LIBIEC61850_COMMIT=a13961110b8238d2d8ea577c1fb7592ba3017ad8
ARG MBEDTLS_VERSION=3.6.0
ARG MBEDTLS_COMMIT=2ca6c285a0dd3f33982dd57299012dacab1ff206

# The node-runner's locked dependencies, exported with their hashes.
FROM ${UV_IMAGE} AS lock
WORKDIR /src
COPY node-runner/pyproject.toml node-runner/uv.lock ./
RUN uv export --frozen --no-dev --no-emit-project --format requirements-txt -o /requirements.txt

# libiec61850 and pyiec61850, built by the node-runner's script against the
# runtime's own Python, which the bridge runs in.
FROM ${OPENPLC_RUNTIME} AS iec61850-builder
RUN apt-get update && apt-get install -y --no-install-recommends \
        build-essential cmake swig git ca-certificates wget python3-dev \
    && rm -rf /var/lib/apt/lists/*
COPY node-runner/iec61850/build.sh /tmp/iec61850-build.sh
# build.sh reads these ARGs from the environment
ARG LIBIEC61850_VERSION
ARG LIBIEC61850_COMMIT
ARG MBEDTLS_VERSION
ARG MBEDTLS_COMMIT
RUN sh /tmp/iec61850-build.sh /opt/iec61850

# The OpenPLC Editor AppImage, checked against its sha256 and unpacked (no FUSE).
# A RUN, not ADD <url>, so an unchanged rebuild hits the cache instead of re-downloading.
FROM ${DEBIAN_IMAGE} AS editor
ARG OPENPLC_EDITOR_VERSION
ARG OPENPLC_EDITOR_SHA256
RUN apt-get update && apt-get install -y --no-install-recommends curl ca-certificates \
 && rm -rf /var/lib/apt/lists/* \
 && curl -fsSL -o /tmp/editor.AppImage \
        "https://github.com/Autonomy-Logic/openplc-editor/releases/download/v${OPENPLC_EDITOR_VERSION}/OpenPLC.Editor-${OPENPLC_EDITOR_VERSION}.AppImage" \
 && echo "${OPENPLC_EDITOR_SHA256}  /tmp/editor.AppImage" | sha256sum -c - \
 && cd /opt && chmod +x /tmp/editor.AppImage \
 && /tmp/editor.AppImage --appimage-extract >/dev/null \
 && mv squashfs-root openplc-editor \
 && rm /tmp/editor.AppImage

# The final image, on the pinned runtime.
FROM ${OPENPLC_RUNTIME}

WORKDIR /workdir

# The libraries the Editor's Electron shell loads even headless, and the Editor
# where runner.openplc_compile looks for it.
RUN apt-get update \
 && apt-get install -y --no-install-recommends \
        libnss3 libgtk-3-0 libgbm1 libasound2 libxss1 libxshmfence1 libdrm2 libxkbcommon0 \
 && rm -rf /var/lib/apt/lists/*
COPY --from=editor /opt/openplc-editor /opt/openplc-editor

# The bridge's venv on the runtime's interpreter, with the locked dependencies.
COPY --from=lock /requirements.txt /tmp/heracles-requirements.txt
RUN python3 -m venv venvs/heracles_bridge \
 && venvs/heracles_bridge/bin/pip install --no-cache-dir --require-hashes \
        -r /tmp/heracles-requirements.txt \
 && rm /tmp/heracles-requirements.txt

# pyiec61850 in the bridge's site-packages, libiec61850 in ldconfig's cache.
COPY --from=iec61850-builder /opt/iec61850/python/ /tmp/pyiec61850/
COPY --from=iec61850-builder /opt/iec61850/lib/ /usr/local/lib/
RUN ldconfig \
 && cp /tmp/pyiec61850/* \
        "$(venvs/heracles_bridge/bin/python -c 'import sysconfig; print(sysconfig.get_paths()["platlib"])')/" \
 && rm -rf /tmp/pyiec61850

# The native image reader the bridge loads with ctypes.
COPY openplc-runner/image_read.c /tmp/heracles-image-read.c
RUN cc -shared -fPIC -O2 -Wall -Wextra -Werror \
        /tmp/heracles-image-read.c -o /usr/local/lib/libheracles_image_read.so \
 && rm /tmp/heracles-image-read.c

# The patched runtime source rebuilt into plc_main; the patches write into the
# bridge's plugin directory.
COPY openplc-runner/patch_runtime.py /tmp/patch_runtime.py
RUN mkdir -p core/src/drivers/plugins/python/heracles_bridge \
 && python3 /tmp/patch_runtime.py \
 && cmake --build build --target plc_main --parallel 2 \
 && rm /tmp/patch_runtime.py

# The bridge plugin, and the runner package in site-packages: the runtime puts only
# that directory on sys.path. Last, so a change to either rebuilds nothing above.
COPY openplc-runner/heracles_bridge.py core/src/drivers/plugins/python/heracles_bridge/heracles_bridge.py
COPY node-runner/src/runner /tmp/heracles-runner
RUN mv /tmp/heracles-runner \
        "$(venvs/heracles_bridge/bin/python -c 'import sysconfig; print(sysconfig.get_paths()["purelib"])')/runner"

# Healthy while the bridge exchanges I/O, or, with no bridge, while the REST API answers.
COPY openplc-runner/healthcheck.py /opt/heracles-healthcheck.py
HEALTHCHECK --interval=2s --timeout=3s --start-period=120s --retries=2 \
 CMD ["python3", "/opt/heracles-healthcheck.py"]
