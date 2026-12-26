# The Heracles control plane in one image: the heracles binary, the GUI it serves,
# and the files it reads from its framework root. scripts/docker-run.sh runs it
# with the privileges, mounts and namespaces it needs (docs/install.md).
#
# Base images are pinned by digest; Dependabot proposes the updates. The Go image
# must match backend/go.mod's go directive: GOTOOLCHAIN=local fails the build
# instead of downloading another toolchain.

ARG GO_IMAGE=golang:1.26.12-bookworm@sha256:3b99e9aac875be108f84977411858dff8155b1ee26f154a4c025139f7b3353ff
ARG NODE_IMAGE=node:24.24.0-bookworm-slim@sha256:115c0283a4266dd3efe6c0cd3841738842d8fd66fb8b4fd2eebbaee2ff7d27b8
ARG DEBIAN_IMAGE=debian:bookworm-slim@sha256:e67eeead736ff7bbe258ef088bff683635c561b1fcfefad0806c1df4ab49ce0e

# --- backend: the static heracles binary -------------------------------------
FROM ${GO_IMAGE} AS backend
ENV GOTOOLCHAIN=local CGO_ENABLED=0
WORKDIR /src

# Modules first, so a source-only change reuses the download layer. proto/ is a
# module of its own, reached through a replace directive.
COPY proto/ ./proto/
COPY backend/go.mod backend/go.sum ./backend/
RUN cd backend && go mod download

COPY backend/ ./backend/
RUN cd backend && go build -trimpath -ldflags "-s -w" -o /out/heracles ./cmd/heracles

# --- frontend: the GUI bundle -------------------------------------------------
FROM ${NODE_IMAGE} AS frontend
WORKDIR /src/frontend

# The npm that frontend/package.json's devEngines names, then the lockfile as
# committed: npm ci fails rather than rewrite it.
COPY frontend/package.json frontend/package-lock.json ./
RUN npm install -g "npm@$(node -p 'require("./package.json").devEngines.packageManager.version')" \
    && npm ci

# The build also reads the user guide in docs/, the tutorials and config.toml.
COPY frontend/ ./
COPY docs/ /src/docs/
COPY tutorials/ /src/tutorials/
COPY config.toml /src/config.toml
RUN npm run build

# --- runtime -------------------------------------------------------------------
FROM ${DEBIAN_IMAGE} AS runtime

ARG VERSION=dev
ARG REVISION=unknown
LABEL org.opencontainers.image.title="Heracles" \
      org.opencontainers.image.description="Cyber-physical experimentation framework: control plane and GUI" \
      org.opencontainers.image.source="https://github.com/checcoalt/heracles" \
      org.opencontainers.image.url="https://github.com/checcoalt/heracles" \
      org.opencontainers.image.licenses="AGPL-3.0-or-later" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.revision="${REVISION}"

# Host programs the binary runs for wifi scenarios (iw, hostapd, wpa_supplicant,
# modprobe from kmod, which reads zstd and xz modules), and setcap for the grant below.
RUN apt-get update \
    && apt-get install --no-install-recommends -y ca-certificates libcap2-bin \
        iw hostapd wpasupplicant kmod \
    && rm -rf /var/lib/apt/lists/*

# The framework root: read-only data the binary resolves against its working
# directory. The runner directories are Docker build contexts the binary sends
# to the daemon when it builds the node images.
WORKDIR /opt/heracles
COPY LICENSE config.toml ./
COPY nodes/ ./nodes/
COPY protocols/ ./protocols/
COPY custom-node-examples/ ./custom-node-examples/
COPY tutorials/ ./tutorials/
COPY runners/.dockerignore ./runners/.dockerignore
COPY runners/node-runner/ ./runners/node-runner/
COPY runners/qemu-runner/ ./runners/qemu-runner/
COPY runners/network/ ./runners/network/
COPY runners/openplc-runner/ ./runners/openplc-runner/
COPY --from=frontend /src/frontend/dist/ ./frontend/dist/
COPY --from=backend /out/heracles /usr/local/bin/heracles
COPY --from=backend /out/heracles /usr/local/bin/heracles-wireless

# File capabilities, so a non-root user holds what the preflight requires.
# heracles-wireless adds cap_sys_module for mac80211_hwsim; a separate copy
# because the kernel refuses to exec a binary whose file grant exceeds the
# bounding set, and only docker-run.sh --wireless adds SYS_MODULE to it.
RUN setcap cap_net_admin,cap_net_raw,cap_sys_ptrace,cap_sys_admin+eip /usr/local/bin/heracles \
    && setcap cap_net_admin,cap_net_raw,cap_sys_ptrace,cap_sys_admin,cap_sys_module+eip /usr/local/bin/heracles-wireless

# No HERACLES_HOME and no VOLUME: the home must be bind-mounted at the same path
# inside and outside, which only the host knows. docker-run.sh sets both and
# replaces this default user with the invoking one.
USER 65532:65532

# The API listens on config.toml's [api] address in the host's network namespace.
# The binary writes the URL it answers at in the home's heracles.lock, which the
# check connects to.
HEALTHCHECK --interval=30s --timeout=5s --start-period=60s --retries=3 \
    CMD ["bash", "-c", "read -r url < \"$HERACLES_HOME/heracles.lock\" && address=${url#http://} && host=${address%:*} && host=${host#[} && exec 3<>\"/dev/tcp/${host%]}/${address##*:}\""]

EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/heracles"]
