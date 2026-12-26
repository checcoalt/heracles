# Packaging

## Purpose

Packaging turns the repository into what an operator runs and what a release publishes. It is the root `Dockerfile` with its `.dockerignore`, `scripts/docker-run.sh`, which starts the image, and two workflows: `.github/workflows/release.yml`, run on a version tag, and `.github/workflows/docs.yml`, which publishes this site. It sits outside the backend's layers: it builds [cmd/heracles](backend/cmd/heracles.md) and the GUI, and copies the files the binary reads at run time. The operator's side is on [Installing and running](../install.md).

## Data model

The image is a framework root plus the binary, built from three stages.

```mermaid
classDiagram
    class backend {
        GO_IMAGE golang by digest
        GOTOOLCHAIN local
        out heracles static binary
    }
    class frontend {
        NODE_IMAGE node by digest
        npm from devEngines
        out frontend/dist
    }
    class runtime {
        DEBIAN_IMAGE debian by digest
        packages iw, hostapd, wpasupplicant, kmod, libcap2-bin
        WORKDIR /opt/heracles
        USER 65532 by default
        HEALTHCHECK TCP connect
    }
    class frameworkRoot {
        LICENSE
        config.toml
        nodes, protocols, custom-node-examples
        tutorials
        runners build contexts
        frontend/dist
    }
    class binaries {
        heracles, base grant
        heracles-wireless, plus cap_sys_module
    }
    backend --> binaries : copied
    frontend --> frameworkRoot : dist copied
    runtime *-- frameworkRoot
    runtime *-- binaries
```

| Piece | Role |
| :--- | :--- |
| `backend` stage | Builds `heracles` with `CGO_ENABLED=0` and `-trimpath`, so the binary is static and carries no build paths. `GOTOOLCHAIN=local` fails the build when the image's Go is older than `backend/go.mod`. |
| `frontend` stage | Installs the npm that `frontend/package.json`'s `devEngines` names, runs `npm ci`, then `npm run build`, which also reads `docs/` (the user guide), `tutorials/` and `config.toml`. |
| `runtime` stage | Debian with the four programs the binary runs for wifi scenarios, the framework root and the two binaries. |
| Framework root | `/opt/heracles`, the working directory, which the binary resolves its relative paths against ([configuration reference](../config-reference.md)). Read-only in use: everything written goes to the home. |
| `heracles`, `heracles-wireless` | One binary, two file grants: `cap_net_admin,cap_net_raw,cap_sys_ptrace,cap_sys_admin+eip`, and the same plus `cap_sys_module`. The kernel refuses to exec a binary whose grant exceeds the bounding set, so the wireless copy runs only where `SYS_MODULE` was added. |
| `.dockerignore` | An allowlist: everything is excluded, then each path the Dockerfile copies is let back in, minus local build outputs. |

The labels follow the OCI annotations: title, description, source, URL, `AGPL-3.0-or-later`, and the `VERSION` and `REVISION` build arguments.

## Data flows

### Starting the image

```mermaid
sequenceDiagram
    participant Op as operator
    participant S as docker-run.sh
    participant D as Docker daemon
    participant C as heracles container
    Op->>S: bash scripts/docker-run.sh [--wireless]
    S->>D: docker info
    S->>D: build heracles:dev, or pull HERACLES_IMAGE, when missing
    S->>D: probe container for the socket gid
    opt --wireless
        S->>D: probe container for mac80211_hwsim
    end
    S->>D: docker stop within 90 s, then docker rm
    S->>D: docker run with user, groups, namespaces, caps, mounts, no restart policy
    D->>C: start heracles or heracles-wireless
    C->>D: preflight, sweep of this home, serve
    S->>D: follow the log until the health check passes, for up to 120 s
    alt the server answers
        S->>D: docker update --restart unless-stopped
        S->>S: print the URL in the home's heracles.lock
    else it exits or does not answer
        S->>D: docker stop
        S->>S: print its log, exit 1
    end
```

Every fact the daemon resolves is read daemon-side, through a throwaway container of the same image, so the script works through any Docker context, including a daemon in a VM. The probes run before the old container is removed, so a failed probe leaves a running instance alone. A server that cannot start, such as with its port in use, is stopped rather than restarted for ever, and its log says why. Stopping goes through `docker stop`, so the binary receives SIGTERM and tears its scenarios down within the stop timeout. [Installing and running](../install.md#what-the-container-is-given-and-why) explains each flag.

### Release

```mermaid
flowchart LR
    T["push tag vX.Y.Z"] --> I["image: buildx, linux/amd64, provenance and SBOM, push to GHCR"]
    T --> P["sdk: stamp version, uv build"]
    P --> A["artifact: wheel and sdist"]
    I --> R["release job"]
    A --> R
    R -->|"PYPI_API_TOKEN set"| U["uv publish"]
    R --> G["GitHub release: notes, generated changes, SDK files"]
```

The image is tagged with the version, the `major.minor` series and `latest`; a pre-release tag (with a hyphen) gets only its version. The SDK's `pyproject.toml` holds `0.0.0`; the job replaces it with the tag's version before building, and the release job publishes it to PyPI only when the `PYPI_API_TOKEN` secret exists. The release notes name the image, the source of the tag, and where the sources of the GPL components are. The node images are not published: every host builds them from `runners/` on its first deploy ([frr](runners/frr.md), [node-runner](runners/node-runner.md), [openplc-runner](runners/openplc-runner.md), [qemu-runner](runners/qemu-runner.md)).

### Documentation site

On a push to `main` that changes `docs/`, the documentation renderer (`frontend/build/guide/`), the frontend's dependencies or the workflow, the `build` job installs the frontend's pinned npm and dependencies, runs `docs:check`, then `docs:build`, the static build of the same renderer the app uses for its Docs page, with the base path `/heracles/`, and uploads `target/docs-site`; the `deploy` job publishes it to GitHub Pages. Every page has its own address (`/heracles/docs/<path>`), so deep links and reloads work.

## Boundaries

- **Configuration.** The image reads nothing at build time. At run time the binary reads `config.toml` from the home; the health check connects to the URL the running binary writes in the home's `heracles.lock`, which follows `[api] address`. The node images are `[deployment.images.<image>]`.
- **Host resources.** `docker-run.sh` uses the Docker socket, the host's network and pid namespaces, `/lib/modules` read-only, and the home, created when missing.
- **Pins.** Base images by digest in `ARG`s; actions by commit SHA; the frontend's npm packages by its lockfile. Dependabot proposes the updates.
- **Permissions.** Each job declares its own: `contents: read` by default, `packages: write` for the image, `contents: write` for the release, `pages: write` and `id-token: write` only for the Pages deployment. Both workflows run only in the `checcoalt/heracles` repository.

## Licenses

Heracles is AGPL-3.0-or-later; the image carries `LICENSE` in `/opt/heracles`, and the source of any image is the tag it was built from. The image's Debian packages come with their copyright files under `/usr/share/doc`, their sources in the Debian archive. The web interface bundles noVNC 1.7.0, unmodified, under the Mozilla Public License 2.0; its source is at `https://github.com/novnc/noVNC/tree/v1.7.0`. The node images combine Heracles code with GPL components (OpenPLC Runtime, FRR, libiec61850), pinned in their Dockerfiles and build scripts; their pages state the licenses and where the sources are.

## Invariants and errors

- The build fails rather than drifts: `GOTOOLCHAIN=local`, `npm ci` against the committed lockfile, the npm `devEngines` names, digest-pinned bases.
- No secret enters a layer: the build context holds only the allowlisted paths, and the image carries no `HERACLES_HOME`, no `.env` and no home.
- The default user is non-root; `docker-run.sh` replaces it with the invoking user.
- `docker-run.sh` exits 1 when no daemon is reachable or a probe, the build, the pull or the server's start fails, with its own output, and 2 for an unknown argument.
- PyPI and the GitHub release come only after the image is pushed and the SDK is built; a failed SDK build can leave a pushed image without a release, never a release without its image.

## Tests

The repo-wide gate runs shellcheck on `docker-run.sh` and builds this site in strict mode. No automated test builds or runs the image: the release workflow builds it on every tag, and `docker-run.sh --help` and `bash -n` are the checks a change can run without a daemon.
